package marketplace

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"
)

type escalationAuthorizerFixture struct{ grants map[Action]bool }

func (a escalationAuthorizerFixture) Authorize(_ context.Context, actor Actor, action Action) error {
	if actor.Role != RoleSupport || actor.SubjectID == "" || actor.TenantID == "" || !a.grants[action] {
		return ErrForbidden
	}
	return nil
}

type escalationTemplateFixture struct{ template NotificationTemplateRef; err error }

func (r escalationTemplateFixture) ResolveApproved(_ context.Context, tenant, market, locale, id string) (NotificationTemplateRef, error) {
	if r.err != nil { return NotificationTemplateRef{}, r.err }
	if r.template.ID != id || r.template.TenantID != tenant || r.template.MarketID != market || r.template.Locale != locale {
		return NotificationTemplateRef{}, ErrEscalationUnavailable
	}
	return r.template, nil
}

type escalationRepositoryFixture struct {
	mu sync.Mutex
	policies []EscalationPolicy
	cases map[string][]EscalationCase
	candidates map[string]EscalationCandidate
	requests map[string]EscalationRequest
	next int
	caseMutations int
	outboxIntents int
	approvals []EscalationApproval
}

func newEscalationRepositoryFixture() *escalationRepositoryFixture {
	return &escalationRepositoryFixture{
		cases: map[string][]EscalationCase{},
		candidates: map[string]EscalationCandidate{},
		requests: map[string]EscalationRequest{},
	}
}

func (r *escalationRepositoryFixture) CreatePolicy(_ context.Context, policy EscalationPolicy) (EscalationPolicy, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	policy.Version = 1
	r.policies = append(r.policies, policy)
	return policy, nil
}
func (r *escalationRepositoryFixture) ListEffectivePolicies(_ context.Context, now time.Time, limit int) ([]EscalationPolicy, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]EscalationPolicy, 0)
	for _, p := range r.policies {
		if !p.EffectiveFrom.After(now) && (p.EffectiveUntil == nil || now.Before(*p.EffectiveUntil)) {
			out = append(out, p)
		}
		if len(out) == limit { break }
	}
	return out, nil
}
func (r *escalationRepositoryFixture) ListEligibleCases(_ context.Context, policy EscalationPolicy, _ time.Time, limit int) ([]EscalationCase, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	rows := r.cases[policy.ID]
	if len(rows) > limit { rows = rows[:limit] }
	return append([]EscalationCase(nil), rows...), nil
}
func (r *escalationRepositoryFixture) CreateCandidate(_ context.Context, candidate EscalationCandidate) (EscalationCandidate, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if existing, ok := r.candidates[candidate.IdempotencyKey]; ok {
		return existing, false, nil
	}
	r.next++
	candidate.ID = fmt.Sprintf("candidate-%d", r.next)
	r.candidates[candidate.IdempotencyKey] = candidate
	return candidate, true, nil
}
func (r *escalationRepositoryFixture) RequestCandidate(_ context.Context, request EscalationRequest) (EscalationCandidate, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	key := escalationOperatorRequestKey(request)
	if existing, ok := r.candidates[key]; ok {
		previous := r.requests[key]
		if previous.ActorID != request.ActorID || previous.CaseID != request.CaseID ||
			previous.PolicyID != request.PolicyID || previous.Level != request.Level ||
			previous.Reason != request.Reason {
			return EscalationCandidate{}, false, ErrEscalationConflict
		}
		return existing, false, nil
	}
	var policy *EscalationPolicy
	for i := range r.policies {
		p := &r.policies[i]
		if p.ID == request.PolicyID && p.TenantID == request.TenantID &&
			!p.EffectiveFrom.After(request.At) && (p.EffectiveUntil == nil || request.At.Before(*p.EffectiveUntil)) {
			policy = p
			break
		}
	}
	if policy == nil {
		return EscalationCandidate{}, false, ErrEscalationConflict
	}
	var step *EscalationStep
	for i := range policy.Steps {
		if policy.Steps[i].Level == request.Level {
			step = &policy.Steps[i]
			break
		}
	}
	if step == nil {
		return EscalationCandidate{}, false, ErrEscalationInvalid
	}
	var supportCase *EscalationCase
	for i := range r.cases[policy.ID] {
		c := &r.cases[policy.ID][i]
		if c.ID == request.CaseID && c.TenantID == request.TenantID &&
			(c.Status == "open" || c.Status == "in_progress" || c.Status == "waiting_customer") &&
			c.MarketID != "" && c.Locale != "" && !c.SLADueAt.IsZero() {
			supportCase = c
			break
		}
	}
	if supportCase == nil {
		return EscalationCandidate{}, false, ErrEscalationConflict
	}
	r.next++
	candidate := EscalationCandidate{
		ID: fmt.Sprintf("candidate-%d", r.next), IdempotencyKey: key, RequestReason: request.Reason,
		TenantID: request.TenantID, CaseID: supportCase.ID, MarketID: supportCase.MarketID,
		Locale: supportCase.Locale, PolicyID: policy.ID, PolicyVersion: policy.Version,
		Level: step.Level, OffsetFromDueSeconds: step.OffsetFromDueSeconds,
		TriggerAt: request.At.UTC(), SLADueAt: supportCase.SLADueAt.UTC(),
		ObservedAt: request.At.UTC(), CaseUpdatedAt: supportCase.UpdatedAt.UTC(),
		CaseStatus: supportCase.Status, CasePriority: supportCase.Priority,
		CurrentAssigneeID: supportCase.AssignedSupportIdentityID,
		TargetTeamID: step.TargetTeamID, TargetSupportIdentityID: step.TargetSupportIdentityID,
		TargetPriority: step.TargetPriority, Status: "pending",
	}
	r.candidates[key] = candidate
	r.requests[key] = request
	return candidate, true, nil
}

