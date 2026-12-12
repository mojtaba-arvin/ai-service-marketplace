package marketplace

import (
	"errors"
	"testing"
)

func chargebackTerminalReversalMappingFixture() (string, FinanceCaseSettlementMappingInput, FinanceCaseSettlementMapping) {
	tenant := "tenant-1"
	input := FinanceCaseSettlementMappingInput{
		MarketID: "OM", Currency: "OMR", CaseType: FinanceCaseChargebackTerminalReversal,
		DebitAccountID: "cash-clearing", CreditAccountID: "chargeback-expense",
		DebitAccountRole: FinanceSettlementRoleCashClearing,
		CreditAccountRole: FinanceSettlementRoleChargebackExpense,
		ReversesMappingID: "chargeback-mapping-1",
	}
	original := FinanceCaseSettlementMapping{
		ID: "chargeback-mapping-1", TenantID: tenant, MarketID: "OM", Currency: "OMR",
		CaseType: FinanceCaseChargeback, DebitAccountID: "chargeback-expense",
		CreditAccountID: "cash-clearing",
		DebitAccountRole: FinanceSettlementRoleChargebackExpense,
		CreditAccountRole: FinanceSettlementRoleCashClearing,
		Status: "disabled",
	}
	return tenant, input, original
}

func TestFinanceCaseChargebackTerminalReversalRequiresExactInverseMapping(t *testing.T) {
	tenant, input, original := chargebackTerminalReversalMappingFixture()
	normalized, err := validateFinanceCaseSettlementMappingInput(input)
	if err != nil {
		t.Fatalf("valid terminal reversal mapping input rejected: %v", err)
	}
	if err = validateFinanceCaseChargebackTerminalReversalMapping(tenant, normalized, original); err != nil {
		t.Fatalf("exact inverse mapping rejected: %v", err)
	}
	debit, credit, ok := financeCaseSettlementNormalBalances(FinanceCaseChargebackTerminalReversal)
	if !ok || debit != "debit" || credit != "debit" {
		t.Fatalf("terminal reversal normal balances are wrong: debit=%q credit=%q ok=%v", debit, credit, ok)
	}
}

func TestFinanceCaseChargebackTerminalReversalFailsClosed(t *testing.T) {
	tests := []struct {
		name string
		mutate func(*string, *FinanceCaseSettlementMappingInput, *FinanceCaseSettlementMapping)
	}{
		{name: "wrong tenant", mutate: func(tenant *string, _ *FinanceCaseSettlementMappingInput, _ *FinanceCaseSettlementMapping) { *tenant = "tenant-2" }},
		{name: "wrong original case type", mutate: func(_ *string, _ *FinanceCaseSettlementMappingInput, original *FinanceCaseSettlementMapping) { original.CaseType = FinanceCasePayout }},
		{name: "wrong original debit role", mutate: func(_ *string, _ *FinanceCaseSettlementMappingInput, original *FinanceCaseSettlementMapping) { original.DebitAccountRole = FinanceSettlementRoleProfessionalPayable }},
		{name: "wrong original mapping ID", mutate: func(_ *string, _ *FinanceCaseSettlementMappingInput, original *FinanceCaseSettlementMapping) { original.ID = "other" }},
		{name: "wrong market", mutate: func(_ *string, input *FinanceCaseSettlementMappingInput, _ *FinanceCaseSettlementMapping) { input.MarketID = "BH" }},
		{name: "wrong currency", mutate: func(_ *string, input *FinanceCaseSettlementMappingInput, _ *FinanceCaseSettlementMapping) { input.Currency = "USD" }},
		{name: "not inverse accounts", mutate: func(_ *string, input *FinanceCaseSettlementMappingInput, _ *FinanceCaseSettlementMapping) { input.DebitAccountID = "other-account" }},
		{name: "not inverse roles", mutate: func(_ *string, input *FinanceCaseSettlementMappingInput, _ *FinanceCaseSettlementMapping) { input.CreditAccountRole = FinanceSettlementRoleRefundExpense }},
		{name: "missing original mapping", mutate: func(_ *string, input *FinanceCaseSettlementMappingInput, _ *FinanceCaseSettlementMapping) { input.ReversesMappingID = "" }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tenant, input, original := chargebackTerminalReversalMappingFixture()
			tt.mutate(&tenant, &input, &original)
			normalized, err := validateFinanceCaseSettlementMappingInput(input)
			if err == nil {
				err = validateFinanceCaseChargebackTerminalReversalMapping(tenant, normalized, original)
			}
			if !errors.Is(err, ErrFinanceCaseSettlementMappingInput) {
				t.Fatalf("invalid terminal reversal mapping accepted: %v", err)
			}
		})
	}
}
