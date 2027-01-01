package main

import (
	"context"
	"io"
	"strings"
	"testing"
)

func TestRunIsDisabledByDefaultBeforeDatabaseAccess(t *testing.T) {
	err := run(context.Background(), []string{"--once"}, func(string) string { return "" }, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "ORDER_CHAT_RETENTION_CLEANUP_ENABLED=true") {
		t.Fatalf("run error = %v, want explicit disabled-by-default guard", err)
	}
}

func TestRunRequiresExactlyOneExecutionMode(t *testing.T) {
	getenv := func(name string) string {
		if name == "ORDER_CHAT_RETENTION_CLEANUP_ENABLED" { return "true" }
		return ""
	}
	for _, args := range [][]string{nil, []string{"--once", "--dry-run"}} {
		err := run(context.Background(), args, getenv, io.Discard)
		if err == nil || !strings.Contains(err.Error(), "exactly one") {
			t.Fatalf("run(%v) error = %v, want exactly-one-mode validation", args, err)
		}
	}
}

func TestRunRequiresExplicitPolicyAndBatchBeforeDatabaseAccess(t *testing.T) {
	values := map[string]string{
		"ORDER_CHAT_RETENTION_CLEANUP_ENABLED": "true",
		"DATABASE_URL": "postgres://unused",
	}
	getenv := func(name string) string { return values[name] }
	if err := run(context.Background(), []string{"--dry-run"}, getenv, io.Discard); err == nil || !strings.Contains(err.Error(), "ORDER_CHAT_RETENTION_POLICY_VERSIONS") {
		t.Fatalf("missing policy error = %v", err)
	}
	values["ORDER_CHAT_RETENTION_POLICY_VERSIONS"] = "retention-v1"
	if err := run(context.Background(), []string{"--dry-run"}, getenv, io.Discard); err == nil || !strings.Contains(err.Error(), "ORDER_CHAT_RETENTION_CLEANUP_BATCH_LIMIT") {
		t.Fatalf("missing batch limit error = %v", err)
	}
}

func TestParsePolicyVersionsValidatesAndSorts(t *testing.T) {
	versions, err := parsePolicyVersions(" v2 , v1 ")
	if err != nil { t.Fatal(err) }
	if len(versions) != 2 || versions[0] != "v1" || versions[1] != "v2" {
		t.Fatalf("normalized versions = %v, want [v1 v2]", versions)
	}
	for _, raw := range []string{"", "v1,,v2", "v1,v1"} {
		if _, err := parsePolicyVersions(raw); err == nil {
			t.Fatalf("parsePolicyVersions(%q) unexpectedly succeeded", raw)
		}
	}
}

func TestParseBatchLimitRequiresExplicitBoundedValue(t *testing.T) {
	for _, raw := range []string{"", "0", "501", "many"} {
		if _, err := parseBatchLimit(raw); err == nil {
			t.Fatalf("parseBatchLimit(%q) unexpectedly succeeded", raw)
		}
	}
	for _, raw := range []string{"1", "500"} {
		if _, err := parseBatchLimit(raw); err != nil {
			t.Fatalf("parseBatchLimit(%q): %v", raw, err)
		}
	}
}
