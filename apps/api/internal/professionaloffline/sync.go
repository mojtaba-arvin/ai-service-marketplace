package professionaloffline

import (
	"context"
	"encoding/json"
	"errors"
)

// Applier is the server-owned transactional boundary. Implementations MUST
// authenticate the current session and, in the same transaction as idempotency
// claim + effect, revalidate tenant, current assignment, offer expiry, order
// state, action permission, and Finance/Trust restrictions. A database unique
// constraint on (tenant, identity, idempotency_key) and a payload hash must
// serialize concurrent sync attempts. Same-key/same-hash returns the stored
// result; same-key/different-hash returns ErrIdempotencyConflict.
type Applier interface {
	Apply(context.Context, Principal, Command) (json.RawMessage, error)
	IsSynced(context.Context, Principal, string) (bool, error)
}

// SyncBatch processes commands in supplied stable per-order sequence. Each
// Apply call is an independent atomic unit: earlier successes survive later
// failures, and retrying the same batch cannot reorder dependencies.
func SyncBatch(ctx context.Context, principal Principal, commands []Command, applier Applier) ([]CommandResult, error) {
	if principal.IdentityID == "" || principal.TenantID == "" || principal.SessionID == "" || applier == nil {
		return nil, ErrUnauthorized
	}
	if err := ValidateBatch(commands); err != nil {
		return nil, err
	}
	results := make([]CommandResult, 0, len(commands))
	states := make(map[string]SyncState, len(commands))
	for _, command := range commands {
		result := CommandResult{IdempotencyKey: command.IdempotencyKey, State: StatePending}
		if command.DependsOn != "" {
			state, present := states[command.DependsOn]
			if !present {
				ok, err := applier.IsSynced(ctx, principal, command.DependsOn)
				if err != nil {
					result.State, result.Code = classify(err)
					if result.State == StatePending {
						result.Code = "dependency_check_unavailable"
					}
					results = append(results, result)
					states[command.IdempotencyKey] = result.State
					continue
				}
				if !ok {
					result.State, result.Code = StateConflict, "dependency_not_synced"
					results = append(results, result)
					states[command.IdempotencyKey] = result.State
					continue
				}
			} else if state == StatePending {
				result.State, result.Code = StatePending, "dependency_pending"
				results = append(results, result)
				states[command.IdempotencyKey] = result.State
				continue
			} else if state != StateSynced {
				result.State, result.Code = StateConflict, "dependency_not_synced"
				results = append(results, result)
				states[command.IdempotencyKey] = result.State
				continue
			}
		}
		payload, err := applier.Apply(ctx, principal, command)
		if err == nil {
			if len(payload) > MaxCommandBytes || (len(payload) > 0 && !json.Valid(payload)) {
				result.Code = "invalid_server_result"
			} else {
				result.State, result.Result = StateSynced, append(json.RawMessage(nil), payload...)
			}
		} else {
			result.State, result.Code = classify(err)
		}
		states[command.IdempotencyKey] = result.State
		results = append(results, result)
	}
	return results, nil
}

func classify(err error) (SyncState, string) {
	switch {
	case errors.Is(err, ErrSessionRevoked), errors.Is(err, ErrUnauthorized), errors.Is(err, ErrFinancialAction), errors.Is(err, ErrSafetyAction), errors.Is(err, ErrInvalidCommand):
		return StateRejected, codeFor(err)
	case errors.Is(err, ErrReassigned), errors.Is(err, ErrOfferExpired), errors.Is(err, ErrStaleOrder), errors.Is(err, ErrIdempotencyConflict), errors.Is(err, ErrDependencyNotSynced):
		return StateConflict, codeFor(err)
	default:
		return StatePending, "retryable_failure"
	}
}

func codeFor(err error) string {
	switch {
	case errors.Is(err, ErrSessionRevoked):
		return "session_revoked"
	case errors.Is(err, ErrReassigned):
		return "reassigned"
	case errors.Is(err, ErrOfferExpired):
		return "offer_expired"
	case errors.Is(err, ErrStaleOrder):
		return "stale_order"
	case errors.Is(err, ErrUnauthorized):
		return "unauthorized"
	case errors.Is(err, ErrFinancialAction):
		return "financial_action_forbidden"
	case errors.Is(err, ErrSafetyAction):
		return "safety_action_forbidden"
	case errors.Is(err, ErrIdempotencyConflict):
		return "idempotency_payload_conflict"
	case errors.Is(err, ErrDependencyNotSynced):
		return "dependency_not_synced"
	default:
		return "invalid_command"
	}
}
