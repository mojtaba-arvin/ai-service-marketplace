package growth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrPostgresRepositoryUnavailable = errors.New("growth postgres repository is unavailable")
	ErrSubscriptionNotFound          = errors.New("pricing subscription not found")
	ErrSubscriptionNotActive         = errors.New("pricing subscription is not active")
	ErrSubscriptionOwnerMismatch     = errors.New("pricing subscription customer does not match the authenticated customer")
	ErrCursorNotFound                = errors.New("growth schedule cursor not found")
	ErrOccurrenceNotFound            = errors.New("growth occurrence not found")
	ErrOccurrenceConflict            = errors.New("growth occurrence lifecycle conflict")
	ErrOccurrenceLeaseLost           = errors.New("growth occurrence lease is no longer owned by this worker")
	ErrInvalidOccurrenceFailure      = errors.New("invalid growth occurrence failure disposition")
	ErrOccurrenceSchemaIncomplete    = errors.New("growth occurrence schema is incomplete")
	ErrInvalidDueLimit               = errors.New("growth due limit must be explicitly between 1 and 1000")
)

type PostgresRepository struct {
	DB *pgxpool.Pool
}

type DueSchedule struct {
	TenantID           string
	SubscriptionID     string
	CustomerIdentityID string
	PolicyID           string
	Cursor             ScheduleCursor
	NextScheduledAt    time.Time
}

func NewPostgresRepository(db *pgxpool.Pool) (*PostgresRepository, error) {
	if db == nil {
		return nil, ErrPostgresRepositoryUnavailable
	}
	return &PostgresRepository{DB: db}, nil
}

// CancelSubscriptionOccurrencesTx is invoked by Pricing's existing cancel
 // command in the same transaction. It terminalizes only occurrences for
 // which Orders has not committed an order; committed orders remain replayable.
func CancelSubscriptionOccurrencesTx(ctx context.Context, tx pgx.Tx, tenantID, subscriptionID string) error {
	if tx == nil || strings.TrimSpace(tenantID) == "" || strings.TrimSpace(subscriptionID) == "" {
		return ErrInvalidOccurrenceFailure
	}
	var occurrenceTableExists, policyTableExists, orderLinkColumnExists bool
	if err := tx.QueryRow(ctx, `
		SELECT
			EXISTS (
				SELECT 1 FROM information_schema.tables
				WHERE table_schema=current_schema() AND table_name='growth_occurrences'
			),
			EXISTS (
				SELECT 1 FROM information_schema.tables
				WHERE table_schema=current_schema() AND table_name='growth_recurrence_policies'
			),
			EXISTS (
				SELECT 1 FROM information_schema.columns
				WHERE table_schema=current_schema()
				  AND table_name='orders'
				  AND column_name='growth_occurrence_id'
			)
	`).Scan(&occurrenceTableExists, &policyTableExists, &orderLinkColumnExists); err != nil {
		return fmt.Errorf("inspect Growth occurrence schema: %w", err)
	}
	if !occurrenceTableExists && !policyTableExists && !orderLinkColumnExists {
		// Pricing subscriptions are valid without Growth recurrence being installed.
		// There can be no Growth occurrence to terminalize in this schema.
		return nil
	}
	if !occurrenceTableExists || !policyTableExists || !orderLinkColumnExists {
		return ErrOccurrenceSchemaIncomplete
	}
	_, err := tx.Exec(ctx, `
		UPDATE growth_occurrences occurrence
		SET status = 'terminal_failed',
		    next_attempt_at = NULL,
		    last_error_code = 'subscription_cancelled',
		    lease_owner = NULL,
		    lease_expires_at = NULL,
		    updated_at = now()
		WHERE occurrence.tenant_id = $1
		  AND occurrence.subscription_id = $2
		  AND occurrence.status IN ('pending','retryable_failed','processing','consent_blocked')
		  AND occurrence.order_id IS NULL
		  AND NOT EXISTS (
		      SELECT 1 FROM orders existing_order
		      WHERE existing_order.growth_occurrence_id = occurrence.id
		  )
	`, tenantID, subscriptionID)
	return err
}


