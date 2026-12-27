package marketplace

import (
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	professionalInvoiceRequestPath = "/v1/professional/invoice-requests"
	professionalInvoicesPath      = "/v1/professional/invoices"
)

// serveProfessionalInvoices routes the assignment-scoped professional
// request/read surface. Professionals can request and read Finance snapshots;
// only Finance operators can issue, correct, export or mutate invoice records.
func (h *Handler) serveProfessionalInvoices(w http.ResponseWriter, r *http.Request) bool {
	path := r.URL.Path
	if path != professionalInvoiceRequestPath && path != professionalInvoicesPath &&
		!strings.HasPrefix(path, professionalInvoicesPath+"/") {
		return false
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	if h.Store == nil || h.Store.DB == nil {
		writeError(w, http.StatusServiceUnavailable, "invoice storage unavailable")
		return true
	}
	switch {
	case path == professionalInvoiceRequestPath:
		if r.Method != http.MethodPost {
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return true
		}
		h.requestProfessionalInvoice(w, r)
		return true
	case path == professionalInvoicesPath:
		if r.Method != http.MethodGet {
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return true
		}
		h.listProfessionalInvoices(w, r)
		return true
	}
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) == 4 && parts[0] == "v1" && parts[1] == "professional" &&
		parts[2] == "invoices" && parts[3] != "" && len(parts[3]) <= 200 {
		if r.Method != http.MethodGet {
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return true
		}
		h.getProfessionalInvoice(w, r, parts[3])
		return true
	}
	if strings.HasSuffix(path, "/corrections") && r.Method == http.MethodPost {
		writeError(w, http.StatusForbidden, "invoice corrections are Finance-only")
		return true
	}
	writeError(w, http.StatusNotFound, "not found")
	return true
}

func (h *Handler) requestProfessionalInvoice(w http.ResponseWriter, r *http.Request) {
	actor, err := h.actorForRole(r, RoleProfessional)
	if err != nil {
		writeInvoiceError(w, err)
		return
	}
	var request struct {
		OrderID        string `json:"order_id"`
		IdempotencyKey string `json:"idempotency_key"`
	}
	if decodeInvoiceJSON(w, r, &request) != nil {
		writeError(w, http.StatusBadRequest, "invalid professional invoice request")
		return
	}
	request.OrderID = strings.TrimSpace(request.OrderID)
	request.IdempotencyKey = strings.TrimSpace(request.IdempotencyKey)
	if request.OrderID == "" || len(request.OrderID) > 200 ||
		request.IdempotencyKey == "" || len(request.IdempotencyKey) > 200 {
		writeError(w, http.StatusBadRequest, "order_id and idempotency_key are required")
		return
	}
	source, marketCode, attributionID, paymentOperationID, journalID, err :=
		h.Store.invoiceSourceForProfessional(r.Context(), actor, request.OrderID)
	if err != nil {
		writeInvoiceError(w, err)
		return
	}
	at := time.Now().UTC()
	issuerReference, taxInputs, err := h.invoicePolicyInputs(r.Context(), actor.TenantID, source, marketCode, at)
	if err != nil {
		writeInvoiceError(w, err)
		return
	}
	invoiceID, err := newID()
	if err != nil {
		writeInvoiceError(w, err)
		return
	}
	input := InvoiceBuildInput{
		ID: invoiceID, TenantID: actor.TenantID, IssuerReference: issuerReference,
		CustomerReference: source.CustomerReference, SourceOrderID: source.OrderID,
		PriceVersionID: source.PriceVersionID, Version: 1, IssuedAt: at,
		IdempotencyKey: request.IdempotencyKey, Currency: source.OrderCurrency,
		SubtotalMinor: source.OrderAmountMinor, Lines: source.Lines, TaxInputs: taxInputs, Source: source,
	}
	record, err := h.Store.CreateProfessionalInvoiceRequest(
		r.Context(), actor, input, attributionID, paymentOperationID, journalID,
	)
	if err != nil {
		writeInvoiceError(w, err)
		return
	}
	w.Header().Set("Location", professionalInvoicesPath+"/"+record.ID)
	writeJSON(w, http.StatusCreated, invoiceSnapshotDTO(record))
}

func (h *Handler) listProfessionalInvoices(w http.ResponseWriter, r *http.Request) {
	actor, err := h.actorForRole(r, RoleProfessional)
	if err != nil {
		writeInvoiceError(w, err)
		return
	}
	limit := 50
	if values, ok := r.URL.Query()["limit"]; ok {
		if len(values) != 1 {
			writeError(w, http.StatusBadRequest, "limit must be a single integer between 1 and 100")
			return
		}
		parsed, parseErr := strconv.Atoi(values[0])
		if parseErr != nil || parsed < 1 || parsed > 100 {
			writeError(w, http.StatusBadRequest, "limit must be a single integer between 1 and 100")
			return
		}
		limit = parsed
	}
	records, err := h.Store.ListProfessionalInvoiceSnapshots(r.Context(), actor, limit)
	if err != nil {
		writeInvoiceError(w, err)
		return
	}
	response := make([]invoiceSnapshotResponse, 0, len(records))
	for _, record := range records {
		response = append(response, invoiceSnapshotDTO(record))
	}
	writeJSON(w, http.StatusOK, response)
}

func (h *Handler) getProfessionalInvoice(w http.ResponseWriter, r *http.Request, invoiceID string) {
	actor, err := h.actorForRole(r, RoleProfessional)
	if err != nil {
		writeInvoiceError(w, err)
		return
	}
	record, err := h.Store.GetProfessionalInvoiceSnapshot(r.Context(), actor, invoiceID)
	if err != nil {
		writeInvoiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, invoiceSnapshotDTO(record))
}
