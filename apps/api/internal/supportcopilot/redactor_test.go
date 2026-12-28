package supportcopilot

import (
	"context"
	"strings"
	"testing"
)

func TestRegexRedactorRemovesSensitiveValuesAndVersionsOutcome(t *testing.T) {
	redactor:=RegexRedactor{}
	input:="Contact user@example.com or +49 123456789. Bearer abcdef1234567890. api_key=sk_live_secret. IBAN DE89370400440532013000."
	got,err:=redactor.Redact(context.Background(),input)
	if err!=nil { t.Fatal(err) }
	if got.Outcome!="redacted" || got.PolicyVersion!=DefaultRedactionPolicyVersion { t.Fatalf("unexpected redaction metadata: %+v",got) }
	for _,sensitive:=range []string{"user@example.com","+49 123456789","abcdef1234567890","sk_live_secret","DE89370400440532013000"} {
		if strings.Contains(got.Text,sensitive) { t.Fatalf("sensitive value %q was not redacted: %s",sensitive,got.Text) }
	}
	safe,err:=redactor.Redact(context.Background(),"The published policy requires an order reference.")
	if err!=nil || safe.Outcome!="no_sensitive_data" || safe.Text!="The published policy requires an order reference." {
		t.Fatalf("safe text should remain unchanged: %+v err=%v",safe,err)
	}
}
func TestRegexRedactorRejectsInvalidOrOversizedInputAndPolicyVersion(t *testing.T) {
	if _,err:=(RegexRedactor{Version:"bad\nversion"}).Redact(context.Background(),"safe");err==nil { t.Fatal("control character in redaction policy version accepted") }
	if _,err:=(RegexRedactor{}).Redact(context.Background(),strings.Repeat("x",16*1024+1));err==nil { t.Fatal("oversized input accepted") }
}
