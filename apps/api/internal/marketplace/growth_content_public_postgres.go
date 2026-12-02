package marketplace

import (
	"context"
	"time"

	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/growthcontent"
)

func (r postgresGrowthContentRepository) ResolvePublic(ctx context.Context, key growthcontent.Key, serviceSlug, regionSlug string, now time.Time) (growthcontent.Version, error) {
	if r.store == nil || r.store.DB == nil || now.IsZero() {
		return growthcontent.Version{}, growthcontent.ErrNotFound
	}
	rows, err := r.store.DB.Query(ctx, `
		SELECT `+growthContentVersionColumns+`
		FROM growth_content_versions
		WHERE market_code=$1 AND locale=$2 AND service_id=$3 AND region_code=$4
		  AND service_slug=$5 AND region_slug=$6
		  AND status='published' AND published_at IS NOT NULL AND published_at<=$7
		  AND scheduled_for IS NULL
		ORDER BY tenant_id,id
		LIMIT 101
	`, key.Market, key.Locale, key.Service, key.Region, serviceSlug, regionSlug, now.UTC())
	if err != nil {
		return growthcontent.Version{}, err
	}
	defer rows.Close()

	var found *growthcontent.Version
	candidates := 0
	for rows.Next() {
		candidates++
		if candidates > 100 {
			return growthcontent.Version{}, growthcontent.ErrInvalid
		}
		version, scanErr := scanGrowthContentVersion(rows)
		if scanErr != nil {
			return growthcontent.Version{}, scanErr
		}
		eligible, eligibilityErr := growthContentEligibleQuery(ctx, r.store.DB, version.Page)
		if eligibilityErr != nil {
			return growthcontent.Version{}, eligibilityErr
		}
		if !eligible {
			continue
		}
		version.Page.MarketEnabled = true
		version.Page.LocaleEnabled = true
		version.Page.ServiceVisible = true
		version.Page.RegionEnabled = true
		if err = growthcontent.Validate(version.Page); err != nil {
			return growthcontent.Version{}, err
		}
		if found != nil {
			// A public key shared by multiple eligible tenants is ambiguous.
			// Never select a tenant by insertion order or infer ownership.
			return growthcontent.Version{}, growthcontent.ErrInvalid
		}
		copy := version
		found = &copy
	}
	if err = rows.Err(); err != nil {
		return growthcontent.Version{}, err
	}
	if found == nil {
		return growthcontent.Version{}, growthcontent.ErrNotFound
	}
	return *found, nil
}
