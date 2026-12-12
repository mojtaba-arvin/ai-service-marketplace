package financerules

import (
	"errors"
	"math"
	"testing"
	"time"
)

func approvedRule() Rule {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	approved := now.Add(-time.Hour)
	return Rule{
		ID: "commission-om-v1", Version: 1, MarketID: "OM", Currency: "OMR",
		Kind: Commission, ValueClass: Cash, Status: StatusActive,
		Basis: Percentage, Rate: 1250, Rounding: HalfUp, EffectiveFrom: now,
		Priority: 10, Provenance: "approved configuration", ApprovalID: "approval-1", ApprovedAt: &approved,
	}
}

func TestCalculateIntegerMinorUnitsAndRounding(t *testing.T) {
	r := approvedRule()
	at := r.EffectiveFrom.Add(time.Hour)
	cases := []struct{ basis, want int64 }{{1000, 125}, {1004, 126}, {0, 0}}
	for _, tc := range cases {
		got, err := Calculate(r, Input{MarketID: "OM", Currency: "OMR", At: at, BasisMinor: tc.basis, SourceID: "order-1"})
		if err != nil || got.AmountMinor != tc.want { t.Fatalf("basis %d: got %d err %v", tc.basis, got.AmountMinor, err) }
		if got.PreviewOnly { t.Fatal("active rule must not be marked preview-only") }
	}
}

func TestCalculateCapsFloorsAndFixedMinor(t *testing.T) {
	r := approvedRule()
	floor, maximum := int64(50), int64(80)
	r.MinimumMinor, r.MaximumMinor = &floor, &maximum
	got, err := Calculate(r, Input{MarketID: "OM", Currency: "OMR", At: r.EffectiveFrom, BasisMinor: 10000, SourceID: "order"})
	if err != nil || got.AmountMinor != 80 { t.Fatalf("cap result=%+v err=%v", got, err) }
	r.Basis, r.Rate = FixedMinor, 17
	got, err = Calculate(r, Input{MarketID: "OM", Currency: "OMR", At: r.EffectiveFrom, BasisMinor: 0, SourceID: "order"})
	if err != nil || got.AmountMinor != 50 { t.Fatalf("floor result=%+v err=%v", got, err) }
}

func TestResolveEffectiveDateAndPrecedence(t *testing.T) {
	a := approvedRule()
	b := a
	b.ID, b.Version, b.Priority = "commission-om-v2", 2, 20
	b.EffectiveFrom = a.EffectiveFrom.Add(24 * time.Hour)
	at := a.EffectiveFrom.Add(12 * time.Hour)
	got, err := Resolve([]Rule{b, a}, "OM", "OMR", at)
	if err != nil || got.ID != a.ID { t.Fatalf("historical resolve=%+v err=%v", got, err) }
	at = b.EffectiveFrom
	got, err = Resolve([]Rule{a, b}, "OM", "OMR", at)
	if err != nil || got.ID != b.ID { t.Fatalf("new resolve=%+v err=%v", got, err) }
}

func TestResolveFailsClosedForMarketCurrencyAndAmbiguousPriority(t *testing.T) {
	a := approvedRule()
	if _, err := Resolve([]Rule{a}, "DE", "OMR", a.EffectiveFrom); !errors.Is(err, ErrNoApplicableRule) { t.Fatalf("market isolation: %v", err) }
	if _, err := Resolve([]Rule{a}, "OM", "EUR", a.EffectiveFrom); !errors.Is(err, ErrNoApplicableRule) { t.Fatalf("currency isolation: %v", err) }
	b := a
	b.ID = "other-rule"
	if _, err := Resolve([]Rule{a, b}, "OM", "OMR", a.EffectiveFrom); !errors.Is(err, ErrAmbiguousRule) { t.Fatalf("precedence tie: %v", err) }
}

func TestCalculateRequiresApprovedExplicitProvenanceAndExactScope(t *testing.T) {
	r := approvedRule()
	r.ApprovedAt = nil
	if err := Validate(r); !errors.Is(err, ErrInvalidRule) { t.Fatalf("unapproved active rule: %v", err) }
	r = approvedRule()
	for _, in := range []Input{
		{MarketID: "DE", Currency: "OMR", At: r.EffectiveFrom, SourceID: "x"},
		{MarketID: "OM", Currency: "EUR", At: r.EffectiveFrom, SourceID: "x"},
		{MarketID: "OM", Currency: "OMR", At: r.EffectiveFrom, SourceID: ""},
	} {
		if _, err := Calculate(r, in); !errors.Is(err, ErrInvalidInput) { t.Fatalf("invalid input accepted: %v", err) }
	}
}

