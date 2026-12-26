package marketplace

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
)

func (h *Handler) serveDispatchChoices(w http.ResponseWriter,r *http.Request) bool {
	parts:=strings.Split(strings.Trim(r.URL.Path,"/"),"/")
	if len(parts)!=5 || parts[0]!="v1" || parts[1]!="orders" || parts[2]=="" || parts[3]!="dispatch" || parts[4]!="choices" {
		return false
	}
	if r.Method!=http.MethodGet && r.Method!=http.MethodPost {
		w.Header().Set("Allow","GET, POST")
		writeError(w,http.StatusMethodNotAllowed,"only GET and POST are supported")
		return true
	}
	w.Header().Set("Cache-Control","private, no-store")
	if h.TestMode {
		writeError(w,http.StatusNotFound,"not found")
		return true
	}
	if h.Store==nil || h.Store.DB==nil {
		writeError(w,http.StatusServiceUnavailable,"customer dispatch choices are unavailable")
		return true
	}
	actor,err:=h.actorForRole(r,RoleCustomer)
	if err!=nil {
		writeError(w,http.StatusForbidden,"active customer membership is required")
		return true
	}
	if r.Method==http.MethodGet {
		choices,choiceErr:=h.Store.ListCustomerDispatchChoices(r.Context(),actor,parts[2])
		switch {
		case errors.Is(choiceErr,ErrForbidden):
			writeError(w,http.StatusForbidden,"only the order owner can read dispatch choices")
		case errors.Is(choiceErr,ErrOrderNotFound):
			writeError(w,http.StatusNotFound,"order not found")
		case errors.Is(choiceErr,ErrDispatchChoiceUnavailable):
			writeError(w,http.StatusConflict,"no active customer-choice round is available")
		case errors.Is(choiceErr,ErrDispatchChoiceAlreadySelected):
			writeError(w,http.StatusConflict,"a provider has already been selected for this round")
		case choiceErr!=nil:
			writeError(w,http.StatusInternalServerError,"could not load dispatch choices")
		default:
			writeJSON(w,http.StatusOK,map[string]any{"choices":choices})
		}
		return true
	}
	var body struct {
		ProviderID string `json:"provider_id"`
	}
	decoder:=json.NewDecoder(http.MaxBytesReader(w,r.Body,8*1024))
	decoder.DisallowUnknownFields()
	if err=decoder.Decode(&body);err!=nil || decoder.Decode(new(any))!=io.EOF || strings.TrimSpace(body.ProviderID)=="" {
		writeError(w,http.StatusBadRequest,"invalid customer dispatch choice request")
		return true
	}
	offer,choiceErr:=h.Store.SelectCustomerDispatchChoice(r.Context(),actor,parts[2],body.ProviderID)
	switch {
	case errors.Is(choiceErr,ErrForbidden):
		writeError(w,http.StatusForbidden,"only the order owner can select a dispatch choice")
	case errors.Is(choiceErr,ErrOrderNotFound):
		writeError(w,http.StatusNotFound,"order not found")
	case errors.Is(choiceErr,ErrDispatchChoiceUnavailable):
		writeError(w,http.StatusConflict,"the selected provider is not an available choice")
	case errors.Is(choiceErr,ErrDispatchChoiceAlreadySelected):
		writeError(w,http.StatusConflict,"a provider has already been selected for this round")
	case errors.Is(choiceErr,ErrProviderUnavailable):
		writeError(w,http.StatusConflict,"the selected provider is no longer eligible")
	case choiceErr!=nil:
		writeError(w,http.StatusInternalServerError,"could not select dispatch choice")
	default:
		writeJSON(w,http.StatusCreated,map[string]any{"offer":offer,"choice_selected":true})
	}
	return true
}
