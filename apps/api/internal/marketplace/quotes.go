package marketplace

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

var (
	ErrInvalidQuote = errors.New("invalid inspection quote")
	ErrQuoteOrderNotReady = errors.New("order is not eligible for an inspection quote")
	ErrQuoteStateConflict = errors.New("invalid quote decision transition")
	ErrQuoteNotFound = errors.New("inspection quote not found")
)

var quoteLineCodePattern=regexp.MustCompile(`^[a-z][a-z0-9_-]{1,63}$`)

type QuoteLineInput struct {
	Code string `json:"code"`
	Description string `json:"description"`
	Quantity int `json:"quantity"`
	UnitAmountMinor int64 `json:"unit_amount_minor"`
}

type QuoteEvidenceInput struct {
	Kind string `json:"kind"`
	Reference string `json:"reference"`
}

type QuoteLine struct {
	ID string `json:"id"`
	Code string `json:"code"`
	Description string `json:"description"`
	Quantity int `json:"quantity"`
	UnitAmountMinor int64 `json:"unit_amount_minor"`
	LineTotalMinor int64 `json:"line_total_minor"`
}

type QuoteEvidence struct {
	Kind string `json:"kind"`
	Reference string `json:"reference"`
}

type InspectionQuote struct {
	ID string `json:"id"`
	OrderID string `json:"order_id"`
	ProviderID string `json:"provider_id"`
	RevisionNo int `json:"revision_no"`
	Currency string `json:"currency"`
	Scope string `json:"scope"`
	TotalMinor int64 `json:"total_minor"`
	ExpiresAt time.Time `json:"expires_at"`
	CreatedAt time.Time `json:"created_at"`
	Lines []QuoteLine `json:"lines,omitempty"`
	Evidence []QuoteEvidence `json:"evidence,omitempty"`
	Decisions []QuoteDecision `json:"decisions,omitempty"`
}

type QuoteDecision struct {
	ID string `json:"id"`
	QuoteID string `json:"quote_id,omitempty"`
	VariationID string `json:"variation_id,omitempty"`
	ActorIdentityID string `json:"actor_identity_id"`
	ActorRole string `json:"actor_role"`
	Action string `json:"action"`
	Reason string `json:"reason"`
	CreatedAt time.Time `json:"created_at"`
}

func quoteProviderAssignmentMatches(assignedProviderID *string,providerID string) bool {
	return assignedProviderID!=nil && *assignedProviderID==providerID
}

func latestQuoteAction(ctx context.Context,tx pgx.Tx,quoteID string) (string,error) {
	var action string
	err:=tx.QueryRow(ctx,`SELECT action FROM quote_decisions WHERE quote_id=$1 ORDER BY created_at DESC,id DESC LIMIT 1`,quoteID).Scan(&action)
	if errors.Is(err,pgx.ErrNoRows) { return "",nil }
	return action,err
}

func findQuoteDecision(ctx context.Context, tx pgx.Tx, quoteID string, actor Actor, action, reason string) (QuoteDecision, bool, error) {
	var decision QuoteDecision
	err := tx.QueryRow(ctx, `
		SELECT id,quote_id,actor_identity_id,actor_role,action,reason,created_at
		FROM quote_decisions
		WHERE quote_id=$1 AND actor_identity_id=$2 AND action=$3 AND reason=$4
		ORDER BY created_at,id LIMIT 1
	`, quoteID, actor.SubjectID, action, reason).Scan(&decision.ID, &decision.QuoteID,
		&decision.ActorIdentityID, &decision.ActorRole, &decision.Action, &decision.Reason, &decision.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) { return QuoteDecision{}, false, nil }
	if err != nil { return QuoteDecision{}, false, err }
	return decision, true, nil
}

func (s *Store) appendQuoteDecision(ctx context.Context,tx pgx.Tx,quoteID string,actor Actor,action,reason string) (QuoteDecision,error) {
	id,err:=newID()
	if err!=nil { return QuoteDecision{},err }
	var decision QuoteDecision
	err=tx.QueryRow(ctx,`
		INSERT INTO quote_decisions(id,quote_id,actor_identity_id,actor_role,action,reason)
		VALUES($1,$2,$3,$4,$5,$6)
		RETURNING id,quote_id,actor_identity_id,actor_role,action,reason,created_at
	`,id,quoteID,actor.SubjectID,string(actor.Role),action,reason).Scan(&decision.ID,&decision.QuoteID,
		&decision.ActorIdentityID,&decision.ActorRole,&decision.Action,&decision.Reason,&decision.CreatedAt)
	return decision,err
}

