package reviews

import (
	"errors"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

var (
	ErrInvalidPolicy          = errors.New("invalid review policy")
	ErrInvalidRating          = errors.New("rating is outside the configured range")
	ErrReviewTextTooLong      = errors.New("review text exceeds the configured limit")
	ErrInvalidEvidenceRef     = errors.New("review evidence reference is invalid")
	ErrTooManyEvidenceRefs    = errors.New("review has too many evidence references")
	ErrUnsupportedDimension   = errors.New("review dimension is not supported by policy")
	ErrDuplicateReviewDimension = errors.New("review contains duplicate normalized dimensions")
	ErrReviewWindowClosed     = errors.New("review submission window has closed")
	ErrInvalidReviewText      = errors.New("review text is not valid UTF-8")
)

const (
	OrderStateConfirmed     = "CONFIRMED"
	OrderStateAutoConfirmed = "AUTO_CONFIRMED"
	OrderStateDisputed      = "DISPUTED"
	OrderStateResolved      = "RESOLVED"
	OrderStateSettled       = "SETTLED"

	ModerationPending  = "pending"
	ModerationApproved = "approved"
	ModerationHidden   = "hidden"
	ModerationRejected = "rejected"

	PublicationPendingPair = "pending_pair"
	PublicationPublished   = "published"
	PublicationWithdrawn   = "withdrawn"
)

var evidenceReferencePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{7,199}$`)
var dimensionPattern = regexp.MustCompile(`^[a-z][a-z0-9_]{1,63}$`)

// Policy contains the bounded, versioned review rules used for a submission.
// A nil ReviewWindowDays means there is no expiry window; expiry is never
// inferred from order age.
type Policy struct {
	Version              string
	MinRating            int
	MaxRating            int
	MaxTextRunes         int
	MaxEvidenceRefs      int
	MaxEvidenceRefLength int
	SupportedDimensions  map[string]struct{}
	ReviewWindowDays     *int
}

func DefaultPolicy() Policy {
	return Policy{
		Version:              "order-review-v1",
		MinRating:            1,
		MaxRating:            5,
		MaxTextRunes:         4000,
		MaxEvidenceRefs:      5,
		MaxEvidenceRefLength: 200,
		SupportedDimensions:  map[string]struct{}{},
	}
}

func (p Policy) Validate() error {
	if strings.TrimSpace(p.Version)=="" || len(p.Version)>80 {
		return ErrInvalidPolicy
	}
	if p.MinRating < 1 || p.MaxRating > 5 || p.MinRating > p.MaxRating {
		return ErrInvalidPolicy
	}
	if p.MaxTextRunes < 0 || p.MaxEvidenceRefs < 0 || p.MaxEvidenceRefLength < 8 || p.MaxEvidenceRefLength > 200 {
		return ErrInvalidPolicy
	}
	for dimension := range p.SupportedDimensions {
		if !dimensionPattern.MatchString(dimension) {
			return ErrInvalidPolicy
		}
	}
	if p.ReviewWindowDays != nil && *p.ReviewWindowDays <= 0 {
		return ErrInvalidPolicy
	}
	return nil
}

type Submission struct {
	Rating       int            `json:"rating"`
	Text         string         `json:"text,omitempty"`
	Dimensions   map[string]int `json:"dimensions,omitempty"`
	EvidenceRefs []string       `json:"evidence_refs,omitempty"`
}

func (p Policy) NormalizeStrict(input Submission) (Submission,error) {
	input.Text=strings.TrimSpace(input.Text)
	if input.Dimensions==nil { input.Dimensions=map[string]int{} }
	if input.Dimensions!=nil {
		dimensions:=make(map[string]int,len(input.Dimensions))
		for key,value:=range input.Dimensions {
			normalized:=strings.TrimSpace(key)
			if _,exists:=dimensions[normalized];exists { return Submission{},ErrDuplicateReviewDimension }
			dimensions[normalized]=value
		}
		input.Dimensions=dimensions
	}
	refs:=make([]string,0,len(input.EvidenceRefs))
	for _,ref:=range input.EvidenceRefs { refs=append(refs,strings.TrimSpace(ref)) }
	sort.Strings(refs)
	input.EvidenceRefs=refs
	return input,nil
}

func (p Policy) Normalize(input Submission) Submission {
	input.Text = strings.TrimSpace(input.Text)
	if input.Dimensions != nil {
		dimensions := make(map[string]int, len(input.Dimensions))
		for key, value := range input.Dimensions {
			dimensions[strings.TrimSpace(key)] = value
		}
		input.Dimensions = dimensions
	}
	refs := make([]string, 0, len(input.EvidenceRefs))
	for _, ref := range input.EvidenceRefs {
		refs = append(refs, strings.TrimSpace(ref))
	}
	sort.Strings(refs)
	input.EvidenceRefs = refs
	return input
}

func (p Policy) ValidateSubmission(input Submission, completedAt, now time.Time) error {
	if err := p.Validate(); err != nil {
		return err
	}
	if input.Rating < p.MinRating || input.Rating > p.MaxRating {
		return ErrInvalidRating
	}
	if !utf8.ValidString(input.Text) {
		return ErrInvalidReviewText
	}
	if utf8.RuneCountInString(strings.TrimSpace(input.Text)) > p.MaxTextRunes {
		return ErrReviewTextTooLong
	}
	if len(input.EvidenceRefs) > p.MaxEvidenceRefs {
		return ErrTooManyEvidenceRefs
	}
	seenRefs := make(map[string]struct{}, len(input.EvidenceRefs))
	for _, raw := range input.EvidenceRefs {
		ref := strings.TrimSpace(raw)
		if len(ref) < 8 || len(ref) > p.MaxEvidenceRefLength || !evidenceReferencePattern.MatchString(ref) {
			return ErrInvalidEvidenceRef
		}
		if _, exists := seenRefs[ref]; exists {
			return ErrInvalidEvidenceRef
		}
		seenRefs[ref] = struct{}{}
	}
	for dimension, rating := range input.Dimensions {
		if _, ok := p.SupportedDimensions[strings.TrimSpace(dimension)]; !ok {
			return ErrUnsupportedDimension
		}
		if rating < p.MinRating || rating > p.MaxRating {
			return ErrInvalidRating
		}
	}
	if p.ReviewWindowDays != nil {
		if completedAt.IsZero() || now.After(completedAt.Add(time.Duration(*p.ReviewWindowDays)*24*time.Hour)) {
			return ErrReviewWindowClosed
		}
	}
	return nil
}

func IsCompletedOrderState(state string) bool {
	switch state {
	case OrderStateConfirmed, OrderStateAutoConfirmed, OrderStateSettled, OrderStateDisputed, OrderStateResolved:
		return true
	default:
		return false
	}
}

type ReviewState struct {
	Exists            bool
	ModerationStatus  string
	PublicationStatus string
}

func CanPublishPair(customer, professional ReviewState, orderState string) bool {
	if !customer.Exists || !professional.Exists || !IsCompletedOrderState(orderState) || orderState == OrderStateDisputed {
		return false
	}
	if customer.ModerationStatus != ModerationApproved || professional.ModerationStatus != ModerationApproved {
		return false
	}
	return customer.PublicationStatus != PublicationWithdrawn &&
		professional.PublicationStatus != PublicationWithdrawn
}

func IsPairPublic(customer, professional ReviewState, orderState string) bool {
	return CanPublishPair(customer, professional, orderState) &&
		customer.PublicationStatus == PublicationPublished &&
		professional.PublicationStatus == PublicationPublished
}
