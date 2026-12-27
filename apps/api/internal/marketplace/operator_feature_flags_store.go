package marketplace

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
)

type OperatorFeatureFlagView struct {
	Key              string                 `json:"key"`
	Owner            string                 `json:"owner"`
	Description      string                 `json:"description"`
	SafeDefault      bool                   `json:"safe_default"`
	SupportsMarket   bool                   `json:"supports_market"`
	SupportsCategory bool                   `json:"supports_category"`
	Resolution       FeatureFlagResolution  `json:"resolution"`
	TargetValue      *bool                  `json:"target_value,omitempty"`
	TargetVersion    int64                  `json:"target_version"`
}

func featureFlagScopeKey(target FeatureFlagTarget, scope FeatureFlagScope) string {
	switch scope {
	case FeatureFlagScopeMarket:
		return "market:" + target.MarketCode
	case FeatureFlagScopeCategory:
		return "category:" + target.MarketCode + ":" + target.CategoryID
	default:
		return "tenant"
	}
}

func featureFlagApplicableScopeKeys(target FeatureFlagTarget, scope FeatureFlagScope) []string {
	keys := []string{"tenant"}
	if scope == FeatureFlagScopeMarket || scope == FeatureFlagScopeCategory {
		keys = append(keys, featureFlagScopeKey(target, FeatureFlagScopeMarket))
	}
	if scope == FeatureFlagScopeCategory {
		keys = append(keys, featureFlagScopeKey(target, FeatureFlagScopeCategory))
	}
	return keys
}

func validateFeatureFlagActor(actor Actor, target FeatureFlagTarget) error {
	if actor.Role != RoleOperator || strings.TrimSpace(actor.SubjectID) == "" ||
		actor.TenantID != platformTenantID || target.TenantID != actor.TenantID {
		return ErrForbidden
	}
	return nil
}

func validateFeatureFlagTargetTx(ctx context.Context, tx pgx.Tx, target FeatureFlagTarget, scope FeatureFlagScope) (bool, bool, error) {
	marketEnabled := false
	categoryAvailable := false
	if scope == FeatureFlagScopeMarket || scope == FeatureFlagScopeCategory {
		err := tx.QueryRow(ctx, `SELECT enabled FROM markets WHERE code=$1 FOR SHARE`, target.MarketCode).Scan(&marketEnabled)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && !marketEnabled) {
			return false, false, ErrFeatureFlagTargetUnavailable
		}
		if err != nil {
			return false, false, err
		}
	}
	if scope == FeatureFlagScopeCategory {
		err := tx.QueryRow(ctx, `
			SELECT c.enabled AND visibility.visible
			FROM service_categories c
			JOIN market_category_visibility visibility
			  ON visibility.category_id=c.id AND visibility.market_code=$1
			WHERE c.id=$2
			FOR SHARE OF c, visibility
		`, target.MarketCode, target.CategoryID).Scan(&categoryAvailable)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && !categoryAvailable) {
			return false, false, ErrFeatureFlagTargetUnavailable
		}
		if err != nil {
			return false, false, err
		}
	}
	return marketEnabled, categoryAvailable, nil
}

