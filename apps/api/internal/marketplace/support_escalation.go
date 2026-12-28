package marketplace

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
)

var (
	ErrEscalationInvalid = errors.New("invalid support escalation input")
	ErrEscalationConflict = errors.New("support escalation state conflict")
	ErrEscalationUnavailable = errors.New("support escalation dependency unavailable")
)

const (
	ActionSupportEscalationManage  Action = "support:escalation:manage"
	ActionSupportEscalationApprove Action = "support:escalation:approve"
	ActionSupportEscalationRequest Action = "support:escalation:request"
)

type EscalationStep struct {
	Level int `json:"level"`
	OffsetFromDueSeconds int64 `json:"offset_from_due_seconds"`
	TargetTeamID string `json:"target_team_id,omitempty"`
	TargetSupportIdentityID string `json:"target_support_identity_id,omitempty"`
	TargetPriority string `json:"target_priority,omitempty"`
}

type EscalationPolicy struct {
	ID string `json:"id"`
	TenantID string `json:"tenant_id"`
	Version int `json:"version"`
	EffectiveFrom time.Time `json:"effective_from"`
	EffectiveUntil *time.Time `json:"effective_until,omitempty"`
	Steps []EscalationStep `json:"steps"`
	CreatedBy string `json:"created_by"`
	CreatedAt time.Time `json:"created_at"`
}

type EscalationCase struct {
	ID             string
	TenantID       string
	MarketID       string
	Locale         string
	Priority       string
	Status         string
	AssignedSupportIdentityID string
	SLADueAt       time.Time
	UpdatedAt      time.Time
}

type EscalationCandidate struct {
	ID string `json:"id"`
	IdempotencyKey string `json:"idempotency_key"`
	RequestReason string `json:"request_reason,omitempty"`
	TenantID string `json:"tenant_id"`
	CaseID string `json:"case_id"`
	MarketID string `json:"market_code"`
	Locale string `json:"locale"`
	PolicyID string `json:"policy_id"`
	PolicyVersion int `json:"policy_version"`
	Level int `json:"level"`
	OffsetFromDueSeconds int64 `json:"offset_from_due_seconds"`
	TriggerAt time.Time `json:"trigger_at"`
	SLADueAt time.Time `json:"sla_due_at"`
	ObservedAt time.Time `json:"observed_at"`
	CaseUpdatedAt time.Time `json:"case_updated_at"`
	CaseStatus string `json:"case_status"`
	CasePriority string `json:"case_priority"`
	CurrentAssigneeID string `json:"current_assignee_id,omitempty"`
	TargetTeamID string `json:"target_team_id,omitempty"`
	TargetSupportIdentityID string `json:"target_support_identity_id,omitempty"`
	ResolvedSupportIdentityID string `json:"resolved_support_identity_id,omitempty"`
	ResolvedTeamVersion int64 `json:"resolved_team_version,omitempty"`
	TeamResolutionSnapshot json.RawMessage `json:"team_resolution_snapshot,omitempty"`
	TargetPriority string `json:"target_priority,omitempty"`
	Status string `json:"status"`
}

type EscalationQueueFilter struct {
	MarketID string
	DueFrom  *time.Time
	DueUntil *time.Time
	Priority string
	Status   string
}

type NotificationTemplateRef struct {
	ID       string
	Revision int
	TenantID string
	MarketID string
	Locale   string
	Approved bool
}

type EscalationRequest struct {
	TenantID string
	ActorID string
	CaseID string
	PolicyID string
	Level int
	Reason string
	IdempotencyKey string
	At time.Time
}

type EscalationApproval struct {
	TenantID             string
	CandidateID          string
	ExpectedCaseUpdatedAt time.Time
	ActorID              string
	Reason               string
	Notify               bool
	Template             *NotificationTemplateRef
	At                   time.Time
}

