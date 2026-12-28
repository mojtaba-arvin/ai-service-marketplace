package marketplace

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

var ErrOrderVariationIdempotencyConflict = errors.New("order variation idempotency key reused with different request")

type OrderVariationSnapshot struct {
	OrderID string `json:"order_id"`
	QuoteID string `json:"quote_id"`
	VariationID string `json:"variation_id"`
	Scope string `json:"scope"`
	Lines []QuoteLine `json:"lines"`
	AmountMinor int64 `json:"amount_minor"`
	Currency string `json:"currency"`
	PriceVersionID *string `json:"price_version_id,omitempty"`
	ProviderID string `json:"provider_id"`
	ActorIdentityID string `json:"actor_identity_id"`
	Reason string `json:"reason"`
}

type OrderVariationProposalResult struct {
	Variation QuoteVariation `json:"variation"`
	Before OrderVariationSnapshot `json:"before"`
	After OrderVariationSnapshot `json:"after"`
	Replayed bool `json:"replayed"`
}

type OrderVariationDecisionResult struct {
	Decision QuoteDecision `json:"decision"`
	Replayed bool `json:"replayed"`
}

type OrderVariationView struct {
	Variation QuoteVariation `json:"variation"`
	Currency string `json:"currency"`
	PriceVersionID *string `json:"price_version_id,omitempty"`
	Reason string `json:"reason"`
	Before OrderVariationSnapshot `json:"before"`
	After OrderVariationSnapshot `json:"after"`
	Decision *QuoteDecision `json:"decision,omitempty"`
}

type orderVariationRequestHash struct {
	CommandType string
	OrderID string
	QuoteID string
	VariationID string
	ScopeDelta string
	AmountDeltaMinor int64
	ExpiresAt time.Time
	Reason string
}

func orderVariationHash(request orderVariationRequestHash) []byte {
	payload,_:=json.Marshal(request)
	hash:=sha256.Sum256(payload)
	return hash[:]
}

type storedOrderVariationCommand struct {
	VariationID *string
	DecisionID *string
	BeforeSnapshot []byte
	AfterSnapshot []byte
	Reason string
}

func lockOrderVariationKey(ctx context.Context,tx pgx.Tx,actor Actor,key string) error {
	scope:=fmt.Sprintf("%d:%s:%d:%s:%d:%s",len(actor.TenantID),actor.TenantID,len(actor.SubjectID),actor.SubjectID,len(key),key)
	_,err:=tx.Exec(ctx,`SELECT pg_advisory_xact_lock(hashtextextended($1,0))`,scope)
	return err
}

func lookupOrderVariationCommand(ctx context.Context,tx pgx.Tx,actor Actor,key,commandType string,hash []byte) (storedOrderVariationCommand,bool,error) {
	var stored storedOrderVariationCommand
	var storedType string
	var storedHash []byte
	err:=tx.QueryRow(ctx,`
		SELECT command_type,request_hash,variation_id,decision_id,before_snapshot,after_snapshot,reason
		FROM order_variation_commands
		WHERE tenant_id=$1 AND actor_identity_id=$2 AND idempotency_key=$3
		FOR UPDATE
	`,actor.TenantID,actor.SubjectID,key).Scan(&storedType,&storedHash,&stored.VariationID,&stored.DecisionID,
		&stored.BeforeSnapshot,&stored.AfterSnapshot,&stored.Reason)
	if errors.Is(err,pgx.ErrNoRows) { return stored,false,nil }
	if err!=nil { return stored,false,err }
	if storedType!=commandType || len(storedHash)!=sha256.Size || subtle.ConstantTimeCompare(storedHash,hash)!=1 {
		return stored,false,ErrOrderVariationIdempotencyConflict
	}
	return stored,true,nil
}

func loadVariationByID(ctx context.Context,tx pgx.Tx,variationID string) (QuoteVariation,error) {
	var variation QuoteVariation
	err:=tx.QueryRow(ctx,`
		SELECT id,quote_id,revision_no,base_amount_minor,amount_delta_minor,proposed_total_minor,scope_delta,expires_at,created_at
		FROM quote_variations WHERE id=$1
	`,variationID).Scan(&variation.ID,&variation.QuoteID,&variation.RevisionNo,&variation.BaseAmountMinor,
		&variation.AmountDeltaMinor,&variation.ProposedTotalMinor,&variation.ScopeDelta,&variation.ExpiresAt,&variation.CreatedAt)
	if errors.Is(err,pgx.ErrNoRows) { return QuoteVariation{},ErrQuoteVariationNotFound }
	return variation,err
}

