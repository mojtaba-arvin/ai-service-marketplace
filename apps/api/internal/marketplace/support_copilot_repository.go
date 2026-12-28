package marketplace

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/supportcopilot"
)

// supportCopilotRepository adapts existing support case and published-knowledge
// boundaries to the read-only Support Copilot application service.
type supportCopilotRepository struct { store *Store }

func (s *Store) SupportCopilotRepository() supportcopilot.Repository {
	return &supportCopilotRepository{store:s}
}

func (r *supportCopilotRepository) ReadCase(ctx context.Context, actor supportcopilot.Actor, caseID string) (supportcopilot.CaseContext,error) {
	if r==nil || r.store==nil || r.store.DB==nil { return supportcopilot.CaseContext{},supportcopilot.ErrUnavailable }
	authorized:=Actor{SubjectID:actor.IdentityID,TenantID:actor.TenantID,Role:RoleSupport}
	item,err:=r.store.GetSupportCase(ctx,authorized,caseID)
	if errors.Is(err,ErrSupportCaseNotFound) || errors.Is(err,ErrForbidden) { return supportcopilot.CaseContext{},supportcopilot.ErrForbidden }
	if err!=nil { return supportcopilot.CaseContext{},supportcopilot.ErrUnavailable }
	if item.TenantID!=actor.TenantID { return supportcopilot.CaseContext{},supportcopilot.ErrNotFound }
	return supportcopilot.CaseContext{
		ID:item.ID,TenantID:item.TenantID,MarketCode:item.MarketCode,Locale:item.Locale,
		Category:item.Category,Priority:item.Priority,Status:item.Status,Title:item.Title,
		Description:item.Description,SLADueAt:item.SLADueAt,
	},nil
}

func (r *supportCopilotRepository) SearchPublished(ctx context.Context, actor supportcopilot.Actor, caseData supportcopilot.CaseContext, query string, limit int) ([]supportcopilot.Evidence,error) {
	if r==nil || r.store==nil || r.store.DB==nil { return nil,supportcopilot.ErrUnavailable }
	if caseData.TenantID!=actor.TenantID { return nil,supportcopilot.ErrForbidden }
	authorized:=Actor{SubjectID:actor.IdentityID,TenantID:actor.TenantID,Role:RoleSupport}
	found,err:=r.store.SearchPublishedSupportKnowledge(ctx,authorized,false,caseData.MarketCode,caseData.Locale,query,limit)
	if errors.Is(err,ErrForbidden) { return nil,supportcopilot.ErrForbidden }
	if err!=nil { return nil,supportcopilot.ErrUnavailable }
	result:=make([]supportcopilot.Evidence,0,len(found))
	for _,item:=range found {
		tenantID:=""
		if item.Scope==supportKnowledgeTenantScope { tenantID=actor.TenantID }
		result=append(result,supportcopilot.Evidence{
			ArticleID:item.ArticleID,RevisionNo:item.RevisionNo,Scope:item.Scope,TenantID:tenantID,
			MarketCode:item.MarketCode,Locale:item.Locale,Category:item.Category,Title:item.Title,
			Body:item.Body,PolicyVersion:item.PolicyVersion,ApprovedAt:item.ApprovedAt,PublishedAt:item.PublishedAt,
		})
	}
	return result,nil
}

