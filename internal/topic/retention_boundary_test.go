package topic

import (
	"testing"
	"time"

	"github.com/nineteen1026-pixel/logspine/internal/clock"
	"github.com/nineteen1026-pixel/logspine/internal/config"
)

// configAgeOnly keeps only the age rule and disables size/count so that the
// behaviour under test is purely the age boundary.
func configAgeOnly(dir string, maxAge time.Duration) config.Config {
	c := config.Default().WithDir(dir)
	c.SegmentMaxBytes = 48
	c.IndexInterval = 64
	c.RetentionMaxBytes = 0
	c.RetentionMaxSegments = 0
	c.RetentionMinSegments = 1
	c.RetentionMaxAge = maxAge
	c.MinAcks = 1
	return c
}

// TestStreamRetentionAgeBoundaryKeepsAtMaxAge exercises bug 9's age fix end
// to end through Stream.EnforceRetention: a sealed segment that has lived
// for exactly MaxAge must be retained, and only crossing MaxAge by one
// nanosecond makes it eligible for deletion.
func TestStreamRetentionAgeBoundaryKeepsAtMaxAge(t *testing.T) {
	dir := t.TempDir()
	c := clock.NewManualEpoch()
	s := mustOpenStream(t, configAgeOnly(dir, time.Hour), "s1", c)
	defer s.Close()

	// Roll a couple of sealed segments so MinSegments=1 does not pin the
	// oldest one purely on count grounds.
	for i := 0; i < 6; i++ {
		if _, err := s.Append([]byte("k"), []byte("vvvvvvvv")); err != nil {
			t.Fatalf("Append %d: %v", i, err)
		}
	}
	if err := s.ObserveAck("r1", 6); err != nil {
		t.Fatalf("ObserveAck: %v", err)
	}
	if len(s.Segments()) < 3 {
		t.Fatalf("expected several rolled segments, got %d", len(s.Segments()))
	}

	// All segments were created at the epoch; advance to exactly MaxAge so
	// the oldest sealed segment is precisely one hour old.
	c.Advance(time.Hour)
	plan, err := s.EnforceRetention()
	if err != nil {
		t.Fatalf("EnforceRetention at MaxAge: %v", err)
	}
	if !plan.Empty() {
		t.Fatalf("segment aged exactly MaxAge must be kept, got deletion: %+v", plan.Delete)
	}

	// One nanosecond past the ceiling: the oldest segment must now go.
	c.Advance(time.Nanosecond)
	before := len(s.Segments())
	plan, err = s.EnforceRetention()
	if err != nil {
		t.Fatalf("EnforceRetention past MaxAge: %v", err)
	}
	if plan.Empty() {
		t.Fatalf("segment aged MaxAge+1ns must be deleted, plan was empty")
	}
	if len(s.Segments()) >= before {
		t.Fatalf("segment count did not shrink past MaxAge: before=%d after=%d", before, len(s.Segments()))
	}
}

// TestStreamRetentionSafeOffsetBoundaryProtectsLastOffset exercises bug 9's
// EndOffset fix end to end: a sealed segment is only deletable once the
// stable offset has reached its (open) EndOffset -- i.e. once every offset
// it holds is stable. With safeOffset one short of that, the segment's last
// offset is still in flight and the segment must be protected.
func TestStreamRetentionSafeOffsetBoundaryProtectsLastOffset(t *testing.T) {
	dir := t.TempDir()
	c := clock.NewManualEpoch()
	// Size-only retention so the only thing that can delete a segment is the
	// size rule, which we set aggressively; safeOffset then decides which
	// sealed segments are eligible.
	cfg := config.Default().WithDir(dir)
	cfg.SegmentMaxBytes = 48
	cfg.IndexInterval = 64
	cfg.RetentionMaxBytes = 1 // any non-empty stream is over budget
	cfg.RetentionMaxSegments = 0
	cfg.RetentionMinSegments = 1
	cfg.MinAcks = 1
	s := mustOpenStream(t, cfg, "s1", c)
	defer s.Close()

	for i := 0; i < 6; i++ {
		if _, err := s.Append([]byte("k"), []byte("vvvvvvvv")); err != nil {
			t.Fatalf("Append %d: %v", i, err)
		}
	}
	segs := s.Segments()
	if len(segs) < 3 {
		t.Fatalf("expected several rolled segments, got %d", len(segs))
	}
	oldest := segs[0] // holds [BaseOffset, EndOffset); EndOffset is open

	// Acknowledge up to one short of the oldest segment's EndOffset: its
	// last offset is still unacknowledged, so the segment must survive even
	// though the stream is wildly over its byte budget.
	if err := s.ObserveAck("r1", oldest.EndOffset-1); err != nil {
		t.Fatalf("ObserveAck(EndOffset-1): %v", err)
	}
	plan, err := s.EnforceRetention()
	if err != nil {
		t.Fatalf("EnforceRetention below EndOffset: %v", err)
	}
	if !plan.Empty() {
		t.Fatalf("segment holding its last offset (safeOffset=%d, EndOffset=%d) must be protected, got deletion: %+v",
			oldest.EndOffset-1, oldest.EndOffset, plan.Delete)
	}

	// Acknowledge exactly up to the oldest segment's EndOffset: every offset
	// it holds is now stable, so it becomes eligible and must be deleted.
	if err := s.ObserveAck("r1", oldest.EndOffset); err != nil {
		t.Fatalf("ObserveAck(EndOffset): %v", err)
	}
	plan, err = s.EnforceRetention()
	if err != nil {
		t.Fatalf("EnforceRetention at EndOffset: %v", err)
	}
	if plan.Empty() {
		t.Fatalf("segment whose EndOffset is fully stable must be deleted, plan was empty")
	}
}
