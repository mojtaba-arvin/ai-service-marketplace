package supportcopilot

import (
	"context"
	"regexp"
	"strings"
	"unicode/utf8"
)

const DefaultRedactionPolicyVersion = "support-copilot-redaction-v1"

type RegexRedactor struct { Version string }

var supportCopilotSensitivePatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\b[A-Z0-9._%+-]+@[A-Z0-9.-]+\.[A-Z]{2,}\b`),
	regexp.MustCompile(`(?i)\bBearer\s+[A-Za-z0-9._~+/-]+=*\b`),
	regexp.MustCompile(`(?i)\b(api[_-]?key|access[_-]?token|refresh[_-]?token|password|secret)\s*[:=]\s*["']?[^,\s;"']+`),
	regexp.MustCompile(`\b[A-Z]{2}[0-9]{2}[A-Z0-9]{11,30}\b`),
	regexp.MustCompile(`\b(?:[0-9][ -]*?){13,19}\b`),
	regexp.MustCompile(`(?i)(?:\+?[0-9][0-9(). -]{7,}[0-9])`),
}

func (r RegexRedactor) Redact(_ context.Context,value string)(RedactionResult,error) {
	if !utf8.ValidString(value) || len(value)>16*1024 { return RedactionResult{},ErrUnavailable }
	version:=strings.TrimSpace(r.Version)
	if version=="" { version=DefaultRedactionPolicyVersion }
	if !validPolicyField(version,128) { return RedactionResult{},ErrUnavailable }
	redacted:=value
	for _,pattern:=range supportCopilotSensitivePatterns {
		redacted=pattern.ReplaceAllString(redacted,"[REDACTED]")
	}
	outcome:="no_sensitive_data"
	if redacted!=value { outcome="redacted" }
	return RedactionResult{Text:redacted,Outcome:outcome,PolicyVersion:version},nil
}
