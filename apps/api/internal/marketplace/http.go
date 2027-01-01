package marketplace

import (
 "context"
 "encoding/json"
 "errors"
 "net/http"
 "strings"
 "time"

	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/consent"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/marketplace/b2bintegration"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/adapters"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/marketconfig"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/messaging/chat"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/messaging/notifications"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/supportcopilot"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/trust/contact"
)

type SecurityTelemetry interface {
	RecordSecurityEvent(category, outcome string)
}

type OTPDelivery interface { SendOTP(ctx context.Context,phone,code,idempotencyKey string) error }

type Handler struct {
 Store *Store
 Chat *chat.Service
 ModerationSources map[string]ModerationSourceResolver
 InvoicePolicyResolver InvoicePolicyResolver
 InvoiceCorrectionEvidenceResolver InvoiceCorrectionEvidenceResolver
 Referrals ReferralAttributor
 Consent *consent.Service
	ContactRelay *contact.Service
	ProfessionalTracking professionalTrackingHTTPService
 NotificationPreferences notifications.TransactionalPreferenceStore
 TestModeRole Role
 TestModeIdentityID string
 B2BCredentials *b2bintegration.CredentialService
 Evidence *EvidenceService
 Privacy *PrivacyService
 SupportEscalationTemplates ApprovedTemplateResolver
 SupportCopilot *supportcopilot.Service
 OTPCode string
 TestMode bool
 OTPPepper []byte
 SessionPepper []byte
 OfflineSyncEncryptionKey []byte
 OfflineSyncKeyRing *OfflineSyncKeyRing
 SecurityTelemetry SecurityTelemetry
 OTPDelivery OTPDelivery
 AccessTTL time.Duration
 RefreshTTL time.Duration
 DefaultTenantID string
 DefaultMarketCode string
 BootstrapOperatorPhone string
 CookieSecure bool
 IdentityVerifiers map[adapters.IdentityProvider]adapters.IdentityTokenVerifier
 IdentityMarketMatrix *marketconfig.Matrix
 IdentityNonceStore IdentityNonceStore
 GeocodingMatrix *marketconfig.Matrix
 Geocoders map[string]adapters.Geocoder
 GeocodingRunner adapters.Runner
}