func loadVariationDecisionByID(ctx context.Context,tx pgx.Tx,decisionID string) (QuoteDecision,error) {
	var decision QuoteDecision
	err:=tx.QueryRow(ctx,`
		SELECT id,variation_id,actor_identity_id,actor_role,action,reason,created_at
		FROM quote_variation_decisions WHERE id=$1
	`,decisionID).Scan(&decision.ID,&decision.VariationID,&decision.ActorIdentityID,&decision.ActorRole,
		&decision.Action,&decision.Reason,&decision.CreatedAt)
	if errors.Is(err,pgx.ErrNoRows) { return QuoteDecision{},ErrQuoteVariationNotFound }
	return decision,err
}

func buildOrderVariationSnapshots(ctx context.Context,tx pgx.Tx,orderID string,variation QuoteVariation,actorID,reason string) (OrderVariationSnapshot,OrderVariationSnapshot,error) {
	var baseScope,currency,quoteCurrency,providerID string
	var priceVersionID *string
	var createdBy string
	err:=tx.QueryRow(ctx,`
		SELECT q.scope,o.currency,q.currency,q.provider_id,o.price_version_id,v.created_by_identity_id
		FROM quote_variations v JOIN inspection_quotes q ON q.id=v.quote_id
		JOIN orders o ON o.id=q.order_id
		WHERE v.id=$1 AND o.id=$2
	`,variation.ID,orderID).Scan(&baseScope,&currency,&quoteCurrency,&providerID,&priceVersionID,&createdBy)
	if errors.Is(err,pgx.ErrNoRows) { return OrderVariationSnapshot{},OrderVariationSnapshot{},ErrQuoteVariationNotFound }
	if err!=nil { return OrderVariationSnapshot{},OrderVariationSnapshot{},err }
	if currency!=quoteCurrency { return OrderVariationSnapshot{},OrderVariationSnapshot{},ErrQuoteStateConflict }
	rows,err:=tx.Query(ctx,`
		SELECT id,line_code,description,quantity,unit_amount_minor,line_total_minor
		FROM quote_line_items WHERE quote_id=$1 ORDER BY line_code,id
	`,variation.QuoteID)
	if err!=nil { return OrderVariationSnapshot{},OrderVariationSnapshot{},err }
	lines:=make([]QuoteLine,0)
	for rows.Next() {
		var line QuoteLine
		if err=rows.Scan(&line.ID,&line.Code,&line.Description,&line.Quantity,&line.UnitAmountMinor,&line.LineTotalMinor); err!=nil {
			rows.Close()
			return OrderVariationSnapshot{},OrderVariationSnapshot{},err
		}
		lines=append(lines,line)
	}
	if err=rows.Err(); err!=nil { rows.Close(); return OrderVariationSnapshot{},OrderVariationSnapshot{},err }
	rows.Close()
	actor:=createdBy
	if actorID!="" { actor=actorID }
	beforeLines:=append([]QuoteLine(nil),lines...)
	beforeScope:=baseScope
	priorRows,err:=tx.Query(ctx,`
		SELECT v.revision_no,v.scope_delta,v.amount_delta_minor
		FROM quote_variations v
		JOIN quote_variation_decisions d ON d.variation_id=v.id AND d.action='approved'
		WHERE v.quote_id=$1 AND v.revision_no<$2
		ORDER BY v.revision_no
	`,variation.QuoteID,variation.RevisionNo)
	if err!=nil { return OrderVariationSnapshot{},OrderVariationSnapshot{},err }
	for priorRows.Next() {
		var revision int
		var scopeDelta string
		var amountDelta int64
		if err=priorRows.Scan(&revision,&scopeDelta,&amountDelta); err!=nil {
			priorRows.Close()
			return OrderVariationSnapshot{},OrderVariationSnapshot{},err
		}
		beforeScope=strings.TrimSpace(beforeScope+"\n\n"+scopeDelta)
		beforeLines=append(beforeLines,QuoteLine{Code:fmt.Sprintf("variation-adjustment-%d",revision),
			Description:scopeDelta,Quantity:1,UnitAmountMinor:amountDelta,LineTotalMinor:amountDelta})
	}
	if err=priorRows.Err(); err!=nil { priorRows.Close(); return OrderVariationSnapshot{},OrderVariationSnapshot{},err }
	priorRows.Close()
	before:=OrderVariationSnapshot{
		OrderID:orderID,QuoteID:variation.QuoteID,VariationID:variation.ID,Scope:beforeScope,
		Lines:beforeLines,AmountMinor:variation.BaseAmountMinor,Currency:currency,
		PriceVersionID:priceVersionID,ProviderID:providerID,ActorIdentityID:actor,Reason:reason,
	}
	afterLines:=append([]QuoteLine(nil),beforeLines...)
	afterLines=append(afterLines,QuoteLine{Code:fmt.Sprintf("variation-adjustment-%d",variation.RevisionNo),
		Description:variation.ScopeDelta+" — "+reason,Quantity:1,UnitAmountMinor:variation.AmountDeltaMinor,
		LineTotalMinor:variation.AmountDeltaMinor})
	after:=OrderVariationSnapshot{
		OrderID:orderID,QuoteID:variation.QuoteID,VariationID:variation.ID,
		Scope:strings.TrimSpace(beforeScope+"\n\n"+variation.ScopeDelta),Lines:afterLines,
		AmountMinor:variation.ProposedTotalMinor,Currency:currency,PriceVersionID:priceVersionID,
		ProviderID:providerID,ActorIdentityID:actor,Reason:reason,
	}
	return before,after,nil
}

