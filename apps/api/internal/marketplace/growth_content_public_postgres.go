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
		FROM growth_content_versions v
		WHERE v.market_code=$1 AND v.locale=$2 AND v.service_id=$3 AND v.region_code=$4
		  AND v.service_slug=$5 AND v.region_slug=$6
		  AND v.status='published' AND v.published_at IS NOT NULL AND v.published_at<=$7
		  AND v.scheduled_for IS NULL
		  AND EXISTS (
			SELECT 1
			FROM markets m
			JOIN market_locales ml ON ml.market_code=m.code AND ml.locale=v.locale
			JOIN service_categories sc
			  ON sc.id=v.service_id AND sc.enabled=true AND sc.slug=v.service_slug
			JOIN market_category_visibility mcv
			  ON mcv.market_code=m.code AND mcv.category_id=sc.id AND mcv.visible=true
			JOIN category_translations ct
			  ON ct.market_code=m.code AND ct.category_id=sc.id AND ct.locale=ml.locale
			WHERE m.code=v.market_code AND m.enabled=true AND length(m.code)=2
			  AND EXISTS (
				SELECT 1
				FROM provider_skills ps
				JOIN provider_profiles pp
				  ON pp.id=ps.provider_id AND pp.active=true AND pp.verified_at IS NOT NULL
				JOIN provider_service_areas psa
				  ON psa.provider_id=pp.id AND psa.active=true
				WHERE ps.category_id=sc.id AND ps.verified_at IS NOT NULL
				  AND pp.tenant_id=v.tenant_id
				  AND psa.country_code=m.code
				  AND lower(psa.region_code)=lower(v.region_code)
				  AND regexp_replace(lower(psa.region_code),'[^a-z0-9]+','-','g')=v.region_slug
			  )
		  )
		ORDER BY v.tenant_id,v.id
		LIMIT 2
	`, key.Market, key.Locale, key.Service, key.Region, serviceSlug, regionSlug, now.UTC())
	if err != nil {
		return growthcontent.Version{}, err
	}
	defer rows.Close()

	var found *growthcontent.Version
	for rows.Next() {
		if found != nil {
			// A public key shared by multiple eligible tenants is ambiguous.
			// Never select a tenant by insertion order or infer ownership.
			return growthcontent.Version{}, growthcontent.ErrInvalid
		}
		version, scanErr := scanGrowthContentVersion(rows)
		if scanErr != nil {
			return growthcontent.Version{}, scanErr
		}
		version.Page.MarketEnabled = true
		version.Page.LocaleEnabled = true
		version.Page.ServiceVisible = true
		version.Page.RegionEnabled = true
		if err = growthcontent.Validate(version.Page); err != nil {
			return growthcontent.Version{}, err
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


func (r postgresGrowthContentRepository) ListPublicManifest(ctx context.Context, market string, after *growthcontent.PublicManifestCursor, limit int, now time.Time) ([]growthcontent.Version, error) {
	if r.store == nil || r.store.DB == nil || now.IsZero() ||
		limit < 1 || limit > growthcontent.PublicManifestMaxLimit+1 {
		return nil, growthcontent.ErrInvalid
	}
	var cursorLocale, cursorService, cursorServiceSlug, cursorRegion, cursorRegionSlug, cursorVersionID any
	if after != nil {
		if after.Market != market {
			return nil, growthcontent.ErrInvalid
		}
		cursorLocale, cursorService, cursorServiceSlug = after.Locale, after.Service, after.ServiceSlug
		cursorRegion, cursorRegionSlug, cursorVersionID = after.Region, after.RegionSlug, after.VersionID
	}
	rows, err := r.store.DB.Query(ctx, `
		WITH eligible_versions AS (
			SELECT v.*,
			       count(*) OVER (
			         PARTITION BY v.locale,v.service_id,v.service_slug,v.region_code,v.region_slug
			       ) AS public_key_count
			FROM growth_content_versions v
			WHERE v.market_code=$1 AND v.status='published'
			  AND v.published_at IS NOT NULL AND v.published_at<=$2
			  AND v.scheduled_for IS NULL
			  AND EXISTS (
				SELECT 1
				FROM markets m
				JOIN market_locales ml ON ml.market_code=m.code AND ml.locale=v.locale
				JOIN service_categories sc
				  ON sc.id=v.service_id AND sc.enabled=true AND sc.slug=v.service_slug
				JOIN market_category_visibility mcv
				  ON mcv.market_code=m.code AND mcv.category_id=sc.id AND mcv.visible=true
				JOIN category_translations ct
				  ON ct.market_code=m.code AND ct.category_id=sc.id AND ct.locale=ml.locale
				WHERE m.code=v.market_code AND m.enabled=true AND length(m.code)=2
				  AND EXISTS (
					SELECT 1
					FROM provider_skills ps
					JOIN provider_profiles pp
					  ON pp.id=ps.provider_id AND pp.active=true AND pp.verified_at IS NOT NULL
					JOIN provider_service_areas psa
					  ON psa.provider_id=pp.id AND psa.active=true
					WHERE ps.category_id=sc.id AND ps.verified_at IS NOT NULL
					  AND pp.tenant_id=v.tenant_id
					  AND psa.country_code=m.code
					  AND lower(psa.region_code)=lower(v.region_code)
					  AND regexp_replace(lower(psa.region_code),'[^a-z0-9]+','-','g')=v.region_slug
				  )
			  )
		)
		SELECT `+growthContentVersionColumns+`
		FROM eligible_versions v
		WHERE v.public_key_count=1
		  AND ($3::text IS NULL OR
		       (v.locale,v.service_id,v.service_slug,v.region_code,v.region_slug,v.id) >
		       ($3,$4,$5,$6,$7,$8))
		ORDER BY v.locale,v.service_id,v.service_slug,v.region_code,v.region_slug,v.id
		LIMIT $9
	`, market, now.UTC(), cursorLocale, cursorService, cursorServiceSlug,
		cursorRegion, cursorRegionSlug, cursorVersionID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	versions := make([]growthcontent.Version, 0, limit)
	for rows.Next() {
		version, scanErr := scanGrowthContentVersion(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		version.Page.MarketEnabled = true
		version.Page.LocaleEnabled = true
		version.Page.ServiceVisible = true
		version.Page.RegionEnabled = true
		if scanErr = growthcontent.Validate(version.Page); scanErr != nil {
			return nil, scanErr
		}
		versions = append(versions, version)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	return versions, nil
}