func (h *Handler) ServeHTTP(w http.ResponseWriter,r *http.Request) {
 w.Header().Set("Content-Type","application/json")
 if strings.HasPrefix(r.URL.Path,"/v1/auth/") { w.Header().Set("Cache-Control","no-store") }
 if r.URL.Path==b2bCredentialRoute||strings.HasPrefix(r.URL.Path,b2bCredentialRoute+"/") { w.Header().Set("Cache-Control","no-store");w.Header().Set("Pragma","no-cache") }
 if r.URL.Path==invoiceAPIBase||strings.HasPrefix(r.URL.Path,invoiceAPIBase+"/") { w.Header().Set("Cache-Control","no-store");w.Header().Set("Pragma","no-cache") }
 if r.URL.Path==professionalInvoiceRequestPath||r.URL.Path==professionalInvoicesPath||strings.HasPrefix(r.URL.Path,professionalInvoicesPath+"/") { w.Header().Set("Cache-Control","no-store");w.Header().Set("Pragma","no-cache") }
 if r.URL.Path==supportKnowledgeTenantPath||strings.HasPrefix(r.URL.Path,supportKnowledgeTenantPath+"/")||r.URL.Path==supportKnowledgePlatformPath||strings.HasPrefix(r.URL.Path,supportKnowledgePlatformPath+"/") { w.Header().Set("Cache-Control","private, no-store");w.Header().Set("Pragma","no-cache") }
 if strings.HasPrefix(r.URL.Path,"/v1/support/escalation/") { w.Header().Set("Cache-Control","private, no-store");w.Header().Set("Pragma","no-cache") }
 if strings.Contains(r.URL.Path,"/contact-relay/") { w.Header().Set("Cache-Control","private, no-store");w.Header().Set("Pragma","no-cache") }
 if !h.enforceCookieCSRF(w,r) { return }
 if h.serveOrderChat(w,r) { return }
 if h.serveOrderContactRelay(w,r) { return }
 if h.serveOrderChatSupportAccess(w,r) { return }
 if h.serveIdentityPrivacy(w,r) { return }
 if h.serveNotificationPreferences(w,r) { return }
 if h.serveConsent(w,r) { return }
	if h.serveProfessionalTracking(w,r) { return }
 if h.serveProfessionalAcademy(w,r) { return }
 if h.serveTrustCredentials(w,r) { return }
 if h.serveModeration(w,r) { return }
 if h.serveOrderReviews(w,r) { return }
 if h.serveB2BCredentials(w,r) { return }
 if h.serveIncidentEvidence(w,r) { return }
 if h.serveFinanceRules(w,r) { return }
 if h.serveFinanceInvoices(w,r) { return }
 if h.servePublicGrowthContent(w,r) { return }
 if h.serveGrowthContent(w,r) { return }
 if h.serveSupportCopilot(w,r) { return }
 if h.serveSupportKnowledge(w,r) { return }
 if h.serveSupportEscalation(w,r) { return }
 if h.serveProfessionalOfflineSync(w,r) { return }
 if h.serveSupportAgentPermissions(w,r) { return }
	if h.serveAIProductForecasts(w,r) { return }
	if h.serveDispatchForecast(w,r) { return }
	if h.serveDispatchChoices(w,r) { return }
	if h.serveDispatchRanking(w,r) { return }
	if h.serveDispatchStrategy(w,r) { return }
	if h.serveDispatchReassignment(w,r) { return }
	if h.serveDispatchCapacity(w,r) { return }
 if h.serveIdentityMemberships(w,r) { return }
 if h.serveMaintenanceContracts(w,r) { return }
 if h.serveIdentityAddressRoutes(w,r) { return }
 if h.serveSupportTeams(w,r) { return }
 if h.servePlatformMarketTrafficClass(w,r) { return }
 if h.serveMVP(w,r) { return }
 switch {
 case r.Method==http.MethodGet&&r.URL.Path=="/healthz":
  // Liveness only reports that the API process can serve requests.
  writeJSON(w,http.StatusOK,map[string]string{"status":"ok"})
 case r.Method==http.MethodGet&&r.URL.Path=="/readyz":
  // Readiness includes PostgreSQL and fails closed if the dependency is absent.
  if h.Store==nil || h.Store.DB==nil { writeError(w,http.StatusServiceUnavailable,"database unavailable");return }
  if err:=h.Store.Health(r.Context());err!=nil{writeError(w,http.StatusServiceUnavailable,"database unavailable");return}
  writeJSON(w,http.StatusOK,map[string]string{"status":"ready"})
 case r.Method==http.MethodPost&&r.URL.Path=="/v1/test/otp/verify":
  h.verifyTestOTP(w,r)
 case r.Method==http.MethodPost&&r.URL.Path=="/v1/auth/otp/request":
  h.requestOTP(w,r)
 case r.Method==http.MethodPost&&r.URL.Path=="/v1/auth/otp/verify":
  h.verifyOTP(w,r)
 case r.Method==http.MethodPost&&r.URL.Path=="/v1/auth/session/refresh":
  h.refreshSession(w,r)
 case r.Method==http.MethodPost&&r.URL.Path=="/v1/auth/session/revoke":
  h.revokeSession(w,r)
 case r.Method==http.MethodGet&&r.URL.Path=="/v1/auth/me":
  h.authMe(w,r)
 case r.Method==http.MethodPost&&r.URL.Path=="/v1/auth/devices":
  h.registerDevice(w,r)
 case r.Method==http.MethodGet&&r.URL.Path=="/v1/auth/devices":
  h.listDevices(w,r)
 case r.Method==http.MethodDelete&&strings.HasPrefix(r.URL.Path,"/v1/auth/devices/"):
  h.revokeDevice(w,r)
 case r.Method==http.MethodGet&&strings.HasPrefix(r.URL.Path,"/v1/orders/"):
  h.getOrder(w,r)
 case r.Method==http.MethodPost&&r.URL.Path=="/v1/orders":
  h.createOrder(w,r)
 case r.Method==http.MethodPost&&strings.HasPrefix(r.URL.Path,"/v1/orders/")&&strings.HasSuffix(r.URL.Path,"/transition"):
  h.transitionOrder(w,r)
 default:writeError(w,http.StatusNotFound,"not found")
 }
}

