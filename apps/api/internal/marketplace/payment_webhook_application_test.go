package marketplace

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func paymentWebhookTestStore(t *testing.T) (*pgxpool.Pool, *Store, context.Context) {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not configured")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	t.Cleanup(cancel)
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	migration, err := os.ReadFile(filepath.Join("..", "..", "migrations", "011_payment_adapter_contract.sql"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = execMigrationScript(ctx, pool, migration); err != nil {
		t.Fatalf("payment migration: %v", err)
	}
	return pool, &Store{DB: pool}, ctx
}

func newPaymentWebhookTestOperation(t *testing.T, ctx context.Context, store *Store, key string) PaymentOperation {
	t.Helper()
	op, created, err := store.BeginPaymentOperation(ctx, "fake", "capture", key, 1250, "OMR")
	if err != nil || !created || op.Status != "pending" {
		t.Fatalf("begin payment operation: %#v created=%v err=%v", op, created, err)
	}
	return op
}

func signedPaymentWebhook(t *testing.T, provider *FakePaymentProvider, event PaymentWebhook) ([]byte, string) {
	t.Helper()
	payload, err := json.Marshal(event)
	if err != nil {
		t.Fatal(err)
	}
	return payload, provider.SignWebhook(payload)
}

func countPaymentWebhookEvents(t *testing.T, ctx context.Context, pool *pgxpool.Pool, operationID, eventType string) int {
	t.Helper()
	var count int
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM payment_operation_events
		WHERE operation_id=$1 AND event_type=$2
	`, operationID, eventType).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

func countPaymentWebhookReceipts(t *testing.T, ctx context.Context, pool *pgxpool.Pool, providerCode, eventID string) int {
	t.Helper()
	var count int
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM payment_webhook_receipts
		WHERE provider_code=$1 AND event_id=$2
	`, providerCode, eventID).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

func TestApplyPaymentWebhookAtomicPostgres(t *testing.T) {
	pool, store, ctx := paymentWebhookTestStore(t)
	provider := NewFakePaymentProvider(FakeProviderSuccess, []byte("webhook-secret-at-least-32-bytes-long"))

	op := newPaymentWebhookTestOperation(t, ctx, store, fmt.Sprintf("webhook-atomic-%d", time.Now().UnixNano()))
	event := PaymentWebhook{
		EventID: "evt-atomic-" + op.ID, OperationKey: op.IdempotencyKey,
		Status: "succeeded", ExternalReference: "provider-ref-" + op.ID,
	}
	payload, signature := signedPaymentWebhook(t, provider, event)
	applied, duplicate, err := store.ApplyPaymentWebhook(ctx, "fake", provider, payload, signature)
	if err != nil || duplicate || applied.Status != "succeeded" {
		t.Fatalf("apply verified webhook: %#v duplicate=%v err=%v", applied, duplicate, err)
	}
	if countPaymentWebhookReceipts(t, ctx, pool, "fake", event.EventID) != 1 ||
		countPaymentWebhookEvents(t, ctx, pool, op.ID, "provider_webhook") != 1 {
		t.Fatal("receipt, state transition and audit event must commit together exactly once")
	}

	replayed, duplicate, err := store.ApplyPaymentWebhook(ctx, "fake", provider, payload, signature)
	if err != nil || !duplicate || replayed.Status != "succeeded" {
		t.Fatalf("same event replay: %#v duplicate=%v err=%v", replayed, duplicate, err)
	}
	if countPaymentWebhookEvents(t, ctx, pool, op.ID, "provider_webhook") != 1 {
		t.Fatal("same event replay appended a second transition event")
	}

	changed := event
	changed.Status = "failed"
	changed.ExternalReference = ""
	changed.FailureCode = "late_failure"
	changedPayload, changedSignature := signedPaymentWebhook(t, provider, changed)
	if _, _, err = store.ApplyPaymentWebhook(ctx, "fake", provider, changedPayload, changedSignature); !errors.Is(err, ErrPaymentWebhookConflict) {
		t.Fatalf("same provider event ID with changed payload must conflict: %v", err)
	}
	var finalStatus string
	if err = pool.QueryRow(ctx, "SELECT status FROM payment_operations WHERE id=$1", op.ID).Scan(&finalStatus); err != nil {
		t.Fatal(err)
	}
	if finalStatus != "succeeded" {
		t.Fatalf("changed-payload replay altered terminal state: %s", finalStatus)
	}

	// A distinct late contradictory event is audited as ignored and cannot
	// regress a terminal payment operation.
	late := changed
	late.EventID = "evt-late-" + op.ID
	latePayload, lateSignature := signedPaymentWebhook(t, provider, late)
	ignored, duplicate, err := store.ApplyPaymentWebhook(ctx, "fake", provider, latePayload, lateSignature)
	if err != nil || duplicate || ignored.Status != "succeeded" {
		t.Fatalf("late contradictory webhook: %#v duplicate=%v err=%v", ignored, duplicate, err)
	}
	if countPaymentWebhookEvents(t, ctx, pool, op.ID, "webhook_ignored") != 1 ||
		countPaymentWebhookEvents(t, ctx, pool, op.ID, "provider_webhook") != 1 {
		t.Fatal("late webhook must append one ignored audit event and no contradictory transition")
	}

	// Invalid signatures are rejected before receipt insertion.
	pending := newPaymentWebhookTestOperation(t, ctx, store, fmt.Sprintf("webhook-invalid-signature-%d", time.Now().UnixNano()))
	invalidEvent := PaymentWebhook{
		EventID: "evt-invalid-" + pending.ID, OperationKey: pending.IdempotencyKey,
		Status: "succeeded", ExternalReference: "provider-ref-invalid",
	}
	invalidPayload, _ := signedPaymentWebhook(t, provider, invalidEvent)
	if _, _, err = store.ApplyPaymentWebhook(ctx, "fake", provider, invalidPayload, "00"); err == nil {
		t.Fatal("invalid signature must fail")
	}
	if countPaymentWebhookReceipts(t, ctx, pool, "fake", invalidEvent.EventID) != 0 {
		t.Fatal("invalid signature persisted a webhook receipt")
	}

	// Missing operations roll back the receipt inserted earlier in the same tx.
	missing := PaymentWebhook{
		EventID: "evt-missing-operation-" + fmt.Sprint(time.Now().UnixNano()),
		OperationKey: "not-created-" + fmt.Sprint(time.Now().UnixNano()),
		Status: "succeeded", ExternalReference: "provider-ref-missing",
	}
	missingPayload, missingSignature := signedPaymentWebhook(t, provider, missing)
	if _, _, err = store.ApplyPaymentWebhook(ctx, "fake", provider, missingPayload, missingSignature); !errors.Is(err, ErrPaymentOperationNotFound) {
		t.Fatalf("missing operation must fail: %v", err)
	}
	if countPaymentWebhookReceipts(t, ctx, pool, "fake", missing.EventID) != 0 {
		t.Fatal("missing operation left a receipt that could suppress retry")
	}

	// Complete a legacy receipt-only record instead of acknowledging it
	// as applied when the operation transition/audit event is still missing.
	legacyOp := newPaymentWebhookTestOperation(t, ctx, store, fmt.Sprintf("webhook-legacy-receipt-%d", time.Now().UnixNano()))
	legacyEvent := PaymentWebhook{
		EventID: "evt-legacy-receipt-" + legacyOp.ID, OperationKey: legacyOp.IdempotencyKey,
		Status: "succeeded", ExternalReference: "provider-ref-legacy-" + legacyOp.ID,
	}
	legacyPayload, legacySignature := signedPaymentWebhook(t, provider, legacyEvent)
	if duplicate, err := store.RecordPaymentWebhook(ctx, "fake", legacyEvent.EventID, legacyPayload); err != nil || duplicate {
		t.Fatalf("seed legacy receipt-only record: duplicate=%v err=%v", duplicate, err)
	}
	legacyApplied, duplicate, err := store.ApplyPaymentWebhook(ctx, "fake", provider, legacyPayload, legacySignature)
	if err != nil || duplicate || legacyApplied.Status != "succeeded" {
		t.Fatalf("atomic application must complete receipt-only record: %#v duplicate=%v err=%v", legacyApplied, duplicate, err)
	}
	if countPaymentWebhookEvents(t, ctx, pool, legacyOp.ID, "provider_webhook") != 1 {
		t.Fatal("legacy receipt-only record was not completed with exactly one audit event")
	}

	// A verified provider failure is a valid terminal outcome with a reason.
	failedOp := newPaymentWebhookTestOperation(t, ctx, store, fmt.Sprintf("webhook-failed-%d", time.Now().UnixNano()))
	failureEvent := PaymentWebhook{
		EventID: "evt-failed-" + failedOp.ID, OperationKey: failedOp.IdempotencyKey,
		Status: "failed", FailureCode: "provider_declined",
	}
	failurePayload, failureSignature := signedPaymentWebhook(t, provider, failureEvent)
	failed, duplicate, err := store.ApplyPaymentWebhook(ctx, "fake", provider, failurePayload, failureSignature)
	if err != nil || duplicate || failed.Status != "failed" || failed.FailureCode != "provider_declined" {
		t.Fatalf("verified failure webhook: %#v duplicate=%v err=%v", failed, duplicate, err)
	}

	// Failure codes are optional provider metadata; the terminal failure is
	// still applied and audited when a provider omits one.
	failedWithoutCodeOp := newPaymentWebhookTestOperation(t, ctx, store, fmt.Sprintf("webhook-failed-no-code-%d", time.Now().UnixNano()))
	failureWithoutCode := PaymentWebhook{
		EventID: "evt-failed-without-code-" + failedWithoutCodeOp.ID,
		OperationKey: failedWithoutCodeOp.IdempotencyKey,
		Status: "failed",
	}
	withoutCodePayload, withoutCodeSignature := signedPaymentWebhook(t, provider, failureWithoutCode)
	withoutCode, duplicate, err := store.ApplyPaymentWebhook(ctx, "fake", provider, withoutCodePayload, withoutCodeSignature)
	if err != nil || duplicate || withoutCode.Status != "failed" || withoutCode.FailureCode != "" {
		t.Fatalf("failed webhook without optional code: %#v duplicate=%v err=%v", withoutCode, duplicate, err)
	}

	// A verified webhook may resolve an explicitly unknown provider outcome.
	unknown := newPaymentWebhookTestOperation(t, ctx, store, fmt.Sprintf("webhook-unknown-%d", time.Now().UnixNano()))
	if _, err = store.RecordPaymentOutcome(ctx, unknown.ID, "unknown", "", "provider_timeout"); err != nil {
		t.Fatal(err)
	}
	unknownEvent := PaymentWebhook{
		EventID: "evt-resolve-unknown-" + unknown.ID, OperationKey: unknown.IdempotencyKey,
		Status: "succeeded", ExternalReference: "provider-ref-unknown-" + unknown.ID,
	}
	unknownPayload, unknownSignature := signedPaymentWebhook(t, provider, unknownEvent)
	resolved, duplicate, err := store.ApplyPaymentWebhook(ctx, "fake", provider, unknownPayload, unknownSignature)
	if err != nil || duplicate || resolved.Status != "succeeded" {
		t.Fatalf("verified webhook must resolve unknown outcome: %#v duplicate=%v err=%v", resolved, duplicate, err)
	}
}

func TestApplyPaymentWebhookRollbackOnAuditFailurePostgres(t *testing.T) {
	pool, store, ctx := paymentWebhookTestStore(t)
	provider := NewFakePaymentProvider(FakeProviderSuccess, []byte("webhook-secret-at-least-32-bytes-long"))
	op := newPaymentWebhookTestOperation(t, ctx, store, fmt.Sprintf("webhook-rollback-%d", time.Now().UnixNano()))
	event := PaymentWebhook{
		EventID: "evt-rollback-" + op.ID, OperationKey: op.IdempotencyKey,
		Status: "succeeded", ExternalReference: "provider-ref-rollback-" + op.ID,
	}
	payload, signature := signedPaymentWebhook(t, provider, event)
	eventHash := sha256.Sum256([]byte(event.EventID))
	prefix := "provider_event_id_sha256=" + hex.EncodeToString(eventHash[:])

	_, err := pool.Exec(ctx, fmt.Sprintf(`
		CREATE OR REPLACE FUNCTION payment_webhook_atomicity_test_fail_audit() RETURNS trigger
		LANGUAGE plpgsql AS $
		BEGIN
			IF NEW.event_type='provider_webhook' AND left(NEW.details, length('%s')) = '%s' THEN
				RAISE EXCEPTION 'injected payment webhook audit failure';
			END IF;
			RETURN NEW;
		END $;
	`, prefix, prefix))
	if err != nil {
		t.Fatalf("install scoped audit failure function: %v", err)
	}
	_, err = pool.Exec(ctx, `
		DROP TRIGGER IF EXISTS payment_webhook_atomicity_test_fail_audit ON payment_operation_events
	`)
	if err != nil {
		t.Fatalf("drop stale audit failure trigger: %v", err)
	}
	_, err = pool.Exec(ctx, `
		CREATE TRIGGER payment_webhook_atomicity_test_fail_audit
		BEFORE INSERT ON payment_operation_events
		FOR EACH ROW EXECUTE FUNCTION payment_webhook_atomicity_test_fail_audit()
	`)
	if err != nil {
		t.Fatalf("install scoped audit failure trigger: %v", err)
	}
	defer func() {
		_, _ = pool.Exec(context.Background(), `DROP TRIGGER IF EXISTS payment_webhook_atomicity_test_fail_audit ON payment_operation_events`)
		_, _ = pool.Exec(context.Background(), `DROP FUNCTION IF EXISTS payment_webhook_atomicity_test_fail_audit()`)
	}()

	if _, _, err = store.ApplyPaymentWebhook(ctx, "fake", provider, payload, signature); err == nil {
		t.Fatal("injected audit failure must abort webhook application")
	}
	var status string
	if err = pool.QueryRow(ctx, "SELECT status FROM payment_operations WHERE id=$1", op.ID).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != "pending" || countPaymentWebhookReceipts(t, ctx, pool, "fake", event.EventID) != 0 {
		t.Fatalf("audit failure left partial state: status=%s", status)
	}

	if _, err = pool.Exec(ctx, `DROP TRIGGER IF EXISTS payment_webhook_atomicity_test_fail_audit ON payment_operation_events`); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `DROP FUNCTION IF EXISTS payment_webhook_atomicity_test_fail_audit()`); err != nil {
		t.Fatal(err)
	}
	applied, duplicate, err := store.ApplyPaymentWebhook(ctx, "fake", provider, payload, signature)
	if err != nil || duplicate || applied.Status != "succeeded" {
		t.Fatalf("retry after transaction rollback must apply cleanly: %#v duplicate=%v err=%v", applied, duplicate, err)
	}
}

func TestApplyPaymentWebhookConcurrentRacesPostgres(t *testing.T) {
	pool, store, ctx := paymentWebhookTestStore(t)
	provider := NewFakePaymentProvider(FakeProviderSuccess, []byte("webhook-secret-at-least-32-bytes-long"))

	// Same event and same payload: exactly one application, one replay.
	op := newPaymentWebhookTestOperation(t, ctx, store, fmt.Sprintf("webhook-identical-race-%d", time.Now().UnixNano()))
	identical := PaymentWebhook{
		EventID: "evt-identical-race-" + op.ID, OperationKey: op.IdempotencyKey,
		Status: "succeeded", ExternalReference: "provider-ref-identical-" + op.ID,
	}
	payload, signature := signedPaymentWebhook(t, provider, identical)
	type result struct {
		operation PaymentOperation
		duplicate bool
		err error
	}
	runPair := func(payloads [][]byte, signatures []string) []result {
		t.Helper()
		start := make(chan struct{})
		results := make(chan result, len(payloads))
		var group sync.WaitGroup
		for i := range payloads {
			group.Add(1)
			go func(i int) {
				defer group.Done()
				<-start
				operation, duplicate, callErr := store.ApplyPaymentWebhook(ctx, "fake", provider, payloads[i], signatures[i])
				results <- result{operation: operation, duplicate: duplicate, err: callErr}
			}(i)
		}
		close(start)
		group.Wait()
		close(results)
		out := make([]result, 0, len(payloads))
		for item := range results {
			out = append(out, item)
		}
		return out
	}
	results := runPair([][]byte{payload, payload}, []string{signature, signature})
	duplicates, applied := 0, 0
	for _, item := range results {
		if item.err != nil {
			t.Fatalf("identical webhook race failed: %v", item.err)
		}
		if item.duplicate {
			duplicates++
		} else {
			applied++
		}
	}
	if duplicates != 1 || applied != 1 || countPaymentWebhookEvents(t, ctx, pool, op.ID, "provider_webhook") != 1 {
		t.Fatalf("identical webhook race: duplicate=%d applied=%d", duplicates, applied)
	}

	// Changed bytes under the same event ID: one winner and one conflict.
	conflictOp := newPaymentWebhookTestOperation(t, ctx, store, fmt.Sprintf("webhook-conflict-race-%d", time.Now().UnixNano()))
	successEvent := PaymentWebhook{
		EventID: "evt-conflict-race-" + conflictOp.ID, OperationKey: conflictOp.IdempotencyKey,
		Status: "succeeded", ExternalReference: "provider-ref-conflict-" + conflictOp.ID,
	}
	failureEvent := PaymentWebhook{
		EventID: successEvent.EventID, OperationKey: conflictOp.IdempotencyKey,
		Status: "failed", FailureCode: "late_failure",
	}
	successPayload, successSignature := signedPaymentWebhook(t, provider, successEvent)
	failurePayload, failureSignature := signedPaymentWebhook(t, provider, failureEvent)
	results = runPair([][]byte{successPayload, failurePayload}, []string{successSignature, failureSignature})
	successes, conflicts := 0, 0
	for _, item := range results {
		if item.err == nil {
			successes++
		} else if errors.Is(item.err, ErrPaymentWebhookConflict) {
			conflicts++
		} else {
			t.Fatalf("unexpected changed-payload race error: %v", item.err)
		}
	}
	if successes != 1 || conflicts != 1 || countPaymentWebhookReceipts(t, ctx, pool, "fake", successEvent.EventID) != 1 {
		t.Fatalf("changed-payload race: success=%d conflicts=%d", successes, conflicts)
	}
	if countPaymentWebhookEvents(t, ctx, pool, conflictOp.ID, "provider_webhook") != 1 {
		t.Fatal("changed-payload race must apply exactly one outcome")
	}

	// Distinct out-of-order events serialize on the operation row. One outcome
	// wins and the other is retained as ignored without a contradictory transition.
	orderOp := newPaymentWebhookTestOperation(t, ctx, store, fmt.Sprintf("webhook-order-race-%d", time.Now().UnixNano()))
	first := PaymentWebhook{
		EventID: "evt-order-success-" + orderOp.ID, OperationKey: orderOp.IdempotencyKey,
		Status: "succeeded", ExternalReference: "provider-ref-order-" + orderOp.ID,
	}
	second := PaymentWebhook{
		EventID: "evt-order-failure-" + orderOp.ID, OperationKey: orderOp.IdempotencyKey,
		Status: "failed", FailureCode: "late_failure",
	}
	firstPayload, firstSignature := signedPaymentWebhook(t, provider, first)
	secondPayload, secondSignature := signedPaymentWebhook(t, provider, second)
	results = runPair([][]byte{firstPayload, secondPayload}, []string{firstSignature, secondSignature})
	for _, item := range results {
		if item.err != nil || item.duplicate {
			t.Fatalf("distinct out-of-order webhook should be applied or ignored, not fail: %#v", item)
		}
	}
	if countPaymentWebhookEvents(t, ctx, pool, orderOp.ID, "provider_webhook") != 1 ||
		countPaymentWebhookEvents(t, ctx, pool, orderOp.ID, "webhook_ignored") != 1 {
		t.Fatal("out-of-order deliveries must create one transition and one ignored audit event")
	}
	var status string
	if err := pool.QueryRow(ctx, "SELECT status FROM payment_operations WHERE id=$1", orderOp.ID).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != "succeeded" && status != "failed" {
		t.Fatalf("out-of-order webhook race did not preserve a terminal outcome: %s", status)
	}
}
