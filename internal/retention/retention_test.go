package retention

import (
	"testing"
	"time"

	"github.com/nineteen1026-pixel/logspine/internal/clock"
	"github.com/nineteen1026-pixel/logspine/internal/errs"
)

func seg(base, end uint64, bytes int64, createdNano int64, sealed bool) SegmentInfo {
	return SegmentInfo{BaseOffset: base, EndOffset: end, Bytes: bytes, CreatedUnixNano: createdNano, Sealed: sealed}
}

func TestSegmentInfoAge(t *testing.T) {
	c := clock.NewManualEpoch()

	zero := SegmentInfo{}
	if got := zero.Age(c); got != 0 {
		t.Fatalf("Age with zero CreatedUnixNano = %v, want 0", got)
	}

	created := seg(0, 1, 10, clock.UnixNano(c.Now()), true)
	c.Advance(time.Hour)
	if got := created.Age(c); got != time.Hour {
		t.Fatalf("Age = %v, want 1h", got)
	}
}

func TestDefaultPolicy(t *testing.T) {
	p := DefaultPolicy()
	if p.MaxBytes != 1<<30 || p.MaxAge != 168*time.Hour || p.MaxSegments != 128 || p.MinSegments != 1 {
		t.Fatalf("unexpected default policy: %+v", p)
	}
	if err := p.Validate(); err != nil {
		t.Fatalf("default policy should validate: %v", err)
	}
}

func TestPolicyValidate(t *testing.T) {
	cases := []struct {
		name string
		p    Policy
		ok   bool
	}{
		{"default", DefaultPolicy(), true},
		{"negative bytes", Policy{MaxBytes: -1, MinSegments: 1}, false},
		{"negative age", Policy{MaxAge: -time.Second, MinSegments: 1}, false},
		{"negative segments", Policy{MaxSegments: -1, MinSegments: 1}, false},
		{"zero min segments", Policy{MinSegments: 0}, false},
		{"max below min", Policy{MaxSegments: 2, MinSegments: 5}, false},
		{"max zero (unbounded) with min set", Policy{MaxSegments: 0, MinSegments: 5}, true},
		{"max equal min", Policy{MaxSegments: 3, MinSegments: 3}, true},
	}
	for _, tc := range cases {
		err := tc.p.Validate()
		if tc.ok && err != nil {
			t.Errorf("%s: expected valid, got %v", tc.name, err)
		}
		if !tc.ok {
			if err == nil {
				t.Errorf("%s: expected error, got nil", tc.name)
			} else if errs.KindOf(err) != errs.KindInvalid {
				t.Errorf("%s: expected KindInvalid, got %v", tc.name, errs.KindOf(err))
			}
		}
	}
}

func TestComputeInvalidPolicyKeepsEverything(t *testing.T) {
	c := clock.NewManualEpoch()
	segs := []SegmentInfo{
		seg(0, 10, 100, clock.UnixNano(c.Now()), true),
		seg(10, 20, 100, clock.UnixNano(c.Now()), true),
	}
	plan := Compute(Policy{MinSegments: 0}, segs, 20, c)
	if !plan.Empty() {
		t.Fatalf("invalid policy must not delete anything, got %+v", plan.Delete)
	}
	if len(plan.Keep) != 2 {
		t.Fatalf("expected both segments kept, got %d", len(plan.Keep))
	}
}

func TestComputeDoesNotMutateInput(t *testing.T) {
	c := clock.NewManualEpoch()
	segs := []SegmentInfo{
		seg(20, 30, 10, clock.UnixNano(c.Now()), true),
		seg(0, 10, 10, clock.UnixNano(c.Now()), true),
		seg(10, 20, 10, clock.UnixNano(c.Now()), true),
	}
	original := append([]SegmentInfo(nil), segs...)

	_ = Compute(DefaultPolicy(), segs, 100, c)

	for i := range segs {
		if segs[i] != original[i] {
			t.Fatalf("Compute mutated caller slice at index %d", i)
		}
	}
}

func TestComputeSizeEviction(t *testing.T) {
	c := clock.NewManualEpoch()
	segs := []SegmentInfo{
		seg(0, 10, 50, clock.UnixNano(c.Now()), true),
		seg(10, 20, 50, clock.UnixNano(c.Now()), true),
		seg(20, 30, 50, clock.UnixNano(c.Now()), true),
	}
	p := Policy{MaxBytes: 120, MinSegments: 1}
	plan := Compute(p, segs, 100, c)

	if len(plan.Delete) != 1 || plan.Delete[0].BaseOffset != 0 {
		t.Fatalf("expected oldest segment deleted for size, got %+v", plan.Delete)
	}
	if plan.Reasons[0] != "size" {
		t.Fatalf("expected size reason, got %q", plan.Reasons[0])
	}
	if plan.ReclaimedBytes != 50 {
		t.Fatalf("expected 50 bytes reclaimed, got %d", plan.ReclaimedBytes)
	}
	if len(plan.Keep) != 2 {
		t.Fatalf("expected 2 segments kept, got %d", len(plan.Keep))
	}
}

