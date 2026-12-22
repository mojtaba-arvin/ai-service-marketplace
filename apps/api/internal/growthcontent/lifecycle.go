package growthcontent

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

var (
	ErrUnauthorized = errors.New("growth content action is not authorized")
	ErrConflict = errors.New("growth content lifecycle conflict")
	ErrIneligible = errors.New("growth content is not currently eligible")
)

type Action string
const (
	ActionAuthor Action = "growth:content:author"
	ActionReview Action = "growth:content:review"
	ActionPublish Action = "growth:content:publish"
)

type Actor struct {
	TenantID string
	IdentityID string
}

type AIProvenance struct {
	Origin string `json:"origin"`
	Provider string `json:"provider,omitempty"`
	Model string `json:"model,omitempty"`
	PromptVersion string `json:"prompt_version,omitempty"`
	GeneratedAt time.Time `json:"generated_at,omitempty"`
	SourceReferences []string `json:"source_references,omitempty"`
}

type Version struct {
	ID string `json:"id"`
	TenantID string `json:"tenant_id"`
	Page Page `json:"page"`
	AuthorIdentityID string `json:"author_identity_id"`
	ReviewerIdentityID string `json:"reviewer_identity_id,omitempty"`
	PublisherIdentityID string `json:"publisher_identity_id,omitempty"`
	ApprovalReference string `json:"approval_reference,omitempty"`
	AIProvenance AIProvenance `json:"ai_provenance"`
	CreatedAt time.Time `json:"created_at"`
	SubmittedAt time.Time `json:"submitted_at,omitempty"`
	ApprovedAt time.Time `json:"approved_at,omitempty"`
	PublishedAt time.Time `json:"published_at,omitempty"`
}

type TransitionCommand struct {
	TenantID string
	VersionID string
	ExpectedStatus Status
	NextStatus Status
	ActorIdentityID string
	RequiredGrant Action
	Reason string
	At time.Time
	ScheduledFor time.Time
	ReviewerIdentityID string
	PublisherIdentityID string
	ApprovalReference string
}

type Repository interface {
	// CreateDraft must allocate the next version atomically and insert immutable
	// content plus its first lifecycle event in one transaction.
	CreateDraft(context.Context, Version) (Version, error)
	GetVersion(context.Context, string, string) (Version, error)
	// Transition must compare the expected status under row lock, update only
	// lifecycle metadata (never content), and append the event in one transaction.
	Transition(context.Context, TransitionCommand) (Version, error)
	// ListDueScheduled returns a bounded tenant-safe set of due scheduled versions.
	ListDueScheduled(context.Context, time.Time, int) ([]Version, error)
}

type GrantChecker interface {
	HasGrant(context.Context, string, string, Action) (bool, error)
}

type EligibilityResolver interface {
	Eligible(context.Context, Page) (bool, error)
}

type Service struct {
	Repository Repository
	Grants GrantChecker
	Eligibility EligibilityResolver
	Now func() time.Time
}

func (s Service) now() time.Time {
	if s.Now != nil { return s.Now().UTC() }
	return time.Now().UTC()
}

func (s Service) authorize(ctx context.Context, actor Actor, action Action) error {
	if s.Grants == nil || strings.TrimSpace(actor.TenantID) == "" || strings.TrimSpace(actor.IdentityID) == "" {
		return ErrUnauthorized
	}
	allowed, err := s.Grants.HasGrant(ctx, actor.TenantID, actor.IdentityID, action)
	if err != nil || !allowed { return ErrUnauthorized }
	return nil
}

func validActor(actor Actor) bool {
	return strings.TrimSpace(actor.TenantID) != "" && strings.TrimSpace(actor.IdentityID) != ""
}

