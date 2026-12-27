package marketplace

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/trust/verification"
)

var ErrAcademyAssessmentEvidenceUnavailable = errors.New("passed Academy assessment evidence is unavailable for this Trust scope")

type academyAssessmentAdapter struct {
	DB *pgxpool.Pool
}

func NewAcademyAssessmentAdapter(db *pgxpool.Pool) verification.Adapter {
	return academyAssessmentAdapter{DB: db}
}

func academyAttemptCredentialKey(attemptID, tenantID, subjectID, marketID, locale, categoryID string) string {
	sum := sha256.Sum256([]byte(strings.Join([]string{tenantID, subjectID, marketID, locale, categoryID}, "\x00")))
	return "academy-attempt:" + attemptID + ":" + hex.EncodeToString(sum[:16])
}

type academyAssessmentEvidence struct {
	SchemaVersion int `json:"schema_version"`
	Source string `json:"source"`
	TenantID string `json:"tenant_id"`
	ProfessionalIdentityID string `json:"professional_identity_id"`
	MarketID string `json:"market_id"`
	Locale string `json:"locale"`
	CategoryID string `json:"category_id"`
	AttemptID string `json:"attempt_id"`
	AttemptNumber int `json:"attempt_number"`
	AssessmentID string `json:"assessment_id"`
	AssessmentVersion int64 `json:"assessment_version"`
	AssessmentContentSHA256 string `json:"assessment_content_sha256"`
	PassThresholdBasisPoints int `json:"pass_threshold_basis_points"`
	CorrectCount int `json:"correct_count"`
	QuestionCount int `json:"question_count"`
	ScoreBasisPoints int `json:"score_basis_points"`
	AnswerSHA256 string `json:"answer_sha256"`
	RequestSHA256 string `json:"request_sha256"`
	ModuleID string `json:"module_id"`
	ModuleLocale string `json:"module_locale"`
	ModuleVersion int64 `json:"module_version"`
	ModuleContentSHA256 string `json:"module_content_sha256"`
	AssessmentPublishedAt string `json:"assessment_published_at"`
	AssessmentPublishedBy string `json:"assessment_published_by_identity_id"`
	ModulePublishedAt string `json:"module_published_at"`
	ModulePublishedBy string `json:"module_published_by_identity_id"`
	SubmittedAt string `json:"submitted_at"`
	TrustPolicyVersion string `json:"trust_policy_version"`
	ServiceRisk string `json:"service_risk"`
	CheckID string `json:"check_id"`
}

