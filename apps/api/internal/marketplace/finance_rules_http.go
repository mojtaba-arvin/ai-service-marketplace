package marketplace

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/financerules"
)

const financeRuleAPIBase = "/v1/operator/finance-rules"
const financeRuleMaxRequestBytes = 64 << 10

type financeRuleDraftRequest struct {
	MarketID string `json:"market_id"`
	Currency string `json:"currency"`
	Kind financerules.Kind `json:"kind"`
	ValueClass financerules.ValueClass `json:"value_class"`
	Basis financerules.Basis `json:"basis"`
	Rate int64 `json:"rate"`
	Rounding financerules.Rounding `json:"rounding"`
	EffectiveFrom time.Time `json:"effective_from"`
	EffectiveUntil *time.Time `json:"effective_until,omitempty"`
	Priority int `json:"priority"`
	MinimumMinor *int64 `json:"minimum_minor,omitempty"`
	MaximumMinor *int64 `json:"maximum_minor,omitempty"`
	Provenance string `json:"provenance"`
	Reason string `json:"reason"`
}

type financeRuleApprovalRequest struct {
	ApprovalID string `json:"approval_id"`
	Reason string `json:"reason"`
}

type financeRuleScheduleRequest struct {
	ScheduledFor time.Time `json:"scheduled_for"`
	Reason string `json:"reason"`
}

type financeRuleRetireRequest struct {
	Reason string `json:"reason"`
}

