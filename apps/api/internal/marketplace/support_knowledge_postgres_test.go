package marketplace

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func createSupportKnowledgeManager(t *testing.T, ctx context.Context, pool *pgxpool.Pool, tenant string) Actor {
	t.Helper()
	manager := Actor{SubjectID: newTestIdentity(t, ctx, pool), TenantID: tenant, Role: RoleOperator}
	if err := ensureTestOperatorGrants(ctx, pool, manager, ActionOperatorPermissionsManage); err != nil {
		t.Fatal(err)
	}
	restoreSupportKnowledgeOperatorActionConstraints(t, ctx, pool)
	return manager
}

func restoreSupportKnowledgeOperatorActionConstraints(t *testing.T, ctx context.Context, pool *pgxpool.Pool) {
	t.Helper()
	operatorActions := "'order:read','order:assign','provider:verify','case:read','incident:review','incident:evidence:manage','operator:audit:read','market:configure','catalog:manage','policy:manage','analytics:read','operator:permissions:manage','identity:membership:manage','finance:rules:read','finance:rules:author','finance:rules:approve','finance:rules:publish','finance:rules:retire','finance:accounts:manage','finance:rules:apply','finance:rules:reverse','finance:entitlements:redeem','finance:entitlements:expire','finance:entitlements:revoke','finance:case:manage','finance:case:settlement-mappings:manage','b2b:integrations:credentials:manage','growth:content:author','growth:content:review','growth:content:publish','finance:invoice:issue','finance:invoice:read','finance:invoice:correct','finance:invoice:export','finance:tax-config:manage','finance:tax-config:approve','b2b:webhooks:read','b2b:webhooks:manage','dispatch:capacity:manage','trust:credentials:review','trust:evidence:manage','academy:publish','support:knowledge:platform:manage'"
	statements := []string{
		"ALTER TABLE operator_action_grants DROP CONSTRAINT IF EXISTS operator_action_grants_action_check",
		"ALTER TABLE operator_action_grants ADD CONSTRAINT operator_action_grants_action_check CHECK (action IN (" + operatorActions + "))",
		"ALTER TABLE operator_permission_events DROP CONSTRAINT IF EXISTS operator_permission_events_action_check",
		"ALTER TABLE operator_permission_events ADD CONSTRAINT operator_permission_events_action_check CHECK (action IN (" + operatorActions + "))",
	}
	for _, statement := range statements {
		if _, err := pool.Exec(ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
}

func grantSupportKnowledgeTestAction(t *testing.T, ctx context.Context, store *Store, manager Actor, target string, action Action) {
	t.Helper()
	if _, err := store.GrantSupportAgentAction(ctx, manager, target, action, "grant support knowledge capability for integration test"); err != nil {
		t.Fatal(err)
	}
}

func TestSupportKnowledgeLifecycleTenantIsolationAndProvenance(t *testing.T) {
	pool, store, author, reviewerID, _ := supportEscalationPostgresFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	if _, _, err := store.CreateSupportKnowledgeArticle(ctx, author, false, "OM", "en", "billing", "Refund status", "Use the approved refund status workflow.", "create initial support guidance"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("support role without explicit write grant must be denied: %v", err)
	}
	manager := createSupportKnowledgeManager(t, ctx, pool, author.TenantID)
	grantSupportKnowledgeTestAction(t, ctx, store, manager, author.SubjectID, ActionSupportKnowledgeWrite)
	grantSupportKnowledgeTestAction(t, ctx, store, manager, author.SubjectID, ActionSupportKnowledgeRead)
	grantSupportKnowledgeTestAction(t, ctx, store, manager, author.SubjectID, ActionSupportKnowledgeReview)
	grantSupportKnowledgeTestAction(t, ctx, store, manager, reviewerID, ActionSupportKnowledgeReview)
	grantSupportKnowledgeTestAction(t, ctx, store, manager, reviewerID, ActionSupportKnowledgePublish)

	article, revision, err := store.CreateSupportKnowledgeArticle(ctx, author, false, "OM", "en", "billing",
		"Refund status", "Use the approved refund status workflow.", "create initial support guidance")
	if err != nil || revision.Status != "draft" || article.CurrentRevisionNo != 1 {
		t.Fatalf("create draft: article=%+v revision=%+v err=%v", article, revision, err)
	}
	readerID := newTestIdentity(t, ctx, pool)
	if _, err = pool.Exec(ctx, "INSERT INTO support_agents(tenant_id,identity_id,active) VALUES($1,$2,true)", author.TenantID, readerID); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, "INSERT INTO identity_memberships(id,identity_id,tenant_id,role) VALUES($1,$2,$3,'support')", newTestID(t), readerID, author.TenantID); err != nil {
		t.Fatal(err)
	}
	grantSupportKnowledgeTestAction(t, ctx, store, manager, readerID, ActionSupportKnowledgeRead)
	reader := Actor{SubjectID: readerID, TenantID: author.TenantID, Role: RoleSupport}
	if _, _, err = store.GetSupportKnowledgeArticle(ctx, reader, false, article.ID); !errors.Is(err, ErrSupportKnowledgeNotFound) {
		t.Fatalf("read-only agent must not see an unpublished draft: %v", err)
	}
	results, err := store.SearchPublishedSupportKnowledge(ctx, author, false, "OM", "en", "refund status", 10)
	if err != nil || len(results) != 0 {
		t.Fatalf("draft must not be retrievable: results=%+v err=%v", results, err)
	}
	if _, err = store.SubmitSupportKnowledgeReview(ctx, author, false, article.ID, 1, "submit draft for independent review"); err != nil {
		t.Fatalf("submit draft: %v", err)
	}
	if _, err = store.ReviewSupportKnowledgeRevision(ctx, author, false, article.ID, 1, "approved", "self approval attempt"); !errors.Is(err, ErrSupportKnowledgeConflict) {
		t.Fatalf("author must not approve own revision: %v", err)
	}
	reviewer := Actor{SubjectID: reviewerID, TenantID: author.TenantID, Role: RoleSupport}
	if _, err = store.ReviewSupportKnowledgeRevision(ctx, reviewer, false, article.ID, 1, "approved", "independent reviewer approved content"); err != nil {
		t.Fatalf("independent review: %v", err)
	}
	article, revision, err = store.PublishSupportKnowledgeRevision(ctx, reviewer, false, article.ID, 1, "publish independently reviewed guidance")
	if err != nil || revision.Status != "published" || article.PublishedRevisionNo == nil || *article.PublishedRevisionNo != 1 {
		t.Fatalf("publish revision 1: article=%+v revision=%+v err=%v", article, revision, err)
	}
	results, err = store.SearchPublishedSupportKnowledge(ctx, author, false, "OM", "en", "refund status", 10)
	if err != nil || len(results) != 1 || results[0].RevisionNo != 1 || results[0].PolicyVersion != "test-v1" ||
		results[0].ApprovedAt.IsZero() || results[0].PublishedAt.IsZero() {
		t.Fatalf("published result must include revision and policy provenance: results=%+v err=%v", results, err)
	}
	_, readerRevision, err := store.GetSupportKnowledgeArticle(ctx, reader, false, article.ID)
	if err != nil || readerRevision.RevisionNo != 1 || readerRevision.Status != "published" {
		t.Fatalf("read-only agent should see only the published revision: %+v %v", readerRevision, err)
	}
	if _, err = pool.Exec(ctx, "UPDATE support_knowledge_revisions SET body='tampered' WHERE article_id=$1 AND revision_no=1", article.ID); err == nil {
		t.Fatal("published revision must be immutable")
	}
	if _, err = pool.Exec(ctx, "DELETE FROM support_knowledge_revisions WHERE article_id=$1 AND revision_no=1", article.ID); err == nil {
		t.Fatal("published revision must not be deletable")
	}
	if _, err = store.SearchPublishedSupportKnowledge(ctx, author, false, "OM", "ar", "refund status", 10); !errors.Is(err, ErrSupportKnowledgeInvalid) {
		t.Fatalf("unsupported locale must fail closed without default-locale fallback: %v", err)
	}
	if _, _, err = store.CreateSupportKnowledgeRevision(ctx, author, false, article.ID, 1, "Refund status update",
		"Use the approved refund status workflow and record the resolution.", "create corrected guidance"); err != nil {
		t.Fatalf("create correction revision: %v", err)
	}
	results, err = store.SearchPublishedSupportKnowledge(ctx, author, false, "OM", "en", "refund status", 10)
	if err != nil || len(results) != 1 || results[0].RevisionNo != 1 {
		t.Fatalf("previous publication must remain active until correction is published: %+v %v", results, err)
	}
	if _, err = store.SubmitSupportKnowledgeReview(ctx, author, false, article.ID, 2, "submit corrected revision"); err != nil {
		t.Fatal(err)
	}
	if _, err = store.ReviewSupportKnowledgeRevision(ctx, reviewer, false, article.ID, 2, "approved", "approve corrected revision"); err != nil {
		t.Fatal(err)
	}
	if _, _, err = store.PublishSupportKnowledgeRevision(ctx, reviewer, false, article.ID, 2, "publish corrected revision"); err != nil {
		t.Fatal(err)
	}
	results, err = store.SearchPublishedSupportKnowledge(ctx, author, false, "OM", "en", "refund status", 10)
	if err != nil || len(results) != 1 || results[0].RevisionNo != 2 {
		t.Fatalf("new publication must atomically replace the retrieval pointer: %+v %v", results, err)
	}
	if _, err = store.RetireSupportKnowledgeArticle(ctx, reviewer, false, article.ID, "retire superseded support article"); err != nil {
		t.Fatal(err)
	}
	results, err = store.SearchPublishedSupportKnowledge(ctx, author, false, "OM", "en", "refund status", 10)
	if err != nil || len(results) != 0 {
		t.Fatalf("retired article must not be retrieved: %+v %v", results, err)
	}
	var eventCount int
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM support_knowledge_events WHERE article_id=$1", article.ID).Scan(&eventCount); err != nil || eventCount != 9 {
		t.Fatalf("expected complete append-only lifecycle audit, events=%d err=%v", eventCount, err)
	}
	if _, err = pool.Exec(ctx, "UPDATE support_knowledge_events SET reason='rewritten' WHERE article_id=$1", article.ID); err == nil {
		t.Fatal("support knowledge audit events must be append-only")
	}
}

