package marketplace

import (
 "context"
 "errors"
 "fmt"
 "os"
 "sort"
 "sync"
 "testing"
 "time"

 "github.com/jackc/pgx/v5/pgxpool"
)

type deletionTestStorage struct{ mu sync.Mutex; objects map[string]bool; failIDs map[string]bool; calls map[string]int }
func(s *deletionTestStorage)Put(context.Context,string,[]byte)error{return nil}
func(s *deletionTestStorage)Get(_ context.Context,id string,_ int64)([]byte,error){s.mu.Lock();defer s.mu.Unlock();if !s.objects[id]{return nil,os.ErrNotExist};return []byte("ciphertext"),nil}
func(s *deletionTestStorage)Delete(_ context.Context,id string)error{s.mu.Lock();defer s.mu.Unlock();s.calls[id]++;if s.failIDs[id]{return errors.New("provider response contains secret and must not be persisted")};if !s.objects[id]{return os.ErrNotExist};delete(s.objects,id);return nil}
func(s *deletionTestStorage)ListObjectFingerprints(ctx context.Context,after string,limit int)([]string,string,error){
 if err:=ctx.Err();err!=nil{return nil,"",err};if limit<1||limit>1000{return nil,"",errors.New("invalid inventory limit")}
 s.mu.Lock();defer s.mu.Unlock();fingerprints:=make([]string,0,len(s.objects))
 for id:=range s.objects{fp,err:=evidenceStorageFingerprint(id);if err!=nil{return nil,"",err};if fp>after{fingerprints=append(fingerprints,fp)}}
 sort.Strings(fingerprints);if len(fingerprints)>limit{return fingerprints[:limit],fingerprints[limit-1],nil};return fingerprints,"",nil
}


func timePtr(value time.Time) *time.Time { return &value }

