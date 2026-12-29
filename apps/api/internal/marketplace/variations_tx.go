package marketplace

import (
	"context"
	"errors"
	"math"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

func (s *Store) proposeQuoteVariationTx(ctx context.Context,tx pgx.Tx,actor Actor,quoteID,scopeDelta string,amountDelta int64,expiresAt time.Time,variationID string) (QuoteVariation,error) {
	scopeDelta=strings.TrimSpace(scopeDelta)
	now:=time.Now().UTC()
	if actor.Role!=RoleProfessional || actor.SubjectID=="" || actor.TenantID=="" ||
		quoteID=="" || scopeDelta=="" || len(scopeDelta)>2000 || amountDelta==0 ||
		expiresAt.Before(now.Add(time.Minute)) || expiresAt.After(now.Add(7*24*time.Hour)) {
		return QuoteVariation{},ErrInvalidQuote
	}
	if err:=authorizeMembershipTx(ctx,tx,actor,RoleProfessional); err!=nil { return QuoteVariation{},err }
	var providerID,providerIdentity,providerTenant,orderID,orderStatus,internalState string
	var assignedProviderID *string
	var currentAmount int64
	err:=tx.QueryRow(ctx,`
		SELECT p.id,p.identity_id,p.tenant_id,q.order_id,o.amount_minor,o.assigned_provider_id,o.status,o.internal_state
		FROM inspection_quotes q
		JOIN provider_profiles p ON p.id=q.provider_id AND p.active=true AND p.verified_at IS NOT NULL
		JOIN orders o ON o.id=q.order_id
		WHERE q.id=$1 FOR UPDATE OF q,o
	`,quoteID).Scan(&providerID,&providerIdentity,&providerTenant,&orderID,&currentAmount,&assignedProviderID,&orderStatus,&internalState)
	if errors.Is(err,pgx.ErrNoRows) { return QuoteVariation{},ErrQuoteNotFound }
	if err!=nil { return QuoteVariation{},err }
	if providerIdentity!=actor.SubjectID { return QuoteVariation{},ErrForbidden }
	if orderStatus!="accepted" && orderStatus!="in_progress" { return QuoteVariation{},ErrQuoteStateConflict }
	if !quoteProviderAssignmentMatches(assignedProviderID,providerID) { return QuoteVariation{},ErrQuoteStateConflict }
	if err=Authorize(actor,Resource{TenantID:providerTenant,OwnerID:providerIdentity},ActionQuoteAccept); err!=nil { return QuoteVariation{},err }
	var quoteAction string
	err=tx.QueryRow(ctx,`SELECT action FROM quote_decisions WHERE quote_id=$1 ORDER BY created_at DESC,id DESC LIMIT 1`,quoteID).Scan(&quoteAction)
	if err!=nil { return QuoteVariation{},err }
	if quoteAction!="accepted" { return QuoteVariation{},ErrQuoteStateConflict }
	var pending bool
	err=tx.QueryRow(ctx,`
		SELECT EXISTS(SELECT 1 FROM quote_variations v
			WHERE v.quote_id=$1 AND NOT EXISTS(SELECT 1 FROM quote_variation_decisions d WHERE d.variation_id=v.id))
	`,quoteID).Scan(&pending)
	if err!=nil { return QuoteVariation{},err }
	if pending { return QuoteVariation{},ErrQuoteStateConflict }
	if (amountDelta>0 && currentAmount>math.MaxInt64-amountDelta) ||
		(amountDelta<0 && amountDelta<=-currentAmount) {
		return QuoteVariation{},ErrInvalidQuote
	}
	proposed:=currentAmount+amountDelta
	if proposed<=0 { return QuoteVariation{},ErrInvalidQuote }
	var revision int
	if err=tx.QueryRow(ctx,`SELECT COALESCE(MAX(revision_no),0)+1 FROM quote_variations WHERE quote_id=$1`,quoteID).Scan(&revision); err!=nil {
		return QuoteVariation{},err
	}
	if variationID=="" { variationID,err=newID(); if err!=nil { return QuoteVariation{},err } }
	var variation QuoteVariation
	err=tx.QueryRow(ctx,`
		INSERT INTO quote_variations(id,quote_id,revision_no,base_amount_minor,amount_delta_minor,proposed_total_minor,scope_delta,expires_at,created_by_identity_id)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)
		RETURNING id,quote_id,revision_no,base_amount_minor,amount_delta_minor,proposed_total_minor,scope_delta,expires_at,created_at
	`,variationID,quoteID,revision,currentAmount,amountDelta,proposed,scopeDelta,expiresAt,actor.SubjectID).Scan(&variation.ID,&variation.QuoteID,
		&variation.RevisionNo,&variation.BaseAmountMinor,&variation.AmountDeltaMinor,&variation.ProposedTotalMinor,
		&variation.ScopeDelta,&variation.ExpiresAt,&variation.CreatedAt)
	if err!=nil { return QuoteVariation{},err }
	if err=recordOrderLifecycleTransitionTx(ctx,tx,actor,orderID,OrderLifecycleState(internalState),OrderLifecycleVariationPending,"quote_variation_proposed");err!=nil { return QuoteVariation{},err }
	return variation,nil
}

func (s *Store) approveQuoteVariationTx(ctx context.Context,tx pgx.Tx,actor Actor,variationID,decisionID string) (QuoteDecision,bool,error) {
	if actor.Role!=RoleCustomer || actor.SubjectID=="" || actor.TenantID=="" { return QuoteDecision{},false,ErrForbidden }
	if err:=Authorize(actor,Resource{TenantID:actor.TenantID,OwnerID:actor.SubjectID},ActionQuoteApprove); err!=nil { return QuoteDecision{},false,err }
	if err:=authorizeMembershipTx(ctx,tx,actor,RoleCustomer); err!=nil { return QuoteDecision{},false,err }
	var quoteID,orderID,customerID,quoteProviderID,orderStatus string
	var assignedProviderID *string
	var baseAmount,proposedAmount,currentAmount int64
	var expiresAt time.Time
	err:=tx.QueryRow(ctx,`
		SELECT v.quote_id,q.order_id,o.customer_id,q.provider_id,o.assigned_provider_id,
			v.base_amount_minor,v.proposed_total_minor,o.amount_minor,v.expires_at,o.status
		FROM quote_variations v JOIN inspection_quotes q ON q.id=v.quote_id
		JOIN orders o ON o.id=q.order_id
		WHERE v.id=$1 FOR UPDATE OF v,o
	`,variationID).Scan(&quoteID,&orderID,&customerID,&quoteProviderID,&assignedProviderID,
		&baseAmount,&proposedAmount,&currentAmount,&expiresAt,&orderStatus)
	if errors.Is(err,pgx.ErrNoRows) { return QuoteDecision{},false,ErrQuoteVariationNotFound }
	if err!=nil { return QuoteDecision{},false,err }
	if customerID!=actor.SubjectID { return QuoteDecision{},false,ErrForbidden }
	if prior,found,lookupErr:=findVariationDecision(ctx,tx,variationID,actor,"approved",""); lookupErr!=nil {
		return QuoteDecision{},false,lookupErr
	} else if found { return prior,false,nil }
	if orderStatus!="accepted" && orderStatus!="in_progress" { return QuoteDecision{},false,ErrQuoteStateConflict }
	if !quoteProviderAssignmentMatches(assignedProviderID,quoteProviderID) { return QuoteDecision{},false,ErrQuoteStateConflict }
	if !time.Now().Before(expiresAt) || currentAmount!=baseAmount { return QuoteDecision{},false,ErrQuoteStateConflict }
	last,err:=latestVariationAction(ctx,tx,variationID)
	if err!=nil { return QuoteDecision{},false,err }
	if last!="" { return QuoteDecision{},false,ErrQuoteStateConflict }
	if decisionID=="" { decisionID,err=newID(); if err!=nil { return QuoteDecision{},false,err } }
	var decision QuoteDecision
	err=tx.QueryRow(ctx,`
		INSERT INTO quote_variation_decisions(id,variation_id,actor_identity_id,actor_role,action)
		VALUES($1,$2,$3,'customer','approved')
		RETURNING id,variation_id,actor_identity_id,actor_role,action,reason,created_at
	`,decisionID,variationID,actor.SubjectID).Scan(&decision.ID,&decision.VariationID,&decision.ActorIdentityID,
		&decision.ActorRole,&decision.Action,&decision.Reason,&decision.CreatedAt)
	if err!=nil { return QuoteDecision{},false,err }
	var revision int
	if err=tx.QueryRow(ctx,`SELECT COALESCE(MAX(revision_no),0)+1 FROM order_price_revisions WHERE order_id=$1`,orderID).Scan(&revision); err!=nil {
		return QuoteDecision{},false,err
	}
	revisionID,err:=newID()
	if err!=nil { return QuoteDecision{},false,err }
	if _,err=tx.Exec(ctx,`
		INSERT INTO order_price_revisions(id,order_id,revision_no,source_type,source_id,previous_amount_minor,new_amount_minor,approved_by_identity_id)
		VALUES($1,$2,$3,'variation',$4,$5,$6,$7)
	`,revisionID,orderID,revision,variationID,baseAmount,proposedAmount,actor.SubjectID); err!=nil {
		return QuoteDecision{},false,err
	}
	if _,err=tx.Exec(ctx,`UPDATE orders SET amount_minor=$2,updated_at=now() WHERE id=$1`,orderID,proposedAmount); err!=nil {
		return QuoteDecision{},false,err
	}
	if err=resumeOrderLifecycleAfterVariationTx(ctx,tx,actor,orderID,"quote_variation_approved");err!=nil {
		return QuoteDecision{},false,err
	}
	return decision,true,nil
}

func (s *Store) rejectQuoteVariationTx(ctx context.Context,tx pgx.Tx,actor Actor,variationID,reason,decisionID string) (QuoteDecision,bool,error) {
	reason=strings.TrimSpace(reason)
	if actor.Role!=RoleCustomer || actor.SubjectID=="" || actor.TenantID=="" {
		return QuoteDecision{},false,ErrForbidden
	}
	if reason=="" || len(reason)>1000 { return QuoteDecision{},false,ErrInvalidQuote }
	if err:=Authorize(actor,Resource{TenantID:actor.TenantID,OwnerID:actor.SubjectID},ActionQuoteApprove); err!=nil { return QuoteDecision{},false,err }
	if err:=authorizeMembershipTx(ctx,tx,actor,RoleCustomer); err!=nil { return QuoteDecision{},false,err }
	var orderID,customerID,quoteProviderID,orderStatus string
	var assignedProviderID *string
	var currentAmount,baseAmount int64
	var expiresAt time.Time
	err:=tx.QueryRow(ctx,`
		SELECT q.order_id,o.customer_id,q.provider_id,o.assigned_provider_id,o.status,o.amount_minor,v.base_amount_minor,v.expires_at
		FROM quote_variations v JOIN inspection_quotes q ON q.id=v.quote_id
		JOIN orders o ON o.id=q.order_id WHERE v.id=$1 FOR UPDATE OF v,o
	`,variationID).Scan(&orderID,&customerID,&quoteProviderID,&assignedProviderID,&orderStatus,&currentAmount,&baseAmount,&expiresAt)
	if errors.Is(err,pgx.ErrNoRows) { return QuoteDecision{},false,ErrQuoteVariationNotFound }
	if err!=nil { return QuoteDecision{},false,err }
	if customerID!=actor.SubjectID { return QuoteDecision{},false,ErrForbidden }
	if prior,found,lookupErr:=findVariationDecision(ctx,tx,variationID,actor,"rejected",reason); lookupErr!=nil {
		return QuoteDecision{},false,lookupErr
	} else if found { return prior,false,nil }
	if orderStatus!="accepted" && orderStatus!="in_progress" { return QuoteDecision{},false,ErrQuoteStateConflict }
	if !quoteProviderAssignmentMatches(assignedProviderID,quoteProviderID) { return QuoteDecision{},false,ErrQuoteStateConflict }
	if !time.Now().Before(expiresAt) || currentAmount!=baseAmount { return QuoteDecision{},false,ErrQuoteStateConflict }
	last,err:=latestVariationAction(ctx,tx,variationID)
	if err!=nil { return QuoteDecision{},false,err }
	if last!="" { return QuoteDecision{},false,ErrQuoteStateConflict }
	if decisionID=="" { decisionID,err=newID(); if err!=nil { return QuoteDecision{},false,err } }
	var decision QuoteDecision
	err=tx.QueryRow(ctx,`
		INSERT INTO quote_variation_decisions(id,variation_id,actor_identity_id,actor_role,action,reason)
		VALUES($1,$2,$3,'customer','rejected',$4)
		RETURNING id,variation_id,actor_identity_id,actor_role,action,reason,created_at
	`,decisionID,variationID,actor.SubjectID,reason).Scan(&decision.ID,&decision.VariationID,&decision.ActorIdentityID,
		&decision.ActorRole,&decision.Action,&decision.Reason,&decision.CreatedAt)
	if err!=nil { return QuoteDecision{},false,err }
	if err=resumeOrderLifecycleAfterVariationTx(ctx,tx,actor,orderID,"quote_variation_rejected");err!=nil {
		return QuoteDecision{},false,err
	}
	return decision,true,nil
}
