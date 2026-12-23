package chat

import (
	"errors"
	"strings"
	"testing"
)

func TestNewContactFilterRequiresExplicitValidPolicy(t *testing.T) {
	for _, policy := range []ContactFilterPolicy{
		{},
		{Phone: true},
		{Phone: true, MinPhoneDigits: 7},
		{Email: true, MinPhoneDigits: 8},
		{AdditionalPatterns: []ContactPattern{{Name: "handle", Expression: "["}}},
		{AdditionalPatterns: []ContactPattern{{Name: "handle", Expression: "@"}, {Name: "handle", Expression: "#"}}},
	} {
		if _, err := NewContactFilter(policy); !errors.Is(err, ErrInvalidContactFilterPolicy) {
			t.Fatalf("policy %#v: got %v, want invalid policy", policy, err)
		}
	}
}

func TestContactFilterRedactsNormalAndObfuscatedEmail(t *testing.T) {
	filter, err := NewContactFilter(ContactFilterPolicy{Email: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, source := range []string{
		"Please email person@example.test for the update.",
		"Please email person [at] example [dot] test for the update.",
		"Please email person (at) example (dot) test for the update.",
		"Please email person\u200b@example.test for the update.",
	} {
		result, err := filter.Filter(source)
		if err != nil {
			t.Fatal(err)
		}
		if !result.Flagged || result.RedactedCount != 1 || !strings.Contains(result.Text, contactRedactionPlaceholder) {
			t.Fatalf("source %q was not redacted: %#v", source, result)
		}
		if strings.Contains(result.Text, "example") || len(result.Reasons) != 1 || result.Reasons[0] != "email" {
			t.Fatalf("raw email or incorrect reason leaked: %#v", result)
		}
	}
}

func TestContactFilterRedactsObfuscatedURLAndPreservesSurroundingText(t *testing.T) {
	filter, err := NewContactFilter(ContactFilterPolicy{URL: true})
	if err != nil {
		t.Fatal(err)
	}
	source := "Please review this link: hxxps://private.example/path and tell me if it works."
	result, err := filter.Filter(source)
	if err != nil {
		t.Fatal(err)
	}
	if !result.Flagged || result.RedactedCount != 1 || result.Reasons[0] != "url" {
		t.Fatalf("unexpected result: %#v", result)
	}
	if result.Text != "Please review this link: "+contactRedactionPlaceholder+" and tell me if it works." {
		t.Fatalf("safe context was not preserved: %q", result.Text)
	}
}

func TestContactFilterRedactsUnicodeAndSeparatedPhoneNumbers(t *testing.T) {
	filter, err := NewContactFilter(ContactFilterPolicy{Phone: true, MinPhoneDigits: 8})
	if err != nil {
		t.Fatal(err)
	}
	for _, source := range []string{
		"Call +31 6 1234 5678 tomorrow.",
		"Call +٣١ ٦ ١٢٣٤ ٥٦٧٨ tomorrow.",
		"Call 06-12345678 tomorrow.",
	} {
		result, err := filter.Filter(source)
		if err != nil {
			t.Fatal(err)
		}
		if !result.Flagged || result.RedactedCount != 1 || result.Reasons[0] != "phone" {
			t.Fatalf("phone value was not redacted: %q => %#v", source, result)
		}
		if strings.ContainsAny(result.Text, "123456789") {
			t.Fatalf("phone digits leaked: %q", result.Text)
		}
	}
}

func TestContactFilterAvoidsCommonFalsePositives(t *testing.T) {
	filter, err := NewContactFilter(ContactFilterPolicy{Email: true, URL: true, Phone: true, MinPhoneDigits: 8})
	if err != nil {
		t.Fatal(err)
	}
	for _, source := range []string{
		"Order reference ORDER-12345678 is ready.",
		"Please call support during business hours.",
		"The appointment is 2026-12-23.",
		"Version 1.2.3.4 is installed.",
	} {
		result, err := filter.Filter(source)
		if err != nil {
			t.Fatal(err)
		}
		if result.Flagged || result.Text != source {
			t.Fatalf("false positive for %q: %#v", source, result)
		}
	}
}

func TestContactFilterSupportsBoundedConfiguredChannelsAndStableReasons(t *testing.T) {
	filter, err := NewContactFilter(ContactFilterPolicy{
		Email: true,
		AdditionalPatterns: []ContactPattern{{Name: "social_handle", Expression: `@[a-zA-Z0-9_]{3,32}`}},
	})
	if err != nil {
		t.Fatal(err)
	}
	result, err := filter.Filter("Contact @helper or person@example.test.")
	if err != nil {
		t.Fatal(err)
	}
	if result.RedactedCount != 2 || strings.Join(result.Reasons, ",") != "custom:social_handle,email" {
		t.Fatalf("unexpected custom-channel result: %#v", result)
	}
	if strings.Contains(result.Text, "@helper") || strings.Contains(result.Text, "person@example.test") {
		t.Fatalf("configured contact values leaked: %q", result.Text)
	}
}

func TestContactFilterMergesOverlappingMatches(t *testing.T) {
	filter, err := NewContactFilter(ContactFilterPolicy{
		Email: true,
		AdditionalPatterns: []ContactPattern{{Name: "email_like", Expression: `[a-z]+@example\.test`}},
	})
	if err != nil {
		t.Fatal(err)
	}
	result, err := filter.Filter("Send to person@example.test now.")
	if err != nil {
		t.Fatal(err)
	}
	if result.RedactedCount != 1 || strings.Join(result.Reasons, ",") != "custom:email_like,email" {
		t.Fatalf("overlapping matches were not merged deterministically: %#v", result)
	}
}

func TestContactFilterRejectsOversizedAndInvalidUTF8Input(t *testing.T) {
	filter, err := NewContactFilter(ContactFilterPolicy{Email: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = filter.Filter(strings.Repeat("x", maxContactFilterInputBytes+1)); !errors.Is(err, ErrContactFilterInputTooLarge) {
		t.Fatalf("got %v, want oversized input error", err)
	}
	if _, err = filter.Filter(string([]byte{0xff})); !errors.Is(err, ErrInvalidContactFilterPolicy) {
		t.Fatalf("got %v, want invalid input error", err)
	}
}

func TestContactFilterUsesConfiguredPhoneThresholdAndRejectsZeroValue(t *testing.T) {
	var zero ContactFilter
	if _, err := zero.Filter("Call +31 6 1234 5678"); !errors.Is(err, ErrInvalidContactFilterPolicy) {
		t.Fatalf("zero-value filter got %v, want invalid policy", err)
	}

	filter, err := NewContactFilter(ContactFilterPolicy{Phone: true, MinPhoneDigits: 11})
	if err != nil {
		t.Fatal(err)
	}
	result, err := filter.Filter("Local reference 06-12345678.")
	if err != nil {
		t.Fatal(err)
	}
	if result.Flagged {
		t.Fatalf("number below configured threshold was redacted: %#v", result)
	}
}