func TestSupportKnowledgeTenantAndPlatformVisibility(t *testing.T) {
	pool, store, author, reviewerID, _ := supportEscalationPostgresFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	tenantManager := createSupportKnowledgeManager(t, ctx, pool, author.TenantID)
	grantSupportKnowledgeTestAction(t, ctx, store, tenantManager, author.SubjectID, ActionSupportKnowledgeWrite)
	grantSupportKnowledgeTestAction(t, ctx, store, tenantManager, author.SubjectID, ActionSupportKnowledgeRead)
	grantSupportKnowledgeTestAction(t, ctx, store, tenantManager, reviewerID, ActionSupportKnowledgeReview)
	grantSupportKnowledgeTestAction(t, ctx, store, tenantManager, reviewerID, ActionSupportKnowledgePublish)
	reviewer := Actor{SubjectID: reviewerID, TenantID: author.TenantID, Role: RoleSupport}
	tenantArticle, _, err := store.CreateSupportKnowledgeArticle(ctx, author, false, "OM", "en", "account",
		"Tenant account help", "Tenant-only account instructions.", "create tenant-only content")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.SubmitSupportKnowledgeReview(ctx, author, false, tenantArticle.ID, 1, "submit tenant article"); err != nil {
		t.Fatal(err)
	}
	if _, err = store.ReviewSupportKnowledgeRevision(ctx, reviewer, false, tenantArticle.ID, 1, "approved", "approve tenant article"); err != nil {
		t.Fatal(err)
	}
	if _, _, err = store.PublishSupportKnowledgeRevision(ctx, reviewer, false, tenantArticle.ID, 1, "publish tenant article"); err != nil {
		t.Fatal(err)
	}

	otherTenant := "support-knowledge-other-" + newTestID(t)
	otherID := newTestIdentity(t, ctx, pool)
	if _, err = pool.Exec(ctx, "INSERT INTO support_agents(tenant_id,identity_id,active) VALUES($1,$2,true)", otherTenant, otherID); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, "INSERT INTO identity_memberships(id,identity_id,tenant_id,role) VALUES($1,$2,$3,'support')", newTestID(t), otherID, otherTenant); err != nil {
		t.Fatal(err)
	}
	otherManager := createSupportKnowledgeManager(t, ctx, pool, otherTenant)
	grantSupportKnowledgeTestAction(t, ctx, store, otherManager, otherID, ActionSupportKnowledgeRead)
	otherActor := Actor{SubjectID: otherID, TenantID: otherTenant, Role: RoleSupport}
	results, err := store.SearchPublishedSupportKnowledge(ctx, otherActor, false, "OM", "en", "tenant account", 10)
	if err != nil || len(results) != 0 {
		t.Fatalf("tenant content leaked across tenants: %+v %v", results, err)
	}
	if _, _, err = store.CreateSupportKnowledgeRevision(ctx, otherActor, false, tenantArticle.ID, 1, "Cross tenant edit",
		"Attempt to edit a different tenant article.", "attempt cross tenant modification"); !errors.Is(err, ErrSupportKnowledgeNotFound) {
		t.Fatalf("cross-tenant article mutation must be denied: %v", err)
	}

	platformManager := createSupportKnowledgeManager(t, ctx, pool, platformTenantID)
	ungrantedPlatformID := newTestIdentity(t, ctx, pool)
	if _, err = pool.Exec(ctx, "INSERT INTO identity_memberships(id,identity_id,tenant_id,role) VALUES($1,$2,$3,'operator')", newTestID(t), ungrantedPlatformID, platformTenantID); err != nil {
		t.Fatal(err)
	}
	ungrantedPlatform := Actor{SubjectID: ungrantedPlatformID, TenantID: platformTenantID, Role: RoleOperator}
	if _, _, err = store.CreateSupportKnowledgeArticle(ctx, ungrantedPlatform, true, "OM", "en", "safety",
		"Unprivileged platform draft", "This should never be stored.", "attempt without dedicated grant"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("platform operator without dedicated knowledge grant must be denied: %v", err)
	}
	platformAuthorID := newTestIdentity(t, ctx, pool)
	platformReviewerID := newTestIdentity(t, ctx, pool)
	for _, identityID := range []string{platformAuthorID, platformReviewerID} {
		if _, err = pool.Exec(ctx, "INSERT INTO identity_memberships(id,identity_id,tenant_id,role) VALUES($1,$2,$3,'operator')", newTestID(t), identityID, platformTenantID); err != nil {
			t.Fatal(err)
		}
	}
	platformAuthor := Actor{SubjectID: platformAuthorID, TenantID: platformTenantID, Role: RoleOperator}
	platformReviewer := Actor{SubjectID: platformReviewerID, TenantID: platformTenantID, Role: RoleOperator}
	for _, identityID := range []string{platformAuthorID, platformReviewerID} {
		if _, err = store.GrantOperatorAction(ctx, platformManager, platformTenantID, identityID, ActionSupportKnowledgePlatformManage, "grant platform knowledge management"); err != nil {
			t.Fatal(err)
		}
	}
	platformArticle, _, err := store.CreateSupportKnowledgeArticle(ctx, platformAuthor, true, "OM", "en", "safety",
		"Platform safety guidance", "Platform-approved safety guidance for support agents.", "create platform guidance")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.SubmitSupportKnowledgeReview(ctx, platformAuthor, true, platformArticle.ID, 1, "submit platform guidance"); err != nil {
		t.Fatal(err)
	}
	if _, err = store.ReviewSupportKnowledgeRevision(ctx, platformReviewer, true, platformArticle.ID, 1, "approved", "independent platform review"); err != nil {
		t.Fatal(err)
	}
	if _, _, err = store.PublishSupportKnowledgeRevision(ctx, platformReviewer, true, platformArticle.ID, 1, "publish platform guidance"); err != nil {
		t.Fatal(err)
	}
	results, err = store.SearchPublishedSupportKnowledge(ctx, otherActor, false, "OM", "en", "platform safety", 10)
	if err != nil || len(results) != 1 || results[0].Scope != supportKnowledgePlatformScope {
		t.Fatalf("published platform content should be globally visible, tenant content should remain private: %+v %v", results, err)
	}
	platformResults, err := store.SearchPublishedSupportKnowledge(ctx, platformReviewer, true, "OM", "en", "safety guidance", 10)
	if err != nil || len(platformResults) != 1 || platformResults[0].Scope != supportKnowledgePlatformScope {
		t.Fatalf("platform operator should search platform content only: %+v %v", platformResults, err)
	}
	tenantResults, err := store.SearchPublishedSupportKnowledge(ctx, author, false, "OM", "en", "account help", 10)
	if err != nil || len(tenantResults) != 1 || tenantResults[0].Scope != supportKnowledgeTenantScope {
		t.Fatalf("tenant should still see its own tenant content for tenant-only query: %+v %v", tenantResults, err)
	}
}

