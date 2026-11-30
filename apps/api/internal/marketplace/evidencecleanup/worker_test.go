package evidencecleanup

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"
)

type fakeRepository struct {
	rows []Evidence
	deleted []string
	retried []string
	released []string
	claimErr error
	finalizeErr error
	retryErr error
}
func (f *fakeRepository) ClaimDue(context.Context, time.Time, time.Time, int, int) ([]Evidence, error) {
	return append([]Evidence(nil), f.rows...), f.claimErr
}
func (f *fakeRepository) MarkDeleted(_ context.Context, e Evidence, _ time.Time) error {
	if f.finalizeErr != nil { return f.finalizeErr }
	f.deleted = append(f.deleted, e.ID)
	return nil
}
func (f *fakeRepository) MarkRetry(_ context.Context, e Evidence, _ string, _ time.Time) error {
	if f.retryErr != nil { return f.retryErr }
	f.retried = append(f.retried, e.ID)
	return nil
}
func (f *fakeRepository) ReleaseClaim(_ context.Context, e Evidence) error {
	f.released = append(f.released, e.ID)
	return nil
}
type fakeStorage struct { err error; deleted []string }
func (f *fakeStorage) Delete(_ context.Context, id string) error {
	f.deleted = append(f.deleted, id)
	return f.err
}
func eligibleEvidence(now time.Time) Evidence {
	return Evidence{ID:"evidence-1", TenantID:"tenant-1", ReportID:"report-1",
		RetentionExpiresAt:now.Add(-time.Minute), State:"deletion_pending",
		LeaseToken:"lease-1", PolicyVersion:"policy-v1", PolicySourceRef:"approved://policy/1",
		PolicyApproved:true}
}
func testWorker(repo *fakeRepository, storage *fakeStorage, now time.Time) Worker {
	return Worker{Repository:repo, Storage:storage, Config:Config{BatchSize:10, MaxAttempts:5, LeaseDuration:time.Minute, Now:func()time.Time{return now}}}
}
func TestRunOnceDeletesOnlyClaimedApprovedExpiredEvidence(t *testing.T) {
	now:=time.Date(2026,11,30,10,0,0,0,time.UTC)
	repo:=&fakeRepository{rows:[]Evidence{eligibleEvidence(now)}}
	storage:=&fakeStorage{}
	got,err:=testWorker(repo,storage,now).RunOnce(context.Background())
	if err!=nil { t.Fatal(err) }
	if got.Claimed!=1 || got.Deleted!=1 || len(repo.deleted)!=1 || repo.deleted[0]!="evidence-1" { t.Fatalf("unexpected result: %#v %#v",got,repo) }
}
func TestRunOnceTreatsMissingObjectAsSuccessfulIdempotentDelete(t *testing.T) {
	now:=time.Date(2026,11,30,10,0,0,0,time.UTC)
	repo:=&fakeRepository{rows:[]Evidence{eligibleEvidence(now)}}
	storage:=&fakeStorage{err:os.ErrNotExist}
	got,err:=testWorker(repo,storage,now).RunOnce(context.Background())
	if err!=nil || got.Deleted!=1 || len(repo.deleted)!=1 { t.Fatalf("missing object should finalize tombstone: %#v %v",got,err) }
}
func TestRunOnceRetriesStorageFailureWithoutLosingTombstone(t *testing.T) {
	now:=time.Date(2026,11,30,10,0,0,0,time.UTC)
	repo:=&fakeRepository{rows:[]Evidence{eligibleEvidence(now)}}
	storage:=&fakeStorage{err:errors.New("private object store detail")}
	got,err:=testWorker(repo,storage,now).RunOnce(context.Background())
	if err!=nil || got.Retried!=1 || len(repo.retried)!=1 || len(repo.deleted)!=0 { t.Fatalf("unexpected retry result: %#v %v",got,err) }
}
func TestRunOnceReleasesClaimsWithoutExplicitApprovedPolicy(t *testing.T) {
	now:=time.Date(2026,11,30,10,0,0,0,time.UTC)
	row:=eligibleEvidence(now); row.PolicyApproved=false; row.PolicyVersion=""; row.PolicySourceRef=""
	repo:=&fakeRepository{rows:[]Evidence{row}}
	storage:=&fakeStorage{}
	got,err:=testWorker(repo,storage,now).RunOnce(context.Background())
	if err!=nil || got.Released!=1 || len(storage.deleted)!=0 { t.Fatalf("unapproved policy must fail closed: %#v %v",got,err) }
}
func TestRunOnceReleasesLegalHoldAndNotYetExpiredRows(t *testing.T) {
	now:=time.Date(2026,11,30,10,0,0,0,time.UTC)
	held:=eligibleEvidence(now); held.ID="held"; held.LegalHold=true
	future:=eligibleEvidence(now); future.ID="future"; future.RetentionExpiresAt=now.Add(time.Hour)
	repo:=&fakeRepository{rows:[]Evidence{held,future}}
	storage:=&fakeStorage{}
	got,err:=testWorker(repo,storage,now).RunOnce(context.Background())
	if err!=nil || got.Released!=2 || len(storage.deleted)!=0 { t.Fatalf("held/future evidence must not be deleted: %#v %v",got,err) }
}
func TestRunOnceLeavesLeaseForRetryWhenTombstoneCommitFails(t *testing.T) {
	now:=time.Date(2026,11,30,10,0,0,0,time.UTC)
	repo:=&fakeRepository{rows:[]Evidence{eligibleEvidence(now)},finalizeErr:errors.New("db unavailable")}
	storage:=&fakeStorage{}
	got,err:=testWorker(repo,storage,now).RunOnce(context.Background())
	if err==nil || got.Deleted!=0 || len(storage.deleted)!=1 { t.Fatalf("failed finalize must retain retry path: %#v %v",got,err) }
}

func TestRunOnceRejectsUnboundedRetryConfiguration(t *testing.T) {
	now:=time.Date(2026,11,30,10,0,0,0,time.UTC)
	repo:=&fakeRepository{}
	storage:=&fakeStorage{}
	worker:=testWorker(repo,storage,now)
	worker.Config.MaxAttempts=0
	if _,err:=worker.RunOnce(context.Background());err==nil{t.Fatal("zero retry limit accepted")}
	worker.Config.MaxAttempts=26
	if _,err:=worker.RunOnce(context.Background());err==nil{t.Fatal("unbounded retry limit accepted")}
}