type EscalationRepository interface {
	// CreatePolicy allocates the next immutable policy version and appends its
	// audit event in the same transaction. The caller never chooses a version.
	CreatePolicy(context.Context, EscalationPolicy) (EscalationPolicy, error)
	ListEffectivePolicies(context.Context, time.Time, int) ([]EscalationPolicy, error)
	// ListEligibleCases returns tenant-scoped open cases and authoritative
	// market/locale attribution for one policy. SLA timestamps come from rows.
	ListEligibleCases(context.Context, EscalationPolicy, time.Time, int) ([]EscalationCase, error)
	// CreateCandidate is unique on its idempotency key and never mutates a case.
	CreateCandidate(context.Context, EscalationCandidate) (EscalationCandidate, bool, error)
	RequestCandidate(context.Context, EscalationRequest) (EscalationCandidate, bool, error)
	GetCandidate(context.Context, string, string) (EscalationCandidate, error)
	ListCandidates(context.Context, string, EscalationQueueFilter, int) ([]EscalationCandidate, error)
	// ApproveCandidate locks the candidate and case, revalidates the captured
	// case version and same-tenant active target, then atomically applies only
	// the approved changes, appends immutable audit and (if requested) an
	// outbox notification intent. A duplicate approval cannot repeat effects.
	ApproveCandidate(context.Context, EscalationApproval, EscalationCandidate) (EscalationCandidate, error)
	RejectCandidate(context.Context, string, string, string, string, time.Time) (EscalationCandidate, error)
}

type SupportEscalationAuthorizer interface {
	// Authorize must verify active same-tenant support-agent membership and
	// the exact action grant in the same transaction as consequential writes.
	Authorize(context.Context, Actor, Action) error
}

type ApprovedTemplateResolver interface {
	ResolveApproved(context.Context, string, string, string, string) (NotificationTemplateRef, error)
}

type SupportEscalationService struct {
	Repository EscalationRepository
	Authorizer SupportEscalationAuthorizer
	Templates  ApprovedTemplateResolver
	Now        func() time.Time
}

func (s SupportEscalationService) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

func validateEscalationPolicy(policy EscalationPolicy, allowUnversioned bool) error {
	if strings.TrimSpace(policy.ID) == "" || len(policy.ID) > 120 || strings.TrimSpace(policy.TenantID) == "" || len(policy.TenantID) > 120 ||
		policy.EffectiveFrom.IsZero() || len(policy.Steps) == 0 || len(policy.Steps) > 10 {
		return ErrEscalationInvalid
	}
	if (!allowUnversioned && policy.Version < 1) || (allowUnversioned && policy.Version != 0) {
		return ErrEscalationInvalid
	}
	if policy.EffectiveUntil != nil && !policy.EffectiveUntil.After(policy.EffectiveFrom) {
		return ErrEscalationInvalid
	}
	levels := make(map[int]struct{}, len(policy.Steps))
	for _, step := range policy.Steps {
		if step.Level < 1 || step.Level > 10 || step.OffsetFromDueSeconds < -31536000 ||
			step.OffsetFromDueSeconds > 31536000 ||
			(strings.TrimSpace(step.TargetTeamID) == "") == (strings.TrimSpace(step.TargetSupportIdentityID) == "") ||
			len(step.TargetTeamID) > 200 || len(step.TargetSupportIdentityID) > 200 ||
			(step.TargetPriority != "" && step.TargetPriority != "low" && step.TargetPriority != "normal" &&
				step.TargetPriority != "high" && step.TargetPriority != "urgent") {
			return ErrEscalationInvalid
		}
		if _, exists := levels[step.Level]; exists {
			return ErrEscalationInvalid
		}
		levels[step.Level] = struct{}{}
	}
	return nil
}

func (s SupportEscalationService) CreatePolicy(ctx context.Context, actor Actor, policy EscalationPolicy) (EscalationPolicy, error) {
	if s.Repository == nil || s.Authorizer == nil || actor.TenantID == "" || actor.SubjectID == "" {
		return EscalationPolicy{}, ErrEscalationUnavailable
	}
	if err := s.Authorizer.Authorize(ctx, actor, ActionSupportEscalationManage); err != nil {
		return EscalationPolicy{}, err
	}
	if policy.ID == "" {
		id, err := newID()
		if err != nil {
			return EscalationPolicy{}, err
		}
		policy.ID = id
	}
	policy.TenantID = actor.TenantID
	policy.Version = 0
	policy.CreatedBy = actor.SubjectID
	policy.CreatedAt = s.now()
	if err := validateEscalationPolicy(policy, true); err != nil {
		return EscalationPolicy{}, err
	}
	return s.Repository.CreatePolicy(ctx, policy)
}

