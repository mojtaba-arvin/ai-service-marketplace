package marketplace

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/trust/verification"
)


func academyValidDBID(value string) bool {
	if len(value) != 32 { return false }
	for _, r := range value {
		if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'f')) { return false }
	}
	return true
}

func academyValidLocale(value string) bool {
	parts := strings.Split(value, "-")
	if len(parts) < 1 || len(parts) > 2 || len(parts[0]) < 2 || len(parts[0]) > 3 { return false }
	for _, r := range parts[0] { if r < 'a' || r > 'z' { return false } }
	if len(parts) == 2 {
		if len(parts[1]) != 2 { return false }
		for _, r := range parts[1] { if r < 'A' || r > 'Z' { return false } }
	}
	return true
}

func academyValidMarketCode(value string) bool {
	if len(value) < 2 || len(value) > 8 { return false }
	for _, r := range value { if r < 'A' || r > 'Z' { return false } }
	return true
}

type AcademyModulePublishRequest struct {
	ModuleID string `json:"module_id,omitempty"`
	Locale string `json:"locale"`
	Title string `json:"title"`
	Content string `json:"content"`
}

type AcademyAssessmentPublishRequest struct {
	AssessmentID string `json:"assessment_id,omitempty"`
	ModuleID string `json:"module_id"`
	ModuleLocale string `json:"module_locale"`
	ModuleVersion int64 `json:"module_version"`
	SkillIDs []string `json:"skill_ids"`
	PassThresholdBasisPoints int `json:"pass_threshold_basis_points"`
	MaxAttempts int `json:"max_attempts"`
	Questions []AcademyAssessmentQuestionInput `json:"questions"`
}

type AcademyAttemptSubmission struct {
	MarketID string `json:"market_id"`
	Locale string `json:"locale"`
	Answers map[string]string `json:"answers"`
}

type AcademyAttemptResult struct {
	ID string `json:"id"`
	AssessmentID string `json:"assessment_id"`
	AssessmentVersion int64 `json:"assessment_version"`
	AttemptNumber int `json:"attempt_number"`
	CorrectCount int `json:"correct_count"`
	QuestionCount int `json:"question_count"`
	ScoreBasisPoints int `json:"score_basis_points"`
	Passed bool `json:"passed"`
	SubmittedAt time.Time `json:"submitted_at"`
	Replayed bool `json:"replayed"`
	TrustEvidenceStatus string `json:"trust_evidence_status"`
	TrustCredentialIDs []string `json:"trust_credential_ids,omitempty"`
}

type AcademyAssessmentProjection struct {
	Module AcademyModuleVersion `json:"module"`
	Assessment AcademyAssessment `json:"assessment"`
}

