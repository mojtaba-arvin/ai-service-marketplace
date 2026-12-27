package marketplace

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/consent"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/trust/verification"
)

var (
	ErrTrustPolicyUnavailable = errors.New("exact trust market policy or provider capability is unavailable")
	ErrTrustCategoryNotRestricted = errors.New("category has no configured trust credential requirement")
	ErrTrustCredentialIdempotencyConflict = errors.New("idempotency key was reused for a different credential request")
	ErrTrustCredentialNotFound = errors.New("trust credential not found")
	ErrTrustConsentRequired = errors.New("current purpose-specific consent is required")
	ErrTrustCredentialInternalSource = errors.New("Academy assessment evidence can only be submitted through the internal Academy flow")
)

type TrustCredentialCheckRequest struct {
	MarketID string `json:"market_id"`
	Locale string `json:"locale"`
	CategoryID string `json:"category_id"`
	CheckID string `json:"check_id"`
}

type ProfessionalCredentialView struct {
	ID string `json:"id"`
	MarketID string `json:"market_id"`
	Locale string `json:"locale"`
	PolicyVersion string `json:"policy_version"`
	ServiceRisk string `json:"service_risk"`
	CheckID string `json:"check_id"`
	Status string `json:"status"`
	CheckedAt time.Time `json:"checked_at"`
	ExpiresAt time.Time `json:"expires_at"`
	ReviewDueAt time.Time `json:"review_due_at"`
}

type trustCredentialRecord struct {
	ID string
	TenantID string
	ProviderID string
	SubjectIdentityID string
	MarketID string
	Locale string
	PolicyVersion string
	ServiceRisk string
	CheckID string
	AdapterID string
	Status verification.Status
	ProviderOutcome verification.Outcome
	EvidenceID string
	ProviderReference string
	ConsentID *string
	ConsentPolicyVersion *string
	ConsentDocumentSHA256 *string
	ConsentGrantedAt *time.Time
	CheckedAt time.Time
	ExpiresAt time.Time
	ReviewDueAt time.Time
	ReviewerIdentityID *string
	DecisionReason string
	IdempotencyKey string
	RequestSHA256 string
	CreatedAt time.Time
	UpdatedAt time.Time
}

func (s *Store) StartTrustCredentialCheck(
	ctx context.Context,
	actor Actor,
	request TrustCredentialCheckRequest,
	idempotencyKey string,
	evidence *EvidenceService,
) (ProfessionalCredentialView, error) {
	return s.startTrustCredentialCheck(ctx, actor, request, idempotencyKey, evidence, false)
}

