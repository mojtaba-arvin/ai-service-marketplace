package marketplace

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	moderationdomain "github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/trust/moderation"
)

type ModerationSourceResolver interface {
	ResolveModerationSource(ctx context.Context, tenantID, sourceID string) (moderationdomain.SourceSnapshot,error)
}

type ModerationSourceResolverFunc func(ctx context.Context,tenantID,sourceID string)(moderationdomain.SourceSnapshot,error)

func (f ModerationSourceResolverFunc) ResolveModerationSource(ctx context.Context,tenantID,sourceID string)(moderationdomain.SourceSnapshot,error) {
	return f(ctx,tenantID,sourceID)
}

func (h *Handler) resolveModerationSource(ctx context.Context,tenantID,sourceType,sourceID string)(moderationdomain.SourceSnapshot,error) {
	if resolver:=h.ModerationSources[sourceType];resolver!=nil {
		return resolver.ResolveModerationSource(ctx,tenantID,sourceID)
	}
	if sourceType=="order_review" {
		return h.Store.ResolveOrderReviewModerationSource(ctx,tenantID,sourceID)
	}
	return moderationdomain.SourceSnapshot{},ErrModerationSourceNotFound
}

func decodeModerationJSON(r *http.Request,dst any) error {
	decoder:=json.NewDecoder(io.LimitReader(r.Body,1<<20))
	decoder.DisallowUnknownFields()
	if err:=decoder.Decode(dst);err!=nil{return err}
	if err:=decoder.Decode(&struct{}{});err!=io.EOF{return errors.New("request must contain one JSON value")}
	return nil
}

func writeModerationError(w http.ResponseWriter,err error) {
	switch {
	case errors.Is(err,ErrSessionInvalid):
		writeError(w,http.StatusUnauthorized,"authentication is required")
	case errors.Is(err,ErrForbidden),errors.Is(err,ErrMembershipNotFound):
		writeError(w,http.StatusForbidden,"tenant-scoped moderation permission is required")
	case errors.Is(err,ErrModerationPolicyNotFound),errors.Is(err,ErrModerationCaseNotFound),
		errors.Is(err,ErrModerationAppealNotFound),errors.Is(err,ErrModerationSourceNotFound):
		writeError(w,http.StatusNotFound,"moderation resource not found")
	case errors.Is(err,ErrModerationPolicyConflict),errors.Is(err,ErrModerationPolicyNotApproved),
		errors.Is(err,ErrModerationSourceConflict),errors.Is(err,ErrModerationConflict),
		errors.Is(err,moderationdomain.ErrInvalidTransition),errors.Is(err,moderationdomain.ErrPolicyAppealsDisabled),
		errors.Is(err,moderationdomain.ErrAppealNotAssigned):
		writeError(w,http.StatusConflict,"moderation lifecycle precondition failed")
	case errors.Is(err,moderationdomain.ErrInvalidPolicy),errors.Is(err,moderationdomain.ErrInvalidSourceSnapshot),
		errors.Is(err,moderationdomain.ErrReasonCodeNotAllowed),errors.Is(err,moderationdomain.ErrActionCodeNotAllowed),
		errors.Is(err,moderationdomain.ErrIndependentReviewerRequired):
		writeError(w,http.StatusBadRequest,"moderation policy or actor constraint failed")
	default:
		writeError(w,http.StatusInternalServerError,"moderation operation failed")
	}
}

func (h *Handler) serveModeration(w http.ResponseWriter,r *http.Request) bool {
	parts:=strings.Split(strings.Trim(r.URL.Path,"/"),"/")
	if len(parts)<3||parts[0]!="v1"||parts[2]!="moderation" {
		return false
	}
	w.Header().Set("Cache-Control","private, no-store")
	if parts[1]=="operator" {
		return h.serveOperatorModeration(w,r,parts)
	}
	if parts[1]=="customer"||parts[1]=="professional" {
		return h.serveAuthorModeration(w,r,parts)
	}
	return false
}