func (s *Store) PublishAcademyModuleVersion(ctx context.Context, actor Actor, input AcademyModulePublishRequest) (AcademyModuleVersion, error) {
	if s == nil || s.DB == nil || actor.Role != RoleOperator || actor.SubjectID == "" || actor.TenantID == "" ||
		strings.TrimSpace(input.Locale) != input.Locale || !academyValidLocale(input.Locale) || strings.TrimSpace(input.Title) != input.Title ||
		strings.TrimSpace(input.Content) != input.Content {
		return AcademyModuleVersion{}, ErrAcademyInput
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil { return AcademyModuleVersion{}, err }
	defer tx.Rollback(ctx)
	if err = authorizeOperatorTx(ctx, tx, actor, Resource{TenantID: actor.TenantID}, ActionAcademyPublish); err != nil {
		return AcademyModuleVersion{}, err
	}
	if input.ModuleID != "" && (!academyValidDBID(input.ModuleID) || strings.TrimSpace(input.ModuleID) != input.ModuleID) { return AcademyModuleVersion{}, ErrAcademyInput }
	moduleID := strings.TrimSpace(input.ModuleID)
	if moduleID == "" {
		moduleID, err = newID()
		if err != nil { return AcademyModuleVersion{}, err }
		if _, err = tx.Exec(ctx, `INSERT INTO academy_modules(tenant_id,id,created_by_identity_id) VALUES($1,$2,$3)`, actor.TenantID, moduleID, actor.SubjectID); err != nil {
			return AcademyModuleVersion{}, err
		}
	} else {
		var createdBy string
		if err = tx.QueryRow(ctx, `SELECT created_by_identity_id FROM academy_modules WHERE tenant_id=$1 AND id=$2 FOR UPDATE`, actor.TenantID, moduleID).Scan(&createdBy); err != nil {
			if errors.Is(err, pgx.ErrNoRows) { return AcademyModuleVersion{}, ErrAcademyInput }
			return AcademyModuleVersion{}, err
		}
	}
	lockKey := fmt.Sprintf("academy-module:%s:%s:%s", actor.TenantID, moduleID, input.Locale)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, lockKey); err != nil { return AcademyModuleVersion{}, err }
	var version int64
	err = tx.QueryRow(ctx, `SELECT COALESCE(max(version),0) FROM academy_module_versions WHERE tenant_id=$1 AND module_id=$2 AND locale=$3`, actor.TenantID, moduleID, input.Locale).Scan(&version)
	if err != nil { return AcademyModuleVersion{}, err }
	version++
	id, err := newID()
	if err != nil { return AcademyModuleVersion{}, err }
	now := time.Now().UTC()
	module, err := BuildAcademyModuleVersion(AcademyModuleVersionInput{
		ID:id, ModuleID:moduleID, Version:version, Locale:input.Locale, Title:input.Title,
		Content:input.Content, PublishedAt:now, PublishedBy:actor.SubjectID,
	})
	if err != nil { return AcademyModuleVersion{}, err }
	if _, err = tx.Exec(ctx, `
		INSERT INTO academy_module_versions(tenant_id,id,module_id,version,locale,title,content,content_sha256,published_at,published_by_identity_id)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
	`, actor.TenantID,module.ID,module.ModuleID,module.Version,module.Locale,module.Title,module.Content,module.ContentDigest,module.PublishedAt,module.PublishedBy); err != nil {
		return AcademyModuleVersion{}, err
	}
	if err = tx.Commit(ctx); err != nil { return AcademyModuleVersion{}, err }
	return module,nil
}

