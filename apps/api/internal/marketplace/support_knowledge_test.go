package marketplace

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestSupportKnowledgeValidationAndHash(t *testing.T) {
	valid := []string{"OM", "en", "general", "Support policy", "Use the approved support process.", "Reviewed by the policy owner"}
	if err := validateSupportKnowledgeContent(valid[0], valid[1], valid[2], valid[3], valid[4], valid[5]); err != nil {
		t.Fatalf("valid support knowledge content rejected: %v", err)
	}
	invalid := [][]string{
		{"om","en","general","Support policy","Use the approved support process.","Reviewed by the policy owner"},
		{"OM","xx","Bad category!","Support policy","Use the approved support process.","Reviewed by the policy owner"},
		{"OM","en","general","bad","Use the approved support process.","Reviewed by the policy owner"},
		{"OM","en","general","Support policy"," ","Reviewed by the policy owner"},
		{"OM","en","general","Support policy","Use the approved support process.","no"},
	}
	for i, values := range invalid {
		if err := validateSupportKnowledgeContent(values[0],values[1],values[2],values[3],values[4],values[5]); !errors.Is(err,ErrSupportKnowledgeInvalid) {
			t.Fatalf("invalid case %d was accepted: %v",i,err)
		}
	}
	first := supportKnowledgeContentHash("Support policy","Use the approved support process.")
	second := supportKnowledgeContentHash(" Support policy ","Use the approved support process. ")
	if first != second || len(first) != 64 {
		t.Fatalf("content hash is not deterministic: %q %q",first,second)
	}
	if first == supportKnowledgeContentHash("Support policy","Different content.") {
		t.Fatal("content hash did not change when content changed")
	}
}

func TestSupportAgentGrantActionsRequireExplicitAllowlist(t *testing.T) {
	for _, action := range []Action{
		ActionSupportEscalationRequest,ActionSupportKnowledgeRead,ActionSupportKnowledgeWrite,
		ActionSupportKnowledgeReview,ActionSupportKnowledgePublish,
	} {
		if !validSupportAgentGrantAction(action) {
			t.Fatalf("support knowledge action %q is not grantable",action)
		}
	}
	if !validOperatorGrantAction(ActionSupportKnowledgePlatformManage) {
		t.Fatal("platform knowledge-management action is not grantable")
	}
	if validSupportAgentGrantAction(ActionSupportKnowledgePlatformManage) {
		t.Fatal("platform knowledge-management action must not be tenant-grantable")
	}
}

func TestSupportKnowledgeStoreFailsClosedWithoutDatabase(t *testing.T) {
	store := &Store{}
	_, err := store.SearchPublishedSupportKnowledge(context.Background(),Actor{SubjectID:"support",TenantID:"tenant-a",Role:RoleSupport},false,"OM","en","support policy",10)
	if !errors.Is(err,ErrSupportKnowledgeUnavailable) {
		t.Fatalf("missing database must fail closed, got %v",err)
	}
}


func TestSupportKnowledgeRetrievalReportsUnavailableWhenDatabasePoolIsClosed(t *testing.T) {
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, "postgres://postgres:postgres@127.0.0.1:1/marketplace?connect_timeout=1")
	if err != nil {
		t.Fatalf("create closed-pool fixture: %v", err)
	}
	pool.Close()
	store := &Store{DB: pool}
	actor := Actor{SubjectID: "support", TenantID: "tenant-a", Role: RoleSupport}
	if _, err = store.SearchPublishedSupportKnowledge(ctx, actor, false, "OM", "en", "support policy", 10); !errors.Is(err, ErrSupportKnowledgeUnavailable) {
		t.Fatalf("closed database must return explicit unavailable, got %v", err)
	}
	if _, _, err = store.GetSupportKnowledgeArticle(ctx, actor, false, "article-1"); !errors.Is(err, ErrSupportKnowledgeUnavailable) {
		t.Fatalf("closed database detail read must return explicit unavailable, got %v", err)
	}
}
