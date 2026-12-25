package marketplace

import (
	"reflect"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

var (
	ErrEscrowPolicyUnavailable   = errors.New("versioned escrow policy or explicit ledger mapping is unavailable")
	ErrEscrowProviderUnavailable = errors.New("escrow authorization provider is not configured")
	ErrEscrowIdempotencyConflict = errors.New("escrow idempotency key reused for a different request")
	ErrEscrowHoldNotFound        = errors.New("escrow hold not found")
	ErrEscrowStateConflict       = errors.New("invalid escrow hold state transition")
	ErrEscrowApprovalRequired    = errors.New("customer order-completion approval is required before escrow release")
	ErrEscrowExpiryNotConfigured = errors.New("escrow expiry is not configured by the policy snapshot")
	ErrEscrowAuthorizationFailed = errors.New("escrow authorization was declined")
)

type EscrowPolicy struct {
	Version    string
	MarketCode string
	Currency   string
	ExpiresAt  *time.Time
}

type EscrowPolicyResolver interface {
	ResolveEscrowPolicy(context.Context, string, string, string) (EscrowPolicy, error)
}

type EscrowPolicyResolverFunc func(context.Context, string, string, string) (EscrowPolicy, error)

func (f EscrowPolicyResolverFunc) ResolveEscrowPolicy(ctx context.Context, tenantID, marketCode, currency string) (EscrowPolicy, error) {
	return f(ctx, tenantID, marketCode, currency)
}

type escrowPolicySnapshot struct {
	Version           string     `json:"version"`
	MarketCode        string     `json:"market_code"`
	Currency          string     `json:"currency"`
	ExpiresAt         *time.Time `json:"expires_at,omitempty"`
	LedgerMappingID   string     `json:"ledger_mapping_id"`
	DebitAccountCode  string     `json:"debit_account_code"`
	CreditAccountCode string     `json:"credit_account_code"`
	ValueClass        string     `json:"value_class"`
}

type EscrowHold struct {
	ID                 string          `json:"id"`
	TenantID           string          `json:"tenant_id"`
	OrderID            string          `json:"order_id"`
	PaymentOperationID string          `json:"payment_operation_id"`
	MarketCode         string          `json:"market_code"`
	AmountMinor        int64           `json:"amount_minor"`
	Currency           string          `json:"currency"`
	IdempotencyKey     string          `json:"-"`
	PolicyVersion      string          `json:"policy_version"`
	ExpiresAt          *time.Time      `json:"expires_at,omitempty"`
	Status             string          `json:"status"`
	ProviderReference  string          `json:"provider_reference,omitempty"`
	HoldJournalID      string          `json:"hold_journal_id,omitempty"`
	ReversalJournalID  string          `json:"reversal_journal_id,omitempty"`
	CreatedAt          time.Time       `json:"created_at"`
	UpdatedAt          time.Time       `json:"updated_at"`
	PolicySnapshot     json.RawMessage `json:"-"`
}

const escrowHoldSelect = `
	SELECT id,tenant_id,order_id,payment_operation_id,market_code,amount_minor,currency,
		idempotency_key,policy_version,policy_snapshot,expires_at,status,provider_reference,
		hold_journal_id,reversal_journal_id,created_at,updated_at
	FROM escrow_holds
`

func scanEscrowHold(row pgx.Row) (EscrowHold, error) {
	var hold EscrowHold
	var expiresAt *time.Time
	var providerReference, holdJournalID, reversalJournalID *string
	err := row.Scan(
		&hold.ID, &hold.TenantID, &hold.OrderID, &hold.PaymentOperationID,
		&hold.MarketCode, &hold.AmountMinor, &hold.Currency, &hold.IdempotencyKey,
		&hold.PolicyVersion, &hold.PolicySnapshot, &expiresAt, &hold.Status,
		&providerReference, &holdJournalID, &reversalJournalID,
		&hold.CreatedAt, &hold.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return EscrowHold{}, ErrEscrowHoldNotFound
	}
	if err != nil {
		return EscrowHold{}, err
	}
	hold.ExpiresAt = expiresAt
	if providerReference != nil {
		hold.ProviderReference = *providerReference
	}
	if holdJournalID != nil {
		hold.HoldJournalID = *holdJournalID
	}
	if reversalJournalID != nil {
		hold.ReversalJournalID = *reversalJournalID
	}
	return hold, nil
}

func (s *Store) loadEscrowHold(ctx context.Context, holdID string) (EscrowHold, error) {
	return scanEscrowHold(s.DB.QueryRow(ctx, escrowHoldSelect+` WHERE id=$1`, strings.TrimSpace(holdID)))
}

func insertEscrowHoldEventTx(
	ctx context.Context,
	tx pgx.Tx,
	holdID, tenantID, eventKey, eventType, fromStatus, toStatus string,
	details any,
) error {
	detailsJSON, err := json.Marshal(details)
	if err != nil {
		return err
	}
	eventID, err := newID()
	if err != nil {
		return err
	}
	var fromValue, toValue any
	if fromStatus != "" {
		fromValue = fromStatus
	}
	if toStatus != "" {
		toValue = toStatus
	}
	tag, err := tx.Exec(ctx, `
		INSERT INTO escrow_hold_events
			(id,hold_id,tenant_id,event_key,event_type,from_status,to_status,details)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8)
		ON CONFLICT(hold_id,event_key) DO NOTHING
	`, eventID, holdID, tenantID, eventKey, eventType, fromValue, toValue, detailsJSON)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		var existingType string
		var existingFrom, existingTo *string
		var existingDetails []byte
		if err = tx.QueryRow(ctx, `
			SELECT event_type,from_status,to_status,details FROM escrow_hold_events
			WHERE hold_id=$1 AND event_key=$2
		`, holdID, eventKey).Scan(&existingType, &existingFrom, &existingTo, &existingDetails); err != nil {
			return err
		}
		existingFromValue, existingToValue := "", ""
		if existingFrom != nil {
			existingFromValue = *existingFrom
		}
		if existingTo != nil {
			existingToValue = *existingTo
		}
		var existingValue, requestedValue any
		if json.Unmarshal(existingDetails, &existingValue) != nil ||
			json.Unmarshal(detailsJSON, &requestedValue) != nil ||
			existingType != eventType || existingFromValue != fromStatus ||
			existingToValue != toStatus || !reflect.DeepEqual(existingValue, requestedValue) {
			return ErrEscrowStateConflict
		}
	}
	return nil
}

