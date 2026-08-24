package retention

import (
	"testing"
	"time"

	"github.com/nineteen1026-pixel/logspine/internal/clock"
)

// TestRepro_Bug1_AgeAtBoundaryMustKeep reproduces the retention age boundary
// bug: a sealed segment that has lived for exactly MaxAge must still be
// retained, since the rule is "delete only when age EXCEEDS MaxAge". The
// current >= check deletes data the instant it reaches the retention ceiling.
//
// Two segments are used so that MinSegments=1 does not by itself pin the
// oldest one in place; the boundary behaviour then comes down purely to the
// age comparison.
func TestRepro_Bug1_AgeAtBoundaryMustKeep(t *testing.T) {
	c := clock.NewManualEpoch()
	old := seg(0, 10, 10, clock.UnixNano(c.Now()), true)
	// Advance to exactly MaxAge: the oldest segment is precisely one hour old.
	c.Advance(time.Hour)
	fresh := seg(10, 20, 10, clock.UnixNano(c.Now()), true)
	p := Policy{MaxAge: time.Hour, MinSegments: 1}

	plan := Compute(p, []SegmentInfo{old, fresh}, 100, c)
	if !plan.Empty() {
		t.Fatalf("segment aged exactly MaxAge (%v) must be kept, got deletion: %+v",
			time.Hour, plan.Delete)
	}

	// Crossing the boundary by one nanosecond must delete the oldest.
	c.Advance(time.Nanosecond)
	plan = Compute(p, []SegmentInfo{old, fresh}, 100, c)
	if plan.Empty() || len(plan.Delete) != 1 || plan.Delete[0].BaseOffset != 0 {
		t.Fatalf("segment aged MaxAge+1ns must be deleted, got plan: %+v", plan)
	}
}