func (s Service) CreateDraft(ctx context.Context, actor Actor, page Page, provenance AIProvenance) (Version, error) {
	page.TenantID = actor.TenantID
	if page.Version==0 { page.Version=1 } // validation placeholder; repository allocates the authoritative version.
	if err := s.authorize(ctx, actor, ActionAuthor); err != nil { return Version{}, err }
	if s.Repository == nil { return Version{}, ErrInvalid }
	if err := Validate(page); err != nil { return Version{}, err }
	if provenance.Origin == "" { provenance.Origin = "human" }
	if provenance.SourceReferences == nil { provenance.SourceReferences = []string{} }
	if len(provenance.Provider)>120 || len(provenance.Model)>120 || len(provenance.PromptVersion)>120 || len(provenance.SourceReferences)>20 {
		return Version{}, fmt.Errorf("%w: provenance exceeds bounds",ErrInvalid)
	}
	for _,reference:=range provenance.SourceReferences { if strings.TrimSpace(reference)=="" || len(reference)>500 { return Version{},fmt.Errorf("%w: invalid source reference",ErrInvalid) } }
	if provenance.Origin == "human" && (provenance.Provider!="" || provenance.Model!="" || provenance.PromptVersion!="" || !provenance.GeneratedAt.IsZero()) {
		return Version{},fmt.Errorf("%w: human drafts cannot carry AI generation fields",ErrInvalid)
	}
	if provenance.Origin == "ai" && (strings.TrimSpace(provenance.Provider) == "" ||
		strings.TrimSpace(provenance.Model) == "" || strings.TrimSpace(provenance.PromptVersion) == "" ||
		provenance.GeneratedAt.IsZero() || provenance.GeneratedAt.After(s.now().Add(time.Minute))) {
		return Version{}, fmt.Errorf("%w: AI draft provenance is incomplete", ErrInvalid)
	}
	if provenance.Origin != "" && provenance.Origin != "human" && provenance.Origin != "ai" {
		return Version{}, fmt.Errorf("%w: unknown content origin", ErrInvalid)
	}
	page.Status = StatusDraft
	page.PublishedAt = time.Time{}
	page.ScheduledFor = time.Time{}
	return s.Repository.CreateDraft(ctx, Version{
		TenantID: actor.TenantID, Page: page, AuthorIdentityID: actor.IdentityID,
		AIProvenance: provenance, CreatedAt: s.now(),
	})
}

func (s Service) Submit(ctx context.Context, actor Actor, versionID string) (Version, error) {
	if err := s.authorize(ctx, actor, ActionAuthor); err != nil { return Version{}, err }
	current, err := s.get(ctx, actor, versionID)
	if err != nil { return Version{}, err }
	if current.AuthorIdentityID != actor.IdentityID || current.Page.Status != StatusDraft {
		return Version{}, ErrConflict
	}
	return s.Repository.Transition(ctx, TransitionCommand{
		TenantID: actor.TenantID, VersionID: versionID, ExpectedStatus: StatusDraft,
		NextStatus: StatusSubmitted, ActorIdentityID: actor.IdentityID, RequiredGrant:ActionAuthor, Reason: "author_submitted",
		At: s.now(),
	})
}

func (s Service) Review(ctx context.Context, actor Actor, versionID string, approve bool, reason, approvalReference string) (Version, error) {
	if err := s.authorize(ctx, actor, ActionReview); err != nil { return Version{}, err }
	current, err := s.get(ctx, actor, versionID)
	if err != nil { return Version{}, err }
	if current.Page.Status != StatusSubmitted || current.AuthorIdentityID == actor.IdentityID {
		return Version{}, ErrConflict
	}
	reason = strings.TrimSpace(reason)
	if reason == "" || len(reason) > 500 { return Version{}, ErrInvalid }
	next := StatusRejected
	if approve {
		next = StatusApproved
		if strings.TrimSpace(approvalReference) == "" || len(approvalReference) > 200 { return Version{}, ErrInvalid }
	}
	return s.Repository.Transition(ctx, TransitionCommand{
		TenantID: actor.TenantID, VersionID: versionID, ExpectedStatus: StatusSubmitted,
		NextStatus: next, ActorIdentityID: actor.IdentityID, ReviewerIdentityID: actor.IdentityID,
		Reason: reason, ApprovalReference: approvalReference, At: s.now(), RequiredGrant:ActionReview,
	})
}

func (s Service) Publish(ctx context.Context, actor Actor, versionID string, scheduleFor time.Time, reason string) (Version, error) {
	if err := s.authorize(ctx, actor, ActionPublish); err != nil { return Version{}, err }
	current, err := s.get(ctx, actor, versionID)
	if err != nil { return Version{}, err }
	if current.Page.Status != StatusApproved || current.AuthorIdentityID == actor.IdentityID {
		return Version{}, ErrConflict
	}
	reason = strings.TrimSpace(reason)
	if reason == "" || len(reason) > 500 { return Version{}, ErrInvalid }
	if s.Eligibility == nil { return Version{}, ErrIneligible }
	eligible, err := s.Eligibility.Eligible(ctx, current.Page)
	if err != nil || !eligible { return Version{}, ErrIneligible }
	next := StatusPublished
	at := s.now()
	if !scheduleFor.IsZero() {
		if !scheduleFor.After(at) { return Version{}, ErrInvalid }
		next = StatusScheduled
	}
	return s.Repository.Transition(ctx, TransitionCommand{
		TenantID: actor.TenantID, VersionID: versionID, ExpectedStatus: StatusApproved,
		NextStatus: next, ActorIdentityID: actor.IdentityID, PublisherIdentityID: actor.IdentityID,
		Reason: reason, ScheduledFor: scheduleFor.UTC(), At: at, RequiredGrant:ActionPublish,
	})
}

