package main

import (
	"context"
	"io"
	"strings"
	"testing"
)

func TestRunRequiresExplicitDestructiveOptIn(t *testing.T) {
	err := run(context.Background(), func(string) string { return "" }, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "IDENTITY_RETENTION_CLEANUP_EXECUTE=true") {
		t.Fatalf("run error = %v, want explicit destructive opt-in error", err)
	}
}

func TestParseCleanupIntegerBounds(t *testing.T) {
	cases := []struct {
		name string
		raw string
		fallback int
		maximum int
		want int
		wantErr bool
	}{
		{name: "default", raw: "", fallback: 50, maximum: 500, want: 50},
		{name: "minimum", raw: "1", fallback: 50, maximum: 500, want: 1},
		{name: "maximum", raw: "500", fallback: 50, maximum: 500, want: 500},
		{name: "zero", raw: "0", fallback: 50, maximum: 500, wantErr: true},
		{name: "too large", raw: "501", fallback: 50, maximum: 500, wantErr: true},
		{name: "not integer", raw: "many", fallback: 50, maximum: 500, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseCleanupInteger(tc.raw, tc.fallback, tc.maximum, "LIMIT")
			if tc.wantErr {
				if err == nil {
					t.Fatal("expected invalid integer to be rejected")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Fatalf("parsed value = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestParseCleanupLeaseRejectsLessThanThirtySeconds(t *testing.T) {
	if _, err := parseCleanupInteger("29", 300, 3600, "IDENTITY_RETENTION_CLEANUP_LEASE_SECONDS"); err == nil {
		t.Fatal("lease shorter than 30 seconds must be rejected")
	}
}
