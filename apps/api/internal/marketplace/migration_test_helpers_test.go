package marketplace

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/pgconn"
)

// execMigrationScript executes a complete migration file. Migration files are
// trusted repository SQL and intentionally contain multiple statements and
// dollar-quoted PL/pgSQL blocks, so they must use pgx's simple query protocol.
func execMigrationScript(ctx context.Context, pool *pgxpool.Pool, sql []byte) (pgconn.CommandTag, error) {
	return pool.Exec(ctx, string(sql), pgx.QueryExecModeSimpleProtocol)
}


// ensureTestOperatorGrants provisions an explicit operator membership and
// allowlisted grants for integration-test fixtures. It applies the grant and
// audit-integrity migrations idempotently so legacy fixture migration lists
// need not duplicate ADMIN-001 schema setup.
func ensureTestOperatorGrants(ctx context.Context, pool *pgxpool.Pool, actor Actor, actions ...Action) error {
	if actor.Role != RoleOperator || actor.SubjectID == "" || actor.TenantID == "" || len(actions) == 0 {
		return ErrForbidden
	}
	if _, err := pool.Exec(ctx, "ALTER TABLE orders ADD COLUMN IF NOT EXISTS tenant_id text"); err != nil {
		return fmt.Errorf("prepare order tenant key for incident schema: %w", err)
	}
	// These migrations are intentionally replay-safe in test schemas. Once
	// migration 040 exists, all migrations 031-040 are already installed; do
	// not replay 037 after 040 because 037 has the earlier action allowlist.
	var financeRulesInstalled bool
	if err := pool.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM information_schema.tables WHERE table_schema=current_schema() AND table_name='finance_rule_versions')").Scan(&financeRulesInstalled); err != nil {
		return fmt.Errorf("check finance rule migration: %w", err)
	}
	for _, name := range []string{
		"001_walking_skeleton.sql", "002_identity.sql", "007_market_config.sql", "022_identity_memberships.sql",
		"031_operator_action_grants.sql", "032_operator_permission_event_integrity.sql",
		"033_incident_report_intake.sql", "034_incident_reviewer_workflow.sql",
		"035_private_incident_evidence.sql", "036_ledger_truncate_guard.sql", "037_incident_evidence_lifecycle.sql", "038_incident_evidence_deletion.sql", "039_incident_evidence_orphan_inventory.sql", "040_finance_rule_lifecycle.sql",
	} {
		if financeRulesInstalled {
			switch name {
			case "031_operator_action_grants.sql", "032_operator_permission_event_integrity.sql",
				"033_incident_report_intake.sql", "034_incident_reviewer_workflow.sql",
				"035_private_incident_evidence.sql", "036_ledger_truncate_guard.sql",
				"037_incident_evidence_lifecycle.sql", "038_incident_evidence_deletion.sql",
				"039_incident_evidence_orphan_inventory.sql", "040_finance_rule_lifecycle.sql":
				continue
			}
		}
		raw, err := os.ReadFile(filepath.Join("..", "..", "migrations", name))
		if err != nil {
			return fmt.Errorf("read %s: %w", name, err)
		}
		if _, err = execMigrationScript(ctx, pool, raw); err != nil {
			return fmt.Errorf("apply %s: %w", name, err)
		}
	}
	// Migration 041 adds the read-only audit grant. Once ORDER-006's
	// migration has created order_reviews, it has also extended both operator
	// action allowlists; replaying 041 would regress those constraints and fail
	// when another test operator already holds a review grant.
	var orderReviewSchemaInstalled bool
	if err := pool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM information_schema.tables
			WHERE table_schema=current_schema() AND table_name='order_reviews'
		)
	`).Scan(&orderReviewSchemaInstalled); err != nil {
		return fmt.Errorf("check order-review migration: %w", err)
	}
	if !orderReviewSchemaInstalled {
		auditReadMigration, err := os.ReadFile(filepath.Join("..", "..", "migrations", "041_operator_audit_read_grant.sql"))
		if err != nil {
			return fmt.Errorf("read 041_operator_audit_read_grant.sql: %w", err)
		}
		if _, err = execMigrationScript(ctx, pool, auditReadMigration); err != nil {
			return fmt.Errorf("apply 041_operator_audit_read_grant.sql: %w", err)
		}
	}
	// Migration 052 replaces the operator action allowlists with the set that
	// existed before later domain capabilities were added. When ORDER-006 is
	// already installed, replaying 052 would reject its review grants while
	// rebuilding those constraints. A full migration fixture has necessarily
	// applied 052 before 097, so only replay it for legacy schemas without the
	// order-review tables.
	if !orderReviewSchemaInstalled {
		membershipLifecycleMigration, err := os.ReadFile(filepath.Join("..", "..", "migrations", "052_identity_membership_lifecycle.sql"))
		if err != nil {
			return fmt.Errorf("read 052_identity_membership_lifecycle.sql: %w", err)
		}
		if _, err = execMigrationScript(ctx, pool, membershipLifecycleMigration); err != nil {
			return fmt.Errorf("apply 052_identity_membership_lifecycle.sql: %w", err)
		}
	}
trafficClassMigration, err := os.ReadFile(filepath.Join("..", "..", "migrations", "076_provider_lifecycle_traffic_class.sql"))
	if err != nil { return fmt.Errorf("read 076_provider_lifecycle_traffic_class.sql: %w", err) }
	if _, err = execMigrationScript(ctx, pool, trafficClassMigration); err != nil {
		return fmt.Errorf("apply 076_provider_lifecycle_traffic_class.sql: %w", err)
	}
	referralMigration, err := os.ReadFile(filepath.Join("..", "..", "migrations", "081_growth_referral_attribution.sql"))
	if err != nil { return fmt.Errorf("read 081_growth_referral_attribution.sql: %w", err) }
	if _, err = execMigrationScript(ctx, pool, referralMigration); err != nil { return fmt.Errorf("apply 081_growth_referral_attribution.sql: %w", err) }
	// Replay the current review migration after 041 so the test fixture's
	// persisted operator allowlists include the dedicated review grants.
	reviewMigration, err := os.ReadFile(filepath.Join("..", "..", "migrations", "097_order_reviews.sql"))
	if err != nil { return fmt.Errorf("read 097_order_reviews.sql: %w", err) }
	if _, err = execMigrationScript(ctx, pool, reviewMigration); err != nil {
		return fmt.Errorf("apply 097_order_reviews.sql: %w", err)
	}
	// Insert in the active test schema even when a public.phone_identities
	// row with the same ID exists. A SELECT through search_path can otherwise
	// find the public row while the grant FK points at the isolated schema.
	phone := fmt.Sprintf("+1%014d", time.Now().UnixNano()%100000000000000)
	if _, err := pool.Exec(ctx, "INSERT INTO phone_identities(id,phone_e164) VALUES($1,$2) ON CONFLICT(id) DO NOTHING", actor.SubjectID, phone); err != nil {
		return fmt.Errorf("seed operator identity: %w", err)
	}
	membershipID := "test-operator-membership-" + actor.SubjectID + "-" + actor.TenantID
	if _, err := pool.Exec(ctx, `
		INSERT INTO identity_memberships(id,identity_id,tenant_id,role)
		VALUES($1,$2,$3,'operator')
		ON CONFLICT(identity_id,tenant_id,role) DO NOTHING
	`, membershipID, actor.SubjectID, actor.TenantID); err != nil {
		return fmt.Errorf("seed operator membership: %w", err)
	}
	for _, action := range actions {
		if !validOperatorGrantAction(action) {
			return fmt.Errorf("invalid test operator action %q", action)
		}
		grantID, err := newID()
		if err != nil {
			return err
		}
		var insertedID string
		err = pool.QueryRow(ctx, `
			INSERT INTO operator_action_grants
				(id,identity_id,tenant_id,action,granted_by_kind,grant_reason)
			VALUES($1,$2,$3,$4,'system_bootstrap','Explicit integration-test fixture grant')
			ON CONFLICT DO NOTHING
			RETURNING id
		`, grantID, actor.SubjectID, actor.TenantID, string(action)).Scan(&insertedID)
		if err != nil && err != pgx.ErrNoRows {
			return fmt.Errorf("seed %s grant: %w", action, err)
		}
		if insertedID == "" {
			continue
		}
		if _, err = pool.Exec(ctx, `
			INSERT INTO operator_permission_events
				(grant_id,tenant_id,identity_id,action,event_type,actor_kind,reason,after_state)
			VALUES($1,$2,$3,$4,'granted','system_bootstrap',
				'Explicit integration-test fixture grant','{"active":true}'::jsonb)
		`, insertedID, actor.TenantID, actor.SubjectID, string(action)); err != nil {
			return fmt.Errorf("seed %s grant audit: %w", action, err)
		}
	}
	return nil
}