func insertOrderVariationCommand(ctx context.Context,tx pgx.Tx,actor Actor,key,commandType string,hash []byte,
	orderID,quoteID,variationID string,decisionID *string,reason string,before,after []byte) error {
	id,err:=newID()
	if err!=nil { return err }
	_,err=tx.Exec(ctx,`
		INSERT INTO order_variation_commands(
			id,tenant_id,actor_identity_id,command_type,idempotency_key,request_hash,
			order_id,quote_id,variation_id,decision_id,reason,before_snapshot,after_snapshot
		) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12::jsonb,$13::jsonb)
	`,id,actor.TenantID,actor.SubjectID,commandType,key,hash,orderID,quoteID,variationID,decisionID,reason,string(before),string(after))
	return err
}

func authorizeVariationProposalReplay(ctx context.Context,tx pgx.Tx,actor Actor,orderID,quoteID string) error {
	var tenantID,providerID,providerIdentity string
	var assignedProviderID *string
	err:=tx.QueryRow(ctx,`
		SELECT o.tenant_id,q.provider_id,p.identity_id,o.assigned_provider_id
		FROM orders o JOIN inspection_quotes q ON q.order_id=o.id
		JOIN provider_profiles p ON p.id=q.provider_id
		WHERE o.id=$1 AND q.id=$2 FOR SHARE OF o,q
	`,orderID,quoteID).Scan(&tenantID,&providerID,&providerIdentity,&assignedProviderID)
	if errors.Is(err,pgx.ErrNoRows) { return ErrQuoteNotFound }
	if err!=nil { return err }
	if tenantID!=actor.TenantID || providerIdentity!=actor.SubjectID || !quoteProviderAssignmentMatches(assignedProviderID,providerID) {
		return ErrForbidden
	}
	return nil
}

func authorizeVariationDecisionReplay(ctx context.Context,tx pgx.Tx,actor Actor,orderID string) error {
	var tenantID,customerID string
	err:=tx.QueryRow(ctx,`SELECT tenant_id,customer_id FROM orders WHERE id=$1 FOR SHARE`,orderID).Scan(&tenantID,&customerID)
	if errors.Is(err,pgx.ErrNoRows) { return ErrOrderNotFound }
	if err!=nil { return err }
	if tenantID!=actor.TenantID || customerID!=actor.SubjectID { return ErrForbidden }
	return nil
}

