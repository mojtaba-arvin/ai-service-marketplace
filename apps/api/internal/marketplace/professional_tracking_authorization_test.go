package marketplace

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

type professionalTrackingSupportAccessAuthorizerFixture struct {
	grant ProfessionalTrackingSupportAccess
	err   error
	calls int
	grantID string
}

func (f *professionalTrackingSupportAccessAuthorizerFixture) AuthorizeProfessionalTrackingSupportAccessTx(
	_ context.Context,
	_ pgx.Tx,
	_ Actor,
	_ ProfessionalTrackingOrderContext,
	grantID string,
) (ProfessionalTrackingSupportAccess, error) {
	f.calls++
	f.grantID = grantID
	return f.grant, f.err
}

func professionalTrackingOrderFixture() ProfessionalTrackingOrderContext {
	return ProfessionalTrackingOrderContext{
		TenantID:                 "tenant-1",
		OrderID:                  "order-1",
		CustomerIdentityID:       "customer-1",
		AssignedProviderID:       "provider-1",
		ProfessionalIdentityID:   "professional-1",
		AssignmentID:             "assignment-1",
		State:                    OrderLifecycleState(ProfessionalTrackingStateEnRoute),
		MarketCode:               "OM",
		Locale:                   "en-OM",
		MarketTimezone:           "Asia/Muscat",
		TrafficClass:             "test",
		CategoryCode:             "home-cleaning",
		CountryCode:              "OM",
		RegionCode:               "muscat",
		CityCode:                 "muscat-city",
		AreaCode:                 "al-khuwair",
		RegionKey:                "muscat/muscat-city/al-khuwair",
		ScheduledAt:              time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC),
		AssignmentCreatedAt:      time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC),
	}
}

func TestAuthorizeProfessionalTrackingWriteRequiresCurrentAssignedProfessional(t *testing.T) {
	actor := Actor{SubjectID: "professional-1", TenantID: "tenant-1", Role: RoleProfessional}
	order := professionalTrackingOrderFixture()
	policy := validProfessionalTrackingPolicy()

	if err := AuthorizeProfessionalTrackingWrite(actor, order, policy); err != nil {
		t.Fatalf("current assigned professional should be allowed: %v", err)
	}

	cases := []struct {
		name   string
		actor  Actor
		order  ProfessionalTrackingOrderContext
		policy ProfessionalTrackingPolicy
	}{
		{name: "wrong role", actor: Actor{SubjectID: "customer-1", TenantID: "tenant-1", Role: RoleCustomer}, order: order, policy: policy},
		{name: "wrong tenant", actor: Actor{SubjectID: "professional-1", TenantID: "tenant-2", Role: RoleProfessional}, order: order, policy: policy},
		{name: "different professional", actor: Actor{SubjectID: "professional-2", TenantID: "tenant-1", Role: RoleProfessional}, order: order, policy: policy},
		{name: "missing assignment", actor: actor, order: func() ProfessionalTrackingOrderContext { v := order; v.AssignmentID = ""; return v }(), policy: policy},
		{name: "ineligible lifecycle", actor: actor, order: func() ProfessionalTrackingOrderContext { v := order; v.State = OrderLifecycleState(ProfessionalTrackingStateArrived); return v }(), policy: policy},
		{name: "collection disabled", actor: actor, order: order, policy: func() ProfessionalTrackingPolicy { v := policy; v.CollectionEnabled = false; return v }()},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if err := AuthorizeProfessionalTrackingWrite(test.actor, test.order, test.policy); !errors.Is(err, ErrProfessionalTrackingAccessDenied) {
				t.Fatalf("authorization error = %v, want ErrProfessionalTrackingAccessDenied", err)
			}
		})
	}
}

