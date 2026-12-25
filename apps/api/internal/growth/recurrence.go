package growth

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

type IntervalUnit string

const (
	IntervalDay   IntervalUnit = "day"
	IntervalWeek  IntervalUnit = "week"
	IntervalMonth IntervalUnit = "month"
	IntervalYear  IntervalUnit = "year"
)

const ConsentPurposeRecurringServiceFulfillment = "recurring_service_fulfillment"

var (
	ErrInvalidRecurrencePolicy = errors.New("invalid recurrence policy")
	ErrNonexistentLocalTime    = errors.New("recurrence resolves to a nonexistent local wall-clock time")
	consentMarketPattern       = regexp.MustCompile(`^[A-Z]{2,8}package growth

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

type IntervalUnit string

const (
	IntervalDay   IntervalUnit = "day"
	IntervalWeek  IntervalUnit = "week"
	IntervalMonth IntervalUnit = "month"
	IntervalYear  IntervalUnit = "year"
)

)
	consentLocalePattern       = regexp.MustCompile(`^[a-z]{2,3}(-[A-Z]{2})?package growth

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

type IntervalUnit string

const (
	IntervalDay   IntervalUnit = "day"
	IntervalWeek  IntervalUnit = "week"
	IntervalMonth IntervalUnit = "month"
	IntervalYear  IntervalUnit = "year"
)

)
)

// ConsentScope is part of the customer-approved recurrence policy. TenantID is
// always derived from the Pricing-owned subscription and is never accepted
// from this policy payload.
type ConsentScope struct {
	MarketID string `json:"market_id"`
	Locale   string `json:"locale"`
	Purpose  string `json:"purpose"`
}

func (s ConsentScope) validate() bool {
	return consentMarketPattern.MatchString(s.MarketID) &&
		consentLocalePattern.MatchString(s.Locale) &&
		s.Purpose == ConsentPurposeRecurringServiceFulfillment
}

// RecurrencePolicy is an immutable, explicitly versioned customer-approved
// schedule policy. It contains no implicit timezone, consent, retry, or
// fulfillment defaults.
type RecurrencePolicy struct {
	Reference     string       `json:"reference"`
	Version       int          `json:"version"`
	IntervalUnit  IntervalUnit `json:"interval_unit"`
	IntervalCount int          `json:"interval_count"`
	TimeZone      string       `json:"time_zone"`
	Consent       ConsentScope `json:"consent"`
	FulfillmentContextOrderID string `json:"fulfillment_context_order_id"`
	GeographyCatalogVersion string `json:"geography_catalog_version"`
}

func (p RecurrencePolicy) Validate() error {
	if strings.TrimSpace(p.Reference) == "" || len(p.Reference) > 120 ||
		p.Version < 1 || p.IntervalCount < 1 || !p.Consent.validate() {
		return ErrInvalidRecurrencePolicy
	}
	switch p.IntervalUnit {
	case IntervalDay, IntervalWeek, IntervalMonth, IntervalYear:
	default:
		return ErrInvalidRecurrencePolicy
	}
	if strings.TrimSpace(p.TimeZone) == "" {
		return ErrInvalidRecurrencePolicy
	}
	if _, err := time.LoadLocation(p.TimeZone); err != nil {
		return ErrInvalidRecurrencePolicy
	}
	return nil
}

