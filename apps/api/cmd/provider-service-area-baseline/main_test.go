package main

import (
	"errors"
	"testing"
)

func TestValidateArgsRequiresExplicitTenantAndMarket(t *testing.T) {
	tests := []struct {
		name, databaseURL, tenantID, marketCode string
		wantErr bool
	}{
		{name: "all explicit", databaseURL: "postgres://example", tenantID: "tenant-a", marketCode: "OM"},
		{name: "missing database", tenantID: "tenant-a", marketCode: "OM", wantErr: true},
		{name: "missing tenant", databaseURL: "postgres://example", marketCode: "OM", wantErr: true},
		{name: "missing market", databaseURL: "postgres://example", tenantID: "tenant-a", wantErr: true},
		{name: "blank scope", databaseURL: "postgres://example", tenantID: " ", marketCode: "OM", wantErr: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := validateArgs(test.databaseURL, test.tenantID, test.marketCode)
			if test.wantErr && !errors.Is(err, errMissingScope) {
				t.Fatalf("validateArgs error=%v, want errMissingScope", err)
			}
			if !test.wantErr && err != nil {
				t.Fatalf("validateArgs unexpectedly failed: %v", err)
			}
		})
	}
}
