package marketplace

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/consent"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/trust/verification"
)

func (s *Store) trustDispatchEligibleTx(
	ctx context.Context,
	tx pgx.Tx,
	tenantID, providerID, subjectID, marketID, locale, categoryID string,
	now time.Time,
) (bool, error) {
	if s == nil || s.TrustRuntime == nil {
		return true, nil
	}
	policy, restricted, available := s.TrustRuntime.Resolve(tenantID, marketID, locale, categoryID)
	if !restricted {
		return true, nil
	}
	if !available {
		return false, nil
	}
	var currentPolicyVersion string
	err := tx.QueryRow(ctx, `
		SELECT m.policy_version
		FROM markets m
		JOIN market_locales ml ON ml.market_code=m.code AND ml.locale=$2
		WHERE m.code=$1 AND m.enabled=true
		FOR SHARE OF m,ml
	`, marketID, locale).Scan(&currentPolicyVersion)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if currentPolicyVersion != policy.PolicyVersion {
		return false, nil
	}

	credentials := make([]verification.Credential, 0, len(policy.Requirements))
	for _, requirement := range policy.Requirements {
		record, scanErr := scanTrustCredentialRecord(tx.QueryRow(ctx, trustCredentialSelect+`
			WHERE tenant_id=$1 AND provider_id=$2 AND subject_identity_id=$3
			  AND market_code=$4 AND locale=$5 AND policy_version=$6
			  AND service_risk=$7 AND check_id=$8
			ORDER BY checked_at DESC,created_at DESC
			LIMIT 1
			FOR UPDATE
		`, tenantID, providerID, subjectID, marketID, locale, policy.PolicyVersion, policy.ServiceRisk, requirement.CheckID))
		if errors.Is(scanErr, pgx.ErrNoRows) {
			return false, nil
		}
		if scanErr != nil {
			return false, scanErr
		}
		if record.AdapterID != requirement.AdapterID {
			return false, nil
		}

		var deletionState string
		var retentionExpiresAt *time.Time
		var legalHold bool
		err = tx.QueryRow(ctx, `
			SELECT deletion_state,retention_expires_at,legal_hold
			FROM trust_credential_evidence
			WHERE id=$1 AND tenant_id=$2 AND provider_id=$3 AND subject_identity_id=$4
			  AND market_code=$5 AND locale=$6 AND policy_version=$7
			  AND service_risk=$8 AND check_id=$9
			FOR SHARE
		`, record.EvidenceID, tenantID, providerID, subjectID, marketID, locale,
			policy.PolicyVersion, policy.ServiceRisk, requirement.CheckID).
			Scan(&deletionState, &retentionExpiresAt, &legalHold)
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if deletionState != "active" ||
			(retentionExpiresAt != nil && !retentionExpiresAt.After(now) && !legalHold) {
			return false, nil
		}

		credential := trustCredentialDomainRecord(record)
		credential.RequiresReview = requirement.RequiresReview
		advanced, advanceErr := verification.AdvanceCredential(credential, now)
		if advanceErr != nil {
			return false, nil
		}
		if advanced.Status != credential.Status {
			if err = persistTrustCredentialAdvanceTx(ctx, tx, record, advanced, now); err != nil {
				return false, err
			}
			record.Status = advanced.Status
			credential = advanced
		}
		if requirement.ConsentMode == verification.ConsentRequired {
			current, consentErr := s.trustConsentCurrentByIDTx(ctx, tx, record, requirement.CheckID, now)
			if consentErr != nil {
				return false, consentErr
			}
			if !current {
				return false, nil
			}
		}
		credentials = append(credentials, credential)
	}
	if err = verification.EvaluateDispatch(policy, credentials, now); err != nil {
		return false, nil
	}
	return true, nil
}