func TestEvidenceDeletionWorkerPostgresRetryHoldMissingAndConcurrency(t *testing.T){
 dsn:=os.Getenv("TEST_DATABASE_URL");if dsn==""{t.Skip("TEST_DATABASE_URL is not configured")}
 ctx,cancel:=context.WithTimeout(context.Background(),30*time.Second);defer cancel()
 admin,err:=pgxpool.New(ctx,dsn);if err!=nil{t.Fatal(err)};defer admin.Close()
 schema:=fmt.Sprintf("evidence_delete_%d",time.Now().UnixNano())
 if _,err=admin.Exec(ctx,"CREATE SCHEMA "+schema);err!=nil{t.Fatal(err)}
 defer func(){_,_=admin.Exec(context.Background(),"DROP SCHEMA "+schema+" CASCADE")}()
 cfg,err:=pgxpool.ParseConfig(dsn);if err!=nil{t.Fatal(err)};cfg.ConnConfig.RuntimeParams["search_path"]=schema
 db,err:=pgxpool.NewWithConfig(ctx,cfg);if err!=nil{t.Fatal(err)};defer db.Close()
 _,err=db.Exec(ctx,`CREATE TABLE incident_evidence(
 id text PRIMARY KEY,tenant_id text NOT NULL,report_id text NOT NULL,retention_expires_at timestamptz,
 legal_hold boolean NOT NULL,deletion_state text NOT NULL,deletion_attempts integer NOT NULL DEFAULT 0,created_at timestamptz NOT NULL DEFAULT now(),
 deletion_claim_token text,deletion_claimed_until timestamptz,deleted_at timestamptz,deletion_error_category text NOT NULL DEFAULT '')`)
 if err!=nil{t.Fatal(err)}
 _,err=db.Exec(ctx,`CREATE TABLE incident_evidence_access_events(
 id bigserial PRIMARY KEY,tenant_id text,report_id text,evidence_id text,actor_identity_id text,
 action text,outcome text,reason_category text,attempt integer NOT NULL DEFAULT 0,created_at timestamptz DEFAULT now())`);if err!=nil{t.Fatal(err)}
 _,err=db.Exec(ctx,`CREATE TABLE incident_evidence_orphans(
 fingerprint text PRIMARY KEY,status text NOT NULL,first_seen_at timestamptz NOT NULL,last_seen_at timestamptz NOT NULL,
 observation_count integer NOT NULL,linked_at timestamptz)`)
 if err!=nil{t.Fatal(err)}
 _,err=db.Exec(ctx,`CREATE TABLE incident_evidence_orphan_events(
 id bigserial PRIMARY KEY,fingerprint text NOT NULL,action text NOT NULL,actor_identity_id text NOT NULL,
 reason_category text NOT NULL,created_at timestamptz NOT NULL DEFAULT now())`)
 if err!=nil{t.Fatal(err)}
 _,err=db.Exec(ctx,`CREATE TABLE trust_credential_evidence(
 id text PRIMARY KEY,tenant_id text NOT NULL,retention_expires_at timestamptz,legal_hold boolean NOT NULL,
 deletion_state text NOT NULL,deletion_attempts integer NOT NULL DEFAULT 0,deletion_claim_token text,
 deletion_claimed_until timestamptz,deleted_at timestamptz,deletion_error_category text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now(),updated_at timestamptz NOT NULL DEFAULT now(),
 CHECK ((deletion_state='pending' AND deletion_claim_token IS NOT NULL AND deletion_claimed_until IS NOT NULL)
   OR (deletion_state<>'pending' AND deletion_claim_token IS NULL AND deletion_claimed_until IS NULL)),
 CHECK ((deletion_state='deleted')=(deleted_at IS NOT NULL)))`)
 if err!=nil{t.Fatal(err)}
 _,err=db.Exec(ctx,`CREATE TABLE trust_credential_evidence_access_events(
 id text PRIMARY KEY,evidence_id text NOT NULL,credential_id text,tenant_id text NOT NULL,
 actor_kind text NOT NULL,actor_identity_id text,action text NOT NULL,outcome text NOT NULL,
 reason text NOT NULL,created_at timestamptz NOT NULL DEFAULT now())`)
 if err!=nil{t.Fatal(err)}
 now:=time.Now().UTC()
 ids:=[]string{"11111111111111111111111111111111","22222222222222222222222222222222","33333333333333333333333333333333","44444444444444444444444444444444","66666666666666666666666666666666"}
 for i,id:=range ids{
  state:="active";expiry:=any(now.Add(-time.Hour));hold:=false
  if i==1{hold=true};if i==2{expiry=nil};if i==3{state="deletion_pending";expiry=now.Add(-time.Hour)}
  _,err=db.Exec(ctx,`INSERT INTO incident_evidence(id,tenant_id,report_id,retention_expires_at,legal_hold,deletion_state) VALUES($1,'tenant-a','report-a',$2,$3,$4)`,id,expiry,hold,state);if err!=nil{t.Fatal(err)}
  if i==4{_,err=db.Exec(ctx,`UPDATE incident_evidence SET deletion_state='deletion_pending',deletion_claim_token='crashed-worker',deletion_claimed_until=$2 WHERE id=$1`,id,now.Add(-time.Hour));if err!=nil{t.Fatal(err)}}
 }
 storage:=&deletionTestStorage{objects:map[string]bool{ids[0]:true,ids[1]:true,ids[3]:true},failIDs:map[string]bool{ids[0]:true},calls:map[string]int{}}
 w:=&EvidenceDeletionWorker{DB:db,Storage:storage,BatchSize:10,Lease:time.Minute,WorkerID:"worker-a",Now:func()time.Time{return now}}
 n,err:=w.RunOnce(ctx);if err!=nil{t.Fatal(err)};if n!=3{t.Fatalf("first pass processed=%d, want 3 eligible non-held records",n)}
 var state string;var attempts int
 if err=db.QueryRow(ctx,"SELECT deletion_state,deletion_attempts FROM incident_evidence WHERE id=$1",ids[0]).Scan(&state,&attempts);err!=nil{t.Fatal(err)}
 if state!="deletion_pending"||attempts!=1{t.Fatalf("failed deletion state=%s attempts=%d",state,attempts)}
 var leaked int
 if err=db.QueryRow(ctx,"SELECT count(*) FROM incident_evidence_access_events WHERE reason_category LIKE '%secret%'").Scan(&leaked);err!=nil{t.Fatal(err)}
 if leaked!=0{t.Fatal("provider error details leaked into audit")}
 storage.mu.Lock();delete(storage.failIDs,ids[0]);storage.mu.Unlock()
 n,err=w.RunOnce(ctx);if err!=nil{t.Fatal(err)};if n!=1{t.Fatalf("retry pass processed=%d, want 1",n)}
 if err=db.QueryRow(ctx,"SELECT deletion_state FROM incident_evidence WHERE id=$1",ids[0]).Scan(&state);err!=nil{t.Fatal(err)}
 if state!="deleted"{t.Fatalf("retried deletion state=%s",state)}
 var attemptsInAudit int
 if err=db.QueryRow(ctx,"SELECT max(attempt) FROM incident_evidence_access_events WHERE evidence_id=$1",ids[0]).Scan(&attemptsInAudit);err!=nil{t.Fatal(err)}
 if attemptsInAudit!=2{t.Fatalf("retry audit attempt=%d, want 2",attemptsInAudit)}
 if err=db.QueryRow(ctx,"SELECT deletion_state FROM incident_evidence WHERE id=$1",ids[1]).Scan(&state);err!=nil{t.Fatal(err)}
 if state!="active"{t.Fatalf("legal hold must preserve object, state=%s",state)}
 if err=db.QueryRow(ctx,"SELECT deletion_state FROM incident_evidence WHERE id=$1",ids[2]).Scan(&state);err!=nil{t.Fatal(err)}
 if state!="active"{t.Fatalf("missing expiry must remain active, state=%s",state)}
 var audit int
 if err=db.QueryRow(ctx,"SELECT count(*) FROM incident_evidence_access_events WHERE action='deletion_failed' AND outcome='failure'").Scan(&audit);err!=nil{t.Fatal(err)}
 if audit!=1{t.Fatalf("failure audit count=%d, want 1",audit)}
 if err=db.QueryRow(ctx,"SELECT count(*) FROM incident_evidence_access_events WHERE action='deletion_succeeded' AND outcome='success'").Scan(&audit);err!=nil{t.Fatal(err)}
 if audit!=3{t.Fatalf("success audit count=%d, want 3 (including already absent object and retry)",audit)}

 // Trust credential evidence uses the same explicit retention setting, claim
 // fencing, legal-hold behavior, and opaque audit outcomes.
 trustIDs:=[]string{
  "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
  "cccccccccccccccccccccccccccccccc",
  "dddddddddddddddddddddddddddddddd",
  "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee",
  "ffffffffffffffffffffffffffffffff",
 }
 trustRows:=[]struct{id string; expiry any; hold bool; state string; lease *time.Time}{
  {trustIDs[0],now.Add(-time.Hour),false,"active",nil},
  {trustIDs[1],now.Add(-time.Hour),true,"active",nil},
  {trustIDs[2],nil,false,"active",nil},
  {trustIDs[3],now.Add(-time.Hour),false,"pending",timePtr(now.Add(-time.Hour))},
  {trustIDs[4],now.Add(-time.Hour),false,"active",nil},
 }
 for _,row:=range trustRows{
  var token any
  if row.state=="pending"{token="stale-trust-claim"}
  _,err=db.Exec(ctx,`INSERT INTO trust_credential_evidence(id,tenant_id,retention_expires_at,legal_hold,deletion_state,deletion_claim_token,deletion_claimed_until)
   VALUES($1,'tenant-a',$2,$3,$4,$5,$6)`,row.id,row.expiry,row.hold,row.state,token,row.lease)
  if err!=nil{t.Fatal(err)}
 }
 storage.mu.Lock()
 storage.objects[trustIDs[0]]=true
 storage.objects[trustIDs[1]]=true
 storage.objects[trustIDs[2]]=true
 storage.objects[trustIDs[4]]=true
 storage.failIDs[trustIDs[4]]=true
 storage.mu.Unlock()
 trustProcessed,err:=w.RunTrustOnce(ctx);if err!=nil{t.Fatal(err)}
 if trustProcessed!=3{t.Fatalf("trust evidence first pass processed=%d, want 3",trustProcessed)}
 for _,id:=range []string{trustIDs[0],trustIDs[3]}{
  if err=db.QueryRow(ctx,"SELECT deletion_state FROM trust_credential_evidence WHERE id=$1",id).Scan(&state);err!=nil{t.Fatal(err)}
  if state!="deleted"{t.Fatalf("trust evidence %s state=%s, want deleted",id,state)}
 }
 if err=db.QueryRow(ctx,"SELECT deletion_state FROM trust_credential_evidence WHERE id=$1",trustIDs[4]).Scan(&state);err!=nil{t.Fatal(err)}
 if state!="active"{t.Fatalf("retryable trust evidence state=%s, want active",state)}
 if err=db.QueryRow(ctx,"SELECT deletion_state FROM trust_credential_evidence WHERE id=$1",trustIDs[1]).Scan(&state);err!=nil{t.Fatal(err)}
 if state!="active"{t.Fatalf("trust legal hold state=%s, want active",state)}
 if err=db.QueryRow(ctx,"SELECT deletion_state FROM trust_credential_evidence WHERE id=$1",trustIDs[2]).Scan(&state);err!=nil{t.Fatal(err)}
 if state!="active"{t.Fatalf("trust evidence without explicit retention state=%s, want active",state)}
 storage.mu.Lock();delete(storage.failIDs,trustIDs[4]);storage.mu.Unlock()
 trustProcessed,err=w.RunTrustOnce(ctx);if err!=nil{t.Fatal(err)}
 if trustProcessed!=1{t.Fatalf("trust evidence retry processed=%d, want 1",trustProcessed)}
 if err=db.QueryRow(ctx,"SELECT deletion_state FROM trust_credential_evidence WHERE id=$1",trustIDs[4]).Scan(&state);err!=nil{t.Fatal(err)}
 if state!="deleted"{t.Fatalf("retried trust evidence state=%s, want deleted",state)}
 if err=db.QueryRow(ctx,"SELECT count(*) FROM trust_credential_evidence_access_events WHERE evidence_id=$1 AND action='deletion_claimed'",trustIDs[4]).Scan(&audit);err!=nil{t.Fatal(err)}
 if audit!=2{t.Fatalf("trust deletion claim audit count=%d, want 2",audit)}
 if err=db.QueryRow(ctx,"SELECT count(*) FROM trust_credential_evidence_access_events WHERE evidence_id=$1 AND action='deletion_failed'",trustIDs[4]).Scan(&audit);err!=nil{t.Fatal(err)}
 if audit!=1{t.Fatalf("trust deletion failure audit count=%d, want 1",audit)}
 // Two independent workers race on one pending row; SKIP LOCKED/claim tokens
 // ensure only one storage deletion is needed for the same lease window.
 _,err=db.Exec(ctx,`INSERT INTO incident_evidence(id,tenant_id,report_id,retention_expires_at,legal_hold,deletion_state) VALUES($1,'tenant-a','report-a',$2,false,'active')`, "55555555555555555555555555555555",now.Add(-time.Hour));if err!=nil{t.Fatal(err)}
 storage.mu.Lock();storage.objects["55555555555555555555555555555555"]=true;storage.mu.Unlock()
 w2:=*w;w2.WorkerID="worker-b"
 var wg sync.WaitGroup;wg.Add(2);errs:=make(chan error,2)
 go func(){defer wg.Done();_,e:=w.RunOnce(ctx);errs<-e}()
 go func(){defer wg.Done();_,e:=w2.RunOnce(ctx);errs<-e}()
 wg.Wait();close(errs);for e:=range errs{if e!=nil{t.Fatal(e)}}
 if err=db.QueryRow(ctx,"SELECT deletion_state FROM incident_evidence WHERE id=$1","55555555555555555555555555555555").Scan(&state);err!=nil{t.Fatal(err)}
 if state!="deleted"{t.Fatalf("concurrent deletion state=%s",state)}
 if storage.calls["55555555555555555555555555555555"]!=1{t.Fatalf("concurrent storage delete calls=%d, want 1",storage.calls["55555555555555555555555555555555"])}
 // Reconciliation handles an absent object left pending behind a live claim lease.
 reconcileID:="77777777777777777777777777777777"
 _,err=db.Exec(ctx,`INSERT INTO incident_evidence(id,tenant_id,report_id,retention_expires_at,legal_hold,deletion_state,deletion_claim_token,deletion_claimed_until) VALUES($1,'tenant-a','report-a',$2,false,'deletion_pending','stale-claim',$3)`,reconcileID,now.Add(-time.Hour),now.Add(-time.Hour));if err!=nil{t.Fatal(err)}
 reconciled,err:=w.ReconcileMissing(ctx,1);if err!=nil{t.Fatal(err)};if reconciled!=1{t.Fatalf("reconciled=%d, want 1",reconciled)}
 if err=db.QueryRow(ctx,"SELECT deletion_state FROM incident_evidence WHERE id=$1",reconcileID).Scan(&state);err!=nil{t.Fatal(err)}
 if state!="deleted"{t.Fatalf("reconciled missing object state=%s",state)}
 if err=db.QueryRow(ctx,"SELECT count(*) FROM incident_evidence_access_events WHERE evidence_id=$1 AND action='deletion_reconciled'",reconcileID).Scan(&audit);err!=nil{t.Fatal(err)}
 if audit!=1{t.Fatalf("reconciliation audit count=%d, want 1",audit)}
	liveLeaseID := "88888888888888888888888888888888"
	_, err = db.Exec(ctx, `INSERT INTO incident_evidence(id,tenant_id,report_id,retention_expires_at,legal_hold,deletion_state,deletion_claim_token,deletion_claimed_until) VALUES($1,'tenant-a','report-a',$2,false,'deletion_pending','live-claim',$3)`, liveLeaseID, now.Add(-time.Hour), now.Add(time.Hour))
	if err != nil { t.Fatal(err) }
	if reconciled, err = w.ReconcileMissing(ctx, 10); err != nil { t.Fatal(err) } else if reconciled != 0 { t.Fatalf("live claim lease must not be reconciled, got %d", reconciled) }
	if err = db.QueryRow(ctx, "SELECT deletion_state FROM incident_evidence WHERE id=$1", liveLeaseID).Scan(&state); err != nil { t.Fatal(err) }
	if state != "deletion_pending" { t.Fatalf("live-lease row state=%s, want deletion_pending", state) }

	// A claim whose lease expires between claim and the pre-delete row-lock check
	// must not touch storage; the next worker can safely reclaim it.
	leaseID := "99999999999999999999999999999999"
	_, err = db.Exec(ctx, `INSERT INTO incident_evidence(id,tenant_id,report_id,retention_expires_at,legal_hold,deletion_state) VALUES($1,'tenant-a','report-a',$2,false,'active')`, leaseID, now.Add(-time.Hour))
	if err != nil { t.Fatal(err) }
	storage.mu.Lock(); storage.objects[leaseID] = true; storage.mu.Unlock()
	clockCalls := 0
	w3 := *w
	w3.WorkerID = "worker-expired-lease"
	w3.Lease = time.Second
	w3.Now = func() time.Time { clockCalls++; if clockCalls == 1 { return now }; return now.Add(2*time.Second) }
	if _, err = w3.RunOnce(ctx); err != nil { t.Fatal(err) }
	if storage.calls[leaseID] != 0 { t.Fatalf("expired claim must not call storage delete, calls=%d", storage.calls[leaseID]) }
	if err = db.QueryRow(ctx, "SELECT deletion_state FROM incident_evidence WHERE id=$1", leaseID).Scan(&state); err != nil { t.Fatal(err) }
	if state != "deletion_pending" { t.Fatalf("expired-lease state=%s, want pending for retry", state) }

	orphanID := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	storage.mu.Lock(); storage.objects[orphanID] = true; storage.mu.Unlock()
	detected, err := w.ReconcileOrphans(ctx, 2)
	if err != nil { t.Fatal(err) }
	if detected != 1 { t.Fatalf("orphan detections=%d, want 1", detected) }
	fingerprint, err := evidenceStorageFingerprint(orphanID)
	if err != nil { t.Fatal(err) }
	var orphanStatus string
	var observations int
	if err = db.QueryRow(ctx, "SELECT status,observation_count FROM incident_evidence_orphans WHERE fingerprint=$1", fingerprint).Scan(&orphanStatus,&observations); err != nil { t.Fatal(err) }
	if orphanStatus != "pending_review" || observations != 1 { t.Fatalf("orphan state=%s observations=%d", orphanStatus, observations) }
	if detected, err = w.ReconcileOrphans(ctx, 2); err != nil { t.Fatal(err) } else if detected != 0 { t.Fatalf("repeat orphan scan detections=%d, want 0", detected) }
	if err = db.QueryRow(ctx, "SELECT observation_count FROM incident_evidence_orphans WHERE fingerprint=$1", fingerprint).Scan(&observations); err != nil { t.Fatal(err) }
	if observations != 2 { t.Fatalf("orphan observations=%d, want 2", observations) }
	if err = db.QueryRow(ctx, "SELECT count(*) FROM incident_evidence_orphan_events WHERE fingerprint=$1", fingerprint).Scan(&audit); err != nil { t.Fatal(err) }
	if audit != 1 { t.Fatalf("orphan detection audit count=%d, want 1", audit) }

	// If metadata appears after a scan (e.g. upload completed after storage Put),
	// the next inventory pass links the fingerprint instead of leaving a false orphan.
	_, err = db.Exec(ctx, `INSERT INTO incident_evidence(id,tenant_id,report_id,retention_expires_at,legal_hold,deletion_state) VALUES($1,'tenant-a','report-a',NULL,false,'active')`, orphanID)
	if err != nil { t.Fatal(err) }
	if _, err = w.ReconcileOrphans(ctx, 2); err != nil { t.Fatal(err) }
	if err = db.QueryRow(ctx, "SELECT status FROM incident_evidence_orphans WHERE fingerprint=$1", fingerprint).Scan(&orphanStatus); err != nil { t.Fatal(err) }
	if orphanStatus != "linked" { t.Fatalf("linked orphan status=%s", orphanStatus) }
	if err = db.QueryRow(ctx, "SELECT count(*) FROM incident_evidence_orphan_events WHERE fingerprint=$1 AND action='orphan_linked'", fingerprint).Scan(&audit); err != nil { t.Fatal(err) }
	if audit != 1 { t.Fatalf("orphan link audit count=%d, want 1", audit) }
}
