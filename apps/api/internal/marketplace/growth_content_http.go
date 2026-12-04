package marketplace

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/growthcontent"
)

const publicGrowthContentPath = "/v1/public/growth-content/"
const maxPublicGrowthContentResponseBytes = 72 * 1024
const maxPublicGrowthManifestResponseBytes = 1 << 20
const maxGrowthContentQueueResponseBytes = 1 << 20
const maxGrowthContentDetailResponseBytes = 128 * 1024
const maxGrowthContentEventsResponseBytes = 512 * 1024
const defaultGrowthContentQueueLimit = 25
const maxGrowthContentQueueLimit = 50

// servePublicGrowthContent is deliberately unauthenticated and read-only. All
// key dimensions come from the path; Host and forwarded-host headers are never
// consulted for market, locale, service or region selection.
func (h *Handler) servePublicGrowthContent(w http.ResponseWriter, r *http.Request) bool {
	if !strings.HasPrefix(r.URL.Path, publicGrowthContentPath) {
		return false
	}
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeError(w, http.StatusMethodNotAllowed, "only GET is supported")
		return true
	}
	if strings.HasSuffix(r.URL.Path, "/") || strings.HasPrefix(r.URL.Path, "//") {
		writeError(w, http.StatusNotFound, "not found")
		return true
	}
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) < 4 || parts[0] != "v1" || parts[1] != "public" ||
		parts[2] != "growth-content" {
		writeError(w, http.StatusNotFound, "not found")
		return true
	}
	if len(parts) == 5 && parts[4] == "sitemap-manifest" {
		h.servePublicGrowthManifest(w, r, parts[3])
		return true
	}
	if r.URL.RawQuery != "" || len(parts) != 9 {
		writeError(w, http.StatusNotFound, "not found")
		return true
	}
	if h.Store == nil || h.Store.DB == nil {
		writeError(w, http.StatusServiceUnavailable, "public growth content is unavailable")
		return true
	}
	key := growthcontent.Key{
		Market: parts[3], Locale: parts[4], Service: parts[5], Region: parts[7],
	}
	resolver := growthcontent.PublicResolver{
		Repository: postgresGrowthContentRepository{store: h.Store},
	}
	page, err := resolver.Resolve(r.Context(), key, parts[6], parts[8])
	if err != nil {
		if errors.Is(err, growthcontent.ErrNotFound) || errors.Is(err, growthcontent.ErrInvalid) {
			writeError(w, http.StatusNotFound, "not found")
			return true
		}
		writeError(w, http.StatusServiceUnavailable, "public growth content is unavailable")
		return true
	}
	body, err := json.Marshal(page)
	if err != nil || len(body) > maxPublicGrowthContentResponseBytes {
		writeError(w, http.StatusInternalServerError, "public growth content response is unavailable")
		return true
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", page.CacheControl)
	w.Header().Set("CDN-Cache-Control", "no-store")
	w.Header().Set("Surrogate-Control", "no-store")
	w.Header().Set("ETag", page.ETag)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if matchesPublicGrowthETag(r.Header.Get("If-None-Match"), page.ETag) {
		w.WriteHeader(http.StatusNotModified)
		return true
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
	return true
}

func matchesPublicGrowthETag(header, etag string) bool {
	for _, candidate := range strings.Split(header, ",") {
		candidate = strings.TrimSpace(candidate)
		if candidate == "*" || candidate == etag || strings.TrimPrefix(candidate, "W/") == etag {
			return true
		}
	}
	return false
}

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
		detail:=growthContentVersionDetail(version)
		writeBoundedGrowthContentJSON(w,http.StatusCreated,map[string]any{"version":detail},maxGrowthContentDetailResponseBytes,"Growth content draft response is unavailable")
		return true

	case r.Method==http.MethodGet&&path=="/v1/operator/growth-content/versions":
		filter,cursor,limit,queryErr:=parseGrowthContentQueueQuery(r.URL.RawQuery)
		if queryErr!=nil{writeError(w,http.StatusBadRequest,"invalid Growth editorial queue query");return true}
		result,listErr:=service.ListVersions(r.Context(),growthcontent.Actor{TenantID:actor.TenantID,IdentityID:actor.SubjectID},filter,cursor,limit)
		if writeGrowthContentError(w,listErr){return true}
		summaries:=make([]growthContentVersionSummaryResponse,0,len(result.Versions))
		for _,version:=range result.Versions{
			summaries=append(summaries,growthContentVersionSummaryResponse{
				ID:version.ID,
				Page:growthContentPageSummaryResponse{
					Key:version.Page.Key,Version:version.Page.Version,
					ServiceSlug:version.Page.ServiceSlug,RegionSlug:version.Page.RegionSlug,
					Title:version.Page.Title,Description:version.Page.Description,
					Status:version.Page.Status,PublishedAt:optionalGrowthContentTime(version.Page.PublishedAt),
					ScheduledFor:optionalGrowthContentTime(version.Page.ScheduledFor),
				},
				AuthorIdentityID:version.AuthorIdentityID,
				ReviewerIdentityID:version.ReviewerIdentityID,
				PublisherIdentityID:version.PublisherIdentityID,
				ApprovalReference:version.ApprovalReference,
				AIProvenance:growthContentProvenance(version.AIProvenance),
				CreatedAt:version.CreatedAt,
				SubmittedAt:optionalGrowthContentTime(version.SubmittedAt),
				ApprovedAt:optionalGrowthContentTime(version.ApprovedAt),
				PublishedAt:optionalGrowthContentTime(version.PublishedAt),
			})
		}
		writeBoundedGrowthContentJSON(w,http.StatusOK,map[string]any{
			"versions":summaries,"next_cursor":result.NextCursor,"capabilities":result.Capabilities,
		},maxGrowthContentQueueResponseBytes,"Growth editorial queue response is unavailable")
		return true

	case r.Method==http.MethodGet&&strings.HasPrefix(path,"/v1/operator/growth-content/versions/"):
		parts:=strings.Split(strings.Trim(path,"/"),"/")
		if len(parts)==6&&parts[0]=="v1"&&parts[1]=="operator"&&parts[2]=="growth-content"&&parts[3]=="versions"&&parts[4]!=""&&parts[5]=="events"{
			events,eventErr:=service.ListEvents(r.Context(),growthcontent.Actor{TenantID:actor.TenantID,IdentityID:actor.SubjectID},parts[4])
			if writeGrowthContentError(w,eventErr){return true}
			writeBoundedGrowthContentJSON(w,http.StatusOK,map[string]any{"events":events},maxGrowthContentEventsResponseBytes,"Growth lifecycle history response is unavailable")
			return true
		}
		id:=strings.TrimPrefix(path,"/v1/operator/growth-content/versions/")
		if id==""||strings.Contains(id,"/"){writeError(w,http.StatusNotFound,"not found");return true}
		version,getErr:=service.GetVersionForActor(r.Context(),growthcontent.Actor{TenantID:actor.TenantID,IdentityID:actor.SubjectID},id)
		if writeGrowthContentError(w,getErr){return true}
		detail:=growthContentVersionDetail(version)
		writeBoundedGrowthContentJSON(w,http.StatusOK,map[string]any{"version":detail},maxGrowthContentDetailResponseBytes,"Growth content detail response is unavailable")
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

type growthContentPageSummaryResponse struct {
	Key growthcontent.Key `json:"key"`
	Version int `json:"version"`
	ServiceSlug string `json:"service_slug"`
	RegionSlug string `json:"region_slug"`
	Title string `json:"title"`
	Description string `json:"description"`
	Status growthcontent.Status `json:"status"`
	PublishedAt *time.Time `json:"published_at,omitempty"`
	ScheduledFor *time.Time `json:"scheduled_for,omitempty"`
}

type growthContentAIProvenanceResponse struct {
	Origin string `json:"origin"`
	Provider string `json:"provider,omitempty"`
	Model string `json:"model,omitempty"`
	PromptVersion string `json:"prompt_version,omitempty"`
	GeneratedAt *time.Time `json:"generated_at,omitempty"`
	SourceReferences []string `json:"source_references,omitempty"`
}

func growthContentProvenance(value growthcontent.AIProvenance) growthContentAIProvenanceResponse {
	return growthContentAIProvenanceResponse{
		Origin: value.Origin, Provider: value.Provider, Model: value.Model,
		PromptVersion: value.PromptVersion, GeneratedAt: optionalGrowthContentTime(value.GeneratedAt),
		SourceReferences: value.SourceReferences,
	}
}

type growthContentVersionSummaryResponse struct {
	ID string `json:"id"`
	Page growthContentPageSummaryResponse `json:"page"`
	AuthorIdentityID string `json:"author_identity_id"`
	ReviewerIdentityID string `json:"reviewer_identity_id,omitempty"`
	PublisherIdentityID string `json:"publisher_identity_id,omitempty"`
	ApprovalReference string `json:"approval_reference,omitempty"`
	AIProvenance growthContentAIProvenanceResponse `json:"ai_provenance"`
	CreatedAt time.Time `json:"created_at"`
	SubmittedAt *time.Time `json:"submitted_at,omitempty"`
	ApprovedAt *time.Time `json:"approved_at,omitempty"`
	PublishedAt *time.Time `json:"published_at,omitempty"`
}

type growthContentVersionDetailResponse struct {
	ID string `json:"id"`
	Page growthcontent.Page `json:"page"`
	AuthorIdentityID string `json:"author_identity_id"`
	ReviewerIdentityID string `json:"reviewer_identity_id,omitempty"`
	PublisherIdentityID string `json:"publisher_identity_id,omitempty"`
	ApprovalReference string `json:"approval_reference,omitempty"`
	AIProvenance growthcontent.AIProvenance `json:"ai_provenance"`
	CreatedAt time.Time `json:"created_at"`
	SubmittedAt *time.Time `json:"submitted_at,omitempty"`
	ApprovedAt *time.Time `json:"approved_at,omitempty"`
	PublishedAt *time.Time `json:"published_at,omitempty"`
}

func growthContentVersionDetail(version growthcontent.Version) growthContentVersionDetailResponse {
	return growthContentVersionDetailResponse{
		ID: version.ID, Page: version.Page, AuthorIdentityID: version.AuthorIdentityID,
		ReviewerIdentityID: version.ReviewerIdentityID, PublisherIdentityID: version.PublisherIdentityID,
		ApprovalReference: version.ApprovalReference, AIProvenance: version.AIProvenance,
		CreatedAt: version.CreatedAt,
		SubmittedAt: optionalGrowthContentTime(version.SubmittedAt),
		ApprovedAt: optionalGrowthContentTime(version.ApprovedAt),
		PublishedAt: optionalGrowthContentTime(version.PublishedAt),
	}
}

func optionalGrowthContentTime(value time.Time) *time.Time {
	if value.IsZero() {
		return nil
	}
	normalized := value.UTC()
	return &normalized
}

func parseGrowthContentQueueQuery(raw string)(growthcontent.ListFilter,string,int,error){
	values,err:=url.ParseQuery(raw)
	if err!=nil{return growthcontent.ListFilter{},"",0,growthcontent.ErrInvalid}
	allowed:=map[string]bool{"market":true,"locale":true,"service":true,"region":true,"status":true,"limit":true,"cursor":true}
	for name,items:=range values{
		if !allowed[name]||len(items)!=1{return growthcontent.ListFilter{},"",0,growthcontent.ErrInvalid}
		if name!="limit"&&items[0]==""{return growthcontent.ListFilter{},"",0,growthcontent.ErrInvalid}
	}
	limit:=defaultGrowthContentQueueLimit
	if rawLimit,ok:=values["limit"];ok{
		parsed,parseErr:=strconv.Atoi(rawLimit[0])
		if parseErr!=nil||parsed<1||parsed>maxGrowthContentQueueLimit{return growthcontent.ListFilter{},"",0,growthcontent.ErrInvalid}
		limit=parsed
	}
	cursor:=""
	if rawCursor,ok:=values["cursor"];ok{
		cursor=rawCursor[0]
		if cursor==""||len(cursor)>1024{return growthcontent.ListFilter{},"",0,growthcontent.ErrInvalid}
	}
	filter:=growthcontent.ListFilter{
		Market:values.Get("market"),Locale:values.Get("locale"),Service:values.Get("service"),
		Region:values.Get("region"),Status:growthcontent.Status(values.Get("status")),
	}
	return filter,cursor,limit,nil
}

func writeBoundedGrowthContentJSON(w http.ResponseWriter,status int,value any,maxBytes int,message string){
	w.Header().Set("Cache-Control","no-store")
	body,err:=json.Marshal(value)
	if err!=nil||len(body)>maxBytes{
		writeError(w,http.StatusInternalServerError,message)
		return
	}
	w.Header().Set("Content-Type","application/json")
	w.Header().Set("X-Content-Type-Options","nosniff")
	w.WriteHeader(status)
	_,_=w.Write(body)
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


// servePublicGrowthManifest exposes only canonical routing metadata for the
// current eligible published pages in one explicitly named market.
func (h *Handler) servePublicGrowthManifest(w http.ResponseWriter, r *http.Request, market string) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid sitemap manifest query")
		return
	}
	for name, values := range query {
		if (name != "limit" && name != "cursor") || len(values) != 1 {
			writeError(w, http.StatusBadRequest, "invalid sitemap manifest query")
			return
		}
	}
	limit := growthcontent.PublicManifestDefaultLimit
	if rawLimit, ok := query["limit"]; ok {
		parsed, parseErr := strconv.Atoi(rawLimit[0])
		if parseErr != nil || parsed < 1 || parsed > growthcontent.PublicManifestMaxLimit {
			writeError(w, http.StatusBadRequest, "limit must be between 1 and 1000")
			return
		}
		limit = parsed
	}
	cursor := ""
	if rawCursor, ok := query["cursor"]; ok {
		cursor = rawCursor[0]
		if cursor == "" || len(cursor) > 1024 {
			writeError(w, http.StatusBadRequest, "invalid sitemap manifest cursor")
			return
		}
	}
	if h.Store == nil || h.Store.DB == nil {
		writeError(w, http.StatusServiceUnavailable, "public growth content is unavailable")
		return
	}
	resolver := growthcontent.PublicManifestResolver{
		Repository: postgresGrowthContentRepository{store: h.Store},
	}
	manifest, err := resolver.List(r.Context(), market, cursor, limit)
	if err != nil {
		if errors.Is(err, growthcontent.ErrInvalid) {
			writeError(w, http.StatusBadRequest, "invalid sitemap manifest request")
			return
		}
		writeError(w, http.StatusServiceUnavailable, "public growth content is unavailable")
		return
	}
	body, err := json.Marshal(manifest)
	if err != nil || len(body) > maxPublicGrowthManifestResponseBytes {
		writeError(w, http.StatusInternalServerError, "public sitemap manifest response is unavailable")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", manifest.CacheControl)
	w.Header().Set("CDN-Cache-Control", "no-store")
	w.Header().Set("Surrogate-Control", "no-store")
	w.Header().Set("ETag", manifest.ETag)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if matchesPublicGrowthETag(r.Header.Get("If-None-Match"), manifest.ETag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}