func (h *Handler) verifyTestOTP(w http.ResponseWriter,r *http.Request){
 if !h.TestMode{writeError(w,http.StatusNotFound,"not found");return}
 var in struct{Phone string `json:"phone"`;Code string `json:"code"`}
 if json.NewDecoder(r.Body).Decode(&in)!=nil||in.Phone==""||in.Code==""{writeError(w,http.StatusBadRequest,"phone and code are required");return}
 if in.Code!=h.OTPCode{writeError(w,http.StatusUnauthorized,"invalid test code");return}
 writeJSON(w,http.StatusOK,map[string]string{"access_token":"test-session","customer_id":"test-customer"})
}

func (h *Handler) principal(r *http.Request)(SessionPrincipal,error){
 header:=r.Header.Get("Authorization")
 token:=strings.TrimSpace(strings.TrimPrefix(header,"Bearer "))
 if token=="" { token=cookieValue(r,accessCookieName) }
 if token=="" { return SessionPrincipal{},ErrSessionInvalid }
 if h.TestMode&&token=="test-session"{
  identityID:=h.TestModeIdentityID
  if identityID=="" { identityID="test-customer" }
  return SessionPrincipal{SessionID:"test-session",IdentityID:identityID,Phone:"+10000000000"},nil
 }
 if len(h.SessionPepper)<sessionPepperMinBytes{return SessionPrincipal{},ErrSessionInvalid}
 return h.Store.AuthenticateAccessToken(r.Context(),token,h.SessionPepper)
}

func (h *Handler) recordSecurityEvent(category, outcome string) {
	if h != nil && h.SecurityTelemetry != nil {
		h.SecurityTelemetry.RecordSecurityEvent(category, outcome)
	}
}

func (h *Handler) requestOTP(w http.ResponseWriter,r *http.Request){
 if h.TestMode{writeError(w,http.StatusNotFound,"not found");return}
 if h.OTPDelivery==nil||len(h.OTPPepper)<otpPepperMinBytes{writeError(w,http.StatusServiceUnavailable,"OTP delivery is not configured");return}
 var in struct{Phone string `json:"phone"`}
 if json.NewDecoder(r.Body).Decode(&in)!=nil||in.Phone==""{writeError(w,http.StatusBadRequest,"phone is required");return}
 normalized,normalizeErr:=NormalizeE164Phone(in.Phone);if normalizeErr!=nil{writeError(w,http.StatusBadRequest,"invalid phone number");return}
 code,err:=GenerateOTPCode();if err!=nil{writeError(w,http.StatusInternalServerError,"could not create OTP");return}
 challengeID,err:=h.Store.CreateOTPChallenge(r.Context(),normalized,code,h.OTPPepper,5*time.Minute,5)
 if err!=nil{
  status:=http.StatusBadRequest;if errors.Is(err,ErrOTPRateLimited){status=http.StatusTooManyRequests}
  writeError(w,status,err.Error());return
 }
 if h.DefaultTenantID=="" {
  _=h.Store.InvalidateOTPChallenge(r.Context(),challengeID)
  writeError(w,http.StatusServiceUnavailable,"default tenant is not configured");return
 }
 if err=h.Store.EnsureMembershipForPhone(r.Context(),normalized,h.DefaultTenantID,RoleCustomer);err!=nil {
  _=h.Store.InvalidateOTPChallenge(r.Context(),challengeID)
  writeError(w,http.StatusInternalServerError,"could not initialize customer membership");return
 }
 if h.BootstrapOperatorPhone!="" {
  bootstrapPhone,normalizeErr:=NormalizeE164Phone(h.BootstrapOperatorPhone)
  if normalizeErr!=nil {
   _=h.Store.InvalidateOTPChallenge(r.Context(),challengeID)
   writeError(w,http.StatusServiceUnavailable,"bootstrap operator phone is invalid");return
  }
  if normalized==bootstrapPhone {
   if err=h.Store.EnsureMembershipForPhone(r.Context(),normalized,h.DefaultTenantID,RoleOperator);err!=nil {
    _=h.Store.InvalidateOTPChallenge(r.Context(),challengeID)
    writeError(w,http.StatusInternalServerError,"could not initialize operator membership");return
   }
  }
 }
 if err=h.OTPDelivery.SendOTP(r.Context(),normalized,code,"otp:"+challengeID);err!=nil{
  _=h.Store.InvalidateOTPChallenge(r.Context(),challengeID)
  writeError(w,http.StatusBadGateway,"OTP delivery failed");return
 }
 writeJSON(w,http.StatusAccepted,map[string]any{"challenge_id":challengeID,"expires_in_seconds":300})
}

