-- Disposable, isolated Growth editorial identities and eligibility for browser/API E2E.
-- Run only against the throwaway E2E database after migrations and seed-mvp.sql.
BEGIN;
INSERT INTO phone_identities(id,phone_e164) VALUES
 ('growth-e2e-author','+15550000004'),('growth-e2e-reviewer','+15550000005'),
 ('growth-e2e-publisher','+15550000006'),('growth-e2e-provider','+15550000007'),
 ('growth-e2e-foreign','+15550000008')
ON CONFLICT(phone_e164) DO NOTHING;
INSERT INTO identity_memberships(id,identity_id,tenant_id,role)
SELECT 'growth-e2e-'||role_name||'-membership',p.id,tenant_id,'operator'
FROM (VALUES ('author','+15550000004','tenant-e2e'),('reviewer','+15550000005','tenant-e2e'),
 ('publisher','+15550000006','tenant-e2e'),('foreign','+15550000008','tenant-e2e-foreign')) AS seed(role_name,phone,tenant_id)
JOIN phone_identities p ON p.phone_e164=seed.phone
ON CONFLICT(identity_id,tenant_id,role) DO NOTHING;
WITH desired(identity_id,action) AS (VALUES
 ('growth-e2e-author','growth:content:author'),
 ('growth-e2e-reviewer','growth:content:review'),
 ('growth-e2e-publisher','growth:content:publish')
), inserted AS (
 INSERT INTO operator_action_grants(id,identity_id,tenant_id,action,granted_by_kind,granted_by_identity_id,grant_reason)
 SELECT 'growth-e2e-grant-'||md5(d.identity_id||':'||d.action),d.identity_id,'tenant-e2e',d.action,
        'system_bootstrap',NULL,'Disposable Growth editorial browser/API E2E fixture'
 FROM desired d
 WHERE NOT EXISTS (SELECT 1 FROM operator_action_grants g WHERE g.identity_id=d.identity_id
   AND g.tenant_id='tenant-e2e' AND g.action=d.action AND g.revoked_at IS NULL)
 RETURNING id,identity_id,tenant_id,action
)
INSERT INTO operator_permission_events(grant_id,tenant_id,identity_id,action,event_type,actor_kind,actor_identity_id,reason,after_state)
SELECT id,tenant_id,identity_id,action,'granted','system_bootstrap',NULL,
 'Disposable Growth editorial browser/API E2E fixture','{"fixture":true}'::jsonb FROM inserted;
INSERT INTO service_categories(id,slug,display_name,enabled)
VALUES (:'growth_service_id',:'growth_service_id','Growth E2E service',true)
ON CONFLICT(id) DO UPDATE SET slug=EXCLUDED.slug,display_name=EXCLUDED.display_name,enabled=true;
INSERT INTO market_category_visibility(market_code,category_id,visible)
VALUES ('ZZ',:'growth_service_id',true)
ON CONFLICT(market_code,category_id) DO UPDATE SET visible=true,updated_at=now();
INSERT INTO category_translations(market_code,category_id,locale,display_name,description)
VALUES ('ZZ',:'growth_service_id','en','Growth E2E service','Disposable editorial API integration fixture')
ON CONFLICT(market_code,category_id,locale) DO UPDATE
SET display_name=EXCLUDED.display_name,description=EXCLUDED.description,updated_at=now();
INSERT INTO provider_profiles(id,identity_id,tenant_id,display_name,active,verified_at,verified_by_identity_id)
VALUES ('growth-e2e-provider-profile','growth-e2e-provider','tenant-e2e',
 'Growth E2E verified provider',true,now(),'growth-e2e-provider')
ON CONFLICT(id) DO UPDATE SET active=true,verified_at=now(),verified_by_identity_id='growth-e2e-provider';
INSERT INTO provider_skills(id,provider_id,category_id,verified_at,verified_by_identity_id)
VALUES (('growth-e2e-provider-skill-'||:'growth_service_id'),'growth-e2e-provider-profile',:'growth_service_id',now(),'growth-e2e-provider')
ON CONFLICT(id) DO NOTHING;
INSERT INTO provider_service_areas(id,provider_id,country_code,region_code,city_code,area_code,active)
VALUES ('growth-e2e-provider-area','growth-e2e-provider-profile','ZZ','Muscat','Muscat','Al-Khuwair',true)
ON CONFLICT(id) DO UPDATE SET active=true;
INSERT INTO growth_content_versions
 (id,tenant_id,market_code,locale,service_id,region_code,version,service_slug,region_slug,title,description,body,status,author_identity_id,ai_origin,created_at,updated_at)
SELECT :'foreign_version_id','tenant-e2e-foreign','ZZ','en',:'growth_service_id','Muscat',1,
 :'growth_service_id','muscat','Foreign tenant editorial version',
 'This version belongs to a different tenant and must remain undiscoverable.',
 repeat('Foreign tenant content is deliberately isolated from the active tenant. ',4),
 'draft','growth-e2e-foreign','human',now(),now()
WHERE NOT EXISTS (SELECT 1 FROM growth_content_versions WHERE id=:'foreign_version_id');
INSERT INTO growth_content_lifecycle_events
 (id,version_id,tenant_id,event_type,from_status,to_status,actor_kind,actor_identity_id,
  reason,approval_reference,before_state,after_state,created_at)
SELECT 'growth-e2e-foreign-event-'||:'foreign_version_id',:'foreign_version_id',
 'tenant-e2e-foreign','created',NULL,'draft','operator','growth-e2e-foreign',
 'Disposable foreign-tenant isolation fixture','', '{}'::jsonb,
 jsonb_build_object('status','draft','fixture',true),now()
WHERE NOT EXISTS (
 SELECT 1 FROM growth_content_lifecycle_events WHERE version_id=:'foreign_version_id'
   AND tenant_id='tenant-e2e-foreign' AND event_type='created'
);
COMMIT;