func (s *Store) ApproveQuote(ctx context.Context,actor Actor,quoteID string) (QuoteDecision,error) {
	if actor.Role!=RoleCustomer || actor.SubjectID=="" || actor.TenantID=="" { return QuoteDecision{},ErrForbidden }
	if err:=Authorize(actor,Resource{TenantID:actor.TenantID,OwnerID:actor.SubjectID},ActionQuoteApprove); err!=nil { return QuoteDecision{},err }
	tx,err:=s.DB.BeginTx(ctx,pgx.TxOptions{})
	if err!=nil { return QuoteDecision{},err }
	defer tx.Rollback(ctx)
	if err = authorizeMembershipTx(ctx, tx, actor, RoleCustomer); err != nil {
		return QuoteDecision{}, err
	}
	var customerID,quoteProviderID string
	var assignedProviderID *string
	var expiresAt time.Time
	err=tx.QueryRow(ctx,`
		SELECT o.customer_id,q.expires_at,q.provider_id,o.assigned_provider_id
		FROM inspection_quotes q JOIN orders o ON o.id=q.order_id
		WHERE q.id=$1 FOR UPDATE OF q,o
	`,quoteID).Scan(&customerID,&expiresAt,&quoteProviderID,&assignedProviderID)
	if errors.Is(err,pgx.ErrNoRows) { return QuoteDecision{},ErrQuoteNotFound }
	if err!=nil { return QuoteDecision{},err }
	if customerID!=actor.SubjectID { return QuoteDecision{},ErrForbidden }
	if prior, found, lookupErr := findQuoteDecision(ctx, tx, quoteID, actor, "approved", ""); lookupErr != nil {
		return QuoteDecision{}, lookupErr
	} else if found {
		if err = tx.Commit(ctx); err != nil { return QuoteDecision{}, err }
		return prior, nil
	}
	if !quoteProviderAssignmentMatches(assignedProviderID,quoteProviderID) { return QuoteDecision{},ErrQuoteStateConflict }
	if !time.Now().Before(expiresAt) { return QuoteDecision{},ErrQuoteStateConflict }
	last,err:=latestQuoteAction(ctx,tx,quoteID)
	if err!=nil { return QuoteDecision{},err }
	if last!="" { return QuoteDecision{},ErrQuoteStateConflict }
	decision,err:=s.appendQuoteDecision(ctx,tx,quoteID,actor,"approved","")
	if err!=nil { return QuoteDecision{},err }
	if err=tx.Commit(ctx); err!=nil { return QuoteDecision{},err }
	return decision,nil
}

func (s *Store) RejectQuote(ctx context.Context,actor Actor,quoteID,reason string) (QuoteDecision,error) {
	reason=strings.TrimSpace(reason)
	if actor.Role!=RoleCustomer || actor.SubjectID=="" || reason=="" || len(reason)>1000 { return QuoteDecision{},ErrForbidden }
	if err:=Authorize(actor,Resource{TenantID:actor.TenantID,OwnerID:actor.SubjectID},ActionQuoteApprove); err!=nil { return QuoteDecision{},err }
	tx,err:=s.DB.BeginTx(ctx,pgx.TxOptions{})
	if err!=nil { return QuoteDecision{},err }
	defer tx.Rollback(ctx)
	if err = authorizeMembershipTx(ctx, tx, actor, RoleCustomer); err != nil {
		return QuoteDecision{}, err
	}
	var customerID string
	var expiresAt time.Time
	err=tx.QueryRow(ctx,`
		SELECT o.customer_id,q.expires_at FROM inspection_quotes q JOIN orders o ON o.id=q.order_id
		WHERE q.id=$1 FOR UPDATE OF q
	`,quoteID).Scan(&customerID,&expiresAt)
	if errors.Is(err,pgx.ErrNoRows) { return QuoteDecision{},ErrQuoteNotFound }
	if err!=nil { return QuoteDecision{},err }
	if customerID!=actor.SubjectID { return QuoteDecision{},ErrForbidden }
	if prior, found, lookupErr := findQuoteDecision(ctx, tx, quoteID, actor, "rejected", reason); lookupErr != nil {
		return QuoteDecision{}, lookupErr
	} else if found {
		if err = tx.Commit(ctx); err != nil { return QuoteDecision{}, err }
		return prior, nil
	}
	if !time.Now().Before(expiresAt) { return QuoteDecision{},ErrQuoteStateConflict }
	last,err:=latestQuoteAction(ctx,tx,quoteID)
	if err!=nil { return QuoteDecision{},err }
	if last!="" { return QuoteDecision{},ErrQuoteStateConflict }
	decision,err:=s.appendQuoteDecision(ctx,tx,quoteID,actor,"rejected",reason)
	if err!=nil { return QuoteDecision{},err }
	if err=tx.Commit(ctx); err!=nil { return QuoteDecision{},err }
	return decision,nil
}