func TestCalculateRejectsOverflowAndDoesNotInventPercentageCap(t *testing.T) {
	r := approvedRule()
	r.Rate = 10000
	if _, err := Calculate(r, Input{MarketID: "OM", Currency: "OMR", At: r.EffectiveFrom, BasisMinor: math.MaxInt64, SourceID: "order"}); err != nil {
		t.Fatalf("100 percent of MaxInt64 should fit: %v", err)
	}
	r.Rate = 10001
	got, err := Calculate(r, Input{MarketID: "OM", Currency: "OMR", At: r.EffectiveFrom, BasisMinor: 10000, SourceID: "order"})
	if err != nil || got.AmountMinor != 10001 { t.Fatalf("adopter-supplied >100%% basis-point rate: %+v %v", got, err) }
	r.Rate = math.MaxInt64
	if _, err := Calculate(r, Input{MarketID: "OM", Currency: "OMR", At: r.EffectiveFrom, BasisMinor: math.MaxInt64, SourceID: "order"}); !errors.Is(err, ErrOverflow) {
		t.Fatalf("overflow was not rejected: %v", err)
	}
}

func TestResolveOnlySelectsActiveApprovedRules(t *testing.T) {
	active := approvedRule()
	draft := active
	draft.ID, draft.Status, draft.ApprovalID, draft.ApprovedAt, draft.Priority = "draft", StatusDraft, "", nil, 100
	scheduled := active
	scheduled.ID, scheduled.Status, scheduled.Priority = "scheduled", StatusScheduled, 90
	retired := active
	retired.ID, retired.Status, retired.Priority = "retired", StatusRetired, 80
	got, err := Resolve([]Rule{draft, scheduled, retired, active}, "OM", "OMR", active.EffectiveFrom)
	if err != nil || got.ID != active.ID { t.Fatalf("non-active rule resolved: %+v %v", got, err) }
}

func TestDraftCanBePreviewedButNeverResolved(t *testing.T) {
	r := approvedRule()
	r.Status, r.ApprovalID, r.ApprovedAt = StatusDraft, "", nil
	got, err := Calculate(r, Input{MarketID: "OM", Currency: "OMR", At: r.EffectiveFrom, BasisMinor: 10000, SourceID: "preview"})
	if err != nil || !got.PreviewOnly { t.Fatalf("draft preview failed or was not marked: %+v %v", got, err) }
	if _, err := Resolve([]Rule{r}, "OM", "OMR", r.EffectiveFrom); !errors.Is(err, ErrNoApplicableRule) {
		t.Fatalf("draft rule became active: %v", err)
	}
}

func TestAllRuleKindsAndValueClassesAreExplicit(t *testing.T) {
	for _, kind := range []Kind{Commission, Reward, Penalty, Coupon, Credit} {
		for _, class := range []ValueClass{Cash, NonCashEntitlement} {
			r := approvedRule()
			r.Kind, r.ValueClass = kind, class
			if err := Validate(r); err != nil { t.Fatalf("kind %s class %s: %v", kind, class, err) }
		}
	}
}

func TestApplicationHashIncludesRuleSnapshotAndInput(t *testing.T) {
	r := approvedRule()
	input := Input{MarketID: "OM", Currency: "OMR", At: r.EffectiveFrom, BasisMinor: 12345, SourceID: "order-1"}
	a, err := Calculate(r, input)
	if err != nil { t.Fatal(err) }
	b, err := Calculate(r, input)
	if err != nil { t.Fatal(err) }
	if a.InputHash == "" || a.InputHash != b.InputHash || a.ApplicationHash == "" || a.ApplicationHash != b.ApplicationHash ||
		string(a.RuleSnapshot) != string(b.RuleSnapshot) { t.Fatalf("unstable provenance: %+v %+v", a, b) }
	r.Version++
	c, err := Calculate(r, input)
	if err != nil { t.Fatal(err) }
	if c.InputHash != a.InputHash || c.ApplicationHash == a.ApplicationHash {
		t.Fatalf("rule version must change application fingerprint: %+v %+v", a, c)
	}
}

