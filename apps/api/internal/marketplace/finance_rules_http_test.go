package marketplace

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/financerules"
)

func TestFinanceRulesHTTPUsesSessionGrantsAndKeepsPreviewReadOnly(t *testing.T) {
	pool, ctx := financeRuleTestPool(t)
	store := &Store{DB: pool}
	operatorID, err := newID()
	if err != nil {
		t.Fatal(err)
	}
	operatorPhone := fmt.Sprintf("+1996%011d", time.Now().UnixNano()%100000000000)
	if _, err := pool.Exec(ctx, "INSERT INTO phone_identities(id,phone_e164) VALUES($1,$2)", operatorID, operatorPhone); err != nil {
		t.Fatal(err)
	}
	operator := Actor{SubjectID: operatorID, TenantID: platformTenantID, Role: RoleOperator}
	if err := ensureTestOperatorGrants(ctx, pool, operator, ActionFinanceRulesAuthor); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO markets(code,default_locale,currency,timezone,policy_version,enabled)
		VALUES('OM','en-OM','OMR','Asia/Muscat','finance-rule-http-test-v1',true)
	`); err != nil {
		t.Fatal(err)
	}

	pepper := []byte("finance-rule-http-session-pepper-at-least-32-bytes")
	tokens, err := store.IssueSession(ctx, VerifiedIdentity{phone: operatorPhone}, pepper, 15*time.Minute, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	handler := &Handler{Store: store, SessionPepper: pepper}
	call := func(method, path, token string, payload any) *httptest.ResponseRecorder {
		t.Helper()
		var body bytes.Buffer
		if payload != nil {
			if err := json.NewEncoder(&body).Encode(payload); err != nil {
				t.Fatal(err)
			}
		}
		req := httptest.NewRequest(method, path, &body)
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	newOperatorToken := func(actions ...Action) (Actor, string) {
		t.Helper()
		id, err := newID()
		if err != nil {
			t.Fatal(err)
		}
		phone := fmt.Sprintf("+1994%011d", time.Now().UnixNano()%100000000000)
		if _, err := pool.Exec(ctx, "INSERT INTO phone_identities(id,phone_e164) VALUES($1,$2)", id, phone); err != nil {
			t.Fatal(err)
		}
		actor := Actor{SubjectID: id, TenantID: platformTenantID, Role: RoleOperator}
		if err := ensureTestOperatorGrants(ctx, pool, actor, actions...); err != nil {
			t.Fatal(err)
		}
		session, err := store.IssueSession(ctx, VerifiedIdentity{phone: phone}, pepper, 15*time.Minute, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		return actor, session.AccessToken
	}

	effectiveFrom := time.Now().UTC().Add(10 * time.Minute).Truncate(time.Second)
	draft := map[string]any{
		"market_id": "OM", "currency": "OMR", "kind": "commission",
		"value_class": "cash", "basis": "fixed_minor", "rate": int64(125),
		"rounding": "half_up", "effective_from": effectiveFrom.Format(time.RFC3339),
		"priority": 1, "provenance": "adopter-policy:FIN-008/http-test/v1",
		"reason": "explicit test policy reference",
	}

	unauthenticated := call(http.MethodGet, financeRuleAPIBase+"/missing/versions", "", nil)
	if unauthenticated.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated request status=%d body=%s", unauthenticated.Code, unauthenticated.Body.String())
	}

	// A valid session without active platform-operator membership is not authority.
	unassignedID, err := newID()
	if err != nil {
		t.Fatal(err)
	}
	unassignedPhone := fmt.Sprintf("+1995%011d", time.Now().UnixNano()%100000000000)
	if _, err := pool.Exec(ctx, "INSERT INTO phone_identities(id,phone_e164) VALUES($1,$2)", unassignedID, unassignedPhone); err != nil {
		t.Fatal(err)
	}
	unassignedTokens, err := store.IssueSession(ctx, VerifiedIdentity{phone: unassignedPhone}, pepper, 15*time.Minute, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	unassignedRequest := httptest.NewRequest(http.MethodGet, financeRuleAPIBase+"/missing/versions", nil)
	unassignedRequest.Header.Set("Authorization", "Bearer "+unassignedTokens.AccessToken)
	if _, resolveErr := handler.financeRuleActor(unassignedRequest); !errors.Is(resolveErr, ErrMembershipNotFound) {
		t.Fatalf("session without operator membership resolved unexpectedly: %T %v", resolveErr, resolveErr)
	}
	unassigned := call(http.MethodGet, financeRuleAPIBase+"/missing/versions", unassignedTokens.AccessToken, nil)
	if unassigned.Code != http.StatusForbidden {
		t.Fatalf("session without operator membership status=%d body=%s", unassigned.Code, unassigned.Body.String())
	}

	created := call(http.MethodPost, financeRuleAPIBase, tokens.AccessToken, draft)
	if created.Code != http.StatusCreated {
		t.Fatalf("create draft status=%d body=%s", created.Code, created.Body.String())
	}
	if created.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("finance rule response must be no-store")
	}
	var record financeRuleRecordResponse
	if err := json.Unmarshal(created.Body.Bytes(), &record); err != nil {
		t.Fatal(err)
	}
	if record.Rule.ID == "" || record.Rule.Version != 1 || record.Rule.Status != financerules.StatusDraft ||
		record.TenantID != platformTenantID || record.CreatedBy != operator.SubjectID {
		t.Fatalf("unexpected finance rule draft: %+v", record)
	}

	// Author permission does not imply read permission.
	deniedRead := call(http.MethodGet, financeRuleAPIBase+"/"+record.Rule.ID+"/versions", tokens.AccessToken, nil)
	if deniedRead.Code != http.StatusForbidden {
		t.Fatalf("read without exact read grant status=%d body=%s", deniedRead.Code, deniedRead.Body.String())
	}
	if err := ensureTestOperatorGrants(ctx, pool, operator, ActionFinanceRulesRead, ActionFinanceRulesApprove); err != nil {
		t.Fatal(err)
	}

	listed := call(http.MethodGet, financeRuleAPIBase+"/"+record.Rule.ID+"/versions", tokens.AccessToken, nil)
	if listed.Code != http.StatusOK {
		t.Fatalf("list versions status=%d body=%s", listed.Code, listed.Body.String())
	}
	var versions []financeRuleRecordResponse
	if err := json.Unmarshal(listed.Body.Bytes(), &versions); err != nil {
		t.Fatal(err)
	}
	if len(versions) != 1 || versions[0].Rule.Version != 1 {
		t.Fatalf("unexpected versions: %+v", versions)
	}

	updatedDraft := map[string]any{}
	for key, value := range draft {
		updatedDraft[key] = value
	}
	updatedDraft["rate"] = int64(250)
	updatedDraft["reason"] = "explicit amended test policy reference"
	versionResponse := call(http.MethodPost, financeRuleAPIBase+"/"+record.Rule.ID+"/versions", tokens.AccessToken, updatedDraft)
	if versionResponse.Code != http.StatusCreated {
		t.Fatalf("create version status=%d body=%s", versionResponse.Code, versionResponse.Body.String())
	}
	var versionRecord financeRuleRecordResponse
	if err := json.Unmarshal(versionResponse.Body.Bytes(), &versionRecord); err != nil {
		t.Fatal(err)
	}
	if versionRecord.Rule.Version != 2 || versionRecord.Rule.Rate != 250 {
		t.Fatalf("unexpected immutable version: %+v", versionRecord.Rule)
	}

	readVersion := call(http.MethodGet, financeRuleAPIBase+"/"+record.Rule.ID+"/versions/2", tokens.AccessToken, nil)
	if readVersion.Code != http.StatusOK {
		t.Fatalf("read version status=%d body=%s", readVersion.Code, readVersion.Body.String())
	}
	diff := call(http.MethodGet, financeRuleAPIBase+"/"+record.Rule.ID+"/diff?from_version=1&to_version=2", tokens.AccessToken, nil)
	if diff.Code != http.StatusOK {
		t.Fatalf("diff status=%d body=%s", diff.Code, diff.Body.String())
	}
	var changes []financeRuleFieldChangeResponse
	if err := json.Unmarshal(diff.Body.Bytes(), &changes); err != nil {
		t.Fatal(err)
	}
	foundRate := false
	for _, change := range changes {
		if change.Field == "rate" && change.Before == float64(125) && change.After == float64(250) {
			foundRate = true
		}
	}
	if !foundRate {
		t.Fatalf("rate change missing from version diff: %+v", changes)
	}

	var eventsBefore int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM finance_rule_lifecycle_events WHERE tenant_id=$1 AND rule_id=$2`, platformTenantID, record.Rule.ID).Scan(&eventsBefore); err != nil {
		t.Fatal(err)
	}
	preview := call(http.MethodPost, financeRuleAPIBase+"/"+record.Rule.ID+"/versions/2/preview", tokens.AccessToken, map[string]any{
		"market_id": "OM", "currency": "OMR", "at": time.Now().UTC().Add(time.Hour).Format(time.RFC3339),
		"basis_minor": int64(1000), "source_id": "preview-only-source",
	})
	if preview.Code != http.StatusOK {
		t.Fatalf("preview status=%d body=%s", preview.Code, preview.Body.String())
	}
	var previewResult financerules.Result
	if err := json.Unmarshal(preview.Body.Bytes(), &previewResult); err != nil {
		t.Fatal(err)
	}
	if !previewResult.PreviewOnly || previewResult.AmountMinor != 250 || previewResult.RuleVersion != 2 {
		t.Fatalf("preview was not read-only or deterministic: %+v", previewResult)
	}
	var eventsAfter int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM finance_rule_lifecycle_events WHERE tenant_id=$1 AND rule_id=$2`, platformTenantID, record.Rule.ID).Scan(&eventsAfter); err != nil {
		t.Fatal(err)
	}
	if eventsAfter != eventsBefore {
		t.Fatalf("preview wrote lifecycle events: before=%d after=%d", eventsBefore, eventsAfter)
	}

	// A creator cannot approve their own version, even with the approve grant.
	approval := call(http.MethodPost, financeRuleAPIBase+"/"+record.Rule.ID+"/versions/2/approve", tokens.AccessToken, map[string]string{
		"approval_id": "self-approval-attempt", "reason": "must be rejected",
	})
	if approval.Code != http.StatusConflict {
		t.Fatalf("self-approval status=%d body=%s", approval.Code, approval.Body.String())
	}

	reviewer, reviewerToken := newOperatorToken(ActionFinanceRulesApprove)
	approved := call(http.MethodPost, financeRuleAPIBase+"/"+record.Rule.ID+"/versions/2/approve", reviewerToken, map[string]string{
		"approval_id": "http-review-approval", "reason": "independent reviewer approval",
	})
	if approved.Code != http.StatusOK {
		t.Fatalf("independent approval status=%d body=%s", approved.Code, approved.Body.String())
	}
	var approvedRecord financeRuleRecordResponse
	if err := json.Unmarshal(approved.Body.Bytes(), &approvedRecord); err != nil {
		t.Fatal(err)
	}
	if approvedRecord.Rule.Status != financerules.StatusApproved || approvedRecord.ApprovedBy != reviewer.SubjectID {
		t.Fatalf("approval actor/status not persisted: %+v", approvedRecord)
	}

	publisher, publisherToken := newOperatorToken(ActionFinanceRulesPublish)
	scheduled := call(http.MethodPost, financeRuleAPIBase+"/"+record.Rule.ID+"/versions/2/schedule", publisherToken, map[string]any{
		"scheduled_for": time.Now().UTC().Add(2 * time.Hour).Format(time.RFC3339),
		"reason": "scheduled by an independent publisher",
	})
	if scheduled.Code != http.StatusOK {
		t.Fatalf("schedule status=%d body=%s", scheduled.Code, scheduled.Body.String())
	}
	var scheduledRecord financeRuleRecordResponse
	if err := json.Unmarshal(scheduled.Body.Bytes(), &scheduledRecord); err != nil {
		t.Fatal(err)
	}
	if scheduledRecord.Rule.Status != financerules.StatusScheduled || scheduledRecord.ScheduledFor == nil {
		t.Fatalf("scheduled state/time not persisted: %+v", scheduledRecord)
	}
	var scheduledActor string
	if err := pool.QueryRow(ctx, \`SELECT actor_id FROM finance_rule_lifecycle_events WHERE tenant_id=$1 AND rule_id=$2 AND version=2 AND event_type='scheduled'\`, platformTenantID, record.Rule.ID).Scan(&scheduledActor); err != nil {
		t.Fatal(err)
	}
	if scheduledActor != publisher.SubjectID {
		t.Fatalf("schedule event actor=%q want publisher %q", scheduledActor, publisher.SubjectID)
	}

	_, retirerToken := newOperatorToken(ActionFinanceRulesRetire)
	retired := call(http.MethodPost, financeRuleAPIBase+"/"+record.Rule.ID+"/versions/2/retire", retirerToken, map[string]string{
		"reason": "scheduled policy superseded",
	})
	if retired.Code != http.StatusOK {
		t.Fatalf("retire status=%d body=%s", retired.Code, retired.Body.String())
	}
	var retiredRecord financeRuleRecordResponse
	if err := json.Unmarshal(retired.Body.Bytes(), &retiredRecord); err != nil {
		t.Fatal(err)
	}
	if retiredRecord.Rule.Status != financerules.StatusRetired {
		t.Fatalf("retire transition not persisted: %+v", retiredRecord.Rule)
	}

	// A foreign-tenant rule remains invisible even when its identifier is known.
	foreign := financeRuleTestActor(t, ctx, pool, "finance-rule-foreign-tenant", ActionFinanceRulesAuthor)
	foreignID, err := newID()
	if err != nil {
		t.Fatal(err)
	}
	foreignRule := financerules.Rule{
		ID: foreignID, Version: 1, MarketID: "OM", Currency: "OMR",
		Kind: financerules.Commission, ValueClass: financerules.Cash, Status: financerules.StatusDraft,
		Basis: financerules.FixedMinor, Rate: 100, Rounding: financerules.HalfUp,
		EffectiveFrom: effectiveFrom, Priority: 1, Provenance: "adopter-policy:foreign-tenant-test",
	}
	service := financerules.Service{Repository: store, Grants: store, Markets: store}
	if _, err := service.CreateDraft(ctx, financerules.Actor{TenantID: foreign.TenantID, IdentityID: foreign.SubjectID}, foreignRule, "foreign tenant fixture"); err != nil {
		t.Fatal(err)
	}
	foreignRead := call(http.MethodGet, financeRuleAPIBase+"/"+foreignID+"/versions/1", tokens.AccessToken, nil)
	if foreignRead.Code != http.StatusNotFound {
		t.Fatalf("cross-tenant rule read status=%d body=%s", foreignRead.Code, foreignRead.Body.String())
	}

	unknownField := map[string]any{}
	for key, value := range draft {
		unknownField[key] = value
	}
	unknownField["tenant_id"] = "attacker-controlled"
	invalid := call(http.MethodPost, financeRuleAPIBase, tokens.AccessToken, unknownField)
	if invalid.Code != http.StatusBadRequest {
		t.Fatalf("unknown tenant field status=%d body=%s", invalid.Code, invalid.Body.String())
	}
	oversized := call(http.MethodPost, financeRuleAPIBase, tokens.AccessToken, strings.Repeat("x", financeRuleMaxRequestBytes+1))
	if oversized.Code != http.StatusBadRequest {
		t.Fatalf("oversized request status=%d body=%s", oversized.Code, oversized.Body.String())
	}
	method := call(http.MethodGet, financeRuleAPIBase, tokens.AccessToken, nil)
	if method.Code != http.StatusMethodNotAllowed {
		t.Fatalf("unsupported method status=%d body=%s", method.Code, method.Body.String())
	}
	if strings.Contains(created.Body.String(), "attacker-controlled") {
		t.Fatalf("untrusted tenant data leaked in response: %s", created.Body.String())
	}
}
