package growth

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/marketplace"
)

type ReferralPostgresRepository struct {
	DB *pgxpool.Pool
}

func NewReferralPostgresRepository(db *pgxpool.Pool) (*ReferralPostgresRepository, error) {
	if db == nil {
		return nil, ErrPostgresRepositoryUnavailable
	}
	return &ReferralPostgresRepository{DB: db}, nil
}

func (r *ReferralPostgresRepository) CreateReferralToken(ctx context.Context, actor marketplace.Actor, expiresAt time.Time) (string, string, time.Time, error) {
	if r == nil || r.DB == nil {
		return "", "", time.Time{}, ErrPostgresRepositoryUnavailable
	}
	if actor.Role != marketplace.RoleCustomer || strings.TrimSpace(actor.SubjectID) == "" || strings.TrimSpace(actor.TenantID) == "" {
		return "", "", time.Time{}, marketplace.ErrForbidden
	}
	value, err := NewReferralToken(expiresAt, time.Now().UTC())
	if err != nil {
		return "", "", time.Time{}, err
	}
	id, err := newGrowthID()
	if err != nil {
		return "", "", time.Time{}, err
	}
	tx, err := r.DB.Begin(ctx)
	if err != nil {
		return "", "", time.Time{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var membershipID string
	err = tx.QueryRow(ctx, `
		SELECT id FROM identity_memberships
		WHERE identity_id=$1 AND tenant_id=$2 AND role='customer' AND status='active'
		FOR SHARE
	`, actor.SubjectID, actor.TenantID).Scan(&membershipID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", time.Time{}, marketplace.ErrForbidden
	}
	if err != nil {
		return "", "", time.Time{}, err
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO growth_referral_tokens
			(id, tenant_id, inviter_identity_id, token_hash, rule_version, expires_at)
		VALUES ($1,$2,$3,$4,$5,$6)
	`, id, actor.TenantID, actor.SubjectID, value.Hash[:], ReferralRuleVersion, value.ExpiresAt)
	if err != nil {
		return "", "", time.Time{}, err
	}
	auditID, err := newGrowthID()
	if err != nil {
		return "", "", time.Time{}, err
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO growth_referral_token_audit
			(id, tenant_id, token_id, actor_identity_id, action)
		VALUES ($1,$2,$3,$4,'created')
	`, auditID, actor.TenantID, id, actor.SubjectID)
	if err != nil {
		return "", "", time.Time{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return "", "", time.Time{}, err
	}
	return id, value.Token, value.ExpiresAt, nil
}

func (r *ReferralPostgresRepository) ValidateReferralToken(ctx context.Context, actor marketplace.Actor, token string) error {
	if r == nil || r.DB == nil {
		return ErrPostgresRepositoryUnavailable
	}
	if actor.Role != marketplace.RoleCustomer || strings.TrimSpace(actor.SubjectID) == "" || strings.TrimSpace(actor.TenantID) == "" {
		return marketplace.ErrForbidden
	}
	hash, err := HashReferralToken(token)
	if err != nil {
		return err
	}
	var inviterID string
	var expiresAt time.Time
	var disabledAt *time.Time
	err = r.DB.QueryRow(ctx, `
		SELECT inviter_identity_id, expires_at, disabled_at
		FROM growth_referral_tokens
		WHERE tenant_id=$1 AND token_hash=$2
	`, actor.TenantID, hash[:]).Scan(&inviterID, &expiresAt, &disabledAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrInvalidReferralToken
	}
	if err != nil {
		return err
	}
	if disabledAt != nil || !expiresAt.After(time.Now().UTC()) {
		return ErrInvalidReferralToken
	}
	return ValidateReferralActors(inviterID, actor.SubjectID)
}

func (r *ReferralPostgresRepository) DisableReferralToken(ctx context.Context, actor marketplace.Actor, tokenID string) error {
	if r == nil || r.DB == nil {
		return ErrPostgresRepositoryUnavailable
	}
	if actor.Role != marketplace.RoleCustomer || strings.TrimSpace(actor.SubjectID) == "" || strings.TrimSpace(actor.TenantID) == "" || strings.TrimSpace(tokenID) == "" {
		return marketplace.ErrForbidden
	}
	tx, err := r.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	tag, err := tx.Exec(ctx, `
		UPDATE growth_referral_tokens
		SET disabled_at=now(), disabled_by_identity_id=$3
		WHERE id=$1 AND tenant_id=$2 AND inviter_identity_id=$3 AND disabled_at IS NULL
	`, tokenID, actor.TenantID, actor.SubjectID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrInvalidReferralToken
	}
	auditID, err := newGrowthID()
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO growth_referral_token_audit
			(id, tenant_id, token_id, actor_identity_id, action)
		VALUES ($1,$2,$3,$4,'disabled')
	`, auditID, actor.TenantID, tokenID, actor.SubjectID)
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// AttributeFirstOrder is called by the Orders application boundary with its
// transaction. It writes only Growth-owned attribution/claim records; Orders
// owns first-order detection and never delegates order-table reads to Growth.
func (r *ReferralPostgresRepository) AttributeFirstOrder(ctx context.Context, tx pgx.Tx, actor marketplace.Actor, order marketplace.Order, token string) error {
	if r == nil || tx == nil {
		return ErrPostgresRepositoryUnavailable
	}
	if actor.Role != marketplace.RoleCustomer || strings.TrimSpace(actor.SubjectID) == "" ||
		strings.TrimSpace(actor.TenantID) == "" || order.ID == "" || order.CustomerID != actor.SubjectID {
		return marketplace.ErrForbidden
	}
	hash, err := HashReferralToken(token)
	if err != nil {
		return err
	}
	var tokenID, inviterID, ruleVersion string
	var expiresAt time.Time
	var disabledAt *time.Time
	err = tx.QueryRow(ctx, `
		SELECT id, inviter_identity_id, rule_version, expires_at, disabled_at
		FROM growth_referral_tokens
		WHERE tenant_id=$1 AND token_hash=$2
		FOR UPDATE
	`, actor.TenantID, hash[:]).Scan(&tokenID, &inviterID, &ruleVersion, &expiresAt, &disabledAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrInvalidReferralToken
	}
	if err != nil {
		return err
	}
	if disabledAt != nil || !expiresAt.After(time.Now().UTC()) || ruleVersion != ReferralRuleVersion {
		return ErrInvalidReferralToken
	}
	if err = ValidateReferralActors(inviterID, actor.SubjectID); err != nil {
		return err
	}
	attributionID, err := newGrowthID()
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO growth_referral_attributions
			(id, tenant_id, referral_token_id, order_id, inviter_identity_id, invitee_identity_id, rule_version)
		VALUES ($1,$2,$3,$4,$5,$6,$7)
	`, attributionID, actor.TenantID, tokenID, order.ID, inviterID, actor.SubjectID, ruleVersion)
	if err != nil {
		return err
	}
	claimID, err := newGrowthID()
	if err != nil {
		return err
	}
	claimDigest := sha256.Sum256([]byte(actor.TenantID + "\x00" + inviterID + "\x00" + actor.SubjectID + "\x00" + ruleVersion))
	_, err = tx.Exec(ctx, `
		INSERT INTO growth_referral_reward_claims (id, tenant_id, attribution_id, claim_key)
		VALUES ($1,$2,$3,$4)
	`, claimID, actor.TenantID, attributionID, fmt.Sprintf("%x", claimDigest[:]))
	return err
}
