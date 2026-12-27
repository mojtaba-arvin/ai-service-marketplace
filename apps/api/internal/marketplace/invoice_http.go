package marketplace

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	invoiceAPIBase = "/v1/operator/invoices"
	invoiceMaxRequestBytes = 64 << 10
)

var ErrInvoicePolicyUnavailable = errors.New("approved invoice issuer and tax policy unavailable")

// InvoiceIssuePolicy is returned only by an explicitly configured adopter
// policy resolver. It contains no default issuer, tax category, jurisdiction,
// rate, or legal classification.
type InvoiceIssuePolicy struct {
	IssuerReference string
	TaxInputs       []InvoiceTaxInput
}

// InvoicePolicyResolver is an integration boundary for adopter-approved
// issuer identity and tax classification. A nil resolver deliberately disables
// invoice creation and correction.
type InvoicePolicyResolver interface {
	ResolveInvoiceIssuePolicy(ctx context.Context, tenantID, marketCode, currency string, subtotalMinor int64, at time.Time) (InvoiceIssuePolicy, error)
}

type invoicePolicyResolverFunc func(context.Context, string, string, string, int64, time.Time) (InvoiceIssuePolicy, error)

func (f invoicePolicyResolverFunc) ResolveInvoiceIssuePolicy(ctx context.Context, tenantID, marketCode, currency string, subtotalMinor int64, at time.Time) (InvoiceIssuePolicy, error) {
	return f(ctx, tenantID, marketCode, currency, subtotalMinor, at)
}

type invoiceIssueRequest struct {
	OrderID       string `json:"order_id"`
	IdempotencyKey string `json:"idempotency_key"`
}

type invoiceCorrectionRequest struct {
	IdempotencyKey         string   `json:"idempotency_key"`
	Reason                 string   `json:"reason"`
	FinancialCorrection    bool     `json:"financial_correction"`
	CompensatingJournalIDs []string `json:"compensating_journal_ids,omitempty"`
}

func decodeInvoiceJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	r.Body = http.MaxBytesReader(w, r.Body, invoiceMaxRequestBytes)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		return err
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return errors.New("request must contain one JSON value")
	}
	return nil
}

func writeInvoiceError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrSessionInvalid):
		writeError(w, http.StatusUnauthorized, "authentication required")
	case errors.Is(err, ErrForbidden), errors.Is(err, ErrMembershipNotFound):
		writeError(w, http.StatusForbidden, "finance invoice action is not authorized")
	case errors.Is(err, ErrInvoiceNotFound):
		writeError(w, http.StatusNotFound, "invoice snapshot not found")
	case errors.Is(err, ErrInvoicePolicyUnavailable):
		writeError(w, http.StatusServiceUnavailable, "approved invoice issuer and tax policy are unavailable")
	case errors.Is(err, ErrInvoiceIdempotencyConflict):
		writeError(w, http.StatusConflict, "invoice idempotency key conflicts with an earlier request")
	case errors.Is(err, ErrInvoiceTaxConfigurationMissing), errors.Is(err, ErrInvoiceTaxConfigurationAmbiguous),
		errors.Is(err, ErrInvoiceTaxConfigurationInvalid), errors.Is(err, ErrInvoiceSourceMismatch):
		writeError(w, http.StatusConflict, "invoice source or approved tax configuration is not eligible")
	case errors.Is(err, ErrInvoiceInvalid):
		writeError(w, http.StatusBadRequest, "invalid invoice request")
	case errors.Is(err, ErrInvoiceTaxOverflow):
		writeError(w, http.StatusUnprocessableEntity, "invoice tax calculation exceeds supported limits")
	default:
		writeError(w, http.StatusInternalServerError, "invoice operation failed")
	}
}

func (h *Handler) invoiceActor(r *http.Request) (Actor, error) {
	return h.platformOperatorForRequest(r)
}

