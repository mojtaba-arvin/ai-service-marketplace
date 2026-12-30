package moderation

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"
)

const (
	CaseReported    = "reported"
	CaseUnderReview = "under_review"
	CaseActioned    = "actioned"
	CaseDismissed   = "dismissed"

	AppealPending  = "pending"
	AppealAssigned = "assigned"
	AppealUpheld   = "upheld"
	AppealReversed = "reversed"
	AppealSuperseded = "superseded"

	DispositionUnchanged = "unchanged"
	DispositionLimited   = "limited"
	DispositionHidden    = "hidden"

	AppealDecisionUphold  = "uphold"
	AppealDecisionReverse = "reverse"
)

var (
	ErrInvalidPolicy              = errors.New("invalid moderation policy")
	ErrInvalidSourceSnapshot      = errors.New("invalid moderation source snapshot")
	ErrInvalidTransition          = errors.New("invalid moderation state transition")
	ErrPolicyAppealsDisabled      = errors.New("appeals are disabled by the approved policy")
	ErrReasonCodeNotAllowed       = errors.New("reason code is not allowed by the approved policy")
	ErrActionCodeNotAllowed       = errors.New("action code is not allowed by the approved policy")
	ErrIndependentReviewerRequired = errors.New("appeal reviewer must be independent")
	ErrAppealNotAssigned           = errors.New("appeal is not assigned to this reviewer")
)

var policyIdentifier = regexp.MustCompile(`^[a-z][a-z0-9_.-]{0,63}$`)
var policyVersion = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)

// Policy is an adopter-authored, immutable policy version. The engine has no
// built-in content taxonomy, deadlines, appeal limits, jurisdiction rules,
// retention period, or default policy.
type Policy struct {
	Version       string   `json:"version"`
	ReasonCodes   []string `json:"reason_codes"`
	Actions       []Action `json:"actions"`
	AppealsEnabled *bool   `json:"appeals_enabled"`
}

// Action maps an adopter-defined action code to a non-destructive visibility
// overlay. It never rewrites or deletes the source record.
type Action struct {
	Code        string `json:"code"`
	Disposition string `json:"disposition"`
}

// SourceSnapshot is supplied by a trusted source-module adapter, never by the
// reporting client. Payload is stored immutably with a canonical SHA-256 hash.
type SourceSnapshot struct {
	TenantID          string
	SourceType        string
	SourceID          string
	Version           string
	AuthorIdentityID  string
	Payload           json.RawMessage
	CapturedAt        time.Time
}

// Case is the current moderation projection. The append-only event stream is
// the authoritative history for every transition.
type Case struct {
	ID                     string
	TenantID               string
	SourceType             string
	SourceID               string
	SourceVersion          string
	SourceHash             string
	SourceSnapshot          json.RawMessage
	SourceAuthorIdentityID string
	PolicyVersion          string
	Status                 string
	ActionCode             string
	Disposition            string
	ModeratorIdentityID    string
	ReasonCode             string
	ReasonDetail            string
	DecisionVersion        int64
	CreatedAt              time.Time
	UpdatedAt              time.Time
}

// Appeal is independent from the original moderation decision. Assignment
// and decision are performed by an authorized reviewer other than the author
// and the original moderator.
type Appeal struct {
	ID                         string
	TenantID                   string
	CaseID                     string
	CaseDecisionVersion        int64
	AppellantIdentityID        string
	OriginalModeratorIdentityID string
	AssignedReviewerIdentityID string
	Status                     string
	ReasonCode                 string
	Reason                     string
	Decision                   string
	DecisionReasonCode         string
	DecisionReason             string
	CreatedAt                  time.Time
	AssignedAt                 *time.Time
	DecidedAt                  *time.Time
}

