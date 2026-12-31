package marketplace

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	moderationdomain "github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/trust/moderation"
	reviewdomain "github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/trust/reviews"
)

func moderationPolicyFixture() moderationdomain.Policy {
	appealsEnabled:=true
	return moderationdomain.Policy{
		Version:"tenant-policy-v1",
		ReasonCodes:[]string{"policy_violation","insufficient_context"},
		Actions:[]moderationdomain.Action{
			{Code:"no_change",Disposition:moderationdomain.DispositionUnchanged},
			{Code:"limit_visibility",Disposition:moderationdomain.DispositionLimited},
			{Code:"hide_from_public",Disposition:moderationdomain.DispositionHidden},
		},
		AppealsEnabled:&appealsEnabled,
	}
}

func TestGenericModerationPolicyCaseAndIndependentAppealsPostgres(t *testing.T) {
	pool,ctx:=newOrderReviewPostgresPool(t)
	tenantID:="moderation-tenant"
	otherTenantID:="moderation-other-tenant"
	reporterID:="moderation-reporter"
	authorID:="moderation-author"
	moderatorID:="moderation-moderator"
	appealReviewerID:="moderation-appeal-reviewer"
	ungrantedReviewerID:="moderation-ungranted-reviewer"
	otherTenantOperatorID:="moderation-other-operator"
	seedOrderReviewIdentity(t,ctx,pool,reporterID,tenantID,string(RoleCustomer))
	seedOrderReviewIdentity(t,ctx,pool,authorID,tenantID,string(RoleProfessional))
	seedOrderReviewIdentity(t,ctx,pool,moderatorID,tenantID,string(RoleOperator))
	seedOrderReviewIdentity(t,ctx,pool,appealReviewerID,tenantID,string(RoleOperator))
	seedOrderReviewIdentity(t,ctx,pool,ungrantedReviewerID,tenantID,string(RoleOperator))
	seedOrderReviewIdentity(t,ctx,pool,otherTenantOperatorID,otherTenantID,string(RoleOperator))

	reporter:=Actor{SubjectID:reporterID,TenantID:tenantID,Role:RoleCustomer}
	author:=Actor{SubjectID:authorID,TenantID:tenantID,Role:RoleProfessional}
	moderator:=Actor{SubjectID:moderatorID,TenantID:tenantID,Role:RoleOperator}
	appealReviewer:=Actor{SubjectID:appealReviewerID,TenantID:tenantID,Role:RoleOperator}
	otherTenantOperator:=Actor{SubjectID:otherTenantOperatorID,TenantID:otherTenantID,Role:RoleOperator}
	if err:=ensureTestOperatorGrants(ctx,pool,moderator,ActionPolicyManage,ActionTrustReviewModerate,ActionTrustReviewAppeal);err!=nil{
		t.Fatalf("grant moderation operator: %v",err)
	}
	if err:=ensureTestOperatorGrants(ctx,pool,appealReviewer,ActionTrustReviewAppeal);err!=nil{
		t.Fatalf("grant appeal reviewer: %v",err)
	}
	if err:=ensureTestOperatorGrants(ctx,pool,otherTenantOperator,ActionTrustReviewModerate,ActionTrustReviewAppeal);err!=nil{
		t.Fatalf("grant other-tenant operator: %v",err)
	}

	store:=&Store{DB:pool}
	policy:=moderationPolicyFixture()
	policyJSON,err:=json.Marshal(policy)
	if err!=nil{t.Fatal(err)}
	draft,err:=store.CreateModerationPolicyDraft(ctx,moderator,policyJSON)
	if err!=nil{t.Fatalf("create policy draft: %v",err)}
	if draft.Status!="draft"||draft.Version!=policy.Version{t.Fatalf("unexpected draft: %#v",draft)}

	snapshot:=moderationdomain.SourceSnapshot{
		TenantID:tenantID,SourceType:"catalog_listing",SourceID:"listing-1",Version:"revision-1",
		AuthorIdentityID:authorID,Payload:json.RawMessage(`{"title":"Original listing","description":"immutable source snapshot"}`),
		CapturedAt:time.Now().UTC(),
	}
	if _,err=store.CreateModerationReport(ctx,reporter,snapshot,policy.Version,"policy_violation","report detail",[]string{"evidence-ref-1"});!errors.Is(err,ErrModerationPolicyNotApproved){
		t.Fatalf("draft policy must not be used for reports, got %v",err)
	}
	if _,err=store.CreateModerationReport(ctx,reporter,snapshot,"missing-policy","policy_violation","",nil);!errors.Is(err,ErrModerationPolicyNotFound){
		t.Fatalf("missing policy must fail closed, got %v",err)
	}
	approved,err:=store.ApproveModerationPolicy(ctx,moderator,policy.Version)
	if err!=nil{t.Fatalf("approve policy: %v",err)}
	if approved.Status!="approved"{t.Fatalf("policy status=%q",approved.Status)}

	var firstReport,secondReport ModerationCaseQueueItem
	reportStart:=make(chan struct{})
	reportResults:=make(chan struct{
		label string
		item ModerationCaseQueueItem
		err error
	},2)
	go func(){
		<-reportStart
		item,reportErr:=store.CreateModerationReport(ctx,reporter,snapshot,policy.Version,"policy_violation","first report",[]string{"evidence-ref-1"})
		reportResults<-struct{label string;item ModerationCaseQueueItem;err error}{label:"first",item:item,err:reportErr}
	}()
	go func(){
		<-reportStart
		item,reportErr:=store.CreateModerationReport(ctx,reporter,snapshot,policy.Version,"insufficient_context","second report",nil)
		reportResults<-struct{label string;item ModerationCaseQueueItem;err error}{label:"second",item:item,err:reportErr}
	}()
	close(reportStart)
	for i:=0;i<2;i++{
		result:=<-reportResults
		if result.err!=nil{t.Fatalf("concurrent moderation report %s: %v",result.label,result.err)}
		if result.label=="first"{firstReport=result.item}else{secondReport=result.item}
	}
	if firstReport.ID==""||secondReport.ID!=firstReport.ID{
		t.Fatalf("concurrent reports created duplicate cases: first=%#v second=%#v",firstReport,secondReport)
	}
	if firstReport.Status!=moderationdomain.CaseReported||len(firstReport.SourceSnapshot)==0{
		t.Fatalf("unexpected reported case: %#v",firstReport)
	}
	if _,err=store.StartModerationCaseReview(ctx,moderator,firstReport.ID);err!=nil{t.Fatalf("start review: %v",err)}

	changedSnapshot:=snapshot
	changedSnapshot.Payload=json.RawMessage(`{"title":"Tampered listing"}`)
	if _,err=store.CreateModerationReport(ctx,reporter,changedSnapshot,policy.Version,"policy_violation","changed source version payload",nil);!errors.Is(err,ErrModerationSourceConflict){
		t.Fatalf("source version hash mismatch must fail, got %v",err)
	}

	queue,err:=store.ListModerationCases(ctx,moderator)
	if err!=nil{t.Fatalf("list moderation queue: %v",err)}
	if len(queue)!=1||len(queue[0].Reports)!=2||queue[0].Status!=moderationdomain.CaseUnderReview{
		t.Fatalf("unexpected moderation queue: %#v",queue)
	}
	if _,err=store.DecideModerationCase(ctx,reporter,firstReport.ID,"hide_from_public","policy_violation","non-operator final action attempt");!errors.Is(err,ErrForbidden){
		t.Fatalf("non-operator must not execute a final moderation action, got %v",err)
	}
	if _,err=store.DecideModerationCase(ctx,moderator,firstReport.ID,"unconfigured_action","policy_violation","unconfigured action");!errors.Is(err,moderationdomain.ErrActionCodeNotAllowed){
		t.Fatalf("unconfigured action must fail closed, got %v",err)
	}
	if _,err=store.DecideModerationCase(ctx,moderator,firstReport.ID,"hide_from_public","unconfigured_reason","unconfigured reason");!errors.Is(err,moderationdomain.ErrReasonCodeNotAllowed){
		t.Fatalf("unconfigured reason must fail closed, got %v",err)
	}
	decided,err:=store.DecideModerationCase(ctx,moderator,firstReport.ID,"hide_from_public","policy_violation","human moderator decision")
	if err!=nil{t.Fatalf("moderate case: %v",err)}
	if decided.Status!=moderationdomain.CaseActioned||decided.Disposition!=moderationdomain.DispositionHidden||decided.ModeratorIdentityID!=moderatorID{
		t.Fatalf("unexpected moderation decision: %#v",decided)
	}
	notices,err:=store.ListModerationNotices(ctx,author)
	if err!=nil{t.Fatalf("list author notices: %v",err)}
	if len(notices)!=1||!notices[0].AppealAvailable||notices[0].Disposition!=moderationdomain.DispositionHidden{
		t.Fatalf("author did not receive an actionable notice: %#v",notices)
	}

	retired,err:=store.RetireModerationPolicy(ctx,moderator,policy.Version)
	if err!=nil{t.Fatalf("retire policy: %v",err)}
	if retired.Status!="retired"{t.Fatalf("policy status after retirement=%q",retired.Status)}
	otherSnapshot:=snapshot
	otherSnapshot.SourceID="listing-2"
	if _,err=store.CreateModerationReport(ctx,reporter,otherSnapshot,policy.Version,"policy_violation","retired policy report",nil);!errors.Is(err,ErrModerationPolicyNotApproved){
		t.Fatalf("retired policy must not open new cases, got %v",err)
	}

	if _,err=store.SubmitModerationAppeal(ctx,reporter,firstReport.ID,"policy_violation","reporter is not the affected author");!errors.Is(err,moderationdomain.ErrIndependentReviewerRequired){
		t.Fatalf("non-author appeal must be rejected, got %v",err)
	}
	appealOne,err:=store.SubmitModerationAppeal(ctx,author,firstReport.ID,"policy_violation","I dispute the visibility restriction")
	if err!=nil{t.Fatalf("submit first appeal using retired policy version: %v",err)}
	appealTwo,err:=store.SubmitModerationAppeal(ctx,author,firstReport.ID,"insufficient_context","Additional appeal evidence")
	if err!=nil{t.Fatalf("second appeal should not be blocked by an invented appeal limit: %v",err)}
	if appealOne.Status!=moderationdomain.AppealPending||appealTwo.Status!=moderationdomain.AppealPending{
		t.Fatalf("unexpected appeal states: %#v %#v",appealOne,appealTwo)
	}
	appealQueue,err:=store.ListModerationAppeals(ctx,moderator)
	if err!=nil{t.Fatalf("list appeal queue: %v",err)}
	if len(appealQueue)!=2||len(appealQueue[0].SourceSnapshot)==0||appealQueue[0].CaseStatus!=moderationdomain.CaseActioned{
		t.Fatalf("appeal reviewer did not receive source context: %#v",appealQueue)
	}
	if _,err=store.AssignModerationAppeal(ctx,moderator,appealOne.ID,ungrantedReviewerID);!errors.Is(err,ErrForbidden){
		t.Fatalf("unauthorized appeal reviewer must be rejected, got %v",err)
	}
	if _,err=store.AssignModerationAppeal(ctx,moderator,appealOne.ID,moderatorID);!errors.Is(err,moderationdomain.ErrIndependentReviewerRequired){
		t.Fatalf("original moderator cannot review appeal, got %v",err)
	}
	if _,err=store.AssignModerationAppeal(ctx,moderator,appealOne.ID,appealReviewerID);err!=nil{
		t.Fatalf("assign independent appeal reviewer: %v",err)
	}
	if _,err=store.AssignModerationAppeal(ctx,moderator,appealTwo.ID,appealReviewerID);err!=nil{
		t.Fatalf("assign second independent appeal: %v",err)
	}
	if _,err=store.DecideModerationAppeal(ctx,moderator,appealOne.ID,moderationdomain.AppealDecisionUphold,"policy_violation","original moderator cannot decide appeal");!errors.Is(err,moderationdomain.ErrAppealNotAssigned){
		t.Fatalf("original moderator cannot decide appeal, got %v",err)
	}
	startDecisions:=make(chan struct{})
	results:=make(chan struct{
		id string
		item ModerationAppealQueueItem
		err error
	},2)
	for _,appealID:=range []string{appealOne.ID,appealTwo.ID}{
		go func(id string){
			<-startDecisions
			item,decisionErr:=store.DecideModerationAppeal(ctx,appealReviewer,id,moderationdomain.AppealDecisionUphold,"policy_violation","independent reviewer upheld the decision")
			results<-struct{
				id string
				item ModerationAppealQueueItem
				err error
			}{id:id,item:item,err:decisionErr}
		}(appealID)
	}
	close(startDecisions)
	winnerID,staleAppealID:="",""
	var upheld ModerationAppealQueueItem
	for i:=0;i<2;i++{
		result:=<-results
		if result.err==nil{
			if winnerID!=""{t.Fatal("more than one concurrent appeal decision succeeded")}
			winnerID=result.id
			upheld=result.item
		} else if !errors.Is(result.err,moderationdomain.ErrAppealNotAssigned)&&!errors.Is(result.err,moderationdomain.ErrInvalidTransition){
			t.Fatalf("unexpected concurrent appeal decision error for %s: %v",result.id,result.err)
		}else{
			staleAppealID=result.id
		}
	}
	if winnerID==""||staleAppealID==""{t.Fatalf("concurrent appeal decisions were not serialized: winner=%q stale=%q",winnerID,staleAppealID)}
	if upheld.Status!=moderationdomain.AppealUpheld||upheld.CaseStatus!=moderationdomain.CaseActioned{
		t.Fatalf("unexpected upheld appeal: %#v",upheld)
	}
	authorAppeals,err:=store.ListAuthorModerationAppeals(ctx,author)
	if err!=nil{t.Fatalf("list author appeals: %v",err)}
	if len(authorAppeals)!=2{t.Fatalf("expected two appeals without a fixed limit, got %d",len(authorAppeals))}
	foundSuperseded,foundUpheld:=false,false
	for _,item:=range authorAppeals{
		if item.ID==staleAppealID&&item.Status==moderationdomain.AppealSuperseded{foundSuperseded=true}
		if item.ID==winnerID&&item.Status==moderationdomain.AppealUpheld{foundUpheld=true}
	}
	if !foundSuperseded||!foundUpheld{t.Fatalf("concurrent appeal history is inconsistent: %#v",authorAppeals)}
	if pending,err:=store.ListModerationAppeals(ctx,moderator);err!=nil||len(pending)!=0{
		t.Fatalf("superseded appeal remained in active queue: items=%#v err=%v",pending,err)
	}

	appealThree,err:=store.SubmitModerationAppeal(ctx,author,firstReport.ID,"insufficient_context","Further appeal against the upheld version")
	if err!=nil{t.Fatalf("new appeal against advanced decision version: %v",err)}
	if _,err=store.AssignModerationAppeal(ctx,moderator,appealThree.ID,appealReviewerID);err!=nil{
		t.Fatalf("assign new-version appeal: %v",err)
	}
	reversed,err:=store.DecideModerationAppeal(ctx,appealReviewer,appealThree.ID,moderationdomain.AppealDecisionReverse,"insufficient_context","independent reviewer reversed the moderation action")
	if err!=nil{t.Fatalf("reverse appeal: %v",err)}
	if reversed.Status!=moderationdomain.AppealReversed||reversed.CaseStatus!=moderationdomain.CaseDismissed||
		reversed.Disposition!=moderationdomain.DispositionUnchanged||reversed.ActionCode!=""{
		t.Fatalf("appeal reversal did not restore neutral visibility: %#v",reversed)
	}
	notices,err=store.ListModerationNotices(ctx,author)
	if err!=nil{t.Fatalf("read final author notice: %v",err)}
	if len(notices)!=1||notices[0].AppealAvailable||notices[0].Disposition!=moderationdomain.DispositionUnchanged{
		t.Fatalf("reversed moderation notice is inconsistent: %#v",notices)
	}
	authorAppeals,err=store.ListAuthorModerationAppeals(ctx,author)
	if err!=nil{t.Fatal(err)}
	if len(authorAppeals)!=3{t.Fatalf("expected all appeal history, got %#v",authorAppeals)}
	foundReversed:=false
	for _,item:=range authorAppeals{if item.ID==appealThree.ID&&item.Status==moderationdomain.AppealReversed{foundReversed=true}}
	if !foundReversed{t.Fatalf("author appeal history omitted final decision: %#v",authorAppeals)}
	caseDetail,err:=store.GetModerationCase(ctx,moderator,firstReport.ID)
	if err!=nil{t.Fatalf("read full moderation case audit: %v",err)}
	if caseDetail.Case.Status!=moderationdomain.CaseDismissed||len(caseDetail.Case.Reports)!=2||len(caseDetail.Events)<10{
		t.Fatalf("case audit detail is incomplete: %#v",caseDetail)
	}

	canonicalSnapshot,expectedHash,err:=snapshot.Validate()
	if err!=nil{t.Fatal(err)}
	var storedSnapshot []byte
	var storedHash,status,disposition string
	if err=pool.QueryRow(ctx,`
		SELECT source_snapshot::text,source_hash,status,disposition
		FROM trust_moderation_cases WHERE id=$1
	`,firstReport.ID).Scan(&storedSnapshot,&storedHash,&status,&disposition);err!=nil{t.Fatal(err)}
	canonicalStored,hashFromStored,err:=moderationdomain.CanonicalSourcePayload(storedSnapshot)
	if err!=nil{t.Fatalf("stored source snapshot is invalid: %v",err)}
	if storedHash!=expectedHash||hashFromStored!=expectedHash||string(canonicalStored)!=string(canonicalSnapshot)||
		status!=moderationdomain.CaseDismissed||disposition!=moderationdomain.DispositionUnchanged{
		t.Fatalf("source provenance or final disposition changed: hash=%s stored_hash=%s status=%s disposition=%s",storedHash,hashFromStored,status,disposition)
	}

	for name,query:=range map[string]string{
		"source snapshot":"UPDATE trust_moderation_cases SET source_snapshot='{}'::jsonb WHERE id=$1",
		"report":"UPDATE trust_moderation_reports SET reason_code='tampered' WHERE case_id=$1",
		"case event":"UPDATE trust_moderation_case_events SET event_type='tampered' WHERE case_id=$1",
		"appeal":"UPDATE trust_moderation_appeals SET reason='tampered' WHERE case_id=$1",
	}{
		if _,err=pool.Exec(ctx,query,firstReport.ID);err==nil{t.Fatalf("%s evidence unexpectedly mutable",name)}
	}
	if _,err=pool.Exec(ctx,`UPDATE trust_moderation_policies SET policy_document='{}'::jsonb WHERE tenant_id=$1 AND version=$2`,tenantID,policy.Version);err==nil{
		t.Fatal("approved moderation policy document unexpectedly mutable")
	}
	if _,err=pool.Exec(ctx,`UPDATE trust_moderation_policies SET status='draft' WHERE tenant_id=$1 AND version=$2`,tenantID,policy.Version);err==nil{
		t.Fatal("moderation policy status changed without an approval event")
	}
	for _,eventType:=range []string{"case_reported","report_added","review_started","moderation_decided","appeal_submitted","appeal_assigned","appeal_decided","appeal_upheld","appeal_reversed","appeal_superseded"}{
		var count int
		if err=pool.QueryRow(ctx,`SELECT count(*) FROM trust_moderation_case_events WHERE case_id=$1 AND event_type=$2`,firstReport.ID,eventType).Scan(&count);err!=nil{t.Fatal(err)}
		if count==0{t.Fatalf("missing append-only audit event %q",eventType)}
	}
	for _,action:=range []string{"created","approved","retired"}{
		var count int
		if err=pool.QueryRow(ctx,`SELECT count(*) FROM trust_moderation_policy_events WHERE tenant_id=$1 AND policy_version=$2 AND action=$3`,tenantID,policy.Version,action).Scan(&count);err!=nil{t.Fatal(err)}
		if count==0{t.Fatalf("missing policy lifecycle audit event %q",action)}
	}
	var noticeEvents int
	if err=pool.QueryRow(ctx,`SELECT count(*) FROM outbox_events WHERE event_type='trust.moderation.notice'`).Scan(&noticeEvents);err!=nil{t.Fatal(err)}
	if noticeEvents<1{t.Fatal("moderation notice was not written to the transactional outbox")}
	var supersessionEvents int
	if err=pool.QueryRow(ctx,`SELECT count(*) FROM outbox_events WHERE event_type='trust.moderation.appeal_superseded'`).Scan(&supersessionEvents);err!=nil{t.Fatal(err)}
	if supersessionEvents<1{t.Fatal("appeal supersession was not written to the transactional outbox")}

	if items,err:=store.ListModerationCases(ctx,otherTenantOperator);err!=nil||len(items)!=0{
		t.Fatalf("cross-tenant moderation queue leaked data: items=%#v err=%v",items,err)
	}
	if _,err=store.DecideModerationCase(ctx,otherTenantOperator,firstReport.ID,"hide_from_public","policy_violation","cross-tenant attempt");!errors.Is(err,ErrModerationCaseNotFound){
		t.Fatalf("cross-tenant case access error=%v",err)
	}
	if items,err:=store.ListModerationPolicies(ctx,moderator);err!=nil||len(items)!=1||items[0].Status!="retired"{
		t.Fatalf("policy history mismatch: items=%#v err=%v",items,err)
	}
}

