package growthworker

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/consent"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/growth"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/marketplace"
)

var (
	ErrWorkerDisabled = errors.New("growth recurrence worker is disabled")
	ErrInvalidConfig = errors.New("invalid growth recurrence worker configuration")
	ErrFulfillmentContextUnavailable = errors.New("valid recurring fulfillment context is unavailable")
)

type Repository interface {
	ListDue(context.Context, time.Time, int) ([]growth.DueSchedule, error)
	ClaimDue(context.Context, growth.DueSchedule, string, time.Time, time.Time) (growth.Occurrence, bool, error)
	MarkFailure(context.Context, string, string, string, growth.OccurrenceStatus, string, *time.Time) error
	RequeueConsentBlocked(context.Context, string, string) error
	ReleasePausedLease(context.Context, string, string, string) error
	CompleteOccurrence(context.Context, string, string, string, string, time.Time) error
}

type ConsentService interface {
	Require(context.Context, consent.Scope, string) (consent.Consent, error)
}

type FulfillmentContext = marketplace.RecurringFulfillmentContext

// FulfillmentResolver is an application-owned port. The marketplace adapter
// resolves the customer-selected immutable order snapshot pinned by policy;
// Growth never selects a default address, infers an area, or synthesizes answers.
type FulfillmentResolver interface {
	Resolve(context.Context, growth.DueSchedule) (FulfillmentContext, error)
}

type OrderCreator interface {
	FindExistingScheduledOrderForOccurrence(context.Context, marketplace.Actor, string, string, string,
		time.Time, string, string) (marketplace.Order, bool, error)
	CreateScheduledOrderForSubscriptionOccurrenceWithContext(context.Context, marketplace.Actor, string, string, string, string,
		time.Time, marketplace.RecurringFulfillmentContext) (marketplace.Order, bool, error)
}

const (
	RetryPolicyGrowthOrderCreateV1        = "growth-order-create-v1"
	RetryPolicyGrowthOrderCreateV1Version = 1
)

// GrowthOrderCreateRetryPolicyV1 is the only retry schedule currently
// authorized for recurring order creation: at most five total attempts. Retry delays are 1, 2, 4 and 8 minutes,
// with a 16-minute cap. The policy is named and versioned so a deployment
// cannot silently inherit a different retry schedule.
func GrowthOrderCreateRetryPolicyV1() RetryPolicy {
	return RetryPolicy{
		Reference: RetryPolicyGrowthOrderCreateV1,
		Version: RetryPolicyGrowthOrderCreateV1Version,
		MaxAttempts: 5,
		BaseDelay: time.Minute,
		MaxDelay: 16 * time.Minute,
	}
}

type RetryPolicy struct {
	Reference   string
	Version     int
	MaxAttempts int
	BaseDelay   time.Duration
	MaxDelay    time.Duration
}

func (p RetryPolicy) Validate() error {
	if p.Reference != RetryPolicyGrowthOrderCreateV1 ||
		p.Version != RetryPolicyGrowthOrderCreateV1Version ||
		p.MaxAttempts != 5 || p.BaseDelay != time.Minute || p.MaxDelay != 16*time.Minute {
		return ErrInvalidConfig
	}
	return nil
}

func (p RetryPolicy) Next(attempt int, now time.Time) (*time.Time, bool) {
	if attempt >= p.MaxAttempts {
		return nil, false
	}
	delay := p.BaseDelay
	for i := 1; i < attempt && delay < p.MaxDelay; i++ {
		if delay > p.MaxDelay/2 {
			delay = p.MaxDelay
			break
		}
		delay *= 2
	}
	if delay > p.MaxDelay {
		delay = p.MaxDelay
	}
	next := now.UTC().Add(delay)
	return &next, true
}

type Config struct {
	Enabled       bool
	WorkerID      string
	BatchSize     int
	Lease         time.Duration
	Retry          RetryPolicy
	Now            func() time.Time
}

type Worker struct {
	Repository  Repository
	Consent     ConsentService
	Fulfillment FulfillmentResolver
	Orders      OrderCreator
	Config      Config
}

func (w *Worker) validate() error {
	if w == nil || w.Repository == nil || w.Consent == nil || w.Orders == nil ||
		strings.TrimSpace(w.Config.WorkerID) == "" || w.Config.BatchSize < 1 || w.Config.BatchSize > 1000 ||
		w.Config.Lease <= 0 || w.Config.Now == nil {
		return ErrInvalidConfig
	}
	return w.Config.Retry.Validate()
}

func (w *Worker) now() time.Time { return w.Config.Now().UTC() }

