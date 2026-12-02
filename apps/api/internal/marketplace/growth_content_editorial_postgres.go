package marketplace

import (
	"context"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/growthcontent"
)

func (r postgresGrowthContentRepository) ListVersions(
	ctx context.Context,
	tenantID string,
	actorIdentityID string,
	filter growthcontent.ListFilter,
	after *growthcontent.ListCursor,
	limit int,
	ownOnly bool,
) ([]growthcontent.Version, error) {
	if r.store == nil || r.store.DB == nil || strings.TrimSpace(tenantID) == "" ||
		strings.TrimSpace(actorIdentityID) == "" || limit < 1 || limit > 101 {
		return nil, growthcontent.ErrInvalid
	}
	var cursorCreatedAt, cursorVersionID any
	if after != nil {
		if after.TenantID != tenantID || after.ActorIdentityID != actorIdentityID || after.OwnOnly != ownOnly {
			return nil, growthcontent.ErrInvalid
		}
		cursorCreatedAt, cursorVersionID = after.CreatedAt.UTC(), after.VersionID
	}
	var authorFilter any
	if ownOnly {
		authorFilter = actorIdentityID
	}
	rows, err := r.store.DB.Query(ctx, `
		SELECT `+growthContentVersionColumns+`
		FROM growth_content_versions
		WHERE tenant_id=$1
		  AND ($2::text IS NULL OR market_code=$2)
		  AND ($3::text IS NULL OR locale=$3)
		  AND ($4::text IS NULL OR service_id=$4)
		  AND ($5::text IS NULL OR region_code=$5)
		  AND ($6::text IS NULL OR status=$6)
		  AND ($7::text IS NULL OR author_identity_id=$7)
		  AND ($8::timestamptz IS NULL OR (created_at,id)<($8,$9))
		ORDER BY created_at DESC,id DESC
		LIMIT $10
	`, tenantID, optionalGrowthString(filter.Market), optionalGrowthString(filter.Locale),
		optionalGrowthString(filter.Service), optionalGrowthString(filter.Region),
		optionalGrowthString(string(filter.Status)), authorFilter, cursorCreatedAt, cursorVersionID, limit)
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
		versions = append(versions, version)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	return versions, nil
}

func (r postgresGrowthContentRepository) ListEvents(ctx context.Context, tenantID, versionID string) ([]growthcontent.LifecycleEvent, error) {
	if r.store == nil || r.store.DB == nil || strings.TrimSpace(tenantID) == "" ||
		strings.TrimSpace(versionID) == "" {
		return nil, growthcontent.ErrInvalid
	}
	rows, err := r.store.DB.Query(ctx, `
		SELECT e.id,e.version_id,e.event_type,e.from_status,e.to_status,
		       e.actor_kind,e.actor_identity_id,e.reason,e.approval_reference,e.created_at
		FROM growth_content_lifecycle_events e
		JOIN growth_content_versions v
		  ON v.id=e.version_id AND v.tenant_id=e.tenant_id
		WHERE e.tenant_id=$1 AND e.version_id=$2
		ORDER BY e.created_at ASC,e.id ASC
		LIMIT $3
	`, tenantID, versionID, growthcontent.MaxLifecycleEventsPerVersion+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	events := make([]growthcontent.LifecycleEvent, 0)
	for rows.Next() {
		var event growthcontent.LifecycleEvent
		var fromStatus, actorIdentityID, approvalReference pgtype.Text
		var toStatus string
		if err = rows.Scan(&event.ID, &event.VersionID, &event.EventType, &fromStatus,
			&toStatus, &event.ActorKind, &actorIdentityID, &event.Reason,
			&approvalReference, &event.CreatedAt); err != nil {
			return nil, err
		}
		event.ToStatus = growthcontent.Status(toStatus)
		if fromStatus.Valid {
			event.FromStatus = growthcontent.Status(fromStatus.String)
		}
		if actorIdentityID.Valid {
			event.ActorIdentityID = actorIdentityID.String
		}
		if approvalReference.Valid {
			event.ApprovalReference = approvalReference.String
		}
		event.CreatedAt = event.CreatedAt.UTC()
		events = append(events, event)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if len(events) > growthcontent.MaxLifecycleEventsPerVersion {
		return nil, growthcontent.ErrInvalid
	}
	return events, nil
}

func optionalGrowthString(value string) any {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	return value
}
