package marketplace

import (
    "encoding/json"
    "errors"
    "io"
    "net/http"
    "time"
    "strings"

    "github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/marketplace/b2bintegration"
)

const b2bCredentialRoute="/v1/operator/b2b-credentials"

func (h *Handler) serveB2BCredentials(w http.ResponseWriter,r *http.Request) bool {
    if r.URL.Path!=b2bCredentialRoute&&!strings.HasPrefix(r.URL.Path,b2bCredentialRoute+"/"){return false}
    w.Header().Set("Cache-Control","no-store")
    w.Header().Set("Pragma","no-cache")
    if h.TestMode{writeError(w,http.StatusNotFound,"not found");return true}
    if h.Store==nil{writeError(w,http.StatusServiceUnavailable,"credential management is unavailable");return true}
    principal,err:=h.principal(r)
    if err!=nil{writeError(w,http.StatusUnauthorized,"authentication is required");return true}
    if h.B2BCredentials==nil{writeError(w,http.StatusServiceUnavailable,"credential management is not configured");return true}

    if r.URL.Path==b2bCredentialRoute&&r.Method==http.MethodPost {
        var in struct{
            OrganizationID string `json:"organization_id"`
            PropertyIDs []string `json:"property_ids"`
            Scopes []b2bintegration.Scope `json:"scopes"`
            ExpiresAt *time.Time `json:"expires_at"`
            Reason string `json:"reason"`
        }
        if !decodeB2BCredentialBody(w,r,&in){return true}
        issued,issueErr:=h.B2BCredentials.IssueForOrganization(r.Context(),principal.IdentityID,
            b2bintegration.IssueCredentialInput{OrganizationID:in.OrganizationID,PropertyIDs:in.PropertyIDs,
                Scopes:in.Scopes,ExpiresAt:in.ExpiresAt,Reason:in.Reason})
        if issueErr!=nil{writeB2BCredentialError(w,issueErr);return true}
        writeJSON(w,http.StatusCreated,map[string]any{
            "credential_id":issued.ID,"token":issued.Token,"created_at":issued.CreatedAt,
            "expires_at":issued.ExpiresAt,"property_ids":issued.PropertyIDs,"scopes":issued.Scopes,
        })
        return true
    }

    if strings.HasPrefix(r.URL.Path,b2bCredentialRoute+"/")&&r.Method==http.MethodDelete {
        id:=strings.TrimPrefix(r.URL.Path,b2bCredentialRoute+"/")
        if id==""||strings.Contains(id,"/"){writeError(w,http.StatusNotFound,"not found");return true}
        var in struct{Reason string `json:"reason"`}
        if !decodeB2BCredentialBody(w,r,&in){return true}
        if err=h.B2BCredentials.RevokeForIdentity(r.Context(),principal.IdentityID,id,in.Reason);err!=nil{
            writeB2BCredentialError(w,err);return true
        }
        writeJSON(w,http.StatusOK,map[string]any{"credential_id":id,"status":"revoked"})
        return true
    }

    if r.URL.Path==b2bCredentialRoute{w.Header().Set("Allow","POST")}
    if strings.HasPrefix(r.URL.Path,b2bCredentialRoute+"/"){w.Header().Set("Allow","DELETE")}
    writeError(w,http.StatusMethodNotAllowed,"method not allowed")
    return true
}

func decodeB2BCredentialBody(w http.ResponseWriter,r *http.Request,dst any) bool {
    r.Body=http.MaxBytesReader(w,r.Body,16<<10)
    dec:=json.NewDecoder(r.Body)
    dec.DisallowUnknownFields()
    if err:=dec.Decode(dst);err!=nil{
        var maxErr *http.MaxBytesError
        if errors.As(err,&maxErr){writeError(w,http.StatusRequestEntityTooLarge,"credential request is too large")}else{writeError(w,http.StatusBadRequest,"invalid credential request")}
        return false
    }
    if err:=dec.Decode(new(any));err!=io.EOF{writeError(w,http.StatusBadRequest,"invalid credential request");return false}
    return true
}

func writeB2BCredentialError(w http.ResponseWriter,err error) {
    switch {
    case errors.Is(err,b2bintegration.ErrCredentialManagementDenied):
        writeError(w,http.StatusForbidden,"credential management is not authorized")
    case errors.Is(err,b2bintegration.ErrInvalidCredential):
        writeError(w,http.StatusBadRequest,"invalid credential request")
    case errors.Is(err,b2bintegration.ErrAccessDenied):
        writeError(w,http.StatusForbidden,"current identity does not have property access")
    case errors.Is(err,b2bintegration.ErrCredentialRepository):
        writeError(w,http.StatusInternalServerError,"credential operation failed")
    default:
        writeError(w,http.StatusInternalServerError,"credential operation failed")
    }
}
