package growthcontent

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"time"
)

const MaxLifecycleEventsPerVersion = 1000

type ListFilter struct {
	Market  string `json:"market,omitempty"`
	Locale  string `json:"locale,omitempty"`
	Service string `json:"service,omitempty"`
	Region  string `json:"region,omitempty"`
	Status  Status `json:"status,omitempty"`
}

type ListCursor struct {
	TenantID         string    `json:"tenant_id"`
	ActorIdentityID  string    `json:"actor_identity_id"`
	FilterDigest     string    `json:"filter_digest"`
	OwnOnly          bool      `json:"own_only"`
	CreatedAt        time.Time `json:"created_at"`
	VersionID        string    `json:"version_id"`
}

type Capabilities struct {
	CanAuthor  bool `json:"can_author"`
	CanReview  bool `json:"can_review"`
	CanPublish bool `json:"can_publish"`
}

type VersionList struct {
	Versions     []Version    `json:"versions"`
	NextCursor   string       `json:"next_cursor,omitempty"`
	Capabilities Capabilities `json:"capabilities"`
}

type LifecycleEvent struct {
	ID                string    `json:"id"`
	VersionID         string    `json:"version_id"`
	EventType         string    `json:"event_type"`
	FromStatus        Status    `json:"from_status,omitempty"`
	ToStatus          Status    `json:"to_status"`
	ActorKind         string    `json:"actor_kind"`
	ActorIdentityID   string    `json:"actor_identity_id,omitempty"`
	Reason            string    `json:"reason"`
	ApprovalReference string    `json:"approval_reference,omitempty"`
	CreatedAt         time.Time `json:"created_at"`
}

type EditorialRepository interface {
	ListVersions(context.Context, string, string, ListFilter, *ListCursor, int, bool) ([]Version, error)
	ListEvents(context.Context, string, string) ([]LifecycleEvent, error)
}

func (s Service) Capabilities(ctx context.Context, actor Actor) (Capabilities, error) {
	if s.Grants == nil || !validActor(actor) {
		return Capabilities{}, ErrUnauthorized
	}
	var out Capabilities
	var err error
	if out.CanAuthor, err = s.Grants.HasGrant(ctx, actor.TenantID, actor.IdentityID, ActionAuthor); err != nil {
		return Capabilities{}, ErrUnauthorized
	}
	if out.CanReview, err = s.Grants.HasGrant(ctx, actor.TenantID, actor.IdentityID, ActionReview); err != nil {
		return Capabilities{}, ErrUnauthorized
	}
	if out.CanPublish, err = s.Grants.HasGrant(ctx, actor.TenantID, actor.IdentityID, ActionPublish); err != nil {
		return Capabilities{}, ErrUnauthorized
	}
	if !out.CanAuthor && !out.CanReview && !out.CanPublish {
		return Capabilities{}, ErrUnauthorized
	}
	return out, nil
}

func (s Service) ListVersions(ctx context.Context, actor Actor, filter ListFilter, cursor string, limit int) (VersionList, error) {
	if s.Repository == nil || limit < 1 || limit > 100 {
		return VersionList{}, ErrInvalid
	}
	if err := validateListFilter(filter); err != nil {
		return VersionList{}, err
	}
	capabilities, err := s.Capabilities(ctx, actor)
	if err != nil {
		return VersionList{}, err
	}
	ownOnly := capabilities.CanAuthor && !capabilities.CanReview && !capabilities.CanPublish
	filterDigest := editorialFilterDigest(filter)
	var after *ListCursor
	if cursor != "" {
		decoded, decodeErr := decodeListCursor(cursor)
		if decodeErr != nil || decoded.TenantID != actor.TenantID ||
			decoded.ActorIdentityID != actor.IdentityID || decoded.FilterDigest != filterDigest ||
			decoded.OwnOnly != ownOnly {
			return VersionList{}, ErrInvalid
		}
		after = &decoded
	}
	repository, ok := s.Repository.(EditorialRepository)
	if !ok {
		return VersionList{}, ErrInvalid
	}
	versions, err := repository.ListVersions(ctx, actor.TenantID, actor.IdentityID, filter, after, limit+1, ownOnly)
	if err != nil {
		return VersionList{}, err
	}
	if len(versions) > limit+1 {
		return VersionList{}, ErrInvalid
	}
	hasMore := len(versions) > limit
	if hasMore {
		versions = versions[:limit]
	}
	out := VersionList{Versions: versions, Capabilities: capabilities}
	if hasMore && len(versions) > 0 {
		last := versions[len(versions)-1]
		out.NextCursor = encodeListCursor(ListCursor{
			TenantID: actor.TenantID, ActorIdentityID: actor.IdentityID,
			FilterDigest: filterDigest, OwnOnly: ownOnly,
			CreatedAt: last.CreatedAt.UTC(), VersionID: last.ID,
		})
		if out.NextCursor == "" {
			return VersionList{}, ErrInvalid
		}
	}
	return out, nil
}


