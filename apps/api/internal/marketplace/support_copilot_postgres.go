package marketplace

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/supportcopilot"
)

type SupportCopilotRepository struct {
	Store *Store
}

func (r SupportCopilotRepository) ReadCase(ctx context.Context, actor supportcopilot.Actor, caseID string) (supportcopilot.CaseContext, error) {
	if r.Store == nil {
		return supportcopilot.CaseContext{}, supportcopilot.ErrUnavailable
	}
	caseData, err := r.Store.GetSupportCaseForCopilot(ctx, Actor{
		SubjectID: actor.IdentityID, TenantID: actor.TenantID, Role: RoleSupport,
	}, caseID)
	if errors.Is(err, ErrSupportCaseNotFound) || errors.Is(err, ErrForbidden) {
		return supportcopilot.CaseContext{}, supportcopilot.ErrNotFound
	}
	if err != nil {
		return supportcopilot.CaseContext{}, supportcopilot.ErrUnavailable
	}
	return supportcopilot.CaseContext{
		ID: caseData.ID, TenantID: caseData.TenantID, MarketCode: caseData.MarketCode,
		Locale: caseData.Locale, Category: caseData.Category, Priority: caseData.Priority,
		Status: caseData.Status, Title: caseData.Title, Description: caseData.Description,
		SLADueAt: caseData.SLADueAt,
	}, nil
}

func (r SupportCopilotRepository) SearchPublished(ctx context.Context, actor supportcopilot.Actor, caseData supportcopilot.CaseContext, query string, limit int) ([]supportcopilot.Evidence, error) {
	if r.Store == nil {
		return nil, supportcopilot.ErrUnavailable
	}
	marketActor := Actor{SubjectID: actor.IdentityID, TenantID: actor.TenantID, Role: RoleSupport}
	found, err := r.Store.SearchPublishedSupportKnowledge(ctx, marketActor, false, caseData.MarketCode, caseData.Locale, query, limit)
	if errors.Is(err, ErrForbidden) {
		return nil, supportcopilot.ErrForbidden
	}
	if err != nil {
		return nil, supportcopilot.ErrUnavailable
	}
	result := make([]supportcopilot.Evidence, 0, len(found))
	for _, item := range found {
		tenantID := ""
		if item.Scope == "tenant" {
			tenantID = actor.TenantID
		}
		result = append(result, supportcopilot.Evidence{
			ArticleID: item.ArticleID, RevisionNo: int64(item.RevisionNo), Scope: item.Scope,
			TenantID: tenantID, MarketCode: item.MarketCode, Locale: item.Locale,
			Category: item.Category, Title: item.Title, Body: item.Body,
			PolicyVersion: item.PolicyVersion, ApprovedAt: item.ApprovedAt, PublishedAt: item.PublishedAt,
		})
	}
	return result, nil
}

func (r SupportCopilotRepository) VerifyPublished(ctx context.Context, actor supportcopilot.Actor, caseData supportcopilot.CaseContext, evidence supportcopilot.Evidence) (supportcopilot.Evidence, error) {
	if r.Store == nil {
		return supportcopilot.Evidence{}, supportcopilot.ErrUnavailable
	}
	marketActor := Actor{SubjectID: actor.IdentityID, TenantID: actor.TenantID, Role: RoleSupport}
	current, err := r.Store.VerifyPublishedSupportKnowledgeEvidence(ctx, marketActor, caseData.MarketCode, caseData.Locale, SupportKnowledgeSearchResult{
		ArticleID: evidence.ArticleID, RevisionNo: int(evidence.RevisionNo), Scope: evidence.Scope,
		MarketCode: evidence.MarketCode, Locale: evidence.Locale, Category: evidence.Category,
		Title: evidence.Title, Body: evidence.Body, PolicyVersion: evidence.PolicyVersion,
	})
	if errors.Is(err, ErrSupportKnowledgeNotFound) || errors.Is(err, pgx.ErrNoRows) {
		return supportcopilot.Evidence{}, supportcopilot.ErrStaleEvidence
	}
	if errors.Is(err, ErrForbidden) {
		return supportcopilot.Evidence{}, supportcopilot.ErrForbidden
	}
	if err != nil {
		return supportcopilot.Evidence{}, supportcopilot.ErrUnavailable
	}
	tenantID := ""
	if current.Scope == "tenant" {
		tenantID = actor.TenantID
	}
	return supportcopilot.Evidence{
		ArticleID: current.ArticleID, RevisionNo: int64(current.RevisionNo), Scope: current.Scope,
		TenantID: tenantID, MarketCode: current.MarketCode, Locale: current.Locale,
		Category: current.Category, Title: current.Title, Body: current.Body,
		PolicyVersion: current.PolicyVersion, ApprovedAt: current.ApprovedAt, PublishedAt: current.PublishedAt,
	}, nil
}

