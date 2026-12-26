package marketplace

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/trust/verification"
)

var (
	ErrTrustEvidenceUnavailable = errors.New("private trust evidence storage is unavailable")
	ErrTrustEvidenceInvalid = errors.New("provider evidence is invalid")
)

type stagedCredentialEvidence struct {
	ID string
	MediaType string
	SizeBytes int64
}

type privateCredentialEvidenceAdapter struct {
	inner verification.Adapter
	evidence *EvidenceService
	staged *stagedCredentialEvidence
}

func (a *privateCredentialEvidenceAdapter) Check(ctx context.Context, request verification.Request) (verification.ProviderResult, error) {
	if a == nil || a.inner == nil || a.evidence == nil || a.staged == nil {
		return verification.ProviderResult{}, ErrTrustEvidenceUnavailable
	}
	result, err := a.inner.Check(ctx, request)
	if err != nil {
		zeroEvidenceBytes(result.EvidenceBytes)
		return verification.ProviderResult{}, err
	}
	if len(result.EvidenceBytes) == 0 {
		return verification.ProviderResult{}, ErrTrustEvidenceInvalid
	}
	staged, err := a.evidence.storeTrustCredentialEvidence(ctx, result.EvidenceBytes)
	if err != nil {
		zeroEvidenceBytes(result.EvidenceBytes)
		return verification.ProviderResult{}, err
	}
	result.EvidenceRef = "private://trust/credential-evidence/" + staged.ID
	zeroEvidenceBytes(result.EvidenceBytes)
	result.EvidenceBytes = nil
	*a.staged = staged
	return result, nil
}

func (s *EvidenceService) storeTrustCredentialEvidence(ctx context.Context, raw []byte) (stagedCredentialEvidence, error) {
	if s == nil || s.Storage == nil || s.Scanner == nil || s.MaxBytes <= 0 ||
		s.ActiveKeyID == "" || len(s.Keys[s.ActiveKeyID]) == 0 {
		return stagedCredentialEvidence{}, ErrTrustEvidenceUnavailable
	}
	if len(raw) == 0 || int64(len(raw)) > s.MaxBytes {
		return stagedCredentialEvidence{}, ErrTrustEvidenceInvalid
	}
	mediaType := http.DetectContentType(raw)
	allowed := false
	for _, candidate := range s.AllowedMediaType {
		if strings.EqualFold(candidate, mediaType) {
			allowed = true
			break
		}
	}
	if !allowed {
		return stagedCredentialEvidence{}, ErrTrustEvidenceInvalid
	}
	if err := s.scan(ctx, raw); err != nil {
		return stagedCredentialEvidence{}, err
	}
	id, err := newID()
	if err != nil {
		return stagedCredentialEvidence{}, err
	}
	ciphertext, err := s.encrypt(id, mediaType, raw)
	if err != nil {
		return stagedCredentialEvidence{}, err
	}
	if err := s.Storage.Put(ctx, id, ciphertext); err != nil {
		return stagedCredentialEvidence{}, err
	}
	return stagedCredentialEvidence{ID: id, MediaType: mediaType, SizeBytes: int64(len(raw))}, nil
}

func (s *EvidenceService) deleteStagedTrustCredentialEvidence(ctx context.Context, id string) error {
	if s == nil || s.Storage == nil || id == "" {
		return ErrTrustEvidenceUnavailable
	}
	return s.Storage.Delete(ctx, id)
}

func zeroEvidenceBytes(value []byte) {
	for i := range value {
		value[i] = 0
	}
}