func (r *escalationRepositoryFixture) GetCandidate(_ context.Context, tenant, id string) (EscalationCandidate, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, candidate := range r.candidates {
		if candidate.TenantID == tenant && candidate.ID == id { return candidate, nil }
	}
	return EscalationCandidate{}, ErrEscalationConflict
}
func (r *escalationRepositoryFixture) ListCandidates(_ context.Context, tenant string, filter EscalationQueueFilter, limit int) ([]EscalationCandidate, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]EscalationCandidate, 0)
	for _, c := range r.candidates {
		if c.TenantID != tenant || (filter.MarketID != "" && c.MarketID != filter.MarketID) ||
			(filter.Priority != "" && c.CasePriority != filter.Priority) ||
			(filter.Status != "" && c.Status != filter.Status) ||
			(filter.DueFrom != nil && c.SLADueAt.Before(*filter.DueFrom)) ||
			(filter.DueUntil != nil && c.SLADueAt.After(*filter.DueUntil)) {
			continue
		}
		out = append(out, c)
		if len(out) == limit { break }
	}
	return out, nil
}
func (r *escalationRepositoryFixture) ApproveCandidate(_ context.Context, approval EscalationApproval, original EscalationCandidate) (EscalationCandidate, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	candidate, ok := r.candidates[original.IdempotencyKey]
	if !ok || candidate.TenantID != approval.TenantID || candidate.ID != approval.CandidateID ||
		candidate.Status != "pending" || !candidate.CaseUpdatedAt.Equal(approval.ExpectedCaseUpdatedAt) {
		return EscalationCandidate{}, ErrEscalationConflict
	}
	if approval.Notify && (approval.Template == nil || !approval.Template.Approved) {
		return EscalationCandidate{}, ErrEscalationUnavailable
	}
	candidate.Status = "approved"
	r.candidates[original.IdempotencyKey] = candidate
	r.caseMutations++
	if approval.Notify { r.outboxIntents++ }
	r.approvals = append(r.approvals, approval)
	return candidate, nil
}
func (r *escalationRepositoryFixture) RejectCandidate(_ context.Context, tenant, id, actor, reason string, at time.Time) (EscalationCandidate, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for key, candidate := range r.candidates {
		if candidate.TenantID == tenant && candidate.ID == id && candidate.Status == "pending" {
			candidate.Status = "rejected"
			r.candidates[key] = candidate
			return candidate, nil
		}
	}
	return EscalationCandidate{}, ErrEscalationConflict
}

