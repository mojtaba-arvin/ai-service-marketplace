package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var migrationFiles = []string{
	"001_walking_skeleton.sql",
	"002_identity.sql",
	"003_sessions.sql",
	"004_catalog.sql",
	"005_pricing.sql",
	"006_provider_eligibility.sql",
	"007_market_config.sql",
	"008_catalog_localization.sql",
	"009_ledger_accounts.sql",
	"010_ledger_idempotency_reversal.sql",
	"011_payment_adapter_contract.sql",
	"012_settlement_reconciliation.sql",
	"013_inspection_quotes.sql",
	"014_quote_variations.sql",
	"015_order_schedule.sql",
	"016_cancellation_policy.sql",
	"017_provider_availability.sql",
	"018_dispatch_offers.sql",
	"019_outbox_delivery.sql",
	"020_professional_verification.sql",
	"021_support_cases.sql",
	"022_identity_memberships.sql",
	"023_order_tenant_scope.sql",
	"024_organizations_properties.sql",
	"025_auth_devices.sql",
	"026_market_config_audit.sql",
	"027_service_form_versions.sql",
	"028_order_service_form_answers.sql",
	"029_order_completion_approval.sql",
	"030_analytics_event_projection.sql",
	"031_operator_action_grants.sql",
	"032_operator_permission_event_integrity.sql",
	"033_incident_report_intake.sql",
	"034_incident_reviewer_workflow.sql",
	"035_private_incident_evidence.sql",
	"036_ledger_truncate_guard.sql",
	"037_incident_evidence_lifecycle.sql",
	"038_incident_evidence_deletion.sql",
	"039_incident_evidence_orphan_inventory.sql",
	"040_finance_rule_lifecycle.sql",
	"041_operator_audit_read_grant.sql",
	"042_order_payment_attribution.sql",
	"043_finance_ledger_account_mappings.sql",
	"044_finance_rule_applications.sql",
	"045_finance_case_workflows.sql",
	"046_support_escalation_workflow.sql",
	"047_professional_export_audits.sql",
	"048_growth_content_lifecycle.sql",
	"049_professional_offline_commands.sql",
	"050_support_teams.sql",
	"051_professional_offline_command_key_ring.sql",
	"052_identity_membership_lifecycle.sql",
	"053_operator_permission_recovery.sql",
	"054_finance_case_source_exposure_index.sql",
	"055_b2b_integration_credentials.sql",
	"056_finance_case_settlement_mappings.sql",
	"057_finance_non_cash_entitlement_expiry_policy.sql",
	"058_chargeback_terminal_reversal_mapping.sql",
	"059_b2b_webhook_delivery.sql",
	"060_finance_invoice_snapshots.sql",
	"061_finance_case_terminal_evidence.sql",
	"062_immutable_order_audit_outbox.sql","063_order_variation_commands.sql",
	"064_identity_address_book.sql",
	"065_inspection_quote_commands.sql",
	"066_price_package_subscriptions.sql",
	"067_service_package_menu_identity_guard.sql",
	"068_analytics_event_time_finality.sql",
	"069_purpose_specific_consent.sql",
	"070_growth_recurrence.sql",
	"071_identity_retention_cleanup.sql",
	"072_provider_market_memberships.sql",
	"073_provider_service_area_lifecycle.sql",
	"074_professional_academy.sql",
	"075_professional_availability_schedules.sql",
	"076_provider_lifecycle_traffic_class.sql",
	"077_identity_saved_address_commands.sql",
	"078_finance_order_escrow_holds.sql",
	"079_notification_preferences.sql",
	"080_dispatch_capacity_controls.sql",
	"081_growth_referral_attribution.sql",
	"082_growth_recurrence_pause_resume.sql",
	"083_identity_privacy_device_trust.sql",
	"084_professional_credential_reviews.sql",
	"085_dispatch_strategies_reassignment.sql",
	"086_operator_feature_flags.sql",
	"087_dispatch_reassignment_release_guard.sql",
	"088_dispatch_assignment_release_guard.sql",
	"089_order_provider_release_guard.sql",
	"090_order_provider_release_guard_hardening.sql",
	"091_dispatch_ranking_configs.sql",
	"092_academy_publish_permission.sql",
	"093_support_knowledge_base.sql",
	"094_support_escalation_requests.sql",
	"095_support_copilot_suggestion_audits.sql",
	"096_order_lifecycle_state_machine.sql",
	"097_order_reviews.sql",
	"098_professional_tracking.sql",
	"099_trust_moderation_engine.sql",
	"100_order_chat_messages.sql",
	"101_order_chat_support_access.sql",
	"102_order_chat_rate_limits.sql",
	"103_order_chat_retention_cleanup_runs.sql",
	"104_order_contact_relay.sql",
	"105_maintenance_contracts.sql",
}

