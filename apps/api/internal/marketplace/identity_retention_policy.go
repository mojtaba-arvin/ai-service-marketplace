package marketplace

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

var (
	ErrIdentityRetentionPolicyUnconfigured = errors.New("identity retention policy is unconfigured")
	ErrIdentityRetentionCandidateInvalid   = errors.New("identity retention candidate is invalid")
)

const (
	IdentityRetentionOTPChallenge = "otp_challenge"
	IdentityRetentionAuthSession  = "auth_session"

	IdentityRetentionStateConsumed    = "consumed"
	IdentityRetentionStateInvalidated = "invalidated"
	IdentityRetentionStateExpired     = "expired"
	IdentityRetentionStateRevoked     = "revoked"

	IdentityRetentionReasonEligible              = "eligible"
	IdentityRetentionReasonPolicyNotEffective    = "policy_not_effective"
	IdentityRetentionReasonPolicyMissing         = "policy_missing_for_record_class"
	IdentityRetentionReasonRecordPredatesPolicy  = "record_predates_policy"
	IdentityRetentionReasonTerminalStateRequired = "terminal_state_required"
	IdentityRetentionReasonTerminalTimeMissing   = "terminal_time_missing"
	IdentityRetentionReasonTerminalTimeFuture    = "terminal_time_in_future"
	IdentityRetentionReasonReplayWindowUnknown   = "replay_window_unknown"
	IdentityRetentionReasonReplayWindowOpen      = "replay_window_open"
	IdentityRetentionReasonActiveSessionReference = "active_session_reference"
	IdentityRetentionReasonProtectedReference    = "protected_reference"
	IdentityRetentionReasonRetentionNotElapsed   = "retention_not_elapsed"
)

const maxIdentityRetentionSeconds = int64(1<<63-1) / int64(time.Second)

// IdentityRetentionPolicy is supplied by the adopter. It intentionally contains
// no platform default or jurisdiction-derived retention duration.
type IdentityRetentionPolicy struct {
	PolicyID      string                   `json:"policy_id"`
	Version       string                   `json:"version"`
	EffectiveAt   time.Time                `json:"effective_at"`
	ApprovedBy    string                   `json:"approved_by"`
	EvidenceRef   string                   `json:"evidence_ref"`
	Rules         []IdentityRetentionRule  `json:"rules"`
}

type IdentityRetentionRule struct {
	RecordClass      string `json:"record_class"`
	RetentionSeconds int64  `json:"retention_seconds"`
}

// IdentityRetentionCandidate contains only the state needed for an eligibility
// decision. Callers must derive reference and replay-window facts from the
// authoritative database transaction; this type is not a deletion command.
type IdentityRetentionCandidate struct {
	RecordClass                string
	TerminalState              string
	TerminalAt                 *time.Time
	ReplayWindowUntil          *time.Time
	HasActiveSessionReference  bool
	HasProtectedReference      bool
}

type IdentityRetentionDecision struct {
	PolicyID    string
	PolicyVersion string
	RecordClass string
	Eligible    bool
	Reason      string
}

// ParseIdentityRetentionPolicy strictly parses and validates an adopter-owned
// policy document. Unknown fields and trailing JSON are rejected so a typo
// cannot silently turn into a weaker cleanup policy.
func rejectDuplicateIdentityPolicyKeys(data []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	var readValue func() error
	readValue = func() error {
		token, err := decoder.Token()
		if err != nil {
			return err
		}
		delimiter, ok := token.(json.Delim)
		if !ok {
			return nil
		}
		switch delimiter {
		case '{':
			seen := make(map[string]struct{})
			for decoder.More() {
				keyToken, err := decoder.Token()
				if err != nil {
					return err
				}
				key, ok := keyToken.(string)
				if !ok {
					return errors.New("invalid policy object key")
				}
				if _, exists := seen[key]; exists {
					return errors.New("duplicate policy object key")
				}
				seen[key] = struct{}{}
				if err := readValue(); err != nil {
					return err
				}
			}
			end, err := decoder.Token()
			if err != nil || end != json.Delim('}') {
				return errors.New("invalid policy object")
			}
		case '[':
			for decoder.More() {
				if err := readValue(); err != nil {
					return err
				}
			}
			end, err := decoder.Token()
			if err != nil || end != json.Delim(']') {
				return errors.New("invalid policy array")
			}
		default:
			return errors.New("unexpected policy delimiter")
		}
		return nil
	}
	if err := readValue(); err != nil {
		return err
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return errors.New("trailing policy data")
	}
	return nil
}

func ParseIdentityRetentionPolicy(data []byte) (IdentityRetentionPolicy, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return IdentityRetentionPolicy{}, ErrIdentityRetentionPolicyUnconfigured
	}
	if err := rejectDuplicateIdentityPolicyKeys(data); err != nil {
		return IdentityRetentionPolicy{}, fmt.Errorf("%w: invalid policy document", ErrIdentityRetentionPolicyUnconfigured)
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()

	var policy IdentityRetentionPolicy
	if err := decoder.Decode(&policy); err != nil {
		return IdentityRetentionPolicy{}, fmt.Errorf("%w: invalid policy document", ErrIdentityRetentionPolicyUnconfigured)
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return IdentityRetentionPolicy{}, fmt.Errorf("%w: trailing policy data", ErrIdentityRetentionPolicyUnconfigured)
	}
	if err := ValidateIdentityRetentionPolicy(policy); err != nil {
		return IdentityRetentionPolicy{}, err
	}
	return policy, nil
}