func TestComputeAgeEviction(t *testing.T) {
	c := clock.NewManualEpoch()
	old := seg(0, 10, 10, clock.UnixNano(c.Now()), true)
	c.Advance(2 * time.Hour)
	fresh := seg(10, 20, 10, clock.UnixNano(c.Now()), true)

	p := Policy{MaxAge: time.Hour, MinSegments: 1}
	plan := Compute(p, []SegmentInfo{old, fresh}, 100, c)

	if len(plan.Delete) != 1 || plan.Delete[0].BaseOffset != 0 {
		t.Fatalf("expected only the old segment deleted, got %+v", plan.Delete)
	}
	if plan.Reasons[0] != "age" {
		t.Fatalf("expected age reason, got %q", plan.Reasons[0])
	}
}

func TestComputeCountEviction(t *testing.T) {
	c := clock.NewManualEpoch()
	segs := []SegmentInfo{
		seg(0, 10, 1, clock.UnixNano(c.Now()), true),
		seg(10, 20, 1, clock.UnixNano(c.Now()), true),
		seg(20, 30, 1, clock.UnixNano(c.Now()), true),
	}
	p := Policy{MaxSegments: 2, MinSegments: 1}
	plan := Compute(p, segs, 100, c)

	if len(plan.Delete) != 1 || plan.Delete[0].BaseOffset != 0 {
		t.Fatalf("expected oldest segment deleted for count, got %+v", plan.Delete)
	}
	if plan.Reasons[0] != "count" {
		t.Fatalf("expected count reason, got %q", plan.Reasons[0])
	}
	if len(plan.Keep) != 2 {
		t.Fatalf("expected 2 segments kept, got %d", len(plan.Keep))
	}
}

func TestComputeSafeOffsetProtectsSegment(t *testing.T) {
	c := clock.NewManualEpoch()
	segs := []SegmentInfo{
		seg(0, 10, 1000, clock.UnixNano(c.Now()), true),
		seg(10, 20, 1000, clock.UnixNano(c.Now()), true),
	}
	// safeOffset sits inside the first segment's range, so it must never
	// be deleted even though the size limit is exceeded.
	p := Policy{MaxBytes: 100, MinSegments: 1}
	plan := Compute(p, segs, 5, c)

	if !plan.Empty() {
		t.Fatalf("expected nothing deleted below safeOffset, got %+v", plan.Delete)
	}
	if len(plan.Keep) != 2 {
		t.Fatalf("expected both segments kept, got %d", len(plan.Keep))
	}
}

func TestComputeActiveSegmentNeverDeleted(t *testing.T) {
	c := clock.NewManualEpoch()
	segs := []SegmentInfo{
		seg(0, 10, 1000, clock.UnixNano(c.Now()), false), // active, unsealed
	}
	p := Policy{MaxBytes: 1, MinSegments: 1}
	plan := Compute(p, segs, 100, c)

	if !plan.Empty() {
		t.Fatalf("active segment must never be deleted, got %+v", plan.Delete)
	}
}

func TestComputeMinSegmentsFloor(t *testing.T) {
	c := clock.NewManualEpoch()
	segs := []SegmentInfo{
		seg(0, 10, 1000, clock.UnixNano(c.Now()), true),
		seg(10, 20, 1000, clock.UnixNano(c.Now()), true),
	}
	// Both segments are over every soft limit, but MinSegments requires
	// at least one to always survive.
	p := Policy{MaxBytes: 1, MaxAge: time.Nanosecond, MaxSegments: 1, MinSegments: 2}
	plan := Compute(p, segs, 100, c)

	if !plan.Empty() {
		t.Fatalf("MinSegments floor must block all deletion, got %+v", plan.Delete)
	}
	if len(plan.Keep) != 2 {
		t.Fatalf("expected both segments kept, got %d", len(plan.Keep))
	}
}

func TestComputeStopsAtMinSegmentsPartway(t *testing.T) {
	c := clock.NewManualEpoch()
	segs := []SegmentInfo{
		seg(0, 10, 1000, clock.UnixNano(c.Now()), true),
		seg(10, 20, 1000, clock.UnixNano(c.Now()), true),
		seg(20, 30, 1000, clock.UnixNano(c.Now()), true),
	}
	// All three are oversized, but only one deletion is allowed before
	// hitting the MinSegments floor of 2.
	p := Policy{MaxBytes: 100, MinSegments: 2}
	plan := Compute(p, segs, 100, c)

	if len(plan.Delete) != 1 || plan.Delete[0].BaseOffset != 0 {
		t.Fatalf("expected exactly the oldest segment deleted, got %+v", plan.Delete)
	}
	if len(plan.Keep) != 2 {
		t.Fatalf("expected 2 segments kept, got %d", len(plan.Keep))
	}
}

func TestComputeEmptyInput(t *testing.T) {
	c := clock.NewManualEpoch()
	plan := Compute(DefaultPolicy(), nil, 0, c)
	if !plan.Empty() || len(plan.Keep) != 0 {
		t.Fatalf("expected an empty plan for empty input, got %+v", plan)
	}
}

func TestPlanEmpty(t *testing.T) {
	var p Plan
	if !p.Empty() {
		t.Fatalf("zero value Plan should be empty")
	}
	p.Delete = append(p.Delete, SegmentInfo{})
	if p.Empty() {
		t.Fatalf("Plan with deletions should not be empty")
	}
}