func (p Policy) Validate() error {
	if !policyVersion.MatchString(strings.TrimSpace(p.Version)) {
		return fmt.Errorf("%w: version is required and must be a stable identifier", ErrInvalidPolicy)
	}
	if p.AppealsEnabled == nil {
		return fmt.Errorf("%w: appeals_enabled must be explicit", ErrInvalidPolicy)
	}
	if len(p.ReasonCodes) == 0 {
		return fmt.Errorf("%w: at least one adopter-defined reason code is required", ErrInvalidPolicy)
	}
	seenReasons := make(map[string]struct{}, len(p.ReasonCodes))
	for _, code := range p.ReasonCodes {
		if !policyIdentifier.MatchString(code) {
			return fmt.Errorf("%w: invalid reason code %q", ErrInvalidPolicy, code)
		}
		if _, exists := seenReasons[code]; exists {
			return fmt.Errorf("%w: duplicate reason code %q", ErrInvalidPolicy, code)
		}
		seenReasons[code] = struct{}{}
	}
	if len(p.Actions) == 0 {
		return fmt.Errorf("%w: at least one adopter-defined action is required", ErrInvalidPolicy)
	}
	seenActions := make(map[string]struct{}, len(p.Actions))
	for _, action := range p.Actions {
		if !policyIdentifier.MatchString(action.Code) {
			return fmt.Errorf("%w: invalid action code %q", ErrInvalidPolicy, action.Code)
		}
		if _, exists := seenActions[action.Code]; exists {
			return fmt.Errorf("%w: duplicate action code %q", ErrInvalidPolicy, action.Code)
		}
		seenActions[action.Code] = struct{}{}
		switch action.Disposition {
		case DispositionUnchanged, DispositionLimited, DispositionHidden:
		default:
			return fmt.Errorf("%w: unsupported visibility disposition %q", ErrInvalidPolicy, action.Disposition)
		}
	}
	return nil
}

func DecodePolicyDocument(raw []byte) (Policy, []byte, string, error) {
	var policy Policy
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&policy); err != nil {
		return Policy{}, nil, "", fmt.Errorf("%w: %v", ErrInvalidPolicy, err)
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return Policy{}, nil, "", fmt.Errorf("%w: trailing JSON content", ErrInvalidPolicy)
	}
	if err := policy.Validate(); err != nil {
		return Policy{}, nil, "", err
	}
	canonical, err := json.Marshal(policy)
	if err != nil {
		return Policy{}, nil, "", fmt.Errorf("%w: encode canonical policy: %v", ErrInvalidPolicy, err)
	}
	sum := sha256.Sum256(canonical)
	return policy, canonical, hex.EncodeToString(sum[:]), nil
}

func CanonicalSourcePayload(raw json.RawMessage) (json.RawMessage, string, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, "", fmt.Errorf("%w: payload is required", ErrInvalidSourceSnapshot)
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, "", fmt.Errorf("%w: %v", ErrInvalidSourceSnapshot, err)
	}
	if _, ok := value.(map[string]any); !ok {
		return nil, "", fmt.Errorf("%w: payload must be a JSON object", ErrInvalidSourceSnapshot)
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return nil, "", fmt.Errorf("%w: trailing JSON content", ErrInvalidSourceSnapshot)
	}
	canonical, err := json.Marshal(value)
	if err != nil {
		return nil, "", fmt.Errorf("%w: encode canonical payload: %v", ErrInvalidSourceSnapshot, err)
	}
	sum := sha256.Sum256(canonical)
	return canonical, hex.EncodeToString(sum[:]), nil
}

func (s SourceSnapshot) Validate() (json.RawMessage, string, error) {
	if strings.TrimSpace(s.TenantID) == "" ||
		!policyIdentifier.MatchString(s.SourceType) ||
		strings.TrimSpace(s.SourceID) == "" ||
		strings.TrimSpace(s.Version) == "" ||
		strings.TrimSpace(s.AuthorIdentityID) == "" ||
		s.CapturedAt.IsZero() {
		return nil, "", ErrInvalidSourceSnapshot
	}
	return CanonicalSourcePayload(s.Payload)
}

func (p Policy) AllowsReason(code string) bool {
	for _, allowed := range p.ReasonCodes {
		if allowed == code {
			return true
		}
	}
	return false
}

func (p Policy) ActionFor(code string) (Action, bool) {
	for _, action := range p.Actions {
		if action.Code == code {
			return action, true
		}
	}
	return Action{}, false
}

func StartReview(current Case) (Case, error) {
	if current.Status != CaseReported {
		return Case{}, ErrInvalidTransition
	}
	current.Status = CaseUnderReview
	return current, nil
}