// RequestCandidate creates an operator-raised, non-consequential pending candidate.
// The repository rechecks the exact request grant and appends the candidate/audit atomically.
func (s SupportEscalationService) RequestCandidate(ctx context.Context, actor Actor, caseID, policyID string, level int, reason, idempotencyKey string) (EscalationCandidate, bool, error) {
	if s.Repository == nil || s.Authorizer == nil {
		return EscalationCandidate{}, false, ErrEscalationUnavailable
	}
	if actor.Role != RoleSupport || actor.TenantID == "" || actor.SubjectID == "" {
		return EscalationCandidate{}, false, ErrForbidden
	}
	caseID = strings.TrimSpace(caseID)
	policyID = strings.TrimSpace(policyID)
	reason = strings.TrimSpace(reason)
	if caseID == "" || len(caseID) > 200 || policyID == "" || len(policyID) > 120 ||
		level < 1 || level > 10 || reason == "" || len(reason) > 500 ||
		!validEscalationRequestIdempotencyKey(idempotencyKey) {
		return EscalationCandidate{}, false, ErrEscalationInvalid
	}
	if err := s.Authorizer.Authorize(ctx, actor, ActionSupportEscalationRequest); err != nil {
		return EscalationCandidate{}, false, err
	}
	return s.Repository.RequestCandidate(ctx, EscalationRequest{
		TenantID: actor.TenantID, ActorID: actor.SubjectID, CaseID: caseID,
		PolicyID: policyID, Level: level, Reason: reason,
		IdempotencyKey: idempotencyKey, At: s.now(),
	})
}

func validEscalationRequestIdempotencyKey(key string) bool {
	if len(key) < 1 || len(key) > 200 || strings.TrimSpace(key) != key {
		return false
	}
	for _, r := range key {
		if r < 0x21 || r > 0x7e {
			return false
		}
	}
	return true
}

// GenerateCandidates is safe to run repeatedly. It derives due times only
// from persisted support cases and configured policy offsets. It creates
// review candidates but never mutates cases, changes priority or sends mail.
func (s SupportEscalationService) GenerateCandidates(ctx context.Context, limit int) (int, error) {
	if s.Repository == nil || limit < 1 || limit > 500 {
		return 0, ErrEscalationInvalid
	}
	now := s.now()
	policies, err := s.Repository.ListEffectivePolicies(ctx, now, limit)
	if err != nil {
		return 0, err
	}
	created := 0
	casesProcessed := 0
	for _, policy := range policies {
		if casesProcessed >= limit { break }
		if validateEscalationPolicy(policy, false) != nil || policy.EffectiveFrom.After(now) ||
			(policy.EffectiveUntil != nil && !now.Before(*policy.EffectiveUntil)) {
			continue
		}
		remaining := limit - casesProcessed
		cases, listErr := s.Repository.ListEligibleCases(ctx, policy, now, remaining)
		if listErr != nil {
			return created, listErr
		}
		for _, supportCase := range cases {
			if casesProcessed >= limit { break }
			casesProcessed++
			if supportCase.TenantID != policy.TenantID || supportCase.ID == "" ||
				supportCase.SLADueAt.IsZero() || supportCase.UpdatedAt.IsZero() ||
				supportCase.Status == "resolved" || supportCase.Status == "closed" {
				continue
			}
			for _, step := range policy.Steps {
				triggerAt := supportCase.SLADueAt.Add(-time.Duration(step.OffsetFromDueSeconds) * time.Second).UTC()
				if now.Before(triggerAt) {
					continue
				}
				candidate := EscalationCandidate{
					IdempotencyKey: escalationCandidateKey(policy, supportCase, step),
					TenantID: policy.TenantID, CaseID: supportCase.ID,
					MarketID: supportCase.MarketID, Locale: supportCase.Locale,
					PolicyID: policy.ID, PolicyVersion: policy.Version,
					Level: step.Level, OffsetFromDueSeconds: step.OffsetFromDueSeconds,
					TriggerAt: triggerAt, SLADueAt: supportCase.SLADueAt, ObservedAt: now,
					CaseUpdatedAt: supportCase.UpdatedAt, CaseStatus: supportCase.Status,
					CasePriority: supportCase.Priority,
					CurrentAssigneeID: supportCase.AssignedSupportIdentityID,
					TargetTeamID: step.TargetTeamID,
					TargetSupportIdentityID: step.TargetSupportIdentityID,
					TargetPriority: step.TargetPriority, Status: "pending",
				}
				_, wasCreated, createErr := s.Repository.CreateCandidate(ctx, candidate)
				if createErr != nil {
					return created, createErr
				}
				if wasCreated {
					created++
				}
			}
		}
	}
	return created, nil
}

func escalationOperatorRequestKey(request EscalationRequest) string {
	payload := fmt.Sprintf("operator-escalation-request\\x00%s\\x00%s\\x00%s", request.TenantID, request.ActorID, request.IdempotencyKey)
	sum := sha256.Sum256([]byte(payload))
	return hex.EncodeToString(sum[:])
}

