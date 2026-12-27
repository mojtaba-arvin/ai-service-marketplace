package marketplace

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

var (
	ErrAcademyAssessmentNotFound = errors.New("academy assessment not found")
	ErrAcademyInput = errors.New("invalid academy module or assessment")
	ErrAcademyAttemptConflict = errors.New("assessment idempotency key reused with different content")
	ErrAcademyAttemptLimit = errors.New("assessment attempt limit reached")
)

const (
	academyMaxContentBytes = 1 << 20
	academyMaxQuestions = 100
	academyMaxOptions = 20
	academyMaxIdentifier = 120
)

type AcademyModuleVersionInput struct {
	ID string
	ModuleID string
	Version int64
	Locale string
	Title string
	Content string
	PublishedAt time.Time
	PublishedBy string
}

type AcademyModuleVersion struct {
	ID string `json:"id"`
	ModuleID string `json:"module_id"`
	Version int64 `json:"version"`
	Locale string `json:"locale"`
	Title string `json:"title"`
	Content string `json:"content"`
	ContentDigest string `json:"content_sha256"`
	PublishedAt time.Time `json:"published_at"`
	PublishedBy string `json:"published_by_identity_id"`
}

// BuildAcademyModuleVersion snapshots one immutable, publisher-attributed
// version. Persistence must enforce unique (module, locale, version) and
// append-only storage; this pure builder does not publish or authorize it.
func BuildAcademyModuleVersion(input AcademyModuleVersionInput) (AcademyModuleVersion, error) {
	if !academyIdentifier(input.ID) || !academyIdentifier(input.ModuleID) ||
		input.Version < 1 || !academyIdentifier(input.Locale) ||
		strings.TrimSpace(input.Title) == "" || input.Title != strings.TrimSpace(input.Title) ||
		len(input.Title) > 240 || strings.TrimSpace(input.Content) == "" ||
		len(input.Content) > academyMaxContentBytes || input.PublishedAt.IsZero() ||
		!academyIdentifier(input.PublishedBy) {
		return AcademyModuleVersion{}, ErrAcademyInput
	}
	payload, err := json.Marshal(struct {
		ModuleID string
		Version int64
		Locale string
		Title string
		Content string
	}{input.ModuleID, input.Version, input.Locale, input.Title, input.Content})
	if err != nil {
		return AcademyModuleVersion{}, fmt.Errorf("hash academy module version: %w", err)
	}
	digest := sha256.Sum256(payload)
	return AcademyModuleVersion{
		ID: input.ID, ModuleID: input.ModuleID, Version: input.Version,
		Locale: input.Locale, Title: input.Title, Content: input.Content,
		ContentDigest: hex.EncodeToString(digest[:]),
		PublishedAt: input.PublishedAt.UTC(), PublishedBy: input.PublishedBy,
	}, nil
}

// ValidateAcademyModuleSuccessor requires a new immutable version rather than
// editing a previously published module. It deliberately does not decide
// whether a publisher is authorized to create that version.
func ValidateAcademyModuleSuccessor(previous, next AcademyModuleVersion) error {
	if !academyIdentifier(previous.ID) || !academyIdentifier(next.ID) ||
		!academyIdentifier(previous.ModuleID) || previous.ModuleID != next.ModuleID ||
		!academyIdentifier(previous.Locale) || previous.Locale != next.Locale ||
		previous.Version < 1 || previous.ContentDigest == "" || previous.PublishedAt.IsZero() ||
		next.ID == previous.ID || next.Version != previous.Version+1 ||
		next.ContentDigest == "" || next.PublishedAt.IsZero() || !academyIdentifier(next.PublishedBy) {
		return ErrAcademyInput
	}
	return nil
}

type AcademyAssessmentQuestionInput struct {
	ID string `json:"id"`
	Prompt string `json:"prompt"`
	OptionIDs []string `json:"option_ids"`
	CorrectOptionID string `json:"correct_option_id"`
}

type AcademyAssessmentInput struct {
	ID string
	ModuleID string
	ModuleVersion int64
	Version int64
	SkillIDs []string
	PassThresholdBasisPoints int
	MaxAttempts int
	Questions []AcademyAssessmentQuestionInput
	PublishedAt time.Time
	PublishedBy string
}

type AcademyAssessmentQuestion struct {
	ID string `json:"id"`
	Prompt string `json:"prompt"`
	OptionIDs []string `json:"option_ids"`
}

type AcademyAssessment struct {
	ID string `json:"id"`
	ModuleID string `json:"module_id"`
	ModuleVersion int64 `json:"module_version"`
	Version int64 `json:"version"`
	SkillIDs []string `json:"skill_ids"`
	PassThresholdBasisPoints int `json:"pass_threshold_basis_points"`
	MaxAttempts int `json:"max_attempts"`
	Questions []AcademyAssessmentQuestion `json:"questions"`
	ContentDigest string `json:"content_sha256"`
	PublishedAt time.Time `json:"published_at"`
	PublishedBy string `json:"published_by_identity_id"`
	correctOptionByQuestion map[string]string
}

