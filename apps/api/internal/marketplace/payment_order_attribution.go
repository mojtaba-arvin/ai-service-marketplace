package marketplace

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

var (
	ErrOrderPaymentSourceIneligible = errors.New("order payment source is not eligible for attribution")
	ErrOrderPaymentAttributionConflict = errors.New("order already has a different payment attribution")
)

type OrderPaymentAttribution struct {
	ID string `json:"id"`
	TenantID string `json:"tenant_id"`
	OrderID string `json:"order_id"`
	OperationID string `json:"operation_id"`
	JournalID string `json:"journal_id"`
	MarketCode string `json:"market_code"`
	AmountMinor int64 `json:"amount_minor"`
	Currency string `json:"currency"`
	CreatedAt time.Time `json:"created_at"`
}

func orderPaymentStatusEligible(status string) bool {
	switch status {
	case "requested", "accepted", "in_progress", "completed":
		return true
	default:
		return false
	}
}

// BeginOrderPaymentCapture derives tenant, order amount, currency and market
// from the authenticated customer and persisted order. No attribution claim is
// accepted from request data. This method records an operation only; it never
// calls a provider or moves funds.
func (s *Store) BeginOrderPaymentCapture(
	ctx context.Context,
	actor Actor,
	orderID, providerCode, idempotencyKey string,
) (PaymentOperation, bool, error) {
	providerCode = strings.ToLower(strings.TrimSpace(providerCode))
	idempotencyKey = strings.TrimSpace(idempotencyKey)
	orderID = strings.TrimSpace(orderID)
	if actor.Role != RoleCustomer || strings.TrimSpace(actor.SubjectID) == "" ||
		strings.TrimSpace(actor.TenantID) == "" || orderID == "" ||
		!validPaymentProviderCode(providerCode) || idempotencyKey == "" || len(idempotencyKey) > 200 {
		return PaymentOperation{}, false, ErrForbidden
	}

	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return PaymentOperation{}, false, err
	}
	defer tx.Rollback(ctx)

	var membershipID string
	err = tx.QueryRow(ctx, `
		SELECT id FROM identity_memberships
		WHERE identity_id=$1 AND tenant_id=$2 AND role='customer' AND status='active'
		FOR SHARE
	`, actor.SubjectID, actor.TenantID).Scan(&membershipID)
	if errors.Is(err, pgx.ErrNoRows) {
		return PaymentOperation{}, false, ErrForbidden
	}
	if err != nil {
		return PaymentOperation{}, false, err
	}

	var customerID, tenantID, countryCode, currency, orderStatus string
	var amount int64
	err = tx.QueryRow(ctx, `
		SELECT customer_id,tenant_id,country_code,amount_minor,currency,status
		FROM orders WHERE id=$1 AND tenant_id=$2
		FOR UPDATE
	`, orderID, actor.TenantID).Scan(&customerID, &tenantID, &countryCode, &amount, &currency, &orderStatus)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && customerID != actor.SubjectID) {
		return PaymentOperation{}, false, ErrOrderNotFound
	}
	if err != nil {
		return PaymentOperation{}, false, err
	}
	if !orderPaymentStatusEligible(orderStatus) || strings.TrimSpace(countryCode) == "" ||
		ValidateAmount(amount, strings.ToUpper(strings.TrimSpace(currency))) != nil {
		return PaymentOperation{}, false, ErrOrderPaymentSourceIneligible
	}

	// A market may be disabled after an order was placed. Existing obligations
	// remain attributable/settleable; the market must still exist and its
	// canonical currency must match the immutable order snapshot.
	var marketCurrency string
	err = tx.QueryRow(ctx, `
		SELECT currency FROM markets WHERE code=$1 FOR SHARE
	`, strings.TrimSpace(countryCode)).Scan(&marketCurrency)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && marketCurrency != currency {
		return PaymentOperation{}, false, ErrOrderPaymentSourceIneligible
	}
	if err != nil {
		return PaymentOperation{}, false, err
	}

	id, err := newID()
	if err != nil {
		return PaymentOperation{}, false, err
	}
	op, err := scanPaymentOperation(tx.QueryRow(ctx, `
		INSERT INTO payment_operations
			(id,provider_code,operation_type,idempotency_key,amount_minor,currency,tenant_id,order_id)
		VALUES($1,$2,'capture',$3,$4,$5,$6,$7)
		ON CONFLICT(provider_code,idempotency_key) DO NOTHING
		RETURNING id,provider_code,operation_type,idempotency_key,amount_minor,currency,
			status,external_reference,failure_code,created_at,updated_at
	`, id, providerCode, idempotencyKey, amount, currency, tenantID, orderID))
	created := err == nil
	if errors.Is(err, pgx.ErrNoRows) {
		op, err = scanPaymentOperation(tx.QueryRow(ctx, `
			SELECT id,provider_code,operation_type,idempotency_key,amount_minor,currency,
				status,external_reference,failure_code,created_at,updated_at
			FROM payment_operations WHERE provider_code=$1 AND idempotency_key=$2
			FOR UPDATE
		`, providerCode, idempotencyKey))
		if err != nil {
			return PaymentOperation{}, false, err
		}
		var existingTenantID, existingOrderID *string
		if err = tx.QueryRow(ctx, `
			SELECT tenant_id,order_id FROM payment_operations WHERE id=$1
		`, op.ID).Scan(&existingTenantID, &existingOrderID); err != nil {
			return PaymentOperation{}, false, err
		}
		if op.OperationType != "capture" || op.AmountMinor != amount || op.Currency != currency ||
			existingTenantID == nil || existingOrderID == nil ||
			*existingTenantID != tenantID || *existingOrderID != orderID {
			return PaymentOperation{}, false, ErrPaymentIdempotencyConflict
		}
		if err = tx.Commit(ctx); err != nil {
			return PaymentOperation{}, false, err
		}
		return op, false, nil
	}
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" &&
			pgErr.ConstraintName == "payment_operations_one_live_capture_per_order_idx" {
			return PaymentOperation{}, false, ErrOrderPaymentAttributionConflict
		}
		return PaymentOperation{}, false, err
	}

	eventID, err := newID()
	if err != nil {
		return PaymentOperation{}, false, err
	}
	if _, err = tx.Exec(ctx, `
		INSERT INTO payment_operation_events
			(id,operation_id,event_type,from_status,to_status,details)
		VALUES($1,$2,'created',NULL,'pending','tenant-scoped order capture')
	`, eventID, op.ID); err != nil {
		return PaymentOperation{}, false, err
	}
	if err = tx.Commit(ctx); err != nil {
		return PaymentOperation{}, false, err
	}
	return op, created, nil
}

