package topic

import (
	"bytes"
	"sync"
	"testing"

	"github.com/nineteen1026-pixel/logspine/internal/clock"
	"github.com/nineteen1026-pixel/logspine/internal/config"
	"github.com/nineteen1026-pixel/logspine/internal/errs"
	"github.com/nineteen1026-pixel/logspine/internal/metrics"
)

// testConfig returns a Config rooted at dir with small enough thresholds
// that a handful of records roll several segments, which the retention
// tests below rely on.
func testConfig(dir string) config.Config {
	c := config.Default().WithDir(dir)
	c.SegmentMaxBytes = 48
	c.IndexInterval = 64
	c.RetentionMaxSegments = 2
	c.RetentionMinSegments = 1
	c.MinAcks = 1
	return c
}

func mustOpenStream(t *testing.T, cfg config.Config, name string, c clock.Clock) *Stream {
	t.Helper()
	s, err := openStream(cfg, name, c, metrics.NewRegistry(), nil)
	if err != nil {
		t.Fatalf("openStream(%q): %v", name, err)
	}
	return s
}

func TestStreamAppendReadRoundTrip(t *testing.T) {
	dir := t.TempDir()
	c := clock.NewManualEpoch()
	s := mustOpenStream(t, testConfig(dir), "s1", c)
	defer s.Close()

	offset, err := s.Append([]byte("k1"), []byte("v1"))
	if err != nil {
		t.Fatalf("Append: %v", err)
	}
	if offset != 0 {
		t.Fatalf("offset = %d, want 0", offset)
	}

	// Nothing is visible yet: quorum has not acknowledged the record, so
	// the high watermark is still pinned at the checkpoint's starting
	// position of zero.
	recs, err := s.Read(0, 10)
	if err != nil {
		t.Fatalf("Read before ack: %v", err)
	}
	if len(recs) != 0 {
		t.Fatalf("Read before ack returned %d records, want 0", len(recs))
	}

	if err := s.ObserveAck("replica-1", 1); err != nil {
		t.Fatalf("ObserveAck: %v", err)
	}

	recs, err = s.Read(0, 10)
	if err != nil {
		t.Fatalf("Read after ack: %v", err)
	}
	if len(recs) != 1 {
		t.Fatalf("Read after ack returned %d records, want 1", len(recs))
	}
	if !bytes.Equal(recs[0].Key, []byte("k1")) || !bytes.Equal(recs[0].Value, []byte("v1")) {
		t.Fatalf("Read returned %+v, want key=k1 value=v1", recs[0])
	}

	tombOffset, err := s.AppendTombstone([]byte("k1"))
	if err != nil {
		t.Fatalf("AppendTombstone: %v", err)
	}
	if tombOffset != 1 {
		t.Fatalf("tombstone offset = %d, want 1", tombOffset)
	}
}

func TestStreamHighWatermarkGatesUnacked(t *testing.T) {
	dir := t.TempDir()
	c := clock.NewManualEpoch()
	s := mustOpenStream(t, testConfig(dir), "s1", c)
	defer s.Close()

	for i := 0; i < 3; i++ {
		if _, err := s.Append([]byte("k"), []byte("v")); err != nil {
			t.Fatalf("Append %d: %v", i, err)
		}
	}

	if recs, err := s.Read(0, 10); err != nil || len(recs) != 0 {
		t.Fatalf("Read before ack = (%v, %v), want (empty, nil)", recs, err)
	}

	if err := s.ObserveAck("r1", 2); err != nil {
		t.Fatalf("ObserveAck: %v", err)
	}
	recs, err := s.Read(0, 10)
	if err != nil {
		t.Fatalf("Read after partial ack: %v", err)
	}
	if len(recs) != 2 {
		t.Fatalf("Read after ack(2) returned %d records, want 2", len(recs))
	}

	if err := s.ObserveAck("r1", 3); err != nil {
		t.Fatalf("ObserveAck full: %v", err)
	}
	recs, err = s.Read(0, 10)
	if err != nil {
		t.Fatalf("Read after full ack: %v", err)
	}
	if len(recs) != 3 {
		t.Fatalf("Read after ack(3) returned %d records, want 3", len(recs))
	}
}