func escalationFixture(now time.Time) (SupportEscalationService, *escalationRepositoryFixture, Actor, EscalationPolicy) {
	repo := newEscalationRepositoryFixture()
	actor := Actor{SubjectID: "support-1", TenantID: "tenant-1", Role: RoleSupport}
	service := SupportEscalationService{
		Repository: repo,
		Authorizer: escalationAuthorizerFixture{grants: map[Action]bool{
			ActionSupportEscalationManage: true,
			ActionSupportEscalationApprove: true,
			ActionSupportCaseRead: true,
			ActionSupportEscalationRequest: true,
		}},
		Now: func() time.Time { return now },
	}
	policy := EscalationPolicy{
		ID: "policy-1", TenantID: actor.TenantID,
		EffectiveFrom: now.Add(-time.Hour),
		Steps: []EscalationStep{
			{Level: 1, OffsetFromDueSeconds: 3600, TargetSupportIdentityID: "support-2", TargetPriority: "high"},
			{Level: 2, OffsetFromDueSeconds: 0, TargetTeamID: "team-urgent", TargetPriority: "urgent"},
			{Level: 3, OffsetFromDueSeconds: -3600, TargetTeamID: "team-urgent"},
		},
	}
	return service, repo, actor, policy
}

func TestEscalationPolicyRequiresExplicitThresholdsAndTargets(t *testing.T) {
	now := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	service, _, actor, policy := escalationFixture(now)
	policy.Steps[0].TargetSupportIdentityID = ""
	if _, err := service.CreatePolicy(context.Background(), actor, policy); !errors.Is(err, ErrEscalationInvalid) {
		t.Fatalf("step without target accepted: %v", err)
	}
	policy.Steps[0].TargetSupportIdentityID = "support-2"
	policy.Steps[1].Level = policy.Steps[0].Level
	if _, err := service.CreatePolicy(context.Background(), actor, policy); !errors.Is(err, ErrEscalationInvalid) {
		t.Fatalf("duplicate escalation level accepted: %v", err)
	}
	policy.Steps[1].Level = 2
	created, err := service.CreatePolicy(context.Background(), actor, policy)
	if err != nil || created.Version != 1 || created.CreatedBy != actor.SubjectID {
		t.Fatalf("policy creation failed: %+v %v", created, err)
	}
}

func TestCandidateGenerationHonorsExactSLAThresholdAndIsIdempotent(t *testing.T) {
	now := time.Date(2026, 11, 30, 11, 0, 0, 0, time.UTC)
	service, repo, actor, policy := escalationFixture(now)
	policy.CreatedBy = actor.SubjectID
	policy.CreatedAt = now.Add(-time.Hour)
	policy.Version = 1
	repo.policies = []EscalationPolicy{policy}
	due := now.Add(time.Hour)
	repo.cases[policy.ID] = []EscalationCase{{
		ID: "case-1", TenantID: actor.TenantID, MarketID: "OM", Locale: "en",
		Priority: "normal", Status: "open", SLADueAt: due,
		UpdatedAt: now.Add(-30 * time.Minute),
	}}
	created, err := service.GenerateCandidates(context.Background(), 20)
	if err != nil || created != 1 {
		t.Fatalf("exact one-hour threshold should create one candidate: %d %v", created, err)
	}
	if repo.caseMutations != 0 || repo.outboxIntents != 0 {
		t.Fatalf("candidate generation caused a consequential effect: mutations=%d outbox=%d", repo.caseMutations, repo.outboxIntents)
	}
	created, err = service.GenerateCandidates(context.Background(), 20)
	if err != nil || created != 0 {
		t.Fatalf("duplicate scheduler run created another candidate: %d %v", created, err)
	}
	service.Now = func() time.Time { return due }
	created, err = service.GenerateCandidates(context.Background(), 20)
	if err != nil || created != 1 {
		t.Fatalf("due-time boundary did not create exactly one new level: %d %v", created, err)
	}
	service.Now = func() time.Time { return due.Add(time.Hour) }
	created, err = service.GenerateCandidates(context.Background(), 20)
	if err != nil || created != 1 {
		t.Fatalf("breach boundary did not create exactly one new level: %d %v", created, err)
	}
	if len(repo.candidates) != 3 {
		t.Fatalf("expected three distinct threshold candidates, got %d", len(repo.candidates))
	}
}

