package marketplace

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/supportcopilot"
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

	if _, err = handler.Store.DB.Exec(ctx, `
		UPDATE support_copilot_suggestion_audits SET outcome='generated'
		WHERE tenant_id=$1 AND case_id=$2
	`, handler.DefaultTenantID, caseID); err == nil {
		t.Fatal("audit row update was not blocked")
	}
	if _, err = handler.Store.DB.Exec(ctx, `
		DELETE FROM support_copilot_suggestion_audits WHERE tenant_id=$1 AND case_id=$2
	`, handler.DefaultTenantID, caseID); err == nil {
		t.Fatal("audit row deletion was not blocked")
	}
	if _, err = handler.Store.DB.Exec(ctx, `TRUNCATE support_copilot_suggestion_audits`); err == nil {
		t.Fatal("audit table truncate was not blocked")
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


type noCallSupportCopilotModel struct { called bool }
func (m *noCallSupportCopilotModel) Generate(context.Context,supportcopilot.ModelInput)(supportcopilot.ModelOutput,error) {
	m.called=true
	return supportcopilot.ModelOutput{},nil
}

func TestSupportCopilotNoGroundingAbstainsWithoutMutatingCase(t *testing.T) {
	handler,token:=supportKnowledgeHTTPFixture(t)
	ctx,cancel:=context.WithTimeout(context.Background(),30*time.Second)
	defer cancel()
	migration,err:=os.ReadFile(filepath.Join("..","..","migrations","095_support_copilot_suggestion_audits.sql"))
	if err!=nil { t.Fatal(err) }
	if _,err=execMigrationScript(ctx,handler.Store.DB,migration);err!=nil { t.Fatalf("apply audit migration: %v",err) }
	requesterID:=newTestIdentity(t,ctx,handler.Store.DB)
	caseID:="copilot-no-grounding-"+newTestID(t)
	if _,err=handler.Store.DB.Exec(ctx,`
		INSERT INTO support_cases
			(id,tenant_id,requester_identity_id,market_code,locale,category,priority,status,title,description,sla_due_at)
		VALUES($1,$2,$3,'OM','en','billing','normal','open','Unmatched product question','No published article covers this question.',now()+interval '1 day')
	`,caseID,handler.DefaultTenantID,requesterID);err!=nil { t.Fatal(err) }
	var beforeStatus,beforePriority string
	var beforeAssignee sql.NullString
	var beforeSLA,beforeUpdated time.Time
	var beforeEvents int
	if err=handler.Store.DB.QueryRow(ctx,`SELECT count(*) FROM support_case_events WHERE case_id=$1`,caseID).Scan(&beforeEvents);err!=nil { t.Fatal(err) }
	if err=handler.Store.DB.QueryRow(ctx,`
		SELECT status,priority,assigned_support_identity_id,sla_due_at,updated_at
		FROM support_cases WHERE id=$1
	`,caseID).Scan(&beforeStatus,&beforePriority,&beforeAssignee,&beforeSLA,&beforeUpdated);err!=nil { t.Fatal(err) }
	model:=&noCallSupportCopilotModel{}
	handler.SupportCopilot=&supportcopilot.Service{
		Repository:SupportCopilotRepository{Store:handler.Store},
		Policy:supportcopilot.StaticInferencePolicy{Enabled:true,Decision:"test-explicit-policy"},
		Redactor:supportcopilot.RegexRedactor{},Model:model,Timeout:time.Second,MinConfidence:0.6,
	}
	response:=callSupportKnowledgeHTTP(handler,token,http.MethodPost,supportCopilotCasePrefix+caseID+"/copilot/suggestion","")
	if response.Code!=http.StatusOK || response.Header().Get("Cache-Control")!="private, no-store" {
		t.Fatalf("no-grounding route failed: status=%d headers=%v body=%s",response.Code,response.Header(),response.Body.String())
	}
	var suggestion supportcopilot.Suggestion
	if err=json.Unmarshal(response.Body.Bytes(),&suggestion);err!=nil { t.Fatal(err) }
	if !suggestion.Abstained || !suggestion.RequiresHumanReview || suggestion.ResponseDraft!="" || suggestion.SuggestedNextStep!="" {
		t.Fatalf("no-grounding result was not an abstention: %+v",suggestion)
	}
	if model.called { t.Fatal("model was called without approved published evidence") }
	var afterStatus,afterPriority string
	var afterAssignee sql.NullString
	var afterSLA,afterUpdated time.Time
	if err=handler.Store.DB.QueryRow(ctx,`
		SELECT status,priority,assigned_support_identity_id,sla_due_at,updated_at
		FROM support_cases WHERE id=$1
	`,caseID).Scan(&afterStatus,&afterPriority,&afterAssignee,&afterSLA,&afterUpdated);err!=nil { t.Fatal(err) }
	var afterEvents int
	if err=handler.Store.DB.QueryRow(ctx,`SELECT count(*) FROM support_case_events WHERE case_id=$1`,caseID).Scan(&afterEvents);err!=nil { t.Fatal(err) }
	if beforeEvents!=afterEvents {
		t.Fatalf("copilot changed support case event count: before=%d after=%d",beforeEvents,afterEvents)
	}
	if beforeStatus!=afterStatus || beforePriority!=afterPriority || beforeSLA!=afterSLA || !beforeUpdated.Equal(afterUpdated) ||
		beforeAssignee.Valid!=afterAssignee.Valid || (beforeAssignee.Valid && beforeAssignee.String!=afterAssignee.String) {
		t.Fatalf("copilot changed support case state: before=%q/%q/%v/%v/%v after=%q/%q/%v/%v/%v",
			beforeStatus,beforePriority,beforeAssignee,beforeSLA,beforeUpdated,
			afterStatus,afterPriority,afterAssignee,afterSLA,afterUpdated)
	}
	var outcome string
	if err=handler.Store.DB.QueryRow(ctx,`
		SELECT outcome FROM support_copilot_suggestion_audits WHERE tenant_id=$1 AND case_id=$2 ORDER BY id DESC LIMIT 1
	`,handler.DefaultTenantID,caseID).Scan(&outcome);err!=nil || outcome!="no_grounding" {
		t.Fatalf("no-grounding audit missing: outcome=%q err=%v",outcome,err)
	}
}


func TestSupportCopilotRejectsInactiveSupportAgentAndRevokedCaseGrant(t *testing.T) {
	t.Run("inactive-agent",func(t *testing.T){
		handler,token:=supportKnowledgeHTTPFixture(t)
		ctx,cancel:=context.WithTimeout(context.Background(),30*time.Second)
		defer cancel()
		req:=httptest.NewRequest(http.MethodPost,supportCopilotCasePrefix+"case-1/copilot/suggestion",nil)
		req.Header.Set("Authorization","Bearer "+token)
		principal,err:=handler.principal(req)
		if err!=nil { t.Fatal(err) }
		requesterID:=newTestIdentity(t,ctx,handler.Store.DB)
		caseID:="copilot-inactive-"+newTestID(t)
		if _,err=handler.Store.DB.Exec(ctx,`
			INSERT INTO support_cases
				(id,tenant_id,requester_identity_id,market_code,locale,category,priority,status,title,description,sla_due_at)
			VALUES($1,$2,$3,'OM','en','billing','normal','open','Inactive agent case','A real case for inactive-agent authorization.',now()+interval '1 day')
		`,caseID,handler.DefaultTenantID,requesterID);err!=nil { t.Fatal(err) }
		if _,err=handler.Store.DB.Exec(ctx,`
			UPDATE support_agents SET active=false WHERE tenant_id=$1 AND identity_id=$2
		`,handler.DefaultTenantID,principal.IdentityID);err!=nil { t.Fatal(err) }
		response:=callSupportKnowledgeHTTP(handler,token,http.MethodPost,supportCopilotCasePrefix+caseID+"/copilot/suggestion","")
		if response.Code!=http.StatusNotFound { t.Fatalf("inactive support agent status=%d body=%s",response.Code,response.Body.String()) }
	})
	t.Run("revoked-case-read-grant",func(t *testing.T){
		handler,token:=supportKnowledgeHTTPFixture(t)
		ctx,cancel:=context.WithTimeout(context.Background(),30*time.Second)
		defer cancel()
		req:=httptest.NewRequest(http.MethodPost,supportCopilotCasePrefix+"case-2/copilot/suggestion",nil)
		req.Header.Set("Authorization","Bearer "+token)
		principal,err:=handler.principal(req)
		if err!=nil { t.Fatal(err) }
		requesterID:=newTestIdentity(t,ctx,handler.Store.DB)
		caseID:="copilot-denied-"+newTestID(t)
		if _,err=handler.Store.DB.Exec(ctx,`
			INSERT INTO support_cases
				(id,tenant_id,requester_identity_id,market_code,locale,category,priority,status,title,description,sla_due_at)
			VALUES($1,$2,$3,'OM','en','billing','normal','open','Private case','Private customer description.',now()+interval '1 day')
		`,caseID,handler.DefaultTenantID,requesterID);err!=nil { t.Fatal(err) }
		if _,err=handler.Store.DB.Exec(ctx,`
			UPDATE support_agent_action_grants
			SET revoked_at=now(),revoked_by_identity_id=$3,revoke_reason='copilot test grant revoked'
			WHERE tenant_id=$1 AND identity_id=$2 AND action='support:case:read' AND revoked_at IS NULL
		`,handler.DefaultTenantID,principal.IdentityID,requesterID);err!=nil { t.Fatal(err) }
		response:=callSupportKnowledgeHTTP(handler,token,http.MethodPost,supportCopilotCasePrefix+caseID+"/copilot/suggestion","")
		if response.Code!=http.StatusNotFound { t.Fatalf("revoked case-read grant status=%d body=%s",response.Code,response.Body.String()) }
	})
}