func (s *Store) ProposeOrderQuoteVariation(ctx context.Context,actor Actor,orderID,quoteID,idempotencyKey,scopeDelta,reason string,amountDelta int64,expiresAt time.Time) (OrderVariationProposalResult,error) {
	idempotencyKey=strings.TrimSpace(idempotencyKey)
	scopeDelta=strings.TrimSpace(scopeDelta)
	reason=strings.TrimSpace(reason)
	expiresAt=expiresAt.UTC().Truncate(time.Microsecond)
	if actor.Role!=RoleProfessional || actor.SubjectID=="" || actor.TenantID=="" {
		return OrderVariationProposalResult{},ErrForbidden
	}
	if orderID=="" || quoteID=="" || idempotencyKey=="" || len(idempotencyKey)>200 ||
		reason=="" || len(reason)>1000 {
		return OrderVariationProposalResult{},ErrInvalidQuote
	}
	hash:=orderVariationHash(orderVariationRequestHash{CommandType:"proposal",OrderID:orderID,QuoteID:quoteID,
		ScopeDelta:scopeDelta,AmountDeltaMinor:amountDelta,ExpiresAt:expiresAt.UTC(),Reason:reason})
	tx,err:=s.DB.BeginTx(ctx,pgx.TxOptions{})
	if err!=nil { return OrderVariationProposalResult{},err }
	defer tx.Rollback(ctx)
	if err=authorizeMembershipTx(ctx,tx,actor,RoleProfessional); err!=nil { return OrderVariationProposalResult{},err }
	if err=lockOrderVariationKey(ctx,tx,actor,idempotencyKey); err!=nil { return OrderVariationProposalResult{},err }
	if existing,found,lookupErr:=lookupOrderVariationCommand(ctx,tx,actor,idempotencyKey,"proposal",hash); lookupErr!=nil {
		return OrderVariationProposalResult{},lookupErr
	} else if found {
		if err=authorizeVariationProposalReplay(ctx,tx,actor,orderID,quoteID); err!=nil { return OrderVariationProposalResult{},err }
		if existing.VariationID==nil { return OrderVariationProposalResult{},ErrOrderVariationIdempotencyConflict }
		variation,loadErr:=loadVariationByID(ctx,tx,*existing.VariationID)
		if loadErr!=nil { return OrderVariationProposalResult{},loadErr }
		var before,after OrderVariationSnapshot
		if json.Unmarshal(existing.BeforeSnapshot,&before)!=nil || json.Unmarshal(existing.AfterSnapshot,&after)!=nil {
			return OrderVariationProposalResult{},fmt.Errorf("stored variation snapshots are invalid")
		}
		if err=tx.Commit(ctx); err!=nil { return OrderVariationProposalResult{},err }
		return OrderVariationProposalResult{Variation:variation,Before:before,After:after,Replayed:true},nil
	}
	var orderTenant string
	err=tx.QueryRow(ctx,`
		SELECT o.tenant_id FROM orders o JOIN inspection_quotes q ON q.order_id=o.id
		WHERE o.id=$1 AND q.id=$2 FOR UPDATE OF o,q
	`,orderID,quoteID).Scan(&orderTenant)
	if errors.Is(err,pgx.ErrNoRows) { return OrderVariationProposalResult{},ErrQuoteNotFound }
	if err!=nil { return OrderVariationProposalResult{},err }
	if orderTenant!=actor.TenantID { return OrderVariationProposalResult{},ErrForbidden }
	if existing,found,lookupErr:=lookupOrderVariationCommand(ctx,tx,actor,idempotencyKey,"proposal",hash); lookupErr!=nil {
		return OrderVariationProposalResult{},lookupErr
	} else if found {
		if err=authorizeVariationProposalReplay(ctx,tx,actor,orderID,quoteID); err!=nil { return OrderVariationProposalResult{},err }
		if existing.VariationID==nil { return OrderVariationProposalResult{},ErrOrderVariationIdempotencyConflict }
		variation,loadErr:=loadVariationByID(ctx,tx,*existing.VariationID)
		if loadErr!=nil { return OrderVariationProposalResult{},loadErr }
		var before,after OrderVariationSnapshot
		if json.Unmarshal(existing.BeforeSnapshot,&before)!=nil || json.Unmarshal(existing.AfterSnapshot,&after)!=nil {
			return OrderVariationProposalResult{},fmt.Errorf("stored variation snapshots are invalid")
		}
		if err=tx.Commit(ctx); err!=nil { return OrderVariationProposalResult{},err }
		return OrderVariationProposalResult{Variation:variation,Before:before,After:after,Replayed:true},nil
	}
	variation,err:=s.proposeQuoteVariationTx(ctx,tx,actor,quoteID,scopeDelta,amountDelta,expiresAt,"")
	if err!=nil { return OrderVariationProposalResult{},err }
	before,after,err:=buildOrderVariationSnapshots(ctx,tx,orderID,variation,actor.SubjectID,reason)
	if err!=nil { return OrderVariationProposalResult{},err }
	beforeJSON,err:=json.Marshal(before); if err!=nil { return OrderVariationProposalResult{},err }
	afterJSON,err:=json.Marshal(after); if err!=nil { return OrderVariationProposalResult{},err }
	if err=insertOrderVariationCommand(ctx,tx,actor,idempotencyKey,"proposal",hash,orderID,quoteID,variation.ID,nil,reason,beforeJSON,afterJSON); err!=nil {
		return OrderVariationProposalResult{},err
	}
	if err=tx.Commit(ctx); err!=nil { return OrderVariationProposalResult{},err }
	return OrderVariationProposalResult{Variation:variation,Before:before,After:after},nil
}

