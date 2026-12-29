package marketplace

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestInspectionQuoteRequiresCustomerApprovalPostgres(t *testing.T) {
	dsn:=os.Getenv("TEST_DATABASE_URL")
	if dsn=="" { t.Skip("TEST_DATABASE_URL is not configured") }
	ctx,cancel:=context.WithTimeout(context.Background(),30*time.Second)
	defer cancel()
	pool,err:=pgxpool.New(ctx,dsn)
	if err!=nil { t.Fatal(err) }
	defer pool.Close()
	for _,name:=range []string{"001_walking_skeleton.sql","002_identity.sql","022_identity_memberships.sql","023_order_tenant_scope.sql","004_catalog.sql","005_pricing.sql","006_provider_eligibility.sql","007_market_config.sql","013_inspection_quotes.sql","014_quote_variations.sql","015_order_schedule.sql","017_provider_availability.sql","018_dispatch_offers.sql","025_auth_devices.sql","052_identity_membership_lifecycle.sql","063_order_variation_commands.sql","065_inspection_quote_commands.sql","072_provider_market_memberships.sql","073_provider_service_area_lifecycle.sql","076_provider_lifecycle_traffic_class.sql","096_order_lifecycle_state_machine.sql",} {
		migration,readErr:=os.ReadFile(filepath.Join("..","..","migrations",name))
		if readErr!=nil { t.Fatal(readErr) }
		if _,err=execMigrationScript(ctx, pool, migration); err!=nil { t.Fatalf("apply %s: %v",name,err) }
	}
	store:=&Store{DB:pool}
	writeProviderServiceAreaCatalog(t,"OM")
	identities:=make([]string,3)
	for i:=range identities {
		identities[i],err=newID()
		if err!=nil { t.Fatal(err) }
		phone:=fmt.Sprintf("+1995%011d",(time.Now().UnixNano()+int64(i))%100_000_000_000)
		if _,err=pool.Exec(ctx,`INSERT INTO phone_identities(id,phone_e164) VALUES($1,$2)`,identities[i],phone); err!=nil { t.Fatal(err) }
	}
	customer:=Actor{SubjectID:identities[0],TenantID:"market-a",Role:RoleCustomer}
	professional:=Actor{SubjectID:identities[1],TenantID:"market-a",Role:RoleProfessional}
	operator:=Actor{SubjectID:identities[2],TenantID:"market-a",Role:RoleOperator}
	if err=store.EnsureIdentityMembership(ctx,customer.SubjectID,customer.TenantID,RoleCustomer); err!=nil { t.Fatal(err) }
	if err=store.EnsureIdentityMembership(ctx,professional.SubjectID,professional.TenantID,RoleProfessional); err!=nil { t.Fatal(err) }
	if err=ensureTestOperatorGrants(ctx,pool,operator,ActionProviderVerify); err!=nil { t.Fatal(err) }

	category,err:=store.CreateCategory(ctx,nil,fmt.Sprintf("repair-%d",time.Now().UnixNano()),"Repair")
	if err!=nil { t.Fatal(err) }
	menu,err:=store.CreatePriceMenu(ctx,category.ID,"inspection-repair")
	if err!=nil { t.Fatal(err) }
	if _,err=store.CreatePriceVersion(ctx,menu.ID,1000,"OMR"); err!=nil { t.Fatal(err) }
	order,created,err:=store.CreateOrderFromPrice(ctx,customer.SubjectID,"quote-order-"+fmt.Sprint(time.Now().UnixNano()),menu.ID)
	if err!=nil || !created { t.Fatalf("create priced order: %#v created=%v err=%v",order,created,err) }
	if _,err=pool.Exec(ctx,`UPDATE orders SET tenant_id=$2 WHERE id=$1`,order.ID,customer.TenantID); err!=nil { t.Fatal(err) }
	order,err=store.TransitionOrder(ctx,order.ID,"accepted")
	if err!=nil || order.Status!="accepted" { t.Fatalf("accept order: %#v %v",order,err) }
	assertLifecycleState:=func(expected OrderLifecycleState) {
		t.Helper()
		var state string
		if queryErr:=pool.QueryRow(ctx,`SELECT internal_state FROM orders WHERE id=$1`,order.ID).Scan(&state);queryErr!=nil {
			t.Fatal(queryErr)
		}
		if state!=string(expected) {
			t.Fatalf("order lifecycle state=%q, want %s",state,expected)
		}
	}
	assertLifecycleState(OrderLifecycleAccepted)

	provider,err:=store.CreateProviderProfile(ctx,professional,"Licensed repair professional")
	if err!=nil { t.Fatal(err) }
	if err=store.AddProviderSkill(ctx,professional,provider.ID,category.ID); err!=nil { t.Fatal(err) }
	enrollProviderMarketForTest(t,ctx,pool,store,professional,"OM")
	if err=store.AddProviderServiceArea(ctx,professional,provider.ID,"OM","muscat-region","muscat-city","al-khuwair"); err!=nil { t.Fatal(err) }
	if err=store.VerifyProviderProfile(ctx,operator,provider.ID); err!=nil { t.Fatal(err) }
	if err=store.VerifyProviderSkill(ctx,operator,provider.ID,category.ID); err!=nil { t.Fatal(err) }
	if err=store.SetProviderActive(ctx,operator,provider.ID,true); err!=nil { t.Fatal(err) }
	if _,_,err=store.CreateQuoteWithIdempotency(ctx,professional,order.ID,"unassigned-order-"+order.ID,"unassigned order",time.Now().UTC().Add(time.Hour),
		[]QuoteLineInput{{Code:"labor",Description:"Labor",Quantity:1,UnitAmountMinor:100}},nil); !errors.Is(err,ErrQuoteOrderNotReady) {
		t.Fatalf("quote creation must require an accepted provider assignment: %v",err)
	}

	roundID,err:=newID()
	if err!=nil { t.Fatal(err) }
	offerID,err:=newID()
	if err!=nil { t.Fatal(err) }
	assignmentID,err:=newID()
	if err!=nil { t.Fatal(err) }
	now:=time.Now().UTC()
	if _,err=pool.Exec(ctx,`INSERT INTO dispatch_rounds(id,order_id,round_no,fanout_limit,offer_count,expires_at,created_by_identity_id)
		VALUES($1,$2,1,1,1,$3,$4)`,roundID,order.ID,now.Add(time.Hour),operator.SubjectID); err!=nil { t.Fatal(err) }
	if _,err=pool.Exec(ctx,`INSERT INTO dispatch_offers(id,round_id,order_id,provider_id,start_at,end_at,timezone,status,expires_at,decided_at,offered_at)
		VALUES($1,$2,$3,$4,$5,$6,'UTC','accepted',$7,$8,$9)`,
		offerID,roundID,order.ID,provider.ID,now,now.Add(time.Hour),now.Add(time.Hour),now,now); err!=nil { t.Fatal(err) }
	if _,err=pool.Exec(ctx,`INSERT INTO dispatch_assignments(id,order_id,provider_id,offer_id) VALUES($1,$2,$3,$4)`,
		assignmentID,order.ID,provider.ID,offerID); err!=nil { t.Fatal(err) }
	if _,err=pool.Exec(ctx,`UPDATE orders SET assigned_provider_id=$2 WHERE id=$1`,order.ID,provider.ID); err!=nil { t.Fatal(err) }

	otherIdentity,err:=newID()
	if err!=nil { t.Fatal(err) }
	otherPhone:=fmt.Sprintf("+1995%011d",(time.Now().UnixNano()+7)%100_000_000_000)
	if _,err=pool.Exec(ctx,`INSERT INTO phone_identities(id,phone_e164) VALUES($1,$2)`,otherIdentity,otherPhone); err!=nil { t.Fatal(err) }
	otherProfessional:=Actor{SubjectID:otherIdentity,TenantID:"market-a",Role:RoleProfessional}
	if err=store.EnsureIdentityMembership(ctx,otherProfessional.SubjectID,otherProfessional.TenantID,RoleProfessional); err!=nil { t.Fatal(err) }
	otherProvider,err:=store.CreateProviderProfile(ctx,otherProfessional,"Other licensed repair professional")
	if err!=nil { t.Fatal(err) }
	if err=store.AddProviderSkill(ctx,otherProfessional,otherProvider.ID,category.ID); err!=nil { t.Fatal(err) }
	enrollProviderMarketForTest(t,ctx,pool,store,otherProfessional,"OM")
	if err=store.AddProviderServiceArea(ctx,otherProfessional,otherProvider.ID,"OM","test-region","test-city","test-area"); err!=nil { t.Fatal(err) }
	if err=store.VerifyProviderProfile(ctx,operator,otherProvider.ID); err!=nil { t.Fatal(err) }
	if err=store.VerifyProviderSkill(ctx,operator,otherProvider.ID,category.ID); err!=nil { t.Fatal(err) }
	if err=store.SetProviderActive(ctx,operator,otherProvider.ID,true); err!=nil { t.Fatal(err) }
	if _,_,err=store.CreateQuoteWithIdempotency(ctx,otherProfessional,order.ID,"wrong-provider-"+order.ID,"wrong provider",time.Now().UTC().Add(time.Hour),
		[]QuoteLineInput{{Code:"labor",Description:"Labor",Quantity:1,UnitAmountMinor:100}},nil); !errors.Is(err,ErrForbidden) {
		t.Fatalf("only the assigned professional may create an inspection quote: %v",err)
	}

	expires:=time.Now().UTC().Add(time.Hour)
	quoteScope:="Replace damaged socket and inspect wiring"
	quoteLines:=[]QuoteLineInput{
		{Code:"labor",Description:"Electrical labor",Quantity:2,UnitAmountMinor:1200},
		{Code:"parts",Description:"Replacement socket",Quantity:1,UnitAmountMinor:300},
	}
	quoteEvidence:=[]QuoteEvidenceInput{{Kind:"photo",Reference:"evidence://inspection/socket-photo-1"}}
	quoteKey:="quote-create-"+order.ID
	var createResults [2]InspectionQuote
	var createCreated [2]bool
	var createErrors [2]error
	var createWG sync.WaitGroup
	for i:=range createResults {
		createWG.Add(1)
		go func(i int) {
			defer createWG.Done()
			createResults[i],createCreated[i],createErrors[i]=store.CreateQuoteWithIdempotency(
				ctx,professional,order.ID,quoteKey,quoteScope,expires,quoteLines,quoteEvidence,
			)
		}(i)
	}
	createWG.Wait()
	createdCount:=0
	for i,createErr:=range createErrors {
		if createErr!=nil { t.Fatalf("concurrent quote creation %d: %v",i,createErr) }
		if createResults[i].ID!=createResults[0].ID { t.Fatalf("concurrent same-key quote creation must return one immutable quote: %#v",createResults) }
		if createCreated[i] { createdCount++ }
	}
	if createdCount!=1 { t.Fatalf("concurrent same-key quote creation must commit once, created=%d",createdCount) }
	quote:=createResults[0]
	replayedQuote,created,err:=store.CreateQuoteWithIdempotency(ctx,professional,order.ID,quoteKey,quoteScope,expires,quoteLines,quoteEvidence)
	if err!=nil || created || replayedQuote.ID!=quote.ID { t.Fatalf("exact quote creation replay: %#v created=%v err=%v",replayedQuote,created,err) }
	changedLines:=[]QuoteLineInput{{Code:"labor",Description:"Electrical labor",Quantity:2,UnitAmountMinor:1201}}
	if _,_,err=store.CreateQuoteWithIdempotency(ctx,professional,order.ID,quoteKey,quoteScope,expires,changedLines,quoteEvidence); !errors.Is(err,ErrQuoteIdempotencyConflict) {
		t.Fatalf("same quote idempotency key with changed request must conflict: %v",err)
	}
	unlinkedProfessional:=Actor{SubjectID:"unlinked-professional",TenantID:"market-a",Role:RoleProfessional}
	if _,_,err=store.CreateQuoteWithIdempotency(ctx,unlinkedProfessional,order.ID,"unlinked-professional-"+order.ID,"unlinked",time.Now().UTC().Add(time.Hour),[]QuoteLineInput{{Code:"labor",Description:"Labor",Quantity:1,UnitAmountMinor:100}},nil); !errors.Is(err,ErrForbidden) {
		t.Fatalf("professional without active tenant membership must not create quote: %v",err)
	}
	unlinkedCustomer:=Actor{SubjectID:"unlinked-customer",TenantID:"market-a",Role:RoleCustomer}
	if _,err=store.ApproveQuote(ctx,unlinkedCustomer,quote.ID); !errors.Is(err,ErrForbidden) {
		t.Fatalf("customer without active tenant membership must not decide quote: %v",err)
	}
	if quote.TotalMinor!=2700 || quote.Currency!="OMR" || quote.RevisionNo!=1 || len(quote.Lines)!=2 || len(quote.Evidence)!=1 {
		t.Fatalf("unexpected quote snapshot: %#v",quote)
	}
	if _,err=store.ApproveQuote(ctx,professional,quote.ID); !errors.Is(err,ErrForbidden) {
		t.Fatalf("professional cannot approve customer quote: %v",err)
	}
	if _,err=store.AcceptQuote(ctx,professional,quote.ID); !errors.Is(err,ErrQuoteStateConflict) {
		t.Fatalf("provider cannot accept before customer approval: %v",err)
	}
	wrongCustomer:=Actor{SubjectID:"another-customer",TenantID:"market-a",Role:RoleCustomer}
	if _,err=store.ApproveQuote(ctx,wrongCustomer,quote.ID); !errors.Is(err,ErrForbidden) {
		t.Fatalf("another customer cannot approve quote: %v",err)
	}
	var approvalResults [2]QuoteDecision
	var approvalErrors [2]error
	var approvalWG sync.WaitGroup
	for i:=range approvalResults {
		approvalWG.Add(1)
		go func(i int) {
			defer approvalWG.Done()
			approvalResults[i],approvalErrors[i]=store.ApproveQuote(ctx,customer,quote.ID)
		}(i)
	}
	approvalWG.Wait()
	for i,approvalErr:=range approvalErrors {
		if approvalErr!=nil || approvalResults[i].Action!="approved" { t.Fatalf("concurrent customer approval %d: %#v %v",i,approvalResults[i],approvalErr) }
	}
	if approvalResults[0].ID!=approvalResults[1].ID { t.Fatalf("exact approval replay must return the same decision: %#v",approvalResults) }
	var approvalCount int
	if err=pool.QueryRow(ctx,`SELECT count(*) FROM quote_decisions WHERE quote_id=$1 AND action='approved'`,quote.ID).Scan(&approvalCount); err!=nil { t.Fatal(err) }
	if approvalCount!=1 { t.Fatalf("concurrent approval must append one immutable decision, got %d",approvalCount) }
	approved:=approvalResults[0]
	accepted,err:=store.AcceptQuote(ctx,professional,quote.ID)
	if err!=nil || accepted.Action!="accepted" { t.Fatalf("provider acceptance after approval: %#v %v",accepted,err) }
	acceptedReplay,err:=store.AcceptQuote(ctx,professional,quote.ID)
	if err!=nil || acceptedReplay.ID!=accepted.ID { t.Fatalf("exact provider acceptance replay must return original decision: %#v %v",acceptedReplay,err) }
	if _,err=store.ApproveQuote(ctx,customer,quote.ID); err!=nil { t.Fatalf("approval replay after quote acceptance: %v",err) }
	if approved.ID!=approvalResults[0].ID { t.Fatal("approval decision identity changed") }
	var orderAmount int64
	if err=pool.QueryRow(ctx,`SELECT amount_minor FROM orders WHERE id=$1`,order.ID).Scan(&orderAmount); err!=nil { t.Fatal(err) }
	if orderAmount!=2700 { t.Fatalf("approved quote should set payable order amount: %d",orderAmount) }

	variation,err:=store.ProposeQuoteVariation(ctx,professional,quote.ID,"Add circuit protection",500,time.Now().UTC().Add(time.Hour))
	if err!=nil || variation.ProposedTotalMinor!=3200 { t.Fatalf("propose variation: %#v %v",variation,err) }
	assertLifecycleState(OrderLifecycleVariationPending)
	if err=pool.QueryRow(ctx,`SELECT amount_minor FROM orders WHERE id=$1`,order.ID).Scan(&orderAmount); err!=nil { t.Fatal(err) }
	if orderAmount!=2700 { t.Fatalf("proposed variation must not change payable amount before approval: %d",orderAmount) }
	if _,err=store.ApproveQuoteVariation(ctx,wrongCustomer,variation.ID); !errors.Is(err,ErrForbidden) {
		t.Fatalf("non-owner cannot approve price variation: %v",err)
	}
	var variationResults [2]QuoteDecision
	var variationErrors [2]error
	var variationWG sync.WaitGroup
	for i:=range variationResults {
		variationWG.Add(1)
		go func(i int) {
			defer variationWG.Done()
			variationResults[i],variationErrors[i]=store.ApproveQuoteVariation(ctx,customer,variation.ID)
		}(i)
	}
	variationWG.Wait()
	for i,decisionErr:=range variationErrors {
		if decisionErr!=nil || variationResults[i].Action!="approved" { t.Fatalf("concurrent variation approval %d: %#v %v",i,variationResults[i],decisionErr) }
	}
	if variationResults[0].ID!=variationResults[1].ID { t.Fatalf("exact variation approval replay must return same decision: %#v",variationResults) }
	var variationDecisionCount int
	if err=pool.QueryRow(ctx,`SELECT count(*) FROM quote_variation_decisions WHERE variation_id=$1`,variation.ID).Scan(&variationDecisionCount); err!=nil { t.Fatal(err) }
	if variationDecisionCount!=1 { t.Fatalf("concurrent variation approval must append one decision, got %d",variationDecisionCount) }
	if _,err=store.ApproveQuoteVariation(ctx,customer,variation.ID); err!=nil { t.Fatalf("variation approval replay must be idempotent: %v",err) }
	if err=pool.QueryRow(ctx,`SELECT amount_minor FROM orders WHERE id=$1`,order.ID).Scan(&orderAmount); err!=nil { t.Fatal(err) }
	if orderAmount!=3200 { t.Fatalf("approved variation should update payable amount: %d",orderAmount) }
	assertLifecycleState(OrderLifecycleAccepted)

	variation2,err:=store.ProposeQuoteVariation(ctx,professional,quote.ID,"Remove premium accessory",-200,time.Now().UTC().Add(time.Hour))
	if err!=nil || variation2.ProposedTotalMinor!=3000 { t.Fatalf("propose negative variation: %#v %v",variation2,err) }
	assertLifecycleState(OrderLifecycleVariationPending)
	rejectedVariation,err:=store.RejectQuoteVariation(ctx,customer,variation2.ID,"Customer declined change")
	if err!=nil { t.Fatalf("reject variation: %v",err) }
	rejectedReplay,err:=store.RejectQuoteVariation(ctx,customer,variation2.ID,"Customer declined change")
	if err!=nil || rejectedReplay.ID!=rejectedVariation.ID { t.Fatalf("exact rejection replay must return original decision: %#v %v",rejectedReplay,err) }
	assertLifecycleState(OrderLifecycleAccepted)
	if _,err=store.RejectQuoteVariation(ctx,customer,variation2.ID,"Different reason"); !errors.Is(err,ErrQuoteStateConflict) {
		t.Fatalf("changed rejection payload must conflict: %v",err)
	}
	if err=pool.QueryRow(ctx,`SELECT amount_minor FROM orders WHERE id=$1`,order.ID).Scan(&orderAmount); err!=nil { t.Fatal(err) }
	if orderAmount!=3200 { t.Fatalf("rejected variation must not change payable amount: %d",orderAmount) }

	idempotentProposal,err:=store.ProposeOrderQuoteVariation(ctx,professional,order.ID,quote.ID,
		"variation-proposal-1","Add weatherproof cover","Customer requested weather protection",300,time.Now().UTC().Add(time.Hour))
	if err!=nil || idempotentProposal.Variation.ProposedTotalMinor!=3500 || idempotentProposal.Replayed {
		t.Fatalf("idempotent variation proposal: %#v %v",idempotentProposal,err)
	}
	proposalReplay,err:=store.ProposeOrderQuoteVariation(ctx,professional,order.ID,quote.ID,
		"variation-proposal-1","Add weatherproof cover","Customer requested weather protection",300,idempotentProposal.Variation.ExpiresAt)
	if err!=nil || !proposalReplay.Replayed || proposalReplay.Variation.ID!=idempotentProposal.Variation.ID ||
		proposalReplay.Before.AmountMinor!=3200 || proposalReplay.After.AmountMinor!=3500 {
		t.Fatalf("variation proposal replay must return immutable snapshots: %#v %v",proposalReplay,err)
	}
	if _,err=store.ProposeOrderQuoteVariation(ctx,professional,order.ID,quote.ID,
		"variation-proposal-1","Add weatherproof cover","Customer requested weather protection",301,idempotentProposal.Variation.ExpiresAt); !errors.Is(err,ErrOrderVariationIdempotencyConflict) {
		t.Fatalf("same proposal key with changed amount must conflict: %v",err)
	}
	if len(idempotentProposal.Before.Lines)!=3 || len(idempotentProposal.After.Lines)!=4 ||
		idempotentProposal.Before.Currency!="OMR" || idempotentProposal.After.Currency!="OMR" {
		t.Fatalf("variation must capture before/after line, currency and price snapshots: before=%#v after=%#v",
			idempotentProposal.Before,idempotentProposal.After)
	}
	decisionResult,err:=store.ApproveOrderQuoteVariation(ctx,customer,order.ID,idempotentProposal.Variation.ID,"variation-approval-1")
	if err!=nil || decisionResult.Decision.Action!="approved" || decisionResult.Replayed {
		t.Fatalf("idempotent variation approval: %#v %v",decisionResult,err)
	}
	assertLifecycleState(OrderLifecycleAccepted)
	decisionReplay,err:=store.ApproveOrderQuoteVariation(ctx,customer,order.ID,idempotentProposal.Variation.ID,"variation-approval-1")
	if err!=nil || !decisionReplay.Replayed || decisionReplay.Decision.ID!=decisionResult.Decision.ID {
		t.Fatalf("variation approval replay must return original decision: %#v %v",decisionReplay,err)
	}
	if _,err=store.ApproveOrderQuoteVariation(ctx,customer,order.ID,variation2.ID,"variation-approval-1"); !errors.Is(err,ErrOrderVariationIdempotencyConflict) {
		t.Fatalf("same approval key for a different variation must conflict: %v",err)
	}
	if err=pool.QueryRow(ctx,`SELECT amount_minor FROM orders WHERE id=$1`,order.ID).Scan(&orderAmount); err!=nil || orderAmount!=3500 {
		t.Fatalf("idempotent approval must apply one immutable price revision: amount=%d err=%v",orderAmount,err)
	}
	listedVariations,err:=store.ListOrderQuoteVariations(ctx,customer,order.ID)
	if err!=nil { t.Fatalf("list customer order variations: %v",err) }
	foundSnapshot:=false
	for _,item:=range listedVariations {
		if item.Variation.ID==idempotentProposal.Variation.ID {
			foundSnapshot=item.Before.AmountMinor==3200 && item.After.AmountMinor==3500 &&
				item.Decision!=nil && item.Decision.Action=="approved"
		}
	}
	if !foundSnapshot { t.Fatalf("customer variation list must expose immutable snapshots and decision: %#v",listedVariations) }

	idempotentRejectProposal,err:=store.ProposeOrderQuoteVariation(ctx,professional,order.ID,quote.ID,
		"variation-proposal-2","Remove optional accessory","Customer declined the accessory", -100,time.Now().UTC().Add(time.Hour))
	if err!=nil { t.Fatalf("propose variation for rejection replay: %v",err) }
	assertLifecycleState(OrderLifecycleVariationPending)
	rejectResult,err:=store.RejectOrderQuoteVariation(ctx,customer,order.ID,idempotentRejectProposal.Variation.ID,
		"variation-rejection-1","Customer declined accessory")
	if err!=nil || rejectResult.Decision.Action!="rejected" || rejectResult.Replayed {
		t.Fatalf("idempotent variation rejection: %#v %v",rejectResult,err)
	}
	assertLifecycleState(OrderLifecycleAccepted)
	rejectReplay,err:=store.RejectOrderQuoteVariation(ctx,customer,order.ID,idempotentRejectProposal.Variation.ID,
		"variation-rejection-1","Customer declined accessory")
	if err!=nil || !rejectReplay.Replayed || rejectReplay.Decision.ID!=rejectResult.Decision.ID {
		t.Fatalf("variation rejection replay must return original decision: %#v %v",rejectReplay,err)
	}
	if _,err=store.RejectOrderQuoteVariation(ctx,customer,order.ID,idempotentRejectProposal.Variation.ID,
		"variation-rejection-1","Different reason"); !errors.Is(err,ErrOrderVariationIdempotencyConflict) {
		t.Fatalf("same rejection key with changed reason must conflict: %v",err)
	}

	// Distinct concurrent proposal keys serialize on the order; only one may remain pending.
	proposalRaceExpiry:=time.Now().UTC().Add(time.Hour)
	var proposalRaceResults [2]OrderVariationProposalResult
	var proposalRaceErrors [2]error
	var proposalRaceWG sync.WaitGroup
	for i:=range proposalRaceResults {
		proposalRaceWG.Add(1)
		go func(i int) {
			defer proposalRaceWG.Done()
			proposalRaceResults[i],proposalRaceErrors[i]=store.ProposeOrderQuoteVariation(ctx,professional,order.ID,quote.ID,
				fmt.Sprintf("variation-proposal-race-%d",i),"Add a weatherproof cover","Concurrent proposal race",50,proposalRaceExpiry)
		}(i)
	}
	proposalRaceWG.Wait()
	proposalRaceSuccesses:=0
	var raceVariation QuoteVariation
	for i,raceErr:=range proposalRaceErrors {
		if raceErr==nil {
			proposalRaceSuccesses++
			raceVariation=proposalRaceResults[i].Variation
		} else if !errors.Is(raceErr,ErrQuoteStateConflict) {
			t.Fatalf("concurrent proposal %d returned unexpected error: %v",i,raceErr)
		}
	}
	if proposalRaceSuccesses!=1 || raceVariation.ID=="" {
		t.Fatalf("concurrent proposals must leave exactly one pending variation: results=%#v errors=%#v",
			proposalRaceResults,proposalRaceErrors)
	}

	// Approval and rejection race with different idempotency keys; exactly one terminal decision wins.
	var decisionRaceResults [2]OrderVariationDecisionResult
	var decisionRaceErrors [2]error
	var decisionRaceWG sync.WaitGroup
	decisionRaceWG.Add(2)
	go func() {
		defer decisionRaceWG.Done()
		decisionRaceResults[0],decisionRaceErrors[0]=store.ApproveOrderQuoteVariation(ctx,customer,order.ID,raceVariation.ID,"variation-race-approve")
	}()
	go func() {
		defer decisionRaceWG.Done()
		decisionRaceResults[1],decisionRaceErrors[1]=store.RejectOrderQuoteVariation(ctx,customer,order.ID,raceVariation.ID,
			"variation-race-reject","Customer rejected concurrent proposal")
	}()
	decisionRaceWG.Wait()
	decisionRaceSuccesses:=0
	winningAction:=""
	for i,raceErr:=range decisionRaceErrors {
		if raceErr==nil {
			decisionRaceSuccesses++
			winningAction=decisionRaceResults[i].Decision.Action
		} else if !errors.Is(raceErr,ErrQuoteStateConflict) {
			t.Fatalf("concurrent decision %d returned unexpected error: %v",i,raceErr)
		}
	}
	if decisionRaceSuccesses!=1 || (winningAction!="approved" && winningAction!="rejected") {
		t.Fatalf("approve/reject race must have one terminal winner: results=%#v errors=%#v",
			decisionRaceResults,decisionRaceErrors)
	}
	var raceDecisionCount int
	if err=pool.QueryRow(ctx,`SELECT count(*) FROM quote_variation_decisions WHERE variation_id=$1`,raceVariation.ID).Scan(&raceDecisionCount); err!=nil {
		t.Fatal(err)
	}
	if raceDecisionCount!=1 {
		t.Fatalf("approve/reject race must persist exactly one terminal decision, got %d",raceDecisionCount)
	}
	if _,err=store.RejectQuote(ctx,customer,quote.ID,"changed mind"); !errors.Is(err,ErrQuoteStateConflict) {
		t.Fatalf("accepted quote cannot be rejected or rewritten: %v",err)
	}
	if _,_,err=store.CreateQuoteWithIdempotency(ctx,professional,order.ID,"second-quote-"+order.ID,"second quote",time.Now().UTC().Add(time.Hour),
		[]QuoteLineInput{{Code:"labor",Description:"Labor",Quantity:1,UnitAmountMinor:100}},nil); !errors.Is(err,ErrQuoteStateConflict) {
		t.Fatalf("accepted quote prevents a competing revision: %v",err)
	}
	if _,_,err=store.CreateQuoteWithIdempotency(ctx,professional,order.ID,"expired-quote-"+order.ID,"expired",time.Now().UTC().Add(-time.Minute),
		[]QuoteLineInput{{Code:"labor",Description:"Labor",Quantity:1,UnitAmountMinor:100}},nil); !errors.Is(err,ErrInvalidQuote) {
		t.Fatalf("expired quote must be rejected: %v",err)
	}
	if _,err=pool.Exec(ctx,`UPDATE quote_line_items SET unit_amount_minor=1 WHERE quote_id=$1`,quote.ID); err==nil {
		t.Fatal("quote line items must be immutable")
	}
	if _,err=pool.Exec(ctx,`UPDATE inspection_quotes SET total_minor=1 WHERE id=$1`,quote.ID); err==nil {
		t.Fatal("quote revisions must be immutable")
	}
	if _,err=pool.Exec(ctx,`UPDATE quote_decisions SET reason='tampered' WHERE quote_id=$1`,quote.ID); err==nil {
		t.Fatal("quote decisions must be immutable")
	}
	if _,err=pool.Exec(ctx,`UPDATE orders SET amount_minor=1 WHERE id=$1`,order.ID); err==nil {
		t.Fatal("order payable amount must change only through approved price revisions")
	}
	if _,err=pool.Exec(ctx,`UPDATE quote_variations SET proposed_total_minor=1 WHERE id=$1`,variation.ID); err==nil {
		t.Fatal("quote variations must be immutable")
	}
	if _,err=pool.Exec(ctx,`UPDATE quote_variation_decisions SET reason='tampered' WHERE variation_id=$1`,variation.ID); err==nil {
		t.Fatal("variation decisions must be immutable")
	}
	if _,err=pool.Exec(ctx,`UPDATE order_price_revisions SET new_amount_minor=1 WHERE order_id=$1`,order.ID); err==nil {
		t.Fatal("order price revisions must be immutable")
	}
	if _,err=pool.Exec(ctx,`
		INSERT INTO quote_decisions(id,quote_id,actor_identity_id,actor_role,action)
		VALUES('forged-quote-decision',$1,'not-the-customer','customer','approved')
	`,quote.ID); err==nil {
		t.Fatal("database must reject quote decisions from non-owners")
	}
	if _,err=pool.Exec(ctx,`
		INSERT INTO quote_variation_decisions(id,variation_id,actor_identity_id,actor_role,action)
		VALUES('forged-variation-decision',$1,'not-the-customer','customer','approved')
	`,variation.ID); err==nil {
		t.Fatal("database must reject variation decisions from non-owners")
	}
}
