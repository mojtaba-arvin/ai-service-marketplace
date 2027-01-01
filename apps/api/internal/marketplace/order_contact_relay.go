package marketplace

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/consent"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/trust/contact"
)

// OrderContactRelayRepository implements the private relay store and trusted
// order-scope resolver. It never writes raw participant contact addresses.
type OrderContactRelayRepository struct {
	Store  *Store
	Policy contact.Policy
}

func NewOrderContactRelayService(store *Store, policy contact.Policy, provider contact.Provider, authorizer contact.DisclosureAuthorizer) (*contact.Service, error) {
	if policy.CustomerConsentPurpose != consent.PurposeOrderContactRelayCustomer ||
		policy.ProfessionalConsentPurpose != consent.PurposeOrderContactRelayProfessional {
		return nil, contact.ErrUnavailable
	}
	repository := &OrderContactRelayRepository{Store: store, Policy: policy}
	return contact.NewService(repository, repository, provider, authorizer, policy)
}

func (r *OrderContactRelayRepository) available() bool {
	return r != nil && r.Store != nil && r.Store.DB != nil && r.Store.ConsentService != nil && r.Policy.Version != ""
}

func (r *OrderContactRelayRepository) ResolveOrderContactScope(ctx context.Context, principal contact.Principal, orderID string) (contact.OrderScope, error) {
	if !r.available() || principal.TenantID == "" || principal.IdentityID == "" || orderID == "" {
		return contact.OrderScope{}, contact.ErrUnavailable
	}
	var scope contact.OrderScope
	var auditVersion string
	var customerMembershipActive, professionalMembershipActive bool
	var customerContactVersion, professionalContactVersion int64
	err := r.Store.DB.QueryRow(ctx, `
		SELECT o.tenant_id, o.id, o.customer_id, p.identity_id,
		       COALESCE(o.internal_state, ''),
		       COALESCE((
		           SELECT max(a.id)::text
		           FROM order_lifecycle_audit a
		           WHERE a.tenant_id = o.tenant_id AND a.order_id = o.id
		       ), ''),
		       o.country_code::text, m.default_locale,
		       customer.phone_e164, professional.phone_e164,
		       customer.contact_version, professional.contact_version,
		       EXISTS (
		           SELECT 1 FROM identity_memberships im
		           WHERE im.tenant_id=o.tenant_id AND im.identity_id=o.customer_id
		             AND im.role='customer' AND im.status='active'
		       ),
		       EXISTS (
		           SELECT 1 FROM identity_memberships im
		           WHERE im.tenant_id=o.tenant_id AND im.identity_id=p.identity_id
		             AND im.role='professional' AND im.status='active'
		       )
		FROM orders o
		JOIN provider_profiles p
		  ON p.id=o.assigned_provider_id AND p.tenant_id=o.tenant_id AND p.active=true AND p.verified_at IS NOT NULL
		JOIN markets m
		  ON m.code=o.country_code::text AND m.enabled=true
		JOIN market_locales ml
		  ON ml.market_code=m.code AND ml.locale=m.default_locale AND ml.is_default=true
		JOIN phone_identities customer ON customer.id=o.customer_id
		JOIN phone_identities professional ON professional.id=p.identity_id
		WHERE o.id=$1 AND o.tenant_id=$2
	`, orderID, principal.TenantID).Scan(
		&scope.TenantID, &scope.OrderID, &scope.CustomerIdentityID, &scope.ProfessionalIdentityID,
		&scope.OrderState, &auditVersion, &scope.MarketID, &scope.Locale,
		&scope.CustomerContactAddress, &scope.ProfessionalContactAddress,
		&customerContactVersion, &professionalContactVersion,
		&customerMembershipActive, &professionalMembershipActive,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return contact.OrderScope{}, contact.ErrForbidden
	}
	if err != nil {
		return contact.OrderScope{}, contact.ErrUnavailable
	}
	if scope.TenantID != principal.TenantID || scope.OrderID != orderID ||
		scope.CustomerIdentityID == "" || scope.ProfessionalIdentityID == "" ||
		scope.CustomerIdentityID == scope.ProfessionalIdentityID || auditVersion == "" ||
		!customerMembershipActive || !professionalMembershipActive {
		return contact.OrderScope{}, contact.ErrForbidden
	}
	if principal.IdentityID != scope.CustomerIdentityID && principal.IdentityID != scope.ProfessionalIdentityID {
		return contact.OrderScope{}, contact.ErrForbidden
	}
	scope.StateVersion = fmt.Sprintf("%s:%s:%d:%d", scope.OrderState, auditVersion, customerContactVersion, professionalContactVersion)

	customerScope := consent.Scope{
		TenantID: scope.TenantID, MarketID: scope.MarketID, Locale: scope.Locale,
		Purpose: r.Policy.CustomerConsentPurpose,
	}
	customerPolicy, err := r.Store.ConsentService.CurrentPolicy(ctx, customerScope)
	if err != nil {
		return contact.OrderScope{}, contact.ErrUnavailable
	}
	professionalScope := consent.Scope{
		TenantID: scope.TenantID, MarketID: scope.MarketID, Locale: scope.Locale,
		Purpose: r.Policy.ProfessionalConsentPurpose,
	}
	professionalPolicy, err := r.Store.ConsentService.CurrentPolicy(ctx, professionalScope)
	if err != nil {
		return contact.OrderScope{}, contact.ErrUnavailable
	}
	scope.CustomerConsentPolicyVersion = customerPolicy.Version
	scope.ProfessionalConsentPolicyVersion = professionalPolicy.Version

	if _, err := r.Store.ConsentService.Require(ctx, customerScope, scope.CustomerIdentityID); err == nil {
		scope.CustomerConsentActive = true
	} else if !errors.Is(err, consent.ErrConsentRequired) {
		return contact.OrderScope{}, contact.ErrUnavailable
	}
	if _, err := r.Store.ConsentService.Require(ctx, professionalScope, scope.ProfessionalIdentityID); err == nil {
		scope.ProfessionalConsentActive = true
	} else if !errors.Is(err, consent.ErrConsentRequired) {
		return contact.OrderScope{}, contact.ErrUnavailable
	}
	return scope, nil
}

