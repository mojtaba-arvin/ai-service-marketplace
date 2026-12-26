package growth

import (
	"errors"
	"time"
)

type OccurrenceStatus string

const (
	OccurrencePending         OccurrenceStatus = "pending"
	OccurrenceProcessing      OccurrenceStatus = "processing"
	OccurrenceCreated         OccurrenceStatus = "created"
	OccurrenceRetryableFailed OccurrenceStatus = "retryable_failed"
	OccurrenceTerminalFailed  OccurrenceStatus = "terminal_failed"
	OccurrenceConsentBlocked  OccurrenceStatus = "consent_blocked"
)

const maxOccurrenceOrdinal uint64 = 1<<63 - 1

var (
	ErrInvalidOccurrence              = errors.New("invalid recurrence occurrence")
	ErrCursorNotDue                  = errors.New("recurrence occurrence is not due")
	ErrCursorAdvanceRequiresCreation = errors.New("recurrence cursor advances only after order creation")
	ErrCursorExhausted               = errors.New("recurrence cursor exhausted")
)

type ScheduleCursor struct {
	TenantID       string
	SubscriptionID string
	PolicyID       string
	Policy         RecurrencePolicy
	AnchorAt       time.Time
	NextOrdinal    uint64
}

type Occurrence struct {
	ID              string
	TenantID        string
	SubscriptionID  string
	PolicyID        string
	PolicyReference string
	PolicyVersion   int
	Ordinal         uint64
	ScheduledAt     time.Time
	IdempotencyKey  string
	Status          OccurrenceStatus
	OrderID         *string
	AttemptCount    int
	NextAttemptAt   *time.Time
	LastErrorCode   *string
	LeaseOwner      *string
	LeaseExpiresAt  *time.Time
}

// Current returns the same occurrence identity until the cursor is advanced.
// Retrying a failed or consent-blocked occurrence therefore reuses its key.
func (c ScheduleCursor) Current() (Occurrence, error) {
	if c.SubscriptionID == "" || c.NextOrdinal == 0 {
		return Occurrence{}, ErrInvalidOccurrence
	}
	if c.NextOrdinal > maxOccurrenceOrdinal {
		return Occurrence{}, ErrCursorExhausted
	}
	scheduledAt, err := c.Policy.OccurrenceAt(c.AnchorAt, int64(c.NextOrdinal))
	if err != nil {
		return Occurrence{}, err
	}
	key, err := OccurrenceIdempotencyKey(c.SubscriptionID, c.Policy, scheduledAt)
	if err != nil {
		return Occurrence{}, err
	}
	return Occurrence{
		SubscriptionID:  c.SubscriptionID,
		PolicyReference: c.Policy.Reference,
		PolicyVersion:   c.Policy.Version,
		Ordinal:         c.NextOrdinal,
		ScheduledAt:     scheduledAt,
		IdempotencyKey:  key,
		Status:          OccurrencePending,
	}, nil
}

func (c ScheduleCursor) Due(now time.Time) (Occurrence, error) {
	occurrence, err := c.Current()
	if err != nil {
		return Occurrence{}, err
	}
	if occurrence.ScheduledAt.After(now.UTC()) {
		return Occurrence{}, ErrCursorNotDue
	}
	return occurrence, nil
}

// AdvanceAfter records the only state that permits cursor advancement. A
// retryable failure, terminal failure or consent block keeps the same
// occurrence ordinal and idempotency key.
func (c *ScheduleCursor) AdvanceAfter(occurrence Occurrence) error {
	if c == nil || occurrence.Status != OccurrenceCreated {
		return ErrCursorAdvanceRequiresCreation
	}
	current, err := c.Current()
	if err != nil {
		return err
	}
	if c.SubscriptionID != occurrence.SubscriptionID ||
		c.Policy.Reference != occurrence.PolicyReference ||
		c.Policy.Version != occurrence.PolicyVersion ||
		c.NextOrdinal != occurrence.Ordinal ||
		!current.ScheduledAt.Equal(occurrence.ScheduledAt) ||
		current.IdempotencyKey != occurrence.IdempotencyKey {
		return ErrInvalidOccurrence
	}
	if c.NextOrdinal >= maxOccurrenceOrdinal {
		return ErrCursorExhausted
	}
	c.NextOrdinal++
	return nil
}


// FirstOrdinalAfter returns the first recurrence ordinal strictly after the
// supplied instant. Exponential search followed by binary search keeps resume
// reconciliation bounded even after a long pause.
func (c ScheduleCursor) FirstOrdinalAfter(after time.Time) (uint64, time.Time, error) {
	if c.NextOrdinal == 0 || c.NextOrdinal > maxOccurrenceOrdinal {
		return 0, time.Time{}, ErrCursorExhausted
	}
	after = after.UTC()
	currentAt, err := c.Policy.OccurrenceAt(c.AnchorAt, int64(c.NextOrdinal))
	if err != nil {
		return 0, time.Time{}, err
	}
	if currentAt.After(after) {
		return c.NextOrdinal, currentAt, nil
	}

	low := c.NextOrdinal
	high := low
	step := uint64(1)
	for {
		if high == maxOccurrenceOrdinal {
			return 0, time.Time{}, ErrCursorExhausted
		}
		if step > maxOccurrenceOrdinal-high {
			high = maxOccurrenceOrdinal
		} else {
			high += step
		}
		candidate, candidateErr := c.Policy.OccurrenceAt(c.AnchorAt, int64(high))
		if candidateErr != nil {
			return 0, time.Time{}, candidateErr
		}
		if candidate.After(after) {
			break
		}
		low = high
		if high == maxOccurrenceOrdinal {
			return 0, time.Time{}, ErrCursorExhausted
		}
		if step > maxOccurrenceOrdinal/2 {
			step = maxOccurrenceOrdinal
		} else {
			step *= 2
		}
	}

	for low+1 < high {
		mid := low + (high-low)/2
		candidate, candidateErr := c.Policy.OccurrenceAt(c.AnchorAt, int64(mid))
		if candidateErr != nil {
			return 0, time.Time{}, candidateErr
		}
		if candidate.After(after) {
			high = mid
		} else {
			low = mid
		}
	}
	nextAt, err := c.Policy.OccurrenceAt(c.AnchorAt, int64(high))
	if err != nil {
		return 0, time.Time{}, err
	}
	return high, nextAt, nil
}