func TestSupportKnowledgePublicationFailureRollsBackAndSerializes(t *testing.T) {
	pool, store, author, reviewerID, _ := supportEscalationPostgresFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	manager := createSupportKnowledgeManager(t, ctx, pool, author.TenantID)
	for _, action := range []Action{ActionSupportKnowledgeWrite, ActionSupportKnowledgeRead} {
		grantSupportKnowledgeTestAction(t, ctx, store, manager, author.SubjectID, action)
	}
	for _, action := range []Action{ActionSupportKnowledgeReview, ActionSupportKnowledgePublish} {
		grantSupportKnowledgeTestAction(t, ctx, store, manager, reviewerID, action)
	}
	reviewer := Actor{SubjectID: reviewerID, TenantID: author.TenantID, Role: RoleSupport}
	article, _, err := store.CreateSupportKnowledgeArticle(ctx, author, false, "OM", "en", "billing",
		"Invoice support", "Use the approved invoice support procedure.", "create invoice support guidance")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.SubmitSupportKnowledgeReview(ctx, author, false, article.ID, 1, "submit invoice guidance"); err != nil {
		t.Fatal(err)
	}
	if _, err = store.ReviewSupportKnowledgeRevision(ctx, reviewer, false, article.ID, 1, "approved", "approve invoice guidance"); err != nil {
		t.Fatal(err)
	}
	if _, _, err = store.PublishSupportKnowledgeRevision(ctx, reviewer, false, article.ID, 1, "publish initial invoice guidance"); err != nil {
		t.Fatal(err)
	}
	if _, _, err = store.CreateSupportKnowledgeRevision(ctx, author, false, article.ID, 1, "Invoice support correction",
		"Use the approved invoice support procedure and record the resolution.", "create corrected invoice guidance"); err != nil {
		t.Fatal(err)
	}
	if _, err = store.SubmitSupportKnowledgeReview(ctx, author, false, article.ID, 2, "submit corrected invoice guidance"); err != nil {
		t.Fatal(err)
	}
	if _, err = store.ReviewSupportKnowledgeRevision(ctx, reviewer, false, article.ID, 2, "approved", "approve corrected invoice guidance"); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, "CREATE OR REPLACE FUNCTION fail_support_knowledge_publish_test() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.event_type='published' AND NEW.revision_no=2 THEN RAISE EXCEPTION 'injected audit failure'; END IF; RETURN NEW; END $$"); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, "CREATE TRIGGER fail_support_knowledge_publish_test BEFORE INSERT ON support_knowledge_events FOR EACH ROW EXECUTE FUNCTION fail_support_knowledge_publish_test()"); err != nil {
		t.Fatal(err)
	}
	if _, _, err = store.PublishSupportKnowledgeRevision(ctx, reviewer, false, article.ID, 2, "publish with injected audit failure"); err == nil {
		t.Fatal("injected audit failure should fail publication")
	}
	if _, err = pool.Exec(ctx, "DROP TRIGGER fail_support_knowledge_publish_test ON support_knowledge_events"); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, "DROP FUNCTION fail_support_knowledge_publish_test()"); err != nil {
		t.Fatal(err)
	}
	var published *int64
	var status string
	if err = pool.QueryRow(ctx, "SELECT published_revision_no FROM support_knowledge_articles WHERE id=$1", article.ID).Scan(&published); err != nil {
		t.Fatal(err)
	}
	if err = pool.QueryRow(ctx, "SELECT status FROM support_knowledge_revisions WHERE article_id=$1 AND revision_no=2", article.ID).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if published == nil || *published != 1 || status != "approved" {
		t.Fatalf("failed audit must preserve prior publication: published=%v new_revision_status=%s", published, status)
	}
	results, err := store.SearchPublishedSupportKnowledge(ctx, author, false, "OM", "en", "invoice support", 10)
	if err != nil || len(results) != 1 || results[0].RevisionNo != 1 {
		t.Fatalf("failed publication must leave previous published content active: %+v %v", results, err)
	}
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _, publishErr := store.PublishSupportKnowledgeRevision(ctx, reviewer, false, article.ID, 2, "publish after audit recovery")
			errs <- publishErr
		}()
	}
	wg.Wait()
	close(errs)
	successes, conflicts := 0, 0
	for publishErr := range errs {
		if publishErr == nil {
			successes++
		} else if errors.Is(publishErr, ErrSupportKnowledgeConflict) {
			conflicts++
		} else {
			t.Fatalf("unexpected concurrent publish error: %v", publishErr)
		}
	}
	if successes != 1 || conflicts != 1 {
		t.Fatalf("publication must serialize exactly once: successes=%d conflicts=%d", successes, conflicts)
	}
	results, err = store.SearchPublishedSupportKnowledge(ctx, author, false, "OM", "en", "invoice support", 10)
	if err != nil || len(results) != 1 || results[0].RevisionNo != 2 {
		t.Fatalf("successful retry must atomically publish the new revision: %+v %v", results, err)
	}
	var publishedEvents int
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM support_knowledge_events WHERE article_id=$1 AND event_type='published'", article.ID).Scan(&publishedEvents); err != nil {
		t.Fatal(err)
	}
	if publishedEvents != 2 {
		t.Fatalf("expected one audit event for each successful publication, got %d", publishedEvents)
	}
}

