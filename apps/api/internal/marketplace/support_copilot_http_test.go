package marketplace

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSupportCopilotHTTPDisabledInferenceIsAuditedAndNoStore(t *testing.T) {
	handler, token := supportKnowledgeHTTPFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	migration, err := os.ReadFile(filepath.Join("..", "..", "migrations", "095_support_copilot_suggestion_audits.sql"))
	if err != nil { t.Fatal(err) }
	if _, err = execMigrationScript(ctx, handler.Store.DB, migration); err != nil {
		t.Fatalf("apply support copilot audit migration: %v", err)
	}
	requesterID := newTestIdentity(t, ctx, handler.Store.DB)
	caseID := "copilot-case-" + newTestID(t)
	if _, err = handler.Store.DB.Exec(ctx, `
		INSERT INTO support_cases
			(id,tenant_id,requester_identity_id,market_code,locale,category,priority,status,title,description,sla_due_at)
		VALUES($1,$2,$3,'OM','en','billing','normal','open','Billing question','Customer asks about a charge.',now()+interval '1 day')
	`, caseID, handler.DefaultTenantID, requesterID); err != nil {
		t.Fatalf("create support case: %v", err)
	}

	response := callSupportKnowledgeHTTP(handler, token, http.MethodPost,
		supportCopilotCasePrefix+caseID+"/copilot/suggestion", "")
	if response.Code != http.StatusServiceUnavailable ||
		response.Header().Get("Cache-Control") != "private, no-store" ||
		!strings.Contains(response.Body.String(), "support copilot is unavailable") {
		t.Fatalf("disabled inference did not fail closed: status=%d headers=%v body=%s",
			response.Code, response.Header(), response.Body.String())
	}
	var outcome, policyDecision string
	var rawEvidence []byte
	if err = handler.Store.DB.QueryRow(ctx, `
		SELECT outcome,policy_decision,evidence_refs
		FROM support_copilot_suggestion_audits
		WHERE tenant_id=$1 AND case_id=$2
		ORDER BY id DESC LIMIT 1
	`, handler.DefaultTenantID, caseID).Scan(&outcome, &policyDecision, &rawEvidence); err != nil {
		t.Fatalf("read metadata-only audit: %v", err)
	}
	if outcome != "inference_disabled" || policyDecision != "disabled_by_default" ||
		string(rawEvidence) != "[]" {
		t.Fatalf("unexpected disabled-inference audit: outcome=%s policy=%s evidence=%s",
			outcome, policyDecision, rawEvidence)
	}
	var count int
	if err = handler.Store.DB.QueryRow(ctx, `
		SELECT count(*) FROM support_copilot_suggestion_audits
		WHERE tenant_id=$1 AND case_id=$2
	`, handler.DefaultTenantID, caseID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("expected one metadata-only audit row, count=%d err=%v", count, err)
	}
}

func TestSupportCopilotOpenAPIContract(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "packages", "contracts", "openapi.v1.json"))
	if err != nil { t.Fatal(err) }
	var document map[string]any
	if err = json.Unmarshal(raw, &document); err != nil { t.Fatalf("OpenAPI JSON invalid: %v", err) }
	paths, ok := document["paths"].(map[string]any)
	if !ok { t.Fatal("OpenAPI paths missing") }
	path := paths["/v1/support/cases/{case_id}/copilot/suggestion"]
	if path == nil { t.Fatal("OpenAPI is missing Support Copilot suggestion route") }
	post, ok := path.(map[string]any)["post"].(map[string]any)
	if !ok { t.Fatal("Support Copilot POST operation missing") }
	if post["operationId"] != "create_support_copilot_suggestion" {
		t.Fatalf("unexpected operationId: %v", post["operationId"])
	}
	description, _ := post["description"].(string)
	for _, phrase := range []string{"human review","disabled","never changes case state"} {
		if !strings.Contains(strings.ToLower(description), phrase) {
			t.Errorf("OpenAPI description omits safety boundary %q", phrase)
		}
	}
}
