package marketplace

import (
    "errors"
    "os"
    "path/filepath"
    "sync"
    "fmt"
    "testing"
)

func TestFinanceCaseCumulativeExposurePostgres(t *testing.T) {
    pool,ctx:=newFinanceApplicationPool(t)
    for _,name:=range []string{"045_finance_case_workflows.sql","054_finance_case_source_exposure_index.sql","056_finance_case_settlement_mappings.sql","058_chargeback_terminal_reversal_mapping.sql","061_finance_case_terminal_evidence.sql"} {
        raw,err:=os.ReadFile(filepath.Join("..","..","migrations",name))
        if err!=nil{t.Fatalf("read %s: %v",name,err)}
        if _,err=execMigrationScript(ctx,pool,raw);err!=nil{t.Fatalf("apply %s: %v",name,err)}
    }
    store:=&Store{DB:pool}
    requesterID,approverID:=newTestIdentity(t,ctx,pool),newTestIdentity(t,ctx,pool)
    tenant:="finance-exposure-"+newTestID(t)
    for _,identity:=range []string{requesterID,approverID} {
        if _,err:=pool.Exec(ctx,`INSERT INTO identity_memberships(id,identity_id,tenant_id,role)
            VALUES($1,$2,$3,'operator')`,"member-"+identity,identity,tenant);err!=nil{t.Fatal(err)}
        grantID:="grant-"+identity
        if _,err:=pool.Exec(ctx,`INSERT INTO operator_action_grants
            (id,identity_id,tenant_id,action,granted_by_kind,grant_reason)
            VALUES($1,$2,$3,'finance:case:manage','system_bootstrap','exposure integration fixture')`,
            grantID,identity,tenant);err!=nil{t.Fatal(err)}
        if _,err:=pool.Exec(ctx,`INSERT INTO operator_permission_events
            (grant_id,tenant_id,identity_id,action,event_type,actor_kind,reason,after_state)
            VALUES($1,$2,$3,'finance:case:manage','granted','system_bootstrap',
            'exposure integration fixture','{"active":true}'::jsonb)`,grantID,tenant,identity);err!=nil{t.Fatal(err)}
    }
    requester:=Actor{SubjectID:requesterID,TenantID:tenant,Role:RoleOperator}
    approver:=Actor{SubjectID:approverID,TenantID:tenant,Role:RoleOperator}
    customer:=seedOrderPaymentAttributionCustomer(t,ctx,pool,tenant)
    seedOrderPaymentAttributionMarket(t,ctx,pool,"OM","OMR",true)
    orderID:=seedOrderPaymentAttributionOrder(t,ctx,pool,tenant,customer.SubjectID,"requested","OM","OMR",1000)
    op,journalID:=createSucceededOrderCapture(t,ctx,pool,store,customer,orderID,
        "capture-"+orderID,"exposure-"+newTestID(t),1000,"OMR")
    if _,err:=store.AttributeSuccessfulOrderCapture(ctx,op.ID);err!=nil{t.Fatal(err)}

    payoutInput:=FinanceCaseInput{CaseType:FinanceCasePayout,OrderID:orderID,
        SourcePaymentOperationID:op.ID,SourceJournalID:journalID,ProviderCode:"fake",
        ProviderIdempotencyKey:"payout-"+orderID,AmountMinor:400,Currency:"OMR",Reason:"partial payout"}
    payout,created,err:=store.CreateFinanceCase(ctx,requester,payoutInput)
    if err!=nil||!created{t.Fatalf("create payout: %+v created=%v err=%v",payout,created,err)}
    replay,created,err:=store.CreateFinanceCase(ctx,requester,payoutInput)
    if err!=nil||created||replay.ID!=payout.ID{t.Fatalf("same-key replay reserved twice: %+v created=%v err=%v",replay,created,err)}

    refundInput:=FinanceCaseInput{CaseType:FinanceCaseRefund,OrderID:orderID,
        SourcePaymentOperationID:op.ID,SourceJournalID:journalID,ProviderCode:"fake",
        ProviderIdempotencyKey:"refund-"+orderID,AmountMinor:600,Currency:"OMR",Reason:"partial refund"}
    refund,created,err:=store.CreateFinanceCase(ctx,requester,refundInput)
    if err!=nil||!created{t.Fatalf("aggregate 400+600 should fit exactly: %+v created=%v err=%v",refund,created,err)}
    refund,err=store.AcceptFinanceCase(ctx,approver,refund.ID,"approve partial refund")
    if err!=nil{t.Fatal(err)}
    refund,err=store.MarkFinanceCaseProviderUnknown(ctx,approver,refund.ID,"provider timeout; outcome unknown")
    if err!=nil||refund.ProviderOutcome!="unknown"{t.Fatalf("unknown outcome: %+v %v",refund,err)}
    over:=FinanceCaseInput{CaseType:FinanceCaseChargeback,OrderID:orderID,
        SourcePaymentOperationID:op.ID,SourceJournalID:journalID,ProviderCode:"fake",
        ProviderIdempotencyKey:"over-"+orderID,AmountMinor:1,Currency:"OMR",Reason:"over-limit attempt"}
    if _,_,err=store.CreateFinanceCase(ctx,requester,over);!errors.Is(err,ErrFinanceCaseExposureExceeded){
        t.Fatalf("unknown refund must remain reserved at the full cap: %v",err)
    }

    fake:=NewFakePaymentProvider(FakeProviderSuccess,[]byte("offline-fake-webhook-secret-at-least-32-bytes"))
    verifier:=PaymentProviderFinanceCaseWebhookVerifier{Provider:fake,ProviderCode:"fake"}
    payout,err=store.AcceptFinanceCase(ctx,approver,payout.ID,"approve payout")
    if err!=nil{t.Fatal(err)}
    failedPayout:=PaymentWebhook{EventID:"failed-payout-"+orderID,OperationKey:payoutInput.ProviderIdempotencyKey,
        Status:"failed",FailureCode:"provider_declined",AmountMinor:400,Currency:"OMR"}
    body,sig:=signedFinanceCaseWebhook(t,fake,failedPayout)
    payout,_,err=store.ApplyFinanceCaseWebhook(ctx,verifier,body,sig)
    if err!=nil||payout.Status!=FinanceCaseFailed{t.Fatalf("authenticated payout failure: %+v %v",payout,err)}

    // The failed payout releases 400 only after authenticated provider evidence.
    chargeInput:=FinanceCaseInput{CaseType:FinanceCaseChargeback,OrderID:orderID,
        SourcePaymentOperationID:op.ID,SourceJournalID:journalID,ProviderCode:"fake",
        ProviderIdempotencyKey:"chargeback-"+orderID,AmountMinor:400,Currency:"OMR",Reason:"provider dispute"}
    charge,created,err:=store.CreateFinanceCase(ctx,requester,chargeInput)
    if err!=nil||!created{t.Fatalf("failed payout should release its proven 400 exposure: %+v %v",charge,err)}
    charge,err=store.AcceptFinanceCase(ctx,approver,charge.ID,"acknowledge dispute")
    if err!=nil{t.Fatal(err)}
    failedCharge:=PaymentWebhook{EventID:"failed-charge-"+orderID,OperationKey:chargeInput.ProviderIdempotencyKey,
        Status:"failed",FailureCode:"provider_closed",AmountMinor:400,Currency:"OMR"}
    body,sig=signedFinanceCaseWebhook(t,fake,failedCharge)
    charge,_,err=store.ApplyFinanceCaseWebhook(ctx,verifier,body,sig)
    if err!=nil||charge.Status!=FinanceCaseFailed{t.Fatalf("chargeback provider failure: %+v %v",charge,err)}
    if _,_,err=store.CreateFinanceCase(ctx,requester,over);!errors.Is(err,ErrFinanceCaseExposureExceeded){
        t.Fatalf("failed chargeback must remain reserved without authoritative withdrawal/win evidence: %v",err)
    }

    // Distinct concurrent requests serialize on the same immutable source
    // attribution. Only one 600-unit reservation may win against a 1000 cap.
    concurrentOrder:=seedOrderPaymentAttributionOrder(t,ctx,pool,tenant,customer.SubjectID,"requested","OM","OMR",1000)
    concurrentOp,concurrentJournal:=createSucceededOrderCapture(t,ctx,pool,store,customer,concurrentOrder,
        "capture-"+concurrentOrder,"concurrent-"+newTestID(t),1000,"OMR")
    if _,err=store.AttributeSuccessfulOrderCapture(ctx,concurrentOp.ID);err!=nil{t.Fatal(err)}
    var wg sync.WaitGroup
    errs:=make(chan error,2)
    for i:=0;i<2;i++{
        wg.Add(1)
        go func(n int){
            defer wg.Done()
            input:=FinanceCaseInput{CaseType:FinanceCasePayout,OrderID:concurrentOrder,
                SourcePaymentOperationID:concurrentOp.ID,SourceJournalID:concurrentJournal,ProviderCode:"fake",
                ProviderIdempotencyKey:fmt.Sprintf("concurrent-payout-%d-%s",n,concurrentOrder),
                AmountMinor:600,Currency:"OMR",Reason:"concurrent exposure reservation"}
            _,_,createErr:=store.CreateFinanceCase(ctx,requester,input)
            errs<-createErr
        }(i)
    }
    wg.Wait();close(errs)
    successes,exceeded:=0,0
    for createErr:=range errs{
        if createErr==nil{successes++}else if errors.Is(createErr,ErrFinanceCaseExposureExceeded){exceeded++}else{t.Fatalf("unexpected concurrent result: %v",createErr)}
    }
    if successes!=1||exceeded!=1{t.Fatalf("expected one reservation winner and one over-cap rejection; success=%d rejected=%d",successes,exceeded)}
}