func TestStreamEnforceRetentionProtectsUnstableSegments(t *testing.T) {
	dir := t.TempDir()
	c := clock.NewManualEpoch()
	s := mustOpenStream(t, testConfig(dir), "s1", c)
	defer s.Close()

	for i := 0; i < 6; i++ {
		if _, err := s.Append([]byte("k"), []byte("v")); err != nil {
			t.Fatalf("Append %d: %v", i, err)
		}
	}
	segsBefore := len(s.Segments())
	if segsBefore < 3 {
		t.Fatalf("expected several rolled segments from a tiny segment size, got %d", segsBefore)
	}

	// Nothing has been acknowledged yet, so every segment still holds data
	// past the checkpoint's stable offset of zero and must be protected.
	plan, err := s.EnforceRetention()
	if err != nil {
		t.Fatalf("EnforceRetention before ack: %v", err)
	}
	if !plan.Empty() {
		t.Fatalf("EnforceRetention deleted %d segments before anything was stable", len(plan.Delete))
	}
	if len(s.Segments()) != segsBefore {
		t.Fatalf("segment count changed from %d to %d despite an empty plan", segsBefore, len(s.Segments()))
	}

	// Acknowledge everything so the whole log counts as stable, then a
	// retention pass bound to two segments should actually reclaim some.
	if err := s.ObserveAck("r1", 6); err != nil {
		t.Fatalf("ObserveAck: %v", err)
	}
	plan, err = s.EnforceRetention()
	if err != nil {
		t.Fatalf("EnforceRetention after ack: %v", err)
	}
	if plan.Empty() {
		t.Fatalf("EnforceRetention deleted nothing once data was stable")
	}
	if got := len(s.Segments()); got >= segsBefore {
		t.Fatalf("segment count did not shrink: before=%d after=%d", segsBefore, got)
	}
}

func TestStreamCompactedView(t *testing.T) {
	dir := t.TempDir()
	c := clock.NewManualEpoch()
	s := mustOpenStream(t, testConfig(dir), "s1", c)
	defer s.Close()

	if _, err := s.Append([]byte("k"), []byte("v1")); err != nil {
		t.Fatalf("Append: %v", err)
	}
	if _, err := s.Append([]byte("k"), []byte("v2")); err != nil {
		t.Fatalf("Append: %v", err)
	}
	if _, err := s.AppendTombstone([]byte("other")); err != nil {
		t.Fatalf("AppendTombstone: %v", err)
	}

	view, err := s.CompactedView()
	if err != nil {
		t.Fatalf("CompactedView: %v", err)
	}
	if len(view.Records) != 2 {
		t.Fatalf("CompactedView returned %d records, want 2 (latest k + tombstone)", len(view.Records))
	}
	// The journal itself must be untouched: compaction is a read-only view.
	if got := s.Stats().Records; got != 3 {
		t.Fatalf("underlying record count changed to %d, want 3", got)
	}
}