func TestSupportKnowledgeConcurrentRevisionCreationRejectsStaleWriter(t *testing.T) {
	pool, store, author, _, _ := supportEscalationPostgresFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	manager := createSupportKnowledgeManager(t, ctx, pool, author.TenantID)
	grantSupportKnowledgeTestAction(t, ctx, store, manager, author.SubjectID, ActionSupportKnowledgeWrite)
	article, _, err := store.CreateSupportKnowledgeArticle(ctx, author, false, "OM", "en", "billing",
		"Payment status", "Use the approved payment status workflow.", "create initial payment guidance")
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _, revisionErr := store.CreateSupportKnowledgeRevision(ctx, author, false, article.ID, 1,
				"Payment status correction", "Use the approved payment status workflow and record the result.",
				"create a correction against revision one")
			errs <- revisionErr
		}()
	}
	wg.Wait()
	close(errs)
	successes, conflicts := 0, 0
	for revisionErr := range errs {
		if revisionErr == nil {
			successes++
		} else if errors.Is(revisionErr, ErrSupportKnowledgeConflict) {
			conflicts++
		} else {
			t.Fatalf("unexpected concurrent revision error: %v", revisionErr)
		}
	}
	if successes != 1 || conflicts != 1 {
		t.Fatalf("stale revision writers must serialize with one conflict: successes=%d conflicts=%d", successes, conflicts)
	}
	var currentRevision, revisionCount int64
	if err = pool.QueryRow(ctx, "SELECT current_revision_no FROM support_knowledge_articles WHERE id=$1", article.ID).Scan(&currentRevision); err != nil {
		t.Fatal(err)
	}
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM support_knowledge_revisions WHERE article_id=$1", article.ID).Scan(&revisionCount); err != nil {
		t.Fatal(err)
	}
	if currentRevision != 2 || revisionCount != 2 {
		t.Fatalf("stale writer must not overwrite or supersede the winner: current=%d revisions=%d", currentRevision, revisionCount)
	}
	var supersededEvents int
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM support_knowledge_events WHERE article_id=$1 AND event_type='revision_superseded'", article.ID).Scan(&supersededEvents); err != nil {
		t.Fatal(err)
	}
	if supersededEvents != 1 {
		t.Fatalf("draft supersession must be explicit in the audit log, got %d events", supersededEvents)
	}
}
