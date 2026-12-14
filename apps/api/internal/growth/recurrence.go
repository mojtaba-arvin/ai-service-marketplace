package growth

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	_ "time/tzdata"
)

type IntervalUnit string

const (
	IntervalDay   IntervalUnit = "day"
	IntervalWeek  IntervalUnit = "week"
	IntervalMonth IntervalUnit = "month"
	IntervalYear  IntervalUnit = "year"
)

var (
	ErrInvalidRecurrencePolicy = errors.New("invalid recurrence policy")
	ErrInvalidOccurrence       = errors.New("invalid recurrence occurrence")
	ErrNonexistentLocalTime    = errors.New("recurrence resolves to a nonexistent local time")
)

// RecurrencePolicy is an explicit, immutable scheduling rule. Reference and
// Version identify the approved policy snapshot; TimeZone is required and has
// no server/default-locale fallback.
type RecurrencePolicy struct {
	Reference     string       `json:"reference"`
	Version       int          `json:"version"`
	IntervalUnit  IntervalUnit `json:"interval_unit"`
	IntervalCount int          `json:"interval_count"`
	TimeZone      string       `json:"time_zone"`
}

func (p RecurrencePolicy) Validate() error {
	if strings.TrimSpace(p.Reference) == "" || p.Reference != strings.TrimSpace(p.Reference) ||
		p.Version < 1 || p.IntervalCount < 1 ||
		strings.TrimSpace(p.TimeZone) == "" || p.TimeZone != strings.TrimSpace(p.TimeZone) {
		return ErrInvalidRecurrencePolicy
	}
	switch p.IntervalUnit {
	case IntervalDay, IntervalWeek, IntervalMonth, IntervalYear:
	default:
		return fmt.Errorf("%w: unsupported interval unit %q", ErrInvalidRecurrencePolicy, p.IntervalUnit)
	}
	if _, err := time.LoadLocation(p.TimeZone); err != nil {
		return fmt.Errorf("%w: time zone: %v", ErrInvalidRecurrencePolicy, err)
	}
	return nil
}

// OccurrenceAt returns the ordinal occurrence after anchor (ordinal starts at
// one). Calendar units preserve the anchor's local wall-clock time and clamp
// month-end/leap-day dates instead of allowing Go's AddDate normalization to
// drift into the following month. The result is returned as UTC.
func (p RecurrencePolicy) OccurrenceAt(anchor time.Time, ordinal uint64) (time.Time, error) {
	if err := p.Validate(); err != nil {
		return time.Time{}, err
	}
	if anchor.IsZero() || ordinal == 0 {
		return time.Time{}, ErrInvalidOccurrence
	}
	maxInt := uint64(math.MaxInt)
	count := uint64(p.IntervalCount)
	if ordinal > maxInt/count {
		return time.Time{}, ErrInvalidOccurrence
	}
	steps := int(ordinal * count)
	location, err := time.LoadLocation(p.TimeZone)
	if err != nil {
		return time.Time{}, fmt.Errorf("%w: time zone: %v", ErrInvalidRecurrencePolicy, err)
	}
	localAnchor := anchor.In(location)

	var occurrence time.Time
	switch p.IntervalUnit {
	case IntervalDay:
		occurrence = localAnchor.AddDate(0, 0, steps)
	case IntervalWeek:
		if steps > math.MaxInt/7 {
			return time.Time{}, ErrInvalidOccurrence
		}
		occurrence = localAnchor.AddDate(0, 0, steps*7)
	case IntervalMonth:
		occurrence, err = addMonthsClamped(localAnchor, steps)
	case IntervalYear:
		occurrence, err = addYearsClamped(localAnchor, steps)
	}
	if err != nil {
		return time.Time{}, err
	}
	if !sameWallClock(localAnchor, occurrence) {
		return time.Time{}, ErrNonexistentLocalTime
	}
	return occurrence.UTC(), nil
}

// OccurrenceIdempotencyKey binds one scheduled instant to one subscription
// and immutable policy version. It is safe for the Orders idempotency column.
func OccurrenceIdempotencyKey(subscriptionID string, policy RecurrencePolicy, scheduledAt time.Time) (string, error) {
	subscriptionID = strings.TrimSpace(subscriptionID)
	if subscriptionID == "" || scheduledAt.IsZero() {
		return "", ErrInvalidOccurrence
	}
	if err := policy.Validate(); err != nil {
		return "", err
	}
	payload := strings.Join([]string{
		subscriptionID,
		policy.Reference,
		fmt.Sprint(policy.Version),
		scheduledAt.UTC().Format(time.RFC3339Nano),
	}, "\x00")
	sum := sha256.Sum256([]byte(payload))
	return "growth-occurrence:" + hex.EncodeToString(sum[:]), nil
}

func addMonthsClamped(anchor time.Time, months int) (time.Time, error) {
	year, month, day := anchor.Date()
	baseMonth := int(month) - 1
	if months > math.MaxInt-baseMonth {
		return time.Time{}, ErrInvalidOccurrence
	}
	totalMonths := baseMonth + months
	yearsToAdd := totalMonths / 12
	if year > math.MaxInt-yearsToAdd {
		return time.Time{}, ErrInvalidOccurrence
	}
	targetYear := year + yearsToAdd
	monthValue := time.Month(totalMonths%12 + 1)
	lastDay := time.Date(targetYear, monthValue+1, 0, 0, 0, 0, 0, anchor.Location()).Day()
	if day > lastDay {
		day = lastDay
	}
	return localDateTime(anchor, targetYear, monthValue, day)
}

func addYearsClamped(anchor time.Time, years int) (time.Time, error) {
	year, month, day := anchor.Date()
	if years > 0 && year > math.MaxInt-years {
		return time.Time{}, ErrInvalidOccurrence
	}
	targetYear := year + years
	lastDay := time.Date(targetYear, month+1, 0, 0, 0, 0, 0, anchor.Location()).Day()
	if day > lastDay {
		day = lastDay
	}
	return localDateTime(anchor, targetYear, month, day)
}

func localDateTime(anchor time.Time, year int, month time.Month, day int) (time.Time, error) {
	candidate := time.Date(year, month, day, anchor.Hour(), anchor.Minute(), anchor.Second(), anchor.Nanosecond(), anchor.Location())
	if !sameWallClock(anchor, candidate) || candidate.Year() != year || candidate.Month() != month || candidate.Day() != day {
		return time.Time{}, ErrNonexistentLocalTime
	}
	return candidate, nil
}

func sameWallClock(anchor, candidate time.Time) bool {
	return anchor.Hour() == candidate.Hour() &&
		anchor.Minute() == candidate.Minute() &&
		anchor.Second() == candidate.Second() &&
		anchor.Nanosecond() == candidate.Nanosecond()
}
