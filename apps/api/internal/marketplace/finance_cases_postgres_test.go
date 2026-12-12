package marketplace

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

)

func signedFinanceCaseWebhook(t *testing.T, provider *FakePaymentProvider, event PaymentWebhook) ([]byte,string) {
	t.Helper()
	payload,err := json.Marshal(event)
	if err != nil { t.Fatal(err) }
	return payload,provider.SignWebhook(payload)
}

func TestFinanceCaseWorkflowPostgres(t *testing.T) {
	pool,ctx := newFinanceApplicationPool(t)
	var err error
	for _,name:=range []string{"004_catalog.sql","006_provider_eligibility.sql","018_dispatch_offers.sql","045_finance_case_workflows.sql","056_finance_case_settlement_mappings.sql","058_chargeback_terminal_reversal_mapping.sql","061_finance_case_terminal_evidence.sql"}{
		raw,readErr:=os.ReadFile(filepath.Join("..","..","migrations",name))
		if readErr!=nil{t.Fatalf("read %s: %v",name,readErr)}
		if _,applyErr:=execMigrationScript(ctx,pool,raw);applyErr!=nil{t.Fatalf("apply %s: %v",name,applyErr)}
	}

	store := &Store{DB:pool}
	requesterID := newTestIdentity(t,ctx,pool)
	approverID := newTestIdentity(t,ctx,pool)
	outsiderID := newTestIdentity(t,ctx,pool)
	tenant := "finance-tenant-"+newTestID(t)
	for _,identity := range []string{requesterID,approverID,outsiderID} {
		if _,err = pool.Exec(ctx,`INSERT INTO identity_memberships(id,identity_id,tenant_id,role)
			VALUES($1,$2,$3,'operator')`,"member-"+identity,identity,tenant); err != nil { t.Fatal(err) }
	}
	customer := seedOrderPaymentAttributionCustomer(t,ctx,pool,tenant)
	professionalIdentity := newTestIdentity(t,ctx,pool)
	professionalProviderID := "provider-income-" + newTestID(t)
	if _,err=pool.Exec(ctx,`INSERT INTO provider_profiles(id,identity_id,tenant_id,display_name)
		VALUES($1,$2,$3,'Finance income contract professional')`,professionalProviderID,professionalIdentity,tenant);err!=nil{t.Fatal(err)}
	professionalActor := Actor{SubjectID:professionalIdentity,TenantID:tenant,Role:RoleProfessional}
	seedAssignedOrder := func(customerID, orderCurrency string, amount int64) string {
		assignedOrderID := "order-" + newTestID(t)
		if _,insertErr:=pool.Exec(ctx,`INSERT INTO orders
			(id,customer_id,idempotency_key,amount_minor,currency,status,tenant_id,scheduled_at,
			 country_code,region_code,city_code,area_code,assigned_provider_id)
			VALUES($1,$2,$3,$4,$5,'requested',$6,now(),'OM','muscat','muscat','al-khuwair',$7)`,
			assignedOrderID,customerID,"order-key-"+assignedOrderID,amount,orderCurrency,tenant,professionalProviderID);insertErr!=nil{t.Fatal(insertErr)}
		roundID,offerID,assignmentID := "income-round-"+newTestID(t),"income-offer-"+newTestID(t),"income-assignment-"+newTestID(t)
		if _,insertErr:=pool.Exec(ctx,`INSERT INTO dispatch_rounds(id,order_id,round_no,fanout_limit,offer_count,expires_at,created_by_identity_id)
			VALUES($1,$2,1,1,1,now()+interval '1 hour',$3)`,roundID,assignedOrderID,requesterID);insertErr!=nil{t.Fatal(insertErr)}
		if _,insertErr:=pool.Exec(ctx,`INSERT INTO dispatch_offers(id,round_id,order_id,provider_id,start_at,end_at,timezone,expires_at,status,decided_at)
			VALUES($1,$2,$3,$4,now()+interval '1 hour',now()+interval '90 minutes','Asia/Muscat',now()+interval '1 hour','accepted',now())`,
			offerID,roundID,assignedOrderID,professionalProviderID);insertErr!=nil{t.Fatal(insertErr)}
		if _,insertErr:=pool.Exec(ctx,`INSERT INTO dispatch_assignments(id,order_id,provider_id,offer_id)
			VALUES($1,$2,$3,$4)`,assignmentID,assignedOrderID,professionalProviderID,offerID);insertErr!=nil{t.Fatal(insertErr)}
		return assignedOrderID
	}
	for _,identity := range []string{requesterID,approverID} {
		grantID := "grant-"+identity
		if _,err = pool.Exec(ctx,`INSERT INTO operator_action_grants
			(id,identity_id,tenant_id,action,granted_by_kind,grant_reason)
			VALUES($1,$2,$3,'finance:case:manage','system_bootstrap','isolated finance integration fixture')`,
			grantID,identity,tenant); err != nil { t.Fatal(err) }
		if _,err = pool.Exec(ctx,`INSERT INTO operator_permission_events
			(grant_id,tenant_id,identity_id,action,event_type,actor_kind,reason,after_state)
			VALUES($1,$2,$3,'finance:case:manage','granted','system_bootstrap',
			'isolated finance integration fixture','{"active":true}'::jsonb)`,grantID,tenant,identity); err != nil { t.Fatal(err) }
	}
	settlementGrantID:="settlement-grant-"+approverID
	if _,err=pool.Exec(ctx,`INSERT INTO operator_action_grants
		(id,identity_id,tenant_id,action,granted_by_kind,grant_reason)
		VALUES($1,$2,$3,'finance:case:settlement-mappings:manage','system_bootstrap','isolated settlement mapping fixture')`,
		settlementGrantID,approverID,tenant);err!=nil{t.Fatal(err)}
	if _,err=pool.Exec(ctx,`INSERT INTO operator_permission_events
		(grant_id,tenant_id,identity_id,action,event_type,actor_kind,reason,after_state)
		VALUES($1,$2,$3,'finance:case:settlement-mappings:manage','granted','system_bootstrap',
		'isolated settlement mapping fixture','{"active":true}'::jsonb)`,settlementGrantID,tenant,approverID);err!=nil{t.Fatal(err)}
	requester := Actor{SubjectID:requesterID,TenantID:tenant,Role:RoleOperator}
	approver := Actor{SubjectID:approverID,TenantID:tenant,Role:RoleOperator}
	outsider := Actor{SubjectID:outsiderID,TenantID:tenant,Role:RoleOperator}

	seedOrderPaymentAttributionMarket(t,ctx,pool,"OM","OMR",true)
	orderID := seedAssignedOrder(customer.SubjectID,"OMR",1000)
	op,journalID := createSucceededOrderCapture(t,ctx,pool,store,customer,orderID,
		"capture-"+orderID,"finance-case-"+newTestID(t),1000,"OMR")
	attribution,err := store.AttributeSuccessfulOrderCapture(ctx,op.ID)
	if err != nil { t.Fatal(err) }
	if _,err = pool.Exec(ctx,`UPDATE payment_operations SET order_id='other-order' WHERE id=$1`,op.ID); err == nil {
		t.Fatal("payment operation order attribution must be immutable")
	}
	if _,err = pool.Exec(ctx,`UPDATE payment_order_attributions SET order_id='other-order' WHERE id=$1`,attribution.ID); err == nil {
		t.Fatal("canonical order/payment attribution must be immutable")
	}
	if _,err = pool.Exec(ctx,`UPDATE payment_order_attribution_events SET reason='tampered' WHERE operation_id=$1`,op.ID); err == nil {
		t.Fatal("canonical attribution evidence must be append-only")
	}

	base := FinanceCaseInput{CaseType:FinanceCasePayout,OrderID:orderID,
		SourcePaymentOperationID:op.ID,SourceJournalID:journalID,ProviderCode:"fake",
		ProviderIdempotencyKey:"payout-"+orderID,AmountMinor:1000,Currency:"OMR",Reason:"Approved payout request"}
	caseRecord,created,err := store.CreateFinanceCase(ctx,requester,base)
	if err != nil || !created || caseRecord.Status != FinanceCaseRequested || caseRecord.SourceAttributionID != attribution.ID { t.Fatalf("create case: %+v %v %v",caseRecord,created,err) }
	replay,created,err := store.CreateFinanceCase(ctx,requester,base)
	if err != nil || created || replay.ID != caseRecord.ID { t.Fatalf("idempotent replay: %+v %v %v",replay,created,err) }
	changed := base
	changed.AmountMinor = 900
	if _,_,err = store.CreateFinanceCase(ctx,requester,changed); !errors.Is(err,ErrPaymentIdempotencyConflict) {
		t.Fatalf("changed request must conflict: %v",err)
	}
	if _,err = store.AcceptFinanceCase(ctx,requester,caseRecord.ID,"self approval"); !errors.Is(err,ErrFinanceCaseConflict) {
		t.Fatalf("requester must not self-approve: %v",err)
	}
	if _,err = store.AcceptFinanceCase(ctx,outsider,caseRecord.ID,"unapproved"); !errors.Is(err,ErrForbidden) {
		t.Fatalf("cross-authority denial: %v",err)
	}
	caseRecord,err = store.AcceptFinanceCase(ctx,approver,caseRecord.ID,"Finance approval recorded")
	if err != nil || caseRecord.Status != FinanceCaseAccepted { t.Fatalf("accept: %+v %v",caseRecord,err) }
	caseRecord,err = store.MarkFinanceCaseProviderUnknown(ctx,approver,caseRecord.ID,"Provider request timed out; outcome unknown")
	if err != nil || caseRecord.Status != FinanceCaseAccepted || caseRecord.ProviderOutcome != "unknown" {
		t.Fatalf("unknown must not be failure or confirmation: %+v %v",caseRecord,err)
	}

	fakeProvider := NewFakePaymentProvider(FakeProviderSuccess,[]byte("offline-fake-webhook-secret-at-least-32-bytes"))
	verifier := PaymentProviderFinanceCaseWebhookVerifier{Provider:fakeProvider,ProviderCode:"fake"}

	// A market/currency without an exact settlement mapping must not fall back
	// to the OM mapping or create a ledger link.
	seedOrderPaymentAttributionMarket(t,ctx,pool,"US","USD",true)
	unmappedOrderID:=seedOrderPaymentAttributionOrder(t,ctx,pool,tenant,customer.SubjectID,"requested","US","USD",1000)
	unmappedOperation,unmappedSourceJournal:=createSucceededOrderCapture(t,ctx,pool,store,customer,unmappedOrderID,
		"capture-"+unmappedOrderID,"finance-case-"+newTestID(t),1000,"USD")
	if _,err=store.AttributeSuccessfulOrderCapture(ctx,unmappedOperation.ID);err!=nil{t.Fatal(err)}
	unmappedInput:=FinanceCaseInput{CaseType:FinanceCasePayout,OrderID:unmappedOrderID,
		SourcePaymentOperationID:unmappedOperation.ID,SourceJournalID:unmappedSourceJournal,ProviderCode:"fake",
		ProviderIdempotencyKey:"payout-no-mapping-"+unmappedOrderID,AmountMinor:1000,Currency:"USD",Reason:"Reject missing market mapping"}
	unmappedCase,_,err:=store.CreateFinanceCase(ctx,requester,unmappedInput)
	if err!=nil{t.Fatal(err)}
	unmappedCase,err=store.AcceptFinanceCase(ctx,approver,unmappedCase.ID,"Approve mapping fail-closed test")
	if err!=nil{t.Fatal(err)}
	unmappedEvent:=PaymentWebhook{EventID:"evt-no-mapping-"+unmappedOrderID,OperationKey:unmappedInput.ProviderIdempotencyKey,
		Status:"succeeded",ExternalReference:"fake-unmapped-payout",AmountMinor:1000,Currency:"USD"}
	unmappedPayload,unmappedSignature:=signedFinanceCaseWebhook(t,fakeProvider,unmappedEvent)
	unmappedCase,_,err=store.ApplyFinanceCaseWebhook(ctx,verifier,unmappedPayload,unmappedSignature)
	if err!=nil{t.Fatal(err)}
	if _,err=store.ReconcileFinanceCase(ctx,approver,unmappedCase.ID,unmappedSourceJournal,"No exact mapping exists");!errors.Is(err,ErrFinanceCaseConflict){
		t.Fatalf("missing settlement mapping must block reconciliation: %v",err)
	}
	var mappingChecks int
	if err=pool.QueryRow(ctx,`SELECT count(*) FROM finance_case_reconciliation_checks WHERE case_id=$1 AND outcome='mapping_unavailable'`,unmappedCase.ID).Scan(&mappingChecks);err!=nil{t.Fatal(err)}
	if mappingChecks!=1{t.Fatalf("expected durable missing-mapping evidence, got %d",mappingChecks)}
	var requestedJournalID string
	if err=pool.QueryRow(ctx,`SELECT requested_journal_id FROM finance_case_reconciliation_checks
		WHERE case_id=$1 AND outcome='mapping_unavailable'`,unmappedCase.ID).Scan(&requestedJournalID);err!=nil{t.Fatal(err)}
	if requestedJournalID!=unmappedSourceJournal{t.Fatalf("missing mapping audit lost requested journal id: %q",requestedJournalID)}
	if err=pool.QueryRow(ctx,`SELECT count(*) FROM finance_case_ledger_links WHERE case_id=$1`,unmappedCase.ID).Scan(&mappingChecks);err!=nil{t.Fatal(err)}
	if mappingChecks!=0{t.Fatal("missing mapping must not create a ledger link")}

	event := PaymentWebhook{EventID:"evt-"+orderID,OperationKey:base.ProviderIdempotencyKey,Status:"succeeded",
		ExternalReference:"fake-payout-ref",AmountMinor:1000,Currency:"OMR"}
	payload,signature := signedFinanceCaseWebhook(t,fakeProvider,event)
	caseRecord,duplicate,err := store.ApplyFinanceCaseWebhook(ctx,verifier,payload,signature)
	if err != nil || duplicate || caseRecord.Status != FinanceCaseProviderConfirmed {
		t.Fatalf("authenticated provider confirmation: %+v duplicate=%v err=%v",caseRecord,duplicate,err)
	}
	caseRecord,duplicate,err = store.ApplyFinanceCaseWebhook(ctx,verifier,payload,signature)
	if err != nil || !duplicate || caseRecord.Status != FinanceCaseProviderConfirmed {
		t.Fatalf("duplicate webhook: %+v duplicate=%v err=%v",caseRecord,duplicate,err)
	}
	changedEvent := event
	changedEvent.Status = "failed"
	changedEvent.ExternalReference = ""
	changedEvent.FailureCode = "late-failure"
	changedPayload,changedSignature := signedFinanceCaseWebhook(t,fakeProvider,changedEvent)
	if _,_,err = store.ApplyFinanceCaseWebhook(ctx,verifier,changedPayload,changedSignature); !errors.Is(err,ErrFinanceCaseWebhookConflict) {
		t.Fatalf("same event id with changed body must conflict: %v",err)
	}

	accountSuffix := newTestID(t)[:8]
	payableAccount,err := store.CreateLedgerAccount(ctx,"finance_case_payable_"+accountSuffix,"OMR","credit")
	if err != nil { t.Fatal(err) }
	cashAccount,err := store.CreateLedgerAccount(ctx,"finance_case_cash_"+accountSuffix,"OMR","debit")
	if err != nil { t.Fatal(err) }
	refundAccount,err := store.CreateLedgerAccount(ctx,"finance_case_refund_"+accountSuffix,"OMR","debit")
	if err != nil { t.Fatal(err) }
	chargebackAccount,err := store.CreateLedgerAccount(ctx,"finance_case_chargeback_"+accountSuffix,"OMR","debit")
	if err != nil { t.Fatal(err) }

	payoutMapping,err:=store.CreateFinanceCaseSettlementMapping(ctx,approver,FinanceCaseSettlementMappingInput{
		MarketID:"OM",Currency:"OMR",CaseType:FinanceCasePayout,
		DebitAccountID:payableAccount.ID,CreditAccountID:cashAccount.ID,
		DebitAccountRole:FinanceSettlementRoleProfessionalPayable,CreditAccountRole:FinanceSettlementRoleCashClearing,
	},"Approved payout settlement mapping")
	if err!=nil{t.Fatalf("create payout mapping: %v",err)}
	refundMapping,err:=store.CreateFinanceCaseSettlementMapping(ctx,approver,FinanceCaseSettlementMappingInput{
		MarketID:"OM",Currency:"OMR",CaseType:FinanceCaseRefund,
		DebitAccountID:refundAccount.ID,CreditAccountID:cashAccount.ID,
		DebitAccountRole:FinanceSettlementRoleSalesReturns,CreditAccountRole:FinanceSettlementRoleCashClearing,
	},"Approved refund settlement mapping")
	if err!=nil{t.Fatalf("create refund mapping: %v",err)}
	_,err=store.CreateFinanceCaseSettlementMapping(ctx,approver,FinanceCaseSettlementMappingInput{
		MarketID:"OM",Currency:"OMR",CaseType:FinanceCaseChargeback,
		DebitAccountID:chargebackAccount.ID,CreditAccountID:cashAccount.ID,
		DebitAccountRole:FinanceSettlementRoleChargebackExpense,CreditAccountRole:FinanceSettlementRoleCashClearing,
	},"Approved chargeback settlement mapping")
	if err!=nil{t.Fatalf("create chargeback mapping: %v",err)}
	reversalMapping,err:=store.CreateFinanceCaseSettlementMapping(ctx,approver,FinanceCaseSettlementMappingInput{
		MarketID:"OM",Currency:"OMR",CaseType:FinanceCasePayoutReversal,
		DebitAccountID:cashAccount.ID,CreditAccountID:payableAccount.ID,
		DebitAccountRole:FinanceSettlementRoleCashClearing,CreditAccountRole:FinanceSettlementRoleProfessionalPayable,
		ReversesMappingID:payoutMapping.ID,
	},"Exact inverse of approved payout mapping")
	if err!=nil{t.Fatalf("create payout reversal mapping: %v",err)}

	payoutJournal,err := store.PostJournal(ctx,"payout-journal-"+orderID,"OMR","payout settlement",
		[]JournalLine{{AccountCode:payableAccount.Code,Side:"debit",AmountMinor:1000,Currency:"OMR"},
			{AccountCode:cashAccount.Code,Side:"credit",AmountMinor:1000,Currency:"OMR"}})
	if err != nil { t.Fatal(err) }
	caseRecord,err = store.ReconcileFinanceCase(ctx,approver,caseRecord.ID,payoutJournal.ID,"Provider statement and journal match")
	if err != nil || caseRecord.Status != FinanceCaseReconciled { t.Fatalf("reconcile payout: %+v %v",caseRecord,err) }
	var linkedMappingID string
	if err=pool.QueryRow(ctx,`SELECT settlement_mapping_id FROM finance_case_ledger_links WHERE case_id=$1`,caseRecord.ID).Scan(&linkedMappingID);err!=nil{t.Fatal(err)}
	if linkedMappingID!=payoutMapping.ID{t.Fatalf("payout link used mapping %q, want %q",linkedMappingID,payoutMapping.ID)}

	incomeFrom,incomeTo := time.Now().UTC().Add(-time.Hour),time.Now().UTC().Add(time.Hour)
	allocations,err := store.ListFinanceProfessionalPayableAllocations(ctx,professionalActor,incomeFrom,incomeTo,10)
	if err!=nil{t.Fatalf("read reconciled professional payout allocation: %v",err)}
	if len(allocations)!=1 || !allocations[0].Included || allocations[0].IsReversal ||
		allocations[0].CaseID!=caseRecord.ID || allocations[0].TenantID!=tenant ||
		allocations[0].ProfessionalIdentityID!=professionalIdentity || allocations[0].ProviderID!=professionalProviderID ||
		allocations[0].ReconciledAt==nil || allocations[0].OrderID!=orderID ||
		allocations[0].SourcePaymentOperationID!=op.ID || allocations[0].SourceAttributionID!=attribution.ID ||
		allocations[0].SourceJournalID!=journalID || allocations[0].ReconciledJournalID!=payoutJournal.ID ||
		allocations[0].SettlementMappingID!=payoutMapping.ID || allocations[0].AmountMinor!=1000 || allocations[0].Currency!="OMR" {
		t.Fatalf("Finance allocation contract did not return exact reconciled payout provenance: %#v",allocations)
	}
	if _,err=store.ListFinanceProfessionalPayableAllocations(ctx,Actor{SubjectID:professionalIdentity,TenantID:"other-tenant",Role:RoleProfessional},incomeFrom,incomeTo,10);err!=nil{
		t.Fatalf("cross-tenant query should return an empty result without error: %v",err)
	}else{
		otherTenantAllocations,_:=store.ListFinanceProfessionalPayableAllocations(ctx,Actor{SubjectID:professionalIdentity,TenantID:"other-tenant",Role:RoleProfessional},incomeFrom,incomeTo,10)
		if len(otherTenantAllocations)!=0{t.Fatalf("cross-tenant allocations leaked: %#v",otherTenantAllocations)}
	}

	// A payout reversal is a separate approved case and must point to a
	// compensating journal that reverses the payout journal, not the capture.
	reversalInput := FinanceCaseInput{CaseType:FinanceCasePayoutReversal,OrderID:orderID,
		SourcePaymentOperationID:op.ID,SourceJournalID:journalID,ProviderCode:"fake",
		ProviderIdempotencyKey:"payout-reversal-"+orderID,AmountMinor:1000,Currency:"OMR",
		ReversalOfCaseID:caseRecord.ID,Reason:"Approved payout reversal"}
	reversal,_,err := store.CreateFinanceCase(ctx,requester,reversalInput)
	if err != nil { t.Fatalf("create payout reversal: %v",err) }
	reversal,err = store.AcceptFinanceCase(ctx,approver,reversal.ID,"Approve reversal")
	if err != nil { t.Fatal(err) }
	reversalEvent := PaymentWebhook{EventID:"evt-reversal-"+orderID,OperationKey:reversalInput.ProviderIdempotencyKey,
		Status:"succeeded",ExternalReference:"fake-reversal-ref",AmountMinor:1000,Currency:"OMR"}
	reversalPayload,reversalSignature := signedFinanceCaseWebhook(t,fakeProvider,reversalEvent)
	reversal,_,err = store.ApplyFinanceCaseWebhook(ctx,verifier,reversalPayload,reversalSignature)
	if err != nil { t.Fatal(err) }
	pendingReversalAttempt := FinanceCaseInput{CaseType:FinanceCaseRefund,OrderID:orderID,
		SourcePaymentOperationID:op.ID,SourceJournalID:journalID,ProviderCode:"fake",
		ProviderIdempotencyKey:"refund-before-reversal-reconcile-"+orderID,AmountMinor:1,Currency:"OMR",
		Reason:"Pending reversal must not release exposure"}
	if _,_,err = store.CreateFinanceCase(ctx,requester,pendingReversalAttempt); !errors.Is(err,ErrFinanceCaseExposureExceeded) {
		t.Fatalf("pending payout reversal must not offset original exposure: %v",err)
	}
	compensation,err := store.ReverseJournal(ctx,"reverse-payout-"+orderID,payoutJournal.ID,"Payout reversal")
	if err != nil { t.Fatal(err) }
	reversal,err = store.ReconcileFinanceCase(ctx,approver,reversal.ID,compensation.ID,"Compensating journal confirmed")
	if err != nil || reversal.Status != FinanceCaseReconciled { t.Fatalf("reconcile reversal: %+v %v",reversal,err) }
	if err=pool.QueryRow(ctx,`SELECT settlement_mapping_id FROM finance_case_ledger_links WHERE case_id=$1`,reversal.ID).Scan(&linkedMappingID);err!=nil{t.Fatal(err)}
	if linkedMappingID!=reversalMapping.ID{t.Fatalf("payout reversal link used mapping %q, want %q",linkedMappingID,reversalMapping.ID)}
	allocations,err = store.ListFinanceProfessionalPayableAllocations(ctx,professionalActor,incomeFrom,incomeTo,10)
	if err!=nil{t.Fatalf("read payout and reversal allocations: %v",err)}
	if len(allocations)!=2{t.Fatalf("expected payout plus exact reversal source records, got %#v",allocations)}
	seenPayout,seenReversal:=false,false
	for _,allocation:=range allocations{
		if !allocation.Included{t.Fatalf("exact reconciled payout/reversal unexpectedly excluded: %#v",allocation)}
		if allocation.CaseID==caseRecord.ID && !allocation.IsReversal{seenPayout=true}
		if allocation.CaseID==reversal.ID && allocation.IsReversal && allocation.ReversalOfCaseID==caseRecord.ID &&
			allocation.ReconciledJournalID==compensation.ID && allocation.ReconciledAt!=nil &&
			allocation.SettlementMappingID==reversalMapping.ID{seenReversal=true}
	}
	if !seenPayout||!seenReversal{t.Fatalf("payout reversal provenance missing: %#v",allocations)}

	// A compensating journal cannot be reused to reconcile an unrelated refund.
	wrongJournalInput := FinanceCaseInput{CaseType:FinanceCaseRefund,OrderID:orderID,
		SourcePaymentOperationID:op.ID,SourceJournalID:journalID,ProviderCode:"fake",
		ProviderIdempotencyKey:"refund-wrong-reversal-"+orderID,AmountMinor:1000,Currency:"OMR",Reason:"Reject unrelated reversal"}
	wrongJournalCase,_,err := store.CreateFinanceCase(ctx,requester,wrongJournalInput)
	if err != nil { t.Fatal(err) }
	wrongJournalCase,err = store.AcceptFinanceCase(ctx,approver,wrongJournalCase.ID,"Approve refund reconciliation test")
	if err != nil { t.Fatal(err) }
	wrongJournalEvent := PaymentWebhook{EventID:"evt-wrong-reversal-"+orderID,
		OperationKey:wrongJournalInput.ProviderIdempotencyKey,Status:"succeeded",
		ExternalReference:"fake-refund-ref",AmountMinor:1000,Currency:"OMR"}
	wrongJournalPayload,wrongJournalSignature := signedFinanceCaseWebhook(t,fakeProvider,wrongJournalEvent)
	wrongJournalCase,_,err = store.ApplyFinanceCaseWebhook(ctx,verifier,wrongJournalPayload,wrongJournalSignature)
	if err != nil { t.Fatal(err) }
	if _,err = store.ReconcileFinanceCase(ctx,approver,wrongJournalCase.ID,compensation.ID,
		"Reject unrelated compensating journal"); !errors.Is(err,ErrFinanceCaseConflict) {
		t.Fatalf("ordinary refund must not reconcile to a reversal journal: %v",err)
	}
	var wrongJournalMappingID string
	if err=pool.QueryRow(ctx,`SELECT settlement_mapping_id FROM finance_case_reconciliation_checks
		WHERE case_id=$1 AND outcome='account_mismatch'`,wrongJournalCase.ID).Scan(&wrongJournalMappingID);err!=nil{t.Fatal(err)}
	if wrongJournalMappingID!=refundMapping.ID{t.Fatalf("wrong journal audit mapping %q, want %q",wrongJournalMappingID,refundMapping.ID)}

	// Partial provider failure is a terminal failed case and never links a journal.
	// Continue the timeout, chargeback and discrepancy cases against a
	// fresh capture so the fully reserved wrong-journal case above remains
	// isolated at its original source-capture ceiling.
	orderID2 := seedAssignedOrder(customer.SubjectID,"OMR",1000)
	op2,journalID2 := createSucceededOrderCapture(t,ctx,pool,store,customer,orderID2,
		"capture-"+orderID2,"finance-case-"+newTestID(t),1000,"OMR")
	if _,err = store.AttributeSuccessfulOrderCapture(ctx,op2.ID); err != nil { t.Fatal(err) }
	orderID,op,journalID = orderID2,op2,journalID2

	refundInput := FinanceCaseInput{CaseType:FinanceCaseRefund,OrderID:orderID,
		SourcePaymentOperationID:op.ID,SourceJournalID:journalID,ProviderCode:"fake",
		ProviderIdempotencyKey:"refund-failed-"+orderID,AmountMinor:250,Currency:"OMR",Reason:"Refund request"}
	refund,_,err := store.CreateFinanceCase(ctx,requester,refundInput)
	if err != nil { t.Fatal(err) }
	refund,err = store.AcceptFinanceCase(ctx,approver,refund.ID,"Approve refund request")
	if err != nil { t.Fatal(err) }
	failedEvent := PaymentWebhook{EventID:"evt-refund-failed-"+orderID,OperationKey:refundInput.ProviderIdempotencyKey,
		Status:"failed",FailureCode:"provider_declined",AmountMinor:250,Currency:"OMR"}
	failedPayload,failedSignature := signedFinanceCaseWebhook(t,fakeProvider,failedEvent)
	refund,_,err = store.ApplyFinanceCaseWebhook(ctx,verifier,failedPayload,failedSignature)
	if err != nil || refund.Status != FinanceCaseFailed { t.Fatalf("failed provider operation: %+v %v",refund,err) }
	var links int
	if err = pool.QueryRow(ctx,`SELECT count(*) FROM finance_case_ledger_links WHERE case_id=$1`,refund.ID).Scan(&links); err != nil { t.Fatal(err) }
	if links != 0 { t.Fatal("failed provider operation must not have a ledger link") }

	// Timeout-after-effect is recovered by a read-only query using the exact
	// original provider idempotency key; an unknown query result changes nothing.
	queryInput := FinanceCaseInput{CaseType:FinanceCaseRefund,OrderID:orderID,
		SourcePaymentOperationID:op.ID,SourceJournalID:journalID,ProviderCode:"fake",
		ProviderIdempotencyKey:"refund-query-"+orderID,AmountMinor:200,Currency:"OMR",Reason:"Query recovery test"}
	queryCase,_,err := store.CreateFinanceCase(ctx,requester,queryInput)
	if err != nil { t.Fatal(err) }
	queryCase,err = store.AcceptFinanceCase(ctx,approver,queryCase.ID,"Approve query recovery test")
	if err != nil { t.Fatal(err) }
	queryCase,err = store.MarkFinanceCaseProviderUnknown(ctx,approver,queryCase.ID,"Request timed out after possible provider effect")
	if err != nil { t.Fatal(err) }
	queryProvider := NewFakePaymentProvider(FakeProviderTimeoutBefore,[]byte("offline-fake-webhook-secret-at-least-32-bytes"))
	queryRequest := PaymentRequest{IdempotencyKey:queryInput.ProviderIdempotencyKey,AmountMinor:200,Currency:"OMR",Reference:orderID}
	if _,err = queryProvider.Refund(ctx,queryRequest); !errors.Is(err,context.DeadlineExceeded) {
		t.Fatalf("timeout-before-effect fixture: %v",err)
	}
	queryCase,err = store.ResolveUnknownFinanceCase(ctx,approver,queryCase.ID,queryProvider)
	if err != nil || queryCase.Status != FinanceCaseAccepted || queryCase.ProviderOutcome != "unknown" {
		t.Fatalf("timeout-before-effect query must preserve unknown state: %+v %v",queryCase,err)
	}
	queryProvider.Mode = FakeProviderTimeoutAfter
	if _,err = queryProvider.Refund(ctx,queryRequest); !errors.Is(err,ErrProviderOutcomeUnknown) {
		t.Fatalf("timeout-after-effect fixture: %v",err)
	}
	queryCase,err = store.ResolveUnknownFinanceCase(ctx,approver,queryCase.ID,queryProvider)
	if err != nil || queryCase.Status != FinanceCaseProviderConfirmed {
		t.Fatalf("authoritative query recovery: %+v %v",queryCase,err)
	}
	if queryProvider.Calls() != 2 {
		t.Fatalf("provider query must not submit or retry operations: calls=%d",queryProvider.Calls())
	}

	// A race between distinct provider outcomes for one chargeback has exactly
	// one winner; the late/out-of-order outcome cannot regress the terminal case.
	chargeInput := FinanceCaseInput{CaseType:FinanceCaseChargeback,OrderID:orderID,
		SourcePaymentOperationID:op.ID,SourceJournalID:journalID,ProviderCode:"fake",
		ProviderIdempotencyKey:"chargeback-race-"+orderID,AmountMinor:300,Currency:"OMR",Reason:"Provider dispute opened"}
	charge,_,err := store.CreateFinanceCase(ctx,requester,chargeInput)
	if err != nil { t.Fatal(err) }
	charge,err = store.AcceptFinanceCase(ctx,approver,charge.ID,"Acknowledge provider dispute case")
	if err != nil { t.Fatal(err) }
	events := []PaymentWebhook{
		{EventID:"charge-confirmed-"+orderID,OperationKey:chargeInput.ProviderIdempotencyKey,
			Status:"succeeded",ExternalReference:"fake-chargeback-ref",AmountMinor:300,Currency:"OMR"},
		{EventID:"charge-failed-"+orderID,OperationKey:chargeInput.ProviderIdempotencyKey,
			Status:"failed",FailureCode:"provider_closed",AmountMinor:300,Currency:"OMR"},
	}
	var wg sync.WaitGroup
	results := make(chan error,2)
	for _,e := range events {
		wg.Add(1)
		go func(event PaymentWebhook) {
			defer wg.Done()
			body,_ := json.Marshal(event)
			_,_,applyErr := store.ApplyFinanceCaseWebhook(ctx,verifier,body,fakeProvider.SignWebhook(body))
			results <- applyErr
		}(e)
	}
	wg.Wait(); close(results)
	successes := 0
	for applyErr := range results { if applyErr == nil { successes++ } }
	if successes != 1 { t.Fatalf("chargeback race must have one terminal winner, got %d",successes) }

	// A confirmed chargeback with a mismatched journal is recorded as a durable
	// discrepancy, not silently linked or used to mutate the ledger.
	mismatchInput := chargeInput
	mismatchInput.ProviderIdempotencyKey = "chargeback-mismatch-"+orderID
	mismatch,_,err := store.CreateFinanceCase(ctx,requester,mismatchInput)
	if err != nil { t.Fatal(err) }
	mismatch,err = store.AcceptFinanceCase(ctx,approver,mismatch.ID,"Review separate provider dispute")
	if err != nil { t.Fatal(err) }
	mismatchEvent := PaymentWebhook{EventID:"evt-chargeback-mismatch-"+orderID,OperationKey:mismatchInput.ProviderIdempotencyKey,
		Status:"succeeded",ExternalReference:"fake-chargeback-mismatch-ref",AmountMinor:300,Currency:"OMR"}
	mismatchPayload,mismatchSignature := signedFinanceCaseWebhook(t,fakeProvider,mismatchEvent)
	mismatch,_,err = store.ApplyFinanceCaseWebhook(ctx,verifier,mismatchPayload,mismatchSignature)
	if err != nil || mismatch.Status != FinanceCaseProviderConfirmed { t.Fatalf("confirm discrepancy case: %+v %v",mismatch,err) }

	// A confirmed chargeback with a mismatched journal is recorded as a durable
	// discrepancy, not silently linked or used to mutate the ledger.
	var current FinanceCase
	if err = pool.QueryRow(ctx,`SELECT `+financeCaseColumns+` FROM finance_cases WHERE id=$1`,mismatch.ID).Scan(
		&current.ID,&current.TenantID,&current.CaseType,&current.OrderID,&current.SourcePaymentOperationID,&current.SourceAttributionID,
		&current.SourceJournalID,&current.ProviderCode,&current.ProviderIdempotencyKey,&current.AmountMinor,&current.Currency,
		&current.Status,&current.ProviderOutcome,&current.RequestedByIdentityID,&current.AcceptedByIdentityID,
		&current.AcceptanceReason,&current.RequestReason,&current.FailureCode,&current.ReversalOfCaseID,
		&current.ReconciledJournalID,&current.CreatedAt,&current.UpdatedAt); err != nil { t.Fatal(err) }
	if current.Status == FinanceCaseProviderConfirmed {
		mismatchJournal,postErr := store.PostJournal(ctx,"mismatch-"+orderID,"OMR","mismatched journal",
			[]JournalLine{{AccountCode:payableAccount.Code,Side:"debit",AmountMinor:299,Currency:"OMR"},
				{AccountCode:cashAccount.Code,Side:"credit",AmountMinor:299,Currency:"OMR"}})
		if postErr != nil { t.Fatal(postErr) }
		if _,err = store.ReconcileFinanceCase(ctx,approver,current.ID,mismatchJournal.ID,"Investigate amount discrepancy"); !errors.Is(err,ErrFinanceCaseConflict) {
			t.Fatalf("mismatched journal must not reconcile: %v",err)
		}
		if err = pool.QueryRow(ctx,`SELECT count(*) FROM finance_case_reconciliation_checks
			WHERE case_id=$1 AND outcome='amount_mismatch'`,current.ID).Scan(&links); err != nil { t.Fatal(err) }
		if links != 1 { t.Fatalf("expected durable amount discrepancy, got %d",links) }
	}

	unknownPayoutInput := FinanceCaseInput{CaseType:FinanceCasePayout,OrderID:orderID,
		SourcePaymentOperationID:op.ID,SourceJournalID:journalID,ProviderCode:"fake",
		ProviderIdempotencyKey:"payout-unknown-"+orderID,AmountMinor:100,Currency:"OMR",
		Reason:"Unknown payout outcome must be excluded"}
	unknownPayout,_,err := store.CreateFinanceCase(ctx,requester,unknownPayoutInput)
	if err!=nil{t.Fatalf("create unknown payout case: %v",err)}
	unknownPayout,err=store.AcceptFinanceCase(ctx,approver,unknownPayout.ID,"Approve unknown payout test")
	if err!=nil{t.Fatal(err)}
	unknownPayout,err=store.MarkFinanceCaseProviderUnknown(ctx,approver,unknownPayout.ID,"Provider outcome remains unknown")
	if err!=nil{t.Fatal(err)}
	allocationRows,err := store.ListFinanceProfessionalPayableAllocations(ctx,professionalActor,incomeFrom,incomeTo,20)
	if err!=nil{t.Fatalf("read excluded payout and non-payout cases: %v",err)}
	unknownExcluded,nonPayoutExcluded:=false,false
	for _,allocation:=range allocationRows{
		if allocation.CaseID==unknownPayout.ID && !allocation.Included &&
			allocation.ExclusionReason=="provider_outcome_unknown"{unknownExcluded=true}
		if (allocation.CaseType==FinanceCaseRefund||allocation.CaseType==FinanceCaseChargeback) &&
			!allocation.Included && allocation.ExclusionReason=="not_professional_payout"{nonPayoutExcluded=true}
	}
	if !unknownExcluded||!nonPayoutExcluded{
		t.Fatalf("unknown payout and non-payout cases must be explicitly excluded: %#v",allocationRows)
	}
}
