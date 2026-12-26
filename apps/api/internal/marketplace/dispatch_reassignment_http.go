package marketplace

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
)

func (h *Handler) serveDispatchReassignment(w http.ResponseWriter, r *http.Request) bool {
	parts:=strings.Split(strings.Trim(r.URL.Path,"/"),"/")
	if len(parts)!=5 || parts[0]!="v1" || parts[1]!="operator" || parts[2]!="orders" || parts[3]=="" || parts[4]!="reassign" {
		return false
	}
	if r.Method!=http.MethodPost {
		w.Header().Set("Allow","POST")
		writeError(w,http.StatusMethodNotAllowed,"only POST is supported")
		return true
	}
	w.Header().Set("Cache-Control","private, no-store")
	if h.TestMode {
		writeError(w,http.StatusNotFound,"not found")
		return true
	}
	if h.Store==nil || h.Store.DB==nil {
		writeError(w,http.StatusServiceUnavailable,"dispatch reassignment is unavailable")
		return true
	}
	actor,err:=h.actorForRole(r,RoleOperator)
	if err!=nil {
		writeError(w,http.StatusForbidden,"active operator membership is required")
		return true
	}
	var body struct {
		Reason string `json:"reason"`
		ReasonDetail string `json:"reason_detail"`
	}
	decoder:=json.NewDecoder(http.MaxBytesReader(w,r.Body,8*1024))
	decoder.DisallowUnknownFields()
	if err=decoder.Decode(&body);err!=nil || decoder.Decode(new(any))!=io.EOF {
		writeError(w,http.StatusBadRequest,"invalid dispatch reassignment request")
		return true
	}
	release,releaseErr:=h.Store.ReleaseDispatchAssignment(r.Context(),actor,parts[3],body.Reason,body.ReasonDetail)
	switch {
	case errors.Is(releaseErr,ErrForbidden):
		writeError(w,http.StatusForbidden,"operator order:assign grant is required")
	case errors.Is(releaseErr,ErrOrderNotFound):
		writeError(w,http.StatusNotFound,"order not found")
	case errors.Is(releaseErr,ErrDispatchReassignmentLimit):
		writeError(w,http.StatusConflict,"dispatch reassignment limit reached")
	case errors.Is(releaseErr,ErrDispatchAssignmentNotReleasable):
		writeError(w,http.StatusConflict,"order has no active releasable assignment")
	case errors.Is(releaseErr,ErrDispatchStrategyConfig):
		writeError(w,http.StatusBadRequest,"reason must be timeout, cancellation or delay and reason_detail must contain 1 to 500 characters")
	case releaseErr!=nil:
		writeError(w,http.StatusInternalServerError,"could not release dispatch assignment")
	default:
		writeJSON(w,http.StatusOK,map[string]any{"release":release,"reassignment_started":true,"financial_adjustment":"none"})
	}
	return true
}
