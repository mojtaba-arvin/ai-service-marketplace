package marketplace

import (
	"errors"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func academyTestAssessment(t *testing.T) AcademyAssessment {
	t.Helper()
	assessment, err := BuildAcademyAssessment(AcademyAssessmentInput{
		ID: "assessment-1", ModuleID: "module-1", ModuleVersion: 1, Version: 1,
		SkillIDs: []string{"skill-b", "skill-a"},
		PassThresholdBasisPoints: 6667, MaxAttempts: 3,
		PublishedAt: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC),
		PublishedBy: "publisher-1",
		Questions: []AcademyAssessmentQuestionInput{
			{ID: "q-1", Prompt: "Choose one", OptionIDs: []string{"a", "b"}, CorrectOptionID: "a"},
			{ID: "q-2", Prompt: "Choose two", OptionIDs: []string{"c", "d"}, CorrectOptionID: "d"},
			{ID: "q-3", Prompt: "Choose three", OptionIDs: []string{"e", "f"}, CorrectOptionID: "e"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return assessment
}

func TestAcademyModuleVersionsAreImmutableSuccessors(t *testing.T) {
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	first, err := BuildAcademyModuleVersion(AcademyModuleVersionInput{
		ID: "module-v1", ModuleID: "module-1", Version: 1, Locale: "en",
		Title: "Safety basics", Content: "Version one", PublishedAt: now, PublishedBy: "publisher-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	next, err := BuildAcademyModuleVersion(AcademyModuleVersionInput{
		ID: "module-v2", ModuleID: "module-1", Version: 2, Locale: "en",
		Title: "Safety basics", Content: "Version two", PublishedAt: now.Add(time.Hour), PublishedBy: "publisher-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := ValidateAcademyModuleSuccessor(first, next); err != nil {
		t.Fatalf("valid immutable successor rejected: %v", err)
	}
	if first.Content != "Version one" || first.Version != 1 || first.ContentDigest == next.ContentDigest {
		t.Fatal("creating a successor mutated or failed to distinguish the prior version")
	}
	next.Version = 3
	if !errors.Is(ValidateAcademyModuleSuccessor(first, next), ErrAcademyInput) {
		t.Fatal("non-sequential module version accepted")
	}
}

func TestAcademyAssessmentRequiresExplicitThresholdAndValidVersionedQuestions(t *testing.T) {
	input := AcademyAssessmentInput{
		ID: "assessment-1", ModuleID: "module-1", ModuleVersion: 1, Version: 1,
		SkillIDs: []string{"skill-a"}, PassThresholdBasisPoints: 7000, MaxAttempts: 2,
		PublishedAt: time.Now().UTC(), PublishedBy: "publisher-1",
		Questions: []AcademyAssessmentQuestionInput{
			{ID: "q-1", Prompt: "Question", OptionIDs: []string{"a", "b"}, CorrectOptionID: "a"},
		},
	}
	if _, err := BuildAcademyAssessment(input); err != nil {
		t.Fatal(err)
	}
	input.PassThresholdBasisPoints = 0
	if _, err := BuildAcademyAssessment(input); !errors.Is(err, ErrAcademyInput) {
		t.Fatal("missing threshold must fail closed")
	}
	input.PassThresholdBasisPoints = 7000
	input.Questions[0].CorrectOptionID = "unknown"
	if _, err := BuildAcademyAssessment(input); !errors.Is(err, ErrAcademyInput) {
		t.Fatal("unknown correct option accepted")
	}
}

func TestAcademyScoringIsDeterministicAndDoesNotExposeAnswers(t *testing.T) {
	assessment := academyTestAssessment(t)
	input := AcademyAttemptInput{
		ID: "attempt-1", TenantID: "tenant-1", ProfessionalIdentityID: "professional-1",
		AssessmentID: assessment.ID, AssessmentVersion: assessment.Version,
		AttemptNumber: 1, IdempotencyKey: "attempt-key-1",
		Answers: map[string]string{"q-1": "a", "q-2": "d", "q-3": "f"},
		SubmittedAt: time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC),
	}
	attempt, err := ScoreAcademyAttempt(assessment, input, 0)
	if err != nil {
		t.Fatal(err)
	}
	if attempt.CorrectCount != 2 || attempt.QuestionCount != 3 ||
		attempt.ScoreBasisPoints != 6666 || attempt.Passed {
		t.Fatalf("unexpected deterministic score: %#v", attempt)
	}
	if len(attempt.AnswerDigest) != 64 || attempt.RequestHash == "" {
		t.Fatalf("attempt provenance digest missing: %#v", attempt)
	}
}

func TestAcademyAttemptReplayAndChangedPayloadConflict(t *testing.T) {
	assessment := academyTestAssessment(t)
	input := AcademyAttemptInput{
		ID: "attempt-1", TenantID: "tenant-1", ProfessionalIdentityID: "professional-1",
		AssessmentID: assessment.ID, AssessmentVersion: assessment.Version,
		AttemptNumber: 1, IdempotencyKey: "attempt-key-1",
		Answers: map[string]string{"q-1": "a", "q-2": "d", "q-3": "e"},
		SubmittedAt: time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC),
	}
	first, err := ScoreAcademyAttempt(assessment, input, 0)
	if err != nil {
		t.Fatal(err)
	}
	replayInput := input
	replayInput.ID = "attempt-candidate"
	replayInput.SubmittedAt = input.SubmittedAt.Add(time.Hour)
	replay, err := ScoreAcademyAttempt(assessment, replayInput, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := CheckAcademyAttemptIdempotency(first, replay); err != nil {
		t.Fatalf("same request did not replay: %v", err)
	}
	replayInput.Answers = map[string]string{"q-1": "b", "q-2": "d", "q-3": "e"}
	changed, err := ScoreAcademyAttempt(assessment, replayInput, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !errors.Is(CheckAcademyAttemptIdempotency(first, changed), ErrAcademyAttemptConflict) {
		t.Fatal("changed answer payload did not conflict")
	}
	replayInput = input
	replayInput.ID = "attempt-two"
	replayInput.AttemptNumber = 2
	replayInput.SubmittedAt = input.SubmittedAt.Add(2 * time.Hour)
	secondAttempt, err := ScoreAcademyAttempt(assessment, replayInput, 1)
	if err != nil {
		t.Fatal(err)
	}
	if !errors.Is(CheckAcademyAttemptIdempotency(first, secondAttempt), ErrAcademyAttemptConflict) {
		t.Fatal("same key reused for a different attempt number did not conflict")
	}
}

func TestAcademyAttemptLimitAndInvalidAnswersFailClosed(t *testing.T) {
	assessment := academyTestAssessment(t)
	input := AcademyAttemptInput{
		ID: "attempt-1", TenantID: "tenant-1", ProfessionalIdentityID: "professional-1",
		AssessmentID: assessment.ID, AssessmentVersion: assessment.Version,
		AttemptNumber: 1, IdempotencyKey: "attempt-key-1",
		Answers: map[string]string{"q-1": "a", "q-2": "d", "q-3": "e"},
		SubmittedAt: time.Now().UTC(),
	}
	if _, err := ScoreAcademyAttempt(assessment, input, assessment.MaxAttempts); !errors.Is(err, ErrAcademyAttemptLimit) {
		t.Fatalf("attempt limit not enforced: %v", err)
	}
	input.Answers["q-unknown"] = "x"
	if _, err := ScoreAcademyAttempt(assessment, input, 0); !errors.Is(err, ErrAcademyInput) {
		t.Fatalf("unknown question accepted: %v", err)
	}
}


func TestAcademyLearnerProjectionNeverSerializesCorrectOptionField(t *testing.T) {
	assessment := academyTestAssessment(t)
	raw, err := json.Marshal(assessment)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "correct_option_id") || strings.Contains(string(raw), "correctOptionByQuestion") {
		t.Fatalf("learner projection exposed private answer-key fields: %s", raw)
	}
}

func TestAcademyAttemptIdempotencyBindsMarketAndLocale(t *testing.T) {
	assessment := academyTestAssessment(t)
	input := AcademyAttemptInput{
		ID: "attempt-1", TenantID: "tenant-1", ProfessionalIdentityID: "professional-1",
		AssessmentID: assessment.ID, AssessmentVersion: assessment.Version,
		MarketID: "OM", Locale: "en-OM", AttemptNumber: 1, IdempotencyKey: "attempt-key-1",
		Answers: map[string]string{"q-1": "a", "q-2": "d", "q-3": "e"},
		SubmittedAt: time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC),
	}
	first, err := ScoreAcademyAttempt(assessment, input, 0)
	if err != nil {
		t.Fatal(err)
	}
	input.ID = "attempt-replay"
	input.Locale = "ar-OM"
	replay, err := ScoreAcademyAttempt(assessment, input, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !errors.Is(CheckAcademyAttemptIdempotency(first, replay), ErrAcademyAttemptConflict) {
		t.Fatal("same idempotency key was accepted across a different locale")
	}
}
