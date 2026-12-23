package chat

import (
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

const (
	maxContactFilterInputBytes = 64 * 1024
	contactRedactionPlaceholder = "[contact details removed]"
	maxAdditionalContactPatterns = 10
	maxContactPatternBytes = 256
)

var (
	ErrInvalidContactFilterPolicy = errors.New("invalid contact filter policy")
	ErrContactFilterInputTooLarge = errors.New("contact filter input too large")
	emailContactPattern = regexp.MustCompile(`(?i)[a-z0-9._%+-]+(?:[[:space:]]*(?:@|\[[[:space:]]*at[[:space:]]*\]|\([[:space:]]*at[[:space:]]*\))[[:space:]]*)[a-z0-9-]+(?:[[:space:]]*(?:\.|\[[[:space:]]*dot[[:space:]]*\]|\([[:space:]]*dot[[:space:]]*\))[[:space:]]*[a-z0-9-]+)+`)
	urlContactPattern = regexp.MustCompile(`(?i)\b(?:https?://|hxxps?://|www\.)[^[:space:]<>]+|\b(?:[a-z0-9-]+\.)+[a-z]{2,}(?:/[^[:space:]<>]*)?`)
	phoneContactPattern = regexp.MustCompile(`(?:\+|00)?[0-9](?:[0-9() .-]*[0-9])?`)
	dateLikePattern = regexp.MustCompile(`^(?:[0-9]{4}[-/.][0-9]{2}[-/.][0-9]{2}|[0-9]{2}[-/.][0-9]{2}[-/.][0-9]{4})$`)
)

// ContactPattern is an operator-configured, RE2-compatible contact channel.
// Patterns are compiled once and never accepted from message content.
type ContactPattern struct {
	Name       string
	Expression string
}

// ContactFilterPolicy explicitly enables each built-in channel. Phone detection
// requires an explicit minimum digit count; no channel is enabled by default.
type ContactFilterPolicy struct {
	Email             bool
	URL               bool
	Phone             bool
	MinPhoneDigits    int
	AdditionalPatterns []ContactPattern
}

// ContactFilterResult contains only redacted text and non-sensitive reason codes.
// It never returns the matched source values.
type ContactFilterResult struct {
	Text          string
	Flagged       bool
	RedactedCount int
	Reasons       []string
}

type compiledContactPattern struct {
	name string
	re  *regexp.Regexp
}

type ContactFilter struct {
	policy     ContactFilterPolicy
	additional []compiledContactPattern
	configured bool
}

type contactSpan struct {
	start   int
	end     int
	reasons map[string]struct{}
}

type normalizedContactText struct {
	text  string
	start []int
	end   []int
}

// NewContactFilter requires an explicit, bounded policy. It is intentionally
// separate from participant authorization and must only be used as defense-in-depth.
func NewContactFilter(policy ContactFilterPolicy) (*ContactFilter, error) {
	if !policy.Email && !policy.URL && !policy.Phone && len(policy.AdditionalPatterns) == 0 {
		return nil, ErrInvalidContactFilterPolicy
	}
	if policy.Phone {
		if policy.MinPhoneDigits < 8 || policy.MinPhoneDigits > 15 {
			return nil, ErrInvalidContactFilterPolicy
		}
	} else if policy.MinPhoneDigits != 0 {
		return nil, ErrInvalidContactFilterPolicy
	}
	if len(policy.AdditionalPatterns) > maxAdditionalContactPatterns {
		return nil, ErrInvalidContactFilterPolicy
	}

	seen := make(map[string]struct{}, len(policy.AdditionalPatterns))
	compiled := make([]compiledContactPattern, 0, len(policy.AdditionalPatterns))
	for _, item := range policy.AdditionalPatterns {
		name := strings.TrimSpace(item.Name)
		if name == "" || len(name) > 40 || name != item.Name || len(item.Expression) == 0 || len(item.Expression) > maxContactPatternBytes {
			return nil, ErrInvalidContactFilterPolicy
		}
		if _, exists := seen[name]; exists {
			return nil, ErrInvalidContactFilterPolicy
		}
		seen[name] = struct{}{}
		re, err := regexp.Compile(item.Expression)
		if err != nil {
			return nil, fmt.Errorf("%w: invalid additional pattern %q", ErrInvalidContactFilterPolicy, name)
		}
		compiled = append(compiled, compiledContactPattern{name: "custom:" + name, re: re})
	}

	return &ContactFilter{policy: policy, additional: compiled, configured: true}, nil
}

// Filter redacts configured contact channels while preserving all unmatched
// source text. An oversized input fails closed so callers can reject or escalate it.
func (f *ContactFilter) Filter(input string) (ContactFilterResult, error) {
	if f == nil || !f.configured || len(input) > maxContactFilterInputBytes {
		if len(input) > maxContactFilterInputBytes {
			return ContactFilterResult{}, ErrContactFilterInputTooLarge
		}
		return ContactFilterResult{}, ErrInvalidContactFilterPolicy
	}
	if !utf8.ValidString(input) {
		return ContactFilterResult{}, ErrInvalidContactFilterPolicy
	}
	normalized := normalizeContactText(input)
	spans := make([]contactSpan, 0)

	add := func(re *regexp.Regexp, reason string, validate func(string, int, int) bool) {
		for _, indexes := range re.FindAllStringIndex(normalized.text, -1) {
			start, end := indexes[0], indexes[1]
			if start >= end || end > len(normalized.start) {
				continue
			}
			if validate != nil && !validate(normalized.text, start, end) {
				continue
			}
			spans = append(spans, contactSpan{start: start, end: end, reasons: map[string]struct{}{reason: {}}})
		}
	}

	if f.policy.Email {
		add(emailContactPattern, "email", nil)
	}
	if f.policy.URL {
		add(urlContactPattern, "url", nil)
	}
	if f.policy.Phone {
		add(phoneContactPattern, "phone", func(text string, start, end int) bool {
			return validPhoneSpan(text, start, end, f.policy.MinPhoneDigits)
		})
	}
	for _, pattern := range f.additional {
		add(pattern.re, pattern.name, nil)
	}
	if len(spans) == 0 {
		return ContactFilterResult{Text: input}, nil
	}

	sort.Slice(spans, func(i, j int) bool {
		if spans[i].start == spans[j].start {
			return spans[i].end < spans[j].end
		}
		return spans[i].start < spans[j].start
	})
	merged := make([]contactSpan, 0, len(spans))
	for _, current := range spans {
		if len(merged) == 0 || current.start > merged[len(merged)-1].end {
			merged = append(merged, current)
			continue
		}
		last := &merged[len(merged)-1]
		if current.end > last.end {
			last.end = current.end
		}
		for reason := range current.reasons {
			last.reasons[reason] = struct{}{}
		}
	}

	var output strings.Builder
	output.Grow(len(input))
	cursor := 0
	reasons := make(map[string]struct{})
	for _, span := range merged {
		originalStart := normalized.start[span.start]
		originalEnd := normalized.end[span.end-1]
		if originalStart < cursor || originalEnd > len(input) || originalStart >= originalEnd {
			return ContactFilterResult{}, ErrInvalidContactFilterPolicy
		}
		output.WriteString(input[cursor:originalStart])
		output.WriteString(contactRedactionPlaceholder)
		cursor = originalEnd
		for reason := range span.reasons {
			reasons[reason] = struct{}{}
		}
	}
	output.WriteString(input[cursor:])

	resultReasons := make([]string, 0, len(reasons))
	for reason := range reasons {
		resultReasons = append(resultReasons, reason)
	}
	sort.Strings(resultReasons)
	return ContactFilterResult{
		Text:          output.String(),
		Flagged:       true,
		RedactedCount: len(merged),
		Reasons:       resultReasons,
	}, nil
}

func validPhoneSpan(text string, start, end, minDigits int) bool {
	candidate := text[start:end]
	digits := 0
	hasSeparator := strings.HasPrefix(candidate, "+") || strings.HasPrefix(candidate, "00")
	for _, r := range candidate {
		if r >= '0' && r <= '9' {
			digits++
		}
		if r == ' ' || r == '-' || r == '.' || r == '(' || r == ')' {
			hasSeparator = true
		}
	}
	if digits < minDigits || digits > 15 || !hasSeparator || dateLikePattern.MatchString(candidate) {
		return false
	}
	if start > 0 {
		r, _ := utf8.DecodeLastRuneInString(text[:start])
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' {
			return false
		}
	}
	if end < len(text) {
		r, _ := utf8.DecodeRuneInString(text[end:])
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' {
			return false
		}
	}
	return true
}