func (h *Handler) invoicePolicy(
	ctx context.Context,
	actor Actor,
	source InvoiceSourceSnapshot,
	marketCode string,
	correction bool,
	at time.Time,
) (string, []InvoiceTaxInput, []InvoiceTaxRule, error) {
	if h.InvoicePolicyResolver == nil {
		return "", nil, nil, ErrInvoicePolicyUnavailable
	}
	policy, err := h.InvoicePolicyResolver.ResolveInvoiceIssuePolicy(
		ctx, actor.TenantID, marketCode, source.OrderCurrency, source.OrderAmountMinor, at,
	)
	if err != nil {
		return "", nil, nil, err
	}
	if strings.TrimSpace(policy.IssuerReference) == "" || policy.IssuerReference != strings.TrimSpace(policy.IssuerReference) ||
		len(policy.IssuerReference) > 200 || len(policy.TaxInputs) == 0 || len(policy.TaxInputs) > 100 {
		return "", nil, nil, ErrInvoicePolicyUnavailable
	}
	inputs := make([]InvoiceTaxInput, len(policy.TaxInputs))
	for i, input := range policy.TaxInputs {
		if strings.TrimSpace(input.JurisdictionCode) == "" || strings.TrimSpace(input.TaxCategory) == "" ||
			strings.TrimSpace(input.ComponentCode) == "" {
			return "", nil, nil, ErrInvoicePolicyUnavailable
		}
		input.MarketID = marketCode
		input.Currency = source.OrderCurrency
		input.TaxableMinor = source.OrderAmountMinor
		input.CalculatedAt = at.UTC()
		inputs[i] = input
	}
	rules, err := h.Store.ResolveInvoiceTaxRules(ctx, actor, inputs, correction)
	if err != nil {
		return "", nil, nil, err
	}
	return policy.IssuerReference, inputs, rules, nil
}

// invoiceSourceForOperator derives every invoice source field from the
// persisted order, immutable price version and successful capture attribution.
// No order, customer, payment, journal, amount, or line reference is accepted
// from the HTTP request.
func (s *Store) invoiceSourceForOperator(
	ctx context.Context,
	actor Actor,
	orderID string,
	action Action,
) (InvoiceSourceSnapshot, string, string, string, string, error) {
	orderID = strings.TrimSpace(orderID)
	if actor.Role != RoleOperator || strings.TrimSpace(actor.SubjectID) == "" ||
		strings.TrimSpace(actor.TenantID) == "" || orderID == "" {
		return InvoiceSourceSnapshot{}, "", "", "", "", ErrForbidden
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return InvoiceSourceSnapshot{}, "", "", "", "", err
	}
	defer tx.Rollback(ctx)
	if err = authorizeOperatorTx(ctx, tx, actor, Resource{TenantID: actor.TenantID}, action); err != nil {
		return InvoiceSourceSnapshot{}, "", "", "", "", err
	}
	var customerID, priceVersionID, orderCurrency, marketCode string
	var priceCurrency, serviceCode, attributionID, paymentOperationID, journalID, attributionCurrency, attributionMarket string
	var orderAmount, priceAmount, attributedAmount int64
	err = tx.QueryRow(ctx, `
		SELECT o.customer_id,o.price_version_id,o.amount_minor,o.currency,o.country_code::text,
		       v.amount_minor,v.currency,m.service_code,
		       a.id,a.operation_id,a.journal_id,a.amount_minor,a.currency,a.market_code
		FROM orders o
		JOIN service_price_versions v ON v.id=o.price_version_id
		JOIN service_price_menus m ON m.id=v.menu_id
		JOIN payment_order_attributions a ON a.tenant_id=o.tenant_id AND a.order_id=o.id
		WHERE o.id=$1 AND o.tenant_id=$2
		FOR SHARE OF o,v,m,a
	`, orderID, actor.TenantID).Scan(
		&customerID, &priceVersionID, &orderAmount, &orderCurrency, &marketCode,
		&priceAmount, &priceCurrency, &serviceCode,
		&attributionID, &paymentOperationID, &journalID, &attributedAmount, &attributionCurrency, &attributionMarket,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return InvoiceSourceSnapshot{}, "", "", "", "", ErrInvoiceSourceMismatch
	}
	if err != nil {
		return InvoiceSourceSnapshot{}, "", "", "", "", err
	}
	if customerID == "" || priceVersionID == "" || serviceCode == "" || marketCode == "" ||
		orderAmount <= 0 || orderAmount != priceAmount || orderAmount != attributedAmount ||
		orderCurrency != priceCurrency || orderCurrency != attributionCurrency ||
		marketCode != attributionMarket || attributionID == "" || paymentOperationID == "" || journalID == "" {
		return InvoiceSourceSnapshot{}, "", "", "", "", ErrInvoiceSourceMismatch
	}
	if err = tx.Commit(ctx); err != nil {
		return InvoiceSourceSnapshot{}, "", "", "", "", err
	}
	source := InvoiceSourceSnapshot{
		TenantID: actor.TenantID, CustomerReference: customerID, OrderID: orderID,
		PriceVersionID: priceVersionID, OrderAmountMinor: orderAmount, OrderCurrency: orderCurrency,
		PriceAmountMinor: priceAmount, PriceCurrency: priceCurrency,
		LedgerBillableAmountMinor: attributedAmount, LedgerCurrency: attributionCurrency,
		LedgerSemantics: InvoiceLedgerSemanticsVerifiedOrderCaptureBillable,
		LedgerJournalIDs: []string{journalID}, PaymentOperationIDs: []string{paymentOperationID},
		Lines: []InvoiceLineInput{{
			SourceLineID: priceVersionID, Position: 0, Description: serviceCode,
			Quantity: 1, UnitMinor: priceAmount, Currency: priceCurrency,
		}},
	}
	return source, marketCode, attributionID, paymentOperationID, journalID, nil
}

