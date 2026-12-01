package marketplace

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/growthcontent"
)

func (h *Handler) serveGrowthContent(w http.ResponseWriter,r *http.Request) bool {
	if !strings.HasPrefix(r.URL.Path,"/v1/operator/growth-content/"){return false}
	principal,err:=h.principal(r)
	if err!=nil{writeError(w,http.StatusUnauthorized,"unauthorized");return true}
	if principal.SessionID=="test-session"{writeError(w,http.StatusNotFound,"not found");return true}
	if h.Store==nil{writeError(w,http.StatusServiceUnavailable,"growth content is unavailable");return true}
	actor,err:=h.Store.ResolveActor(r.Context(),principal.IdentityID,h.DefaultTenantID,RoleOperator)
	if err!=nil{writeError(w,http.StatusForbidden,"active operator membership is required");return true}
	service:=h.Store.GrowthContentService()
	path:=strings.TrimRight(r.URL.Path,"/")
	switch{
	case r.Method==http.MethodPost&&path=="/v1/operator/growth-content/drafts":
		var in struct{
			Market string `json:"market"`
			Locale string `json:"locale"`
			Service string `json:"service"`
			Region string `json:"region"`
			ServiceSlug string `json:"service_slug"`
			RegionSlug string `json:"region_slug"`
			Title string `json:"title"`
			Description string `json:"description"`
			StructuredData json.RawMessage `json:"structured_data,omitempty"`
			Body string `json:"body"`
			Provenance growthcontent.AIProvenance `json:"provenance,omitempty"`
		}
		if err=decodeGrowthContentJSON(w,r,&in);err!=nil{writeError(w,http.StatusBadRequest,"invalid growth content draft");return true}
		page:=growthcontent.Page{
			Key:growthcontent.Key{Market:in.Market,Locale:in.Locale,Service:in.Service,Region:in.Region},
			ServiceSlug:in.ServiceSlug,RegionSlug:in.RegionSlug,Title:in.Title,
			Description:in.Description,StructuredData:in.StructuredData,Body:in.Body,
		}
		version,createErr:=service.CreateDraft(r.Context(),growthcontent.Actor{TenantID:actor.TenantID,IdentityID:actor.SubjectID},page,in.Provenance)
		if writeGrowthContentError(w,createErr){return true}
		writeJSON(w,http.StatusCreated,map[string]any{"version":version})
		return true

	case r.Method==http.MethodGet&&strings.HasPrefix(path,"/v1/operator/growth-content/versions/"):
		id:=strings.TrimPrefix(path,"/v1/operator/growth-content/versions/")
		if id==""||strings.Contains(id,"/"){writeError(w,http.StatusNotFound,"not found");return true}
		allowed:=false
		for _,action:=range []growthcontent.Action{growthcontent.ActionAuthor,growthcontent.ActionReview,growthcontent.ActionPublish}{
			ok,grantErr:=service.Grants.HasGrant(r.Context(),actor.TenantID,actor.SubjectID,action)
			if grantErr!=nil{writeError(w,http.StatusServiceUnavailable,"growth content authorization is unavailable");return true}
			if ok{allowed=true;break}
		}
		if !allowed{writeError(w,http.StatusForbidden,"growth content grant is required");return true}
		version,getErr:=service.Repository.GetVersion(r.Context(),actor.TenantID,id)
		if writeGrowthContentError(w,getErr){return true}
		writeJSON(w,http.StatusOK,map[string]any{"version":version})
		return true

	case r.Method==http.MethodPost&&strings.HasPrefix(path,"/v1/operator/growth-content/versions/"):
		parts:=strings.Split(strings.Trim(path,"/"),"/")
		if len(parts)!=6||parts[0]!="v1"||parts[1]!="operator"||parts[2]!="growth-content"||parts[3]!="versions"||parts[4]==""{
			writeError(w,http.StatusNotFound,"not found");return true
		}
		id,action:=parts[4],parts[5]
		switch action{
		case "submit":
			if _,err=service.Submit(r.Context(),growthcontent.Actor{TenantID:actor.TenantID,IdentityID:actor.SubjectID},id);writeGrowthContentError(w,err){return true}
		case "review":
			var in struct{Approve *bool `json:"approve"`;Reason string `json:"reason"`;ApprovalReference string `json:"approval_reference,omitempty"`}
			if err=decodeGrowthContentJSON(w,r,&in);err!=nil||in.Approve==nil{writeError(w,http.StatusBadRequest,"review request must include approve and reason");return true}
			if _,err=service.Review(r.Context(),growthcontent.Actor{TenantID:actor.TenantID,IdentityID:actor.SubjectID},id,*in.Approve,in.Reason,in.ApprovalReference);writeGrowthContentError(w,err){return true}
		case "publish":
			var in struct{Reason string `json:"reason"`;ScheduledFor string `json:"scheduled_for,omitempty"`}
			if err=decodeGrowthContentJSON(w,r,&in);err!=nil{writeError(w,http.StatusBadRequest,"invalid publish request");return true}
			var scheduled time.Time
			if in.ScheduledFor!=""{scheduled,err=time.Parse(time.RFC3339,in.ScheduledFor);if err!=nil{writeError(w,http.StatusBadRequest,"scheduled_for must be RFC3339");return true}}
			if _,err=service.Publish(r.Context(),growthcontent.Actor{TenantID:actor.TenantID,IdentityID:actor.SubjectID},id,scheduled,in.Reason);writeGrowthContentError(w,err){return true}
		case "unpublish":
			var in struct{Reason string `json:"reason"`}
			if err=decodeGrowthContentJSON(w,r,&in);err!=nil{writeError(w,http.StatusBadRequest,"invalid unpublish request");return true}
			if _,err=service.Unpublish(r.Context(),growthcontent.Actor{TenantID:actor.TenantID,IdentityID:actor.SubjectID},id,in.Reason);writeGrowthContentError(w,err){return true}
		case "retire":
			var in struct{Reason string `json:"reason"`}
			if err=decodeGrowthContentJSON(w,r,&in);err!=nil{writeError(w,http.StatusBadRequest,"invalid retire request");return true}
			if _,err=service.Retire(r.Context(),growthcontent.Actor{TenantID:actor.TenantID,IdentityID:actor.SubjectID},id,in.Reason);writeGrowthContentError(w,err){return true}
		default:
			writeError(w,http.StatusNotFound,"not found");return true
		}
		writeJSON(w,http.StatusOK,map[string]string{"status":"updated"})
		return true
	}
	writeError(w,http.StatusNotFound,"not found")
	return true
}

