package marketplace

import (
 "context"
 "errors"
 "os"
 "time"

 "github.com/jackc/pgx/v5"
 "github.com/jackc/pgx/v5/pgxpool"
)

// EvidenceDeletionWorker processes only explicitly expired, non-held evidence.
type EvidenceDeletionWorker struct {
 DB *pgxpool.Pool
 Storage PrivateEvidenceStorage
 BatchSize int
 Lease time.Duration
 WorkerID string
 Now func() time.Time
}
type evidenceDeletionClaim struct { id,tenant,report,token string; attempt int }

func (w *EvidenceDeletionWorker) workerNow() time.Time {
	if w.Now != nil {
		return w.Now().UTC()
	}
	return time.Now().UTC()
}

func (w *EvidenceDeletionWorker) valid() error {
 if w==nil||w.DB==nil||w.Storage==nil||w.WorkerID=="" { return errors.New("evidence deletion worker is not configured") }
 if w.BatchSize<1||w.BatchSize>500||w.Lease<time.Second||w.Lease>15*time.Minute { return errors.New("evidence deletion worker bounds are invalid") }
 return nil
}

// RunOnce persists claims/audit before object-store I/O. Claim tokens fence stale
// workers; storage deletion is idempotent and an absent object is successful.
func (w *EvidenceDeletionWorker) RunOnce(ctx context.Context)(int,error) {
 if err:=w.valid();err!=nil{return 0,err}
 now := w.workerNow()
 tx,err:=w.DB.BeginTx(ctx,pgx.TxOptions{});if err!=nil{return 0,err};defer tx.Rollback(ctx)
 rows,err:=tx.Query(ctx,`SELECT id,tenant_id,report_id,deletion_attempts FROM incident_evidence
 WHERE legal_hold=false AND ((deletion_state='active' AND retention_expires_at IS NOT NULL AND retention_expires_at<=$1)
 OR (deletion_state='deletion_pending' AND (deletion_claimed_until IS NULL OR deletion_claimed_until<=$1)))
 ORDER BY retention_expires_at NULLS LAST,created_at,id LIMIT $2 FOR UPDATE SKIP LOCKED`,now,w.BatchSize)
 if err!=nil{return 0,err}
 claims:=make([]evidenceDeletionClaim,0,w.BatchSize)
 for rows.Next(){var c evidenceDeletionClaim;if err=rows.Scan(&c.id,&c.tenant,&c.report,&c.attempt);err!=nil{rows.Close();return 0,err}
  c.token,err=newID();if err!=nil{rows.Close();return 0,err};if c.attempt<2147483647{c.attempt++};claims=append(claims,c)}
 if err=rows.Err();err!=nil{rows.Close();return 0,err};rows.Close()
 for _,c:=range claims{
  _,err=tx.Exec(ctx,`UPDATE incident_evidence SET deletion_state='deletion_pending',deletion_attempts=LEAST(deletion_attempts+1,2147483647),deletion_claim_token=$2,deletion_claimed_until=$3 WHERE id=$1`,c.id,c.token,now.Add(w.Lease));if err!=nil{return 0,err}
  _,err=tx.Exec(ctx,`INSERT INTO incident_evidence_access_events(tenant_id,report_id,evidence_id,actor_identity_id,action,outcome,reason_category,attempt)
  VALUES($1,$2,$3,'system:evidence-retention','deletion_claimed','success','retention_expired',$4)`,c.tenant,c.report,c.id,c.attempt);if err!=nil{return 0,err}
 }
 if err=tx.Commit(ctx);err!=nil{return 0,err}
 done:=0
 for _,c:=range claims{
  if err=ctx.Err();err!=nil{return done,err}
  eligible, checkErr := w.confirmClaim(ctx, c)
  if checkErr != nil { return done, checkErr }
  if !eligible { done++; continue }
  deleteErr:=w.Storage.Delete(ctx,c.id)
  missing:=errors.Is(deleteErr,os.ErrNotExist)
  if deleteErr==nil||missing{
   finalTx,e:=w.DB.BeginTx(ctx,pgx.TxOptions{});if e!=nil{return done,e}
   tag,e:=finalTx.Exec(ctx,`UPDATE incident_evidence SET deletion_state='deleted',deleted_at=COALESCE(deleted_at,now()),
    deletion_claim_token=NULL,deletion_claimed_until=NULL,deletion_error_category=''
    WHERE id=$1 AND deletion_state='deletion_pending' AND deletion_claim_token=$2 AND legal_hold=false`,c.id,c.token)
   if e==nil&&tag.RowsAffected()!=1{e=errors.New("evidence deletion claim lost")}
   reason:="retention_expired";if missing{reason="missing_object"}
   if e==nil{_,e=finalTx.Exec(ctx,`INSERT INTO incident_evidence_access_events(tenant_id,report_id,evidence_id,actor_identity_id,action,outcome,reason_category,attempt)
    VALUES($1,$2,$3,'system:evidence-retention','deletion_succeeded','success',$4,$5)`,c.tenant,c.report,c.id,reason,c.attempt)}
   if e!=nil{_ = finalTx.Rollback(ctx);return done,e};if e=finalTx.Commit(ctx);e!=nil{return done,e}
  }else{
   failTx,e:=w.DB.BeginTx(ctx,pgx.TxOptions{});if e!=nil{return done,e}
   _,e=failTx.Exec(ctx,`UPDATE incident_evidence SET deletion_claim_token=NULL,deletion_claimed_until=NULL,deletion_error_category='storage_failure'
    WHERE id=$1 AND deletion_state='deletion_pending' AND deletion_claim_token=$2`,c.id,c.token)
   if e==nil{_,e=failTx.Exec(ctx,`INSERT INTO incident_evidence_access_events(tenant_id,report_id,evidence_id,actor_identity_id,action,outcome,reason_category,attempt)
    VALUES($1,$2,$3,'system:evidence-retention','deletion_failed','failure','deletion_retry',$4)`,c.tenant,c.report,c.id,c.attempt)}
   if e!=nil{_ = failTx.Rollback(ctx);return done,e};if e=failTx.Commit(ctx);e!=nil{return done,e}
  }
  done++
 }
 return done,nil
}