func (h *Handler) verifyOTP(w http.ResponseWriter,r *http.Request){
 if h.TestMode{writeError(w,http.StatusNotFound,"not found");return}
 var in struct{ChallengeID string `json:"challenge_id"`;Code string `json:"code"`}
 if json.NewDecoder(r.Body).Decode(&in)!=nil||in.ChallengeID==""||in.Code==""{writeError(w,http.StatusBadRequest,"challenge_id and code are required");return}
 verified,err:=h.Store.VerifyOTPChallenge(r.Context(),in.ChallengeID,in.Code,h.OTPPepper)
 if err!=nil{writeError(w,http.StatusUnauthorized,"invalid or expired OTP challenge");return}
 accessTTL,refreshTTL:=h.sessionTTLs()
 tokens,err:=h.Store.IssueSession(r.Context(),verified,h.SessionPepper,accessTTL,refreshTTL)
 if err!=nil{writeError(w,http.StatusInternalServerError,"could not issue session");return}
 if r.Header.Get("X-Session-Transport")=="cookie" {
  if err=h.setSessionCookies(w,tokens);err!=nil{writeError(w,http.StatusInternalServerError,"could not establish session cookies");return}
  h.recordSecurityEvent("session_refresh","success")
  writeJSON(w,http.StatusOK,map[string]any{"session_id":tokens.SessionID,"access_expires_at":tokens.AccessExpiresAt,"refresh_expires_at":tokens.RefreshExpiresAt})
  return
 }
 h.recordSecurityEvent("session_refresh","success")
 writeJSON(w,http.StatusOK,tokens)
}

func (h *Handler) refreshSession(w http.ResponseWriter,r *http.Request){
 if h.TestMode{writeError(w,http.StatusNotFound,"not found");return}
 var in struct{RefreshToken string `json:"refresh_token"`}
 refreshToken:=cookieValue(r,refreshCookieName)
 if refreshToken=="" && r.Header.Get("X-Session-Transport")!="cookie" {
  if json.NewDecoder(r.Body).Decode(&in)!=nil { h.recordSecurityEvent("session_refresh","invalid");writeError(w,http.StatusBadRequest,"refresh token is required");return }
  refreshToken=in.RefreshToken
 }
 if refreshToken==""{h.recordSecurityEvent("session_refresh","invalid");writeError(w,http.StatusBadRequest,"refresh token is required");return}
 accessTTL,refreshTTL:=h.sessionTTLs()
 tokens,err:=h.Store.RotateSession(r.Context(),refreshToken,h.SessionPepper,accessTTL,refreshTTL)
 if err!=nil{ outcome:="error";if errors.Is(err,ErrSessionReplay){outcome="replay"}else if errors.Is(err,ErrSessionInvalid){outcome="denied"};h.recordSecurityEvent("session_refresh",outcome);h.clearSessionCookies(w);writeError(w,http.StatusUnauthorized,"refresh token is invalid or has been replayed");return}
 if r.Header.Get("X-Session-Transport")=="cookie" || cookieValue(r,refreshCookieName)!="" {
  if err=h.setSessionCookies(w,tokens);err!=nil{h.recordSecurityEvent("session_refresh","error");writeError(w,http.StatusInternalServerError,"could not rotate session cookies");return}
  h.recordSecurityEvent("session_refresh","success")
  writeJSON(w,http.StatusOK,map[string]any{"session_id":tokens.SessionID,"access_expires_at":tokens.AccessExpiresAt,"refresh_expires_at":tokens.RefreshExpiresAt})
  return
 }
 h.recordSecurityEvent("session_refresh","success")
 writeJSON(w,http.StatusOK,tokens)
}