func TestStreamCloseIdempotentAndReopenPreservesData(t *testing.T) {
	dir := t.TempDir()
	c := clock.NewManualEpoch()
	s := mustOpenStream(t, testConfig(dir), "s1", c)

	if _, err := s.Append([]byte("k"), []byte("v")); err != nil {
		t.Fatalf("Append: %v", err)
	}
	if err := s.ObserveAck("r1", 1); err != nil {
		t.Fatalf("ObserveAck: %v", err)
	}

	if err := s.Close(); err != nil {
		t.Fatalf("first Close: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("second Close (idempotent): %v", err)
	}

	reopened := mustOpenStream(t, testConfig(dir), "s1", c)
	defer reopened.Close()
	if got := reopened.Stats().NextOffset; got != 1 {
		t.Fatalf("NextOffset after reopen = %d, want 1", got)
	}
	recs, err := reopened.Read(0, 10)
	if err != nil {
		t.Fatalf("Read after reopen: %v", err)
	}
	if len(recs) != 1 || !bytes.Equal(recs[0].Value, []byte("v")) {
		t.Fatalf("Read after reopen = %+v, want one record with value v", recs)
	}
}

func TestStreamObserveAckValidation(t *testing.T) {
	dir := t.TempDir()
	c := clock.NewManualEpoch()
	s := mustOpenStream(t, testConfig(dir), "s1", c)
	defer s.Close()

	for i := 0; i < 5; i++ {
		if _, err := s.Append([]byte("k"), []byte("v")); err != nil {
			t.Fatalf("Append %d: %v", i, err)
		}
	}

	if err := s.ObserveAck("", 0); errs.KindOf(err) != errs.KindInvalid {
		t.Fatalf("ObserveAck with empty replica = %v, want KindInvalid", err)
	}
	if err := s.ObserveAck("r1", 5); err != nil {
		t.Fatalf("ObserveAck: %v", err)
	}
	if err := s.ObserveAck("r1", 1); errs.KindOf(err) != errs.KindConflict {
		t.Fatalf("regressing ObserveAck = %v, want KindConflict", err)
	}
}

// TestStreamObserveAckRejectedLeavesNothingBehind asserts the atomicity of
// a rejected acknowledgement: every rejection path must leave the replica
// map, the high watermark and the checkpoint exactly as they were, and a
// later valid acknowledgement must still advance them normally.
func TestStreamObserveAckRejectedLeavesNothingBehind(t *testing.T) {
	dir := t.TempDir()
	c := clock.NewManualEpoch()
	s := mustOpenStream(t, testConfig(dir), "s1", c)
	defer s.Close()

	// An empty log has NextOffset 0, so any acknowledgement that would
	// promote a high watermark past 0 must be rejected atomically: with
	// MinAcks 1 a single ack of offset 5 would pin the high watermark at 5,
	// which the journal refuses. The rejection must not advance the
	// checkpoint or register the replica anyway.
	if err := s.ObserveAck("r1", 5); errs.KindOf(err) != errs.KindInvalid {
		t.Fatalf("ObserveAck past empty log = %v, want KindInvalid", err)
	}
	st := s.Stats()
	if st.Replicas != 0 {
		t.Fatalf("Replicas after rejected ack = %d, want 0", st.Replicas)
	}
	if st.HighWatermark != 0 {
		t.Fatalf("HighWatermark after rejected ack = %d, want 0", st.HighWatermark)
	}
	if st.StableOffset != 0 {
		t.Fatalf("StableOffset after rejected ack = %d, want 0", st.StableOffset)
	}
	if cp := s.Checkpoint(); !cp.Empty() {
		t.Fatalf("Checkpoint = %+v after rejected ack, want empty", cp)
	}

	// An empty replica name is rejected too, and likewise leaves nothing.
	if err := s.ObserveAck("", 0); errs.KindOf(err) != errs.KindInvalid {
		t.Fatalf("ObserveAck empty name = %v, want KindInvalid", err)
	}
	if got := s.Stats().Replicas; got != 0 {
		t.Fatalf("Replicas after empty-name ack = %d, want 0", got)
	}

	// Now append two records and confirm a valid acknowledgement still
	// advances the high watermark and checkpoint - the rejected calls above
	// must not have poisoned the stream.
	if _, err := s.Append([]byte("k"), []byte("v")); err != nil {
		t.Fatalf("Append: %v", err)
	}
	if _, err := s.Append([]byte("k"), []byte("v")); err != nil {
		t.Fatalf("Append: %v", err)
	}
	if err := s.ObserveAck("r1", 2); err != nil {
		t.Fatalf("valid ObserveAck after rejections: %v", err)
	}
	st = s.Stats()
	if st.Replicas != 1 {
		t.Fatalf("Replicas = %d, want 1", st.Replicas)
	}
	if st.HighWatermark != 2 {
		t.Fatalf("HighWatermark = %d, want 2", st.HighWatermark)
	}
	if st.StableOffset != 2 {
		t.Fatalf("StableOffset = %d, want 2", st.StableOffset)
	}

	// An acknowledgement past the (now grown) log end is still rejected and
	// still leaves the just-advanced state untouched.
	if err := s.ObserveAck("r1", 3); errs.KindOf(err) != errs.KindInvalid {
		t.Fatalf("ObserveAck past log end = %v, want KindInvalid", err)
	}
	st = s.Stats()
	if st.HighWatermark != 2 || st.StableOffset != 2 || st.Replicas != 1 {
		t.Fatalf("state after rejected ack = %+v, want hw=2 stable=2 replicas=1", st)
	}
}

func TestStreamConcurrentAppendReadStats(t *testing.T) {
	dir := t.TempDir()
	c := clock.NewManualEpoch()
	s := mustOpenStream(t, testConfig(dir), "s1", c)
	defer s.Close()

	const goroutines = 8
	const perGoroutine = 20
	var wg sync.WaitGroup
	wg.Add(goroutines * 3)

	for g := 0; g < goroutines; g++ {
		go func() {
			defer wg.Done()
			for i := 0; i < perGoroutine; i++ {
				if _, err := s.Append([]byte("k"), []byte("v")); err != nil {
					t.Errorf("Append: %v", err)
				}
			}
		}()
		go func() {
			defer wg.Done()
			for i := 0; i < perGoroutine; i++ {
				if _, err := s.Read(0, 5); err != nil {
					t.Errorf("Read: %v", err)
				}
			}
		}()
		go func() {
			defer wg.Done()
			for i := 0; i < perGoroutine; i++ {
				_ = s.Stats()
			}
		}()
	}
	wg.Wait()

	if err := s.ObserveAck("r1", uint64(goroutines*perGoroutine)); err != nil {
		t.Fatalf("ObserveAck: %v", err)
	}
	if got := s.Stats().NextOffset; got != uint64(goroutines*perGoroutine) {
		t.Fatalf("NextOffset = %d, want %d", got, goroutines*perGoroutine)
	}
}
