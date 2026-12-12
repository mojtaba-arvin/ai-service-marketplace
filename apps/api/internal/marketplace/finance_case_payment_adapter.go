package marketplace

import (
	"context"
	"errors"
	"strings"
)

// PaymentProviderFinanceCaseWebhookVerifier adapts the existing FIN-003
// PaymentProvider authentication contract to finance case outcomes.
type PaymentProviderFinanceCaseWebhookVerifier struct {
	Provider PaymentProvider
	ProviderCode string
}

func (v PaymentProviderFinanceCaseWebhookVerifier) VerifyFinanceCaseWebhook(ctx context.Context, payload []byte, signature string) (FinanceCaseWebhook, error) {
	if v.Provider == nil || !validPaymentProviderCode(strings.ToLower(strings.TrimSpace(v.ProviderCode))) {
		return FinanceCaseWebhook{}, ErrFinanceCaseInput
	}
	event, err := v.Provider.VerifyWebhook(ctx, payload, signature)
	if err != nil {
		return FinanceCaseWebhook{}, err
	}
	outcome := ""
	switch event.Status {
	case "succeeded":
		outcome = "confirmed"
	case "failed":
		outcome = "failed"
	default:
		return FinanceCaseWebhook{}, errors.New("unsupported payment provider webhook status")
	}
	result := FinanceCaseWebhook{
		EventID: event.EventID,
		ProviderCode: strings.ToLower(strings.TrimSpace(v.ProviderCode)),
		ProviderIdempotencyKey: event.OperationKey,
		Outcome: outcome,
		ProviderReference: event.ExternalReference,
		AmountMinor: event.AmountMinor,
		Currency: event.Currency,
		FailureCode: event.FailureCode,
	}
	if result.EventID == "" || result.EventID != strings.TrimSpace(result.EventID) || len(result.EventID) > 200 ||
		result.ProviderIdempotencyKey == "" || result.ProviderIdempotencyKey != strings.TrimSpace(result.ProviderIdempotencyKey) || len(result.ProviderIdempotencyKey) > 200 ||
		result.ProviderReference != strings.TrimSpace(result.ProviderReference) || len(result.ProviderReference) > 200 ||
		result.FailureCode != strings.TrimSpace(result.FailureCode) || len(result.FailureCode) > 200 ||
		result.AmountMinor <= 0 || ValidateAmount(result.AmountMinor, strings.ToUpper(strings.TrimSpace(result.Currency))) != nil {
		return FinanceCaseWebhook{}, ErrFinanceCaseInput
	}
	if outcome == "confirmed" && (strings.TrimSpace(result.ProviderReference) == "" || result.FailureCode != "") {
		return FinanceCaseWebhook{}, ErrFinanceCaseInput
	}
	if outcome == "failed" && (strings.TrimSpace(result.FailureCode) == "" || result.ProviderReference != "") {
		return FinanceCaseWebhook{}, ErrFinanceCaseInput
	}
	return result, nil
}
