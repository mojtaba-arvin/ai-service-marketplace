package growthcontent

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"strings"
	"time"
)

const (
	PublicManifestDefaultLimit = 500
	PublicManifestMaxLimit     = 1000
)

type PublicManifestCursor struct {
	Market      string `json:"market"`
	Locale      string `json:"locale"`
	Service     string `json:"service"`
	ServiceSlug string `json:"service_slug"`
	Region      string `json:"region"`
	RegionSlug  string `json:"region_slug"`
	VersionID   string `json:"version_id"`
}

type PublicManifestEntry struct {
	VersionID     string    `json:"version_id"`
	Key           Key       `json:"key"`
	Version       int       `json:"version"`
	ServiceSlug   string    `json:"service_slug"`
	RegionSlug    string    `json:"region_slug"`
	PublishedAt   time.Time `json:"published_at"`
	ContentDigest string    `json:"content_digest"`
}

type PublicManifest struct {
	Market       string                `json:"market"`
	Pages        []PublicManifestEntry `json:"pages"`
	NextCursor   string                `json:"next_cursor,omitempty"`
	ETag         string                `json:"-"`
	CacheControl string                `json:"-"`
}

type PublicManifestRepository interface {
	// ListPublicManifest returns only current published versions that pass the
	// same live eligibility rules as ResolvePublic, in deterministic key order.
	ListPublicManifest(context.Context, string, *PublicManifestCursor, int, time.Time) ([]Version, error)
}

type PublicManifestResolver struct {
	Repository PublicManifestRepository
	Now        func() time.Time
}

func (r PublicManifestResolver) List(ctx context.Context, market, cursor string, limit int) (PublicManifest, error) {
	if r.Repository == nil || !marketPattern.MatchString(market) ||
		limit < 1 || limit > PublicManifestMaxLimit {
		return PublicManifest{}, ErrInvalid
	}
	var after *PublicManifestCursor
	if cursor != "" {
		decoded, err := decodePublicManifestCursor(cursor, market)
		if err != nil {
			return PublicManifest{}, err
		}
		after = &decoded
	}
	now := time.Now().UTC()
	if r.Now != nil {
		now = r.Now().UTC()
	}
	versions, err := r.Repository.ListPublicManifest(ctx, market, after, limit+1, now)
	if err != nil {
		return PublicManifest{}, err
	}
	if len(versions) > limit+1 {
		return PublicManifest{}, ErrInvalid
	}
	hasMore := len(versions) > limit
	if hasMore {
		versions = versions[:limit]
	}
	pages := make([]PublicManifestEntry, 0, len(versions))
	for _, version := range versions {
		page, pageErr := publicPageFromVersion(version, now, nil, "", "")
		if pageErr != nil {
			return PublicManifest{}, pageErr
		}
		if page.Key.Market != market {
			return PublicManifest{}, ErrInvalid
		}
		pages = append(pages, PublicManifestEntry{
			VersionID: page.VersionID, Key: page.Key, Version: page.Version,
			ServiceSlug: page.ServiceSlug, RegionSlug: page.RegionSlug,
			PublishedAt: page.PublishedAt.UTC(), ContentDigest: page.ContentDigest,
		})
	}
	nextCursor := ""
	if hasMore && len(pages) > 0 {
		last := pages[len(pages)-1]
		nextCursor = encodePublicManifestCursor(PublicManifestCursor{
			Market: market, Locale: last.Key.Locale, Service: last.Key.Service,
			ServiceSlug: last.ServiceSlug, Region: last.Key.Region,
			RegionSlug: last.RegionSlug, VersionID: last.VersionID,
		})
		if nextCursor == "" {
			return PublicManifest{}, ErrInvalid
		}
	}
	digestInput := struct {
		Market     string                `json:"market"`
		Pages      []PublicManifestEntry `json:"pages"`
		NextCursor string                `json:"next_cursor,omitempty"`
	}{Market: market, Pages: pages, NextCursor: nextCursor}
	raw, err := json.Marshal(digestInput)
	if err != nil {
		return PublicManifest{}, ErrInvalid
	}
	sum := sha256.Sum256(raw)
	digest := hex.EncodeToString(sum[:])
	return PublicManifest{
		Market: market, Pages: pages, NextCursor: nextCursor,
		ETag: "\"" + digest + "\"", CacheControl: PublicCacheControl,
	}, nil
}

func encodePublicManifestCursor(cursor PublicManifestCursor) string {
	raw, err := json.Marshal(cursor)
	if err != nil {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(raw)
}

func decodePublicManifestCursor(raw, market string) (PublicManifestCursor, error) {
	if raw == "" || len(raw) > 1024 {
		return PublicManifestCursor{}, ErrInvalid
	}
	decoded, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return PublicManifestCursor{}, ErrInvalid
	}
	var cursor PublicManifestCursor
	if err = json.Unmarshal(decoded, &cursor); err != nil ||
		cursor.Market != market || !localePattern.MatchString(cursor.Locale) ||
		!publicIdentifierPattern.MatchString(cursor.Service) ||
		!slugPattern.MatchString(cursor.ServiceSlug) ||
		!publicIdentifierPattern.MatchString(cursor.Region) ||
		!slugPattern.MatchString(cursor.RegionSlug) ||
		!publicIdentifierPattern.MatchString(cursor.VersionID) {
		return PublicManifestCursor{}, ErrInvalid
	}
	return cursor, nil
}

func publicPageFromVersion(version Version, now time.Time, expectedKey *Key, serviceSlug, regionSlug string) (PublicPage, error) {
	if !publicIdentifierPattern.MatchString(version.ID) {
		return PublicPage{}, ErrInvalid
	}
	page := version.Page
	if (expectedKey != nil && (page.Key != *expectedKey || page.ServiceSlug != serviceSlug || page.RegionSlug != regionSlug)) ||
		!page.Eligible(now) {
		return PublicPage{}, ErrNotFound
	}
	if err := Validate(page); err != nil {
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
		if err := json.Unmarshal(structuredData, &value); err != nil {
			return PublicPage{}, ErrInvalid
		}
		canonicalJSON, marshalErr := json.Marshal(value)
		if marshalErr != nil {
			return PublicPage{}, ErrInvalid
		}
		structuredData = canonicalJSON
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
		Title: page.Title, Description: page.Description, StructuredData: structuredData,
		Body: page.Body, PublishedAt: page.PublishedAt.UTC(), ContentDigest: digest,
		ETag: "\"" + digest + "\"", CacheControl: PublicCacheControl,
	}, nil
}

