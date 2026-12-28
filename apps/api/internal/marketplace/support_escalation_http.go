package marketplace

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

func (h *Handler) serveSupportEscalation(w http.ResponseWriter,r *http.Request) bool {
	if !strings.HasPrefix(r.URL.Path,"/v1/support/escalation/") { return false }
	principal,err:=h.principal(r)
	if err!=nil { writeError(w,http.StatusUnauthorized,"unauthorized");return true }
	if principal.SessionID=="test-session" { writeError(w,http.StatusNotFound,"not found");return true }
	actor,err:=h.Store.ResolveActor(r.Context(),principal.IdentityID,h.DefaultTenantID,RoleSupport)
	if err!=nil { writeError(w,http.StatusForbidden,"active support membership is required");return true }
	service:=h.Store.SupportEscalationServiceForStore()
	service.Templates=h.SupportEscalationTemplates
	path:=strings.TrimRight(r.URL.Path,"/")

	switch {
	case r.Method==http.MethodPost && path=="/v1/support/escalation/policies":
		var in struct {
			ID string `json:"id,omitempty"`
			EffectiveFrom time.Time `json:"effective_from"`
			EffectiveUntil *time.Time `json:"effective_until,omitempty"`
			Steps []EscalationStep `json:"steps"`
		}
		if err=decodeSupportEscalationJSON(w,r,&in);err!=nil { writeError(w,http.StatusBadRequest,"invalid escalation policy request");return true }
		policy,createErr:=service.CreatePolicy(r.Context(),actor,EscalationPolicy{
			ID:in.ID,EffectiveFrom:in.EffectiveFrom,EffectiveUntil:in.EffectiveUntil,Steps:in.Steps,
		})
		if writeSupportEscalationError(w,createErr) { return true }
		writeJSON(w,http.StatusCreated,map[string]any{"policy":policy})
		return true

	case r.Method == http.MethodPost && path == "/v1/support/escalation/requests":
		var in struct {
			CaseID string `json:"case_id"`
			PolicyID string `json:"policy_id"`
			Level int `json:"level"`
			Reason string `json:"reason"`
		}
		if err = decodeSupportEscalationJSON(w, r, &in); err != nil {
			writeError(w, http.StatusBadRequest, "invalid escalation request")
			return true
		}
		candidate, created, requestErr := service.RequestCandidate(
			r.Context(), actor, in.CaseID, in.PolicyID, in.Level, in.Reason, r.Header.Get("Idempotency-Key"),
		)
		if writeSupportEscalationError(w, requestErr) {
			return true
		}
		status := http.StatusOK
		if created {
			status = http.StatusCreated
		}
		writeJSON(w, status, map[string]any{"candidate": candidate, "created": created})
		return true

	case r.Method==http.MethodGet && path=="/v1/support/escalation/candidates":
		query:=r.URL.Query()
		filter:=EscalationQueueFilter{
			MarketID:strings.TrimSpace(query.Get("market_code")),
			Priority:strings.TrimSpace(query.Get("priority")),
			Status:strings.TrimSpace(query.Get("status")),
		}
		if raw:=query.Get("due_from");raw!="" { parsed,parseErr:=time.Parse(time.RFC3339,raw);if parseErr!=nil {writeError(w,http.StatusBadRequest,"due_from must be RFC3339");return true};filter.DueFrom=&parsed }
		if raw:=query.Get("due_until");raw!="" { parsed,parseErr:=time.Parse(time.RFC3339,raw);if parseErr!=nil {writeError(w,http.StatusBadRequest,"due_until must be RFC3339");return true};filter.DueUntil=&parsed }
		limit:=50
		if raw:=query.Get("limit");raw!="" { var parsed int;parsed,scanErr:=strconv.Atoi(raw);if scanErr!=nil {writeError(w,http.StatusBadRequest,"limit must be an integer");return true};limit=parsed }
		candidates,listErr:=service.ListQueue(r.Context(),actor,filter,limit)
		if writeSupportEscalationError(w,listErr) { return true }
		writeJSON(w,http.StatusOK,map[string]any{"candidates":candidates})
		return true

	case r.Method==http.MethodPost && strings.HasPrefix(path,"/v1/support/escalation/candidates/"):
		parts:=strings.Split(strings.Trim(path,"/"),"/")
		if len(parts)!=6 || parts[0]!="v1" || parts[1]!="support" || parts[2]!="escalation" || parts[3]!="candidates" || parts[4]=="" || (parts[5]!="approve" && parts[5]!="reject") {
			writeError(w,http.StatusNotFound,"not found");return true
		}
		if parts[5]=="approve" {
			var in struct {
				Reason string `json:"reason"`
				Notify bool `json:"notify,omitempty"`
				TemplateID string `json:"template_id,omitempty"`
			}
			if err=decodeSupportEscalationJSON(w,r,&in);err!=nil { writeError(w,http.StatusBadRequest,"invalid escalation approval request");return true }
			candidate,approveErr:=service.Approve(r.Context(),actor,parts[4],in.Reason,in.Notify,in.TemplateID)
			if writeSupportEscalationError(w,approveErr) { return true }
			writeJSON(w,http.StatusOK,map[string]any{"candidate":candidate})
			return true
		}
		var in struct { Reason string `json:"reason"` }
		if err=decodeSupportEscalationJSON(w,r,&in);err!=nil { writeError(w,http.StatusBadRequest,"invalid escalation rejection request");return true }
		candidate,rejectErr:=service.Reject(r.Context(),actor,parts[4],in.Reason)
		if writeSupportEscalationError(w,rejectErr) { return true }
		writeJSON(w,http.StatusOK,map[string]any{"candidate":candidate})
		return true
	}
	writeError(w,http.StatusNotFound,"not found")
	return true
}

func decodeSupportEscalationJSON(w http.ResponseWriter,r *http.Request,dst any) error {
	decoder:=json.NewDecoder(http.MaxBytesReader(w,r.Body,16*1024))
	decoder.DisallowUnknownFields()
	if err:=decoder.Decode(dst);err!=nil{return err}
	if err:=decoder.Decode(new(any));err!=io.EOF{return errors.New("request must contain one JSON object")}
	return nil
}

func writeSupportEscalationError(w http.ResponseWriter,err error) bool {
	if err==nil{return false}
	switch {
	case errors.Is(err,ErrForbidden):
		writeError(w,http.StatusForbidden,"support action grant is required")
	case errors.Is(err,ErrEscalationInvalid):
		writeError(w,http.StatusBadRequest,"invalid support escalation request")
	case errors.Is(err,ErrEscalationConflict):
		writeError(w,http.StatusConflict,"support escalation candidate is stale or no longer actionable")
	case errors.Is(err,ErrEscalationUnavailable):
		writeError(w,http.StatusServiceUnavailable,"support escalation dependency is unavailable")
	default:
		writeError(w,http.StatusInternalServerError,"support escalation operation failed")
	}
	return true
}