// confirmClaim re-checks the expiry, legal hold and claim lease under a row lock
// immediately before storage I/O. A stale or no-longer-eligible claim never deletes.
func (w *EvidenceDeletionWorker) confirmClaim(ctx context.Context, c evidenceDeletionClaim) (bool, error) {
	now := w.workerNow()
	tx, err := w.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)

	var expiry, leaseUntil *time.Time
	var legalHold bool
	err = tx.QueryRow(ctx, `
		SELECT retention_expires_at, legal_hold, deletion_claimed_until
		FROM incident_evidence
		WHERE id=$1 AND deletion_state='deletion_pending' AND deletion_claim_token=$2
		FOR UPDATE
	`, c.id, c.token).Scan(&expiry, &legalHold, &leaseUntil)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	eligible := !legalHold && expiry != nil && !expiry.After(now) && leaseUntil != nil && leaseUntil.After(now)
	if !eligible {
		if _, err = tx.Exec(ctx, `
			INSERT INTO incident_evidence_access_events
				(tenant_id,report_id,evidence_id,actor_identity_id,action,outcome,reason_category,attempt)
			VALUES($1,$2,$3,'system:evidence-retention','deletion_failed','failure','state_conflict',$4)
		`, c.tenant, c.report, c.id, c.attempt); err != nil {
			return false, err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return false, err
	}
	return eligible, nil
}