func (a academyAssessmentAdapter) Check(ctx context.Context, request verification.Request) (verification.ProviderResult, error) {
	if a.DB == nil || request.TenantRef == "" || request.SubjectRef == "" ||
		request.MarketID == "" || request.Locale == "" || request.CategoryID == "" ||
		request.CheckID != verification.AcademyCheckID(request.CategoryID) ||
		request.PolicyVersion == "" || request.ServiceRisk == "" || request.CheckedAt.IsZero() {
		return verification.ProviderResult{}, verification.ErrInvalidProviderResult
	}
	parts := strings.Split(request.IdempotencyKey, ":")
	if len(parts) != 3 || parts[0] != "academy-attempt" ||
		len(parts[1]) != 32 || len(parts[2]) != 32 {
		return verification.ProviderResult{}, verification.ErrInvalidProviderResult
	}
	for _, char := range parts[1] + parts[2] {
		if !((char >= '0' && char <= '9') || (char >= 'a' && char <= 'f')) {
			return verification.ProviderResult{}, verification.ErrInvalidProviderResult
		}
	}
	expectedKey := academyAttemptCredentialKey(parts[1], request.TenantRef, request.SubjectRef, request.MarketID, request.Locale, request.CategoryID)
	if parts[2] != strings.TrimPrefix(expectedKey, "academy-attempt:"+parts[1]+":") {
		return verification.ProviderResult{}, verification.ErrInvalidProviderResult
	}

	var evidence academyAssessmentEvidence
	var assessmentPublishedAt, modulePublishedAt, submittedAt time.Time
	err := a.DB.QueryRow(ctx, `
		SELECT
			a.id,a.tenant_id,a.professional_identity_id,a.market_code,a.locale,a.attempt_number,
			a.assessment_id,a.assessment_version,a.assessment_content_sha256,
			a.pass_threshold_basis_points,a.correct_count,a.question_count,a.score_basis_points,
			a.answer_sha256,a.request_sha256,a.submitted_at,
			ass.module_id,ass.module_locale,ass.module_version,ass.published_at,
			ass.published_by_identity_id,mv.content_sha256,mv.published_at,mv.published_by_identity_id
		FROM academy_attempts a
		JOIN academy_assessments ass
		  ON ass.tenant_id=a.tenant_id AND ass.id=a.assessment_id AND ass.version=a.assessment_version
		JOIN academy_module_versions mv
		  ON mv.tenant_id=ass.tenant_id AND mv.module_id=ass.module_id
		 AND mv.locale=ass.module_locale AND mv.version=ass.module_version
		JOIN academy_assessment_skills skill
		  ON skill.tenant_id=ass.tenant_id AND skill.assessment_id=ass.id
		 AND skill.assessment_version=ass.version AND skill.category_id=$4
		WHERE a.id=$1 AND a.tenant_id=$2 AND a.professional_identity_id=$3
		  AND a.passed=true AND a.score_basis_points >= a.pass_threshold_basis_points
		  AND a.pass_threshold_basis_points=ass.pass_threshold_basis_points
		  AND a.assessment_content_sha256=ass.content_sha256
		  AND a.submitted_at <= $5 AND ass.published_at <= $5 AND mv.published_at <= $5
		  AND a.submitted_at >= ass.published_at AND a.submitted_at >= mv.published_at
		  AND a.market_code=$6 AND a.locale=$7
		  AND a.question_count=(
			SELECT count(*) FROM academy_assessment_questions q
			WHERE q.tenant_id=a.tenant_id AND q.assessment_id=a.assessment_id
			  AND q.assessment_version=a.assessment_version
		  )
	`, parts[1], request.TenantRef, request.SubjectRef, request.CategoryID, request.CheckedAt.UTC(),request.MarketID,request.Locale).Scan(
		&evidence.AttemptID,&evidence.TenantID,&evidence.ProfessionalIdentityID,&evidence.MarketID,&evidence.Locale,&evidence.AttemptNumber,
		&evidence.AssessmentID,&evidence.AssessmentVersion,&evidence.AssessmentContentSHA256,
		&evidence.PassThresholdBasisPoints,&evidence.CorrectCount,&evidence.QuestionCount,&evidence.ScoreBasisPoints,
		&evidence.AnswerSHA256,&evidence.RequestSHA256,&submittedAt,
		&evidence.ModuleID,&evidence.ModuleLocale,&evidence.ModuleVersion,&assessmentPublishedAt,
		&evidence.AssessmentPublishedBy,&evidence.ModuleContentSHA256,&modulePublishedAt,&evidence.ModulePublishedBy,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return verification.ProviderResult{}, ErrAcademyAssessmentEvidenceUnavailable
	}
	if err != nil {
		return verification.ProviderResult{}, fmt.Errorf("load passed Academy evidence: %w", err)
	}

	evidence.SchemaVersion = 1
	evidence.Source = "professional-academy"
	evidence.CategoryID = request.CategoryID
	evidence.AssessmentPublishedAt = assessmentPublishedAt.UTC().Format(time.RFC3339Nano)
	evidence.ModulePublishedAt = modulePublishedAt.UTC().Format(time.RFC3339Nano)
	evidence.SubmittedAt = submittedAt.UTC().Format(time.RFC3339Nano)
	evidence.TrustPolicyVersion = request.PolicyVersion
	evidence.ServiceRisk = request.ServiceRisk
	evidence.CheckID = request.CheckID

	raw, err := json.Marshal(evidence)
	if err != nil {
		return verification.ProviderResult{}, err
	}
	digest := strings.TrimPrefix(expectedKey, "academy-attempt:"+parts[1]+":")
	return verification.ProviderResult{
		Outcome: verification.OutcomeClear,
		ProviderReference: "academy-assessment:" + parts[1] + ":" + digest,
		CheckedAt: request.CheckedAt.UTC(),
		EvidenceBytes: raw,
	}, nil
}