func loadVariationSnapshotsForDecision(ctx context.Context,tx pgx.Tx,orderID string,variation QuoteVariation,actorID,reason string) ([]byte,[]byte,error) {
	var beforeJSON,afterJSON []byte
	err:=tx.QueryRow(ctx,`
		SELECT before_snapshot,after_snapshot FROM order_variation_commands
		WHERE variation_id=$1 AND command_type='proposal'
		ORDER BY created_at LIMIT 1
	`,variation.ID).Scan(&beforeJSON,&afterJSON)
	if err==nil { return beforeJSON,afterJSON,nil }
	if !errors.Is(err,pgx.ErrNoRows) { return nil,nil,err }
	before,after,err:=buildOrderVariationSnapshots(ctx,tx,orderID,variation,"",variation.ScopeDelta)
	if err!=nil { return nil,nil,err }
	beforeJSON,err=json.Marshal(before); if err!=nil { return nil,nil,err }
	afterJSON,err=json.Marshal(after); if err!=nil { return nil,nil,err }
	return beforeJSON,afterJSON,nil
}

func (s *Store) ApproveOrderQuoteVariation(ctx context.Context,actor Actor,orderID,variationID,idempotencyKey string) (OrderVariationDecisionResult,error) {
	return s.decideOrderQuoteVariation(ctx,actor,orderID,variationID,idempotencyKey,"approval","")
}

func (s *Store) RejectOrderQuoteVariation(ctx context.Context,actor Actor,orderID,variationID,idempotencyKey,reason string) (OrderVariationDecisionResult,error) {
	return s.decideOrderQuoteVariation(ctx,actor,orderID,variationID,idempotencyKey,"rejection",reason)
}