// ReconcileMissing finalizes only expired pending claims whose object is absent.
// It reissues idempotent Delete after Get reports absence so adapters such as the
// filesystem implementation can durably sync the absence before the tombstone.
func (w *EvidenceDeletionWorker) ReconcileMissing(ctx context.Context, limit int) (int, error) {
	if err := w.valid(); err != nil {
		return 0, err
	}
	if limit < 1 || limit > w.BatchSize {
		return 0, errors.New("invalid reconciliation limit")
	}

	type item struct {
		id, tenant, report, token string
		attempt                   int
	}
	rows, err := w.DB.Query(ctx, `
		SELECT id,tenant_id,report_id,deletion_attempts,COALESCE(deletion_claim_token,'')
		FROM incident_evidence
		WHERE deletion_state='deletion_pending' AND legal_hold=false
		  AND (deletion_claimed_until IS NULL OR deletion_claimed_until <= now())
		ORDER BY created_at,id
		LIMIT $1
	`, limit)
	if err != nil {
		return 0, err
	}
	items := make([]item, 0, limit)
	for rows.Next() {
		var v item
		if err = rows.Scan(&v.id, &v.tenant, &v.report, &v.attempt, &v.token); err != nil {
			rows.Close()
			return 0, err
		}
		items = append(items, v)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return 0, err
	}
	rows.Close()

	count := 0
	for _, v := range items {
		_, getErr := w.Storage.Get(ctx, v.id, 1)
		if getErr != nil && !errors.Is(getErr, os.ErrNotExist) {
			if err = w.recordReconciliationFailure(ctx, v); err != nil {
				return count, err
			}
			continue
		}
		if !errors.Is(getErr, os.ErrNotExist) {
			continue
		}

		deleteErr := w.Storage.Delete(ctx, v.id)
		if deleteErr != nil && !errors.Is(deleteErr, os.ErrNotExist) {
			if err = w.recordReconciliationFailure(ctx, v); err != nil {
				return count, err
			}
			continue
		}

		tx, beginErr := w.DB.BeginTx(ctx, pgx.TxOptions{})
		if beginErr != nil {
			return count, beginErr
		}
		tag, beginErr := tx.Exec(ctx, `
			UPDATE incident_evidence
			SET deletion_state='deleted', deleted_at=COALESCE(deleted_at,now()),
			    deletion_claim_token=NULL, deletion_claimed_until=NULL, deletion_error_category=''
			WHERE id=$1 AND tenant_id=$2 AND deletion_state='deletion_pending' AND legal_hold=false
			  AND COALESCE(deletion_claim_token,'') = $3
			  AND (deletion_claimed_until IS NULL OR deletion_claimed_until <= now())
		`, v.id, v.tenant, v.token)
		if beginErr == nil && tag.RowsAffected() == 1 {
			_, beginErr = tx.Exec(ctx, `
				INSERT INTO incident_evidence_access_events
					(tenant_id,report_id,evidence_id,actor_identity_id,action,outcome,reason_category,attempt)
				VALUES($1,$2,$3,'system:evidence-retention','deletion_reconciled','success','reconciliation',$4)
			`, v.tenant, v.report, v.id, v.attempt)
		}
		if beginErr != nil {
			_ = tx.Rollback(ctx)
			return count, beginErr
		}
		if beginErr = tx.Commit(ctx); beginErr != nil {
			return count, beginErr
		}
		if tag.RowsAffected() == 1 {
			count++
		}
	}
	return count, nil
}

func (w *EvidenceDeletionWorker) recordReconciliationFailure(ctx context.Context, v struct {
	id, tenant, report, token string
	attempt                   int
}) error {
	tx, err := w.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	_, err = tx.Exec(ctx, `
		INSERT INTO incident_evidence_access_events
			(tenant_id,report_id,evidence_id,actor_identity_id,action,outcome,reason_category,attempt)
		VALUES($1,$2,$3,'system:evidence-retention','deletion_reconciled','failure','storage_failure',$4)
	`, v.tenant, v.report, v.id, v.attempt)
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}


