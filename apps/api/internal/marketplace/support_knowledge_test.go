package marketplace

import (
	"context"
	"errors"
	"testing"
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

func TestSupportKnowledgeActionsRequireExplicitAllowlist(t *testing.T) {
	for _, action := range []Action{
		ActionSupportKnowledgeRead,ActionSupportKnowledgeWrite,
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