func (s *Store) startTrustCredentialCheck(
	ctx context.Context,
	actor Actor,
	request TrustCredentialCheckRequest,
	idempotencyKey string,
	evidence *EvidenceService,
	internalAcademy bool,
) (ProfessionalCredentialView, error) {
	if s == nil || s.DB == nil || actor.Role != RoleProfessional ||
		strings.TrimSpace(actor.SubjectID) == "" || strings.TrimSpace(actor.TenantID) == "" {
		return ProfessionalCredentialView{}, ErrForbidden
	}
	if strings.TrimSpace(idempotencyKey) == "" || len(idempotencyKey) > 200 ||
		strings.TrimSpace(request.MarketID) != request.MarketID ||
		strings.TrimSpace(request.Locale) != request.Locale ||
		strings.TrimSpace(request.CategoryID) != request.CategoryID ||
		strings.TrimSpace(request.CheckID) != request.CheckID {
		return ProfessionalCredentialView{}, ErrTrustCredentialIdempotencyConflict
	}
	if evidence == nil || evidence.Storage == nil {
		return ProfessionalCredentialView{}, ErrTrustEvidenceUnavailable
	}
	if s.TrustRuntime == nil {
		return ProfessionalCredentialView{}, ErrTrustPolicyUnavailable
	}

	policy, requirement, restricted, available := s.TrustRuntime.Requirement(
		actor.TenantID, request.MarketID, request.Locale, request.CategoryID, request.CheckID,
	)
	if !restricted {
		return ProfessionalCredentialView{}, ErrTrustCategoryNotRestricted
	}
	if !available {
		return ProfessionalCredentialView{}, ErrTrustPolicyUnavailable
	}
	if requirement.AdapterID == verification.AcademyAssessmentAdapterID && !internalAcademy {
		return ProfessionalCredentialView{}, ErrTrustCredentialInternalSource
	}
	if internalAcademy && requirement.AdapterID != verification.AcademyAssessmentAdapterID {
		return ProfessionalCredentialView{}, ErrTrustCredentialInternalSource
	}

	requestHash, err := trustCredentialRequestHash(actor, request, policy, requirement)
	if err != nil {
		return ProfessionalCredentialView{}, err
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return ProfessionalCredentialView{}, err
	}
	defer tx.Rollback(ctx)

	// Serialize the same tenant/subject/idempotency tuple before checking for
	// an existing result or invoking an external provider. Length prefixes
	// keep the PostgreSQL text key unambiguous without embedding NUL bytes.
	lockKey := fmt.Sprintf("%d:%s%d:%s%d:%s",
		len(actor.TenantID), actor.TenantID, len(actor.SubjectID), actor.SubjectID,
		len(idempotencyKey), idempotencyKey)
	if _, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 0))", lockKey); err != nil {
		return ProfessionalCredentialView{}, err
	}

	// A replay returns the original result without making another provider call
	// or requiring consent to be re-granted for the already completed request.
	existing, err := scanTrustCredentialRecord(tx.QueryRow(ctx, trustCredentialSelect+`
		WHERE tenant_id=$1 AND subject_identity_id=$2 AND idempotency_key=$3
		FOR UPDATE
	`, actor.TenantID, actor.SubjectID, idempotencyKey))
	if err == nil {
		if existing.RequestSHA256 != requestHash {
			return ProfessionalCredentialView{}, ErrTrustCredentialIdempotencyConflict
		}
		if err = tx.Commit(ctx); err != nil {
			return ProfessionalCredentialView{}, err
		}
		return professionalCredentialView(existing), nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return ProfessionalCredentialView{}, err
	}

	var providerID string
	var currentMarketPolicyVersion string
	err = tx.QueryRow(ctx, `
		SELECT p.id,m.policy_version
		FROM provider_profiles p
		JOIN provider_market_memberships pm
		  ON pm.provider_id=p.id AND pm.tenant_id=p.tenant_id
		 AND pm.market_code=$3 AND pm.active=true
		JOIN provider_service_areas sa
		  ON sa.provider_id=p.id AND sa.market_code=pm.market_code AND sa.active=true
		JOIN provider_skills ps
		  ON ps.provider_id=p.id AND ps.category_id=$4
		JOIN market_category_visibility visibility
		  ON visibility.market_code=pm.market_code AND visibility.category_id=ps.category_id
		 AND visibility.visible=true
		JOIN markets m ON m.code=pm.market_code AND m.enabled=true
		JOIN market_locales ml ON ml.market_code=m.code AND ml.locale=$5
		WHERE p.tenant_id=$1 AND p.identity_id=$2 AND p.active=true
		LIMIT 1
		FOR SHARE OF p,pm,sa,ps,m,ml
	`, actor.TenantID, actor.SubjectID, request.MarketID, request.CategoryID, request.Locale).
		Scan(&providerID, &currentMarketPolicyVersion)
	if errors.Is(err, pgx.ErrNoRows) {
		return ProfessionalCredentialView{}, ErrForbidden
	}
	if err != nil {
		return ProfessionalCredentialView{}, err
	}
	if currentMarketPolicyVersion != policy.PolicyVersion {
		return ProfessionalCredentialView{}, ErrTrustPolicyUnavailable
	}

	now := time.Now().UTC()
	var consentRecord *consent.Consent
	var verificationConsent *verification.Consent
	if requirement.ConsentMode == verification.ConsentRequired {
		record, value, consentErr := s.currentTrustConsentTx(
			ctx, tx, actor, request.MarketID, request.Locale, request.CheckID, now,
		)
		if consentErr != nil {
			return ProfessionalCredentialView{}, consentErr
		}
		consentRecord = &record
		verificationConsent = &value
	}

	service := s.TrustRuntime.Service
	staged := &stagedCredentialEvidence{}
	wrappedAdapters := make(map[string]verification.Adapter, len(service.Adapters))
	for adapterID, adapter := range service.Adapters {
		wrappedAdapters[adapterID] = &privateCredentialEvidenceAdapter{
			inner: adapter,
			evidence: evidence,
			staged: staged,
		}
	}
	service.Adapters = wrappedAdapters
	credential, err := service.RunCheck(
		ctx, policy, requirement, actor.SubjectID, idempotencyKey, verificationConsent, now,
	)
	if err != nil {
		if staged.ID != "" {
			_ = evidence.deleteStagedTrustCredentialEvidence(ctx, staged.ID)
		}
		return ProfessionalCredentialView{}, err
	}
	committed := false
	defer func() {
		if !committed && staged.ID != "" {
			_ = evidence.deleteStagedTrustCredentialEvidence(context.Background(), staged.ID)
		}
	}()

	evidenceID, ok := trustEvidenceID(credential.EvidenceRef)
	if !ok || staged.ID == "" || evidenceID != staged.ID {
		return ProfessionalCredentialView{}, ErrTrustEvidenceInvalid
	}
	credentialID, err := newID()
	if err != nil {
		return ProfessionalCredentialView{}, err
	}
	// Credential evidence has no inherited retention default. An authorized
	// operator must set an explicit market/adopter retention date through the
	// separately permissioned evidence lifecycle endpoint.
	var retentionExpiresAt any
	if _, err = tx.Exec(ctx, `
		INSERT INTO trust_credential_evidence (
			id,tenant_id,provider_id,subject_identity_id,market_code,locale,policy_version,
			service_risk,check_id,media_type,size_bytes,retention_expires_at,legal_hold,
			deletion_state,created_at,updated_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,false,'active',$13,$13)
	`, staged.ID, actor.TenantID, providerID, actor.SubjectID, request.MarketID, request.Locale,
		policy.PolicyVersion, policy.ServiceRisk, requirement.CheckID, staged.MediaType,
		staged.SizeBytes, retentionExpiresAt, now); err != nil {
		return ProfessionalCredentialView{}, err
	}

	var consentID, consentVersion, consentDocumentSHA any
	var consentGrantedAt any
	if consentRecord != nil {
		consentID = consentRecord.ID
		consentVersion = consentRecord.PolicyVersion
		consentDocumentSHA = consentRecord.DocumentSHA256
		consentGrantedAt = consentRecord.GrantedAt
	}
	if _, err = tx.Exec(ctx, `
		INSERT INTO trust_credential_reviews (
			id,tenant_id,provider_id,subject_identity_id,market_code,locale,policy_version,
			service_risk,check_id,adapter_id,status,provider_outcome,evidence_id,provider_reference,
			consent_id,consent_policy_version,consent_document_sha256,consent_granted_at,
			checked_at,expires_at,review_due_at,idempotency_key,request_sha256,created_at,updated_at
		) VALUES (
			$1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,
			$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,$24
		)
	`, credentialID, actor.TenantID, providerID, actor.SubjectID, request.MarketID, request.Locale,
		policy.PolicyVersion, policy.ServiceRisk, requirement.CheckID, requirement.AdapterID,
		string(credential.Status), string(credential.ProviderOutcome), staged.ID, credential.ProviderReference,
		consentID, consentVersion, consentDocumentSHA, consentGrantedAt, credential.CheckedAt,
		credential.ExpiresAt, credential.ReviewDueAt, idempotencyKey, requestHash, now); err != nil {
		return ProfessionalCredentialView{}, err
	}

	eventID, err := newID()
	if err != nil {
		return ProfessionalCredentialView{}, err
	}
	var eventConsentID, eventConsentVersion any
	if consentRecord != nil {
		eventConsentID = consentRecord.ID
		eventConsentVersion = consentRecord.PolicyVersion
	}
	if _, err = tx.Exec(ctx, `
		INSERT INTO trust_credential_events (
			id,credential_id,tenant_id,action,actor_kind,actor_identity_id,reason,
			from_status,to_status,evidence_id,provider_reference,consent_id,
			consent_policy_version,created_at
		) VALUES ($1,$2,$3,'provider_result','provider_adapter',NULL,'',NULL,$4,$5,$6,$7,$8,$9)
	`, eventID, credentialID, actor.TenantID, string(credential.Status), staged.ID,
		credential.ProviderReference, eventConsentID, eventConsentVersion, credential.Events[0].At); err != nil {
		return ProfessionalCredentialView{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return ProfessionalCredentialView{}, err
	}
	committed = true
	return ProfessionalCredentialView{
		ID: credentialID,
		MarketID: request.MarketID,
		Locale: request.Locale,
		PolicyVersion: policy.PolicyVersion,
		ServiceRisk: policy.ServiceRisk,
		CheckID: requirement.CheckID,
		Status: string(credential.Status),
		CheckedAt: credential.CheckedAt,
		ExpiresAt: credential.ExpiresAt,
		ReviewDueAt: credential.ReviewDueAt,
	}, nil
}

