package professionaloffline

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func testCommand(t *testing.T, sequence uint64, kind CommandKind) Command {
	t.Helper()
	key, err := NewIdempotencyKey()
	if err != nil { t.Fatal(err) }
	command := Command{
		IdempotencyKey: key, OrderID: "order-1", AssignmentID: "assignment-1",
		OfferID: "offer-1", Kind: kind, CreatedAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		Sequence: sequence,
	}
	switch kind {
	case CommandChecklist:
		checked := true
		command.ChecklistItem, command.Checked = "arrival_check", &checked
	case CommandNote:
		command.Note = "Arrived and started the approved checklist"
	case CommandStatusIntent:
		command.TargetStatus = "in_progress"
	}
	return command
}

func TestCommandRejectsConsequentialAndSensitiveIntents(t *testing.T) {
	for _, target := range []string{"accepted", "completed", "disputed", "cancelled", "settled", "payment_authorized", "safety_escalated"} {
		command := testCommand(t, 1, CommandStatusIntent)
		command.TargetStatus = target
		if !errors.Is(ValidateCommand(command), ErrInvalidCommand) { t.Fatalf("target %q must be rejected", target) }
	}
	command := testCommand(t, 1, CommandNote)
	command.Note = string(bytes.Repeat([]byte("x"), MaxNoteBytes+1))
	if !errors.Is(ValidateCommand(command), ErrInvalidCommand) { t.Fatal("oversized note accepted") }
	for _, note := range []string{"Bearer abc.def.ghi", "person@example.com", "card 4111 1111 1111 1111", "https://private.example/evidence/1", "payment pending"} {
		command = testCommand(t, 1, CommandNote)
		command.Note = note
		if !errors.Is(ValidateCommand(command), ErrInvalidCommand) { t.Fatalf("sensitive note accepted: %q", note) }
	}
	command = testCommand(t, 1, CommandNote)
	if err := ValidateCommand(command); err != nil { t.Fatalf("ordinary note rejected: %v", err) }
}

func TestQueueIsBoundedEncryptedAndTamperEvident(t *testing.T) {
	commands := make([]Command, MaxBatchCommands+1)
	for i := range commands { commands[i] = testCommand(t, uint64(i+1), CommandChecklist) }
	if !errors.Is(ValidateBatch(commands), ErrQueueLimit) { t.Fatal("oversized sync batch accepted") }
	if err := ValidateQueue(commands); err != nil { t.Fatalf("bounded queue rejected: %v", err) }
	key := bytes.Repeat([]byte{9}, 32)
	sealed, err := SealQueue(commands, key)
	if err != nil { t.Fatal(err) }
	opened, err := OpenQueue(sealed, key)
	if err != nil || len(opened) != len(commands) { t.Fatalf("queue round trip failed: %d %v", len(opened), err) }
	commandsWithNote := []Command{testCommand(t, 1, CommandNote)}
	sealed, err = SealQueue(commandsWithNote, key)
	if err != nil { t.Fatal(err) }
	if bytes.Contains(sealed, []byte(commandsWithNote[0].Note)) { t.Fatal("plaintext note found in encrypted queue") }
	sealed[len(sealed)-1] ^= 1
	if _, err = OpenQueue(sealed, key); err == nil { t.Fatal("tampered ciphertext accepted") }
	if _, err = SealQueue(commandsWithNote, []byte("short")); err == nil { t.Fatal("short encryption key accepted") }
}

func TestBatchSequenceAndDependencyOrder(t *testing.T) {
	first := testCommand(t, 1, CommandChecklist)
	second := testCommand(t, 2, CommandNote)
	second.DependsOn = first.IdempotencyKey
	if err := ValidateBatch([]Command{first, second}); err != nil { t.Fatal(err) }
	if err := ValidateBatch([]Command{second, first}); !errors.Is(err, ErrInvalidCommand) { t.Fatalf("forward dependency accepted: %v", err) }
	second.Sequence = 1
	if err := ValidateBatch([]Command{first, second}); !errors.Is(err, ErrInvalidCommand) { t.Fatalf("non-increasing sequence accepted: %v", err) }
}

type fakeApplier struct {
	fail map[string]error
	synced map[string]bool
}