func (h *Handler) serveFinanceInvoices(w http.ResponseWriter, r *http.Request) bool {
	if r.URL.Path != invoiceAPIBase && !strings.HasPrefix(r.URL.Path, invoiceAPIBase+"/") {
		return false
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	if h.Store == nil || h.Store.DB == nil {
		writeError(w, http.StatusServiceUnavailable, "invoice storage unavailable")
		return true
	}
	actor, err := h.invoiceActor(r)
	if err != nil {
		writeInvoiceError(w, err)
		return true
	}
	path := strings.Trim(strings.TrimPrefix(r.URL.Path, invoiceAPIBase), "/")
	if path == "" {
		switch r.Method {
		case http.MethodGet:
			limit := 50
			values := r.URL.Query()["limit"]
			if len(values) > 1 {
				writeError(w, http.StatusBadRequest, "limit must be supplied once")
				return true
			}
			if len(values) == 1 {
				parsed, parseErr := strconv.Atoi(values[0])
				if parseErr != nil || parsed < 1 || parsed > 100 {
					writeError(w, http.StatusBadRequest, "limit must be between 1 and 100")
					return true
				}
				limit = parsed
			}
			records, listErr := h.Store.ListInvoiceSnapshots(r.Context(), actor, limit)
			if listErr != nil {
				writeInvoiceError(w, listErr)
				return true
			}
			writeJSON(w, http.StatusOK, records)
			return true
		case http.MethodPost:
			var input invoiceIssueRequest
			if err = decodeInvoiceJSON(w, r, &input); err != nil {
				writeError(w, http.StatusBadRequest, "invalid invoice issue request")
				return true
			}
			if strings.TrimSpace(input.OrderID) == "" || input.OrderID != strings.TrimSpace(input.OrderID) ||
				strings.TrimSpace(input.IdempotencyKey) == "" || input.IdempotencyKey != strings.TrimSpace(input.IdempotencyKey) ||
				len(input.IdempotencyKey) > 200 {
				writeError(w, http.StatusBadRequest, "order_id and a stable idempotency_key are required")
				return true
			}
			source, marketCode, attributionID, paymentID, journalID, sourceErr :=
				h.Store.invoiceSourceForOperator(r.Context(), actor, input.OrderID, ActionFinanceInvoiceIssue)
			if sourceErr != nil {
				writeInvoiceError(w, sourceErr)
				return true
			}
			now := time.Now().UTC()
			issuerReference, taxInputs, taxRules, policyErr :=
				h.invoicePolicy(r.Context(), actor, source, marketCode, false, now)
			if policyErr != nil {
				writeInvoiceError(w, policyErr)
				return true
			}
			id, idErr := newID()
			if idErr != nil {
				writeInvoiceError(w, idErr)
				return true
			}
			record, createErr := h.Store.CreateInvoiceSnapshot(r.Context(), actor, InvoiceBuildInput{
				ID: id, IdempotencyKey: input.IdempotencyKey, Version: 1, IssuedAt: now,
				IssuerReference: issuerReference, Source: source, TaxInputs: taxInputs, TaxRules: taxRules,
			}, attributionID, paymentID, journalID)
			if createErr != nil {
				writeInvoiceError(w, createErr)
				return true
			}
			writeJSON(w, http.StatusCreated, record)
			return true
		default:
			w.Header().Set("Allow", http.MethodGet+", "+http.MethodPost)
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return true
		}
	}

	parts := strings.Split(path, "/")
	if len(parts) == 1 && parts[0] != "" {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return true
		}
		record, getErr := h.Store.GetInvoiceSnapshot(r.Context(), actor, parts[0])
		if getErr != nil {
			writeInvoiceError(w, getErr)
			return true
		}
		writeJSON(w, http.StatusOK, record)
		return true
	}
	if len(parts) == 2 && parts[0] != "" && parts[1] == "corrections" {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return true
		}
		var input invoiceCorrectionRequest
		if err = decodeInvoiceJSON(w, r, &input); err != nil {
			writeError(w, http.StatusBadRequest, "invalid invoice correction request")
			return true
		}
		if strings.TrimSpace(input.IdempotencyKey) == "" || input.IdempotencyKey != strings.TrimSpace(input.IdempotencyKey) ||
			len(input.IdempotencyKey) > 200 || strings.TrimSpace(input.Reason) == "" ||
			input.Reason != strings.TrimSpace(input.Reason) || len(input.Reason) > 500 ||
			(!input.FinancialCorrection && len(input.CompensatingJournalIDs) != 0) ||
			(input.FinancialCorrection && len(input.CompensatingJournalIDs) == 0) {
			writeError(w, http.StatusBadRequest, "a stable idempotency key and correction reason are required; financial corrections require compensating journal IDs")
			return true
		}
		latest, latestErr := h.Store.GetLatestInvoiceSnapshotForCorrection(r.Context(), actor, parts[0])
		if latestErr != nil {
			writeInvoiceError(w, latestErr)
			return true
		}
		source, marketCode, attributionID, paymentID, journalID, sourceErr :=
			h.Store.invoiceSourceForOperator(r.Context(), actor, latest.SourceOrderID, ActionFinanceInvoiceCorrect)
		if sourceErr != nil {
			writeInvoiceError(w, sourceErr)
			return true
		}
		now := time.Now().UTC()
		issuerReference, taxInputs, taxRules, policyErr :=
			h.invoicePolicy(r.Context(), actor, source, marketCode, true, now)
		if policyErr != nil {
			writeInvoiceError(w, policyErr)
			return true
		}
		id, idErr := newID()
		if idErr != nil {
			writeInvoiceError(w, idErr)
			return true
		}
		record, createErr := h.Store.CreateInvoiceSnapshot(r.Context(), actor, InvoiceBuildInput{
			ID: id, IdempotencyKey: input.IdempotencyKey, Version: latest.Version + 1,
			IssuedAt: now, IssuerReference: issuerReference, Source: source,
			TaxInputs: taxInputs, TaxRules: taxRules, CorrectionOfID: latest.ID,
			CorrectionReason: input.Reason, FinancialCorrection: input.FinancialCorrection,
			CompensatingJournalIDs: input.CompensatingJournalIDs,
		}, attributionID, paymentID, journalID)
		if createErr != nil {
			writeInvoiceError(w, createErr)
			return true
		}
		writeJSON(w, http.StatusCreated, record)
		return true
	}
	writeError(w, http.StatusNotFound, "invoice route not found")
	return true
}