func escrowRequestHash(tenantID, orderID, operationID string, source orderPaymentSource, snapshot escrowPolicySnapshot) [32]byte {
	payload, _ := json.Marshal(struct {
		TenantID    string               `json:"tenant_id"`
		OrderID     string               `json:"order_id"`
		OperationID string               `json:"operation_id"`
		AmountMinor int64                `json:"amount_minor"`
		Currency    string               `json:"currency"`
		MarketCode  string               `json:"market_code"`
		Policy      escrowPolicySnapshot `json:"policy"`
	}{
		TenantID: tenantID, OrderID: orderID, OperationID: operationID,
		AmountMinor: source.AmountMinor, Currency: source.Currency,
		MarketCode: source.MarketCode, Policy: snapshot,
	})
	return sha256.Sum256(payload)
}

type EscrowService struct {
	Store          *Store
	PolicyResolver EscrowPolicyResolver
	Provider       PaymentProvider
	ProviderCode   string
	Now            func() time.Time
}

func (s *EscrowService) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

// CreateHold records an order-scoped authorization and immutable policy
// snapshot, then invokes only the provider-neutral Authorize operation. It
// never captures, transfers or moves funds. An idempotent replay never calls
// the provider again; unknown outcomes require reconciliation.
func (s *EscrowService) CreateHold(
	ctx context.Context,
	actor Actor,
	orderID, idempotencyKey string,
) (EscrowHold, bool, error) {
	if s == nil || s.Store == nil {
		return EscrowHold{}, false, ErrEscrowPolicyUnavailable
	}
	idempotencyKey = strings.TrimSpace(idempotencyKey)
	if idempotencyKey == "" || len(idempotencyKey) > 200 {
		return EscrowHold{}, false, ErrEscrowIdempotencyConflict
	}

	tx, err := s.Store.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return EscrowHold{}, false, err
	}
	defer tx.Rollback(ctx)

	op, created, source, err := s.Store.beginOrderPaymentAuthorizationTx(
		ctx, tx, actor, orderID, s.ProviderCode, idempotencyKey,
	)
	if err != nil {
		return EscrowHold{}, false, err
	}
	existing, err := scanEscrowHold(tx.QueryRow(ctx, escrowHoldSelect+`
		WHERE tenant_id=$1 AND idempotency_key=$2 FOR UPDATE
	`, source.TenantID, idempotencyKey))
	if err == nil {
		if existing.OrderID != source.OrderID || existing.PaymentOperationID != op.ID {
			return EscrowHold{}, false, ErrEscrowIdempotencyConflict
		}
		if existing.Status != "requested" {
			if err = tx.Commit(ctx); err != nil {
				return EscrowHold{}, false, err
			}
			return existing, false, nil
		}
		if !orderEscrowStatusEligible(source.Status) {
			if err = tx.Commit(ctx); err != nil {
				return EscrowHold{}, false, err
			}
			persistCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			_, persistErr := s.Store.RecordPaymentOutcome(
				persistCtx, op.ID, "failed", "", "order_no_longer_eligible_before_authorization",
			)
			hold, _, _, stateErr := s.persistedAuthorizationOutcome(persistCtx, op.ID, existing.ID)
			cancel()
			if stateErr != nil {
				return EscrowHold{}, false, stateErr
			}
			if persistErr != nil {
				return hold, false, fmt.Errorf("%w: persist cancelled authorization: %v", ErrOrderPaymentSourceIneligible, persistErr)
			}
			return hold, false, ErrOrderPaymentSourceIneligible
		}
		if s.Provider == nil || !validPaymentProviderCode(strings.ToLower(strings.TrimSpace(s.ProviderCode))) {
			return EscrowHold{}, false, ErrEscrowProviderUnavailable
		}
		if err = tx.Commit(ctx); err != nil {
			return EscrowHold{}, false, err
		}
		return s.authorizeEscrowHold(ctx, op.ID, op.IdempotencyKey, source, existing.ID, false)
	}
	if !errors.Is(err, ErrEscrowHoldNotFound) {
		return EscrowHold{}, false, err
	}
	if !orderEscrowStatusEligible(source.Status) {
		return EscrowHold{}, false, ErrOrderPaymentSourceIneligible
	}
	if !created {
		return EscrowHold{}, false, ErrEscrowIdempotencyConflict
	}
	if s.PolicyResolver == nil {
		return EscrowHold{}, false, ErrEscrowPolicyUnavailable
	}
	if s.Provider == nil || !validPaymentProviderCode(strings.ToLower(strings.TrimSpace(s.ProviderCode))) {
		return EscrowHold{}, false, ErrEscrowProviderUnavailable
	}

	policy, err := s.PolicyResolver.ResolveEscrowPolicy(ctx, source.TenantID, source.MarketCode, source.Currency)
	if err != nil {
		return EscrowHold{}, false, fmt.Errorf("%w: %v", ErrEscrowPolicyUnavailable, err)
	}
	policy.Version = strings.TrimSpace(policy.Version)
	policy.MarketCode = strings.ToUpper(strings.TrimSpace(policy.MarketCode))
	policy.Currency = strings.ToUpper(strings.TrimSpace(policy.Currency))
	// PostgreSQL timestamptz stores microsecond precision. Normalize before
	// serializing the immutable policy snapshot so its JSON timestamp and the
	// expires_at column represent the exact same instant.
	if policy.ExpiresAt != nil {
		normalizedExpiry := policy.ExpiresAt.UTC().Truncate(time.Microsecond)
		policy.ExpiresAt = &normalizedExpiry
	}
	if policy.Version == "" || len(policy.Version) > 120 ||
		policy.MarketCode != source.MarketCode || policy.Currency != source.Currency ||
		(policy.ExpiresAt != nil && !policy.ExpiresAt.After(s.now())) {
		return EscrowHold{}, false, ErrEscrowPolicyUnavailable
	}

	mapping, err := ResolveFinanceLedgerAccountMappingTx(
		ctx, tx, source.TenantID, source.MarketCode, source.Currency, "escrow", "cash",
	)
	if errors.Is(err, ErrFinanceLedgerAccountMappingNotFound) || errors.Is(err, ErrFinanceLedgerAccountMappingUnavailable) {
		return EscrowHold{}, false, ErrEscrowPolicyUnavailable
	}
	if err != nil {
		return EscrowHold{}, false, err
	}
	snapshot := escrowPolicySnapshot{
		Version: policy.Version, MarketCode: policy.MarketCode, Currency: policy.Currency,
		ExpiresAt: policy.ExpiresAt, LedgerMappingID: mapping.ID,
		DebitAccountCode: mapping.DebitAccountCode, CreditAccountCode: mapping.CreditAccountCode,
		ValueClass: mapping.ValueClass,
	}
	snapshotJSON, err := json.Marshal(snapshot)
	if err != nil {
		return EscrowHold{}, false, err
	}
	requestHash := escrowRequestHash(source.TenantID, source.OrderID, op.ID, source, snapshot)
	holdID, err := newID()
	if err != nil {
		return EscrowHold{}, false, err
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO escrow_holds
			(id,tenant_id,order_id,payment_operation_id,market_code,amount_minor,currency,
			 idempotency_key,request_hash,policy_version,policy_snapshot,expires_at,status)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,'requested')
	`, holdID, source.TenantID, source.OrderID, op.ID, source.MarketCode,
		source.AmountMinor, source.Currency, idempotencyKey, requestHash[:],
		policy.Version, snapshotJSON, policy.ExpiresAt)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			if pgErr.ConstraintName == "escrow_holds_one_active_per_order_idx" {
				return EscrowHold{}, false, ErrEscrowStateConflict
			}
			if strings.Contains(pgErr.ConstraintName, "idempotency") ||
				pgErr.ConstraintName == "escrow_holds_payment_operation_id_key" {
				return EscrowHold{}, false, ErrEscrowIdempotencyConflict
			}
		}
		return EscrowHold{}, false, err
	}
	if err = insertEscrowHoldEventTx(ctx, tx, holdID, source.TenantID,
		"requested", "requested", "", "requested",
		map[string]string{"policy_version": policy.Version, "payment_operation_id": op.ID}); err != nil {
		return EscrowHold{}, false, err
	}
	if err = tx.Commit(ctx); err != nil {
		return EscrowHold{}, false, err
	}
	return s.authorizeEscrowHold(ctx, op.ID, op.IdempotencyKey, source, holdID, true)
}

func (s *EscrowService) authorizeEscrowHold(
	ctx context.Context,
	operationID, idempotencyKey string,
	source orderPaymentSource,
	holdID string,
	created bool,
) (EscrowHold, bool, error) {
	result, providerErr := s.Provider.Authorize(ctx, PaymentRequest{
		IdempotencyKey: idempotencyKey, AmountMinor: source.AmountMinor,
		Currency: source.Currency, Reference: source.OrderID,
	})
	if providerErr != nil {
		persistCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_, persistErr := s.Store.RecordPaymentOutcome(persistCtx, operationID, "unknown", "", "provider_outcome_unknown")
		hold, paymentStatus, externalReference, stateErr := s.persistedAuthorizationOutcome(persistCtx, operationID, holdID)
		cancel()
		if stateErr == nil {
			if resolved, resolvedErr := escrowPersistedOutcomeResolved(hold, paymentStatus, externalReference); resolved {
				return hold, created, resolvedErr
			}
		}
		if persistErr != nil {
			return hold, created, fmt.Errorf("%w: persist unknown provider outcome: %v", ErrProviderOutcomeUnknown, persistErr)
		}
		if stateErr != nil {
			return EscrowHold{}, created, stateErr
		}
		return hold, created, ErrProviderOutcomeUnknown
	}

	status := result.Status
	if status != "succeeded" && status != "failed" {
		status = "unknown"
	}
	if status == "succeeded" && strings.TrimSpace(result.ExternalReference) == "" {
		status = "unknown"
	}
	persistCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	_, outcomeErr := s.Store.RecordPaymentOutcome(persistCtx, operationID, status, result.ExternalReference, result.FailureCode)
	if outcomeErr != nil {
		_, fallbackErr := s.Store.RecordPaymentOutcome(
			persistCtx, operationID, "unknown", result.ExternalReference, "provider_outcome_persistence_failed",
		)
		hold, paymentStatus, externalReference, stateErr := s.persistedAuthorizationOutcome(persistCtx, operationID, holdID)
		cancel()
		if stateErr == nil {
			if resolved, resolvedErr := escrowPersistedOutcomeResolved(hold, paymentStatus, externalReference); resolved {
				return hold, created, resolvedErr
			}
		}
		if fallbackErr == nil {
			if stateErr != nil {
				return EscrowHold{}, created, stateErr
			}
			return hold, created, ErrProviderOutcomeUnknown
		}
		return hold, created, fmt.Errorf(
			"%w: persist provider outcome: %v; persist unknown fallback: %v",
			ErrProviderOutcomeUnknown, outcomeErr, fallbackErr,
		)
	}
	hold, loadErr := s.Store.loadEscrowHold(persistCtx, holdID)
	cancel()
	if loadErr != nil {
		return EscrowHold{}, created, loadErr
	}
	if status == "unknown" {
		return hold, created, ErrProviderOutcomeUnknown
	}
	if status == "failed" {
		return hold, created, ErrEscrowAuthorizationFailed
	}
	return hold, created, nil
}

func (s *EscrowService) persistedAuthorizationOutcome(
	ctx context.Context,
	operationID, holdID string,
) (EscrowHold, string, string, error) {
	hold, err := s.Store.loadEscrowHold(ctx, holdID)
	if err != nil {
		return EscrowHold{}, "", "", err
	}
	var status, externalReference string
	err = s.Store.DB.QueryRow(ctx, `
		SELECT status, COALESCE(external_reference, '')
		FROM payment_operations WHERE id=$1
	`, operationID).Scan(&status, &externalReference)
	if errors.Is(err, pgx.ErrNoRows) {
		return EscrowHold{}, "", "", ErrPaymentOperationNotFound
	}
	if err != nil {
		return EscrowHold{}, "", "", err
	}
	return hold, status, externalReference, nil
}

func escrowPersistedOutcomeResolved(hold EscrowHold, paymentStatus, externalReference string) (bool, error) {
	if paymentStatus == "succeeded" && hold.Status == "held" && hold.ProviderReference == externalReference {
		return true, nil
	}
	if paymentStatus == "failed" && hold.Status == "failed" {
		return true, ErrEscrowAuthorizationFailed
	}
	return false, nil
}

// RequestRelease is allowed only after the order is completed and its existing
// customer approval record is present. It posts an immutable compensating
// journal reversal; it never invokes Capture or transfers funds.
func (s *EscrowService) RequestRelease(ctx context.Context, actor Actor, holdID string) (EscrowHold, error) {
	if s == nil || s.Store == nil || actor.Role != RoleCustomer || actor.SubjectID == "" || actor.TenantID == "" {
		return EscrowHold{}, ErrForbidden
	}
	initial, err := s.Store.loadEscrowHold(ctx, holdID)
	if err != nil {
		return EscrowHold{}, err
	}
	if initial.TenantID != actor.TenantID {
		return EscrowHold{}, ErrForbidden
	}
	tx, err := s.Store.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return EscrowHold{}, err
	}
	defer tx.Rollback(ctx)

	if err = requireActiveMembershipTx(ctx, tx, actor); err != nil {
		return EscrowHold{}, err
	}

	var customerID, orderStatus string
	err = tx.QueryRow(ctx, `
		SELECT customer_id,status FROM orders
		WHERE id=$1 AND tenant_id=$2 FOR UPDATE
	`, initial.OrderID, initial.TenantID).Scan(&customerID, &orderStatus)
	if errors.Is(err, pgx.ErrNoRows) {
		return EscrowHold{}, ErrOrderNotFound
	}
	if err != nil {
		return EscrowHold{}, err
	}
	if Authorize(actor, Resource{TenantID: initial.TenantID, OwnerID: customerID}, ActionOrderApproveCompletion) != nil {
		return EscrowHold{}, ErrForbidden
	}
	if orderStatus != "completed" {
		return EscrowHold{}, ErrInvalidTransition
	}
	approval, err := loadOrderCompletionApproval(ctx, tx, initial.OrderID)
	if err != nil {
		return EscrowHold{}, err
	}
	if approval == nil {
		return EscrowHold{}, ErrEscrowApprovalRequired
	}
	var approvedBy string
	if err = tx.QueryRow(ctx, `
		SELECT customer_identity_id FROM order_completion_approvals WHERE order_id=$1
	`, initial.OrderID).Scan(&approvedBy); err != nil {
		return EscrowHold{}, err
	}
	if approvedBy != actor.SubjectID {
		return EscrowHold{}, ErrForbidden
	}

	hold, err := scanEscrowHold(tx.QueryRow(ctx, escrowHoldSelect+`
		WHERE id=$1 AND tenant_id=$2 FOR UPDATE
	`, holdID, actor.TenantID))
	if err != nil {
		return EscrowHold{}, err
	}
	if hold.Status == "released" {
		if err = tx.Commit(ctx); err != nil {
			return EscrowHold{}, err
		}
		return hold, nil
	}
	if hold.Status != "held" || hold.HoldJournalID == "" {
		return EscrowHold{}, ErrEscrowStateConflict
	}
	details := map[string]string{
		"approval_order_id": approval.OrderID,
		"approved_at": approval.ApprovedAt.UTC().Format(time.RFC3339Nano),
		"policy_version": hold.PolicyVersion,
	}
	if err = insertEscrowHoldEventTx(ctx, tx, hold.ID, hold.TenantID,
		"release-requested", "release_requested", "held", "release_requested", details); err != nil {
		return EscrowHold{}, err
	}
	reversal, err := s.Store.reverseJournalTx(ctx, tx,
		"escrow-hold:"+hold.ID+":release", hold.HoldJournalID,
		"Escrow hold released after customer completion approval")
	if err != nil {
		return EscrowHold{}, err
	}
	if _, err = tx.Exec(ctx, `
		UPDATE escrow_holds SET status='released',reversal_journal_id=$2,updated_at=now()
		WHERE id=$1 AND status='held'
	`, hold.ID, reversal.ID); err != nil {
		return EscrowHold{}, err
	}
	if err = insertEscrowHoldEventTx(ctx, tx, hold.ID, hold.TenantID,
		"released", "released", "release_requested", "released", details); err != nil {
		return EscrowHold{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return EscrowHold{}, err
	}
	return s.Store.loadEscrowHold(ctx, hold.ID)
}

// Expire reverses the internal hold journal only at the exact timestamp stored
// in the immutable policy snapshot. It does not imply that a payment provider
// released or returned funds.
func (s *EscrowService) Expire(ctx context.Context, holdID string) (EscrowHold, error) {
	if s == nil || s.Store == nil {
		return EscrowHold{}, ErrEscrowPolicyUnavailable
	}
	initial, err := s.Store.loadEscrowHold(ctx, holdID)
	if err != nil {
		return EscrowHold{}, err
	}
	tx, err := s.Store.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return EscrowHold{}, err
	}
	defer tx.Rollback(ctx)

	var orderID string
	err = tx.QueryRow(ctx, `
		SELECT id FROM orders WHERE id=$1 AND tenant_id=$2 FOR UPDATE
	`, initial.OrderID, initial.TenantID).Scan(&orderID)
	if errors.Is(err, pgx.ErrNoRows) {
		return EscrowHold{}, ErrOrderNotFound
	}
	if err != nil {
		return EscrowHold{}, err
	}
	hold, err := scanEscrowHold(tx.QueryRow(ctx, escrowHoldSelect+`
		WHERE id=$1 AND tenant_id=$2 FOR UPDATE
	`, holdID, initial.TenantID))
	if err != nil {
		return EscrowHold{}, err
	}
	if hold.Status == "expired" {
		if err = tx.Commit(ctx); err != nil {
			return EscrowHold{}, err
		}
		return hold, nil
	}
	if hold.Status != "held" || hold.HoldJournalID == "" {
		return EscrowHold{}, ErrEscrowStateConflict
	}
	if hold.ExpiresAt == nil {
		return EscrowHold{}, ErrEscrowExpiryNotConfigured
	}
	if s.now().Before(*hold.ExpiresAt) {
		return EscrowHold{}, ErrEscrowStateConflict
	}
	approval, err := loadOrderCompletionApproval(ctx, tx, hold.OrderID)
	if err != nil {
		return EscrowHold{}, err
	}
	if approval != nil {
		return EscrowHold{}, ErrEscrowStateConflict
	}
	details := map[string]string{"policy_version": hold.PolicyVersion, "expires_at": hold.ExpiresAt.UTC().Format(time.RFC3339Nano)}
	if err = insertEscrowHoldEventTx(ctx, tx, hold.ID, hold.TenantID,
		"expiry-requested", "expiry_requested", "held", "expiry_requested", details); err != nil {
		return EscrowHold{}, err
	}
	reversal, err := s.Store.reverseJournalTx(ctx, tx,
		"escrow-hold:"+hold.ID+":expiry", hold.HoldJournalID,
		"Escrow hold expired under explicit policy timestamp")
	if err != nil {
		return EscrowHold{}, err
	}
	if _, err = tx.Exec(ctx, `
		UPDATE escrow_holds SET status='expired',reversal_journal_id=$2,updated_at=now()
		WHERE id=$1 AND status='held'
	`, hold.ID, reversal.ID); err != nil {
		return EscrowHold{}, err
	}
	if err = insertEscrowHoldEventTx(ctx, tx, hold.ID, hold.TenantID,
		"expired", "expired", "expiry_requested", "expired", details); err != nil {
		return EscrowHold{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return EscrowHold{}, err
	}
	return s.Store.loadEscrowHold(ctx, hold.ID)
}

func (s *Store) syncEscrowHoldOutcomeTx(
	ctx context.Context,
	tx pgx.Tx,
	operationID, status, externalReference, failureCode string,
) error {
	// Only authorize operations can own escrow holds. Legacy capture/refund
	// operations remain valid in test schemas and installations that do not
	// install the escrow migration.
	var operationType string
	if err := tx.QueryRow(ctx, `
		SELECT operation_type FROM payment_operations WHERE id=$1
	`, operationID).Scan(&operationType); err != nil {
		return err
	}
	if operationType != "authorize" {
		return nil
	}

	hold, err := scanEscrowHold(tx.QueryRow(ctx, escrowHoldSelect+`
		WHERE payment_operation_id=$1 FOR UPDATE
	`, operationID))
	if errors.Is(err, ErrEscrowHoldNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if (hold.Status == "held" || hold.Status == "released" || hold.Status == "expired") &&
		status == "succeeded" && hold.ProviderReference == externalReference {
		return nil
	}
	if hold.Status == "failed" && status == "failed" && hold.ProviderReference == externalReference {
		return nil
	}
	if hold.Status == "unknown" && status == "unknown" && hold.ProviderReference == externalReference {
		return nil
	}
	if hold.Status != "requested" && hold.Status != "unknown" {
		return ErrEscrowStateConflict
	}

	switch status {
	case "succeeded":
		if strings.TrimSpace(externalReference) == "" {
			return ErrPaymentStateConflict
		}
		var snapshot escrowPolicySnapshot
		if err = json.Unmarshal(hold.PolicySnapshot, &snapshot); err != nil {
			return ErrEscrowPolicyUnavailable
		}
		if snapshot.Version != hold.PolicyVersion || snapshot.MarketCode != hold.MarketCode ||
			snapshot.Currency != hold.Currency || snapshot.DebitAccountCode == "" ||
			snapshot.CreditAccountCode == "" || snapshot.LedgerMappingID == "" {
			return ErrEscrowPolicyUnavailable
		}
		journal, journalErr := s.postJournalTx(ctx, tx,
			"escrow-hold:"+hold.ID+":held", hold.Currency, "Escrow authorization hold",
			[]JournalLine{
				{AccountCode: snapshot.DebitAccountCode, Side: "debit", AmountMinor: hold.AmountMinor, Currency: hold.Currency},
				{AccountCode: snapshot.CreditAccountCode, Side: "credit", AmountMinor: hold.AmountMinor, Currency: hold.Currency},
			},
		)
		if journalErr != nil {
			return journalErr
		}
		details := map[string]string{"payment_operation_id": operationID, "provider_reference": externalReference, "policy_version": hold.PolicyVersion}
		if err = insertEscrowHoldEventTx(ctx, tx, hold.ID, hold.TenantID,
			"payment-outcome-authorized", "authorized", hold.Status, "authorized", details); err != nil {
			return err
		}
		if err = insertEscrowHoldEventTx(ctx, tx, hold.ID, hold.TenantID,
			"payment-outcome-held", "held", "authorized", "held", details); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `
			UPDATE escrow_holds SET status='held',provider_reference=$2,hold_journal_id=$3,updated_at=now()
			WHERE id=$1 AND status IN ('requested','unknown')
		`, hold.ID, externalReference, journal.ID)
		return err
	case "failed":
		details := map[string]string{"payment_operation_id": operationID, "failure_code": failureCode}
		if err = insertEscrowHoldEventTx(ctx, tx, hold.ID, hold.TenantID,
			"payment-outcome-failed", "failed", hold.Status, "failed", details); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `
			UPDATE escrow_holds SET status='failed',provider_reference=NULLIF($2,''),updated_at=now()
			WHERE id=$1 AND status IN ('requested','unknown')
		`, hold.ID, externalReference)
		return err
	case "unknown":
		details := map[string]string{"payment_operation_id": operationID, "failure_code": failureCode}
		if err = insertEscrowHoldEventTx(ctx, tx, hold.ID, hold.TenantID,
			"payment-outcome-unknown", "unknown", hold.Status, "unknown", details); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `
			UPDATE escrow_holds SET status='unknown',provider_reference=NULLIF($2,''),updated_at=now()
			WHERE id=$1 AND status IN ('requested','unknown')
		`, hold.ID, externalReference)
		return err
	default:
		return ErrPaymentStateConflict
	}
}