func TestCandidateGenerationSkipsClosedCasesAndInactivePolicies(t *testing.T) {
	now := time.Date(2026, 11, 30, 11, 0, 0, 0, time.UTC)
	service, repo, actor, policy := escalationFixture(now)
	policy.Version = 1
	repo.policies = []EscalationPolicy{policy}
	repo.cases[policy.ID] = []EscalationCase{
		{ID: "closed", TenantID: actor.TenantID, Status: "closed", SLADueAt: now.Add(-time.Hour), UpdatedAt: now},
		{ID: "wrong-tenant", TenantID: "other", Status: "open", SLADueAt: now.Add(-time.Hour), UpdatedAt: now},
	}
	created, err := service.GenerateCandidates(context.Background(), 10)
	if err != nil || created != 0 || len(repo.candidates) != 0 {
		t.Fatalf("closed/cross-tenant cases generated candidates: %d %v", created, err)
	}
}

func TestEscalationQueueRequiresReadGrantAndAppliesBounds(t *testing.T) {
	now := time.Date(2026, 11, 30, 11, 0, 0, 0, time.UTC)
	service, repo, actor, policy := escalationFixture(now)
	policy.Version = 1
	repo.policies = []EscalationPolicy{policy}
	repo.cases[policy.ID] = []EscalationCase{{
		ID: "case-1", TenantID: actor.TenantID, MarketID: "OM", Locale: "en",
		Priority: "high", Status: "open", SLADueAt: now, UpdatedAt: now,
	}}
	if _, err := service.GenerateCandidates(context.Background(), 10); err != nil { t.Fatal(err) }
	dueFrom, dueUntil := now.Add(-time.Minute), now.Add(time.Minute)
	rows, err := service.ListQueue(context.Background(), actor, EscalationQueueFilter{MarketID: "OM", Priority: "high", Status: "pending", DueFrom: &dueFrom, DueUntil: &dueUntil}, 20)
	if err != nil || len(rows) != 2 {
		t.Fatalf("bounded tenant queue: %d %v", len(rows), err)
	}
	service.Authorizer = escalationAuthorizerFixture{grants: map[Action]bool{}}
	if _, err := service.ListQueue(context.Background(), actor, EscalationQueueFilter{}, 20); !errors.Is(err, ErrForbidden) {
		t.Fatalf("queue read without explicit grant: %v", err)
	}
}

