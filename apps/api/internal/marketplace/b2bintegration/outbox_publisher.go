package b2bintegration

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strconv"
	"strings"

	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/outbox"
)

var ErrOutboxFanout = errors.New("B2B webhook outbox fanout failed")

type CanonicalDeliveryEnqueuer interface {
	EnqueueCanonicalEvent(context.Context, outbox.DomainEvent, []byte) error
}

// OutboxPublisher fans canonical, privacy-validated tenant events into the
// existing migration-059 delivery queue. It never performs network I/O.
type OutboxPublisher struct {
	Repository CanonicalDeliveryEnqueuer
	Enabled bool
	CompatibilityEvidenceRef string
	SecretLifecycleEvidenceRef string
	AllowedEventTypes map[string]struct{}
}

func (p OutboxPublisher) ActivationReady() bool {
	return p.Enabled && p.Repository != nil &&
		validB2BEvidenceRef(p.CompatibilityEvidenceRef, 626) &&
		validB2BEvidenceRef(p.SecretLifecycleEvidenceRef, 747) &&
		len(p.AllowedEventTypes) > 0
}

func (p OutboxPublisher) Publish(ctx context.Context, event outbox.Event, idempotencyKey string) error {
	if !p.Enabled {
		return nil
	}
	if p.Repository == nil || !validB2BEvidenceRef(p.CompatibilityEvidenceRef, 626) ||
		!validB2BEvidenceRef(p.SecretLifecycleEvidenceRef, 747) || len(p.AllowedEventTypes) == 0 {
		return ErrOutboxFanout
	}
	if event.ID <= 0 || idempotencyKey != strconv.FormatInt(event.ID, 10) || len(event.Payload) == 0 || len(event.Payload) > maxDeliveryPayload {
		return ErrOutboxFanout
	}
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(event.Payload, &envelope); err != nil { return ErrOutboxFanout }
	_, hasTenant := envelope["tenant_id"]
	_, hasVersion := envelope["version"]
	if !hasTenant || !hasVersion {
		// Legacy or incomplete non-canonical outbox rows are intentionally not
		// part of the B2B contract; the generic publisher still handles them.
		return nil
	}
	var domain outbox.DomainEvent
	if err := json.Unmarshal(event.Payload, &domain); err != nil ||
		outbox.ValidateDomainEvent(domain) != nil ||
		domain.Type != event.EventType || domain.Aggregate.Type != event.AggregateType ||
		domain.Aggregate.ID != event.AggregateID {
		return ErrOutboxFanout
	}
	if domain.Version != 1 { return nil }
	if _, allowed := p.AllowedEventTypes[domain.Type]; !allowed {
		// The event is intentionally outside the adopter-approved delivery set.
		return nil
	}
	if err := p.Repository.EnqueueCanonicalEvent(ctx, domain, event.Payload); err != nil {
		return errors.Join(ErrOutboxFanout, err)
	}
	return nil
}

func validB2BEvidenceRef(raw string, issue int) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "https" || u.Host != "github.com" || u.User != nil ||
		u.RawQuery != "" || !strings.HasPrefix(u.Fragment, "issuecomment-") {
		return false
	}
	commentID, parseErr := strconv.ParseInt(strings.TrimPrefix(u.Fragment, "issuecomment-"), 10, 64)
	return parseErr == nil && commentID > 0 &&
		u.Path == "/mojtaba-arvin/ai-service-marketplace/issues/"+strconv.Itoa(issue)
}