// CreatePolicy persists an immutable customer-approved policy and its initial
// cursor while holding the Pricing-owned subscription row lock. Tenant and
// customer identity are supplied by the authenticated application boundary.
func (r *PostgresRepository) CreatePolicy(
	ctx context.Context,
	tenantID, subscriptionID, customerIdentityID string,
	policy RecurrencePolicy,
	anchorAt, approvedAt time.Time,
) (ScheduleCursor, string, error) {
	if r == nil || r.DB == nil {
		return ScheduleCursor{}, "", ErrPostgresRepositoryUnavailable
	}
	if strings.TrimSpace(tenantID) == "" || strings.TrimSpace(subscriptionID) == "" ||
		strings.TrimSpace(customerIdentityID) == "" || anchorAt.IsZero() || approvedAt.IsZero() ||
		strings.TrimSpace(policy.FulfillmentContextOrderID) == "" || len(policy.FulfillmentContextOrderID) > 200 ||
		strings.TrimSpace(policy.GeographyCatalogVersion) == "" || len(policy.GeographyCatalogVersion) > 120 {
		return ScheduleCursor{}, "", ErrInvalidRecurrencePolicy
	}
	if err := policy.Validate(); err != nil {
		return ScheduleCursor{}, "", err
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	anchorAt = anchorAt.UTC().Truncate(time.Microsecond)
	approvedAt = approvedAt.UTC().Truncate(time.Microsecond)
	if approvedAt.After(now) {
		return ScheduleCursor{}, "", ErrInvalidRecurrencePolicy
	}
	nextAt, err := policy.OccurrenceAt(anchorAt, 1)
	if err != nil {
		return ScheduleCursor{}, "", err
	}
	tx, err := r.DB.Begin(ctx)
	if err != nil {
		return ScheduleCursor{}, "", err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var storedCustomerID, subscriptionState, packageMarket string
	err = tx.QueryRow(ctx, `
		SELECT s.customer_identity_id, s.state, p.market_code
		FROM service_subscriptions s
		JOIN service_subscription_snapshots snapshot
		  ON snapshot.subscription_id = s.id AND snapshot.tenant_id = s.tenant_id
		JOIN service_packages p ON p.id = snapshot.package_id
		WHERE s.id = $1 AND s.tenant_id = $2
		FOR UPDATE OF s
	`, subscriptionID, tenantID).Scan(&storedCustomerID, &subscriptionState, &packageMarket)
	if errors.Is(err, pgx.ErrNoRows) {
		return ScheduleCursor{}, "", ErrSubscriptionNotFound
	}
	if err != nil {
		return ScheduleCursor{}, "", err
	}
	if storedCustomerID != customerIdentityID {
		return ScheduleCursor{}, "", ErrSubscriptionOwnerMismatch
	}
	if subscriptionState != "active" {
		return ScheduleCursor{}, "", ErrSubscriptionNotActive
	}
	if packageMarket != policy.Consent.MarketID {
		return ScheduleCursor{}, "", ErrInvalidRecurrencePolicy
	}

	policyID, err := newGrowthID()
	if err != nil {
		return ScheduleCursor{}, "", err
	}
	cursorID, err := newGrowthID()
	if err != nil {
		return ScheduleCursor{}, "", err
	}
	hashPayload := struct {
		TenantID           string          `json:"tenant_id"`
		SubscriptionID     string          `json:"subscription_id"`
		CustomerIdentityID string          `json:"customer_identity_id"`
		Policy             RecurrencePolicy `json:"policy"`
		AnchorAt           time.Time       `json:"anchor_at"`
	}{tenantID, subscriptionID, customerIdentityID, policy, anchorAt}
	encoded, err := json.Marshal(hashPayload)
	if err != nil {
		return ScheduleCursor{}, "", err
	}
	policyHash := sha256.Sum256(encoded)

	_, err = tx.Exec(ctx, `
		INSERT INTO growth_recurrence_policies (
			id, tenant_id, subscription_id, customer_identity_id,
			policy_reference, policy_version, interval_unit, interval_count,
			time_zone, anchor_at, consent_market_id, consent_locale, consent_purpose,
			fulfillment_context_order_id, geography_catalog_version,
			policy_sha256, approved_by_identity_id, approved_at
		) VALUES (
			$1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$4,$17
		)
	`, policyID, tenantID, subscriptionID, customerIdentityID,
		policy.Reference, policy.Version, string(policy.IntervalUnit), policy.IntervalCount,
		policy.TimeZone, anchorAt, policy.Consent.MarketID, policy.Consent.Locale,
		policy.Consent.Purpose, policy.FulfillmentContextOrderID, policy.GeographyCatalogVersion, policyHash[:], approvedAt)
	if err != nil {
		return ScheduleCursor{}, "", err
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO growth_schedule_cursors (
			id, tenant_id, subscription_id, policy_id, anchor_at,
			next_ordinal, next_scheduled_at
		) VALUES ($1,$2,$3,$4,$5,1,$6)
	`, cursorID, tenantID, subscriptionID, policyID, anchorAt, nextAt)
	if err != nil {
		return ScheduleCursor{}, "", err
	}
	if err = tx.Commit(ctx); err != nil {
		return ScheduleCursor{}, "", err
	}
	return ScheduleCursor{
		TenantID: tenantID, SubscriptionID: subscriptionID, PolicyID: policyID,
		Policy: policy, AnchorAt: anchorAt, NextOrdinal: 1,
	}, policyID, nil
}

func (r *PostgresRepository) ListDue(ctx context.Context, now time.Time, limit int) ([]DueSchedule, error) {
	if r == nil || r.DB == nil {
		return nil, ErrPostgresRepositoryUnavailable
	}
	if limit < 1 || limit > 1000 {
		return nil, ErrInvalidDueLimit
	}
	now = now.UTC()
	if err := r.skipPausedMissed(ctx, now, limit); err != nil {
		return nil, err
	}
	rows, err := r.DB.Query(ctx, `
		SELECT c.tenant_id, c.subscription_id, s.customer_identity_id, c.policy_id,
		       p.policy_reference, p.policy_version, p.interval_unit, p.interval_count,
		       p.time_zone, p.consent_market_id, p.consent_locale, p.consent_purpose,
		       COALESCE(p.fulfillment_context_order_id,''), COALESCE(p.geography_catalog_version,''),
		       c.anchor_at, c.next_ordinal, c.next_scheduled_at
		FROM growth_schedule_cursors c
		JOIN growth_recurrence_policies p
		  ON p.id = c.policy_id AND p.tenant_id = c.tenant_id AND p.subscription_id = c.subscription_id
		JOIN service_subscriptions s
		  ON s.id = c.subscription_id AND s.tenant_id = c.tenant_id
		LEFT JOIN growth_occurrences o
		  ON o.tenant_id = c.tenant_id AND o.subscription_id = c.subscription_id
		 AND o.policy_id = c.policy_id AND o.ordinal = c.next_ordinal
		WHERE (
		        s.state = 'active'
		        OR (
		            s.state = 'cancelled'
		            AND o.status = 'processing'
		            AND EXISTS (
		                SELECT 1 FROM orders existing_order
		                WHERE existing_order.growth_occurrence_id = o.id
		            )
		        )
		      )
		  AND c.next_scheduled_at <= $1
		  AND (
		    o.id IS NULL
		    OR o.status IN ('pending','consent_blocked')
		    OR (o.status = 'retryable_failed' AND o.next_attempt_at <= $1)
		    OR (o.status = 'processing' AND o.lease_expires_at <= $1)
		  )
		ORDER BY c.next_scheduled_at, c.subscription_id
		LIMIT $2
	`, now, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var due []DueSchedule
	for rows.Next() {
		var item DueSchedule
		var unit string
		var version int
		var intervalCount int
		var ordinal int64
		var policy RecurrencePolicy
		err = rows.Scan(
			&item.TenantID, &item.SubscriptionID, &item.CustomerIdentityID, &item.PolicyID,
			&policy.Reference, &version, &unit, &intervalCount, &policy.TimeZone,
			&policy.Consent.MarketID, &policy.Consent.Locale, &policy.Consent.Purpose,
			&policy.FulfillmentContextOrderID, &policy.GeographyCatalogVersion,
			&item.Cursor.AnchorAt, &ordinal, &item.NextScheduledAt,
		)
		if err != nil {
			return nil, err
		}
		if ordinal < 1 {
			return nil, ErrCursorExhausted
		}
		policy.Version = version
		policy.IntervalUnit = IntervalUnit(unit)
		policy.IntervalCount = intervalCount
		if err = policy.Validate(); err != nil {
			return nil, err
		}
		item.Cursor.TenantID = item.TenantID
		item.Cursor.SubscriptionID = item.SubscriptionID
		item.Cursor.PolicyID = item.PolicyID
		item.Cursor.Policy = policy
		item.Cursor.NextOrdinal = uint64(ordinal)
		current, currentErr := item.Cursor.Current()
		if currentErr != nil {
			return nil, currentErr
		}
		if !current.ScheduledAt.Equal(item.NextScheduledAt.UTC()) {
			return nil, ErrOccurrenceConflict
		}
		due = append(due, item)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	return due, nil
}

// ClaimDue serializes workers through the Pricing-owned subscription lock,
// then locks the Growth cursor and occurrence. It returns the same occurrence
// identity for retries and never advances the cursor.
func (r *PostgresRepository) ClaimDue(ctx context.Context, item DueSchedule, workerID string, now, leaseExpiresAt time.Time) (Occurrence, bool, error) {
	if r == nil || r.DB == nil {
		return Occurrence{}, false, ErrPostgresRepositoryUnavailable
	}
	now = now.UTC()
	leaseExpiresAt = leaseExpiresAt.UTC()
	if strings.TrimSpace(workerID) == "" || !leaseExpiresAt.After(now) {
		return Occurrence{}, false, ErrInvalidOccurrenceFailure
	}
	tx, err := r.DB.Begin(ctx)
	if err != nil {
		return Occurrence{}, false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var customerID, state string
	err = tx.QueryRow(ctx, `
		SELECT customer_identity_id, state
		FROM service_subscriptions
		WHERE id = $1 AND tenant_id = $2
		FOR UPDATE
	`, item.SubscriptionID, item.TenantID).Scan(&customerID, &state)
	if errors.Is(err, pgx.ErrNoRows) {
		return Occurrence{}, false, ErrSubscriptionNotFound
	}
	if err != nil {
		return Occurrence{}, false, err
	}
	if state != "active" && state != "cancelled" {
		return Occurrence{}, false, nil
	}
	if customerID != item.CustomerIdentityID {
		return Occurrence{}, false, ErrSubscriptionOwnerMismatch
	}

	var policyID string
	var anchorAt, nextScheduledAt time.Time
	var ordinal int64
	err = tx.QueryRow(ctx, `
		SELECT policy_id, anchor_at, next_ordinal, next_scheduled_at
		FROM growth_schedule_cursors
		WHERE tenant_id = $1 AND subscription_id = $2
		FOR UPDATE
	`, item.TenantID, item.SubscriptionID).Scan(&policyID, &anchorAt, &ordinal, &nextScheduledAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Occurrence{}, false, ErrCursorNotFound
	}
	if err != nil {
		return Occurrence{}, false, err
	}
	if policyID != item.PolicyID || ordinal < 1 || !nextScheduledAt.Equal(item.NextScheduledAt) {
		return Occurrence{}, false, ErrOccurrenceConflict
	}
	if nextScheduledAt.After(now) {
		return Occurrence{}, false, nil
	}

	policy, err := loadGrowthPolicy(ctx, tx, item.TenantID, item.SubscriptionID, policyID)
	if err != nil {
		return Occurrence{}, false, err
	}
	cursor := ScheduleCursor{
		TenantID: item.TenantID, SubscriptionID: item.SubscriptionID, PolicyID: policyID,
		Policy: policy, AnchorAt: anchorAt, NextOrdinal: uint64(ordinal),
	}
	current, err := cursor.Current()
	if err != nil {
		return Occurrence{}, false, err
	}
	if state == "active" {
		id, idErr := newGrowthID()
		if idErr != nil {
			return Occurrence{}, false, idErr
		}
		_, err = tx.Exec(ctx, `
			INSERT INTO growth_occurrences (
				id, tenant_id, subscription_id, policy_id, ordinal,
				scheduled_at, idempotency_key, status, attempt_count
			) VALUES ($1,$2,$3,$4,$5,$6,$7,'pending',0)
			ON CONFLICT (tenant_id, subscription_id, policy_id, ordinal) DO NOTHING
		`, id, item.TenantID, item.SubscriptionID, policyID, ordinal, current.ScheduledAt, current.IdempotencyKey)
		if err != nil {
			return Occurrence{}, false, err
		}
	}

	var occurrence Occurrence
	var status string
	var orderID, lastErrorCode, leaseOwner *string
	var nextAttemptAt, storedLeaseExpiresAt *time.Time
	err = tx.QueryRow(ctx, `
		SELECT id, tenant_id, subscription_id, policy_id, ordinal, scheduled_at,
		       idempotency_key, status, order_id, attempt_count, next_attempt_at, last_error_code,
		       lease_owner, lease_expires_at
		FROM growth_occurrences
		WHERE tenant_id = $1 AND subscription_id = $2 AND policy_id = $3 AND ordinal = $4
		FOR UPDATE
	`, item.TenantID, item.SubscriptionID, policyID, ordinal).Scan(
		&occurrence.ID, &occurrence.TenantID, &occurrence.SubscriptionID, &occurrence.PolicyID,
		&occurrence.Ordinal, &occurrence.ScheduledAt, &occurrence.IdempotencyKey,
		&status, &orderID, &occurrence.AttemptCount, &nextAttemptAt, &lastErrorCode,
		&leaseOwner, &storedLeaseExpiresAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return Occurrence{}, false, ErrOccurrenceNotFound
	}
	if err != nil {
		return Occurrence{}, false, err
	}
	occurrence.Status = OccurrenceStatus(status)
	occurrence.OrderID = orderID
	occurrence.NextAttemptAt = nextAttemptAt
	occurrence.LastErrorCode = lastErrorCode
	occurrence.LeaseOwner = leaseOwner
	occurrence.LeaseExpiresAt = storedLeaseExpiresAt
	if state == "cancelled" {
		var hasCommittedOrder bool
		if err = tx.QueryRow(ctx, `
			SELECT EXISTS (SELECT 1 FROM orders WHERE growth_occurrence_id = $1)
		`, occurrence.ID).Scan(&hasCommittedOrder); err != nil {
			return Occurrence{}, false, err
		}
		if !hasCommittedOrder || occurrence.Status != OccurrenceProcessing {
			if err = tx.Commit(ctx); err != nil {
				return Occurrence{}, false, err
			}
			return occurrence, false, nil
		}
	}
	if occurrence.Status == OccurrenceCreated || occurrence.Status == OccurrenceTerminalFailed {
		if err = tx.Commit(ctx); err != nil {
			return Occurrence{}, false, err
		}
		return occurrence, false, nil
	}
	if occurrence.Status == OccurrenceRetryableFailed && nextAttemptAt != nil && nextAttemptAt.After(now) {
		if err = tx.Commit(ctx); err != nil {
			return Occurrence{}, false, err
		}
		return occurrence, false, nil
	}
	if occurrence.Status == OccurrenceProcessing && storedLeaseExpiresAt != nil && storedLeaseExpiresAt.After(now) {
		if err = tx.Commit(ctx); err != nil {
			return Occurrence{}, false, err
		}
		return occurrence, false, nil
	}
	if occurrence.Status == OccurrenceConsentBlocked {
		if err = tx.Commit(ctx); err != nil {
			return Occurrence{}, false, err
		}
		return occurrence, true, nil
	}
	err = tx.QueryRow(ctx, `
		UPDATE growth_occurrences
		SET status = 'processing',
		    attempt_count = attempt_count + CASE WHEN last_error_code = 'subscription_paused' THEN 0 ELSE 1 END,
		    next_attempt_at = NULL, last_attempt_at = $2, last_error_code = NULL,
		    lease_owner = $3, lease_expires_at = $4, updated_at = now()
		WHERE id = $1
		RETURNING attempt_count
	`, occurrence.ID, now, workerID, leaseExpiresAt).Scan(&occurrence.AttemptCount)
	if err != nil {
		return Occurrence{}, false, err
	}
	occurrence.Status = OccurrenceProcessing
	occurrence.NextAttemptAt = nil
	occurrence.LeaseOwner = &workerID
	occurrence.LeaseExpiresAt = &leaseExpiresAt
	if err = tx.Commit(ctx); err != nil {
		return Occurrence{}, false, err
	}
	return occurrence, true, nil
}

func (r *PostgresRepository) MarkFailure(
	ctx context.Context,
	tenantID, occurrenceID, workerID string,
	status OccurrenceStatus,
	errorCode string,
	nextAttemptAt *time.Time,
) error {
	if r == nil || r.DB == nil {
		return ErrPostgresRepositoryUnavailable
	}
	if strings.TrimSpace(tenantID) == "" || strings.TrimSpace(occurrenceID) == "" || strings.TrimSpace(workerID) == "" ||
		strings.TrimSpace(errorCode) == "" || len(errorCode) > 120 {
		return ErrInvalidOccurrenceFailure
	}
	switch status {
	case OccurrenceRetryableFailed:
		if nextAttemptAt == nil || !nextAttemptAt.After(time.Now()) {
			return ErrInvalidOccurrenceFailure
		}
	case OccurrenceTerminalFailed, OccurrenceConsentBlocked:
		if nextAttemptAt != nil {
			return ErrInvalidOccurrenceFailure
		}
	default:
		return ErrInvalidOccurrenceFailure
	}
	var next any
	if nextAttemptAt != nil {
		next = nextAttemptAt.UTC()
	}
	tag, err := r.DB.Exec(ctx, `
		UPDATE growth_occurrences
		SET status = $4, next_attempt_at = $5, last_error_code = $6,
		    lease_owner = NULL, lease_expires_at = NULL, updated_at = now()
		WHERE tenant_id = $1 AND id = $2 AND lease_owner = $3 AND status = 'processing'
	`, tenantID, occurrenceID, workerID, string(status), next, errorCode)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrOccurrenceNotFound
	}
	return nil
}

// ReleasePausedLease returns a claimed occurrence to pending when a Pricing
// pause transition won after the attempt began. It also handles a rapid resume
// before this method runs; cancellation and other terminal states are excluded.
func (r *PostgresRepository) ReleasePausedLease(ctx context.Context, tenantID, occurrenceID, workerID string) error {
	if r == nil || r.DB == nil {
		return ErrPostgresRepositoryUnavailable
	}
	if strings.TrimSpace(tenantID) == "" || strings.TrimSpace(occurrenceID) == "" || strings.TrimSpace(workerID) == "" {
		return ErrInvalidOccurrenceFailure
	}
	_, err := r.DB.Exec(ctx, `
		UPDATE growth_occurrences o
		SET status = 'pending', next_attempt_at = NULL,
		    last_error_code = 'subscription_paused',
		    lease_owner = NULL, lease_expires_at = NULL, updated_at = now()
		FROM service_subscriptions s
		WHERE o.tenant_id = $1 AND o.id = $2
		  AND o.lease_owner = $3 AND o.status = 'processing'
		  AND s.id = o.subscription_id AND s.tenant_id = o.tenant_id
		  AND s.state IN ('paused','active')
		  AND o.last_attempt_at IS NOT NULL
		  AND EXISTS (
		    SELECT 1 FROM service_subscription_transitions p
		    WHERE p.subscription_id = s.id AND p.tenant_id = s.tenant_id
		      AND p.from_state = 'active' AND p.to_state = 'paused'
		      AND p.created_at >= o.last_attempt_at
		  )
	`, tenantID, occurrenceID, workerID)
	return err
}



// RequeueConsentBlocked must be called only after the current consent policy
// has been re-read and consent.Require has succeeded for the exact stored scope.
func (r *PostgresRepository) RequeueConsentBlocked(ctx context.Context, tenantID, occurrenceID string) error {
	if r == nil || r.DB == nil {
		return ErrPostgresRepositoryUnavailable
	}
	tag, err := r.DB.Exec(ctx, `
		UPDATE growth_occurrences
		SET status = 'pending', last_error_code = NULL, updated_at = now()
		WHERE tenant_id = $1 AND id = $2 AND status = 'consent_blocked'
	`, tenantID, occurrenceID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrOccurrenceNotFound
	}
	return nil
}

// CompleteOccurrence binds the exact created order and advances the cursor in
// one transaction. A replay with the same order ID is a no-op.
func (r *PostgresRepository) CompleteOccurrence(
	ctx context.Context,
	tenantID, occurrenceID, workerID, orderID string,
	now time.Time,
) error {
	if r == nil || r.DB == nil {
		return ErrPostgresRepositoryUnavailable
	}
	if strings.TrimSpace(tenantID) == "" || strings.TrimSpace(occurrenceID) == "" || strings.TrimSpace(workerID) == "" ||
		strings.TrimSpace(orderID) == "" || now.IsZero() {
		return ErrOccurrenceConflict
	}
	now = now.UTC()
	tx, err := r.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var subscriptionID, customerID string
	err = tx.QueryRow(ctx, `
		SELECT s.id, s.customer_identity_id
		FROM service_subscriptions s
		JOIN growth_occurrences o ON o.subscription_id = s.id AND o.tenant_id = s.tenant_id
		WHERE o.id = $1 AND o.tenant_id = $2
		FOR UPDATE OF s
	`, occurrenceID, tenantID).Scan(&subscriptionID, &customerID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrOccurrenceNotFound
	}
	if err != nil {
		return err
	}

	var policyID string
	var anchorAt, oldNextAt time.Time
	var oldOrdinal int64
	err = tx.QueryRow(ctx, `
		SELECT policy_id, anchor_at, next_ordinal, next_scheduled_at
		FROM growth_schedule_cursors
		WHERE tenant_id = $1 AND subscription_id = $2
		FOR UPDATE
	`, tenantID, subscriptionID).Scan(&policyID, &anchorAt, &oldOrdinal, &oldNextAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrCursorNotFound
	}
	if err != nil {
		return err
	}

	var occurrence Occurrence
	var status string
	var existingOrderID, leaseOwner *string
	var leaseExpiresAt *time.Time
	err = tx.QueryRow(ctx, `
		SELECT id, policy_id, ordinal, scheduled_at, idempotency_key, status, order_id, lease_owner, lease_expires_at
		FROM growth_occurrences
		WHERE id = $1 AND tenant_id = $2
		FOR UPDATE
	`, occurrenceID, tenantID).Scan(
		&occurrence.ID, &occurrence.PolicyID, &occurrence.Ordinal,
		&occurrence.ScheduledAt, &occurrence.IdempotencyKey, &status, &existingOrderID, &leaseOwner, &leaseExpiresAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrOccurrenceNotFound
	}
	if err != nil {
		return err
	}
	if status == string(OccurrenceCreated) {
		if existingOrderID == nil || *existingOrderID != orderID {
			return ErrOccurrenceConflict
		}
		return tx.Commit(ctx)
	}
	if status == string(OccurrenceProcessing) &&
		(leaseOwner == nil || *leaseOwner != workerID || leaseExpiresAt == nil || !leaseExpiresAt.After(now)) {
		return ErrOccurrenceLeaseLost
	}
	if policyID != occurrence.PolicyID || oldOrdinal < 1 || uint64(oldOrdinal) != occurrence.Ordinal ||
		!oldNextAt.Equal(occurrence.ScheduledAt) || status != string(OccurrenceProcessing) {
		return ErrOccurrenceConflict
	}

	policy, err := loadGrowthPolicy(ctx, tx, tenantID, subscriptionID, policyID)
	if err != nil {
		return err
	}
	if oldOrdinal == int64(^uint64(0)>>1) {
		return ErrCursorExhausted
	}
	nextOrdinal := oldOrdinal + 1
	nextAt, err := policy.OccurrenceAt(anchorAt, nextOrdinal)
	if err != nil {
		return err
	}
	if !nextAt.After(oldNextAt) {
		return ErrOccurrenceConflict
	}

	tag, err := tx.Exec(ctx, `
		UPDATE growth_occurrences
		SET status = 'created', order_id = $4, next_attempt_at = NULL,
		    last_error_code = NULL, lease_owner = NULL, lease_expires_at = NULL, updated_at = $5
		WHERE id = $1 AND tenant_id = $2 AND lease_owner = $3 AND status = 'processing'
	`, occurrenceID, tenantID, workerID, orderID, now)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrOccurrenceNotFound
	}
	tag, err = tx.Exec(ctx, `
		UPDATE growth_schedule_cursors
		SET next_ordinal = $3, next_scheduled_at = $4, updated_at = $5
		WHERE tenant_id = $1 AND subscription_id = $2
	`, tenantID, subscriptionID, nextOrdinal, nextAt, now)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrCursorNotFound
	}
	return tx.Commit(ctx)
}

// skipPausedMissed advances only occurrences whose scheduled instant fell
// inside a completed pause interval and for which no occurrence record exists.
// Existing pending/retryable occurrences keep their identity across resume.
func (r *PostgresRepository) skipPausedMissed(ctx context.Context, now time.Time, limit int) error {
	rows, err := r.DB.Query(ctx, `
		SELECT c.tenant_id, c.subscription_id, c.next_ordinal, c.next_scheduled_at
		FROM growth_schedule_cursors c
		JOIN service_subscriptions s
		  ON s.id = c.subscription_id AND s.tenant_id = c.tenant_id
		LEFT JOIN growth_occurrences o
		  ON o.tenant_id = c.tenant_id AND o.subscription_id = c.subscription_id
		 AND o.policy_id = c.policy_id AND o.ordinal = c.next_ordinal
		WHERE s.state = 'active' AND c.next_scheduled_at <= $1 AND o.id IS NULL
		ORDER BY c.next_scheduled_at, c.subscription_id
		LIMIT $2
	`, now.UTC(), limit)
	if err != nil {
		return err
	}
	type candidate struct {
		tenantID, subscriptionID string
		ordinal int64
		scheduledAt time.Time
	}
	var candidates []candidate
	for rows.Next() {
		var item candidate
		if err = rows.Scan(&item.tenantID, &item.subscriptionID, &item.ordinal, &item.scheduledAt); err != nil {
			rows.Close()
			return err
		}
		candidates = append(candidates, item)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, item := range candidates {
		if err = r.skipPausedMissedOne(ctx, item.tenantID, item.subscriptionID, item.ordinal, item.scheduledAt); err != nil {
			return err
		}
	}
	return nil
}

func (r *PostgresRepository) skipPausedMissedOne(ctx context.Context, tenantID, subscriptionID string, expectedOrdinal int64, expectedAt time.Time) error {
	tx, err := r.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var state string
	err = tx.QueryRow(ctx, `
		SELECT state FROM service_subscriptions
		WHERE id = $1 AND tenant_id = $2
		FOR UPDATE
	`, subscriptionID, tenantID).Scan(&state)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if state != "active" {
		return nil
	}

	var policyID string
	var anchorAt, nextAt time.Time
	var ordinal int64
	err = tx.QueryRow(ctx, `
		SELECT policy_id, anchor_at, next_ordinal, next_scheduled_at
		FROM growth_schedule_cursors
		WHERE tenant_id = $1 AND subscription_id = $2
		FOR UPDATE
	`, tenantID, subscriptionID).Scan(&policyID, &anchorAt, &ordinal, &nextAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrCursorNotFound
	}
	if err != nil {
		return err
	}
	if ordinal != expectedOrdinal || !nextAt.Equal(expectedAt) {
		return nil
	}

	var occurrenceExists bool
	if err = tx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM growth_occurrences
			WHERE tenant_id = $1 AND subscription_id = $2 AND policy_id = $3 AND ordinal = $4
		)
	`, tenantID, subscriptionID, policyID, ordinal).Scan(&occurrenceExists); err != nil {
		return err
	}
	if occurrenceExists {
		return nil
	}

	var pausedAt, resumedAt time.Time
	err = tx.QueryRow(ctx, `
		SELECT p.created_at, r.created_at
		FROM service_subscription_transitions p
		JOIN service_subscription_transitions r
		  ON r.subscription_id = p.subscription_id AND r.tenant_id = p.tenant_id
		WHERE p.subscription_id = $1 AND p.tenant_id = $2
		  AND p.from_state = 'active' AND p.to_state = 'paused'
		  AND r.from_state = 'paused' AND r.to_state = 'active'
		  AND p.created_at <= $3 AND r.created_at > $3
		  AND NOT EXISTS (
		    SELECT 1 FROM service_subscription_transitions x
		    WHERE x.subscription_id = p.subscription_id AND x.tenant_id = p.tenant_id
		      AND x.created_at > p.created_at AND x.created_at < r.created_at
		  )
		ORDER BY r.created_at DESC
		LIMIT 1
	`, subscriptionID, tenantID, nextAt).Scan(&pausedAt, &resumedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}

	policy, err := loadGrowthPolicy(ctx, tx, tenantID, subscriptionID, policyID)
	if err != nil {
		return err
	}
	cursor := ScheduleCursor{
		TenantID: tenantID, SubscriptionID: subscriptionID, PolicyID: policyID,
		Policy: policy, AnchorAt: anchorAt, NextOrdinal: uint64(ordinal),
	}
	nextOrdinal, nextScheduledAt, err := cursor.FirstOrdinalAfter(resumedAt)
	if err != nil {
		return err
	}
	if nextOrdinal <= uint64(ordinal) {
		return ErrOccurrenceConflict
	}

	skipID, err := newGrowthID()
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO growth_occurrence_skips (
			id, tenant_id, subscription_id, policy_id,
			from_ordinal, to_ordinal, from_scheduled_at, to_scheduled_at,
			paused_at, resumed_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
	`, skipID, tenantID, subscriptionID, policyID, ordinal, int64(nextOrdinal),
		nextAt, nextScheduledAt, pausedAt, resumedAt)
	if err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `
		UPDATE growth_schedule_cursors
		SET next_ordinal = $3, next_scheduled_at = $4
		WHERE tenant_id = $1 AND subscription_id = $2
		  AND next_ordinal = $5 AND next_scheduled_at = $6
	`, tenantID, subscriptionID, int64(nextOrdinal), nextScheduledAt, ordinal, nextAt)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrOccurrenceConflict
	}
	return tx.Commit(ctx)
}



func loadGrowthPolicy(ctx context.Context, tx pgx.Tx, tenantID, subscriptionID, policyID string) (RecurrencePolicy, error) {
	var policy RecurrencePolicy
	var version int
	var unit string
	err := tx.QueryRow(ctx, `
		SELECT policy_reference, policy_version, interval_unit, interval_count,
		       time_zone, consent_market_id, consent_locale, consent_purpose
		FROM growth_recurrence_policies
		WHERE id = $1 AND tenant_id = $2 AND subscription_id = $3
	`, policyID, tenantID, subscriptionID).Scan(
		&policy.Reference, &version, &unit, &policy.IntervalCount, &policy.TimeZone,
		&policy.Consent.MarketID, &policy.Consent.Locale, &policy.Consent.Purpose,
	)
	if err != nil {
		return RecurrencePolicy{}, err
	}
	policy.Version = version
	policy.IntervalUnit = IntervalUnit(unit)
	if err = policy.Validate(); err != nil {
		return RecurrencePolicy{}, err
	}
	return policy, nil
}

func newGrowthID() (string, error) {
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		return "", fmt.Errorf("generate growth identifier: %w", err)
	}
	return hex.EncodeToString(value[:]), nil
}
