package marketplace

import (
	"context"
	"crypto/sha256"
	"errors"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/jackc/pgx/v5"
)

var ErrDeviceProofContext = errors.New("device proof context is no longer active")

// ConsumeDeviceProof is the standalone DeviceProofUseStore adapter. Protected
// mutations should call ConsumeDeviceProofTx with their own transaction so
// proof consumption and the protected write commit or roll back together.
func (s *Store) ConsumeDeviceProof(ctx context.Context, challenge DeviceProofChallenge, verified DeviceProofVerification) error {
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil { return err }
	defer tx.Rollback(ctx)
	if err = s.ConsumeDeviceProofTx(ctx, tx, challenge, verified); err != nil { return err }
	return tx.Commit(ctx)
}

// ConsumeDeviceProofTx binds a one-use nonce to the exact active identity,
// session, device and action. Raw assertions and nonces are never persisted.
func (s *Store) ConsumeDeviceProofTx(ctx context.Context, tx pgx.Tx, challenge DeviceProofChallenge, verified DeviceProofVerification) error {
	if tx == nil || len(challenge.Nonce) == 0 || len(challenge.Nonce) > 200 ||
		challenge.IdentityID == "" || len(challenge.IdentityID) > 200 ||
		challenge.SessionID == "" || len(challenge.SessionID) > 200 ||
		challenge.DeviceID == "" || len(challenge.DeviceID) > 200 ||
		challenge.Action == "" || len(challenge.Action) > 120 ||
		challenge.PolicyVersion == "" || len(challenge.PolicyVersion) > 80 ||
		challenge.ProviderID == "" || len(challenge.ProviderID) > 80 ||
		challenge.ProofType == "" || len(challenge.ProofType) > 80 ||
		(challenge.Purpose != DeviceProofPurposeTrust && challenge.Purpose != DeviceProofPurposeStepUp) ||
		verified.Nonce != challenge.Nonce || verified.IdentityID != challenge.IdentityID ||
		verified.SessionID != challenge.SessionID || verified.DeviceID != challenge.DeviceID ||
		verified.Action != challenge.Action || verified.PolicyVersion != challenge.PolicyVersion ||
		verified.Purpose != challenge.Purpose || verified.ProviderID != challenge.ProviderID ||
		verified.ProofType != challenge.ProofType || !verified.Verified ||
		verified.EvidenceRef == "" || len(verified.EvidenceRef) > 200 {
		return ErrDeviceProofRejected
	}
	now := time.Now().UTC()
	if verified.VerifiedAt.IsZero() || !verified.ExpiresAt.After(now) ||
		verified.ExpiresAt.After(challenge.ExpiresAt) || verified.VerifiedAt.After(now) ||
		!challenge.ExpiresAt.After(now) || !verified.ExpiresAt.After(verified.VerifiedAt) {
		return ErrDeviceProofRejected
	}
	var active bool
	err := tx.QueryRow(ctx, `
		SELECT true FROM auth_devices d
		JOIN auth_sessions s ON s.device_id=d.id AND s.phone_identity_id=d.identity_id
		WHERE d.id=$1 AND d.identity_id=$2 AND d.revoked_at IS NULL
		  AND s.id=$3 AND s.revoked_at IS NULL AND s.refresh_expires_at>now()
		FOR UPDATE OF d,s
	`, challenge.DeviceID, challenge.IdentityID, challenge.SessionID).Scan(&active)
	if errors.Is(err, pgx.ErrNoRows) { return ErrDeviceProofContext }
	if err != nil { return err }
	if !active { return ErrDeviceProofContext }
	nonceHash := sha256.Sum256([]byte(challenge.Nonce))
	_, err = tx.Exec(ctx, `
		INSERT INTO auth_device_proof_uses
		(nonce_sha256,identity_id,session_id,device_id,purpose,action,policy_version,provider_id,proof_type,verified_at,expires_at,evidence_ref)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)
	`, nonceHash[:], challenge.IdentityID, challenge.SessionID, challenge.DeviceID,
		string(challenge.Purpose), challenge.Action, challenge.PolicyVersion,
		verified.ProviderID, verified.ProofType, verified.VerifiedAt, verified.ExpiresAt, verified.EvidenceRef)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" { return ErrDeviceProofReplay }
		return err
	}
	if challenge.Purpose == DeviceProofPurposeTrust {
		tag, trustErr := tx.Exec(ctx, `
			INSERT INTO auth_device_trust(device_id,identity_id,provider_id,proof_type,policy_version,evidence_ref,verified_at,expires_at)
			VALUES($1,$2,$3,$4,$5,$6,$7,$8)
			ON CONFLICT(device_id) DO UPDATE SET provider_id=EXCLUDED.provider_id,
			  proof_type=EXCLUDED.proof_type,policy_version=EXCLUDED.policy_version,
			  evidence_ref=EXCLUDED.evidence_ref,verified_at=EXCLUDED.verified_at,
			  expires_at=EXCLUDED.expires_at,revoked_at=NULL
			WHERE auth_device_trust.identity_id=EXCLUDED.identity_id
		`, challenge.DeviceID, challenge.IdentityID, verified.ProviderID, verified.ProofType,
			verified.PolicyVersion, verified.EvidenceRef, verified.VerifiedAt, verified.ExpiresAt)
		if trustErr != nil { return trustErr }
		if tag.RowsAffected() != 1 { return ErrDeviceProofContext }
	}
	return nil
}