func (s Service) Unpublish(ctx context.Context, actor Actor, versionID, reason string) (Version, error) {
	if err := s.authorize(ctx, actor, ActionPublish); err != nil { return Version{}, err }
	current, err := s.get(ctx, actor, versionID)
	if err != nil { return Version{}, err }
	if current.Page.Status != StatusPublished { return Version{}, ErrConflict }
	reason = strings.TrimSpace(reason)
	if reason == "" || len(reason) > 500 { return Version{}, ErrInvalid }
	return s.Repository.Transition(ctx, TransitionCommand{
		TenantID: actor.TenantID, VersionID: versionID, ExpectedStatus: StatusPublished,
		NextStatus: StatusUnpublished, ActorIdentityID: actor.IdentityID,
		PublisherIdentityID: actor.IdentityID, Reason: reason, At: s.now(), RequiredGrant:ActionPublish,
	})
}


// Retire permanently removes an editorial version from future publication while
// preserving its immutable body, provenance and lifecycle history.
func (s Service) Retire(ctx context.Context, actor Actor, versionID, reason string) (Version,error) {
	if err:=s.authorize(ctx,actor,ActionPublish);err!=nil{return Version{},err}
	current,err:=s.get(ctx,actor,versionID);if err!=nil{return Version{},err}
	if current.AuthorIdentityID==actor.IdentityID{return Version{},ErrConflict}
	if current.Page.Status!=StatusPublished&&current.Page.Status!=StatusUnpublished{return Version{},ErrConflict}
	reason=strings.TrimSpace(reason);if reason==""||len(reason)>500{return Version{},ErrInvalid}
	return s.Repository.Transition(ctx,TransitionCommand{
		TenantID:actor.TenantID,VersionID:versionID,ExpectedStatus:current.Page.Status,
		NextStatus:StatusRetired,ActorIdentityID:actor.IdentityID,RequiredGrant:ActionPublish,
		Reason:reason,At:s.now(),
	})
}

// ActivateDue rechecks current market/locale/service/region eligibility at the
// activation boundary. The original publisher remains the accountable actor;
// the scheduler is recorded as the transition actor.
func (s Service) ActivateDue(ctx context.Context, limit int) (int, error) {
	if limit < 1 || limit > 500 || s.Repository == nil || s.Eligibility == nil {
		return 0, ErrInvalid
	}
	now := s.now()
	rows, err := s.Repository.ListDueScheduled(ctx, now, limit)
	if err != nil { return 0, err }
	activated := 0
	for _, row := range rows {
		if row.Page.Status != StatusScheduled || row.PublisherIdentityID == "" || row.Page.ScheduledFor.After(now) {
			continue
		}
		eligible, checkErr := s.Eligibility.Eligible(ctx, row.Page)
		next := StatusPublished
		reason := "scheduled_publication_activated"
		if checkErr != nil || !eligible {
			next = StatusCancelled
			reason = "scheduled_publication_cancelled_ineligible"
		}
		transitioned, transitionErr := s.Repository.Transition(ctx, TransitionCommand{
			TenantID: row.TenantID, VersionID: row.ID, ExpectedStatus: StatusScheduled,
			NextStatus: next, ActorIdentityID: "system:growth-scheduler",
			PublisherIdentityID: row.PublisherIdentityID, Reason: reason, At: now,
		})
		if errors.Is(transitionErr,ErrConflict) { continue }
		if transitionErr != nil { return activated, transitionErr }
		if transitioned.Page.Status == StatusPublished { activated++ }
	}
	return activated, nil
}

func (s Service) get(ctx context.Context, actor Actor, versionID string) (Version, error) {
	if !validActor(actor) || strings.TrimSpace(versionID) == "" || s.Repository == nil {
		return Version{}, ErrInvalid
	}
	return s.Repository.GetVersion(ctx, actor.TenantID, versionID)
}