func (f *fakeApplier) Apply(_ context.Context, _ Principal, command Command) (json.RawMessage, error) {
	if err := f.fail[command.IdempotencyKey]; err != nil { return nil, err }
	f.synced[command.IdempotencyKey] = true
	return json.RawMessage(`{"accepted":true}`), nil
}
func (f *fakeApplier) IsSynced(_ context.Context, _ Principal, key string) (bool, error) {
	return f.synced[key], nil
}

func TestSyncPartialFailureDependenciesAndRetry(t *testing.T) {
	first := testCommand(t, 1, CommandChecklist)
	second := testCommand(t, 2, CommandNote)
	second.DependsOn = first.IdempotencyKey
	third := testCommand(t, 3, CommandStatusIntent)
	third.DependsOn = second.IdempotencyKey
	applier := &fakeApplier{
		fail: map[string]error{second.IdempotencyKey: ErrReassigned},
		synced: map[string]bool{},
	}
	principal := Principal{IdentityID: "identity", TenantID: "tenant", SessionID: "session"}
	results, err := SyncBatch(context.Background(), principal, []Command{first, second, third}, applier)
	if err != nil { t.Fatal(err) }
	if results[0].State != StateSynced || results[1].State != StateConflict || results[2].State != StateConflict {
		t.Fatalf("unexpected partial result: %#v", results)
	}
	delete(applier.fail, second.IdempotencyKey)
	results, err = SyncBatch(context.Background(), principal, []Command{first, second, third}, applier)
	if err != nil { t.Fatal(err) }
	if results[0].State != StateSynced || results[1].State != StateSynced || results[2].State != StateSynced {
		t.Fatalf("retry did not complete dependencies: %#v", results)
	}
}

func TestSyncRevocationAndTransientFailureStates(t *testing.T) {
	first := testCommand(t, 1, CommandChecklist)
	second := testCommand(t, 2, CommandNote)
	applier := &fakeApplier{
		fail: map[string]error{first.IdempotencyKey: ErrSessionRevoked, second.IdempotencyKey: errors.New("database unavailable")},
		synced: map[string]bool{},
	}
	principal := Principal{IdentityID: "identity", TenantID: "tenant", SessionID: "session"}
	results, err := SyncBatch(context.Background(), principal, []Command{first, second}, applier)
	if err != nil { t.Fatal(err) }
	if results[0].State != StateRejected || results[0].Code != "session_revoked" { t.Fatalf("revocation not rejected: %#v", results[0]) }
	if results[1].State != StatePending || results[1].Code != "retryable_failure" { t.Fatalf("transient error not retryable: %#v", results[1]) }
}

func TestIdempotencyPayloadHashChangesOnlyWithPayload(t *testing.T) {
	first := testCommand(t, 1, CommandNote)
	second := first
	second.IdempotencyKey, _ = NewIdempotencyKey()
	a, err := PayloadHash(first)
	if err != nil { t.Fatal(err) }
	b, err := PayloadHash(second)
	if err != nil { t.Fatal(err) }
	if a != b { t.Fatal("hash changed when only idempotency key changed") }
	second.Note = "Changed work note"
	b, err = PayloadHash(second)
	if err != nil { t.Fatal(err) }
	if a == b { t.Fatal("changed payload did not change hash") }
}

type dependencyErrorApplier struct { err error }
func (a dependencyErrorApplier) Apply(context.Context, Principal, Command) (json.RawMessage, error) { return nil, nil }
func (a dependencyErrorApplier) IsSynced(context.Context, Principal, string) (bool, error) { return false, a.err }

func TestDependencyCheckRevalidatesSession(t *testing.T) {
	first := testCommand(t, 1, CommandChecklist)
	second := testCommand(t, 2, CommandNote)
	second.DependsOn = first.IdempotencyKey
	principal := Principal{IdentityID: "identity", TenantID: "tenant", SessionID: "session"}
	results, err := SyncBatch(context.Background(), principal, []Command{second}, dependencyErrorApplier{err: ErrSessionRevoked})
	if err != nil { t.Fatal(err) }
	if results[0].State != StateRejected || results[0].Code != "session_revoked" {
		t.Fatalf("revoked session dependency check was not rejected: %#v", results[0])
	}
}

func TestSyncRejectsMissingAuthenticatedPrincipal(t *testing.T) {
	command := testCommand(t, 1, CommandChecklist)
	_, err := SyncBatch(context.Background(), Principal{}, []Command{command}, &fakeApplier{synced: map[string]bool{}})
	if !errors.Is(err, ErrUnauthorized) { t.Fatalf("missing principal was accepted: %v", err) }
}