func (s Service) GetVersionForActor(ctx context.Context, actor Actor, versionID string) (Version, error) {
	if s.Repository == nil || versionID == "" {
		return Version{}, ErrInvalid
	}
	capabilities, err := s.Capabilities(ctx, actor)
	if err != nil {
		return Version{}, err
	}
	version, err := s.get(ctx, actor, versionID)
	if err != nil {
		return Version{}, err
	}
	if !capabilities.CanReview && !capabilities.CanPublish && version.AuthorIdentityID != actor.IdentityID {
		return Version{}, ErrNotFound
	}
	return version, nil
}

func (s Service) ListEvents(ctx context.Context, actor Actor, versionID string) ([]LifecycleEvent, error) {
	if s.Repository == nil || versionID == "" {
		return nil, ErrInvalid
	}
	capabilities, err := s.Capabilities(ctx, actor)
	if err != nil {
		return nil, err
	}
	version, err := s.get(ctx, actor, versionID)
	if err != nil {
		return nil, err
	}
	if !capabilities.CanReview && !capabilities.CanPublish && version.AuthorIdentityID != actor.IdentityID {
		return nil, ErrNotFound
	}
	repository, ok := s.Repository.(EditorialRepository)
	if !ok {
		return nil, ErrInvalid
	}
	return repository.ListEvents(ctx, actor.TenantID, versionID)
}

func validateListFilter(filter ListFilter) error {
	if filter.Market != "" && !marketPattern.MatchString(filter.Market) ||
		filter.Locale != "" && !localePattern.MatchString(filter.Locale) ||
		filter.Service != "" && !publicIdentifierPattern.MatchString(filter.Service) ||
		filter.Region != "" && !publicIdentifierPattern.MatchString(filter.Region) {
		return ErrInvalid
	}
	if filter.Status != "" {
		switch filter.Status {
		case StatusDraft, StatusSubmitted, StatusApproved, StatusRejected, StatusScheduled,
			StatusPublished, StatusUnpublished, StatusRetired, StatusCancelled:
		default:
			return ErrInvalid
		}
	}
	return nil
}

func editorialFilterDigest(filter ListFilter) string {
	raw, _ := json.Marshal(filter)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func encodeListCursor(cursor ListCursor) string {
	raw, err := json.Marshal(cursor)
	if err != nil {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(raw)
}

func decodeListCursor(raw string) (ListCursor, error) {
	if raw == "" || len(raw) > 1024 {
		return ListCursor{}, ErrInvalid
	}
	decoded, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return ListCursor{}, ErrInvalid
	}
	var cursor ListCursor
	if err = json.Unmarshal(decoded, &cursor); err != nil ||
		cursor.TenantID == "" || cursor.ActorIdentityID == "" ||
		len(cursor.FilterDigest) != 64 || cursor.CreatedAt.IsZero() ||
		!publicIdentifierPattern.MatchString(cursor.VersionID) {
		return ListCursor{}, ErrInvalid
	}
	return cursor, nil
}