func (s *Store) PublishAcademyAssessment(ctx context.Context, actor Actor, input AcademyAssessmentPublishRequest) (AcademyAssessment, error) {
	if s == nil || s.DB == nil || actor.Role != RoleOperator || actor.SubjectID == "" || actor.TenantID == "" ||
		strings.TrimSpace(input.ModuleID) != input.ModuleID || !academyValidDBID(input.ModuleID) || strings.TrimSpace(input.ModuleLocale) != input.ModuleLocale || !academyValidLocale(input.ModuleLocale) ||
		input.ModuleVersion < 1 {
		return AcademyAssessment{}, ErrAcademyInput
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil { return AcademyAssessment{}, err }
	defer tx.Rollback(ctx)
	if err = authorizeOperatorTx(ctx, tx, actor, Resource{TenantID:actor.TenantID}, ActionAcademyPublish); err != nil {
		return AcademyAssessment{}, err
	}
	var moduleID, moduleLocale string
	var moduleVersion int64
	if err = tx.QueryRow(ctx, `
		SELECT module_id,locale,version FROM academy_module_versions
		WHERE tenant_id=$1 AND module_id=$2 AND locale=$3 AND version=$4
		FOR SHARE
	`,actor.TenantID,input.ModuleID,input.ModuleLocale,input.ModuleVersion).Scan(&moduleID,&moduleLocale,&moduleVersion); err != nil {
		if errors.Is(err,pgx.ErrNoRows) { return AcademyAssessment{},ErrAcademyInput }
		return AcademyAssessment{},err
	}
	if input.AssessmentID != "" && (!academyValidDBID(input.AssessmentID) || strings.TrimSpace(input.AssessmentID) != input.AssessmentID) { return AcademyAssessment{}, ErrAcademyInput }
	assessmentID := strings.TrimSpace(input.AssessmentID)
	if assessmentID == "" {
		assessmentID,err = newID()
		if err != nil { return AcademyAssessment{},err }
	}
	lockKey := fmt.Sprintf("academy-assessment:%s:%s",actor.TenantID,assessmentID)
	if _,err=tx.Exec(ctx,`SELECT pg_advisory_xact_lock(hashtextextended($1,0))`,lockKey);err!=nil{return AcademyAssessment{},err}
	var version int64
	if err=tx.QueryRow(ctx,`SELECT COALESCE(max(version),0) FROM academy_assessments WHERE tenant_id=$1 AND id=$2`,actor.TenantID,assessmentID).Scan(&version);err!=nil{return AcademyAssessment{},err}
	version++
	now:=time.Now().UTC()
	assessment,err:=BuildAcademyAssessment(AcademyAssessmentInput{
		ID:assessmentID,ModuleID:moduleID,ModuleVersion:moduleVersion,Version:version,
		SkillIDs:input.SkillIDs,PassThresholdBasisPoints:input.PassThresholdBasisPoints,
		MaxAttempts:input.MaxAttempts,Questions:input.Questions,PublishedAt:now,PublishedBy:actor.SubjectID,
	})
	if err!=nil{return AcademyAssessment{},err}
	if _,err=tx.Exec(ctx,`
		INSERT INTO academy_assessments(tenant_id,id,version,module_id,module_locale,module_version,pass_threshold_basis_points,max_attempts,content_sha256,published_at,published_by_identity_id)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)
	`,actor.TenantID,assessment.ID,assessment.Version,assessment.ModuleID,moduleLocale,assessment.ModuleVersion,
		assessment.PassThresholdBasisPoints,assessment.MaxAttempts,assessment.ContentDigest,assessment.PublishedAt,assessment.PublishedBy);err!=nil{return AcademyAssessment{},err}
	for _,categoryID:=range assessment.SkillIDs {
		if _,err=tx.Exec(ctx,`INSERT INTO academy_assessment_skills(tenant_id,assessment_id,assessment_version,category_id) VALUES($1,$2,$3,$4)`,actor.TenantID,assessment.ID,assessment.Version,categoryID);err!=nil{return AcademyAssessment{},err}
	}
	for i,question:=range input.Questions {
		options,marshalErr:=json.Marshal(question.OptionIDs)
		if marshalErr!=nil{return AcademyAssessment{},marshalErr}
		if _,err=tx.Exec(ctx,`
			INSERT INTO academy_assessment_questions(tenant_id,assessment_id,assessment_version,question_id,prompt,option_ids,correct_option_id,sort_order)
			VALUES($1,$2,$3,$4,$5,$6::jsonb,$7,$8)
		`,actor.TenantID,assessment.ID,assessment.Version,question.ID,question.Prompt,string(options),question.CorrectOptionID,i+1);err!=nil{return AcademyAssessment{},err}
	}
	if err=tx.Commit(ctx);err!=nil{return AcademyAssessment{},err}
	return assessment,nil
}

func (s *Store) GetAcademyAssessment(ctx context.Context, tenantID, assessmentID string, version int64) (AcademyAssessmentProjection,error) {
	if s==nil||s.DB==nil||tenantID==""||!academyValidDBID(assessmentID)||version<1{return AcademyAssessmentProjection{},ErrAcademyInput}
	var module AcademyModuleVersion
	var assessment AcademyAssessment
	err:=s.DB.QueryRow(ctx,`
		SELECT a.id,a.module_id,a.module_version,a.version,a.pass_threshold_basis_points,a.max_attempts,a.content_sha256,a.published_at,a.published_by_identity_id,
		       mv.id,mv.locale,mv.title,mv.content,mv.content_sha256,mv.published_at,mv.published_by_identity_id
		FROM academy_assessments a
		JOIN academy_module_versions mv ON mv.tenant_id=a.tenant_id AND mv.module_id=a.module_id AND mv.locale=a.module_locale AND mv.version=a.module_version
		WHERE a.tenant_id=$1 AND a.id=$2 AND a.version=$3 AND a.published_at<=now() AND mv.published_at<=now()
	`,tenantID,assessmentID,version).Scan(
		&assessment.ID,&assessment.ModuleID,&assessment.ModuleVersion,&assessment.Version,
		&assessment.PassThresholdBasisPoints,&assessment.MaxAttempts,&assessment.ContentDigest,&assessment.PublishedAt,&assessment.PublishedBy,
		&module.ID,&module.Locale,&module.Title,&module.Content,&module.ContentDigest,&module.PublishedAt,&module.PublishedBy,
	)
	if errors.Is(err,pgx.ErrNoRows){return AcademyAssessmentProjection{},ErrAcademyAssessmentNotFound}
	if err!=nil{return AcademyAssessmentProjection{},err}
	module.ModuleID=assessment.ModuleID;module.Version=assessment.ModuleVersion
	rows,err:=s.DB.Query(ctx,`SELECT category_id FROM academy_assessment_skills WHERE tenant_id=$1 AND assessment_id=$2 AND assessment_version=$3 ORDER BY category_id`,tenantID,assessmentID,version)
	if err!=nil{return AcademyAssessmentProjection{},err}
	for rows.Next(){var category string;if err=rows.Scan(&category);err!=nil{rows.Close();return AcademyAssessmentProjection{},err};assessment.SkillIDs=append(assessment.SkillIDs,category)}
	if err=rows.Err();err!=nil{rows.Close();return AcademyAssessmentProjection{},err};rows.Close()
	assessment.Questions=make([]AcademyAssessmentQuestion,0)
	assessment.correctOptionByQuestion=make(map[string]string)
	qrows,err:=s.DB.Query(ctx,`SELECT question_id,prompt,option_ids,correct_option_id FROM academy_assessment_questions WHERE tenant_id=$1 AND assessment_id=$2 AND assessment_version=$3 ORDER BY sort_order`,tenantID,assessmentID,version)
	if err!=nil{return AcademyAssessmentProjection{},err}
	defer qrows.Close()
	for qrows.Next(){
		var question AcademyAssessmentQuestion
		var raw []byte
		var correct string
		if err=qrows.Scan(&question.ID,&question.Prompt,&raw,&correct);err!=nil{return AcademyAssessmentProjection{},err}
		if err=json.Unmarshal(raw,&question.OptionIDs);err!=nil{return AcademyAssessmentProjection{},err}
		assessment.Questions=append(assessment.Questions,question)
		assessment.correctOptionByQuestion[question.ID]=correct
	}
	if err=qrows.Err();err!=nil{return AcademyAssessmentProjection{},err}
	if len(assessment.Questions)==0{return AcademyAssessmentProjection{},ErrAcademyInput}
	return AcademyAssessmentProjection{Module:module,Assessment:assessment},nil
}

func (s *Store) SubmitAcademyAttempt(ctx context.Context, actor Actor, assessmentID string, version int64, submission AcademyAttemptSubmission, idempotencyKey string, evidence *EvidenceService) (AcademyAttemptResult,error) {
	if s==nil||s.DB==nil||actor.Role!=RoleProfessional||actor.SubjectID==""||actor.TenantID==""||
		!academyValidDBID(assessmentID)||version<1||!academyValidMarketCode(submission.MarketID)||!academyValidLocale(submission.Locale)||strings.TrimSpace(idempotencyKey)!=idempotencyKey||len(idempotencyKey)<1||len(idempotencyKey)>120||
		strings.TrimSpace(submission.MarketID)!=submission.MarketID||strings.TrimSpace(submission.Locale)!=submission.Locale {
		return AcademyAttemptResult{},ErrAcademyInput
	}
	tx,err:=s.DB.BeginTx(ctx,pgx.TxOptions{});if err!=nil{return AcademyAttemptResult{},err};defer tx.Rollback(ctx)
	if err=authorizeMembershipTx(ctx,tx,actor,RoleProfessional);err!=nil{return AcademyAttemptResult{},err}
	idempotencyLockKey:=fmt.Sprintf("academy-idempotency:%s:%s:%s",actor.TenantID,actor.SubjectID,idempotencyKey)
	if _,err=tx.Exec(ctx,`SELECT pg_advisory_xact_lock(hashtextextended($1,0))`,idempotencyLockKey);err!=nil{return AcademyAttemptResult{},err}
	attemptLockKey:=fmt.Sprintf("academy-attempt:%s:%s:%s:%d",actor.TenantID,actor.SubjectID,assessmentID,version)
	if _,err=tx.Exec(ctx,`SELECT pg_advisory_xact_lock(hashtextextended($1,0))`,attemptLockKey);err!=nil{return AcademyAttemptResult{},err}
	projection,err:=s.getAcademyAssessmentTx(ctx,tx,actor.TenantID,assessmentID,version)
	if err!=nil{return AcademyAttemptResult{},err}
	var existing AcademyAssessmentAttempt
	var existingSubmitted time.Time
	err=tx.QueryRow(ctx,`
		SELECT id,assessment_id,assessment_version,attempt_number,request_sha256,answer_sha256,correct_count,question_count,score_basis_points,passed,submitted_at
		FROM academy_attempts WHERE tenant_id=$1 AND professional_identity_id=$2 AND idempotency_key=$3
		FOR UPDATE
	`,actor.TenantID,actor.SubjectID,idempotencyKey).Scan(
		&existing.ID,&existing.AssessmentID,&existing.AssessmentVersion,&existing.AttemptNumber,&existing.RequestHash,&existing.AnswerDigest,
		&existing.CorrectCount,&existing.QuestionCount,&existing.ScoreBasisPoints,&existing.Passed,&existingSubmitted)
	existing.IdempotencyKey = idempotencyKey
	if err==nil{
		candidate,scoreErr:=ScoreAcademyAttempt(projection.Assessment,AcademyAttemptInput{
			ID:existing.ID,TenantID:actor.TenantID,ProfessionalIdentityID:actor.SubjectID,AssessmentID:assessmentID,
			AssessmentVersion:version,AttemptNumber:existing.AttemptNumber,MarketID:submission.MarketID,Locale:submission.Locale,IdempotencyKey:idempotencyKey,
			Answers:submission.Answers,SubmittedAt:existingSubmitted,
		},existing.AttemptNumber-1)
		if scoreErr!=nil||CheckAcademyAttemptIdempotency(existing,candidate)!=nil{return AcademyAttemptResult{},ErrAcademyAttemptConflict}
		if err=tx.Commit(ctx);err!=nil{return AcademyAttemptResult{},err}
		return s.academyAttemptResult(ctx,actor,projection.Assessment,existing,existingSubmitted,true,submission,evidence),nil
	}
	if !errors.Is(err,pgx.ErrNoRows){return AcademyAttemptResult{},err}
	var prior int
	if err=tx.QueryRow(ctx,`SELECT count(*) FROM academy_attempts WHERE tenant_id=$1 AND professional_identity_id=$2 AND assessment_id=$3 AND assessment_version=$4`,actor.TenantID,actor.SubjectID,assessmentID,version).Scan(&prior);err!=nil{return AcademyAttemptResult{},err}
	id,err:=newID();if err!=nil{return AcademyAttemptResult{},err}
	now:=time.Now().UTC()
	attempt,err:=ScoreAcademyAttempt(projection.Assessment,AcademyAttemptInput{
		ID:id,TenantID:actor.TenantID,ProfessionalIdentityID:actor.SubjectID,AssessmentID:assessmentID,
		AssessmentVersion:version,AttemptNumber:prior+1,MarketID:submission.MarketID,Locale:submission.Locale,IdempotencyKey:idempotencyKey,Answers:submission.Answers,SubmittedAt:now,
	},prior)
	if err!=nil{return AcademyAttemptResult{},err}
	if _,err=tx.Exec(ctx,`
		INSERT INTO academy_attempts(id,tenant_id,market_code,locale,professional_identity_id,assessment_id,assessment_version,attempt_number,idempotency_key,request_sha256,answer_sha256,assessment_content_sha256,pass_threshold_basis_points,correct_count,question_count,score_basis_points,passed,submitted_at)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18)
	`,attempt.ID,attempt.TenantID,attempt.MarketID,attempt.Locale,attempt.ProfessionalIdentityID,attempt.AssessmentID,attempt.AssessmentVersion,
		attempt.AttemptNumber,attempt.IdempotencyKey,attempt.RequestHash,attempt.AnswerDigest,projection.Assessment.ContentDigest,
		projection.Assessment.PassThresholdBasisPoints,attempt.CorrectCount,attempt.QuestionCount,attempt.ScoreBasisPoints,attempt.Passed,attempt.SubmittedAt);err!=nil{return AcademyAttemptResult{},err}
	if err=tx.Commit(ctx);err!=nil{return AcademyAttemptResult{},err}
	return s.academyAttemptResult(ctx,actor,projection.Assessment,attempt,now,false,submission,evidence),nil
}

func (s *Store) getAcademyAssessmentTx(ctx context.Context,tx pgx.Tx,tenantID,assessmentID string,version int64)(AcademyAssessmentProjection,error){
	var module AcademyModuleVersion;var assessment AcademyAssessment
	err:=tx.QueryRow(ctx,`
		SELECT a.id,a.module_id,a.module_version,a.version,a.pass_threshold_basis_points,a.max_attempts,a.content_sha256,a.published_at,a.published_by_identity_id,
		       mv.id,mv.locale,mv.title,mv.content,mv.content_sha256,mv.published_at,mv.published_by_identity_id
		FROM academy_assessments a JOIN academy_module_versions mv
		  ON mv.tenant_id=a.tenant_id AND mv.module_id=a.module_id AND mv.locale=a.module_locale AND mv.version=a.module_version
		WHERE a.tenant_id=$1 AND a.id=$2 AND a.version=$3 AND a.published_at<=now() AND mv.published_at<=now()
		FOR SHARE OF a,mv
	`,tenantID,assessmentID,version).Scan(&assessment.ID,&assessment.ModuleID,&assessment.ModuleVersion,&assessment.Version,
		&assessment.PassThresholdBasisPoints,&assessment.MaxAttempts,&assessment.ContentDigest,&assessment.PublishedAt,&assessment.PublishedBy,
		&module.ID,&module.Locale,&module.Title,&module.Content,&module.ContentDigest,&module.PublishedAt,&module.PublishedBy)
	if errors.Is(err,pgx.ErrNoRows){return AcademyAssessmentProjection{},ErrAcademyAssessmentNotFound};if err!=nil{return AcademyAssessmentProjection{},err}
	module.ModuleID=assessment.ModuleID;module.Version=assessment.ModuleVersion
	rows,err:=tx.Query(ctx,`SELECT category_id FROM academy_assessment_skills WHERE tenant_id=$1 AND assessment_id=$2 AND assessment_version=$3 ORDER BY category_id`,tenantID,assessmentID,version)
	if err!=nil{return AcademyAssessmentProjection{},err}
	for rows.Next(){var category string;if err=rows.Scan(&category);err!=nil{rows.Close();return AcademyAssessmentProjection{},err};assessment.SkillIDs=append(assessment.SkillIDs,category)}
	if err=rows.Err();err!=nil{rows.Close();return AcademyAssessmentProjection{},err};rows.Close()
	assessment.correctOptionByQuestion=make(map[string]string)
	qrows,err:=tx.Query(ctx,`SELECT question_id,prompt,option_ids,correct_option_id FROM academy_assessment_questions WHERE tenant_id=$1 AND assessment_id=$2 AND assessment_version=$3 ORDER BY sort_order`,tenantID,assessmentID,version)
	if err!=nil{return AcademyAssessmentProjection{},err}
	for qrows.Next(){var q AcademyAssessmentQuestion;var raw []byte;var correct string
		if err=qrows.Scan(&q.ID,&q.Prompt,&raw,&correct);err!=nil{qrows.Close();return AcademyAssessmentProjection{},err}
		if err=json.Unmarshal(raw,&q.OptionIDs);err!=nil{qrows.Close();return AcademyAssessmentProjection{},err}
		assessment.Questions=append(assessment.Questions,q);assessment.correctOptionByQuestion[q.ID]=correct
	}
	if err=qrows.Err();err!=nil{qrows.Close();return AcademyAssessmentProjection{},err};qrows.Close()
	if len(assessment.Questions)==0{return AcademyAssessmentProjection{},ErrAcademyInput}
	return AcademyAssessmentProjection{Module:module,Assessment:assessment},nil
}

func (s *Store) academyAttemptResult(ctx context.Context,actor Actor,assessment AcademyAssessment,attempt AcademyAssessmentAttempt,submitted time.Time,replayed bool,submission AcademyAttemptSubmission,evidence *EvidenceService) AcademyAttemptResult {
	result:=AcademyAttemptResult{ID:attempt.ID,AssessmentID:attempt.AssessmentID,AssessmentVersion:attempt.AssessmentVersion,
		AttemptNumber:attempt.AttemptNumber,CorrectCount:attempt.CorrectCount,QuestionCount:attempt.QuestionCount,
		ScoreBasisPoints:attempt.ScoreBasisPoints,Passed:attempt.Passed,SubmittedAt:submitted,Replayed:replayed,TrustEvidenceStatus:"not_applicable"}
	if !attempt.Passed{return result}
	result.TrustEvidenceStatus="unavailable"
	if evidence==nil||evidence.Storage==nil||s.TrustRuntime==nil{return result}
	for _,categoryID:=range assessment.SkillIDs{
		key:=academyAttemptCredentialKey(attempt.ID,actor.TenantID,actor.SubjectID,submission.MarketID,submission.Locale,categoryID)
		view,err:=s.startTrustCredentialCheck(ctx,actor,TrustCredentialCheckRequest{
			MarketID:submission.MarketID,Locale:submission.Locale,CategoryID:categoryID,CheckID:verification.AcademyCheckID(categoryID),
		},key,evidence,true)
		if err!=nil{continue}
		result.TrustCredentialIDs=append(result.TrustCredentialIDs,view.ID)
	}
	if len(result.TrustCredentialIDs)>0{result.TrustEvidenceStatus="review_required"}
	return result
}