func (s *Store) currentTrustConsentTx(
	ctx context.Context,
	tx pgx.Tx,
	actor Actor,
	marketID, locale, purpose string,
	now time.Time,
) (consent.Consent, verification.Consent, error) {
	if s.ConsentService == nil {
		return consent.Consent{}, verification.Consent{}, ErrTrustConsentRequired
	}
	scope := consent.Scope{TenantID: actor.TenantID, MarketID: marketID, Locale: locale, Purpose: purpose}
	required, err := s.ConsentService.Require(ctx, scope, actor.SubjectID)
	if errors.Is(err, consent.ErrPolicyUnavailable) {
		return consent.Consent{}, verification.Consent{}, ErrTrustPolicyUnavailable
	}
	if errors.Is(err, consent.ErrConsentRequired) || errors.Is(err, consent.ErrNotFound) {
		return consent.Consent{}, verification.Consent{}, ErrTrustConsentRequired
	}
	if err != nil {
		return consent.Consent{}, verification.Consent{}, err
	}
	policy, err := s.ConsentService.CurrentPolicy(ctx, scope)
	if errors.Is(err, consent.ErrPolicyUnavailable) {
		return consent.Consent{}, verification.Consent{}, ErrTrustPolicyUnavailable
	}
	if err != nil {
		return consent.Consent{}, verification.Consent{}, err
	}
	var current consent.Consent
	err = tx.QueryRow(ctx, `
		SELECT id,tenant_id,subject_identity_id,market_id,locale,purpose,policy_version,
			policy_published_at,document_sha256,grant_actor_identity_id,grant_source,
			granted_at,revoked_at,COALESCE(revoked_by_identity_id,''),COALESCE(revocation_reason,'')
		FROM consent_grants
		WHERE tenant_id=$1 AND subject_identity_id=$2 AND market_id=$3 AND locale=$4
		  AND purpose=$5 AND revoked_at IS NULL
		ORDER BY granted_at DESC,id DESC
		LIMIT 1
		FOR SHARE
	`, actor.TenantID, actor.SubjectID, marketID, locale, purpose).Scan(
		&current.ID, &current.TenantID, &current.SubjectID, &current.MarketID, &current.Locale,
		&current.Purpose, &current.PolicyVersion, &current.PolicyPublishedAt,
		&current.DocumentSHA256, &current.GrantActorID, &current.GrantSource,
		&current.GrantedAt, &current.RevokedAt, &current.RevokedBy, &current.RevocationReason,
	)
	if err != nil || current.ID != required.ID || !current.ActiveFor(scope, actor.SubjectID, policy, now) {
		return consent.Consent{}, verification.Consent{}, ErrTrustConsentRequired
	}
	return current, verification.Consent{
		SubjectRef: actor.SubjectID,
		Purpose: purpose,
		EvidenceRef: "private://consent/" + current.ID,
		PolicyVersion: current.PolicyVersion,
		GrantedAt: current.GrantedAt,
		RevokedAt: current.RevokedAt,
	}, nil
}