func (h *Handler) revokeSession(w http.ResponseWriter,r *http.Request){
 principal,err:=h.principal(r);if err!=nil{writeError(w,http.StatusUnauthorized,"unauthorized");return}
 if principal.SessionID=="test-session"{writeError(w,http.StatusNotImplemented,"test session revocation is not supported");return}
 token:=strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"),"Bearer "))
 if token=="" { token=cookieValue(r,accessCookieName) }
 if err=h.Store.RevokeSession(r.Context(),token,h.SessionPepper);err!=nil{writeError(w,http.StatusUnauthorized,"session is invalid");return}
 h.clearSessionCookies(w)
 writeJSON(w,http.StatusOK,map[string]string{"status":"revoked"})
}


func (h *Handler) registerDevice(w http.ResponseWriter, r *http.Request) {
	principal, err := h.principal(r)
	if err != nil { writeError(w, http.StatusUnauthorized, "unauthorized"); return }
	if principal.SessionID == "test-session" { writeError(w, http.StatusNotFound, "not found"); return }
	var in struct { Label string `json:"label"` }
	if json.NewDecoder(r.Body).Decode(&in) != nil || strings.TrimSpace(in.Label) == "" {
		writeError(w, http.StatusBadRequest, "device label is required"); return
	}
	device, err := h.Store.RegisterDevice(r.Context(), principal.IdentityID, principal.SessionID, in.Label)
	if err != nil {
		if errors.Is(err, ErrSessionInvalid) { writeError(w, http.StatusUnauthorized, "session is invalid"); return }
		writeError(w, http.StatusBadRequest, "could not register device"); return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"device": device})
}

func (h *Handler) listDevices(w http.ResponseWriter, r *http.Request) {
	principal, err := h.principal(r)
	if err != nil { writeError(w, http.StatusUnauthorized, "unauthorized"); return }
	if principal.SessionID == "test-session" { writeError(w, http.StatusNotFound, "not found"); return }
	devices, err := h.Store.ListDevices(r.Context(), principal.IdentityID)
	if err != nil { writeError(w, http.StatusInternalServerError, "could not list devices"); return }
	writeJSON(w, http.StatusOK, map[string]any{"devices": devices})
}