func TestAuthorizeProfessionalTrackingReadRequiresParticipantAndScopedSupportGrant(t *testing.T) {
	ctx := context.Background()
	order := professionalTrackingOrderFixture()
	policy := validProfessionalTrackingPolicy()

	customer := Actor{SubjectID: "customer-1", TenantID: "tenant-1", Role: RoleCustomer}
	if _, err := AuthorizeProfessionalTrackingRead(ctx, nil, customer, order, policy, "", nil); err != nil {
		t.Fatalf("assigned customer should be allowed: %v", err)
	}

	professional := Actor{SubjectID: "professional-1", TenantID: "tenant-1", Role: RoleProfessional}
	if _, err := AuthorizeProfessionalTrackingRead(ctx, nil, professional, order, policy, "", nil); err != nil {
		t.Fatalf("assigned professional should be allowed: %v", err)
	}

	support := Actor{SubjectID: "support-1", TenantID: "tenant-1", Role: RoleSupport}
	authorizer := &professionalTrackingSupportAccessAuthorizerFixture{
		grant: ProfessionalTrackingSupportAccess{ID: "grant-1", TenantID: "tenant-1", OrderID: "order-1"},
	}
	grant, err := AuthorizeProfessionalTrackingRead(ctx, nil, support, order, policy, "grant-1", authorizer)
	if err != nil || grant.ID != "grant-1" || authorizer.calls != 1 || authorizer.grantID != "grant-1" {
		t.Fatalf("authorized support read = %#v, calls=%d grantID=%q err=%v", grant, authorizer.calls, authorizer.grantID, err)
	}

	cases := []struct {
		name   string
		actor  Actor
		order  ProfessionalTrackingOrderContext
		policy ProfessionalTrackingPolicy
		grant  string
		auth   ProfessionalTrackingSupportAccessAuthorizer
	}{
		{name: "different customer", actor: Actor{SubjectID: "customer-2", TenantID: "tenant-1", Role: RoleCustomer}, order: order, policy: policy},
		{name: "different professional", actor: Actor{SubjectID: "professional-2", TenantID: "tenant-1", Role: RoleProfessional}, order: order, policy: policy},
		{name: "cross tenant", actor: Actor{SubjectID: "customer-1", TenantID: "tenant-2", Role: RoleCustomer}, order: order, policy: policy},
		{name: "support without grant", actor: support, order: order, policy: policy, auth: authorizer},
		{name: "support without authorizer", actor: support, order: order, policy: policy, grant: "grant-1"},
		{name: "customer display disabled", actor: customer, order: order, policy: func() ProfessionalTrackingPolicy { v := policy; v.CustomerDisplayEnabled = false; return v }()},
		{name: "support access disabled", actor: support, order: order, policy: func() ProfessionalTrackingPolicy { v := policy; v.SupportAccessEnabled = false; return v }(), grant: "grant-1", auth: authorizer},
		{name: "ineligible lifecycle", actor: customer, order: func() ProfessionalTrackingOrderContext { v := order; v.State = OrderLifecycleRequested; return v }(), policy: policy},
		{name: "missing assignment", actor: customer, order: func() ProfessionalTrackingOrderContext { v := order; v.AssignmentID = ""; return v }(), policy: policy},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if _, err := AuthorizeProfessionalTrackingRead(ctx, nil, test.actor, test.order, test.policy, test.grant, test.auth); !errors.Is(err, ErrProfessionalTrackingAccessDenied) {
				t.Fatalf("authorization error = %v, want ErrProfessionalTrackingAccessDenied", err)
			}
		})
	}
}

func TestAuthorizeProfessionalArrivalObservationRequiresAssignedProfessionalAndArrivedState(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	order := professionalTrackingOrderFixture()
	order.State = OrderLifecycleState(ProfessionalTrackingStateArrived)
	order.EnRouteAt = ptrTime(now.Add(-20 * time.Minute))
	order.ArrivedAt = ptrTime(now)
	actor := Actor{SubjectID: "professional-1", TenantID: "tenant-1", Role: RoleProfessional}
	policy := validProfessionalTrackingPolicy()

	if err := AuthorizeProfessionalArrivalObservation(actor, order, policy); err != nil {
		t.Fatalf("assigned professional should be allowed to record arrival: %v", err)
	}

	cases := []struct {
		name   string
		actor  Actor
		order  ProfessionalTrackingOrderContext
		policy ProfessionalTrackingPolicy
	}{
		{name: "wrong role", actor: Actor{SubjectID: "customer-1", TenantID: "tenant-1", Role: RoleCustomer}, order: order, policy: policy},
		{name: "wrong tenant", actor: Actor{SubjectID: "professional-1", TenantID: "tenant-2", Role: RoleProfessional}, order: order, policy: policy},
		{name: "different professional", actor: Actor{SubjectID: "professional-2", TenantID: "tenant-1", Role: RoleProfessional}, order: order, policy: policy},
		{name: "missing assignment", actor: actor, order: func() ProfessionalTrackingOrderContext { v := order; v.AssignmentID = ""; return v }(), policy: policy},
		{name: "not arrived", actor: actor, order: func() ProfessionalTrackingOrderContext { v := order; v.State = OrderLifecycleState(ProfessionalTrackingStateEnRoute); return v }(), policy: policy},
		{name: "missing en route time", actor: actor, order: func() ProfessionalTrackingOrderContext { v := order; v.EnRouteAt = nil; return v }(), policy: policy},
		{name: "missing arrival time", actor: actor, order: func() ProfessionalTrackingOrderContext { v := order; v.ArrivedAt = nil; return v }(), policy: policy},
		{name: "arrival observation disabled", actor: actor, order: order, policy: func() ProfessionalTrackingPolicy { v := policy; v.ArrivalObservationEnabled = false; return v }()},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if err := AuthorizeProfessionalArrivalObservation(test.actor, test.order, test.policy); !errors.Is(err, ErrProfessionalTrackingAccessDenied) {
				t.Fatalf("authorization error = %v, want ErrProfessionalTrackingAccessDenied", err)
			}
		})
	}
}

func TestProfessionalTrackingRegionKeyFailsClosedWithoutCoarseGeography(t *testing.T) {
	if got := professionalTrackingRegionKey("muscat", "muscat-city", "al-khuwair"); got != "muscat/muscat-city/al-khuwair" {
		t.Fatalf("complete coarse region key = %q", got)
	}
	for _, values := range [][3]string{{"", "muscat-city", "al-khuwair"}, {"muscat", "", "al-khuwair"}, {"muscat", "muscat-city", ""}} {
		if got := professionalTrackingRegionKey(values[0], values[1], values[2]); got != "unknown" {
			t.Fatalf("incomplete geography %q produced region key %q, want unknown", values, got)
		}
	}
}

func ptrTime(value time.Time) *time.Time { return &value }
