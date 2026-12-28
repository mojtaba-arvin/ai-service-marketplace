package marketplace

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

var (
	ErrSupportKnowledgeInvalid = errors.New("invalid support knowledge request")
	ErrSupportKnowledgeConflict = errors.New("support knowledge state conflict")
	ErrSupportKnowledgeNotFound = errors.New("support knowledge article not found")
	ErrSupportKnowledgeUnavailable = errors.New("support knowledge is unavailable")
)

const (
	supportKnowledgeTenantScope = "tenant"
	supportKnowledgePlatformScope = "platform"
	supportKnowledgeMaxBodyBytes = 100000
)

var supportKnowledgeCategoryPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{1,79}$`)

type SupportKnowledgeArticle struct {
	ID string `json:"id"`
	Scope string `json:"scope"`
	TenantID string `json:"tenant_id,omitempty"`
	MarketCode string `json:"market_code"`
	Locale string `json:"locale"`
	Category string `json:"category"`
	Status string `json:"status"`
	CurrentRevisionNo int64 `json:"current_revision_no"`
	PublishedRevisionNo *int64 `json:"published_revision_no,omitempty"`
	CreatedByIdentityID string `json:"created_by_identity_id"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	RetiredByIdentityID string `json:"retired_by_identity_id,omitempty"`
	RetiredAt *time.Time `json:"retired_at,omitempty"`
	RetireReason string `json:"retire_reason,omitempty"`
}

type SupportKnowledgeRevision struct {
	ArticleID string `json:"article_id"`
	RevisionNo int64 `json:"revision_no"`
	Status string `json:"status"`
	Title string `json:"title"`
	Body string `json:"body"`
	PolicyVersion string `json:"policy_version"`
	ContentSHA256 string `json:"content_sha256"`
	AuthorIdentityID string `json:"author_identity_id"`
	ReviewerIdentityID string `json:"reviewer_identity_id,omitempty"`
	PublisherIdentityID string `json:"publisher_identity_id,omitempty"`
	ReviewReason string `json:"review_reason,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	SubmittedAt *time.Time `json:"submitted_at,omitempty"`
	ReviewedAt *time.Time `json:"reviewed_at,omitempty"`
	PublishedAt *time.Time `json:"published_at,omitempty"`
	SupersedesRevisionNo *int64 `json:"supersedes_revision_no,omitempty"`
}

type SupportKnowledgeSearchResult struct {
	ArticleID string `json:"article_id"`
	RevisionNo int64 `json:"revision_no"`
	Scope string `json:"scope"`
	MarketCode string `json:"market_code"`
	Locale string `json:"locale"`
	Category string `json:"category"`
	Title string `json:"title"`
	Body string `json:"body"`
	PolicyVersion string `json:"policy_version"`
	ApprovedAt time.Time `json:"approved_at"`
	PublishedAt time.Time `json:"published_at"`
}

type SupportKnowledgeRetriever interface {
	SearchPublishedSupportKnowledge(context.Context, Actor, bool, string, string, string, int) ([]SupportKnowledgeSearchResult, error)
}

const supportKnowledgeArticleColumns = `id,scope,COALESCE(tenant_id,''),market_code,locale,category,status,
	current_revision_no,published_revision_no,created_by_identity_id,created_at,updated_at,
	COALESCE(retired_by_identity_id,''),retired_at,retire_reason`

const supportKnowledgeRevisionColumns = `article_id,revision_no,status,title,body,policy_version,content_sha256,
	author_identity_id,COALESCE(reviewer_identity_id,''),COALESCE(publisher_identity_id,''),
	review_reason,created_at,submitted_at,reviewed_at,published_at,supersedes_revision_no`

func scanSupportKnowledgeArticle(row pgx.Row) (SupportKnowledgeArticle, error) {
	var article SupportKnowledgeArticle
	err := row.Scan(&article.ID,&article.Scope,&article.TenantID,&article.MarketCode,&article.Locale,
		&article.Category,&article.Status,&article.CurrentRevisionNo,&article.PublishedRevisionNo,
		&article.CreatedByIdentityID,&article.CreatedAt,&article.UpdatedAt,&article.RetiredByIdentityID,
		&article.RetiredAt,&article.RetireReason)
	return article, err
}

func scanSupportKnowledgeRevision(row pgx.Row) (SupportKnowledgeRevision, error) {
	var revision SupportKnowledgeRevision
	err := row.Scan(&revision.ArticleID,&revision.RevisionNo,&revision.Status,&revision.Title,&revision.Body,
		&revision.PolicyVersion,&revision.ContentSHA256,&revision.AuthorIdentityID,&revision.ReviewerIdentityID,
		&revision.PublisherIdentityID,&revision.ReviewReason,&revision.CreatedAt,&revision.SubmittedAt,
		&revision.ReviewedAt,&revision.PublishedAt,&revision.SupersedesRevisionNo)
	return revision, err
}

func validateSupportKnowledgeContent(marketCode, locale, category, title, body, reason string) error {
	marketCode = strings.TrimSpace(marketCode)
	locale = strings.TrimSpace(locale)
	category = strings.TrimSpace(category)
	title = strings.TrimSpace(title)
	body = strings.TrimSpace(body)
	reason = strings.TrimSpace(reason)
	if len(marketCode) < 2 || len(marketCode) > 8 || marketCode != strings.ToUpper(marketCode) ||
		len(locale) < 2 || len(locale) > 35 ||
		!supportKnowledgeCategoryPattern.MatchString(category) ||
		utf8.RuneCountInString(title) < 4 || utf8.RuneCountInString(title) > 180 ||
		len(body) < 1 || len(body) > supportKnowledgeMaxBodyBytes ||
		utf8.RuneCountInString(reason) < 4 || utf8.RuneCountInString(reason) > 500 {
		return ErrSupportKnowledgeInvalid
	}
	return nil
}

func supportKnowledgeContentHash(title, body string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(title) + "\n" + strings.TrimSpace(body)))
	return hex.EncodeToString(sum[:])
}

func authorizeSupportKnowledgeTx(ctx context.Context, tx pgx.Tx, actor Actor, action Action) error {
	if actor.Role != RoleSupport || actor.SubjectID == "" || actor.TenantID == "" ||
		(action != ActionSupportKnowledgeRead && action != ActionSupportKnowledgeWrite &&
			action != ActionSupportKnowledgeReview && action != ActionSupportKnowledgePublish) {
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
	var identityID string
	err = tx.QueryRow(ctx, `
		SELECT identity_id FROM support_agents
		WHERE tenant_id=$1 AND identity_id=$2 AND active=true
		FOR SHARE
	`, actor.TenantID, actor.SubjectID).Scan(&identityID)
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
	`, actor.TenantID, actor.SubjectID, string(action)).Scan(&grantID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrForbidden
	}
	return err
}