func trustCredentialRequestHash(actor Actor, request TrustCredentialCheckRequest, policy verification.Policy, requirement verification.Requirement) (string, error) {
	payload := struct {
		TenantID string `json:"tenant_id"`
		SubjectID string `json:"subject_id"`
		MarketID string `json:"market_id"`
		Locale string `json:"locale"`
		CategoryID string `json:"category_id"`
		PolicyVersion string `json:"policy_version"`
		ServiceRisk string `json:"service_risk"`
		CheckID string `json:"check_id"`
		AdapterID string `json:"adapter_id"`
		Capability string `json:"capability"`
		ConsentMode string `json:"consent_mode"`
		RequirementCategoryID string `json:"requirement_category_id"`
		RecheckAfter string `json:"recheck_after"`
		ExpiresAfter string `json:"expires_after"`
		RequiresReview bool `json:"requires_review"`
	}{
		TenantID: actor.TenantID, SubjectID: actor.SubjectID, MarketID: request.MarketID,
		Locale: request.Locale, CategoryID: request.CategoryID, PolicyVersion: policy.PolicyVersion,
		ServiceRisk: policy.ServiceRisk, CheckID: requirement.CheckID, AdapterID: requirement.AdapterID,
		Capability: requirement.Capability, ConsentMode: string(requirement.ConsentMode),
		RequirementCategoryID: requirement.CategoryID, RecheckAfter: requirement.RecheckAfter.String(),
		ExpiresAfter: requirement.ExpiresAfter.String(), RequiresReview: requirement.RequiresReview,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

func trustEvidenceID(reference string) (string, bool) {
	const prefix = "private://trust/credential-evidence/"
	id := strings.TrimPrefix(reference, prefix)
	if id == reference || len(id) != 32 {
		return "", false
	}
	for _, char := range id {
		if !((char >= '0' && char <= '9') || (char >= 'a' && char <= 'f')) {
			return "", false
		}
	}
	return id, true
}

const trustCredentialSelect = "SELECT id,tenant_id,provider_id,subject_identity_id,market_code,locale," +
	"policy_version,service_risk,check_id,adapter_id,status,provider_outcome,evidence_id," +
	"provider_reference,consent_id,consent_policy_version,consent_document_sha256," +
	"consent_granted_at,checked_at,expires_at,review_due_at,reviewer_identity_id," +
	"decision_reason,idempotency_key,request_sha256,created_at,updated_at " +
	"FROM trust_credential_reviews"

func scanTrustCredentialRecord(row pgx.Row) (trustCredentialRecord, error) {
	var record trustCredentialRecord
	err := row.Scan(
		&record.ID, &record.TenantID, &record.ProviderID, &record.SubjectIdentityID,
		&record.MarketID, &record.Locale, &record.PolicyVersion, &record.ServiceRisk,
		&record.CheckID, &record.AdapterID, &record.Status, &record.ProviderOutcome,
		&record.EvidenceID, &record.ProviderReference, &record.ConsentID,
		&record.ConsentPolicyVersion, &record.ConsentDocumentSHA256, &record.ConsentGrantedAt,
		&record.CheckedAt, &record.ExpiresAt, &record.ReviewDueAt, &record.ReviewerIdentityID,
		&record.DecisionReason, &record.IdempotencyKey, &record.RequestSHA256,
		&record.CreatedAt, &record.UpdatedAt,
	)
	return record, err
}

func professionalCredentialView(record trustCredentialRecord) ProfessionalCredentialView {
	return ProfessionalCredentialView{
		ID: record.ID,
		MarketID: record.MarketID,
		Locale: record.Locale,
		PolicyVersion: record.PolicyVersion,
		ServiceRisk: record.ServiceRisk,
		CheckID: record.CheckID,
		Status: string(record.Status),
		CheckedAt: record.CheckedAt,
		ExpiresAt: record.ExpiresAt,
		ReviewDueAt: record.ReviewDueAt,
	}
}

func (s *Store) ListProfessionalTrustCredentials(ctx context.Context, actor Actor) ([]ProfessionalCredentialView, error) {
	if actor.Role != RoleProfessional || actor.SubjectID == "" || actor.TenantID == "" {
		return nil, ErrForbidden
	}
	rows, err := s.DB.Query(ctx, trustCredentialSelect+`
		WHERE tenant_id=$1 AND subject_identity_id=$2
		ORDER BY checked_at DESC,created_at DESC
		LIMIT 100
	`, actor.TenantID, actor.SubjectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]ProfessionalCredentialView, 0)
	for rows.Next() {
		record, scanErr := scanTrustCredentialRecord(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		items = append(items, professionalCredentialView(record))
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	return items, nil
}

func trustCredentialEventAction(event verification.Event) string {
	return strings.TrimSpace(event.Action)
}

func trustCredentialErrorIsNoRows(err error) bool {
	return errors.Is(err, pgx.ErrNoRows)
}

func trustCredentialErrorMessage(err error) string {
	if err == nil {
		return ""
	}
	return fmt.Sprint(err)
}

func (s *Store) SubmitAcademyAssessmentEvidence(
	ctx context.Context,
	actor Actor,
	attemptID, marketID, locale, categoryID string,
	evidence *EvidenceService,
) (ProfessionalCredentialView, error) {
	if len(attemptID) != 32 || verification.AcademyCheckID(categoryID) == "" {
		return ProfessionalCredentialView{}, ErrTrustCredentialIdempotencyConflict
	}
	for _, char := range attemptID {
		if !((char >= '0' && char <= '9') || (char >= 'a' && char <= 'f')) {
			return ProfessionalCredentialView{}, ErrTrustCredentialIdempotencyConflict
		}
	}
	request := TrustCredentialCheckRequest{
		MarketID: marketID,
		Locale: locale,
		CategoryID: categoryID,
		CheckID: verification.AcademyCheckID(categoryID),
	}
	idempotencyKey := academyAttemptCredentialKey(attemptID, actor.TenantID, actor.SubjectID, marketID, locale, categoryID)
	return s.startTrustCredentialCheck(ctx, actor, request, idempotencyKey, evidence, true)
}