func persistTrustCredentialAdvanceTx(ctx context.Context, tx pgx.Tx, record trustCredentialRecord, updated verification.Credential, now time.Time) error {
	if len(updated.Events) == 0 {
		return nil
	}
	event := updated.Events[len(updated.Events)-1]
	eventID, err := newID()
	if err != nil {
		return err
	}
	var consentID, consentVersion any
	if record.ConsentID != nil {
		consentID = *record.ConsentID
	}
	if record.ConsentPolicyVersion != nil {
		consentVersion = *record.ConsentPolicyVersion
	}
	if _, err = tx.Exec(ctx, `
		INSERT INTO trust_credential_events (
			id,credential_id,tenant_id,action,actor_kind,actor_identity_id,reason,
			from_status,to_status,evidence_id,provider_reference,consent_id,
			consent_policy_version,created_at
		) VALUES ($1,$2,$3,$4,'system',NULL,'',$5,$6,$7,$8,$9,$10,$11)
	`, eventID, record.ID, record.TenantID, event.Action, string(event.From), string(event.To),
		record.EvidenceID, record.ProviderReference, consentID, consentVersion, now); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `
		UPDATE trust_credential_reviews SET status=$2,updated_at=$3
		WHERE id=$1 AND tenant_id=$4
	`, record.ID, string(updated.Status), now, record.TenantID)
	return err
}

func (s *Store) trustConsentCurrentByIDTx(
	ctx context.Context,
	tx pgx.Tx,
	record trustCredentialRecord,
	purpose string,
	now time.Time,
) (bool, error) {
	if s.ConsentService == nil || record.ConsentID == nil ||
		record.ConsentPolicyVersion == nil || record.ConsentDocumentSHA256 == nil ||
		record.ConsentGrantedAt == nil {
		return false, nil
	}
	scope := consent.Scope{
		TenantID: record.TenantID, MarketID: record.MarketID,
		Locale: record.Locale, Purpose: purpose,
	}
	required, err := s.ConsentService.Require(ctx, scope, record.SubjectIdentityID)
	if err != nil {
		if errors.Is(err, consent.ErrPolicyUnavailable) || errors.Is(err, consent.ErrConsentRequired) ||
			errors.Is(err, consent.ErrNotFound) {
			return false, nil
		}
		return false, err
	}
	if required.ID != *record.ConsentID {
		return false, nil
	}
	policy, err := s.ConsentService.CurrentPolicy(ctx, scope)
	if errors.Is(err, consent.ErrPolicyUnavailable) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if policy.Version != *record.ConsentPolicyVersion ||
		policy.DocumentSHA256 != *record.ConsentDocumentSHA256 {
		return false, nil
	}
	var current consent.Consent
	err = tx.QueryRow(ctx, `
		SELECT id,tenant_id,subject_identity_id,market_id,locale,purpose,policy_version,
			policy_published_at,document_sha256,grant_actor_identity_id,grant_source,
			granted_at,revoked_at,COALESCE(revoked_by_identity_id,''),COALESCE(revocation_reason,'')
		FROM consent_grants
		WHERE id=$1 AND tenant_id=$2 AND subject_identity_id=$3 AND market_id=$4
		  AND locale=$5 AND purpose=$6 AND revoked_at IS NULL
		FOR SHARE
	`, *record.ConsentID, record.TenantID, record.SubjectIdentityID, record.MarketID,
		record.Locale, purpose).Scan(
		&current.ID, &current.TenantID, &current.SubjectID, &current.MarketID, &current.Locale,
		&current.Purpose, &current.PolicyVersion, &current.PolicyPublishedAt,
		&current.DocumentSHA256, &current.GrantActorID, &current.GrantSource,
		&current.GrantedAt, &current.RevokedAt, &current.RevokedBy, &current.RevocationReason,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !current.GrantedAt.Equal(*record.ConsentGrantedAt) {
		return false, nil
	}
	return current.ActiveFor(scope, record.SubjectIdentityID, policy, now), nil
}

func (s *Store) filterTrustDispatchCandidatesTx(
	ctx context.Context,
	tx pgx.Tx,
	tenantID, marketID, locale, categoryID string,
	candidates []DispatchCandidate,
) ([]DispatchCandidate, error) {
	filtered := make([]DispatchCandidate, 0, len(candidates))
	now := time.Now().UTC()
	for _, candidate := range candidates {
		eligible, err := s.trustDispatchEligibleTx(
			ctx, tx, tenantID, candidate.ProviderID, candidate.IdentityID,
			marketID, locale, categoryID, now,
		)
		if err != nil {
			return nil, err
		}
		if eligible {
			filtered = append(filtered, candidate)
		}
	}
	return filtered, nil
}