func (s *Store) decideOrderQuoteVariation(ctx context.Context,actor Actor,orderID,variationID,idempotencyKey,commandType,reason string) (OrderVariationDecisionResult,error) {
	idempotencyKey=strings.TrimSpace(idempotencyKey)
	reason=strings.TrimSpace(reason)
	if actor.Role!=RoleCustomer || actor.SubjectID=="" || actor.TenantID=="" {
		return OrderVariationDecisionResult{},ErrForbidden
	}
	if orderID=="" || variationID=="" || idempotencyKey=="" || len(idempotencyKey)>200 {
		return OrderVariationDecisionResult{},ErrInvalidQuote
	}
	if commandType=="rejection" && (reason=="" || len(reason)>1000) {
		return OrderVariationDecisionResult{},ErrInvalidQuote
	}
	hash:=orderVariationHash(orderVariationRequestHash{CommandType:commandType,OrderID:orderID,VariationID:variationID,Reason:reason})
	tx,err:=s.DB.BeginTx(ctx,pgx.TxOptions{})
	if err!=nil { return OrderVariationDecisionResult{},err }
	defer tx.Rollback(ctx)
	if err=authorizeMembershipTx(ctx,tx,actor,RoleCustomer); err!=nil { return OrderVariationDecisionResult{},err }
	if err=lockOrderVariationKey(ctx,tx,actor,idempotencyKey); err!=nil { return OrderVariationDecisionResult{},err }
	if existing,found,lookupErr:=lookupOrderVariationCommand(ctx,tx,actor,idempotencyKey,commandType,hash); lookupErr!=nil {
		return OrderVariationDecisionResult{},lookupErr
	} else if found {
		if err=authorizeVariationDecisionReplay(ctx,tx,actor,orderID); err!=nil { return OrderVariationDecisionResult{},err }
		if existing.DecisionID==nil { return OrderVariationDecisionResult{},ErrOrderVariationIdempotencyConflict }
		decision,loadErr:=loadVariationDecisionByID(ctx,tx,*existing.DecisionID)
		if loadErr!=nil { return OrderVariationDecisionResult{},loadErr }
		if err=tx.Commit(ctx); err!=nil { return OrderVariationDecisionResult{},err }
		return OrderVariationDecisionResult{Decision:decision,Replayed:true},nil
	}
	var quoteID,orderTenant string
	err=tx.QueryRow(ctx,`
		SELECT q.id,o.tenant_id FROM quote_variations v
		JOIN inspection_quotes q ON q.id=v.quote_id JOIN orders o ON o.id=q.order_id
		WHERE o.id=$1 AND v.id=$2 FOR UPDATE OF v,o
	`,orderID,variationID).Scan(&quoteID,&orderTenant)
	if errors.Is(err,pgx.ErrNoRows) { return OrderVariationDecisionResult{},ErrQuoteVariationNotFound }
	if err!=nil { return OrderVariationDecisionResult{},err }
	if orderTenant!=actor.TenantID { return OrderVariationDecisionResult{},ErrForbidden }
	if existing,found,lookupErr:=lookupOrderVariationCommand(ctx,tx,actor,idempotencyKey,commandType,hash); lookupErr!=nil {
		return OrderVariationDecisionResult{},lookupErr
	} else if found {
		if err=authorizeVariationDecisionReplay(ctx,tx,actor,orderID); err!=nil { return OrderVariationDecisionResult{},err }
		if existing.DecisionID==nil { return OrderVariationDecisionResult{},ErrOrderVariationIdempotencyConflict }
		decision,loadErr:=loadVariationDecisionByID(ctx,tx,*existing.DecisionID)
		if loadErr!=nil { return OrderVariationDecisionResult{},loadErr }
		if err=tx.Commit(ctx); err!=nil { return OrderVariationDecisionResult{},err }
		return OrderVariationDecisionResult{Decision:decision,Replayed:true},nil
	}
	decisionID,err:=newID()
	if err!=nil { return OrderVariationDecisionResult{},err }
	var decision QuoteDecision
	var created bool
	if commandType=="approval" {
		decision,created,err=s.approveQuoteVariationTx(ctx,tx,actor,variationID,decisionID)
	} else {
		decision,created,err=s.rejectQuoteVariationTx(ctx,tx,actor,variationID,reason,decisionID)
	}
	if err!=nil { return OrderVariationDecisionResult{},err }
	variation,err:=loadVariationByID(ctx,tx,variationID)
	if err!=nil { return OrderVariationDecisionResult{},err }
	beforeJSON,afterJSON,err:=loadVariationSnapshotsForDecision(ctx,tx,orderID,variation,actor.SubjectID,reason)
	if err!=nil { return OrderVariationDecisionResult{},err }
	decisionIDValue:=decision.ID
	if err=insertOrderVariationCommand(ctx,tx,actor,idempotencyKey,commandType,hash,orderID,quoteID,variationID,&decisionIDValue,reason,beforeJSON,afterJSON); err!=nil {
		return OrderVariationDecisionResult{},err
	}
	lifecycleReason:="quote_variation_approved"
	if commandType=="rejection" { lifecycleReason="quote_variation_rejected" }
	if err=resumeOrderLifecycleAfterVariationTx(ctx,tx,actor,orderID,lifecycleReason);err!=nil { return OrderVariationDecisionResult{},err }
	if err=tx.Commit(ctx); err!=nil { return OrderVariationDecisionResult{},err }
	return OrderVariationDecisionResult{Decision:decision,Replayed:!created},nil
}