func (r *OrderContactRelayRepository) validateReservationTx(ctx context.Context, tx pgx.Tx, reservation contact.Reservation, policy contact.Policy) error {
	if !r.available() || tx == nil {
		return contact.ErrUnavailable
	}
	var tenantID, orderID, customerID, professionalID, orderState, auditVersion, marketID, locale string
	var customerContactVersion, professionalContactVersion int64
	err := tx.QueryRow(ctx, `
		SELECT o.tenant_id, o.id, o.customer_id, p.identity_id,
		       COALESCE(o.internal_state, ''),
		       COALESCE((
		           SELECT max(a.id)::text
		           FROM order_lifecycle_audit a
		           WHERE a.tenant_id=o.tenant_id AND a.order_id=o.id
		       ), ''),
		       o.country_code::text, m.default_locale,
		       customer.contact_version, professional.contact_version
		FROM orders o
		JOIN provider_profiles p ON p.id=o.assigned_provider_id AND p.tenant_id=o.tenant_id AND p.active=true AND p.verified_at IS NOT NULL
		JOIN markets m ON m.code=o.country_code::text AND m.enabled=true
		JOIN market_locales ml ON ml.market_code=m.code AND ml.locale=m.default_locale AND ml.is_default=true
		JOIN phone_identities customer ON customer.id=o.customer_id
		JOIN phone_identities professional ON professional.id=p.identity_id
		JOIN identity_memberships customer_membership
		  ON customer_membership.tenant_id=o.tenant_id AND customer_membership.identity_id=o.customer_id
		 AND customer_membership.role='customer' AND customer_membership.status='active'
		JOIN identity_memberships professional_membership
		  ON professional_membership.tenant_id=o.tenant_id AND professional_membership.identity_id=p.identity_id
		 AND professional_membership.role='professional' AND professional_membership.status='active'
		WHERE o.id=$1 AND o.tenant_id=$2
		FOR UPDATE OF o, p, customer, professional, m, ml, customer_membership, professional_membership
	`, reservation.OrderID, reservation.TenantID).Scan(
		&tenantID, &orderID, &customerID, &professionalID, &orderState, &auditVersion,
		&marketID, &locale, &customerContactVersion, &professionalContactVersion,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return contact.ErrForbidden
	}
	if err != nil {
		return fmt.Errorf("%w: validate relay order scope: %v", contact.ErrUnavailable, err)
	}
	if tenantID != reservation.TenantID || orderID != reservation.OrderID ||
		!orderContactRelayPolicyAllowsState(policy, orderState) || orderState != reservation.OrderState ||
		fmt.Sprintf("%s:%s:%d:%d", orderState, auditVersion, customerContactVersion, professionalContactVersion) != reservation.StateVersion ||
		marketID != reservation.MarketID || locale != reservation.Locale ||
		reservation.CustomerConsentPurpose != policy.CustomerConsentPurpose ||
		reservation.ProfessionalConsentPurpose != policy.ProfessionalConsentPurpose {
		return contact.ErrForbidden
	}
	participantsMatch := (reservation.InitiatorIdentityID == customerID && reservation.TargetIdentityID == professionalID) ||
		(reservation.InitiatorIdentityID == professionalID && reservation.TargetIdentityID == customerID)
	if !participantsMatch {
		return contact.ErrForbidden
	}

	customerScope := consent.Scope{TenantID: tenantID, MarketID: marketID, Locale: locale, Purpose: reservation.CustomerConsentPurpose}
	customerGrant, err := r.Store.ConsentService.RequireTx(ctx, tx, customerScope, customerID)
	if err != nil {
		if errors.Is(err, consent.ErrConsentRequired) {
			return contact.ErrConsentRequired
		}
		return fmt.Errorf("%w: revalidate customer consent: %v", contact.ErrUnavailable, err)
	}
	professionalScope := consent.Scope{TenantID: tenantID, MarketID: marketID, Locale: locale, Purpose: reservation.ProfessionalConsentPurpose}
	professionalGrant, err := r.Store.ConsentService.RequireTx(ctx, tx, professionalScope, professionalID)
	if err != nil {
		if errors.Is(err, consent.ErrConsentRequired) {
			return contact.ErrConsentRequired
		}
		return fmt.Errorf("%w: revalidate professional consent: %v", contact.ErrUnavailable, err)
	}
	if customerGrant.PolicyVersion != reservation.CustomerConsentPolicyVersion ||
		professionalGrant.PolicyVersion != reservation.ProfessionalConsentPolicyVersion ||
		customerGrant.PolicyVersion != policy.CustomerConsentPolicyVersion ||
		professionalGrant.PolicyVersion != policy.ProfessionalConsentPolicyVersion {
		return contact.ErrConsentRequired
	}
	return nil
}

func (r *OrderContactRelayRepository) now() time.Time {
	return time.Now().UTC().Truncate(time.Microsecond)
}

func orderContactRelayPolicyAllowsState(policy contact.Policy, state string) bool {
	for _, allowed := range policy.AllowedOrderStates {
		if state == allowed {
			return true
		}
	}
	return false
}
