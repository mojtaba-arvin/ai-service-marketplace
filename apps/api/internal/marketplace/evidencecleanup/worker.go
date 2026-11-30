package evidencecleanup

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"time"
)

var ErrObjectNotFound = fs.ErrNotExist

type Evidence struct {
	ID               string
	TenantID         string
	ReportID         string
	RetentionExpiresAt time.Time
	LegalHold        bool
	State            string
	Attempts         int
	LeaseToken       string
	PolicyVersion    string
	PolicySourceRef  string
	PolicyApproved   bool
}

type Repository interface {
	// ClaimDue must atomically re-check due expiry, legal hold and the currently
	// approved adopter policy while locking rows. It persists deletion_pending,
	// lease token/expiry and the claim audit before returning any row.
	ClaimDue(context.Context, time.Time, time.Time, int, int) ([]Evidence, error)
	// MarkDeleted conditionally finalizes only the row held by LeaseToken and
	// appends a success audit event in the same transaction.
	MarkDeleted(context.Context, Evidence, time.Time) error
	// MarkRetry conditionally records a sanitized failure category, attempt and
	// append-only audit event, clearing the lease for a later retry.
	MarkRetry(context.Context, Evidence, string, time.Time) error
	// ReleaseClaim clears a lease without incrementing attempts when a defensive
	// policy/state check fails. It must not change retention or legal-hold state.
	ReleaseClaim(context.Context, Evidence) error
}

type Storage interface {
	// Delete must be idempotent. A missing object is equivalent to successful
	// deletion; all other errors are treated as retryable by this worker.
	Delete(context.Context, string) error
}

type Clock func() time.Time

type Config struct {
	BatchSize    int
	MaxAttempts int
	LeaseDuration time.Duration
	Now          Clock
}

type Worker struct {
	Repository Repository
	Storage    Storage
	Config     Config
}

type Result struct {
	Claimed int
	Deleted int
	Retried int
	Released int
}

func (w Worker) RunOnce(ctx context.Context) (Result, error) {
	var result Result
	if w.Repository == nil || w.Storage == nil {
		return result, errors.New("evidence cleanup dependencies are not configured")
	}
	if w.Config.BatchSize < 1 || w.Config.BatchSize > 500 || w.Config.MaxAttempts < 1 || w.Config.MaxAttempts > 25 || w.Config.LeaseDuration <= 0 {
		return result, errors.New("evidence cleanup worker configuration is invalid")
	}
	now := time.Now
	if w.Config.Now != nil {
		now = w.Config.Now
	}
	started := now().UTC()
	leaseUntil := started.Add(w.Config.LeaseDuration)
	rows, err := w.Repository.ClaimDue(ctx, started, leaseUntil, w.Config.BatchSize, w.Config.MaxAttempts)
	if err != nil {
		return result, fmt.Errorf("claim eligible evidence: %w", err)
	}
	result.Claimed = len(rows)
	var failures []error
	for _, row := range rows {
		if !validClaim(row, started) {
			if err := w.Repository.ReleaseClaim(ctx, row); err != nil {
				failures = append(failures, fmt.Errorf("release invalid evidence claim: %w", err))
			}
			result.Released++
			continue
		}
		deleteErr := w.Storage.Delete(ctx, row.ID)
		if deleteErr != nil && !errors.Is(deleteErr, ErrObjectNotFound) {
			if err := w.Repository.MarkRetry(ctx, row, "storage_unavailable", now().UTC()); err != nil {
				failures = append(failures, fmt.Errorf("record evidence deletion retry: %w", err))
				continue
			}
			result.Retried++
			continue
		}
		if err := w.Repository.MarkDeleted(ctx, row, now().UTC()); err != nil {
			// Leave the lease to expire. A later worker repeats the idempotent
			// delete and can then persist the tombstone without losing evidence.
			failures = append(failures, fmt.Errorf("finalize evidence tombstone: %w", err))
			continue
		}
		result.Deleted++
	}
	return result, errors.Join(failures...)
}

func validClaim(row Evidence, now time.Time) bool {
	return strings.TrimSpace(row.ID) != "" &&
		strings.TrimSpace(row.TenantID) != "" &&
		strings.TrimSpace(row.ReportID) != "" &&
		strings.TrimSpace(row.LeaseToken) != "" &&
		row.State == "deletion_pending" &&
		!row.LegalHold &&
		!row.RetentionExpiresAt.IsZero() &&
		!row.RetentionExpiresAt.After(now) &&
		row.PolicyApproved &&
		strings.TrimSpace(row.PolicyVersion) != "" &&
		strings.TrimSpace(row.PolicySourceRef) != ""
}

// NewLeaseToken returns a high-entropy token for one atomic batch claim. Store
// only its digest if the repository persists lease tokens outside the process.
func NewLeaseToken() (string, error) {
	raw := make([]byte, 24)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("generate evidence deletion lease: %w", err)
	}
	return hex.EncodeToString(raw), nil
}