func TestOrderReviewModerationSourceResolverIsTenantScopedPostgres(t *testing.T) {
	pool,ctx:=newOrderReviewPostgresPool(t)
	tenantID:="moderation-order-review-tenant"
	customerID:="moderation-order-review-customer"
	professionalID:="moderation-order-review-professional"
	operatorID:="moderation-order-review-operator"
	seedOrderReviewIdentity(t,ctx,pool,customerID,tenantID,string(RoleCustomer))
	seedOrderReviewIdentity(t,ctx,pool,professionalID,tenantID,string(RoleProfessional))
	seedOrderReviewIdentity(t,ctx,pool,operatorID,tenantID,string(RoleOperator))
	customer:=Actor{SubjectID:customerID,TenantID:tenantID,Role:RoleCustomer}
	professional:=Actor{SubjectID:professionalID,TenantID:tenantID,Role:RoleProfessional}
	operator:=Actor{SubjectID:operatorID,TenantID:tenantID,Role:RoleOperator}
	providerID:="moderation-order-review-provider"
	if _,err:=pool.Exec(ctx,`
		INSERT INTO provider_profiles(id,identity_id,tenant_id,display_name,active,verified_at,verified_by_identity_id)
		VALUES($1,$2,$3,'Source snapshot professional',true,now(),$4)
	`,providerID,professionalID,tenantID,operatorID);err!=nil{t.Fatal(err)}
	orderID:="moderation-order-review-order"
	createOrderReviewLifecycle(t,ctx,pool,orderID,tenantID,customerID,providerID,customer,professional,operator,false)
	store:=&Store{DB:pool}
	review,created,err:=store.SubmitOrderReview(ctx,customer,orderID,"moderation-source-review",reviewdomain.Submission{
		Rating:5,Text:"source record remains unchanged",EvidenceRefs:[]string{"private-evidence-ref"},
	})
	if err!=nil||!created{t.Fatalf("create source order review: created=%v err=%v",created,err)}
	snapshot,err:=store.ResolveOrderReviewModerationSource(ctx,tenantID,review.ID)
	if err!=nil{t.Fatalf("resolve order review source: %v",err)}
	if snapshot.SourceType!="order_review"||snapshot.SourceID!=review.ID||snapshot.AuthorIdentityID!=customerID{
		t.Fatalf("unexpected source provenance: %#v",snapshot)
	}
	if _,_,err=snapshot.Validate();err!=nil{t.Fatalf("order review snapshot invalid: %v",err)}
	if _,err=store.ResolveOrderReviewModerationSource(ctx,"different-tenant",review.ID);!errors.Is(err,ErrModerationSourceNotFound){
		t.Fatalf("cross-tenant source resolution error=%v",err)
	}
	var originalText string
	if err=pool.QueryRow(ctx,`SELECT review_text FROM order_reviews WHERE id=$1`,review.ID).Scan(&originalText);err!=nil{t.Fatal(err)}
	if originalText!="source record remains unchanged"{t.Fatalf("source record changed: %q",originalText)}
}