const advisoryLockID int64 = 824713921734

func migrationChecksum(sql []byte) string {
	sum := sha256.Sum256(sql)
	return hex.EncodeToString(sum[:])
}

func run(ctx context.Context) error {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		return errors.New("DATABASE_URL is required")
	}

	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return fmt.Errorf("configure database pool: %w", err)
	}
	defer pool.Close()

	return runWithPool(ctx, pool, migrationFiles, "migrations")
}

// runWithPool is shared by the production command and integration tests. Keeping
// the pool, ordered file list, and migration directory injectable lets CI prove
// legacy bootstrap, rollback/retry, and concurrent invocations against isolated
// PostgreSQL schemas without changing production configuration.
func runWithPool(ctx context.Context, pool *pgxpool.Pool, files []string, migrationDir string) error {
	if err := pool.Ping(ctx); err != nil {
		return fmt.Errorf("connect to database: %w", err)
	}

	conn, err := pool.Acquire(ctx)
	if err != nil {
		return fmt.Errorf("acquire migration connection: %w", err)
	}
	defer conn.Release()

	if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock($1)", advisoryLockID); err != nil {
		return fmt.Errorf("acquire migration advisory lock: %w", err)
	}
	defer func() {
		unlockCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, unlockErr := conn.Exec(unlockCtx, "SELECT pg_advisory_unlock($1)", advisoryLockID); unlockErr != nil {
			log.Printf("WARNING: release migration advisory lock: %v", unlockErr)
		}
	}()

	if _, err := conn.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS schema_migrations (
			version text PRIMARY KEY,
			checksum text NOT NULL,
			applied_at timestamptz NOT NULL DEFAULT now()
		)
	`); err != nil {
		return fmt.Errorf("create schema_migrations: %w", err)
	}

	for _, name := range files {
		sql, err := os.ReadFile(filepath.Join(migrationDir, name))
		if err != nil {
			return fmt.Errorf("read migration %s: %w", name, err)
		}
		checksum := migrationChecksum(sql)

		var appliedChecksum string
		err = conn.QueryRow(ctx,
			"SELECT checksum FROM schema_migrations WHERE version = $1", name,
		).Scan(&appliedChecksum)
		if err == nil {
			if appliedChecksum != checksum {
				return fmt.Errorf(
					"migration %s checksum mismatch: database has %s, file has %s",
					name, appliedChecksum, checksum,
				)
			}
			continue
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("check migration %s: %w", name, err)
		}

		tx, err := conn.Begin(ctx)
		if err != nil {
			return fmt.Errorf("begin migration %s: %w", name, err)
		}
		if _, err = tx.Exec(ctx, string(sql), pgx.QueryExecModeSimpleProtocol); err != nil {
			_ = tx.Rollback(ctx)
			return fmt.Errorf("apply migration %s: %w", name, err)
		}
		if _, err = tx.Exec(ctx,
			"INSERT INTO schema_migrations (version, checksum) VALUES ($1, $2)", name, checksum,
		); err != nil {
			_ = tx.Rollback(ctx)
			return fmt.Errorf("record migration %s: %w", name, err)
		}
		if err = tx.Commit(ctx); err != nil {
			return fmt.Errorf("commit migration %s: %w", name, err)
		}
		log.Printf("applied migration %s", name)
	}

	log.Printf("database migrations complete (%d files)", len(files))
	return nil
}

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	if err := run(ctx); err != nil {
		log.Fatal(err)
	}
}