// OccurrenceAt returns the ordinal-th occurrence after anchor. Calendar
// intervals are calculated from the original anchor to avoid month-end drift.
// The caller supplies the approved IANA timezone; no machine-local timezone is
// consulted.
func (p RecurrencePolicy) OccurrenceAt(anchor time.Time, ordinal int64) (time.Time, error) {
	if err := p.Validate(); err != nil || anchor.IsZero() || ordinal < 1 {
		return time.Time{}, ErrInvalidRecurrencePolicy
	}
	location, err := time.LoadLocation(p.TimeZone)
	if err != nil {
		return time.Time{}, ErrInvalidRecurrencePolicy
	}
	local := anchor.In(location)
	const maxInt64 = int64(1<<63 - 1)
	intervalCount := int64(p.IntervalCount)
	if intervalCount <= 0 || ordinal > maxInt64/intervalCount {
		return time.Time{}, ErrInvalidRecurrencePolicy
	}
	count := intervalCount * ordinal
	maxInt := int64(int(^uint(0) >> 1))
	monthOffset := int64(local.Month()) - 1
	canAddMonths := func(months int64) bool {
		if months < 0 || months > maxInt-monthOffset {
			return false
		}
		monthValue := monthOffset + months
		yearIncrement := monthValue / 12
		return int64(local.Year()) <= maxInt-yearIncrement
	}
	var target time.Time
	switch p.IntervalUnit {
	case IntervalDay:
		if count > maxInt {
			return time.Time{}, ErrInvalidRecurrencePolicy
		}
		target = local.AddDate(0, 0, int(count))
	case IntervalWeek:
		if count > maxInt/7 {
			return time.Time{}, ErrInvalidRecurrencePolicy
		}
		target = local.AddDate(0, 0, int(count*7))
	case IntervalMonth:
		if !canAddMonths(count) {
			return time.Time{}, ErrInvalidRecurrencePolicy
		}
		target = addMonthsClamped(local, int(count))
	case IntervalYear:
		if count > maxInt/12 {
			return time.Time{}, ErrInvalidRecurrencePolicy
		}
		months := count * 12
		if !canAddMonths(months) {
			return time.Time{}, ErrInvalidRecurrencePolicy
		}
		target = addMonthsClamped(local, int(months))
	default:
		return time.Time{}, ErrInvalidRecurrencePolicy
	}
	if !target.After(local) {
		return time.Time{}, ErrInvalidRecurrencePolicy
	}
	// AddDate and time.Date normalize nonexistent DST wall-clock times. Reject
	// that normalization rather than silently shifting the customer's schedule.
	if target.Year() == 0 || target.Month() == 0 {
		return time.Time{}, ErrInvalidRecurrencePolicy
	}
	check := time.Date(target.Year(), target.Month(), target.Day(), local.Hour(), local.Minute(), local.Second(), local.Nanosecond(), location)
	if check.Year() != target.Year() || check.Month() != target.Month() ||
		check.Day() != target.Day() || check.Hour() != local.Hour() ||
		check.Minute() != local.Minute() {
		return time.Time{}, ErrNonexistentLocalTime
	}
	return check.UTC(), nil
}

func addMonthsClamped(anchor time.Time, months int) time.Time {
	year := anchor.Year()
	month := int(anchor.Month()) - 1 + months
	year += month / 12
	month = month%12 + 1
	targetMonth := time.Month(month)
	lastDay := time.Date(year, targetMonth+1, 0, 0, 0, 0, 0, anchor.Location()).Day()
	day := anchor.Day()
	if day > lastDay {
		day = lastDay
	}
	return time.Date(year, targetMonth, day, anchor.Hour(), anchor.Minute(), anchor.Second(), anchor.Nanosecond(), anchor.Location())
}

// OccurrenceIdempotencyKey binds the subscription, immutable policy version,
// and exact UTC occurrence instant. It intentionally excludes mutable worker
// state and retry attempt numbers.
func OccurrenceIdempotencyKey(subscriptionID string, policy RecurrencePolicy, scheduledAt time.Time) (string, error) {
	if strings.TrimSpace(subscriptionID) == "" || scheduledAt.IsZero() {
		return "", ErrInvalidRecurrencePolicy
	}
	if err := policy.Validate(); err != nil {
		return "", err
	}
	payload := fmt.Sprintf("%s\x00%s\x00%d\x00%s",
		subscriptionID, policy.Reference, policy.Version,
		scheduledAt.UTC().Format(time.RFC3339Nano))
	sum := sha256.Sum256([]byte(payload))
	return "growth-occurrence:" + hex.EncodeToString(sum[:]), nil
}