func (s *Store) ListOrderQuoteVariations(ctx context.Context,actor Actor,orderID string) ([]OrderVariationView,error) {
	if (actor.Role!=RoleCustomer && actor.Role!=RoleProfessional) || actor.SubjectID=="" || actor.TenantID=="" || orderID=="" {
		return nil,ErrForbidden
	}
	tx,err:=s.DB.BeginTx(ctx,pgx.TxOptions{})
	if err!=nil { return nil,err }
	defer tx.Rollback(ctx)
	if err=authorizeMembershipTx(ctx,tx,actor,actor.Role); err!=nil { return nil,err }
	var customerID,tenantID string
	var assignedProviderID *string
	err=tx.QueryRow(ctx,`SELECT customer_id,tenant_id,assigned_provider_id FROM orders WHERE id=$1`,orderID).
		Scan(&customerID,&tenantID,&assignedProviderID)
	if errors.Is(err,pgx.ErrNoRows) { return nil,ErrOrderNotFound }
	if err!=nil { return nil,err }
	if tenantID!=actor.TenantID { return nil,ErrForbidden }
	if actor.Role==RoleCustomer && customerID!=actor.SubjectID { return nil,ErrForbidden }
	if actor.Role==RoleProfessional {
		if assignedProviderID==nil { return nil,ErrForbidden }
		var providerIdentity string
		err=tx.QueryRow(ctx,`SELECT identity_id FROM provider_profiles WHERE id=$1 AND active=true`,*assignedProviderID).Scan(&providerIdentity)
		if err!=nil || providerIdentity!=actor.SubjectID { return nil,ErrForbidden }
	}
	rows,err:=tx.Query(ctx,`
		SELECT v.id,v.quote_id,v.revision_no,v.base_amount_minor,v.amount_delta_minor,v.proposed_total_minor,
			v.scope_delta,v.expires_at,v.created_at,q.currency,o.price_version_id,
			COALESCE(pc.reason,''),COALESCE(pc.before_snapshot,'null'::jsonb),COALESCE(pc.after_snapshot,'null'::jsonb),
			d.id,d.actor_identity_id,d.actor_role,d.action,d.reason,d.created_at
		FROM quote_variations v
		JOIN inspection_quotes q ON q.id=v.quote_id
		JOIN orders o ON o.id=q.order_id
		LEFT JOIN LATERAL (
			SELECT reason,before_snapshot,after_snapshot FROM order_variation_commands
			WHERE variation_id=v.id AND command_type='proposal' ORDER BY created_at LIMIT 1
		) pc ON true
		LEFT JOIN quote_variation_decisions d ON d.variation_id=v.id
		WHERE o.id=$1
		ORDER BY v.revision_no,v.created_at
	`,orderID)
	if err!=nil { return nil,err }
	defer rows.Close()
	items:=make([]OrderVariationView,0)
	for rows.Next() {
		var item OrderVariationView
		var beforeJSON,afterJSON []byte
		var decisionID,decisionActorID,decisionRole,decisionAction,decisionReason *string
		var decisionAt *time.Time
		if err=rows.Scan(&item.Variation.ID,&item.Variation.QuoteID,&item.Variation.RevisionNo,
			&item.Variation.BaseAmountMinor,&item.Variation.AmountDeltaMinor,&item.Variation.ProposedTotalMinor,
			&item.Variation.ScopeDelta,&item.Variation.ExpiresAt,&item.Variation.CreatedAt,&item.Currency,&item.PriceVersionID,
			&item.Reason,&beforeJSON,&afterJSON,&decisionID,&decisionActorID,&decisionRole,&decisionAction,&decisionReason,&decisionAt); err!=nil {
			return nil,err
		}
		if len(beforeJSON)>0 && string(beforeJSON)!="null" { if err=json.Unmarshal(beforeJSON,&item.Before); err!=nil { return nil,err } }
		if len(afterJSON)>0 && string(afterJSON)!="null" { if err=json.Unmarshal(afterJSON,&item.After); err!=nil { return nil,err } }
		if decisionID!=nil {
			item.Decision=&QuoteDecision{ID:*decisionID,VariationID:item.Variation.ID,
				ActorIdentityID:orderVariationValueOrEmpty(decisionActorID),ActorRole:orderVariationValueOrEmpty(decisionRole),
				Action:orderVariationValueOrEmpty(decisionAction),Reason:orderVariationValueOrEmpty(decisionReason)}
			if decisionAt!=nil { item.Decision.CreatedAt=*decisionAt }
		}
		items=append(items,item)
	}
	if err=rows.Err(); err!=nil { return nil,err }
	if err=tx.Commit(ctx); err!=nil { return nil,err }
	return items,nil
}

func orderVariationValueOrEmpty(value *string) string {
	if value==nil { return "" }
	return *value
}