func TestInputHashNormalizesEquivalentInstantsToUTC(t *testing.T) {
	r := approvedRule()
	utc := r.EffectiveFrom.Add(time.Hour)
	offset := utc.In(time.FixedZone("equivalent", 3600))
	a, err := Calculate(r, Input{MarketID: "OM", Currency: "OMR", At: utc, SourceID: "order", BasisMinor: 100})
	if err != nil { t.Fatal(err) }
	b, err := Calculate(r, Input{MarketID: "OM", Currency: "OMR", At: offset, SourceID: "order", BasisMinor: 100})
	if err != nil { t.Fatal(err) }
	if a.InputHash != b.InputHash || a.ApplicationHash != b.ApplicationHash {
		t.Fatalf("equivalent instants produced different hashes: %s %s", a.InputHash, b.InputHash)
	}
}


func TestValidateRejectsApprovalAfterEffectiveStart(t *testing.T) {
	r := approvedRule()
	approvedAfterStart := r.EffectiveFrom.Add(time.Minute)
	r.ApprovedAt = &approvedAfterStart
	if err := Validate(r); !errors.Is(err, ErrInvalidRule) {
		t.Fatalf("retroactive approval was accepted: %v", err)
	}
}

func TestEntitlementExpiryPolicyRequiresExplicitSafeNonCashConfiguration(t *testing.T) {
	legacy:=approvedRule()
	legacy.ValueClass=NonCashEntitlement
	if err:=Validate(legacy);err!=nil{t.Fatalf("legacy non-cash rule must retain no-expiry compatibility: %v",err)}
	if err:=ValidateForAuthoring(legacy);!errors.Is(err,ErrInvalidRule){t.Fatalf("new non-cash rule accepted implicit expiry: %v",err)}

	none:=legacy
	none.EntitlementExpiryPolicy=EntitlementExpiryNone
	if err:=ValidateForAuthoring(none);err!=nil{t.Fatalf("explicit no-expiry policy rejected: %v",err)}

	seconds:=int64(3600)
	duration:=legacy
	duration.EntitlementExpiryPolicy=EntitlementExpiryAfterDuration
	duration.EntitlementExpiryDurationSeconds=&seconds
	if err:=ValidateForAuthoring(duration);err!=nil{t.Fatalf("valid duration policy rejected: %v",err)}

	zero:=int64(0)
	negative:=int64(-1)
	tooLarge:=MaxEntitlementExpiryDurationSeconds+1
	for _,invalid:=range []Rule{
		func()Rule{r:=duration;r.EntitlementExpiryDurationSeconds=nil;return r}(),
		func()Rule{r:=duration;r.EntitlementExpiryDurationSeconds=&zero;return r}(),
		func()Rule{r:=duration;r.EntitlementExpiryDurationSeconds=&negative;return r}(),
		func()Rule{r:=duration;r.EntitlementExpiryDurationSeconds=&tooLarge;return r}(),
		func()Rule{r:=none;r.EntitlementExpiryDurationSeconds=&seconds;return r}(),
		func()Rule{r:=legacy;r.EntitlementExpiryPolicy=EntitlementExpiryPolicy("unknown");return r}(),
	}{
		if err:=ValidateForAuthoring(invalid);!errors.Is(err,ErrInvalidRule){t.Fatalf("invalid expiry policy accepted: %+v err=%v",invalid,err)}
	}
	cash:=approvedRule()
	cash.EntitlementExpiryPolicy=EntitlementExpiryNone
	if err:=Validate(cash);!errors.Is(err,ErrInvalidRule){t.Fatalf("cash rule accepted entitlement expiry: %v",err)}
}

func TestEntitlementExpiryPolicyIsPartOfApplicationFingerprint(t *testing.T) {
	none:=approvedRule()
	none.ValueClass=NonCashEntitlement
	none.EntitlementExpiryPolicy=EntitlementExpiryNone
	seconds:=int64(86400)
	duration:=none
	duration.EntitlementExpiryPolicy=EntitlementExpiryAfterDuration
	duration.EntitlementExpiryDurationSeconds=&seconds
	input:=Input{MarketID:"OM",Currency:"OMR",At:none.EffectiveFrom,BasisMinor:12345,SourceID:"order-expiry"}
	a,err:=Calculate(none,input)
	if err!=nil{t.Fatal(err)}
	b,err:=Calculate(duration,input)
	if err!=nil{t.Fatal(err)}
	if a.ApplicationHash==b.ApplicationHash||string(a.RuleSnapshot)==string(b.RuleSnapshot){
		t.Fatal("expiry policy must change immutable rule snapshot and application fingerprint")
	}
}
