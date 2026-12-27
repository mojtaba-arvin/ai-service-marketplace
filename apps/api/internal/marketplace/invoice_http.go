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

var (
	ErrInvoicePolicyUnavailable = errors.New("approved invoice issuer and tax policy unavailable")
	ErrInvoiceCorrectionEvidenceUnavailable = errors.New("verified invoice correction evidence unavailable")
)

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
	ResolveInvoiceIssuePolicy(ctx context.Context, tenantID string, source InvoiceSourceSnapshot, marketCode string, at time.Time) (InvoiceIssuePolicy, error)
}

 // InvoiceCorrectionEvidenceResolver verifies that every supplied journal is
 // an authorized compensating entry for the exact latest invoice. Financial
 // corrections remain disabled when this trusted integration is absent.
type InvoiceCorrectionEvidenceResolver interface {
	VerifyInvoiceCompensation(ctx context.Context, actor Actor, invoice InvoiceRecord, journalIDs []string) error
}

type invoicePolicyResolverFunc func(context.Context, string, InvoiceSourceSnapshot, string, time.Time) (InvoiceIssuePolicy, error)

func (f invoicePolicyResolverFunc) ResolveInvoiceIssuePolicy(ctx context.Context, tenantID string, source InvoiceSourceSnapshot, marketCode string, at time.Time) (InvoiceIssuePolicy, error) {
	return f(ctx, tenantID, source, marketCode, at)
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

type invoiceLineResponse struct {
	SourceLineID string `json:"source_line_id"`
	Position int `json:"position"`
	Description string `json:"description"`
	Quantity int64 `json:"quantity"`
	UnitMinor int64 `json:"unit_minor"`
	LineMinor int64 `json:"line_minor"`
	Currency string `json:"currency"`
}

type invoiceTaxComponentResponse struct {
	ComponentCode string `json:"component_code"`
	TaxMinor int64 `json:"tax_minor"`
	Currency string `json:"currency"`
}

// invoiceSnapshotResponse deliberately excludes tax rates, approval
// references, approver identities, raw payment/journal IDs, idempotency
// internals and request hashes from the HTTP projection.
type invoiceSnapshotResponse struct {
	ID string `json:"id"`
	Version int64 `json:"version"`
	Status string `json:"status"`
	IssuedAt time.Time `json:"issued_at"`
	IssuerReference string `json:"issuer_reference"`
	TenantID string `json:"tenant_id"`
	CustomerReference string `json:"customer_reference"`
	SourceOrderID string `json:"source_order_id"`
	PriceVersionID string `json:"price_version_id"`
	Currency string `json:"currency"`
	Lines []invoiceLineResponse `json:"lines"`
	SubtotalMinor int64 `json:"subtotal_minor"`
	TaxComponents []invoiceTaxComponentResponse `json:"tax_components"`
	TaxTotalMinor int64 `json:"tax_total_minor"`
	TotalMinor int64 `json:"total_minor"`
	CorrectionOfID string `json:"correction_of_id,omitempty"`
	CorrectionReason string `json:"correction_reason,omitempty"`
	FinancialCorrection bool `json:"financial_correction"`
}

func invoiceSnapshotDTO(record InvoiceRecord) invoiceSnapshotResponse {
	out := invoiceSnapshotResponse{
		ID: record.ID, Version: record.Version, Status: record.Status, IssuedAt: record.IssuedAt,
		IssuerReference: record.IssuerReference, TenantID: record.TenantID,
		CustomerReference: record.CustomerReference, SourceOrderID: record.SourceOrderID,
		PriceVersionID: record.PriceVersionID, Currency: record.Currency,
		SubtotalMinor: record.SubtotalMinor, TaxTotalMinor: record.TaxTotalMinor,
		TotalMinor: record.TotalMinor, CorrectionOfID: record.CorrectionOfID,
		CorrectionReason: record.CorrectionReason, FinancialCorrection: record.FinancialCorrection,
		Lines: make([]invoiceLineResponse, 0, len(record.Lines)),
		TaxComponents: make([]invoiceTaxComponentResponse, 0, len(record.TaxComponents)),
	}
	for _, line := range record.Lines {
		out.Lines = append(out.Lines, invoiceLineResponse{
			SourceLineID: line.SourceLineID, Position: line.Position, Description: line.Description,
			Quantity: line.Quantity, UnitMinor: line.UnitMinor, LineMinor: line.LineMinor, Currency: line.Currency,
		})
	}
	for _, component := range record.TaxComponents {
		out.TaxComponents = append(out.TaxComponents, invoiceTaxComponentResponse{
			ComponentCode: component.ComponentCode, TaxMinor: component.TaxMinor, Currency: component.Currency,
		})
	}
	return out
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
		writeError(w, http.StatusForbidden, "invoice action is not authorized")
	case errors.Is(err, ErrInvoiceNotFound):
		writeError(w, http.StatusNotFound, "invoice snapshot not found")
	case errors.Is(err, ErrInvoicePolicyUnavailable), errors.Is(err, ErrInvoiceCorrectionEvidenceUnavailable),
		errors.Is(err, ErrInvoiceTaxConfigurationMissing):
		writeError(w, http.StatusServiceUnavailable, "approved invoice issuer, tax policy or correction evidence is unavailable")
	case errors.Is(err, ErrInvoiceIdempotencyConflict):
		writeError(w, http.StatusConflict, "invoice idempotency key conflicts with an earlier request")
	case errors.Is(err, ErrInvoiceCorrectionConflict):
		writeError(w, http.StatusConflict, "invoice version changed; reload the latest snapshot before correcting")
	case errors.Is(err, ErrInvoiceTaxConfigurationAmbiguous), errors.Is(err, ErrInvoiceTaxConfigurationInvalid),
		errors.Is(err, ErrInvoiceSourceMismatch):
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
	principal, err := h.principal(r)
	if err != nil {
		return Actor{}, err
	}
	if h.Store == nil {
		return Actor{}, ErrSessionInvalid
	}
	// X-Tenant-ID selects the authorization context only. ResolveActor verifies
	// the authenticated identity's active operator membership in that tenant.
	tenantID := strings.TrimSpace(r.Header.Get("X-Tenant-ID"))
	if tenantID == "" {
		tenantID = strings.TrimSpace(h.DefaultTenantID)
	}
	if tenantID == "" {
		return Actor{}, ErrForbidden
	}
	return h.Store.ResolveActor(r.Context(), principal.IdentityID, tenantID, RoleOperator)
}

func (h *Handler) invoicePolicyInputs(
	ctx context.Context,
	tenantID string,
	source InvoiceSourceSnapshot,
	marketCode string,
	at time.Time,
) (string, []InvoiceTaxInput, error) {
	if h.InvoicePolicyResolver == nil {
		return "", nil, ErrInvoicePolicyUnavailable
	}
	policy, err := h.InvoicePolicyResolver.ResolveInvoiceIssuePolicy(
		ctx, tenantID, source, marketCode, at,
	)
	if err != nil {
		return "", nil, err
	}
	if strings.TrimSpace(policy.IssuerReference) == "" || policy.IssuerReference != strings.TrimSpace(policy.IssuerReference) ||
		len(policy.IssuerReference) > 200 || len(policy.TaxInputs) == 0 || len(policy.TaxInputs) > 100 {
		return "", nil, ErrInvoicePolicyUnavailable
	}
	inputs := make([]InvoiceTaxInput, len(policy.TaxInputs))
	for i, input := range policy.TaxInputs {
		if strings.TrimSpace(input.JurisdictionCode) == "" || strings.TrimSpace(input.TaxCategory) == "" ||
			strings.TrimSpace(input.ComponentCode) == "" || input.TaxableMinor < 0 ||
			input.TaxableMinor > source.OrderAmountMinor {
			return "", nil, ErrInvoicePolicyUnavailable
		}
		input.MarketID = marketCode
		input.Currency = source.OrderCurrency
		input.CalculatedAt = at.UTC()
		inputs[i] = input
	}
	return policy.IssuerReference, inputs, nil
}

func (h *Handler) invoicePolicy(
	ctx context.Context,
	actor Actor,
	source InvoiceSourceSnapshot,
	marketCode string,
	correction bool,
	at time.Time,
) (string, []InvoiceTaxInput, []InvoiceTaxRule, error) {
	issuerReference, inputs, err := h.invoicePolicyInputs(ctx, actor.TenantID, source, marketCode, at)
	if err != nil {
		return "", nil, nil, err
	}
	rules, err := h.Store.ResolveInvoiceTaxRules(ctx, actor, inputs, correction)
	if err != nil {
		return "", nil, nil, err
	}
	return issuerReference, inputs, rules, nil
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
	rows, err := tx.Query(ctx, `
		SELECT o.customer_id,o.price_version_id,o.amount_minor,o.currency,o.country_code::text,
		       v.amount_minor,v.currency,m.service_code,
		       a.id,a.operation_id,a.journal_id,a.amount_minor,a.currency,a.market_code
		FROM orders o
		JOIN service_price_versions v ON v.id=o.price_version_id
		JOIN service_price_menus m ON m.id=v.menu_id
		JOIN payment_order_attributions a ON a.tenant_id=o.tenant_id AND a.order_id=o.id
		WHERE o.id=$1 AND o.tenant_id=$2
		ORDER BY a.created_at,a.id
		LIMIT 2
		FOR SHARE OF o,v,m,a
	`, orderID, actor.TenantID)
	if err != nil {
		return InvoiceSourceSnapshot{}, "", "", "", "", err
	}
	if !rows.Next() {
		rows.Close()
		if rows.Err() != nil {
			return InvoiceSourceSnapshot{}, "", "", "", "", rows.Err()
		}
		return InvoiceSourceSnapshot{}, "", "", "", "", ErrInvoiceSourceMismatch
	}
	err = rows.Scan(
		&customerID, &priceVersionID, &orderAmount, &orderCurrency, &marketCode,
		&priceAmount, &priceCurrency, &serviceCode,
		&attributionID, &paymentOperationID, &journalID, &attributedAmount, &attributionCurrency, &attributionMarket,
	)
	if err != nil {
		rows.Close()
		return InvoiceSourceSnapshot{}, "", "", "", "", err
	}
	if rows.Next() {
		rows.Close()
		return InvoiceSourceSnapshot{}, "", "", "", "", ErrInvoiceSourceMismatch
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return InvoiceSourceSnapshot{}, "", "", "", "", err
	}
	rows.Close()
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
			out := make([]invoiceSnapshotResponse, 0, len(records))
			for _, record := range records {
				out = append(out, invoiceSnapshotDTO(record))
			}
			writeJSON(w, http.StatusOK, out)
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
			writeJSON(w, http.StatusCreated, invoiceSnapshotDTO(record))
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
		writeJSON(w, http.StatusOK, invoiceSnapshotDTO(record))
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
		if input.FinancialCorrection {
			if h.InvoiceCorrectionEvidenceResolver == nil {
				writeInvoiceError(w, ErrInvoiceCorrectionEvidenceUnavailable)
				return true
			}
			if evidenceErr := h.InvoiceCorrectionEvidenceResolver.VerifyInvoiceCompensation(r.Context(), actor, latest, input.CompensatingJournalIDs); evidenceErr != nil {
				writeInvoiceError(w, evidenceErr)
				return true
			}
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
		writeJSON(w, http.StatusCreated, invoiceSnapshotDTO(record))
		return true
	}
	writeError(w, http.StatusNotFound, "invoice route not found")
	return true
}
