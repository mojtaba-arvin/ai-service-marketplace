package main

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/marketplace"
)

func TestParsePreviewLimit(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want int
		ok   bool
	}{
		{name: "default bounded limit", want: defaultPreviewLimit, ok: true},
		{name: "minimum", raw: "1", want: 1, ok: true},
		{name: "maximum", raw: "10000", want: maxPreviewLimit, ok: true},
		{name: "zero", raw: "0"},
		{name: "negative", raw: "-1"},
		{name: "too large", raw: "10001"},
		{name: "not an integer", raw: "many"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := parsePreviewLimit(test.raw)
			if test.ok && err != nil {
				t.Fatalf("valid limit rejected: %v", err)
			}
			if !test.ok && err == nil {
				t.Fatal("invalid limit accepted")
			}
			if test.ok && got != test.want {
				t.Fatalf("limit = %d, want %d", got, test.want)
			}
		})
	}
}

func TestRunRequiresExplicitPolicyAndRejectsMalformedPolicyBeforeDatabaseAccess(t *testing.T) {
	env := func(values map[string]string) func(string) string {
		return func(key string) string { return values[key] }
	}
	if err := run(context.Background(), env(map[string]string{}), io.Discard); err == nil || !strings.Contains(err.Error(), "DATABASE_URL") {
		t.Fatalf("missing DATABASE_URL must fail: %v", err)
	}
	if err := run(context.Background(), env(map[string]string{"DATABASE_URL": "postgres://invalid"}), io.Discard); !errors.Is(err, marketplace.ErrIdentityRetentionPolicyUnconfigured) {
		t.Fatalf("missing policy path must fail closed: %v", err)
	}

	dir := t.TempDir()
	path := filepath.Join(dir, "policy.json")
	if err := os.WriteFile(path, []byte(`{"policy_id":"missing-required-fields"}`), 0600); err != nil {
		t.Fatal(err)
	}
	values := map[string]string{
		"DATABASE_URL": "postgres://invalid",
		"IDENTITY_RETENTION_POLICY_FILE": path,
	}
	if err := run(context.Background(), env(values), io.Discard); !errors.Is(err, marketplace.ErrIdentityRetentionPolicyUnconfigured) {
		t.Fatalf("malformed policy must fail before database access: %v", err)
	}
	validPolicy := `{"policy_id":"p1","version":"v1","effective_at":"2026-12-01T00:00:00Z","approved_by":"owner","evidence_ref":"policy-ref","rules":[{"record_class":"otp_challenge","retention_seconds":60}]}`
	if err := os.WriteFile(path, []byte(validPolicy), 0600); err != nil {
		t.Fatal(err)
	}
	values["IDENTITY_RETENTION_POLICY_FILE"] = path
	values["IDENTITY_RETENTION_PREVIEW_LIMIT"] = "0"
	if err := run(context.Background(), env(values), io.Discard); err == nil || !strings.Contains(err.Error(), "IDENTITY_RETENTION_PREVIEW_LIMIT") {
		t.Fatalf("invalid limit must fail before database access: %v", err)
	}
	delete(values, "IDENTITY_RETENTION_PREVIEW_LIMIT")
	values["IDENTITY_RETENTION_POLICY_FILE"] = filepath.Join(dir, "missing.json")
	if err := run(context.Background(), env(values), io.Discard); err == nil || !strings.Contains(err.Error(), "read adopter retention policy") {
		t.Fatalf("missing policy file must fail: %v", err)
	}
}