func (s *Store) AcceptQuote(ctx context.Context,actor Actor,quoteID string) (QuoteDecision,error) {
	if actor.Role!=RoleProfessional || actor.SubjectID=="" || actor.TenantID=="" { return QuoteDecision{},ErrForbidden }
	tx,err:=s.DB.BeginTx(ctx,pgx.TxOptions{})
	if err!=nil { return QuoteDecision{},err }
	defer tx.Rollback(ctx)
	if err = authorizeMembershipTx(ctx, tx, actor, RoleProfessional); err != nil {
		return QuoteDecision{}, err
	}
	var quoteProviderID,providerIdentityID,providerTenant,orderID,customerID string
	var assignedProviderID *string
	var expiresAt time.Time
	var quoteTotal,currentAmount int64
	err=tx.QueryRow(ctx,`
		SELECT p.id,p.identity_id,p.tenant_id,q.expires_at,q.order_id,q.total_minor,o.customer_id,o.amount_minor,o.assigned_provider_id
		FROM inspection_quotes q
		JOIN provider_profiles p ON p.id=q.provider_id AND p.active=true AND p.verified_at IS NOT NULL
		JOIN orders o ON o.id=q.order_id
		WHERE q.id=$1 FOR UPDATE OF q,o
	`,quoteID).Scan(&quoteProviderID,&providerIdentityID,&providerTenant,&expiresAt,&orderID,&quoteTotal,&customerID,&currentAmount,&assignedProviderID)
	if errors.Is(err,pgx.ErrNoRows) { return QuoteDecision{},ErrQuoteNotFound }
	if err!=nil { return QuoteDecision{},err }
	if providerIdentityID!=actor.SubjectID { return QuoteDecision{},ErrForbidden }
	if err=Authorize(actor,Resource{TenantID:providerTenant,OwnerID:providerIdentityID},ActionQuoteAccept); err!=nil { return QuoteDecision{},err }
	if prior, found, lookupErr := findQuoteDecision(ctx, tx, quoteID, actor, "accepted", ""); lookupErr != nil {
		return QuoteDecision{}, lookupErr
	} else if found {
		if err = tx.Commit(ctx); err != nil { return QuoteDecision{}, err }
		return prior, nil
	}
	if !quoteProviderAssignmentMatches(assignedProviderID,quoteProviderID) { return QuoteDecision{},ErrQuoteStateConflict }
	if !time.Now().Before(expiresAt) { return QuoteDecision{},ErrQuoteStateConflict }
	last,err:=latestQuoteAction(ctx,tx,quoteID)
	if err!=nil { return QuoteDecision{},err }
	if last!="approved" { return QuoteDecision{},ErrQuoteStateConflict }
	var revisionNo int
	if err=tx.QueryRow(ctx,`SELECT COALESCE(MAX(revision_no),0)+1 FROM order_price_revisions WHERE order_id=$1`,orderID).Scan(&revisionNo); err!=nil {
		return QuoteDecision{},err
	}
	revisionID,err:=newID()
	if err!=nil { return QuoteDecision{},err }
	if _,err=tx.Exec(ctx,`
		INSERT INTO order_price_revisions(id,order_id,revision_no,source_type,source_id,previous_amount_minor,new_amount_minor,approved_by_identity_id)
		VALUES($1,$2,$3,'quote',$4,$5,$6,$7)
	`,revisionID,orderID,revisionNo,quoteID,currentAmount,quoteTotal,customerID); err!=nil {
		return QuoteDecision{},err
	}
	if currentAmount!=quoteTotal {
		if _,err=tx.Exec(ctx,`UPDATE orders SET amount_minor=$2,updated_at=now() WHERE id=$1`,orderID,quoteTotal); err!=nil {
			return QuoteDecision{},err
		}
	}
	decision,err:=s.appendQuoteDecision(ctx,tx,quoteID,actor,"accepted","")
	if err!=nil { return QuoteDecision{},err }
	if err=tx.Commit(ctx); err!=nil { return QuoteDecision{},err }
	return decision,nil
}