func (s *Store) ListOperatorFeatureFlags(ctx context.Context, actor Actor, requested FeatureFlagTarget) ([]OperatorFeatureFlagView, error) {
	if s == nil || s.DB == nil {
		return nil, errors.New("feature flag store database is unavailable")
	}
	target, scope, err := requested.normalized()
	if err != nil {
		return nil, err
	}
	if err = validateFeatureFlagActor(actor, target); err != nil {
		return nil, err
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if err = authorizeOperatorTx(ctx, tx, actor, Resource{TenantID: platformTenantID}, ActionMarketConfigure); err != nil {
		return nil, err
	}
	marketEnabled, categoryAvailable, err := validateFeatureFlagTargetTx(ctx, tx, target, scope)
	if err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `
		SELECT flag_key, value, version, market_code, category_id
		FROM operator_feature_flag_settings
		WHERE tenant_id=$1 AND (
			scope='tenant' OR
			($2<>'' AND scope='market' AND market_code=$2) OR
			($2<>'' AND $3<>'' AND scope='category' AND market_code=$2 AND category_id=$3)
		)
		ORDER BY flag_key, scope_key
	`, target.TenantID, target.MarketCode, target.CategoryID)
	if err != nil {
		return nil, err
	}
	settingsByKey := make(map[string][]FeatureFlagSetting)
	for rows.Next() {
		var setting FeatureFlagSetting
		var marketCode, categoryID *string
		if err = rows.Scan(&setting.Key, &setting.Value, &setting.Version, &marketCode, &categoryID); err != nil {
			rows.Close()
			return nil, err
		}
		setting.Target = FeatureFlagTarget{TenantID: target.TenantID}
		if marketCode != nil {
			setting.Target.MarketCode = *marketCode
		}
		if categoryID != nil {
			setting.Target.CategoryID = *categoryID
		}
		settingsByKey[setting.Key] = append(settingsByKey[setting.Key], setting)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return nil, err
	}
	views := make([]OperatorFeatureFlagView, 0, len(operatorFeatureFlagRegistry.Keys()))
	for _, key := range operatorFeatureFlagRegistry.Keys() {
		definition, ok := operatorFeatureFlagRegistry.Lookup(key)
		if !ok {
			continue
		}
		resolution, resolveErr := ResolveFeatureFlag(operatorFeatureFlagRegistry, key, FeatureFlagReadSnapshot{
			Target: target, MarketEnabled: marketEnabled, CategoryAvailable: categoryAvailable,
			Settings: settingsByKey[key],
		})
		if resolveErr != nil {
			return nil, resolveErr
		}
		view := OperatorFeatureFlagView{
			Key: definition.Key, Owner: definition.Owner, Description: definition.Description,
			SafeDefault: definition.SafeDefault, SupportsMarket: definition.SupportsMarket,
			SupportsCategory: definition.SupportsCategory, Resolution: resolution,
		}
		for _, setting := range settingsByKey[key] {
			_, settingScope, normalizeErr := setting.Target.normalized()
			if normalizeErr == nil && settingScope == scope {
				value := setting.Value
				view.TargetValue = &value
				view.TargetVersion = setting.Version
				break
			}
		}
		views = append(views, view)
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return views, nil
}

func (s *Store) SetOperatorFeatureFlag(ctx context.Context, actor Actor, mutation FeatureFlagMutation) (FeatureFlagSetting, FeatureFlagAuditEvent, error) {
	if s == nil || s.DB == nil {
		return FeatureFlagSetting{}, FeatureFlagAuditEvent{}, errors.New("feature flag store database is unavailable")
	}
	target, scope, err := mutation.Target.normalized()
	if err != nil {
		return FeatureFlagSetting{}, FeatureFlagAuditEvent{}, err
	}
	if err = validateFeatureFlagActor(actor, target); err != nil {
		return FeatureFlagSetting{}, FeatureFlagAuditEvent{}, err
	}
	mutation.Target = target
	mutation.ActorID = actor.SubjectID
	mutation.ActorTenantID = actor.TenantID
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return FeatureFlagSetting{}, FeatureFlagAuditEvent{}, err
	}
	defer tx.Rollback(ctx)
	if err = authorizeOperatorTx(ctx, tx, actor, Resource{TenantID: platformTenantID}, ActionMarketConfigure); err != nil {
		return FeatureFlagSetting{}, FeatureFlagAuditEvent{}, err
	}
	if _, _, err = validateFeatureFlagTargetTx(ctx, tx, target, scope); err != nil {
		return FeatureFlagSetting{}, FeatureFlagAuditEvent{}, err
	}
	scopeKey := featureFlagScopeKey(target, scope)
	lockKey := fmt.Sprintf("operator-feature-flag|%s|%s|%s", target.TenantID, mutation.Key, scopeKey)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, lockKey); err != nil {
		return FeatureFlagSetting{}, FeatureFlagAuditEvent{}, err
	}
	var settingID string
	var currentValue bool
	var currentVersion int64
	err = tx.QueryRow(ctx, `
		SELECT id, value, version FROM operator_feature_flag_settings
		WHERE tenant_id=$1 AND flag_key=$2 AND scope_key=$3 FOR UPDATE
	`, target.TenantID, mutation.Key, scopeKey).Scan(&settingID, &currentValue, &currentVersion)
	missingSetting := errors.Is(err, pgx.ErrNoRows)
	beforeValue := (*bool)(nil)
	if err == nil {
		value := currentValue
		beforeValue = &value
	} else if !missingSetting {
		return FeatureFlagSetting{}, FeatureFlagAuditEvent{}, err
	}
	nextVersion, err := ValidateFeatureFlagMutation(operatorFeatureFlagRegistry, currentVersion, mutation)
	if err != nil {
		return FeatureFlagSetting{}, FeatureFlagAuditEvent{}, err
	}
	now := time.Now().UTC()
	if missingSetting {
		settingID, err = newID()
		if err != nil {
			return FeatureFlagSetting{}, FeatureFlagAuditEvent{}, err
		}
		_, err = tx.Exec(ctx, `
			INSERT INTO operator_feature_flag_settings(
				id,tenant_id,flag_key,scope,scope_key,market_code,category_id,value,version,
				created_by_identity_id,updated_by_identity_id,last_reason,created_at,updated_at
			) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$10,$11,$12,$12)
		`, settingID, target.TenantID, mutation.Key, string(scope), scopeKey,
			nullableString(target.MarketCode), nullableString(target.CategoryID), mutation.Value,
			nextVersion, actor.SubjectID, strings.TrimSpace(mutation.Reason), now)
	} else {
		var tag pgconn.CommandTag
		tag, err = tx.Exec(ctx, `
			UPDATE operator_feature_flag_settings
			SET value=$1,version=$2,updated_by_identity_id=$3,last_reason=$4,updated_at=$5
			WHERE id=$6 AND version=$7
		`, mutation.Value, nextVersion, actor.SubjectID, strings.TrimSpace(mutation.Reason), now, settingID, currentVersion)
		if err == nil && tag.RowsAffected() != 1 {
			err = ErrFeatureFlagVersionConflict
		}
	}
	if err != nil {
		return FeatureFlagSetting{}, FeatureFlagAuditEvent{}, err
	}
	eventID, err := newID()
	if err != nil {
		return FeatureFlagSetting{}, FeatureFlagAuditEvent{}, err
	}
	event := FeatureFlagAuditEvent{
		TenantID: target.TenantID, ActorID: actor.SubjectID, Key: mutation.Key, Target: target,
		BeforeValue: beforeValue, AfterValue: mutation.Value, PreviousVersion: currentVersion,
		NewVersion: nextVersion, Reason: strings.TrimSpace(mutation.Reason), CreatedAt: now,
	}
	if err = ValidateFeatureFlagAuditEvent(operatorFeatureFlagRegistry, event); err != nil {
		return FeatureFlagSetting{}, FeatureFlagAuditEvent{}, err
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO operator_feature_flag_audit(
			id,setting_id,tenant_id,flag_key,scope,scope_key,market_code,category_id,actor_identity_id,
			before_value,after_value,previous_version,new_version,reason,created_at
		) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)
	`, eventID, settingID, target.TenantID, mutation.Key, string(scope), scopeKey,
		nullableString(target.MarketCode), nullableString(target.CategoryID), actor.SubjectID,
		beforeValue, mutation.Value, currentVersion, nextVersion, event.Reason, now)
	if err != nil {
		return FeatureFlagSetting{}, FeatureFlagAuditEvent{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return FeatureFlagSetting{}, FeatureFlagAuditEvent{}, err
	}
	return FeatureFlagSetting{Key: mutation.Key, Target: target, Value: mutation.Value, Version: nextVersion}, event, nil
}

func (s *Store) ListOperatorFeatureFlagAudit(ctx context.Context, actor Actor, key string, requested FeatureFlagTarget) ([]FeatureFlagAuditEvent, error) {
	if s == nil || s.DB == nil {
		return nil, errors.New("feature flag store database is unavailable")
	}
	target, scope, err := requested.normalized()
	if err != nil {
		return nil, err
	}
	if err = validateFeatureFlagActor(actor, target); err != nil {
		return nil, err
	}
	if _, ok := operatorFeatureFlagRegistry.Lookup(key); !ok {
		return nil, ErrFeatureFlagUnknownKey
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if err = authorizeOperatorTx(ctx, tx, actor, Resource{TenantID: platformTenantID}, ActionMarketConfigure); err != nil {
		return nil, err
	}
	if _, _, err = validateFeatureFlagTargetTx(ctx, tx, target, scope); err != nil {
		return nil, err
	}
	scopeKeys := featureFlagApplicableScopeKeys(target, scope)
	rows, err := tx.Query(ctx, `
		SELECT actor_identity_id,scope,market_code,category_id,before_value,after_value,
		       previous_version,new_version,reason,created_at
		FROM operator_feature_flag_audit
		WHERE tenant_id=$1 AND flag_key=$2 AND scope_key=ANY($3::text[])
		ORDER BY created_at DESC,id DESC LIMIT 100
	`, target.TenantID, key, scopeKeys)
	if err != nil {
		return nil, err
	}
	events := make([]FeatureFlagAuditEvent, 0)
	for rows.Next() {
		var event FeatureFlagAuditEvent
		var scopeValue string
		var marketCode, categoryID *string
		var before pgtype.Bool
		event.TenantID = target.TenantID
		event.Key = key
		if err = rows.Scan(&event.ActorID, &scopeValue, &marketCode, &categoryID, &before,
			&event.AfterValue, &event.PreviousVersion, &event.NewVersion, &event.Reason, &event.CreatedAt); err != nil {
			rows.Close()
			return nil, err
		}
		event.Target = FeatureFlagTarget{TenantID: target.TenantID}
		if marketCode != nil {
			event.Target.MarketCode = *marketCode
		}
		if categoryID != nil {
			event.Target.CategoryID = *categoryID
		}
		if before.Valid {
			value := before.Bool
			event.BeforeValue = &value
		}
		if err = ValidateFeatureFlagAuditEvent(operatorFeatureFlagRegistry, event); err != nil {
			rows.Close()
			return nil, err
		}
		_, eventScope, normalizeErr := event.Target.normalized()
		if normalizeErr != nil || string(eventScope) != scopeValue {
			rows.Close()
			return nil, ErrFeatureFlagInvalidInput
		}
		events = append(events, event)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return events, nil
}

func nullableString(value string) *string {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	normalized := strings.TrimSpace(value)
	return &normalized
}
