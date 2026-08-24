package journal

import (
	"testing"
	"time"

	"github.com/nineteen1026-pixel/logspine/internal/clock"
	"github.com/nineteen1026-pixel/logspine/internal/record"
	"github.com/nineteen1026-pixel/logspine/internal/retention"
)

// TestRepro_Bug2_SegmentsExposesInclusiveEndOffset reproduces the off-by-one
// in journal.Segments(): EndOffset must mirror the manifest's open upper
// bound (one past the last offset the segment holds), exactly as the
// retention.SegmentInfo and manifest.Entry doc comments promise. The bug
// subtracts one, turning an open bound into an inclusive one and, in the
// degenerate single-record-per-segment case, even making EndOffset equal to
// BaseOffset so the segment looks empty.
func TestRepro_Bug2_SegmentsExposesInclusiveEndOffset(t *testing.T) {
	sample := record.EncodedLen(record.Record{Kind: record.KindData, Key: []byte("k"), Value: []byte("v")})
	j, _ := openTestJournal(t, func(o *Options) {
		o.SegmentMaxBytes = int64(sample)*2 + 1
	})
	for i := 0; i < 4; i++ {
		if _, err := j.Append(record.New(j.clock, []byte("k"), []byte("v"))); err != nil {
			t.Fatalf("Append(%d): %v", i, err)
		}
	}
	segs := j.Segments()
	entries := j.man.Entries()
	if len(segs) != len(entries) {
		t.Fatalf("len(Segments())=%d != len(manifest entries)=%d", len(segs), len(entries))
	}
	for i, s := range segs {
		want := entries[i].EndOffset // open upper bound
		if s.EndOffset != want {
			t.Fatalf("segment %d (base %d) EndOffset = %d, want %d (manifest open upper bound)",
				i, s.BaseOffset, s.EndOffset, want)
		}
	}
}

// TestRepro_Bug2_EndOffsetBugDeletesSegmentHoldingStableData shows the
// real-world consequence of the inclusive EndOffset: with the -1 the
// retention check "EndOffset > safeOffset" treats a sealed segment as
// deletable when safeOffset has only reached its last offset, deleting data
// the safe boundary was meant to protect.
func TestRepro_Bug2_EndOffsetBugDeletesSegmentHoldingStableData(t *testing.T) {
	// Segment holds offsets [0,2). With the open-upper-bound contract the
	// retention check protects the segment while safeOffset < 2, i.e. while
	// offset 1 (the segment's last) is still needed. The -1 bug makes
	// EndOffset report 1, so the segment is deletable as soon as safeOffset
	// reaches 1 -- one offset too early.
	seg := retention.SegmentInfo{
		BaseOffset: 0,
		EndOffset:  2, // the correct open upper bound Segments() should expose
		Bytes:      10,
		Sealed:     true,
	}
	c := clock.NewManualEpoch()
	// safeOffset=1 means offsets [0,1) are stable; offset 1 is NOT yet safe.
	plan := retention.Compute(retention.Policy{MaxAge: time.Nanosecond, MinSegments: 1}, []retention.SegmentInfo{seg}, 1, c)
	if !plan.Empty() {
		t.Fatalf("segment holding offset 1 (not yet stable at safeOffset=1) must be protected, but was deleted: %+v", plan.Delete)
	}
}