// ReconcileOrphans inventories storage objects with no matching permanent metadata.
// It records opaque fingerprints for maintainer investigation and never deletes them.
func (w *EvidenceDeletionWorker) ReconcileOrphans(ctx context.Context, limit int) (int, error) {
	if err := w.valid(); err != nil {
		return 0, err
	}
	if limit < 1 || limit > 10000 {
		return 0, errors.New("invalid orphan inventory limit")
	}
	inventory, ok := w.Storage.(PrivateEvidenceInventory)
	if !ok {
		return 0, errors.New("private evidence storage does not support inventory")
	}

	known := make(map[string]struct{})
	rows, err := w.DB.Query(ctx, "SELECT id FROM incident_evidence UNION SELECT id FROM trust_credential_evidence")
	if err != nil {
		return 0, err
	}
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return 0, err
		}
		fingerprint, fingerprintErr := evidenceStorageFingerprint(id)
		if fingerprintErr != nil {
			rows.Close()
			return 0, fingerprintErr
		}
		known[fingerprint] = struct{}{}
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return 0, err
	}
	rows.Close()

	// A storage Put may briefly precede its metadata insert. Link any previously
	// observed fingerprint once the corresponding permanent metadata becomes visible.
	pendingRows, err := w.DB.Query(ctx, "SELECT fingerprint FROM incident_evidence_orphans WHERE status='pending_review'")
	if err != nil {
		return 0, err
	}
	pending := make([]string, 0)
	for pendingRows.Next() {
		var fingerprint string
		if err = pendingRows.Scan(&fingerprint); err != nil {
			pendingRows.Close()
			return 0, err
		}
		pending = append(pending, fingerprint)
	}
	if err = pendingRows.Err(); err != nil {
		pendingRows.Close()
		return 0, err
	}
	pendingRows.Close()
	for _, fingerprint := range pending {
		if _, exists := known[fingerprint]; !exists {
			continue
		}
		tx, beginErr := w.DB.BeginTx(ctx, pgx.TxOptions{})
		if beginErr != nil {
			return 0, beginErr
		}
		tag, beginErr := tx.Exec(ctx, "UPDATE incident_evidence_orphans SET status='linked',linked_at=now() WHERE fingerprint=$1 AND status='pending_review'", fingerprint)
		if beginErr == nil && tag.RowsAffected() == 1 {
			_, beginErr = tx.Exec(ctx, `INSERT INTO incident_evidence_orphan_events(fingerprint,action,actor_identity_id,reason_category)
				VALUES($1,'orphan_linked','system:evidence-retention','orphan_inventory')`, fingerprint)
		}
		if beginErr != nil {
			_ = tx.Rollback(ctx)
			return 0, beginErr
		}
		if beginErr = tx.Commit(ctx); beginErr != nil {
			return 0, beginErr
		}
	}

	detected := 0
	after := ""
	for {
		fingerprints, next, listErr := inventory.ListObjectFingerprints(ctx, after, limit)
		if listErr != nil {
			return detected, listErr
		}
		for _, fingerprint := range fingerprints {
			if _, exists := known[fingerprint]; exists {
				continue
			}
			tx, beginErr := w.DB.BeginTx(ctx, pgx.TxOptions{})
			if beginErr != nil {
				return detected, beginErr
			}
			var status string
			lookupErr := tx.QueryRow(ctx, "SELECT status FROM incident_evidence_orphans WHERE fingerprint=$1 FOR UPDATE", fingerprint).Scan(&status)
			switch {
			case errors.Is(lookupErr, pgx.ErrNoRows):
				_, beginErr = tx.Exec(ctx, `INSERT INTO incident_evidence_orphans(fingerprint,status,first_seen_at,last_seen_at,observation_count)
					VALUES($1,'pending_review',now(),now(),1)`, fingerprint)
				if beginErr == nil {
					_, beginErr = tx.Exec(ctx, `INSERT INTO incident_evidence_orphan_events(fingerprint,action,actor_identity_id,reason_category)
						VALUES($1,'orphan_detected','system:evidence-retention','orphan_inventory')`, fingerprint)
				}
				if beginErr == nil {
					detected++
				}
			case lookupErr != nil:
				beginErr = lookupErr
			case status == "linked":
				_, beginErr = tx.Exec(ctx, `UPDATE incident_evidence_orphans SET status='pending_review',linked_at=NULL,last_seen_at=now(),observation_count=observation_count+1 WHERE fingerprint=$1`, fingerprint)
				if beginErr == nil {
					_, beginErr = tx.Exec(ctx, `INSERT INTO incident_evidence_orphan_events(fingerprint,action,actor_identity_id,reason_category)
						VALUES($1,'orphan_detected','system:evidence-retention','orphan_inventory')`, fingerprint)
				}
				if beginErr == nil {
					detected++
				}
			default:
				_, beginErr = tx.Exec(ctx, "UPDATE incident_evidence_orphans SET last_seen_at=now(),observation_count=observation_count+1 WHERE fingerprint=$1", fingerprint)
			}
			if beginErr != nil {
				_ = tx.Rollback(ctx)
				return detected, beginErr
			}
			if beginErr = tx.Commit(ctx); beginErr != nil {
				return detected, beginErr
			}
		}
		if next == "" {
			break
		}
		after = next
	}
	return detected, nil
}