func (h *Handler) revokeDevice(w http.ResponseWriter, r *http.Request) {
	principal, err := h.principal(r)
	if err != nil { writeError(w, http.StatusUnauthorized, "unauthorized"); return }
	if principal.SessionID == "test-session" { writeError(w, http.StatusNotFound, "not found"); return }
	deviceID := strings.TrimPrefix(r.URL.Path, "/v1/auth/devices/")
	if deviceID == "" || strings.Contains(deviceID, "/") { writeError(w, http.StatusNotFound, "not found"); return }
	if err = h.Store.RevokeDevice(r.Context(), principal.IdentityID, deviceID); err != nil {
		if errors.Is(err, ErrDeviceNotFound) { writeError(w, http.StatusNotFound, "device not found"); return }
		writeError(w, http.StatusInternalServerError, "could not revoke device"); return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) authMe(w http.ResponseWriter,r *http.Request){
 principal,err:=h.principal(r);if err!=nil{writeError(w,http.StatusUnauthorized,"unauthorized");return}
 roles:=[]Role{RoleCustomer}
 if !h.TestMode {
  roles,err=h.Store.ListIdentityRoles(r.Context(),principal.IdentityID,h.DefaultTenantID)
  if err!=nil{writeError(w,http.StatusInternalServerError,"could not load memberships");return}
 }
 writeJSON(w,http.StatusOK,map[string]any{"session_id":principal.SessionID,"identity_id":principal.IdentityID,"phone":principal.Phone,"roles":roles})
}

func (h *Handler) getOrder(w http.ResponseWriter,r *http.Request){
 principal,err:=h.principal(r);if err!=nil{writeError(w,http.StatusUnauthorized,"unauthorized");return}
 id:=strings.TrimPrefix(r.URL.Path,"/v1/orders/")
 if id==""||strings.Contains(id,"/"){writeError(w,http.StatusNotFound,"not found");return}
 order,err:=h.Store.GetOrderForCustomer(r.Context(),id,principal.IdentityID)
 if err!=nil{writeError(w,http.StatusNotFound,"order not found");return}
 writeJSON(w,http.StatusOK,map[string]any{"order":order})
}

func (h *Handler) createOrder(w http.ResponseWriter,r *http.Request){
 if !h.TestMode{writeError(w,http.StatusNotImplemented,"order creation is disabled until production pricing and ledger policies are configured");return}
 principal,err:=h.principal(r);if err!=nil{writeError(w,http.StatusUnauthorized,"unauthorized");return}
 var in struct{AmountMinor int64 `json:"amount_minor"`;Currency string `json:"currency"`}
 if json.NewDecoder(r.Body).Decode(&in)!=nil{writeError(w,http.StatusBadRequest,"invalid JSON");return}
 order,created,err:=h.Store.CreateOrder(r.Context(),principal.IdentityID,r.Header.Get("Idempotency-Key"),in.AmountMinor,in.Currency)
 if err!=nil{
  status:=http.StatusBadRequest;if errors.Is(err,ErrInvalidAmount)||errors.Is(err,ErrInvalidCurrency){status=http.StatusUnprocessableEntity}
  writeError(w,status,err.Error());return
 }
 code:=http.StatusOK;if created{code=http.StatusCreated}
 writeJSON(w,code,map[string]any{"order":order,"created":created,"ledger":"simulated-test-only"})
}

func (h *Handler) transitionOrder(w http.ResponseWriter,r *http.Request){
 if !h.TestMode{writeError(w,http.StatusNotImplemented,"order transitions are disabled until production actor policy is configured");return}
 if _,err:=h.principal(r);err!=nil{writeError(w,http.StatusUnauthorized,"unauthorized");return}
 parts:=strings.Split(strings.Trim(r.URL.Path,"/"),"/")
 if len(parts)!=4{writeError(w,http.StatusNotFound,"not found");return}
 var in struct{To string `json:"to"`}
 if json.NewDecoder(r.Body).Decode(&in)!=nil{writeError(w,http.StatusBadRequest,"invalid JSON");return}
 order,err:=h.Store.TransitionOrder(r.Context(),parts[2],in.To)
 if err!=nil{if errors.Is(err,ErrInvalidTransition){writeError(w,http.StatusConflict,err.Error());return};writeError(w,http.StatusNotFound,"order not found or transition failed");return}
 writeJSON(w,http.StatusOK,map[string]any{"order":order})
}
func (h *Handler) sessionTTLs()(time.Duration,time.Duration){
 access,refresh:=h.AccessTTL,h.RefreshTTL
 if access==0{access=15*time.Minute};if refresh==0{refresh=30*24*time.Hour}
 return access,refresh
}
func writeJSON(w http.ResponseWriter,status int,v any){w.WriteHeader(status);_=json.NewEncoder(w).Encode(v)}
func writeError(w http.ResponseWriter,status int,message string){writeJSON(w,status,map[string]string{"error":message})}
