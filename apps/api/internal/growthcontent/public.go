package growthcontent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"
)

const PublicCacheControl = "public, max-age=0, must-revalidate"

var publicIdentifierPattern = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9._:-]{0,119}$")

type PublicContentRepository interface {
	// ResolvePublic must perform exact-key lookup, recheck current catalog and
	// market eligibility, and fail closed if more than one tenant can publish
	// the same public key.
	ResolvePublic(context.Context, Key, string, string, time.Time) (Version, error)
}

type PublicPage struct {
	VersionID      string          `json:"version_id"`
	Key            Key             `json:"key"`
	Version        int             `json:"version"`
	ServiceSlug    string          `json:"service_slug"`
	RegionSlug     string          `json:"region_slug"`
	Title          string          `json:"title"`
	Description    string          `json:"description"`
	StructuredData json.RawMessage `json:"structured_data,omitempty"`
	Body           string          `json:"body"`
	PublishedAt    time.Time       `json:"published_at"`
	ContentDigest  string          `json:"content_digest"`
	ETag           string          `json:"-"`
	CacheControl   string          `json:"-"`
}

type PublicResolver struct {
	Repository PublicContentRepository
	Now        func() time.Time
}

func (r PublicResolver) Resolve(ctx context.Context, key Key, serviceSlug, regionSlug string) (PublicPage, error) {
	if r.Repository == nil || !marketPattern.MatchString(key.Market) ||
		!localePattern.MatchString(key.Locale) || !publicIdentifierPattern.MatchString(key.Service) ||
		!publicIdentifierPattern.MatchString(key.Region) || !slugPattern.MatchString(serviceSlug) ||
		!slugPattern.MatchString(regionSlug) {
		return PublicPage{}, ErrInvalid
	}
	now := time.Now().UTC()
	if r.Now != nil {
		now = r.Now().UTC()
	}
	version, err := r.Repository.ResolvePublic(ctx, key, serviceSlug, regionSlug, now)
	page := version.Page
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return PublicPage{}, ErrNotFound
		}
		return PublicPage{}, err
	}
	if page.Key != key || page.ServiceSlug != serviceSlug || page.RegionSlug != regionSlug ||
		!page.Eligible(now) {
		return PublicPage{}, ErrNotFound
	}
	if err = Validate(page); err != nil {
		return PublicPage{}, err
	}
	// Public content is plain text, not trusted HTML. Keep markup out of the
	// response and canonicalize structured JSON so script terminators are escaped.
	plainText := strings.ToLower(page.Title + page.Description + page.Body)
	if strings.ContainsAny(plainText, "<>") || strings.Contains(plainText, "](") ||
		strings.Contains(plainText, "![") || strings.Contains(plainText, "javascript:") {
		return PublicPage{}, ErrInvalid
	}
	structuredData := append(json.RawMessage(nil), page.StructuredData...)
	if len(structuredData) > 0 {
		var value any
		if err = json.Unmarshal(structuredData, &value); err != nil {
			return PublicPage{}, ErrInvalid
		}
		structuredData, err = json.Marshal(value)
		if err != nil {
			return PublicPage{}, ErrInvalid
		}
		structuredText := strings.ToLower(string(structuredData))
		if strings.Contains(structuredText, "javascript:") || strings.Contains(structuredText, "vbscript:") || strings.Contains(structuredText, "data:") {
			return PublicPage{}, ErrInvalid
		}
	}
	digestInput := struct {
		Key            Key             `json:"key"`
		Version        int             `json:"version"`
		ServiceSlug    string          `json:"service_slug"`
		RegionSlug     string          `json:"region_slug"`
		Title          string          `json:"title"`
		Description    string          `json:"description"`
		StructuredData json.RawMessage `json:"structured_data,omitempty"`
		Body           string          `json:"body"`
		PublishedAt    time.Time       `json:"published_at"`
	}{
		Key: page.Key, Version: page.Version, ServiceSlug: page.ServiceSlug,
		RegionSlug: page.RegionSlug, Title: page.Title, Description: page.Description,
		StructuredData: structuredData, Body: page.Body, PublishedAt: page.PublishedAt.UTC(),
	}
	raw, err := json.Marshal(digestInput)
	if err != nil {
		return PublicPage{}, ErrInvalid
	}
	sum := sha256.Sum256(raw)
	digest := hex.EncodeToString(sum[:])
	return PublicPage{
		VersionID: version.ID, Key: page.Key, Version: page.Version,
		ServiceSlug: page.ServiceSlug, RegionSlug: page.RegionSlug,
		Title: page.Title, Description: page.Description,
		StructuredData: structuredData,
		Body: page.Body, PublishedAt: page.PublishedAt.UTC(),
		ContentDigest: digest, ETag: "\"" + digest + "\"",
		CacheControl: PublicCacheControl,
	}, nil
}

