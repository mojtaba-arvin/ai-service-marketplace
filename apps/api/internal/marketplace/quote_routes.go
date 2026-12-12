package marketplace

import (
	"errors"
	"net/http"
	"strings"
	"time"
)

func quoteHTTPStatus(err error) int {
	switch {
	case errors.Is(err, ErrForbidden):
		return http.StatusForbidden
	case errors.Is(err, ErrOrderNotFound), errors.Is(err, ErrQuoteNotFound):
		return http.StatusNotFound
	case errors.Is(err, ErrQuoteStateConflict), errors.Is(err, ErrQuoteIdempotencyConflict),
		errors.Is(err, ErrQuoteOrderNotReady), errors.Is(err, ErrProviderNotEligible):
		return http.StatusConflict
	case errors.Is(err, ErrInvalidQuote):
		return http.StatusUnprocessableEntity
	default:
		return http.StatusInternalServerError
	}
}

func (h *Handler) createOrderQuote(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	actor, err := h.actorForRole(r, RoleProfessional)
	if err != nil {
		writeError(w, http.StatusForbidden, "professional membership is required")
		return
	}
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) != 5 || parts[0] != "v1" || parts[1] != "professional" ||
		parts[2] != "orders" || parts[3] == "" || parts[4] != "quotes" {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	key := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if key == "" {
		writeError(w, http.StatusBadRequest, "Idempotency-Key is required")
		return
	}
	var in struct {
		Scope     string              `json:"scope"`
		ExpiresAt time.Time           `json:"expires_at"`
		Lines     []QuoteLineInput    `json:"lines"`
		Evidence  []QuoteEvidenceInput `json:"evidence"`
	}
	if err = decodeOrderVariationJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid quote payload")
		return
	}
	quote, created, err := h.Store.CreateQuoteWithIdempotency(
		r.Context(), actor, parts[3], key, in.Scope, in.ExpiresAt, in.Lines, in.Evidence,
	)
	if err != nil {
		writeError(w, quoteHTTPStatus(err), err.Error())
		return
	}
	status := http.StatusCreated
	if !created {
		status = http.StatusOK
	}
	writeJSON(w, status, map[string]any{"quote": quote, "created": created})
}

func (h *Handler) listOrderQuotes(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	var actor Actor
	var err error
	var orderID string
	switch {
	case len(parts) == 4 && parts[0] == "v1" && parts[1] == "orders" &&
		parts[2] != "" && parts[3] == "quotes":
		actor, err = h.actorForRole(r, RoleCustomer)
		orderID = parts[2]
	case len(parts) == 5 && parts[0] == "v1" && parts[1] == "professional" &&
		parts[2] == "orders" && parts[3] != "" && parts[4] == "quotes":
		actor, err = h.actorForRole(r, RoleProfessional)
		orderID = parts[3]
	default:
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusForbidden, "required membership is unavailable")
		return
	}
	quotes, err := h.Store.ListOrderQuotes(r.Context(), actor, orderID)
	if err != nil {
		writeError(w, quoteHTTPStatus(err), err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"quotes": quotes})
}

func (h *Handler) requireQuoteForOrder(r *http.Request, actor Actor, orderID, quoteID string) error {
	quotes, err := h.Store.ListOrderQuotes(r.Context(), actor, orderID)
	if err != nil {
		return err
	}
	for _, quote := range quotes {
		if quote.ID == quoteID {
			return nil
		}
	}
	return ErrQuoteNotFound
}

func (h *Handler) decideOrderQuote(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	actor, err := h.actorForRole(r, RoleCustomer)
	if err != nil {
		writeError(w, http.StatusForbidden, "customer membership is required")
		return
	}
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) != 6 || parts[0] != "v1" || parts[1] != "orders" ||
		parts[2] == "" || parts[3] != "quotes" || parts[4] == "" ||
		(parts[5] != "approve" && parts[5] != "reject") {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	if err = h.requireQuoteForOrder(r, actor, parts[2], parts[4]); err != nil {
		writeError(w, quoteHTTPStatus(err), err.Error())
		return
	}
	var decision QuoteDecision
	if parts[5] == "approve" {
		if err = requireEmptyOrderVariationBody(r); err != nil {
			writeError(w, http.StatusBadRequest, "approval request body must be empty")
			return
		}
		decision, err = h.Store.ApproveQuote(r.Context(), actor, parts[4])
	} else {
		var in struct {
			Reason string `json:"reason"`
		}
		if err = decodeOrderVariationJSON(r, &in); err != nil {
			writeError(w, http.StatusBadRequest, "invalid quote rejection payload")
			return
		}
		decision, err = h.Store.RejectQuote(r.Context(), actor, parts[4], in.Reason)
	}
	if err != nil {
		writeError(w, quoteHTTPStatus(err), err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"decision": decision})
}

func (h *Handler) acceptOrderQuote(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	actor, err := h.actorForRole(r, RoleProfessional)
	if err != nil {
		writeError(w, http.StatusForbidden, "professional membership is required")
		return
	}
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) != 7 || parts[0] != "v1" || parts[1] != "professional" ||
		parts[2] != "orders" || parts[3] == "" || parts[4] != "quotes" ||
		parts[5] == "" || parts[6] != "accept" {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	if err = requireEmptyOrderVariationBody(r); err != nil {
		writeError(w, http.StatusBadRequest, "accept request body must be empty")
		return
	}
	if err = h.requireQuoteForOrder(r, actor, parts[3], parts[5]); err != nil {
		writeError(w, quoteHTTPStatus(err), err.Error())
		return
	}
	decision, err := h.Store.AcceptQuote(r.Context(), actor, parts[5])
	if err != nil {
		writeError(w, quoteHTTPStatus(err), err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"decision": decision})
}
