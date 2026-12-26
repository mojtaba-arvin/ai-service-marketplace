package growthworker

import (
	"context"

	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/growth"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/marketplace"
)

// MarketplaceFulfillmentResolver is the concrete application adapter for the
// customer-selected immutable order snapshot pinned by a recurrence policy.
type MarketplaceFulfillmentResolver struct {
	Store *marketplace.Store
}

func (r MarketplaceFulfillmentResolver) Resolve(ctx context.Context, due growth.DueSchedule) (FulfillmentContext, error) {
	if r.Store == nil {
		return FulfillmentContext{}, ErrFulfillmentContextUnavailable
	}
	actor := marketplace.Actor{
		TenantID: due.TenantID,
		SubjectID: due.CustomerIdentityID,
		Role: marketplace.RoleCustomer,
	}
	return r.Store.ResolveRecurringFulfillmentContext(
		ctx,
		actor,
		due.SubscriptionID,
		due.Cursor.Policy.FulfillmentContextOrderID,
		due.Cursor.Policy.GeographyCatalogVersion,
	)
}