func (h *Handler) serveOperatorModeration(w http.ResponseWriter,r *http.Request,parts []string) bool {
	actor,err:=h.actorForRole(r,RoleOperator)
	if err!=nil{writeModerationError(w,err);return true}
	if len(parts)==4&&parts[3]=="policies" {
		switch r.Method {
		case http.MethodGet:
			items,err:=h.Store.ListModerationPolicies(r.Context(),actor)
			if err!=nil{writeModerationError(w,err);return true}
			writeJSON(w,http.StatusOK,map[string]any{"policies":items})
		case http.MethodPost:
			var in struct{Policy moderationdomain.Policy `json:"policy"`}
			if err=decodeModerationJSON(r,&in);err!=nil{writeError(w,http.StatusBadRequest,"invalid moderation policy request");return true}
			raw,marshalErr:=json.Marshal(in.Policy)
			if marshalErr!=nil{writeError(w,http.StatusBadRequest,"invalid moderation policy request");return true}
			item,err:=h.Store.CreateModerationPolicyDraft(r.Context(),actor,raw)
			if err!=nil{writeModerationError(w,err);return true}
			writeJSON(w,http.StatusCreated,map[string]any{"policy":item})
		default:
			writeError(w,http.StatusMethodNotAllowed,"method not allowed")
		}
		return true
	}
	if len(parts)==6&&parts[3]=="policies"&&(parts[5]=="approve"||parts[5]=="retire")&&r.Method==http.MethodPost {
		var item ModerationPolicyRecord
		if parts[5]=="approve" { item,err=h.Store.ApproveModerationPolicy(r.Context(),actor,parts[4]) } else { item,err=h.Store.RetireModerationPolicy(r.Context(),actor,parts[4]) }
		if err!=nil{writeModerationError(w,err);return true}
		writeJSON(w,http.StatusOK,map[string]any{"policy":item})
		return true
	}
	if len(parts)==4&&parts[3]=="cases"&&r.Method==http.MethodGet {
		items,err:=h.Store.ListModerationCases(r.Context(),actor)
		if err!=nil{writeModerationError(w,err);return true}
		writeJSON(w,http.StatusOK,map[string]any{"cases":items})
		return true
	}
	if len(parts)==5&&parts[3]=="cases"&&r.Method==http.MethodGet {
		item,err:=h.Store.GetModerationCase(r.Context(),actor,parts[4])
		if err!=nil{writeModerationError(w,err);return true}
		writeJSON(w,http.StatusOK,map[string]any{"case":item.Case,"events":item.Events})
		return true
	}
	if len(parts)==6&&parts[3]=="cases"&&r.Method==http.MethodPost {
		switch parts[5] {
		case "start-review":
			item,err:=h.Store.StartModerationCaseReview(r.Context(),actor,parts[4])
			if err!=nil{writeModerationError(w,err);return true}
			writeJSON(w,http.StatusOK,map[string]any{"case":item})
		case "decision":
			var in struct{ActionCode string `json:"action_code"`;ReasonCode string `json:"reason_code"`;ReasonDetail string `json:"reason_detail"`}
			if err=decodeModerationJSON(r,&in);err!=nil{writeError(w,http.StatusBadRequest,"invalid moderation decision");return true}
			item,err:=h.Store.DecideModerationCase(r.Context(),actor,parts[4],in.ActionCode,in.ReasonCode,in.ReasonDetail)
			if err!=nil{writeModerationError(w,err);return true}
			writeJSON(w,http.StatusOK,map[string]any{"case":item})
		default:
			writeError(w,http.StatusNotFound,"not found")
		}
		return true
	}
	if len(parts)==4&&parts[3]=="appeals"&&r.Method==http.MethodGet {
		items,err:=h.Store.ListModerationAppeals(r.Context(),actor)
		if err!=nil{writeModerationError(w,err);return true}
		writeJSON(w,http.StatusOK,map[string]any{"appeals":items})
		return true
	}
	if len(parts)==6&&parts[3]=="appeals"&&r.Method==http.MethodPost {
		switch parts[5] {
		case "assign":
			var in struct{AssignedReviewerIdentityID string `json:"assigned_reviewer_identity_id"`}
			if err=decodeModerationJSON(r,&in);err!=nil{writeError(w,http.StatusBadRequest,"invalid moderation appeal assignment");return true}
			item,err:=h.Store.AssignModerationAppeal(r.Context(),actor,parts[4],in.AssignedReviewerIdentityID)
			if err!=nil{writeModerationError(w,err);return true}
			writeJSON(w,http.StatusOK,map[string]any{"appeal":item})
		case "decision":
			var in struct{Decision string `json:"decision"`;ReasonCode string `json:"reason_code"`;ReasonDetail string `json:"reason_detail"`}
			if err=decodeModerationJSON(r,&in);err!=nil{writeError(w,http.StatusBadRequest,"invalid moderation appeal decision");return true}
			item,err:=h.Store.DecideModerationAppeal(r.Context(),actor,parts[4],in.Decision,in.ReasonCode,in.ReasonDetail)
			if err!=nil{writeModerationError(w,err);return true}
			writeJSON(w,http.StatusOK,map[string]any{"appeal":item})
		default:
			writeError(w,http.StatusNotFound,"not found")
		}
		return true
	}
	writeError(w,http.StatusNotFound,"not found")
	return true
}