// BuildAcademyAssessment requires an explicit adopter/owner-configured pass
// threshold. Correct answers remain private to the scoring boundary and are
// never copied into the public question projection.
func BuildAcademyAssessment(input AcademyAssessmentInput) (AcademyAssessment, error) {
	if !academyIdentifier(input.ID) || !academyIdentifier(input.ModuleID) ||
		input.ModuleVersion < 1 || input.Version < 1 ||
		input.PassThresholdBasisPoints < 1 || input.PassThresholdBasisPoints > 10000 ||
		input.MaxAttempts < 1 || len(input.Questions) == 0 ||
		len(input.Questions) > academyMaxQuestions || input.PublishedAt.IsZero() ||
		!academyIdentifier(input.PublishedBy) {
		return AcademyAssessment{}, ErrAcademyInput
	}
	skills, err := academyUniqueIdentifiers(input.SkillIDs, true)
	if err != nil {
		return AcademyAssessment{}, err
	}
	questions := make([]AcademyAssessmentQuestion, 0, len(input.Questions))
	correct := make(map[string]string, len(input.Questions))
	seenQuestions := make(map[string]bool, len(input.Questions))
	for _, question := range input.Questions {
		if !academyIdentifier(question.ID) || seenQuestions[question.ID] ||
			strings.TrimSpace(question.Prompt) == "" || len(question.Prompt) > 4000 ||
			len(question.OptionIDs) < 2 || len(question.OptionIDs) > academyMaxOptions {
			return AcademyAssessment{}, ErrAcademyInput
		}
		seenQuestions[question.ID] = true
		options, optionErr := academyUniqueIdentifiers(question.OptionIDs, true)
		if optionErr != nil || len(options) != len(question.OptionIDs) {
			return AcademyAssessment{}, ErrAcademyInput
		}
		if !containsAcademyID(options, question.CorrectOptionID) {
			return AcademyAssessment{}, ErrAcademyInput
		}
		questions = append(questions, AcademyAssessmentQuestion{
			ID: question.ID, Prompt: question.Prompt, OptionIDs: options,
		})
		correct[question.ID] = question.CorrectOptionID
	}
	payload, err := json.Marshal(struct {
		ID string
		ModuleID string
		ModuleVersion int64
		Version int64
		SkillIDs []string
		PassThresholdBasisPoints int
		MaxAttempts int
		Questions []AcademyAssessmentQuestionInput
	}{input.ID, input.ModuleID, input.ModuleVersion, input.Version, skills,
		input.PassThresholdBasisPoints, input.MaxAttempts, input.Questions})
	if err != nil {
		return AcademyAssessment{}, fmt.Errorf("hash academy assessment: %w", err)
	}
	digest := sha256.Sum256(payload)
	return AcademyAssessment{
		ID: input.ID, ModuleID: input.ModuleID, ModuleVersion: input.ModuleVersion,
		Version: input.Version, SkillIDs: skills,
		PassThresholdBasisPoints: input.PassThresholdBasisPoints,
		MaxAttempts: input.MaxAttempts, Questions: questions,
		ContentDigest: hex.EncodeToString(digest[:]),
		PublishedAt: input.PublishedAt.UTC(), PublishedBy: input.PublishedBy,
		correctOptionByQuestion: correct,
	}, nil
}

type AcademyAttemptInput struct {
	MarketID string
	Locale string
	ID string
	TenantID string
	ProfessionalIdentityID string
	AssessmentID string
	AssessmentVersion int64
	AttemptNumber int
	IdempotencyKey string
	Answers map[string]string
	SubmittedAt time.Time
}

type AcademyAssessmentAttempt struct {
	MarketID string
	Locale string
	ID string
	TenantID string
	ProfessionalIdentityID string
	AssessmentID string
	AssessmentVersion int64
	AttemptNumber int
	IdempotencyKey string
	RequestHash string
	AnswerDigest string
	CorrectCount int
	QuestionCount int
	ScoreBasisPoints int
	Passed bool
	SubmittedAt time.Time
}