func escalationCandidateKey(policy EscalationPolicy, supportCase EscalationCase, step EscalationStep) string {
	payload := fmt.Sprintf("%s\x00%s\x00%d\x00%s\x00%d",
		policy.TenantID, supportCase.ID, policy.Version, policy.ID, step.Level)
	sum := sha256.Sum256([]byte(payload))
	return hex.EncodeToString(sum[:])
}

func (s SupportEscalationService) ListQueue(ctx context.Context, actor Actor, filter EscalationQueueFilter, limit int) ([]EscalationCandidate, error) {
	if s.Repository == nil || s.Authorizer == nil || limit < 1 || limit > 200 ||
		(filter.Priority != "" && filter.Priority != "low" && filter.Priority != "normal" &&
			filter.Priority != "high" && filter.Priority != "urgent") ||
		(filter.Status != "" && filter.Status != "pending" && filter.Status != "approved" &&
			filter.Status != "rejected" && filter.Status != "stale") ||
		(filter.DueFrom != nil && filter.DueFrom.IsZero()) || (filter.DueUntil != nil && filter.DueUntil.IsZero()) ||
		(filter.DueFrom != nil && filter.DueUntil != nil && filter.DueUntil.Before(*filter.DueFrom)) {
		return nil, ErrEscalationInvalid
	}
	if err := s.Authorizer.Authorize(ctx, actor, ActionSupportCaseRead); err != nil {
		return nil, err
	}
	if filter.MarketID != "" && strings.TrimSpace(filter.MarketID) != filter.MarketID {
		return nil, ErrEscalationInvalid
	}
	return s.Repository.ListCandidates(ctx, actor.TenantID, filter, limit)
}

func (s SupportEscalationService) Approve(ctx context.Context, actor Actor, candidateID, reason string, notify bool, templateID string) (EscalationCandidate, error) {
	if s.Repository == nil || s.Authorizer == nil || strings.TrimSpace(candidateID) == "" {
		return EscalationCandidate{}, ErrEscalationUnavailable
	}
	if err := s.Authorizer.Authorize(ctx, actor, ActionSupportEscalationApprove); err != nil {
		return EscalationCandidate{}, err
	}
	reason = strings.TrimSpace(reason)
	if reason == "" || len(reason) > 500 {
		return EscalationCandidate{}, ErrEscalationInvalid
	}
	candidate, err := s.Repository.GetCandidate(ctx, actor.TenantID, candidateID)
	if err != nil {
		return EscalationCandidate{}, err
	}
	if candidate.TenantID != actor.TenantID || candidate.ID != candidateID || candidate.Status != "pending" ||
		candidate.CaseUpdatedAt.IsZero() {
		return EscalationCandidate{}, ErrEscalationConflict
	}
	approval := EscalationApproval{
		TenantID: actor.TenantID, CandidateID: candidateID,
		ExpectedCaseUpdatedAt: candidate.CaseUpdatedAt,
		ActorID: actor.SubjectID, Reason: reason, Notify: notify, At: s.now(),
	}
	if notify {
		if s.Templates == nil || strings.TrimSpace(templateID) == "" {
			return EscalationCandidate{}, ErrEscalationUnavailable
		}
		template, templateErr := s.Templates.ResolveApproved(ctx, actor.TenantID, candidate.MarketID, candidate.Locale, templateID)
		if templateErr != nil {
			return EscalationCandidate{}, templateErr
		}
		if !template.Approved || template.ID != templateID || template.TenantID != actor.TenantID ||
			template.MarketID != candidate.MarketID || template.Locale != candidate.Locale || template.Revision < 1 {
			return EscalationCandidate{}, ErrEscalationUnavailable
		}
		approval.Template = &template
	} else if templateID != "" {
		return EscalationCandidate{}, ErrEscalationInvalid
	}
	return s.Repository.ApproveCandidate(ctx, approval, candidate)
}

func (s SupportEscalationService) Reject(ctx context.Context, actor Actor, candidateID, reason string) (EscalationCandidate, error) {
	if s.Repository == nil || s.Authorizer == nil || strings.TrimSpace(candidateID) == "" {
		return EscalationCandidate{}, ErrEscalationUnavailable
	}
	if err := s.Authorizer.Authorize(ctx, actor, ActionSupportEscalationApprove); err != nil {
		return EscalationCandidate{}, err
	}
	reason = strings.TrimSpace(reason)
	if reason == "" || len(reason) > 500 {
		return EscalationCandidate{}, ErrEscalationInvalid
	}
	return s.Repository.RejectCandidate(ctx, actor.TenantID, candidateID, actor.SubjectID, reason, s.now())
}