func decodeGrowthContentJSON(w http.ResponseWriter,r *http.Request,dst any)error{
	decoder:=json.NewDecoder(http.MaxBytesReader(w,r.Body,128*1024))
	decoder.DisallowUnknownFields()
	if err:=decoder.Decode(dst);err!=nil{return err}
	if err:=decoder.Decode(new(any));err!=io.EOF{return errors.New("request must contain one JSON object")}
	return nil
}
func writeGrowthContentError(w http.ResponseWriter,err error)bool{
	if err==nil{return false}
	switch{
	case errors.Is(err,growthcontent.ErrUnauthorized):
		writeError(w,http.StatusForbidden,"growth content grant is required")
	case errors.Is(err,growthcontent.ErrInvalid):
		writeError(w,http.StatusBadRequest,"invalid growth content request")
	case errors.Is(err,growthcontent.ErrNotFound):
		writeError(w,http.StatusNotFound,"growth content version not found")
	case errors.Is(err,growthcontent.ErrConflict):
		writeError(w,http.StatusConflict,"growth content lifecycle conflict")
	case errors.Is(err,growthcontent.ErrIneligible):
		writeError(w,http.StatusConflict,"market, locale, service or region is no longer eligible")
	default:
		writeError(w,http.StatusInternalServerError,"growth content operation failed")
	}
	return true
}
