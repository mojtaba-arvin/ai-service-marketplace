package marketplace

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

// OrderReviewContext is the narrow Orders application contract consumed by
// Trust/Reviews. It exposes only tenant-scoped participant identity and the
// authoritative lifecycle state; review code must not query Orders tables.
type OrderReviewContext struct {
	TenantID string
	OrderID string
	CustomerIdentityID string
	AssignedProfessionalIdentityID string
	State OrderLifecycleState
}

// GetOrderReviewContextTx reads the authoritative order participants and
// lifecycle state within the caller's transaction. lockOrder serializes review
// submission against concurrent assignment and lifecycle transitions.
func (s *Store) GetOrderReviewContextTx(ctx context.Context, tx pgx.Tx, tenantID, orderID string, lockOrder bool) (OrderReviewContext,error) {
	if s==nil||s.DB==nil||tx==nil||tenantID==""||orderID=="" {
		return OrderReviewContext{},ErrOrderNotFound
	}
	query:=`
		SELECT o.tenant_id,o.id,o.customer_id,COALESCE(membership.identity_id,''),COALESCE(o.internal_state,'')
		FROM orders o
		LEFT JOIN provider_profiles p ON p.id=o.assigned_provider_id AND p.tenant_id=o.tenant_id
		LEFT JOIN identity_memberships membership
		  ON membership.identity_id=p.identity_id AND membership.tenant_id=o.tenant_id
		 AND membership.role='professional' AND membership.status='active'
		WHERE o.id=$1 AND o.tenant_id=$2
	`
	if lockOrder { query += " FOR UPDATE OF o" }
	var result OrderReviewContext
	var state string
	err:=tx.QueryRow(ctx,query,orderID,tenantID).Scan(
		&result.TenantID,&result.OrderID,&result.CustomerIdentityID,&result.AssignedProfessionalIdentityID,&state,
	)
	if errors.Is(err,pgx.ErrNoRows) { return OrderReviewContext{},ErrOrderNotFound }
	if err!=nil { return OrderReviewContext{},err }
	result.State=OrderLifecycleState(state)
	return result,nil
}

// ResolveProviderReviewSubject is the provider-profile application boundary
// used by the public review projection. It does not expose private profile data.
type ProviderReviewSubject struct {
	TenantID string
	IdentityID string
}

func (s *Store) ResolveProviderReviewSubject(ctx context.Context,providerID string) (ProviderReviewSubject,error) {
	if s==nil||s.DB==nil||providerID=="" { return ProviderReviewSubject{},ErrOrderReviewNotFound }
	var subject ProviderReviewSubject
	err:=s.DB.QueryRow(ctx,`
		SELECT tenant_id,identity_id FROM provider_profiles WHERE id=$1
	`,providerID).Scan(&subject.TenantID,&subject.IdentityID)
	if errors.Is(err,pgx.ErrNoRows) { return ProviderReviewSubject{},ErrOrderReviewNotFound }
	return subject,err
}