type trustCredentialEvidenceClaim struct {
	id string
	tenant string
	token string
	attempt int
}

// RunTrustOnce applies the same explicitly configured retention policy and
// claim-fenced deletion protocol to private professional credential evidence.
func (w *EvidenceDeletionWorker) RunTrustOnce(ctx context.Context) (int, error) {
	if err := w.valid(); err != nil {
		return 0, err
	}
	now := w.workerNow()
	tx, err := w.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)

	rows, err := tx.Query(ctx, `
		SELECT id,tenant_id,deletion_attempts
		FROM trust_credential_evidence
		WHERE legal_hold=false AND (
			(deletion_state='active' AND retention_expires_at IS NOT NULL AND retention_expires_at<=$1)
			OR (deletion_state='pending' AND (deletion_claimed_until IS NULL OR deletion_claimed_until<=$1))
		)
		ORDER BY retention_expires_at NULLS LAST,created_at,id
		LIMIT $2 FOR UPDATE SKIP LOCKED
	`, now, w.BatchSize)
	if err != nil {
		return 0, err
	}
	claims := make([]trustCredentialEvidenceClaim, 0, w.BatchSize)
	for rows.Next() {
		var claim trustCredentialEvidenceClaim
		if err = rows.Scan(&claim.id, &claim.tenant, &claim.attempt); err != nil {
			rows.Close()
			return 0, err
		}
		claim.token, err = newID()
		if err != nil {
			rows.Close()
			return 0, err
		}
		if claim.attempt < 2147483647 {
			claim.attempt++
		}
		claims = append(claims, claim)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return 0, err
	}
	rows.Close()

	for _, claim := range claims {
		_, err = tx.Exec(ctx, `
			UPDATE trust_credential_evidence
			SET deletion_state='pending',
			    deletion_attempts=LEAST(deletion_attempts+1,2147483647),
			    deletion_claim_token=$2,deletion_claimed_until=$3,updated_at=$4
			WHERE id=$1
		`, claim.id, claim.token, now.Add(w.Lease), now)
		if err != nil {
			return 0, err
		}
		if err = insertSystemTrustEvidenceAccessEvent(ctx, tx, claim.id, claim.tenant,
			"deletion_claimed", "success", "retention_expired"); err != nil {
			return 0, err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return 0, err
	}

	done := 0
	for _, claim := range claims {
		if err = ctx.Err(); err != nil {
			return done, err
		}
		confirmTx, beginErr := w.DB.BeginTx(ctx, pgx.TxOptions{})
		if beginErr != nil {
			return done, beginErr
		}
		var expiry, leaseUntil *time.Time
		var legalHold bool
		beginErr = confirmTx.QueryRow(ctx, `
			SELECT retention_expires_at,legal_hold,deletion_claimed_until
			FROM trust_credential_evidence
			WHERE id=$1 AND tenant_id=$2 AND deletion_state='pending' AND deletion_claim_token=$3
			FOR UPDATE
		`, claim.id, claim.tenant, claim.token).Scan(&expiry, &legalHold, &leaseUntil)
			if errors.Is(beginErr, pgx.ErrNoRows) {
				_ = confirmTx.Rollback(ctx)
				done++
				continue
			}
		if beginErr != nil {
				_ = confirmTx.Rollback(ctx)
				return done, beginErr
			}
		eligible := !legalHold && expiry != nil && !expiry.After(w.workerNow()) &&
			leaseUntil != nil && leaseUntil.After(w.workerNow())
		if !eligible {
			if _, beginErr = confirmTx.Exec(ctx, `
				UPDATE trust_credential_evidence
				SET deletion_state='active',deletion_claim_token=NULL,
				    deletion_claimed_until=NULL,updated_at=now()
				WHERE id=$1 AND tenant_id=$2 AND deletion_state='pending' AND deletion_claim_token=$3
			`, claim.id, claim.tenant, claim.token); beginErr != nil {
				_ = confirmTx.Rollback(ctx)
				return done, beginErr
			}
			if beginErr = insertSystemTrustEvidenceAccessEvent(ctx, confirmTx, claim.id, claim.tenant,
				"deletion_failed", "failed", "state_conflict"); beginErr != nil {
				_ = confirmTx.Rollback(ctx)
				return done, beginErr
			}
			if beginErr = confirmTx.Commit(ctx); beginErr != nil {
				return done, beginErr
			}
			done++
			continue
		}
		if beginErr = confirmTx.Commit(ctx); beginErr != nil {
			return done, beginErr
		}

		deleteErr := w.Storage.Delete(ctx, claim.id)
		if deleteErr == nil || errors.Is(deleteErr, os.ErrNotExist) {
			finalTx, finalErr := w.DB.BeginTx(ctx, pgx.TxOptions{})
			if finalErr != nil {
				return done, finalErr
			}
			tag, finalErr := finalTx.Exec(ctx, `
				UPDATE trust_credential_evidence
				SET deletion_state='deleted',deleted_at=COALESCE(deleted_at,now()),
				    deletion_claim_token=NULL,deletion_claimed_until=NULL,
				    deletion_error_category='',updated_at=now()
				WHERE id=$1 AND tenant_id=$2 AND deletion_state='pending'
				  AND deletion_claim_token=$3 AND legal_hold=false
			`, claim.id, claim.tenant, claim.token)
			if finalErr == nil && tag.RowsAffected() != 1 {
				finalErr = errors.New("trust evidence deletion claim lost")
			}
			reason := "retention_expired"
			if errors.Is(deleteErr, os.ErrNotExist) {
				reason = "missing_object"
			}
			if finalErr == nil {
				finalErr = insertSystemTrustEvidenceAccessEvent(ctx, finalTx, claim.id, claim.tenant,
					"deleted", "success", reason)
			}
			if finalErr != nil {
				_ = finalTx.Rollback(ctx)
				return done, finalErr
			}
			if finalErr = finalTx.Commit(ctx); finalErr != nil {
				return done, finalErr
			}
		} else {
			failTx, failErr := w.DB.BeginTx(ctx, pgx.TxOptions{})
			if failErr != nil {
				return done, failErr
			}
			_, failErr = failTx.Exec(ctx, `
				UPDATE trust_credential_evidence
				SET deletion_state='active',deletion_claim_token=NULL,deletion_claimed_until=NULL,
				    deletion_error_category='storage_failure',updated_at=now()
				WHERE id=$1 AND tenant_id=$2 AND deletion_state='pending' AND deletion_claim_token=$3
			`, claim.id, claim.tenant, claim.token)
			if failErr == nil {
				failErr = insertSystemTrustEvidenceAccessEvent(ctx, failTx, claim.id, claim.tenant,
					"deletion_failed", "failed", "deletion_retry")
			}
			if failErr != nil {
				_ = failTx.Rollback(ctx)
				return done, failErr
			}
			if failErr = failTx.Commit(ctx); failErr != nil {
				return done, failErr
			}
		}
		done++
	}
	return done, nil
}

func insertSystemTrustEvidenceAccessEvent(ctx context.Context, tx pgx.Tx, evidenceID, tenantID, action, outcome, reason string) error {
	id, err := newID()
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO trust_credential_evidence_access_events (
			id,evidence_id,credential_id,tenant_id,actor_kind,actor_identity_id,
			action,outcome,reason,created_at
		) VALUES ($1,$2,NULL,$3,'system',NULL,$4,$5,$6,now())
	`, id, evidenceID, tenantID, action, outcome, reason)
	return err
}