// AttributeSuccessfulOrderCapture records the only authoritative order/payment
// source after a successful capture is linked to its exact balanced ledger
// journal. Order and tenant are read from the immutable payment operation.
func (s *Store) AttributeSuccessfulOrderCapture(
	ctx context.Context,
	operationID string,
) (OrderPaymentAttribution, error) {
	operationID = strings.TrimSpace(operationID)
	if operationID == "" {
		return OrderPaymentAttribution{}, ErrPaymentOperationNotFound
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return OrderPaymentAttribution{}, err
	}
	defer tx.Rollback(ctx)

	// Read immutable order keys first, then lock order before operation. This
	// matches BeginOrderPaymentCapture's lock order and avoids order/operation
	// deadlocks when a capture outcome and attribution race.
	var orderID, tenantID *string
	err = tx.QueryRow(ctx, `
		SELECT order_id,tenant_id FROM payment_operations WHERE id=$1
	`, operationID).Scan(&orderID, &tenantID)
	if errors.Is(err, pgx.ErrNoRows) {
		return OrderPaymentAttribution{}, ErrPaymentOperationNotFound
	}
	if err != nil {
		return OrderPaymentAttribution{}, err
	}
	if orderID == nil || tenantID == nil {
		return OrderPaymentAttribution{}, ErrOrderPaymentSourceIneligible
	}

	var orderAmount int64
	var orderCurrency, orderStatus, countryCode string
	err = tx.QueryRow(ctx, `
		SELECT amount_minor,currency,status,country_code
		FROM orders WHERE id=$1 AND tenant_id=$2 FOR UPDATE
	`, *orderID, *tenantID).Scan(&orderAmount, &orderCurrency, &orderStatus, &countryCode)
	if errors.Is(err, pgx.ErrNoRows) {
		return OrderPaymentAttribution{}, ErrOrderPaymentSourceIneligible
	}
	if err != nil {
		return OrderPaymentAttribution{}, err
	}

	var operationType, operationStatus, operationCurrency string
	var operationAmount int64
	var lockedOrderID, lockedTenantID *string
	err = tx.QueryRow(ctx, `
		SELECT operation_type,status,amount_minor,currency,order_id,tenant_id
		FROM payment_operations WHERE id=$1 FOR UPDATE
	`, operationID).Scan(&operationType, &operationStatus, &operationAmount, &operationCurrency, &lockedOrderID, &lockedTenantID)
	if err != nil {
		return OrderPaymentAttribution{}, err
	}
	if operationType != "capture" || operationStatus != "succeeded" ||
		lockedOrderID == nil || lockedTenantID == nil ||
		*lockedOrderID != *orderID || *lockedTenantID != *tenantID {
		return OrderPaymentAttribution{}, ErrOrderPaymentSourceIneligible
	}
	if !orderPaymentStatusEligible(orderStatus) || orderAmount != operationAmount ||
		orderCurrency != operationCurrency || strings.TrimSpace(countryCode) == "" {
		return OrderPaymentAttribution{}, ErrOrderPaymentSourceIneligible
	}

	var marketCurrency string
	err = tx.QueryRow(ctx, `SELECT currency FROM markets WHERE code=$1 FOR SHARE`,
		strings.TrimSpace(countryCode)).Scan(&marketCurrency)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && marketCurrency != orderCurrency {
		return OrderPaymentAttribution{}, ErrOrderPaymentSourceIneligible
	}
	if err != nil {
		return OrderPaymentAttribution{}, err
	}

	var journalID string
	err = tx.QueryRow(ctx, `
		SELECT journal_id FROM payment_ledger_links WHERE operation_id=$1 FOR SHARE
	`, operationID).Scan(&journalID)
	if errors.Is(err, pgx.ErrNoRows) {
		return OrderPaymentAttribution{}, ErrOrderPaymentSourceIneligible
	}
	if err != nil {
		return OrderPaymentAttribution{}, err
	}

	var journalCurrency string
	var debitTotal, creditTotal int64
	err = tx.QueryRow(ctx, `
		SELECT j.currency,
			COALESCE(SUM(e.amount_minor) FILTER(WHERE e.side='debit'),0)::bigint,
			COALESCE(SUM(e.amount_minor) FILTER(WHERE e.side='credit'),0)::bigint
		FROM ledger_journals j LEFT JOIN ledger_entries e ON e.journal_id=j.id
		WHERE j.id=$1 GROUP BY j.id,j.currency
	`, journalID).Scan(&journalCurrency, &debitTotal, &creditTotal)
	if errors.Is(err, pgx.ErrNoRows) || err == nil &&
		(journalCurrency != orderCurrency || debitTotal != orderAmount || creditTotal != orderAmount) {
		return OrderPaymentAttribution{}, ErrOrderPaymentSourceIneligible
	}
	if err != nil {
		return OrderPaymentAttribution{}, err
	}

	id, err := newID()
	if err != nil {
		return OrderPaymentAttribution{}, err
	}
	var attribution OrderPaymentAttribution
	err = tx.QueryRow(ctx, `
		INSERT INTO payment_order_attributions
			(id,tenant_id,order_id,operation_id,journal_id,market_code,amount_minor,currency)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8)
		ON CONFLICT DO NOTHING
		RETURNING id,tenant_id,order_id,operation_id,journal_id,market_code,amount_minor,currency,created_at
	`, id, *tenantID, *orderID, operationID, journalID, strings.TrimSpace(countryCode), orderAmount, orderCurrency).
		Scan(&attribution.ID, &attribution.TenantID, &attribution.OrderID, &attribution.OperationID,
			&attribution.JournalID, &attribution.MarketCode, &attribution.AmountMinor, &attribution.Currency, &attribution.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		err = tx.QueryRow(ctx, `
			SELECT id,tenant_id,order_id,operation_id,journal_id,market_code,amount_minor,currency,created_at
			FROM payment_order_attributions
			WHERE (tenant_id=$1 AND order_id=$2) OR operation_id=$3 OR journal_id=$4
			LIMIT 1 FOR UPDATE
		`, *tenantID, *orderID, operationID, journalID).
			Scan(&attribution.ID, &attribution.TenantID, &attribution.OrderID, &attribution.OperationID,
				&attribution.JournalID, &attribution.MarketCode, &attribution.AmountMinor, &attribution.Currency, &attribution.CreatedAt)
		if err != nil {
			return OrderPaymentAttribution{}, err
		}
		if attribution.TenantID != *tenantID || attribution.OrderID != *orderID ||
			attribution.OperationID != operationID || attribution.JournalID != journalID ||
			attribution.MarketCode != strings.TrimSpace(countryCode) ||
			attribution.AmountMinor != orderAmount || attribution.Currency != orderCurrency {
			return OrderPaymentAttribution{}, ErrOrderPaymentAttributionConflict
		}
		if err = tx.Commit(ctx); err != nil {
			return OrderPaymentAttribution{}, err
		}
		return attribution, nil
	}
	if err != nil {
		return OrderPaymentAttribution{}, err
	}

	eventID, err := newID()
	if err != nil {
		return OrderPaymentAttribution{}, err
	}
	if _, err = tx.Exec(ctx, `
		INSERT INTO payment_order_attribution_events
			(id,attribution_id,tenant_id,order_id,operation_id,journal_id,market_code,amount_minor,currency,event_type,reason)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,'attributed','successful_capture_verified')
	`, eventID, attribution.ID, attribution.TenantID, attribution.OrderID, attribution.OperationID,
		attribution.JournalID, attribution.MarketCode, attribution.AmountMinor, attribution.Currency); err != nil {
		return OrderPaymentAttribution{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return OrderPaymentAttribution{}, err
	}
	return attribution, nil
}


type orderPaymentSource struct {
	TenantID    string
	OrderID     string
	CustomerID  string
	MarketCode  string
	AmountMinor int64
	Currency    string
	Status      string
}

func orderEscrowStatusEligible(status string) bool {
	switch status {
	case "requested", "accepted", "in_progress":
		return true
	default:
		return false
	}
}

// beginOrderPaymentAuthorizationTx records a tenant- and order-attributed
// authorization operation inside the caller's transaction. It deliberately
// does not call a provider.
func (s *Store) beginOrderPaymentAuthorizationTx(
	ctx context.Context,
	tx pgx.Tx,
	actor Actor,
	orderID, providerCode, idempotencyKey string,
) (PaymentOperation, bool, orderPaymentSource, error) {
	providerCode = strings.ToLower(strings.TrimSpace(providerCode))
	idempotencyKey = strings.TrimSpace(idempotencyKey)
	orderID = strings.TrimSpace(orderID)
	if actor.Role != RoleCustomer || strings.TrimSpace(actor.SubjectID) == "" ||
		strings.TrimSpace(actor.TenantID) == "" || orderID == "" ||
		!validPaymentProviderCode(providerCode) || idempotencyKey == "" || len(idempotencyKey) > 200 {
		return PaymentOperation{}, false, orderPaymentSource{}, ErrForbidden
	}

	var membershipID string
	err := tx.QueryRow(ctx, `
		SELECT id FROM identity_memberships
		WHERE identity_id=$1 AND tenant_id=$2 AND role='customer' AND status='active'
		FOR SHARE
	`, actor.SubjectID, actor.TenantID).Scan(&membershipID)
	if errors.Is(err, pgx.ErrNoRows) {
		return PaymentOperation{}, false, orderPaymentSource{}, ErrForbidden
	}
	if err != nil {
		return PaymentOperation{}, false, orderPaymentSource{}, err
	}

	var source orderPaymentSource
	err = tx.QueryRow(ctx, `
		SELECT customer_id,tenant_id,country_code,amount_minor,currency,status
		FROM orders WHERE id=$1 AND tenant_id=$2
		FOR UPDATE
	`, orderID, actor.TenantID).Scan(
		&source.CustomerID, &source.TenantID, &source.MarketCode,
		&source.AmountMinor, &source.Currency, &source.Status,
	)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && source.CustomerID != actor.SubjectID) {
		return PaymentOperation{}, false, orderPaymentSource{}, ErrOrderNotFound
	}
	if err != nil {
		return PaymentOperation{}, false, orderPaymentSource{}, err
	}
	if strings.TrimSpace(source.MarketCode) == "" ||
		ValidateAmount(source.AmountMinor, strings.ToUpper(strings.TrimSpace(source.Currency))) != nil {
		return PaymentOperation{}, false, orderPaymentSource{}, ErrOrderPaymentSourceIneligible
	}
	source.OrderID = orderID
	source.Currency = strings.ToUpper(strings.TrimSpace(source.Currency))
	source.MarketCode = strings.ToUpper(strings.TrimSpace(source.MarketCode))

	var marketCurrency string
	err = tx.QueryRow(ctx, `SELECT currency FROM markets WHERE code=$1 FOR SHARE`,
		source.MarketCode).Scan(&marketCurrency)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && marketCurrency != source.Currency) {
		return PaymentOperation{}, false, orderPaymentSource{}, ErrOrderPaymentSourceIneligible
	}
	if err != nil {
		return PaymentOperation{}, false, orderPaymentSource{}, err
	}

	id, err := newID()
	if err != nil {
		return PaymentOperation{}, false, orderPaymentSource{}, err
	}
	op, err := scanPaymentOperation(tx.QueryRow(ctx, `
		INSERT INTO payment_operations
			(id,provider_code,operation_type,idempotency_key,amount_minor,currency,tenant_id,order_id)
		VALUES($1,$2,'authorize',$3,$4,$5,$6,$7)
		ON CONFLICT(provider_code,idempotency_key) DO NOTHING
		RETURNING id,provider_code,operation_type,idempotency_key,amount_minor,currency,
			status,external_reference,failure_code,created_at,updated_at
	`, id, providerCode, idempotencyKey, source.AmountMinor, source.Currency, source.TenantID, source.OrderID))
	created := err == nil
	if errors.Is(err, pgx.ErrNoRows) {
		op, err = scanPaymentOperation(tx.QueryRow(ctx, `
			SELECT id,provider_code,operation_type,idempotency_key,amount_minor,currency,
				status,external_reference,failure_code,created_at,updated_at
			FROM payment_operations WHERE provider_code=$1 AND idempotency_key=$2
			FOR UPDATE
		`, providerCode, idempotencyKey))
		if err != nil {
			return PaymentOperation{}, false, orderPaymentSource{}, err
		}
		var existingTenantID, existingOrderID *string
		if err = tx.QueryRow(ctx, `
			SELECT tenant_id,order_id FROM payment_operations WHERE id=$1
		`, op.ID).Scan(&existingTenantID, &existingOrderID); err != nil {
			return PaymentOperation{}, false, orderPaymentSource{}, err
		}
		if op.OperationType != "authorize" || op.AmountMinor != source.AmountMinor ||
			op.Currency != source.Currency || existingTenantID == nil || existingOrderID == nil ||
			*existingTenantID != source.TenantID || *existingOrderID != source.OrderID {
			return PaymentOperation{}, false, orderPaymentSource{}, ErrPaymentIdempotencyConflict
		}
		return op, false, source, nil
	}
	if err != nil {
		return PaymentOperation{}, false, orderPaymentSource{}, err
	}
	// Replays of an existing operation remain readable after an order status
	// transition. Only creation of a new payment operation is status-gated.
	if !orderPaymentStatusEligible(source.Status) {
		return PaymentOperation{}, false, orderPaymentSource{}, ErrOrderPaymentSourceIneligible
	}

	eventID, err := newID()
	if err != nil {
		return PaymentOperation{}, false, orderPaymentSource{}, err
	}
	if _, err = tx.Exec(ctx, `
		INSERT INTO payment_operation_events
			(id,operation_id,event_type,from_status,to_status,details)
		VALUES($1,$2,'created',NULL,'pending','tenant-scoped order authorization')
	`, eventID, op.ID); err != nil {
		return PaymentOperation{}, false, orderPaymentSource{}, err
	}
	return op, created, source, nil
}

// BeginOrderPaymentAuthorization derives tenant, customer, market, amount and
// currency from the authenticated customer and persisted order. It records an
// authorization operation only; provider calls are performed by an explicitly
// injected application service, never by this method.
func (s *Store) BeginOrderPaymentAuthorization(
	ctx context.Context,
	actor Actor,
	orderID, providerCode, idempotencyKey string,
) (PaymentOperation, bool, error) {
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return PaymentOperation{}, false, err
	}
	defer tx.Rollback(ctx)
	op, created, _, err := s.beginOrderPaymentAuthorizationTx(ctx, tx, actor, orderID, providerCode, idempotencyKey)
	if err != nil {
		return PaymentOperation{}, false, err
	}
	if err = tx.Commit(ctx); err != nil {
		return PaymentOperation{}, false, err
	}
	return op, created, nil
}