func TestApprovalRequiresApprovedMatchingTemplateForNotification(t *testing.T) {
	now := time.Date(2026, 11, 30, 11, 0, 0, 0, time.UTC)
	service, repo, actor, policy := escalationFixture(now)
	policy.Version = 1
	repo.policies = []EscalationPolicy{policy}
	repo.cases[policy.ID] = []EscalationCase{{
		ID: "case-1", TenantID: actor.TenantID, MarketID: "OM", Locale: "en",
		Priority: "normal", Status: "open", SLADueAt: now, UpdatedAt: now,
	}}
	if _, err := service.GenerateCandidates(context.Background(), 10); err != nil { t.Fatal(err) }
	var candidate EscalationCandidate
	for _, c := range repo.candidates { candidate = c; break }
	if _, err := service.Approve(context.Background(), actor, candidate.ID, "reviewed", true, "template-1"); !errors.Is(err, ErrEscalationUnavailable) {
		t.Fatalf("notification without approved-template resolver accepted: %v", err)
	}
	service.Templates = escalationTemplateFixture{template: NotificationTemplateRef{
		ID: "template-1", Revision: 3, TenantID: actor.TenantID, MarketID: "OM", Locale: "en", Approved: true,
	}}
	approved, err := service.Approve(context.Background(), actor, candidate.ID, "operator approved escalation", true, "template-1")
	if err != nil || approved.Status != "approved" || repo.caseMutations != 1 || repo.outboxIntents != 1 {
		t.Fatalf("approved escalation did not atomically create intent: %+v mutations=%d outbox=%d err=%v",
			approved, repo.caseMutations, repo.outboxIntents, err)
	}
	if len(repo.approvals) != 1 || repo.approvals[0].Template == nil || repo.approvals[0].Template.Revision != 3 {
		t.Fatalf("approved template provenance missing: %+v", repo.approvals)
	}
}

func TestApprovalWithoutNotificationDoesNotCreateOutboxIntent(t *testing.T) {
	now := time.Date(2026, 11, 30, 11, 0, 0, 0, time.UTC)
	service, repo, actor, policy := escalationFixture(now)
	policy.Version = 1
	repo.policies = []EscalationPolicy{policy}
	repo.cases[policy.ID] = []EscalationCase{{
		ID: "case-1", TenantID: actor.TenantID, MarketID: "OM", Locale: "en",
		Priority: "normal", Status: "open", SLADueAt: now, UpdatedAt: now,
	}}
	if _, err := service.GenerateCandidates(context.Background(), 10); err != nil { t.Fatal(err) }
	var candidate EscalationCandidate
	for _, c := range repo.candidates { candidate = c; break }
	approved, err := service.Approve(context.Background(), actor, candidate.ID, "operator approved without customer contact", false, "")
	if err != nil || approved.Status != "approved" || repo.caseMutations != 1 || repo.outboxIntents != 0 {
		t.Fatalf("no-notification approval: %+v mutations=%d outbox=%d err=%v",
			approved, repo.caseMutations, repo.outboxIntents, err)
	}
}

func TestConcurrentApprovalsAllowOnlyOneConsequentialTransition(t *testing.T) {
	now := time.Date(2026, 11, 30, 11, 0, 0, 0, time.UTC)
	service, repo, actor, policy := escalationFixture(now)
	policy.Version = 1
	repo.policies = []EscalationPolicy{policy}
	repo.cases[policy.ID] = []EscalationCase{{
		ID: "case-1", TenantID: actor.TenantID, MarketID: "OM", Locale: "en",
		Priority: "normal", Status: "open", SLADueAt: now, UpdatedAt: now,
	}}
	if _, err := service.GenerateCandidates(context.Background(), 10); err != nil { t.Fatal(err) }
	var candidate EscalationCandidate
	for _, c := range repo.candidates { candidate = c; break }
	start := make(chan struct{})
	errs := make(chan error, 2)
	for i := 0; i < 2; i++ {
		go func() {
			<-start
			_, err := service.Approve(context.Background(), actor, candidate.ID, "concurrent approval", false, "")
			errs <- err
		}()
	}
	close(start)
	var successes, conflicts int
	for i := 0; i < 2; i++ {
		switch err := <-errs; {
		case err == nil: successes++
		case errors.Is(err, ErrEscalationConflict): conflicts++
		default: t.Fatalf("unexpected approval result: %v", err)
		}
	}
	if successes != 1 || conflicts != 1 || repo.caseMutations != 1 {
		t.Fatalf("expected exactly one approval and case mutation: successes=%d conflicts=%d mutations=%d",
			successes, conflicts, repo.caseMutations)
	}
}