func (h *Handler) serveAuthorModeration(w http.ResponseWriter,r *http.Request,parts []string) bool {
	role:=RoleCustomer
	if parts[1]=="professional"{role=RoleProfessional}
	actor,err:=h.actorForRole(r,role)
	if err!=nil{writeModerationError(w,err);return true}
	if len(parts)==4&&parts[3]=="reports"&&r.Method==http.MethodPost {
		var in struct{
			SourceType string `json:"source_type"`
			SourceID string `json:"source_id"`
			PolicyVersion string `json:"policy_version"`
			ReasonCode string `json:"reason_code"`
			ReasonDetail string `json:"reason_detail"`
			EvidenceRefs []string `json:"evidence_refs"`
		}
		if err=decodeModerationJSON(r,&in);err!=nil{writeError(w,http.StatusBadRequest,"invalid moderation report");return true}
		snapshot,err:=h.resolveModerationSource(r.Context(),actor.TenantID,in.SourceType,in.SourceID)
		if err!=nil{writeModerationError(w,err);return true}
		item,err:=h.Store.CreateModerationReport(r.Context(),actor,snapshot,in.PolicyVersion,in.ReasonCode,in.ReasonDetail,in.EvidenceRefs)
		if err!=nil{writeModerationError(w,err);return true}
		writeJSON(w,http.StatusCreated,map[string]any{"case":item})
		return true
	}
	if len(parts)==4&&parts[3]=="notices"&&r.Method==http.MethodGet {
		items,err:=h.Store.ListModerationNotices(r.Context(),actor)
		if err!=nil{writeModerationError(w,err);return true}
		writeJSON(w,http.StatusOK,map[string]any{"notices":items})
		return true
	}
	if len(parts)==4&&parts[3]=="appeals"&&r.Method==http.MethodGet {
		items,err:=h.Store.ListAuthorModerationAppeals(r.Context(),actor)
		if err!=nil{writeModerationError(w,err);return true}
		writeJSON(w,http.StatusOK,map[string]any{"appeals":items})
		return true
	}
	if len(parts)==6&&parts[3]=="cases"&&parts[5]=="appeals"&&r.Method==http.MethodPost {
		var in struct{ReasonCode string `json:"reason_code"`;Reason string `json:"reason"`}
		if err=decodeModerationJSON(r,&in);err!=nil{writeError(w,http.StatusBadRequest,"invalid moderation appeal");return true}
		item,err:=h.Store.SubmitModerationAppeal(r.Context(),actor,parts[4],in.ReasonCode,in.Reason)
		if err!=nil{writeModerationError(w,err);return true}
		writeJSON(w,http.StatusCreated,map[string]any{"appeal":item})
		return true
	}
	writeError(w,http.StatusNotFound,"not found")
	return true
}