func (r *supportCopilotRepository) VerifyPublished(ctx context.Context, actor supportcopilot.Actor, caseData supportcopilot.CaseContext, evidence supportcopilot.Evidence) (supportcopilot.Evidence,error) {
	if r==nil || r.store==nil || r.store.DB==nil { return supportcopilot.Evidence{},supportcopilot.ErrUnavailable }
	if caseData.TenantID!=actor.TenantID || evidence.MarketCode!=caseData.MarketCode || evidence.Locale!=caseData.Locale {
		return supportcopilot.Evidence{},supportcopilot.ErrStaleEvidence
	}
	tx,err:=r.store.DB.BeginTx(ctx,pgx.TxOptions{})
	if err!=nil { return supportcopilot.Evidence{},supportcopilot.ErrUnavailable }
	defer tx.Rollback(ctx)
	supportActor:=Actor{SubjectID:actor.IdentityID,TenantID:actor.TenantID,Role:RoleSupport}
	if err=authorizeSupportKnowledgeTx(ctx,tx,supportActor,ActionSupportKnowledgeRead);err!=nil {
		if errors.Is(err,ErrForbidden) { return supportcopilot.Evidence{},supportcopilot.ErrForbidden }
		return supportcopilot.Evidence{},supportcopilot.ErrUnavailable
	}
	article,err:=scanSupportKnowledgeArticle(tx.QueryRow(ctx,
		`SELECT `+supportKnowledgeArticleColumns+` FROM support_knowledge_articles WHERE id=$1 FOR SHARE`,evidence.ArticleID))
	if errors.Is(err,pgx.ErrNoRows) { return supportcopilot.Evidence{},supportcopilot.ErrStaleEvidence }
	if err!=nil { return supportcopilot.Evidence{},supportcopilot.ErrUnavailable }
	if article.Status!="active" || article.PublishedRevisionNo==nil || *article.PublishedRevisionNo!=evidence.RevisionNo ||
		article.MarketCode!=caseData.MarketCode || article.Locale!=caseData.Locale ||
		(article.Scope==supportKnowledgeTenantScope && article.TenantID!=actor.TenantID) ||
		(article.Scope!=supportKnowledgeTenantScope && article.Scope!=supportKnowledgePlatformScope) {
		return supportcopilot.Evidence{},supportcopilot.ErrStaleEvidence
	}
	revision,err:=scanSupportKnowledgeRevision(tx.QueryRow(ctx,
		`SELECT `+supportKnowledgeRevisionColumns+`
		 FROM support_knowledge_revisions WHERE article_id=$1 AND revision_no=$2 AND status='published' FOR SHARE`,
		evidence.ArticleID,evidence.RevisionNo))
	if errors.Is(err,pgx.ErrNoRows) { return supportcopilot.Evidence{},supportcopilot.ErrStaleEvidence }
	if err!=nil { return supportcopilot.Evidence{},supportcopilot.ErrUnavailable }
	if revision.PolicyVersion!=evidence.PolicyVersion { return supportcopilot.Evidence{},supportcopilot.ErrStaleEvidence }
	if err=tx.Commit(ctx);err!=nil { return supportcopilot.Evidence{},supportcopilot.ErrUnavailable }
	tenantID:=""
	if article.Scope==supportKnowledgeTenantScope { tenantID=article.TenantID }
	return supportcopilot.Evidence{
		ArticleID:article.ID,RevisionNo:revision.RevisionNo,Scope:article.Scope,TenantID:tenantID,
		MarketCode:article.MarketCode,Locale:article.Locale,Category:article.Category,
		Title:revision.Title,Body:revision.Body,PolicyVersion:revision.PolicyVersion,
		ApprovedAt:supportCopilotTimeOrZero(revision.ReviewedAt),PublishedAt:supportCopilotTimeOrZero(revision.PublishedAt),
	},nil
}

func (r *supportCopilotRepository) RecordAudit(ctx context.Context, record supportcopilot.AuditRecord) error {
	if r==nil || r.store==nil || r.store.DB==nil { return supportcopilot.ErrUnavailable }
	evidenceJSON,err:=json.Marshal(record.EvidenceRefs)
	if err!=nil { return fmt.Errorf("%w: encode evidence references",supportcopilot.ErrUnavailable) }
	command,err:=r.store.DB.Exec(ctx,`
		INSERT INTO support_copilot_suggestion_audits
			(tenant_id,case_id,actor_identity_id,prompt_id,prompt_version,schema_version,policy_decision,
			 provider,model,model_version,redaction_outcome,redaction_policy_version,input_sha256,
			 evidence_refs,result_sha256,confidence,abstained,outcome,created_at)
		SELECT $1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14::jsonb,$15,$16,$17,$18,$19
		WHERE EXISTS (SELECT 1 FROM support_cases WHERE id=$2 AND tenant_id=$1)
	`,record.TenantID,record.CaseID,record.ActorIdentityID,record.PromptID,record.PromptVersion,
		record.SchemaVersion,record.PolicyDecision,record.Provider,record.Model,record.ModelVersion,
		record.RedactionOutcome,record.RedactionPolicyVersion,record.InputSHA256,evidenceJSON,
		record.ResultSHA256,record.Confidence,record.Abstained,record.Outcome,record.CreatedAt)
	if err!=nil { return fmt.Errorf("%w: persist suggestion audit",supportcopilot.ErrUnavailable) }
	if command.RowsAffected()!=1 { return supportcopilot.ErrNotFound }
	return nil
}

func supportCopilotTimeOrZero(value *time.Time) time.Time {
	if value == nil { return time.Time{} }
	return value.UTC()
}