func TestEscalationRejectRequiresApprovalGrantAndReason(t *testing.T) {
	now := time.Date(2026, 11, 30, 11, 0, 0, 0, time.UTC)
	service, repo, actor, policy := escalationFixture(now)
	policy.Version = 1
	repo.policies = []EscalationPolicy{policy}
	repo.cases[policy.ID] = []EscalationCase{{
		ID: "case-1", TenantID: actor.TenantID, MarketID: "OM", Locale: "en",
		Priority: "normal", Status: "open", SLADueAt: now, UpdatedAt: now,
	}}
	if _, err := service.GenerateCandidates(context.Background(), 10); err != nil { t.Fatal(err) }
	var candidate EscalationCandidate
	for _, c := range repo.candidates { candidate = c; break }
	if _, err := service.Reject(context.Background(), actor, candidate.ID, " "); !errors.Is(err, ErrEscalationInvalid) {
		t.Fatalf("empty rejection reason accepted: %v", err)
	}
	rejected, err := service.Reject(context.Background(), actor, candidate.ID, "not actionable")
	if err != nil || rejected.Status != "rejected" {
		t.Fatalf("candidate rejection failed: %+v %v", rejected, err)
	}
}

func TestOperatorEscalationRequestIsIdempotentAndNonConsequential(t *testing.T) {
	now := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	service, repo, actor, policy := escalationFixture(now)
	policy.Version = 1
	repo.policies = []EscalationPolicy{policy}
	repo.cases[policy.ID] = []EscalationCase{{
		ID: "case-1", TenantID: actor.TenantID, MarketID: "OM", Locale: "en",
		Priority: "normal", Status: "open", SLADueAt: now.Add(time.Hour), UpdatedAt: now,
	}}
	candidate, created, err := service.RequestCandidate(context.Background(), actor, "case-1", policy.ID, 2, "operator requested urgent review", "request-001")
	if err != nil || !created || candidate.Status != "pending" || candidate.RequestReason != "operator requested urgent review" {
		t.Fatalf("operator request did not create an auditable pending candidate: %+v created=%v err=%v", candidate, created, err)
	}
	replay, created, err := service.RequestCandidate(context.Background(), actor, "case-1", policy.ID, 2, "operator requested urgent review", "request-001")
	if err != nil || created || replay.ID != candidate.ID {
		t.Fatalf("same-key replay must return the original candidate: %+v created=%v err=%v", replay, created, err)
	}
	if _, _, err = service.RequestCandidate(context.Background(), actor, "case-1", policy.ID, 2, "different reason", "request-001"); !errors.Is(err, ErrEscalationConflict) {
		t.Fatalf("same-key changed payload must conflict: %v", err)
	}
	if repo.caseMutations != 0 || repo.outboxIntents != 0 || len(repo.candidates) != 1 {
		t.Fatalf("request creation caused a consequence or duplicate: mutations=%d outbox=%d candidates=%d", repo.caseMutations, repo.outboxIntents, len(repo.candidates))
	}
}

func TestOperatorEscalationRequestRequiresDedicatedGrantAndValidIdempotencyKey(t *testing.T) {
	now := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	service, repo, actor, policy := escalationFixture(now)
	policy.Version = 1
	repo.policies = []EscalationPolicy{policy}
	repo.cases[policy.ID] = []EscalationCase{{
		ID: "case-1", TenantID: actor.TenantID, MarketID: "OM", Locale: "en",
		Priority: "normal", Status: "open", SLADueAt: now, UpdatedAt: now,
	}}
	service.Authorizer = escalationAuthorizerFixture{grants: map[Action]bool{ActionSupportCaseRead: true}}
	if _, _, err := service.RequestCandidate(context.Background(), actor, "case-1", policy.ID, 1, "request", "request-002"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("case-read grant must not imply request authority: %v", err)
	}
	service.Authorizer = escalationAuthorizerFixture{grants: map[Action]bool{ActionSupportEscalationRequest: true}}
	if _, _, err := service.RequestCandidate(context.Background(), actor, "case-1", policy.ID, 1, "request", "bad key"); !errors.Is(err, ErrEscalationInvalid) {
		t.Fatalf("whitespace idempotency key must be rejected: %v", err)
	}
}