// RunOnce processes at most BatchSize due schedules. The worker is opt-in and
// requires an explicit retry policy. Missing fulfillment data always fails
// closed; it can never fall back to a latest/default address or menu.
func (w *Worker) RunOnce(ctx context.Context) (int, error) {
	if w == nil || !w.Config.Enabled {
		return 0, ErrWorkerDisabled
	}
	if err := w.validate(); err != nil {
		return 0, err
	}
	now := w.now()
	due, err := w.Repository.ListDue(ctx, now, w.Config.BatchSize)
	if err != nil {
		return 0, err
	}
	processed := 0
	for _, item := range due {
		if err = ctx.Err(); err != nil {
			return processed, err
		}
		created, processErr := w.process(ctx, item, now)
		if processErr != nil {
			return processed, processErr
		}
		if created {
			processed++
		}
	}
	return processed, nil
}

// Run polls the independent schedule queue until cancellation. A batch error
// terminates the process so the supervisor can restart it without hiding a
// persistent repository or configuration failure.
func (w *Worker) Run(ctx context.Context, pollInterval time.Duration) error {
	if pollInterval <= 0 {
		return ErrInvalidConfig
	}
	if w == nil || !w.Config.Enabled {
		return ErrWorkerDisabled
	}
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()
	for {
		if _, err := w.RunOnce(ctx); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func (w *Worker) process(ctx context.Context, item growth.DueSchedule, now time.Time) (bool, error) {
	occurrence, claimed, err := w.Repository.ClaimDue(ctx, item, w.Config.WorkerID, now, now.Add(w.Config.Lease))
	if err != nil || !claimed {
		return false, err
	}

	// Consent-blocked occurrences have no active lease. Re-read the exact
	// current policy and grant before requeueing, then claim the same identity.
	if occurrence.Status == growth.OccurrenceConsentBlocked {
		if err = w.requireConsent(ctx, item); err != nil {
			return false, nil
		}
		if err = w.Repository.RequeueConsentBlocked(ctx, item.TenantID, occurrence.ID); err != nil {
			return false, err
		}
		occurrence, claimed, err = w.Repository.ClaimDue(ctx, item, w.Config.WorkerID, now, now.Add(w.Config.Lease))
		if err != nil || !claimed {
			return false, err
		}
	}
	if occurrence.Status != growth.OccurrenceProcessing {
		return false, nil
	}

	actor := marketplace.Actor{TenantID: item.TenantID, SubjectID: item.CustomerIdentityID, Role: marketplace.RoleCustomer}
	// A previously-created order is an idempotent replay, not a new use of
	// consent or fulfillment data. Complete it before consulting mutable sources.
	existingOrder, found, err := w.Orders.FindExistingScheduledOrderForOccurrence(
		ctx, actor, item.SubscriptionID, occurrence.ID, occurrence.IdempotencyKey, occurrence.ScheduledAt,
		item.Cursor.Policy.FulfillmentContextOrderID, item.Cursor.Policy.GeographyCatalogVersion,
	)
	if errors.Is(err, marketplace.ErrGrowthOccurrenceLeaseLost) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if found {
		if existingOrder.ID == "" {
			return false, errors.New("existing order lookup returned an empty identity")
		}
		if err = w.Repository.CompleteOccurrence(ctx, item.TenantID, occurrence.ID, w.Config.WorkerID, existingOrder.ID, w.now()); err != nil {
			if errors.Is(err, growth.ErrOccurrenceLeaseLost) {
				return false, nil
			}
			return false, fmt.Errorf("complete replayed occurrence: %w", err)
		}
		return true, nil
	}

	// First current-consent check occurs immediately before resolving a new
	// fulfillment context; a failed check transitions it to consent_blocked.
	if err = w.requireConsent(ctx, item); err != nil {
		markErr := w.Repository.MarkFailure(ctx, item.TenantID, occurrence.ID, w.Config.WorkerID,
			growth.OccurrenceConsentBlocked, "consent_required", nil)
		if markErr != nil {
			return false, fmt.Errorf("record consent block: %w", markErr)
		}
		return false, nil
	}

	if w.Fulfillment == nil {
		return false, w.failClosedFulfillment(ctx, item, occurrence, ErrFulfillmentContextUnavailable)
	}
	fulfillment, resolveErr := w.Fulfillment.Resolve(ctx, item)
	if resolveErr == nil {
		resolveErr = fulfillment.Validate()
	}
	if resolveErr == nil && (fulfillment.CountryCode != item.Cursor.Policy.Consent.MarketID ||
		fulfillment.ContextOrderID != item.Cursor.Policy.FulfillmentContextOrderID ||
		fulfillment.GeographyCatalogVersion != item.Cursor.Policy.GeographyCatalogVersion) {
		resolveErr = ErrFulfillmentContextUnavailable
	}
	if resolveErr != nil {
		return false, w.failClosedFulfillment(ctx, item, occurrence, resolveErr)
	}

	// Revalidate after resolving fulfillment and directly before order creation.
	// This catches a revoke that happens while the worker is preparing an order.
	if err = w.requireConsent(ctx, item); err != nil {
		markErr := w.Repository.MarkFailure(ctx, item.TenantID, occurrence.ID, w.Config.WorkerID,
			growth.OccurrenceConsentBlocked, "consent_revoked_before_order", nil)
		if markErr != nil {
			return false, fmt.Errorf("record consent revocation: %w", markErr)
		}
		return false, nil
	}

	order, _, err := w.Orders.CreateScheduledOrderForSubscriptionOccurrenceWithContext(
		ctx, actor, item.SubscriptionID, occurrence.ID, w.Config.WorkerID, occurrence.IdempotencyKey, occurrence.ScheduledAt, fulfillment,
	)
	if err != nil {
		// Pause/cancel is serialized by the Pricing row lock in Orders. A pause
		// that won during this attempt releases the lease without consuming a
		// retry; cancellation terminalizes the unfulfilled occurrence.
		if errors.Is(err, marketplace.ErrGrowthOccurrenceLeaseLost) {
			return false, nil
		}
		if errors.Is(err, marketplace.ErrServiceSubscriptionCancelled) {
			if failureErr := w.Repository.MarkFailure(ctx, item.TenantID, occurrence.ID, w.Config.WorkerID,
				growth.OccurrenceTerminalFailed, "subscription_cancelled", nil); failureErr != nil &&
				!errors.Is(failureErr, growth.ErrOccurrenceConflict) && !errors.Is(failureErr, growth.ErrOccurrenceLeaseLost) {
				return false, fmt.Errorf("terminalize occurrence after subscription cancellation: %w", failureErr)
			}
			return false, nil
		}
		if errors.Is(err, marketplace.ErrServiceSubscriptionStateConflict) {
			if releaseErr := w.Repository.ReleasePausedLease(ctx, item.TenantID, occurrence.ID, w.Config.WorkerID); releaseErr != nil {
				return false, fmt.Errorf("release occurrence lease after subscription pause: %w", releaseErr)
			}
			return false, nil
		}
		if errors.Is(err, marketplace.ErrRecurringFulfillmentContextUnavailable) ||
			errors.Is(err, marketplace.ErrRecurringFulfillmentContextStale) {
			return false, w.failClosedFulfillment(ctx, item, occurrence, err)
		}
		return false, w.recordRetry(ctx, item, occurrence, err)
	}
	if order.ID == "" {
		return false, w.recordRetry(ctx, item, occurrence, errors.New("order creator returned an empty order identity"))
	}
	if err = w.Repository.CompleteOccurrence(ctx, item.TenantID, occurrence.ID, w.Config.WorkerID, order.ID, w.now()); err != nil {
		if errors.Is(err, growth.ErrOccurrenceLeaseLost) {
			return false, nil
		}
		// The order's occurrence idempotency key makes a later replay safe; do
		// not mark it failed or advance the cursor outside CompleteOccurrence.
		return false, fmt.Errorf("complete created occurrence: %w", err)
	}
	return true, nil
}

func (w *Worker) requireConsent(ctx context.Context, item growth.DueSchedule) error {
	scope := consent.Scope{
		TenantID: item.TenantID,
		MarketID: item.Cursor.Policy.Consent.MarketID,
		Locale: item.Cursor.Policy.Consent.Locale,
		Purpose: item.Cursor.Policy.Consent.Purpose,
	}
	_, err := w.Consent.Require(ctx, scope, item.CustomerIdentityID)
	return err
}

func (w *Worker) failClosedFulfillment(ctx context.Context, item growth.DueSchedule, occurrence growth.Occurrence, cause error) error {
	if err := w.Repository.MarkFailure(ctx, item.TenantID, occurrence.ID, w.Config.WorkerID,
		growth.OccurrenceTerminalFailed, "fulfillment_context_unavailable", nil); err != nil {
		return fmt.Errorf("fail closed without fulfillment context (%v): %w", cause, err)
	}
	return nil
}

func (w *Worker) recordRetry(ctx context.Context, item growth.DueSchedule, occurrence growth.Occurrence, cause error) error {
	next, retry := w.Config.Retry.Next(occurrence.AttemptCount, w.now())
	status := growth.OccurrenceTerminalFailed
	code := "order_creation_terminal"
	if retry {
		status = growth.OccurrenceRetryableFailed
		code = "order_creation_retryable"
	}
	if err := w.Repository.MarkFailure(ctx, item.TenantID, occurrence.ID, w.Config.WorkerID, status, code, next); err != nil {
		return fmt.Errorf("record order creation failure (%v): %w", cause, err)
	}
	return nil
}