func normalizeContactText(input string) normalizedContactText {
	var builder strings.Builder
	starts := make([]int, 0, len(input))
	ends := make([]int, 0, len(input))
	for offset, r := range input {
		sourceEnd := offset + utf8.RuneLen(r)
		if unicode.Is(unicode.Cf, r) {
			continue
		}
		compatibility := norm.NFKC.String(string(r))
		for _, normalizedRune := range compatibility {
			if digit, ok := decimalDigit(normalizedRune); ok {
				normalizedRune = '0' + rune(digit)
			}
			if unicode.IsSpace(normalizedRune) {
				normalizedRune = ' '
			}
			encoded := string(normalizedRune)
			builder.WriteString(encoded)
			for range []byte(encoded) {
				starts = append(starts, offset)
				ends = append(ends, sourceEnd)
			}
		}
	}
	return normalizedContactText{text: builder.String(), start: starts, end: ends}
}

func decimalDigit(r rune) (byte, bool) {
	value := uint32(r)
	for _, item := range unicode.Digit.R16 {
		current := uint32(item.Lo)
		limit := uint32(item.Hi)
		stride := uint32(item.Stride)
		if value >= current && value <= limit && (value-current)%stride == 0 {
			return byte(((value - current) / stride) % 10), true
		}
	}
	for _, item := range unicode.Digit.R32 {
		current := item.Lo
		limit := item.Hi
		stride := item.Stride
		if value >= current && value <= limit && (value-current)%stride == 0 {
			return byte(((value - current) / stride) % 10), true
		}
	}
	return 0, false
}