func authorizeSupportKnowledgePlatformTx(ctx context.Context, tx pgx.Tx, actor Actor) error {
	if actor.Role != RoleOperator || actor.SubjectID == "" || actor.TenantID != platformTenantID {
		return ErrForbidden
	}
	return authorizeOperatorTx(ctx, tx, actor, Resource{TenantID: platformTenantID}, ActionSupportKnowledgePlatformManage)
}

func authorizeSupportKnowledgeArticleTx(ctx context.Context, tx pgx.Tx, actor Actor, platform bool, action Action, article SupportKnowledgeArticle) error {
	if platform {
		if article.Scope != supportKnowledgePlatformScope {
			return ErrSupportKnowledgeNotFound
		}
		return authorizeSupportKnowledgePlatformTx(ctx, tx, actor)
	}
	if article.Scope != supportKnowledgeTenantScope || article.TenantID == "" || article.TenantID != actor.TenantID {
		return ErrSupportKnowledgeNotFound
	}
	return authorizeSupportKnowledgeTx(ctx, tx, actor, action)
}

func validateSupportKnowledgeMarketTx(ctx context.Context, tx pgx.Tx, marketCode, locale string) (string, error) {
	var policyVersion string
	err := tx.QueryRow(ctx, `
		SELECT policy_version FROM markets
		WHERE code=$1 AND enabled=true
		  AND EXISTS (SELECT 1 FROM market_locales WHERE market_code=$1 AND locale=$2)
		FOR SHARE
	`, marketCode, locale).Scan(&policyVersion)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrSupportKnowledgeInvalid
	}
	return policyVersion, err
}

