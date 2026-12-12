package marketplace

import (
	"context"
	"errors"
	"testing"

	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/growthcontent"
)

func TestPostgresEditorialQueueAndLifecycleHistoryAreTenantScoped(t *testing.T) {
	f := newGrowthContentFixture(t)
	ctx := context.Background()
	approvedEnglish := f.createApproved(t)

	if _, err := f.pool.Exec(ctx, "INSERT INTO market_locales(market_code,locale,is_default) VALUES('OM','ar',false)"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `
		INSERT INTO category_translations(market_code,category_id,locale,display_name,description)
		VALUES('OM','growth-ac-repair','ar','إصلاح المكيفات','خدمات إصلاح وصيانة المكيفات')
	`); err != nil {
		t.Fatal(err)
	}
	authorOnly := newTestIdentity(t, ctx, f.pool)
	if _, err := f.pool.Exec(ctx, `
		INSERT INTO identity_memberships(id,identity_id,tenant_id,role)
		VALUES($1,$2,$3,'operator')
	`, newTestID(t), authorOnly, f.tenant); err != nil {
		t.Fatal(err)
	}
	grantID := "growth-editorial-author-" + newTestID(t)
	if _, err := f.pool.Exec(ctx, `
		INSERT INTO operator_action_grants(id,identity_id,tenant_id,action,granted_by_kind,granted_by_identity_id,grant_reason)
		VALUES($1,$2,$3,$4,'system_bootstrap',NULL,'editorial queue integration test')
	`, grantID, authorOnly, f.tenant, string(growthcontent.ActionAuthor)); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `
		INSERT INTO operator_permission_events(grant_id,tenant_id,identity_id,action,event_type,actor_kind,actor_identity_id,reason,after_state)
		VALUES($1,$2,$3,$4,'granted','system_bootstrap',NULL,'editorial queue integration test',$5::jsonb)
	`, grantID, f.tenant, authorOnly, string(growthcontent.ActionAuthor), []byte(`{"fixture":true}`)); err != nil {
		t.Fatal(err)
	}
	arabicPage := f.page()
	arabicPage.Key.Locale = "ar"
	arabicPage.Title = "إصلاح المكيفات في مسقط"
	arabicPage.Description = "خدمات إصلاح محلية موثوقة للمنازل والشركات في مسقط."
	arabicDraft, err := f.service.CreateDraft(ctx, f.actor(authorOnly), arabicPage, growthcontent.AIProvenance{})
	if err != nil {
		t.Fatalf("create author-only Arabic draft: %v", err)
	}

	authorQueue, err := f.service.ListVersions(ctx, f.actor(authorOnly), growthcontent.ListFilter{}, "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(authorQueue.Versions) != 1 || authorQueue.Versions[0].ID != arabicDraft.ID ||
		!authorQueue.Capabilities.CanAuthor || authorQueue.Capabilities.CanReview || authorQueue.Capabilities.CanPublish {
		t.Fatalf("author-only queue leaked another author's version or capability: %#v", authorQueue)
	}

	reviewerQueue, err := f.service.ListVersions(ctx, f.actor(f.reviewer), growthcontent.ListFilter{Market: "OM"}, "", 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(reviewerQueue.Versions) != 1 || reviewerQueue.NextCursor == "" ||
		!reviewerQueue.Capabilities.CanReview || reviewerQueue.Capabilities.CanAuthor || reviewerQueue.Capabilities.CanPublish {
		t.Fatalf("reviewer queue/capabilities are incorrect: %#v", reviewerQueue)
	}
	secondPage, err := f.service.ListVersions(ctx, f.actor(f.reviewer), growthcontent.ListFilter{Market: "OM"}, reviewerQueue.NextCursor, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(secondPage.Versions) != 1 || secondPage.NextCursor != "" ||
		reviewerQueue.Versions[0].ID == secondPage.Versions[0].ID {
		t.Fatalf("reviewer pagination repeated or omitted a version: first=%#v second=%#v", reviewerQueue, secondPage)
	}

	approvedFilter, err := f.service.ListVersions(ctx, f.actor(f.reviewer), growthcontent.ListFilter{Market: "OM", Locale: "en", Status: growthcontent.StatusApproved}, "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(approvedFilter.Versions) != 1 || approvedFilter.Versions[0].ID != approvedEnglish.ID {
		t.Fatalf("editorial status/locale filter returned wrong versions: %#v", approvedFilter.Versions)
	}

	events, err := f.service.ListEvents(ctx, f.actor(f.reviewer), approvedEnglish.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) < 3 {
		t.Fatalf("lifecycle history omitted transitions: %#v", events)
	}
	var createdEvent, submittedEvent, approvedEvent *growthcontent.LifecycleEvent
	for index := range events {
		event := &events[index]
		if event.EventType == "created" {
			createdEvent = event
		}
		if event.EventType == "submitted" {
			submittedEvent = event
		}
		if event.EventType == "approved" {
			approvedEvent = event
		}
		if index > 0 {
			previous := events[index-1]
			if event.CreatedAt.Before(previous.CreatedAt) ||
				(event.CreatedAt.Equal(previous.CreatedAt) && event.ID < previous.ID) {
				t.Fatalf("lifecycle history is not stably ordered: %#v", events)
			}
		}
	}
	if createdEvent == nil || submittedEvent == nil || approvedEvent == nil ||
		approvedEvent.FromStatus != growthcontent.StatusSubmitted ||
		approvedEvent.ToStatus != growthcontent.StatusApproved ||
		approvedEvent.ApprovalReference == "" || approvedEvent.ActorIdentityID != f.reviewer {
		t.Fatalf("lifecycle history omitted immutable transition provenance: %#v", events)
	}
	if _, err = f.service.ListEvents(ctx, f.actor(authorOnly), approvedEnglish.ID); !errors.Is(err, growthcontent.ErrNotFound) {
		t.Fatalf("author-only actor must not read another author's event history: %v", err)
	}

	foreign, err := (postgresGrowthContentRepository{store: f.store}).ListVersions(
		ctx, "another-tenant", f.reviewer, growthcontent.ListFilter{}, nil, 10, false,
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(foreign) != 0 {
		t.Fatalf("tenant-scoped repository returned foreign versions: %#v", foreign)
	}
	if _, err = f.service.ListVersions(ctx, f.actor(f.reviewer), growthcontent.ListFilter{Status: growthcontent.Status("made-up")}, "", 10); !errors.Is(err, growthcontent.ErrInvalid) {
		t.Fatalf("invalid lifecycle status filter must fail: %v", err)
	}
	if _, err = f.service.ListVersions(ctx, f.actor(f.reviewer), growthcontent.ListFilter{}, "invalid-cursor", 10); !errors.Is(err, growthcontent.ErrInvalid) {
		t.Fatalf("malformed editorial cursor must fail: %v", err)
	}
}
