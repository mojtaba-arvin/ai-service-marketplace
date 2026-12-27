package marketplace

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestProfessionalAcademyPersistencePrivacyIdempotencyAndConcurrencyPostgres(t *testing.T) {
	pool,ctx:=openProviderMarketTestDB(t)
	operator:=Actor{SubjectID:"academy-publisher-"+newTestID(t),TenantID:"academy-tenant-a",Role:RoleOperator}
	if err:=ensureTestOperatorGrants(ctx,pool,operator,ActionOperatorPermissionsManage);err!=nil{t.Fatal(err)}
	for _,name:=range []string{"074_professional_academy.sql","092_academy_publish_permission.sql"}{
		raw,err:=os.ReadFile(filepath.Join("..","..","migrations",name));if err!=nil{t.Fatal(err)}
		if _,err=execMigrationScript(ctx,pool,raw);err!=nil{t.Fatalf("apply %s: %v",name,err)}
	}
	grantID:=newTestID(t)
	if _,err:=pool.Exec(ctx,`INSERT INTO operator_action_grants(id,identity_id,tenant_id,action,granted_by_kind,grant_reason) VALUES($1,$2,$3,$4,'system_bootstrap','Academy publisher test grant')`,grantID,operator.SubjectID,operator.TenantID,string(ActionAcademyPublish));err!=nil{t.Fatal(err)}
	if _,err:=pool.Exec(ctx,`INSERT INTO operator_permission_events(grant_id,tenant_id,identity_id,action,event_type,actor_kind,reason,after_state) VALUES($1,$2,$3,$4,'granted','system_bootstrap','Academy publisher test grant','{"active":true}'::jsonb)`,grantID,operator.TenantID,operator.SubjectID,string(ActionAcademyPublish));err!=nil{t.Fatal(err)}
	categoryID:="academy-category-"+newTestID(t)
	if _,err:=pool.Exec(ctx,`INSERT INTO service_categories(id,slug,display_name,enabled) VALUES($1,$2,'Academy category',true)`,categoryID,"academy-"+categoryID);err!=nil{t.Fatal(err)}

	store:=&Store{DB:pool}
	module,err:=store.PublishAcademyModuleVersion(ctx,operator,AcademyModulePublishRequest{
		Locale:"en",Title:"Safety foundations",Content:"Versioned module content",
	})
	if err!=nil{t.Fatalf("publish module: %v",err)}
	if module.Version!=1||module.ModuleID==""||module.ContentDigest==""{t.Fatalf("unexpected module version: %#v",module)}
	nextModule,err:=store.PublishAcademyModuleVersion(ctx,operator,AcademyModulePublishRequest{
		ModuleID:module.ModuleID,Locale:"en",Title:"Safety foundations",Content:"Updated module content",
	})
	if err!=nil{t.Fatalf("publish module successor: %v",err)}
	if nextModule.Version!=2||nextModule.ID==module.ID{t.Fatalf("module successor was not immutable: %#v",nextModule)}

	publisherAssessment:=AcademyAssessmentPublishRequest{
		ModuleID:module.ModuleID,ModuleLocale:"en",ModuleVersion:module.Version,
		SkillIDs:[]string{categoryID},PassThresholdBasisPoints:5000,MaxAttempts:2,
		Questions:[]AcademyAssessmentQuestionInput{
			{ID:"q-1",Prompt:"Choose the safe option",OptionIDs:[]string{"safe","unsafe"},CorrectOptionID:"safe"},
			{ID:"q-2",Prompt:"Choose the correct response",OptionIDs:[]string{"yes","no"},CorrectOptionID:"yes"},
		},
	}
	assessment,err:=store.PublishAcademyAssessment(ctx,operator,publisherAssessment)
	if err!=nil{t.Fatalf("publish assessment: %v",err)}
	projection,err:=store.GetAcademyAssessment(ctx,operator.TenantID,assessment.ID,assessment.Version)
	if err!=nil{t.Fatalf("read learner assessment: %v",err)}
	learnerJSON,err:=json.Marshal(projection.Assessment)
	if err!=nil{t.Fatal(err)}
	if strings.Contains(string(learnerJSON),"correct_option_id")||strings.Contains(string(learnerJSON),"correctOptionByQuestion"){
		t.Fatalf("learner projection exposed answer-key field: %s",learnerJSON)
	}
	if _,err=store.GetAcademyAssessment(ctx,"academy-tenant-foreign",assessment.ID,assessment.Version);!errors.Is(err,ErrAcademyAssessmentNotFound){
		t.Fatalf("foreign tenant read was not hidden: %v",err)
	}
	if _,err=pool.Exec(ctx,`UPDATE academy_module_versions SET title='mutated' WHERE tenant_id=$1 AND id=$2`,operator.TenantID,module.ID);err==nil{
		t.Fatal("published module version was mutable")
	}

	professionalID:=newTestIdentity(t,ctx,pool)
	if err:=store.EnsureIdentityMembership(ctx,professionalID,operator.TenantID,RoleProfessional);err!=nil{t.Fatal(err)}
	professional:=Actor{SubjectID:professionalID,TenantID:operator.TenantID,Role:RoleProfessional}
	submission:=AcademyAttemptSubmission{MarketID:"OM",Locale:"en",Answers:map[string]string{"q-1":"safe","q-2":"yes"}}
	first,err:=store.SubmitAcademyAttempt(ctx,professional,assessment.ID,assessment.Version,submission,"academy-replay-key",nil)
	if err!=nil{t.Fatalf("submit first attempt: %v",err)}
	if !first.Passed||first.AttemptNumber!=1||first.TrustEvidenceStatus!="unavailable"{t.Fatalf("unexpected first attempt: %#v",first)}
	replay,err:=store.SubmitAcademyAttempt(ctx,professional,assessment.ID,assessment.Version,submission,"academy-replay-key",nil)
	if err!=nil{t.Fatalf("replay attempt: %v",err)}
	if !replay.Replayed||replay.ID!=first.ID||replay.AttemptNumber!=1{t.Fatalf("identical retry did not return original attempt: %#v",replay)}
	changed:=submission
	changed.Locale="ar-OM"
	if _,err=store.SubmitAcademyAttempt(ctx,professional,assessment.ID,assessment.Version,changed,"academy-replay-key",nil);!errors.Is(err,ErrAcademyAttemptConflict){
		t.Fatalf("same key with changed market scope did not conflict: %v",err)
	}
	second,err:=store.SubmitAcademyAttempt(ctx,professional,assessment.ID,assessment.Version,submission,"academy-second-key",nil)
	if err!=nil{t.Fatalf("submit second attempt: %v",err)}
	if second.AttemptNumber!=2{t.Fatalf("second attempt number=%d, want 2",second.AttemptNumber)}
	if _,err=store.SubmitAcademyAttempt(ctx,professional,assessment.ID,assessment.Version,submission,"academy-third-key",nil);!errors.Is(err,ErrAcademyAttemptLimit){
		t.Fatalf("attempt limit was not enforced: %v",err)
	}

	var answerDigest,requestDigest string
	if err=pool.QueryRow(ctx,`SELECT answer_sha256,request_sha256 FROM academy_attempts WHERE id=$1`,first.ID).Scan(&answerDigest,&requestDigest);err!=nil{t.Fatal(err)}
	if len(answerDigest)!=64||len(requestDigest)!=64{t.Fatalf("attempt digests missing: answer=%q request=%q",answerDigest,requestDigest)}
	var rawAnswersColumn bool
	if err=pool.QueryRow(ctx,`SELECT EXISTS(SELECT 1 FROM information_schema.columns WHERE table_schema=current_schema() AND table_name='academy_attempts' AND column_name IN ('answers','raw_answers'))`).Scan(&rawAnswersColumn);err!=nil{t.Fatal(err)}
	if rawAnswersColumn{t.Fatal("raw answers column must not exist")}

	concurrentAssessmentInput:=publisherAssessment
	concurrentAssessmentInput.ModuleVersion=module.Version
	concurrentAssessment,err:=store.PublishAcademyAssessment(ctx,operator,concurrentAssessmentInput)
	if err!=nil{t.Fatalf("publish concurrency assessment: %v",err)}
	if _,err=store.SubmitAcademyAttempt(ctx,professional,concurrentAssessment.ID,concurrentAssessment.Version,submission,"academy-replay-key",nil);!errors.Is(err,ErrAcademyAttemptConflict){
		t.Fatalf("same idempotency key was reused across assessments: %v",err)
	}
	var wg sync.WaitGroup
	results:=make(chan AcademyAttemptResult,2)
	errs:=make(chan error,2)
	for _,key:=range []string{"academy-concurrent-a","academy-concurrent-b"}{
		wg.Add(1)
		go func(key string){
			defer wg.Done()
			result,submitErr:=store.SubmitAcademyAttempt(ctx,professional,concurrentAssessment.ID,concurrentAssessment.Version,submission,key,nil)
			if submitErr!=nil{errs<-submitErr;return}
			results<-result
		}(key)
	}
	wg.Wait();close(results);close(errs)
	for submitErr:=range errs{t.Fatalf("concurrent attempt failed: %v",submitErr)}
	numbers:=map[int]bool{}
	for result:=range results{numbers[result.AttemptNumber]=true}
	if len(numbers)!=2||!numbers[1]||!numbers[2]{t.Fatalf("concurrent submissions did not allocate unique ordered attempt numbers: %#v",numbers)}
}