type financeRuleRecordResponse struct {
	TenantID string `json:"tenant_id"`
	Rule financerules.Rule `json:"rule"`
	CreatedBy string `json:"created_by"`
	ApprovedBy string `json:"approved_by,omitempty"`
	PublishedBy string `json:"published_by,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	ApprovedAt *time.Time `json:"approved_at,omitempty"`
	ScheduledFor *time.Time `json:"scheduled_for,omitempty"`
	ActivatedAt *time.Time `json:"activated_at,omitempty"`
	RetiredAt *time.Time `json:"retired_at,omitempty"`
	LastReason string `json:"last_reason,omitempty"`
}

type financeRuleFieldChangeResponse struct {
	Field string `json:"field"`
	Before any `json:"before"`
	After any `json:"after"`
}

func financeRuleRecordDTO(record financerules.Record) financeRuleRecordResponse {
	return financeRuleRecordResponse{
		TenantID:record.TenantID,Rule:record.Rule,CreatedBy:record.CreatedBy,
		ApprovedBy:record.ApprovedBy,PublishedBy:record.PublishedBy,CreatedAt:record.CreatedAt,
		ApprovedAt:financeRuleOptionalTime(record.ApprovedAt),
		ScheduledFor:financeRuleOptionalTime(record.ScheduledFor),
		ActivatedAt:financeRuleOptionalTime(record.ActivatedAt),
		RetiredAt:financeRuleOptionalTime(record.RetiredAt),LastReason:record.LastReason,
	}
}

func financeRuleOptionalTime(value time.Time) *time.Time {
	if value.IsZero(){return nil}
	v:=value.UTC()
	return &v
}

func decodeFinanceRuleJSON(w http.ResponseWriter,r *http.Request,dst any) error {
	r.Body=http.MaxBytesReader(w,r.Body,financeRuleMaxRequestBytes)
	decoder:=json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err:=decoder.Decode(dst);err!=nil{return err}
	var extra any
	if err:=decoder.Decode(&extra);err!=io.EOF{return errors.New("request must contain one JSON value")}
	return nil
}

func (h *Handler) financeRuleService() financerules.Service {
	return financerules.Service{Repository:h.Store,Grants:h.Store,Markets:h.Store}
}

func (h *Handler) financeRuleActor(r *http.Request)(financerules.Actor,error) {
	actor,err:=h.platformOperatorForRequest(r)
	if err!=nil{return financerules.Actor{},err}
	return financerules.Actor{TenantID:actor.TenantID,IdentityID:actor.SubjectID},nil
}

func writeFinanceRuleError(w http.ResponseWriter,err error) {
	switch {
	case errors.Is(err,ErrSessionInvalid):
		writeError(w,http.StatusUnauthorized,"authentication required")
	case errors.Is(err,ErrForbidden),errors.Is(err,ErrMembershipNotFound),errors.Is(err,financerules.ErrLifecycleDenied):
		writeError(w,http.StatusForbidden,"finance rule action is not authorized")
	case errors.Is(err,financerules.ErrRuleNotFound):
		writeError(w,http.StatusNotFound,"finance rule version not found")
	case errors.Is(err,financerules.ErrLifecycleConflict):
		writeError(w,http.StatusConflict,"finance rule lifecycle conflict")
	case errors.Is(err,financerules.ErrInvalidRule),errors.Is(err,financerules.ErrInvalidInput):
		writeError(w,http.StatusBadRequest,"invalid finance rule request")
	default:
		writeError(w,http.StatusInternalServerError,"finance rule operation failed")
	}
}

func financeRuleVersion(raw string)(int,error) {
	v,err:=strconv.Atoi(raw)
	if err!=nil||v<1{return 0,financerules.ErrInvalidInput}
	return v,nil
}

func (h *Handler) serveFinanceRules(w http.ResponseWriter,r *http.Request) bool {
	if r.URL.Path!=financeRuleAPIBase && !strings.HasPrefix(r.URL.Path,financeRuleAPIBase+"/"){return false}
	w.Header().Set("Cache-Control","no-store")
	if h.Store==nil||h.Store.DB==nil{writeError(w,http.StatusServiceUnavailable,"finance rule storage unavailable");return true}
	actor,err:=h.financeRuleActor(r)
	if err!=nil{writeFinanceRuleError(w,err);return true}
	service:=h.financeRuleService()
	path:=strings.Trim(strings.TrimPrefix(r.URL.Path,financeRuleAPIBase),"/")
	if path=="" {
		if r.Method!=http.MethodPost{w.Header().Set("Allow",http.MethodPost);writeError(w,http.StatusMethodNotAllowed,"method not allowed");return true}
		var in financeRuleDraftRequest
		if err=decodeFinanceRuleJSON(w,r,&in);err!=nil{writeError(w,http.StatusBadRequest,"invalid finance rule draft body");return true}
		id,idErr:=newID();if idErr!=nil{writeError(w,http.StatusInternalServerError,"could not create finance rule");return true}
		rule:=financerules.Rule{ID:id,Version:1,MarketID:in.MarketID,Currency:in.Currency,Kind:in.Kind,
			ValueClass:in.ValueClass,Status:financerules.StatusDraft,Basis:in.Basis,Rate:in.Rate,
			Rounding:in.Rounding,EffectiveFrom:in.EffectiveFrom,EffectiveUntil:in.EffectiveUntil,
			Priority:in.Priority,MinimumMinor:in.MinimumMinor,MaximumMinor:in.MaximumMinor,Provenance:in.Provenance}
		record,createErr:=service.CreateDraft(r.Context(),actor,rule,in.Reason)
		if createErr!=nil{writeFinanceRuleError(w,createErr);return true}
		writeJSON(w,http.StatusCreated,financeRuleRecordDTO(record));return true
	}
	parts:=strings.Split(path,"/")
	if len(parts)==2 && parts[1]=="versions" && r.Method==http.MethodGet {
		versions,listErr:=service.ListVersions(r.Context(),actor,parts[0])
		if listErr!=nil{writeFinanceRuleError(w,listErr);return true}
		out:=make([]financeRuleRecordResponse,0,len(versions))
		for _,record:=range versions{out=append(out,financeRuleRecordDTO(record))}
		writeJSON(w,http.StatusOK,out);return true
	}
	if len(parts)==2 && parts[1]=="versions" && r.Method==http.MethodPost {
		var in financeRuleDraftRequest
		if err=decodeFinanceRuleJSON(w,r,&in);err!=nil{writeError(w,http.StatusBadRequest,"invalid finance rule version body");return true}
		versions,listErr:=service.ListVersions(r.Context(),actor,parts[0])
		if listErr!=nil{writeFinanceRuleError(w,listErr);return true}
		id:=parts[0]
		rule:=financerules.Rule{ID:id,Version:versions[0].Rule.Version+1,MarketID:in.MarketID,Currency:in.Currency,
			Kind:in.Kind,ValueClass:in.ValueClass,Status:financerules.StatusDraft,Basis:in.Basis,Rate:in.Rate,
			Rounding:in.Rounding,EffectiveFrom:in.EffectiveFrom,EffectiveUntil:in.EffectiveUntil,
			Priority:in.Priority,MinimumMinor:in.MinimumMinor,MaximumMinor:in.MaximumMinor,Provenance:in.Provenance}
		record,createErr:=service.CreateDraft(r.Context(),actor,rule,in.Reason)
		if createErr!=nil{writeFinanceRuleError(w,createErr);return true}
		writeJSON(w,http.StatusCreated,financeRuleRecordDTO(record));return true
	}
	if len(parts)==2 && parts[1]=="diff" && r.Method==http.MethodGet {
		q:=r.URL.Query()
		fromValues,toValues:=q["from_version"],q["to_version"]
		if len(fromValues)!=1||len(toValues)!=1{writeError(w,http.StatusBadRequest,"from_version and to_version are required once");return true}
		from,fromErr:=financeRuleVersion(fromValues[0]);to,toErr:=financeRuleVersion(toValues[0])
		if fromErr!=nil||toErr!=nil{writeError(w,http.StatusBadRequest,"invalid finance rule version");return true}
		changes,diffErr:=service.Diff(r.Context(),actor,parts[0],from,to)
		if diffErr!=nil{writeFinanceRuleError(w,diffErr);return true}
		out:=make([]financeRuleFieldChangeResponse,0,len(changes))
		for _,change:=range changes{out=append(out,financeRuleFieldChangeResponse{Field:change.Field,Before:change.Before,After:change.After})}
		writeJSON(w,http.StatusOK,out);return true
	}
	if len(parts)==3 && parts[1]=="versions" && r.Method==http.MethodGet {
		version,versionErr:=financeRuleVersion(parts[2]);if versionErr!=nil{writeError(w,http.StatusBadRequest,"invalid finance rule version");return true}
		record,getErr:=service.GetVersion(r.Context(),actor,parts[0],version)
		if getErr!=nil{writeFinanceRuleError(w,getErr);return true}
		writeJSON(w,http.StatusOK,financeRuleRecordDTO(record));return true
	}
	if len(parts)==4 && parts[1]=="versions" && r.Method==http.MethodPost {
		version,versionErr:=financeRuleVersion(parts[2]);if versionErr!=nil{writeError(w,http.StatusBadRequest,"invalid finance rule version");return true}
		switch parts[3] {
		case "preview":
			var input financerules.Input
			if err=decodeFinanceRuleJSON(w,r,&input);err!=nil{writeError(w,http.StatusBadRequest,"invalid finance rule preview body");return true}
			result,previewErr:=service.Preview(r.Context(),actor,parts[0],version,input)
			if previewErr!=nil{writeFinanceRuleError(w,previewErr);return true}
			if !result.PreviewOnly{writeError(w,http.StatusInternalServerError,"preview result was not read-only");return true}
			writeJSON(w,http.StatusOK,result);return true
		case "approve":
			var input financeRuleApprovalRequest
			if err=decodeFinanceRuleJSON(w,r,&input);err!=nil{writeError(w,http.StatusBadRequest,"invalid finance rule approval body");return true}
			record,transitionErr:=service.Approve(r.Context(),actor,parts[0],version,input.ApprovalID,input.Reason)
			if transitionErr!=nil{writeFinanceRuleError(w,transitionErr);return true}
			writeJSON(w,http.StatusOK,financeRuleRecordDTO(record));return true
		case "schedule":
			var input financeRuleScheduleRequest
			if err=decodeFinanceRuleJSON(w,r,&input);err!=nil{writeError(w,http.StatusBadRequest,"invalid finance rule schedule body");return true}
			record,transitionErr:=service.Schedule(r.Context(),actor,parts[0],version,input.ScheduledFor,input.Reason)
			if transitionErr!=nil{writeFinanceRuleError(w,transitionErr);return true}
			writeJSON(w,http.StatusOK,financeRuleRecordDTO(record));return true
		case "retire":
			var input financeRuleRetireRequest
			if err=decodeFinanceRuleJSON(w,r,&input);err!=nil{writeError(w,http.StatusBadRequest,"invalid finance rule retirement body");return true}
			record,transitionErr:=service.Retire(r.Context(),actor,parts[0],version,input.Reason)
			if transitionErr!=nil{writeFinanceRuleError(w,transitionErr);return true}
			writeJSON(w,http.StatusOK,financeRuleRecordDTO(record));return true
		}
	}
	writeError(w,http.StatusNotFound,"not found")
	return true
}