func appendSupportKnowledgeEvent(ctx context.Context, tx pgx.Tx, article SupportKnowledgeArticle, revisionNo int64, actorID, eventType, reason string, before, after any) error {
	beforeJSON, err := json.Marshal(before)
	if err != nil {
		return err
	}
	afterJSON, err := json.Marshal(after)
	if err != nil {
		return err
	}
	var tenant any
	if article.Scope == supportKnowledgeTenantScope {
		tenant = article.TenantID
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO support_knowledge_events
			(article_id,revision_no,scope,tenant_id,actor_identity_id,event_type,reason,before_state,after_state)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8::jsonb,$9::jsonb)
	`, article.ID, revisionNo, article.Scope, tenant, actorID, eventType, reason, string(beforeJSON), string(afterJSON))
	return err
}

func (s *Store) CreateSupportKnowledgeArticle(ctx context.Context, actor Actor, platform bool, marketCode, locale, category, title, body, reason string) (SupportKnowledgeArticle, SupportKnowledgeRevision, error) {
	if s == nil || s.DB == nil {
		return SupportKnowledgeArticle{}, SupportKnowledgeRevision{}, ErrSupportKnowledgeUnavailable
	}
	marketCode, locale, category = strings.TrimSpace(marketCode), strings.TrimSpace(locale), strings.TrimSpace(category)
	title, body, reason = strings.TrimSpace(title), strings.TrimSpace(body), strings.TrimSpace(reason)
	if err := validateSupportKnowledgeContent(marketCode, locale, category, title, body, reason); err != nil {
		return SupportKnowledgeArticle{}, SupportKnowledgeRevision{}, err
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return SupportKnowledgeArticle{}, SupportKnowledgeRevision{}, err
	}
	defer tx.Rollback(ctx)
	scope := supportKnowledgeTenantScope
	var tenant any = actor.TenantID
	if platform {
		scope, tenant = supportKnowledgePlatformScope, nil
		if err = authorizeSupportKnowledgePlatformTx(ctx, tx, actor); err != nil {
			return SupportKnowledgeArticle{}, SupportKnowledgeRevision{}, err
		}
	} else if err = authorizeSupportKnowledgeTx(ctx, tx, actor, ActionSupportKnowledgeWrite); err != nil {
		return SupportKnowledgeArticle{}, SupportKnowledgeRevision{}, err
	}
	policyVersion, err := validateSupportKnowledgeMarketTx(ctx, tx, marketCode, locale)
	if err != nil {
		return SupportKnowledgeArticle{}, SupportKnowledgeRevision{}, err
	}
	id, err := newID()
	if err != nil {
		return SupportKnowledgeArticle{}, SupportKnowledgeRevision{}, err
	}
	article, err := scanSupportKnowledgeArticle(tx.QueryRow(ctx, `
		INSERT INTO support_knowledge_articles
			(id,scope,tenant_id,market_code,locale,category,status,current_revision_no,created_by_identity_id)
		VALUES($1,$2,$3,$4,$5,$6,'active',1,$7)
		RETURNING `+supportKnowledgeArticleColumns, id, scope, tenant, marketCode, locale, category, actor.SubjectID))
	if err != nil {
		return SupportKnowledgeArticle{}, SupportKnowledgeRevision{}, err
	}
	revision, err := scanSupportKnowledgeRevision(tx.QueryRow(ctx, `
		INSERT INTO support_knowledge_revisions
			(article_id,revision_no,status,title,body,policy_version,content_sha256,author_identity_id)
		VALUES($1,1,'draft',$2,$3,$4,$5,$6)
		RETURNING `+supportKnowledgeRevisionColumns,
		id, title, body, policyVersion, supportKnowledgeContentHash(title, body), actor.SubjectID))
	if err != nil {
		return SupportKnowledgeArticle{}, SupportKnowledgeRevision{}, err
	}
	if err = appendSupportKnowledgeEvent(ctx, tx, article, 1, actor.SubjectID, "article_created", reason,
		map[string]any{}, map[string]any{"scope": scope, "market_code": marketCode, "locale": locale,
			"category": category, "revision_no": 1, "policy_version": policyVersion,
			"content_sha256": revision.ContentSHA256, "status": revision.Status}); err != nil {
		return SupportKnowledgeArticle{}, SupportKnowledgeRevision{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return SupportKnowledgeArticle{}, SupportKnowledgeRevision{}, err
	}
	return article, revision, nil
}

func loadSupportKnowledgeArticleForUpdate(ctx context.Context, tx pgx.Tx, articleID string) (SupportKnowledgeArticle, error) {
	article, err := scanSupportKnowledgeArticle(tx.QueryRow(ctx,
		`SELECT `+supportKnowledgeArticleColumns+` FROM support_knowledge_articles WHERE id=$1 FOR UPDATE`, articleID))
	if errors.Is(err, pgx.ErrNoRows) {
		return SupportKnowledgeArticle{}, ErrSupportKnowledgeNotFound
	}
	return article, err
}

func loadSupportKnowledgeRevisionForUpdate(ctx context.Context, tx pgx.Tx, articleID string, revisionNo int64) (SupportKnowledgeRevision, error) {
	revision, err := scanSupportKnowledgeRevision(tx.QueryRow(ctx,
		`SELECT `+supportKnowledgeRevisionColumns+` FROM support_knowledge_revisions WHERE article_id=$1 AND revision_no=$2 FOR UPDATE`, articleID, revisionNo))
	if errors.Is(err, pgx.ErrNoRows) {
		return SupportKnowledgeRevision{}, ErrSupportKnowledgeNotFound
	}
	return revision, err
}

func (s *Store) CreateSupportKnowledgeRevision(ctx context.Context, actor Actor, platform bool, articleID string, expectedCurrentRevisionNo int64, title, body, reason string) (SupportKnowledgeArticle, SupportKnowledgeRevision, error) {
	if s == nil || s.DB == nil {
		return SupportKnowledgeArticle{}, SupportKnowledgeRevision{}, ErrSupportKnowledgeUnavailable
	}
	articleID, title, body, reason = strings.TrimSpace(articleID), strings.TrimSpace(title), strings.TrimSpace(body), strings.TrimSpace(reason)
	if articleID == "" || len(articleID) > 200 || expectedCurrentRevisionNo < 1 || utf8.RuneCountInString(title) < 4 ||
		utf8.RuneCountInString(title) > 180 || len(body) < 1 || len(body) > supportKnowledgeMaxBodyBytes ||
		utf8.RuneCountInString(reason) < 4 || utf8.RuneCountInString(reason) > 500 {
		return SupportKnowledgeArticle{}, SupportKnowledgeRevision{}, ErrSupportKnowledgeInvalid
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return SupportKnowledgeArticle{}, SupportKnowledgeRevision{}, err
	}
	defer tx.Rollback(ctx)
	article, err := loadSupportKnowledgeArticleForUpdate(ctx, tx, articleID)
	if err != nil {
		return SupportKnowledgeArticle{}, SupportKnowledgeRevision{}, err
	}
	if err = authorizeSupportKnowledgeArticleTx(ctx, tx, actor, platform, ActionSupportKnowledgeWrite, article); err != nil {
		return SupportKnowledgeArticle{}, SupportKnowledgeRevision{}, err
	}
	if article.CurrentRevisionNo != expectedCurrentRevisionNo {
		return SupportKnowledgeArticle{}, SupportKnowledgeRevision{}, ErrSupportKnowledgeConflict
	}
	if article.Status != "active" {
		return SupportKnowledgeArticle{}, SupportKnowledgeRevision{}, ErrSupportKnowledgeConflict
	}
	current, err := loadSupportKnowledgeRevisionForUpdate(ctx, tx, article.ID, article.CurrentRevisionNo)
	if err != nil {
		return SupportKnowledgeArticle{}, SupportKnowledgeRevision{}, err
	}
	if current.Status == "in_review" || current.Status == "approved" || current.Status == "superseded" {
		return SupportKnowledgeArticle{}, SupportKnowledgeRevision{}, ErrSupportKnowledgeConflict
	}
	policyVersion, err := validateSupportKnowledgeMarketTx(ctx, tx, article.MarketCode, article.Locale)
	if err != nil {
		return SupportKnowledgeArticle{}, SupportKnowledgeRevision{}, err
	}
	if current.Status == "draft" {
		if _, err = tx.Exec(ctx, `UPDATE support_knowledge_revisions SET status='superseded' WHERE article_id=$1 AND revision_no=$2`, article.ID, current.RevisionNo); err != nil {
			return SupportKnowledgeArticle{}, SupportKnowledgeRevision{}, err
		}
		if err = appendSupportKnowledgeEvent(ctx, tx, article, current.RevisionNo, actor.SubjectID, "revision_superseded", reason,
			map[string]any{"revision_no": current.RevisionNo, "status": "draft"},
			map[string]any{"revision_no": current.RevisionNo, "status": "superseded"}); err != nil {
			return SupportKnowledgeArticle{}, SupportKnowledgeRevision{}, err
		}
	}
	revisionNo := article.CurrentRevisionNo + 1
	revision, err := scanSupportKnowledgeRevision(tx.QueryRow(ctx, `
		INSERT INTO support_knowledge_revisions
			(article_id,revision_no,status,title,body,policy_version,content_sha256,author_identity_id,supersedes_revision_no)
		VALUES($1,$2,'draft',$3,$4,$5,$6,$7,$8)
		RETURNING `+supportKnowledgeRevisionColumns,
		article.ID, revisionNo, title, body, policyVersion, supportKnowledgeContentHash(title, body), actor.SubjectID, current.RevisionNo))
	if err != nil {
		return SupportKnowledgeArticle{}, SupportKnowledgeRevision{}, err
	}
	article, err = scanSupportKnowledgeArticle(tx.QueryRow(ctx, `
		UPDATE support_knowledge_articles SET current_revision_no=$2,updated_at=now()
		WHERE id=$1 RETURNING `+supportKnowledgeArticleColumns, article.ID, revisionNo))
	if err != nil {
		return SupportKnowledgeArticle{}, SupportKnowledgeRevision{}, err
	}
	if err = appendSupportKnowledgeEvent(ctx, tx, article, revisionNo, actor.SubjectID, "revision_created", reason,
		map[string]any{"revision_no": current.RevisionNo, "status": current.Status},
		map[string]any{"revision_no": revisionNo, "status": revision.Status, "policy_version": policyVersion,
			"content_sha256": revision.ContentSHA256}); err != nil {
		return SupportKnowledgeArticle{}, SupportKnowledgeRevision{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return SupportKnowledgeArticle{}, SupportKnowledgeRevision{}, err
	}
	return article, revision, nil
}

func (s *Store) SubmitSupportKnowledgeReview(ctx context.Context, actor Actor, platform bool, articleID string, revisionNo int64, reason string) (SupportKnowledgeRevision, error) {
	if s == nil || s.DB == nil {
		return SupportKnowledgeRevision{}, ErrSupportKnowledgeUnavailable
	}
	articleID, reason = strings.TrimSpace(articleID), strings.TrimSpace(reason)
	if articleID == "" || len(articleID) > 200 || revisionNo < 1 || utf8.RuneCountInString(reason) < 4 || utf8.RuneCountInString(reason) > 500 {
		return SupportKnowledgeRevision{}, ErrSupportKnowledgeInvalid
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return SupportKnowledgeRevision{}, err
	}
	defer tx.Rollback(ctx)
	article, err := loadSupportKnowledgeArticleForUpdate(ctx, tx, articleID)
	if err != nil {
		return SupportKnowledgeRevision{}, err
	}
	if err = authorizeSupportKnowledgeArticleTx(ctx, tx, actor, platform, ActionSupportKnowledgeWrite, article); err != nil {
		return SupportKnowledgeRevision{}, err
	}
	if article.Status != "active" || article.CurrentRevisionNo != revisionNo {
		return SupportKnowledgeRevision{}, ErrSupportKnowledgeConflict
	}
	revision, err := loadSupportKnowledgeRevisionForUpdate(ctx, tx, articleID, revisionNo)
	if err != nil {
		return SupportKnowledgeRevision{}, err
	}
	if revision.Status != "draft" {
		return SupportKnowledgeRevision{}, ErrSupportKnowledgeConflict
	}
	revision, err = scanSupportKnowledgeRevision(tx.QueryRow(ctx, `
		UPDATE support_knowledge_revisions SET status='in_review',submitted_at=now()
		WHERE article_id=$1 AND revision_no=$2 RETURNING `+supportKnowledgeRevisionColumns, articleID, revisionNo))
	if err != nil {
		return SupportKnowledgeRevision{}, err
	}
	if err = appendSupportKnowledgeEvent(ctx, tx, article, revisionNo, actor.SubjectID, "draft_submitted", reason,
		map[string]any{"status": "draft"}, map[string]any{"status": revision.Status}); err != nil {
		return SupportKnowledgeRevision{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return SupportKnowledgeRevision{}, err
	}
	return revision, nil
}

func (s *Store) ReviewSupportKnowledgeRevision(ctx context.Context, actor Actor, platform bool, articleID string, revisionNo int64, decision, reason string) (SupportKnowledgeRevision, error) {
	if s == nil || s.DB == nil {
		return SupportKnowledgeRevision{}, ErrSupportKnowledgeUnavailable
	}
	articleID, decision, reason = strings.TrimSpace(articleID), strings.TrimSpace(decision), strings.TrimSpace(reason)
	if articleID == "" || len(articleID) > 200 || revisionNo < 1 ||
		(decision != "approved" && decision != "rejected") ||
		utf8.RuneCountInString(reason) < 4 || utf8.RuneCountInString(reason) > 500 {
		return SupportKnowledgeRevision{}, ErrSupportKnowledgeInvalid
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return SupportKnowledgeRevision{}, err
	}
	defer tx.Rollback(ctx)
	article, err := loadSupportKnowledgeArticleForUpdate(ctx, tx, articleID)
	if err != nil {
		return SupportKnowledgeRevision{}, err
	}
	if err = authorizeSupportKnowledgeArticleTx(ctx, tx, actor, platform, ActionSupportKnowledgeReview, article); err != nil {
		return SupportKnowledgeRevision{}, err
	}
	if article.Status != "active" || article.CurrentRevisionNo != revisionNo {
		return SupportKnowledgeRevision{}, ErrSupportKnowledgeConflict
	}
	revision, err := loadSupportKnowledgeRevisionForUpdate(ctx, tx, articleID, revisionNo)
	if err != nil {
		return SupportKnowledgeRevision{}, err
	}
	if revision.Status != "in_review" || revision.AuthorIdentityID == actor.SubjectID {
		return SupportKnowledgeRevision{}, ErrSupportKnowledgeConflict
	}
	revision, err = scanSupportKnowledgeRevision(tx.QueryRow(ctx, `
		UPDATE support_knowledge_revisions
		SET status=$3,reviewer_identity_id=$4,reviewed_at=now(),review_reason=$5
		WHERE article_id=$1 AND revision_no=$2
		RETURNING `+supportKnowledgeRevisionColumns, articleID, revisionNo, decision, actor.SubjectID, reason))
	if err != nil {
		return SupportKnowledgeRevision{}, err
	}
	eventType := "review_rejected"
	if decision == "approved" {
		eventType = "review_approved"
	}
	if err = appendSupportKnowledgeEvent(ctx, tx, article, revisionNo, actor.SubjectID, eventType, reason,
		map[string]any{"status": "in_review"}, map[string]any{"status": decision, "reviewer_identity_id": actor.SubjectID}); err != nil {
		return SupportKnowledgeRevision{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return SupportKnowledgeRevision{}, err
	}
	return revision, nil
}

func (s *Store) PublishSupportKnowledgeRevision(ctx context.Context, actor Actor, platform bool, articleID string, revisionNo int64, reason string) (SupportKnowledgeArticle, SupportKnowledgeRevision, error) {
	if s == nil || s.DB == nil {
		return SupportKnowledgeArticle{}, SupportKnowledgeRevision{}, ErrSupportKnowledgeUnavailable
	}
	articleID, reason = strings.TrimSpace(articleID), strings.TrimSpace(reason)
	if articleID == "" || len(articleID) > 200 || revisionNo < 1 ||
		utf8.RuneCountInString(reason) < 4 || utf8.RuneCountInString(reason) > 500 {
		return SupportKnowledgeArticle{}, SupportKnowledgeRevision{}, ErrSupportKnowledgeInvalid
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return SupportKnowledgeArticle{}, SupportKnowledgeRevision{}, err
	}
	defer tx.Rollback(ctx)
	article, err := loadSupportKnowledgeArticleForUpdate(ctx, tx, articleID)
	if err != nil {
		return SupportKnowledgeArticle{}, SupportKnowledgeRevision{}, err
	}
	previousPublishedRevision := article.PublishedRevisionNo
	if err = authorizeSupportKnowledgeArticleTx(ctx, tx, actor, platform, ActionSupportKnowledgePublish, article); err != nil {
		return SupportKnowledgeArticle{}, SupportKnowledgeRevision{}, err
	}
	if article.Status != "active" || article.CurrentRevisionNo != revisionNo {
		return SupportKnowledgeArticle{}, SupportKnowledgeRevision{}, ErrSupportKnowledgeConflict
	}
	revision, err := loadSupportKnowledgeRevisionForUpdate(ctx, tx, articleID, revisionNo)
	if err != nil {
		return SupportKnowledgeArticle{}, SupportKnowledgeRevision{}, err
	}
	if revision.Status != "approved" || revision.ReviewerIdentityID == "" || revision.ReviewerIdentityID == revision.AuthorIdentityID {
		return SupportKnowledgeArticle{}, SupportKnowledgeRevision{}, ErrSupportKnowledgeConflict
	}
	if _, policyErr := validateSupportKnowledgeMarketTx(ctx, tx, article.MarketCode, article.Locale); policyErr != nil {
		return SupportKnowledgeArticle{}, SupportKnowledgeRevision{}, policyErr
	}
	revision, err = scanSupportKnowledgeRevision(tx.QueryRow(ctx, `
		UPDATE support_knowledge_revisions
		SET status='published',publisher_identity_id=$3,published_at=now()
		WHERE article_id=$1 AND revision_no=$2
		RETURNING `+supportKnowledgeRevisionColumns, articleID, revisionNo, actor.SubjectID))
	if err != nil {
		return SupportKnowledgeArticle{}, SupportKnowledgeRevision{}, err
	}
	article, err = scanSupportKnowledgeArticle(tx.QueryRow(ctx, `
		UPDATE support_knowledge_articles SET published_revision_no=$2,updated_at=now()
		WHERE id=$1 RETURNING `+supportKnowledgeArticleColumns, articleID, revisionNo))
	if err != nil {
		return SupportKnowledgeArticle{}, SupportKnowledgeRevision{}, err
	}
	if err = appendSupportKnowledgeEvent(ctx, tx, article, revisionNo, actor.SubjectID, "published", reason,
		map[string]any{"published_revision_no": previousPublishedRevision},
		map[string]any{"published_revision_no": revisionNo, "policy_version": revision.PolicyVersion,
			"publisher_identity_id": actor.SubjectID}); err != nil {
		return SupportKnowledgeArticle{}, SupportKnowledgeRevision{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return SupportKnowledgeArticle{}, SupportKnowledgeRevision{}, err
	}
	return article, revision, nil
}

func (s *Store) RetireSupportKnowledgeArticle(ctx context.Context, actor Actor, platform bool, articleID, reason string) (SupportKnowledgeArticle, error) {
	if s == nil || s.DB == nil {
		return SupportKnowledgeArticle{}, ErrSupportKnowledgeUnavailable
	}
	articleID, reason = strings.TrimSpace(articleID), strings.TrimSpace(reason)
	if articleID == "" || len(articleID) > 200 || utf8.RuneCountInString(reason) < 4 || utf8.RuneCountInString(reason) > 500 {
		return SupportKnowledgeArticle{}, ErrSupportKnowledgeInvalid
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return SupportKnowledgeArticle{}, err
	}
	defer tx.Rollback(ctx)
	article, err := loadSupportKnowledgeArticleForUpdate(ctx, tx, articleID)
	if err != nil {
		return SupportKnowledgeArticle{}, err
	}
	if err = authorizeSupportKnowledgeArticleTx(ctx, tx, actor, platform, ActionSupportKnowledgePublish, article); err != nil {
		return SupportKnowledgeArticle{}, err
	}
	if article.Status != "active" {
		return SupportKnowledgeArticle{}, ErrSupportKnowledgeConflict
	}
	article, err = scanSupportKnowledgeArticle(tx.QueryRow(ctx, `
		UPDATE support_knowledge_articles
		SET status='retired',retired_by_identity_id=$2,retired_at=now(),retire_reason=$3,updated_at=now()
		WHERE id=$1 RETURNING `+supportKnowledgeArticleColumns, articleID, actor.SubjectID, reason))
	if err != nil {
		return SupportKnowledgeArticle{}, err
	}
	if err = appendSupportKnowledgeEvent(ctx, tx, article, article.CurrentRevisionNo, actor.SubjectID, "retired", reason,
		map[string]any{"status": "active"}, map[string]any{"status": "retired", "retired_by_identity_id": actor.SubjectID}); err != nil {
		return SupportKnowledgeArticle{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return SupportKnowledgeArticle{}, err
	}
	return article, nil
}


func authorizeSupportKnowledgeReadAnyTx(ctx context.Context, tx pgx.Tx, actor Actor) (bool, error) {
	if actor.Role != RoleSupport || actor.SubjectID == "" || actor.TenantID == "" {
		return false, ErrForbidden
	}
	var membershipID string
	err := tx.QueryRow(ctx, `
		SELECT id FROM identity_memberships
		WHERE tenant_id=$1 AND identity_id=$2 AND role='support' AND status='active'
		FOR SHARE
	`, actor.TenantID, actor.SubjectID).Scan(&membershipID)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, ErrForbidden
	}
	if err != nil {
		return false, err
	}
	var identityID string
	err = tx.QueryRow(ctx, `
		SELECT identity_id FROM support_agents
		WHERE tenant_id=$1 AND identity_id=$2 AND active=true
		FOR SHARE
	`, actor.TenantID, actor.SubjectID).Scan(&identityID)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, ErrForbidden
	}
	if err != nil {
		return false, err
	}
	var action string
	err = tx.QueryRow(ctx, `
		SELECT action FROM support_agent_action_grants
		WHERE tenant_id=$1 AND identity_id=$2 AND revoked_at IS NULL
		  AND action=ANY($3::text[])
		ORDER BY CASE WHEN action='support:knowledge:read' THEN 1 ELSE 0 END
		LIMIT 1 FOR SHARE
	`, actor.TenantID, actor.SubjectID, []string{
		string(ActionSupportKnowledgeRead), string(ActionSupportKnowledgeWrite),
		string(ActionSupportKnowledgeReview), string(ActionSupportKnowledgePublish),
	}).Scan(&action)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, ErrForbidden
	}
	if err != nil {
		return false, err
	}
	return action != string(ActionSupportKnowledgeRead), nil
}

func (s *Store) GetSupportKnowledgeArticle(ctx context.Context, actor Actor, platform bool, articleID string) (SupportKnowledgeArticle, SupportKnowledgeRevision, error) {
	if s == nil || s.DB == nil {
		return SupportKnowledgeArticle{}, SupportKnowledgeRevision{}, ErrSupportKnowledgeUnavailable
	}
	articleID = strings.TrimSpace(articleID)
	if articleID == "" || len(articleID) > 200 {
		return SupportKnowledgeArticle{}, SupportKnowledgeRevision{}, ErrSupportKnowledgeInvalid
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return SupportKnowledgeArticle{}, SupportKnowledgeRevision{}, fmt.Errorf("%w: %v", ErrSupportKnowledgeUnavailable, err)
	}
	defer tx.Rollback(ctx)
	article, err := scanSupportKnowledgeArticle(tx.QueryRow(ctx,
		`SELECT `+supportKnowledgeArticleColumns+` FROM support_knowledge_articles WHERE id=$1 FOR SHARE`, articleID))
	if errors.Is(err, pgx.ErrNoRows) {
		return SupportKnowledgeArticle{}, SupportKnowledgeRevision{}, ErrSupportKnowledgeNotFound
	}
	if err != nil {
		return SupportKnowledgeArticle{}, SupportKnowledgeRevision{}, fmt.Errorf("%w: %v", ErrSupportKnowledgeUnavailable, err)
	}
	var revisionNo int64
	if platform {
		if err = authorizeSupportKnowledgePlatformTx(ctx, tx, actor); err != nil {
			if errors.Is(err, ErrForbidden) { return SupportKnowledgeArticle{}, SupportKnowledgeRevision{}, err }
			return SupportKnowledgeArticle{}, SupportKnowledgeRevision{}, fmt.Errorf("%w: %v", ErrSupportKnowledgeUnavailable, err)
		}
		if article.Scope != supportKnowledgePlatformScope {
			return SupportKnowledgeArticle{}, SupportKnowledgeRevision{}, ErrSupportKnowledgeNotFound
		}
		revisionNo = article.CurrentRevisionNo
	} else {
		if article.Scope != supportKnowledgeTenantScope || article.TenantID != actor.TenantID {
			return SupportKnowledgeArticle{}, SupportKnowledgeRevision{}, ErrSupportKnowledgeNotFound
		}
		canManage, authErr := authorizeSupportKnowledgeReadAnyTx(ctx, tx, actor)
		if authErr != nil {
			if errors.Is(authErr, ErrForbidden) { return SupportKnowledgeArticle{}, SupportKnowledgeRevision{}, authErr }
			return SupportKnowledgeArticle{}, SupportKnowledgeRevision{}, fmt.Errorf("%w: %v", ErrSupportKnowledgeUnavailable, authErr)
		}
		if canManage {
			revisionNo = article.CurrentRevisionNo
		} else {
			if article.Status != "active" || article.PublishedRevisionNo == nil {
				return SupportKnowledgeArticle{}, SupportKnowledgeRevision{}, ErrSupportKnowledgeNotFound
			}
			revisionNo = *article.PublishedRevisionNo
		}
	}
	revision, err := scanSupportKnowledgeRevision(tx.QueryRow(ctx,
		`SELECT `+supportKnowledgeRevisionColumns+` FROM support_knowledge_revisions WHERE article_id=$1 AND revision_no=$2 FOR SHARE`,
		articleID, revisionNo))
	if errors.Is(err, pgx.ErrNoRows) {
		return SupportKnowledgeArticle{}, SupportKnowledgeRevision{}, ErrSupportKnowledgeNotFound
	}
	if err != nil {
		return SupportKnowledgeArticle{}, SupportKnowledgeRevision{}, fmt.Errorf("%w: %v", ErrSupportKnowledgeUnavailable, err)
	}
	if err = tx.Commit(ctx); err != nil {
		return SupportKnowledgeArticle{}, SupportKnowledgeRevision{}, fmt.Errorf("%w: %v", ErrSupportKnowledgeUnavailable, err)
	}
	return article, revision, nil
}

func (s *Store) SearchPublishedSupportKnowledge(ctx context.Context, actor Actor, platform bool, marketCode, locale, query string, limit int) ([]SupportKnowledgeSearchResult, error) {
	if s == nil || s.DB == nil {
		return nil, ErrSupportKnowledgeUnavailable
	}
	marketCode, locale, query = strings.TrimSpace(marketCode), strings.TrimSpace(locale), strings.TrimSpace(query)
	if len(marketCode) < 2 || len(marketCode) > 8 || marketCode != strings.ToUpper(marketCode) ||
		len(locale) < 2 || len(locale) > 35 || utf8.RuneCountInString(query) < 2 ||
		utf8.RuneCountInString(query) > 256 || limit < 1 || limit > 50 {
		return nil, ErrSupportKnowledgeInvalid
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrSupportKnowledgeUnavailable, err)
	}
	defer tx.Rollback(ctx)
	if platform {
		if err = authorizeSupportKnowledgePlatformTx(ctx, tx, actor); err != nil {
			if errors.Is(err, ErrForbidden) { return nil, err }
			return nil, fmt.Errorf("%w: %v", ErrSupportKnowledgeUnavailable, err)
		}
	} else if err = authorizeSupportKnowledgeTx(ctx, tx, actor, ActionSupportKnowledgeRead); err != nil {
		if errors.Is(err, ErrForbidden) { return nil, err }
		return nil, fmt.Errorf("%w: %v", ErrSupportKnowledgeUnavailable, err)
	}
	if _, err = validateSupportKnowledgeMarketTx(ctx, tx, marketCode, locale); err != nil {
		if errors.Is(err, ErrSupportKnowledgeInvalid) { return nil, err }
		return nil, fmt.Errorf("%w: %v", ErrSupportKnowledgeUnavailable, err)
	}
	scopeFilter := "a.scope='platform' AND $3::text IS NULL"
	var tenantArg any
	if !platform {
		scopeFilter = "(a.scope='platform' OR (a.scope='tenant' AND a.tenant_id=$3))"
		tenantArg = actor.TenantID
	}
	rows, err := tx.Query(ctx, `
		SELECT a.id,r.revision_no,a.scope,a.market_code,a.locale,a.category,r.title,r.body,
			r.policy_version,r.reviewed_at,r.published_at
		FROM support_knowledge_articles a
		JOIN support_knowledge_revisions r
		  ON r.article_id=a.id AND r.revision_no=a.published_revision_no AND r.status='published'
		WHERE a.status='active' AND a.market_code=$1 AND a.locale=$2 AND `+scopeFilter+`
		  AND to_tsvector('simple',r.title || ' ' || r.body) @@ plainto_tsquery('simple',$4)
		ORDER BY ts_rank_cd(to_tsvector('simple',r.title || ' ' || r.body),plainto_tsquery('simple',$4)) DESC,
			r.published_at DESC,a.id ASC
		LIMIT $5
	`, marketCode, locale, tenantArg, query, limit)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrSupportKnowledgeUnavailable, err)
	}
	defer rows.Close()
	results := make([]SupportKnowledgeSearchResult, 0)
	for rows.Next() {
		var result SupportKnowledgeSearchResult
		if err = rows.Scan(&result.ArticleID,&result.RevisionNo,&result.Scope,&result.MarketCode,&result.Locale,
			&result.Category,&result.Title,&result.Body,&result.PolicyVersion,&result.ApprovedAt,&result.PublishedAt); err != nil {
			return nil, fmt.Errorf("%w: %v", ErrSupportKnowledgeUnavailable, err)
		}
		results = append(results, result)
	}
	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrSupportKnowledgeUnavailable, err)
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrSupportKnowledgeUnavailable, err)
	}
	return results, nil
}