// ValidateIdentityRetentionPolicy requires explicit approval provenance and
// positive per-class durations. Only the two record classes in the initial
// cleanup contract are accepted; devices, identities, memberships and audit
// records are intentionally outside this worker's authority.
func ValidateIdentityRetentionPolicy(policy IdentityRetentionPolicy) error {
	if strings.TrimSpace(policy.PolicyID) == "" || len(policy.PolicyID) > 80 ||
		strings.TrimSpace(policy.Version) == "" || len(policy.Version) > 80 ||
		policy.EffectiveAt.IsZero() ||
		strings.TrimSpace(policy.ApprovedBy) == "" || len(policy.ApprovedBy) > 120 ||
		strings.TrimSpace(policy.EvidenceRef) == "" || len(policy.EvidenceRef) > 500 ||
		len(policy.Rules) == 0 {
		return ErrIdentityRetentionPolicyUnconfigured
	}

	seen := make(map[string]struct{}, len(policy.Rules))
	for _, rule := range policy.Rules {
		if _, exists := seen[rule.RecordClass]; exists {
			return fmt.Errorf("%w: duplicate record class", ErrIdentityRetentionPolicyUnconfigured)
		}
		seen[rule.RecordClass] = struct{}{}
		switch rule.RecordClass {
		case IdentityRetentionOTPChallenge, IdentityRetentionAuthSession:
		default:
			return fmt.Errorf("%w: unsupported record class", ErrIdentityRetentionPolicyUnconfigured)
		}
		if rule.RetentionSeconds <= 0 || rule.RetentionSeconds > maxIdentityRetentionSeconds {
			return fmt.Errorf("%w: retention duration must be positive and representable", ErrIdentityRetentionPolicyUnconfigured)
		}
	}
	return nil
}

// EvaluateIdentityRetention returns a deterministic, bounded-reason decision.
// databaseNow must come from the authoritative database clock. It never
// authorizes deletion by itself; a future worker must re-check every condition
// under row lock and persist its claim/audit before performing destructive I/O.
func EvaluateIdentityRetention(policy IdentityRetentionPolicy, candidate IdentityRetentionCandidate, databaseNow time.Time) (IdentityRetentionDecision, error) {
	if err := ValidateIdentityRetentionPolicy(policy); err != nil {
		return IdentityRetentionDecision{}, err
	}
	if databaseNow.IsZero() {
		return IdentityRetentionDecision{}, ErrIdentityRetentionCandidateInvalid
	}
	decision := IdentityRetentionDecision{
		PolicyID: policy.PolicyID, PolicyVersion: policy.Version,
		RecordClass: candidate.RecordClass,
	}
	if databaseNow.Before(policy.EffectiveAt) {
		decision.Reason = IdentityRetentionReasonPolicyNotEffective
		return decision, nil
	}

	var rule *IdentityRetentionRule
	for i := range policy.Rules {
		if policy.Rules[i].RecordClass == candidate.RecordClass {
			rule = &policy.Rules[i]
			break
		}
	}
	if rule == nil {
		decision.Reason = IdentityRetentionReasonPolicyMissing
		return decision, nil
	}
	if candidate.TerminalAt == nil {
		decision.Reason = IdentityRetentionReasonTerminalTimeMissing
		return decision, nil
	}
	terminalAt := candidate.TerminalAt.UTC()
	if terminalAt.After(databaseNow.UTC()) {
		decision.Reason = IdentityRetentionReasonTerminalTimeFuture
		return decision, nil
	}
	if terminalAt.Before(policy.EffectiveAt.UTC()) {
		decision.Reason = IdentityRetentionReasonRecordPredatesPolicy
		return decision, nil
	}

	switch candidate.RecordClass {
	case IdentityRetentionOTPChallenge:
		switch candidate.TerminalState {
		case IdentityRetentionStateConsumed, IdentityRetentionStateInvalidated, IdentityRetentionStateExpired:
		default:
			decision.Reason = IdentityRetentionReasonTerminalStateRequired
			return decision, nil
		}
	case IdentityRetentionAuthSession:
		switch candidate.TerminalState {
		case IdentityRetentionStateExpired, IdentityRetentionStateRevoked:
		default:
			decision.Reason = IdentityRetentionReasonTerminalStateRequired
			return decision, nil
		}
		if candidate.ReplayWindowUntil == nil {
			decision.Reason = IdentityRetentionReasonReplayWindowUnknown
			return decision, nil
		}
		if candidate.ReplayWindowUntil.After(databaseNow) {
			decision.Reason = IdentityRetentionReasonReplayWindowOpen
			return decision, nil
		}
	default:
		decision.Reason = IdentityRetentionReasonPolicyMissing
		return decision, nil
	}

	if candidate.HasActiveSessionReference {
		decision.Reason = IdentityRetentionReasonActiveSessionReference
		return decision, nil
	}
	if candidate.HasProtectedReference {
		decision.Reason = IdentityRetentionReasonProtectedReference
		return decision, nil
	}

	cutoff := terminalAt.Add(time.Duration(rule.RetentionSeconds) * time.Second)
	if databaseNow.Before(cutoff) {
		decision.Reason = IdentityRetentionReasonRetentionNotElapsed
		return decision, nil
	}
	decision.Eligible = true
	decision.Reason = IdentityRetentionReasonEligible
	return decision, nil
}
