package marketplace

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestEscrowHoldJSONDoesNotExposeIdempotencyKey(t *testing.T) {
	const rawKey = "client-secret-idempotency-key"
	payload, err := json.Marshal(EscrowHold{IdempotencyKey: rawKey})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(payload), rawKey) || strings.Contains(string(payload), "idempotency_key") {
		t.Fatalf("serialized escrow hold exposed its idempotency key: %s", payload)
	}
}