// ScoreAcademyAttempt performs deterministic scoring only. The repository
// must serialize attempt-number allocation and idempotency by tenant,
// professional, assessment version; a returned pass is evidence, not an
// automatic Trust qualification or dispatch-eligibility grant.
func ScoreAcademyAttempt(assessment AcademyAssessment, input AcademyAttemptInput, priorAttemptCount int) (AcademyAssessmentAttempt, error) {
	if !academyIdentifier(assessment.ID) || !academyIdentifier(assessment.ModuleID) ||
		assessment.Version < 1 || assessment.ModuleVersion < 1 ||
		assessment.PassThresholdBasisPoints < 1 || assessment.PassThresholdBasisPoints > 10000 ||
		assessment.MaxAttempts < 1 || len(assessment.Questions) == 0 ||
		len(assessment.Questions) > academyMaxQuestions ||
		len(assessment.correctOptionByQuestion) != len(assessment.Questions) ||
		len(assessment.ContentDigest) != 64 ||
		!academyIdentifier(input.ID) || !academyIdentifier(input.TenantID) ||
		!academyIdentifier(input.ProfessionalIdentityID) ||
		input.AssessmentID != assessment.ID || input.AssessmentVersion != assessment.Version ||
		!academyIdentifier(input.IdempotencyKey) || len(input.IdempotencyKey) > 200 ||
		input.AttemptNumber < 1 || input.AttemptNumber > assessment.MaxAttempts ||
		priorAttemptCount < 0 || priorAttemptCount >= assessment.MaxAttempts ||
		input.AttemptNumber != priorAttemptCount+1 || input.SubmittedAt.IsZero() ||
		len(input.Answers) != len(assessment.Questions) {
		if priorAttemptCount >= assessment.MaxAttempts {
			return AcademyAssessmentAttempt{}, ErrAcademyAttemptLimit
		}
		return AcademyAssessmentAttempt{}, ErrAcademyInput
	}
	correctCount := 0
	for _, question := range assessment.Questions {
		answer, ok := input.Answers[question.ID]
		if !ok || !containsAcademyID(question.OptionIDs, answer) {
			return AcademyAssessmentAttempt{}, ErrAcademyInput
		}
		if answer == assessment.correctOptionByQuestion[question.ID] {
			correctCount++
		}
	}
	answerPayload, err := json.Marshal(struct {
		AssessmentID string
		AssessmentVersion int64
		Answers map[string]string
	}{assessment.ID, assessment.Version, input.Answers})
	if err != nil {
		return AcademyAssessmentAttempt{}, fmt.Errorf("hash academy answers: %w", err)
	}
	answerDigest := sha256.Sum256(answerPayload)
	requestPayload, err := json.Marshal(struct {
		TenantID string
		ProfessionalIdentityID string
		MarketID string
		Locale string
		AssessmentID string
		AssessmentVersion int64
		AssessmentDigest string
		AttemptNumber int
		IdempotencyKey string
		AnswerDigest string
	}{input.TenantID, input.ProfessionalIdentityID, input.MarketID, input.Locale, assessment.ID, assessment.Version,
		assessment.ContentDigest, input.AttemptNumber, input.IdempotencyKey, hex.EncodeToString(answerDigest[:])})
	if err != nil {
		return AcademyAssessmentAttempt{}, fmt.Errorf("hash academy attempt: %w", err)
	}
	requestDigest := sha256.Sum256(requestPayload)
	score := correctCount * 10000 / len(assessment.Questions)
	return AcademyAssessmentAttempt{
		ID: input.ID, TenantID: input.TenantID, MarketID: input.MarketID, Locale: input.Locale,
		ProfessionalIdentityID: input.ProfessionalIdentityID,
		AssessmentID: assessment.ID, AssessmentVersion: assessment.Version,
		AttemptNumber: input.AttemptNumber, IdempotencyKey: input.IdempotencyKey,
		RequestHash: hex.EncodeToString(requestDigest[:]),
		AnswerDigest: hex.EncodeToString(answerDigest[:]),
		CorrectCount: correctCount, QuestionCount: len(assessment.Questions),
		ScoreBasisPoints: score, Passed: score >= assessment.PassThresholdBasisPoints,
		SubmittedAt: input.SubmittedAt.UTC(),
	}, nil
}

func CheckAcademyAttemptIdempotency(existing, candidate AcademyAssessmentAttempt) error {
	if existing.IdempotencyKey != candidate.IdempotencyKey ||
		existing.AttemptNumber != candidate.AttemptNumber ||
		existing.RequestHash != candidate.RequestHash {
		return ErrAcademyAttemptConflict
	}
	return nil
}

func academyIdentifier(value string) bool {
	return value != "" && value == strings.TrimSpace(value) && len(value) <= academyMaxIdentifier
}

func academyUniqueIdentifiers(values []string, required bool) ([]string, error) {
	if required && len(values) == 0 {
		return nil, ErrAcademyInput
	}
	result := append([]string(nil), values...)
	seen := make(map[string]bool, len(result))
	for _, value := range result {
		if !academyIdentifier(value) || seen[value] {
			return nil, ErrAcademyInput
		}
		seen[value] = true
	}
	sort.Strings(result)
	return result, nil
}

func containsAcademyID(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}
	return false
}
