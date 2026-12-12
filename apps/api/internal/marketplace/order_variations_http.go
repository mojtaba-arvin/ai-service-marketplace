package marketplace

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
)

func orderVariationHTTPStatus(err error) int {
	switch {
	case errors.Is(err,ErrForbidden):
		return http.StatusForbidden
	case errors.Is(err,ErrOrderNotFound),errors.Is(err,ErrQuoteNotFound),errors.Is(err,ErrQuoteVariationNotFound):
		return http.StatusNotFound
	case errors.Is(err,ErrQuoteStateConflict),errors.Is(err,ErrOrderVariationIdempotencyConflict),
		errors.Is(err,ErrQuoteOrderNotReady),errors.Is(err,ErrProviderNotEligible):
		return http.StatusConflict
	case errors.Is(err,ErrInvalidQuote):
		return http.StatusUnprocessableEntity
	default:
		return http.StatusInternalServerError
	}
}

func decodeOrderVariationJSON(r *http.Request,target any) error {
	decoder:=json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err:=decoder.Decode(target); err!=nil { return err }
	if err:=decoder.Decode(new(any)); err!=io.EOF { return errors.New("request body must contain one JSON value") }
	return nil
}

func (h *Handler) proposeOrderQuoteVariation(w http.ResponseWriter,r *http.Request) {
	actor,err:=h.actorForRole(r,RoleProfessional)
	if err!=nil { writeError(w,http.StatusForbidden,"professional membership is required"); return }
	parts:=strings.Split(strings.Trim(r.URL.Path,"/"),"/")
	if len(parts)!=7 || parts[0]!="v1" || parts[1]!="professional" || parts[2]!="orders" ||
		parts[3]=="" || parts[4]!="quotes" || parts[5]=="" || parts[6]!="variations" {
		writeError(w,http.StatusNotFound,"not found"); return
	}
	key:=strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if key=="" { writeError(w,http.StatusBadRequest,"Idempotency-Key is required"); return }
	var in struct {
		ScopeDelta string `json:"scope_delta"`
		Reason string `json:"reason"`
		AmountDeltaMinor int64 `json:"amount_delta_minor"`
		ExpiresAt time.Time `json:"expires_at"`
	}
	if err=decodeOrderVariationJSON(r,&in); err!=nil {
		writeError(w,http.StatusBadRequest,"invalid variation proposal payload"); return
	}
	result,err:=h.Store.ProposeOrderQuoteVariation(r.Context(),actor,parts[3],parts[5],key,
		in.ScopeDelta,in.Reason,in.AmountDeltaMinor,in.ExpiresAt)
	if err!=nil { writeError(w,orderVariationHTTPStatus(err),err.Error()); return }
	status:=http.StatusCreated
	if result.Replayed { status=http.StatusOK }
	writeJSON(w,status,result)
}

func (h *Handler) listOrderQuoteVariations(w http.ResponseWriter,r *http.Request) {
	parts:=strings.Split(strings.Trim(r.URL.Path,"/"),"/")
	var actor Actor
	var err error
	var orderID string
	switch {
	case len(parts)==4 && parts[0]=="v1" && parts[1]=="orders" && parts[2]!="" && parts[3]=="variations":
		actor,err=h.actorForRole(r,RoleCustomer)
		orderID=parts[2]
	case len(parts)==5 && parts[0]=="v1" && parts[1]=="professional" && parts[2]=="orders" && parts[3]!="" && parts[4]=="variations":
		actor,err=h.actorForRole(r,RoleProfessional)
		orderID=parts[3]
	default:
		writeError(w,http.StatusNotFound,"not found"); return
	}
	if err!=nil {
		writeError(w,http.StatusForbidden,"required membership is unavailable"); return
	}
	items,err:=h.Store.ListOrderQuoteVariations(r.Context(),actor,orderID)
	if err!=nil { writeError(w,orderVariationHTTPStatus(err),err.Error()); return }
	writeJSON(w,http.StatusOK,map[string]any{"variations":items})
}

func requireEmptyOrderVariationBody(r *http.Request) error {
	decoder:=json.NewDecoder(r.Body)
	var value any
	err:=decoder.Decode(&value)
	if err==io.EOF { return nil }
	if err!=nil { return err }
	return errors.New("request body must be empty")
}

func (h *Handler) decideOrderQuoteVariation(w http.ResponseWriter,r *http.Request) {
	actor,err:=h.actorForRole(r,RoleCustomer)
	if err!=nil { writeError(w,http.StatusForbidden,"customer membership is required"); return }
	parts:=strings.Split(strings.Trim(r.URL.Path,"/"),"/")
	if len(parts)!=6 || parts[0]!="v1" || parts[1]!="orders" || parts[2]=="" ||
		parts[3]!="variations" || parts[4]=="" || (parts[5]!="approve" && parts[5]!="reject") {
		writeError(w,http.StatusNotFound,"not found"); return
	}
	key:=strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if key=="" { writeError(w,http.StatusBadRequest,"Idempotency-Key is required"); return }
	var result OrderVariationDecisionResult
	if parts[5]=="approve" {
		if err=requireEmptyOrderVariationBody(r); err!=nil {
			writeError(w,http.StatusBadRequest,"approval request body must be empty"); return
		}
		result,err=h.Store.ApproveOrderQuoteVariation(r.Context(),actor,parts[2],parts[4],key)
	} else {
		var in struct { Reason string `json:"reason"` }
		if err=decodeOrderVariationJSON(r,&in); err!=nil {
			writeError(w,http.StatusBadRequest,"invalid variation rejection payload"); return
		}
		result,err=h.Store.RejectOrderQuoteVariation(r.Context(),actor,parts[2],parts[4],key,in.Reason)
	}
	if err!=nil { writeError(w,orderVariationHTTPStatus(err),err.Error()); return }
	status:=http.StatusCreated
	if result.Replayed { status=http.StatusOK }
	writeJSON(w,status,result)
}