func (r SupportCopilotRepository) RecordAudit(ctx context.Context, record supportcopilot.AuditRecord) error {
	if r.Store == nil {
		return supportcopilot.ErrUnavailable
	}
	if err := r.Store.RecordSupportCopilotAudit(ctx, record); err != nil {
		return supportcopilot.ErrUnavailable
	}
	return nil
}

func (s *Store) GetSupportCaseForCopilot(ctx context.Context, actor Actor, caseID string) (SupportCase, error) {
	var result SupportCase
	caseID = strings.TrimSpace(caseID)
	if s == nil || s.DB == nil || caseID == "" || actor.Role != RoleSupport ||
		actor.SubjectID == "" || actor.TenantID == "" {
		return SupportCase{}, ErrSupportCaseNotFound
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return SupportCase{}, err
	}
	defer tx.Rollback(ctx)
	if err = authorizeSupportCopilotCaseReadTx(ctx, tx, actor); err != nil {
		if errors.Is(err, ErrForbidden) {
			return SupportCase{}, ErrSupportCaseNotFound
		}
		return SupportCase{}, err
	}
	err = tx.QueryRow(ctx, `
		SELECT id,tenant_id,requester_identity_id,COALESCE(market_code,''),COALESCE(locale,''),
		       category,priority,status,title,description,assigned_support_identity_id,
		       sla_due_at,created_at,updated_at,closed_at
		FROM support_cases
		WHERE id=$1 AND tenant_id=$2
		FOR SHARE
	`, caseID, actor.TenantID).Scan(
		&result.ID, &result.TenantID, &result.RequesterIdentityID, &result.MarketCode, &result.Locale,
		&result.Category, &result.Priority, &result.Status, &result.Title, &result.Description,
		&result.AssignedSupportIdentityID, &result.SLADueAt, &result.CreatedAt, &result.UpdatedAt, &result.ClosedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return SupportCase{}, ErrSupportCaseNotFound
	}
	if err != nil {
		return SupportCase{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return SupportCase{}, err
	}
	return result, nil
}

func authorizeSupportCopilotCaseReadTx(ctx context.Context, tx pgx.Tx, actor Actor) error {
	if actor.Role != RoleSupport || actor.SubjectID == "" || actor.TenantID == "" {
		return ErrForbidden
	}
	if err := Authorize(actor, Resource{TenantID: actor.TenantID}, ActionSupportCaseRead); err != nil {
		return ErrForbidden
	}
	var membershipID string
	err := tx.QueryRow(ctx, `
		SELECT id FROM identity_memberships
		WHERE tenant_id=$1 AND identity_id=$2 AND role='support' AND status='active'
		FOR SHARE
	`, actor.TenantID, actor.SubjectID).Scan(&membershipID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrForbidden
	}
	if err != nil {
		return err
	}
	var agentIdentityID string
	err = tx.QueryRow(ctx, `
		SELECT identity_id FROM support_agents
		WHERE tenant_id=$1 AND identity_id=$2 AND active=true
		FOR SHARE
	`, actor.TenantID, actor.SubjectID).Scan(&agentIdentityID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrForbidden
	}
	if err != nil {
		return err
	}
	var grantID string
	err = tx.QueryRow(ctx, `
		SELECT id FROM support_agent_action_grants
		WHERE tenant_id=$1 AND identity_id=$2 AND action=$3 AND revoked_at IS NULL
		FOR SHARE
	`, actor.TenantID, actor.SubjectID, ActionSupportCaseRead).Scan(&grantID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrForbidden
	}
	return err
}

func (s *Store) VerifyPublishedSupportKnowledgeEvidence(ctx context.Context, actor Actor, marketCode, locale string, evidence SupportKnowledgeSearchResult) (SupportKnowledgeSearchResult, error) {
	var current SupportKnowledgeSearchResult
	if s == nil || s.DB == nil || actor.Role != RoleSupport || actor.SubjectID == "" || actor.TenantID == "" {
		return SupportKnowledgeSearchResult{}, ErrForbidden
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return SupportKnowledgeSearchResult{}, err
	}
	defer tx.Rollback(ctx)
	if err = authorizeSupportKnowledgeTx(ctx, tx, actor, ActionSupportKnowledgeRead); err != nil {
		return SupportKnowledgeSearchResult{}, err
	}
	if err = validateSupportKnowledgeMarketTx(ctx, tx, marketCode, locale); err != nil {
		return SupportKnowledgeSearchResult{}, err
	}
	var tenantID string
	err = tx.QueryRow(ctx, `
		SELECT a.id,r.revision_no,a.scope,COALESCE(a.tenant_id,''),a.market_code,a.locale,
		       a.category,r.title,r.body,r.policy_version,r.reviewed_at,r.published_at
		FROM support_knowledge_articles a
		JOIN support_knowledge_revisions r
		  ON r.article_id=a.id AND r.revision_no=$2
		WHERE a.id=$1 AND a.status='active'
		  AND a.market_code=$3 AND a.locale=$4
		  AND a.scope=$5
		  AND r.status='published'
		  AND a.published_revision_no=r.revision_no
		  AND r.policy_version=$6
		  AND (a.scope='platform' OR (a.scope='tenant' AND a.tenant_id=$7))
		FOR SHARE OF a,r
	`, evidence.ArticleID, evidence.RevisionNo, marketCode, locale, evidence.Scope, evidence.PolicyVersion, actor.TenantID).Scan(
		&current.ArticleID, &current.RevisionNo, &current.Scope, &tenantID, &current.MarketCode,
		&current.Locale, &current.Category, &current.Title, &current.Body, &current.PolicyVersion,
		&current.ApprovedAt, &current.PublishedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return SupportKnowledgeSearchResult{}, ErrSupportKnowledgeNotFound
	}
	if err != nil {
		return SupportKnowledgeSearchResult{}, err
	}
	if tenantID != "" && evidence.Scope == "tenant" && tenantID != actor.TenantID {
		return SupportKnowledgeSearchResult{}, ErrSupportKnowledgeNotFound
	}
	if err = tx.Commit(ctx); err != nil {
		return SupportKnowledgeSearchResult{}, err
	}
	return current, nil
}

func (s *Store) RecordSupportCopilotAudit(ctx context.Context, record supportcopilot.AuditRecord) error {
	if s == nil || s.DB == nil || record.TenantID == "" || record.CaseID == "" ||
		record.ActorIdentityID == "" || record.PromptID == "" || record.PromptVersion == "" ||
		record.SchemaVersion == "" || record.Outcome == "" ||
		(record.RedactionOutcome != "not_run" && record.RedactionOutcome != "succeeded" && record.RedactionOutcome != "failed") {
		return ErrSupportCaseInput
	}
	evidenceJSON, err := json.Marshal(record.EvidenceRefs)
	if err != nil {
		return err
	}
	if record.CreatedAt.IsZero() {
		record.CreatedAt = time.Now().UTC()
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	actor := Actor{SubjectID: record.ActorIdentityID, TenantID: record.TenantID, Role: RoleSupport}
	if err = authorizeSupportCopilotCaseReadTx(ctx, tx, actor); err != nil {
		return err
	}
	var caseID string
	err = tx.QueryRow(ctx, `
		SELECT id FROM support_cases WHERE id=$1 AND tenant_id=$2 FOR SHARE
	`, record.CaseID, record.TenantID).Scan(&caseID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrSupportCaseNotFound
	}
	if err != nil {
		return err
	}
	id, err := newID()
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO support_copilot_suggestion_audits(
			id,tenant_id,case_id,actor_identity_id,prompt_id,prompt_version,schema_version,
			policy_decision,provider,model_name,model_version,redaction_outcome,redaction_policy_version,
			input_sha256,evidence_refs,result_sha256,confidence,abstained,outcome,created_at
		) VALUES (
			$1,$2,$3,$4,$5,$6,$7,$8,NULLIF($9,''),NULLIF($10,''),NULLIF($11,''),
			$12,NULLIF($13,''),NULLIF($14,''),$15,NULLIF($16,''),$17,$18,$19,$20
		)
	`, id, record.TenantID, record.CaseID, record.ActorIdentityID, record.PromptID, record.PromptVersion,
		record.SchemaVersion, record.PolicyDecision, record.Provider, record.Model, record.ModelVersion,
		record.RedactionOutcome, record.RedactionPolicyVersion, record.InputSHA256, evidenceJSON,
		record.ResultSHA256, record.Confidence, record.Abstained, record.Outcome, record.CreatedAt.UTC())
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}