func ApplyDecision(current Case, policy Policy, moderatorIdentityID, actionCode, reasonCode, reasonDetail string) (Case, error) {
	if current.Status != CaseReported && current.Status != CaseUnderReview {
		return Case{}, ErrInvalidTransition
	}
	if strings.TrimSpace(moderatorIdentityID) == "" || moderatorIdentityID == current.SourceAuthorIdentityID {
		return Case{}, ErrIndependentReviewerRequired
	}
	if !policy.AllowsReason(reasonCode) {
		return Case{}, ErrReasonCodeNotAllowed
	}
	action, ok := policy.ActionFor(actionCode)
	if !ok {
		return Case{}, ErrActionCodeNotAllowed
	}
	current.ActionCode = action.Code
	current.Disposition = action.Disposition
	current.ModeratorIdentityID = moderatorIdentityID
	current.ReasonCode = reasonCode
	current.ReasonDetail = reasonDetail
	current.DecisionVersion++
	if action.Disposition == DispositionUnchanged {
		current.Status = CaseDismissed
	} else {
		current.Status = CaseActioned
	}
	return current, nil
}

func CanSubmitAppeal(current Case, policy Policy, appellantIdentityID string) error {
	if policy.AppealsEnabled == nil || !*policy.AppealsEnabled {
		return ErrPolicyAppealsDisabled
	}
	if current.Status != CaseActioned || current.Disposition == DispositionUnchanged {
		return ErrInvalidTransition
	}
	if strings.TrimSpace(appellantIdentityID) == "" || appellantIdentityID != current.SourceAuthorIdentityID {
		return ErrIndependentReviewerRequired
	}
	return nil
}

func AssignAppeal(current Appeal, caseRecord Case, assignedReviewerIdentityID string) (Appeal, error) {
	if current.Status != AppealPending && current.Status != AppealAssigned {
		return Appeal{}, ErrInvalidTransition
	}
	if current.CaseDecisionVersion != caseRecord.DecisionVersion {
		return Appeal{}, ErrInvalidTransition
	}
	if strings.TrimSpace(assignedReviewerIdentityID) == "" ||
		assignedReviewerIdentityID == current.AppellantIdentityID ||
		assignedReviewerIdentityID == current.OriginalModeratorIdentityID ||
		assignedReviewerIdentityID == caseRecord.SourceAuthorIdentityID {
		return Appeal{}, ErrIndependentReviewerRequired
	}
	current.AssignedReviewerIdentityID = assignedReviewerIdentityID
	current.Status = AppealAssigned
	return current, nil
}

func DecideAppeal(current Appeal, caseRecord Case, policy Policy, reviewerIdentityID, decision, reasonCode, reasonDetail string) (Appeal, Case, error) {
	if current.Status != AppealAssigned || current.AssignedReviewerIdentityID != reviewerIdentityID {
		return Appeal{}, Case{}, ErrAppealNotAssigned
	}
	if current.CaseDecisionVersion != caseRecord.DecisionVersion {
		return Appeal{}, Case{}, ErrInvalidTransition
	}
	if reviewerIdentityID == current.OriginalModeratorIdentityID ||
		reviewerIdentityID == current.AppellantIdentityID ||
		reviewerIdentityID == caseRecord.SourceAuthorIdentityID {
		return Appeal{}, Case{}, ErrIndependentReviewerRequired
	}
	if !policy.AllowsReason(reasonCode) {
		return Appeal{}, Case{}, ErrReasonCodeNotAllowed
	}
	if decision != AppealDecisionUphold && decision != AppealDecisionReverse {
		return Appeal{}, Case{}, ErrInvalidTransition
	}
	current.Decision = decision
	current.DecisionReasonCode = reasonCode
	current.DecisionReason = reasonDetail
	caseRecord.DecisionVersion++
	if decision == AppealDecisionUphold {
		current.Status = AppealUpheld
	} else {
		current.Status = AppealReversed
		caseRecord.Status = CaseDismissed
		caseRecord.ActionCode = ""
		caseRecord.Disposition = DispositionUnchanged
	}
	return current, caseRecord, nil
}

func SupersedeAppeal(current Appeal) (Appeal,error) {
	if current.Status!=AppealPending&&current.Status!=AppealAssigned {
		return Appeal{},ErrInvalidTransition
	}
	current.Status=AppealSuperseded
	return current,nil
}
