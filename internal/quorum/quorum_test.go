package quorum

import (
	"reflect"
	"sync"
	"testing"

	"github.com/nineteen1026-pixel/logspine/internal/clock"
	"github.com/nineteen1026-pixel/logspine/internal/errs"
)

func TestNewTrackerClampsMinAcks(t *testing.T) {
	c := clock.NewManualEpoch()
	tr := NewTracker(0, c)
	if tr.MinAcks() != 1 {
		t.Fatalf("MinAcks = %d, want 1", tr.MinAcks())
	}
	tr = NewTracker(-5, c)
	if tr.MinAcks() != 1 {
		t.Fatalf("MinAcks = %d, want 1", tr.MinAcks())
	}
	tr = NewTracker(3, c)
	if tr.MinAcks() != 3 {
		t.Fatalf("MinAcks = %d, want 3", tr.MinAcks())
	}
}

func TestObserveRejectsEmptyName(t *testing.T) {
	tr := NewTracker(1, clock.NewManualEpoch())
	err := tr.Observe("", 5)
	if errs.KindOf(err) != errs.KindInvalid {
		t.Fatalf("expected KindInvalid, got %v", err)
	}
	// A rejected observation must leave nothing behind: no ghost entry under
	// the empty name, no Count bump and no high watermark.
	if got := tr.Count(); got != 0 {
		t.Fatalf("Count after rejected Observe = %d, want 0", got)
	}
	if _, ok := tr.LastAck(""); ok {
		t.Fatalf("LastAck(\"\") present after a rejected Observe")
	}
	if hw := tr.HighWatermark(); hw != 0 {
		t.Fatalf("HighWatermark after rejected Observe = %d, want 0", hw)
	}
	if _, err := tr.Offsets()[""]; err {
		t.Fatalf("Offsets contains the empty name after a rejected Observe")
	}
}

func TestObserveRejectsRegressionLeavesNoTrace(t *testing.T) {
	tr := NewTracker(1, clock.NewManualEpoch())
	if err := tr.Observe("r1", 10); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if err := tr.Observe("r1", 9); errs.KindOf(err) != errs.KindConflict {
		t.Fatalf("expected KindConflict, got %v", err)
	}
	// The rejected observation must not have overwritten the prior ack.
	ack, ok := tr.LastAck("r1")
	if !ok || ack.Offset != 10 {
		t.Fatalf("expected offset to remain 10, got %+v", ack)
	}
	if got := tr.Count(); got != 1 {
		t.Fatalf("Count = %d, want 1 (no duplicate entry)", got)
	}
}

func TestObserveAllowsEqualOffset(t *testing.T) {
	tr := NewTracker(1, clock.NewManualEpoch())
	if err := tr.Observe("r1", 10); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if err := tr.Observe("r1", 10); err != nil {
		t.Fatalf("re-reporting the same offset should be allowed, got %v", err)
	}
}

func TestHighWatermarkBelowQuorum(t *testing.T) {
	tr := NewTracker(3, clock.NewManualEpoch())
	tr.Observe("r1", 100)
	tr.Observe("r2", 90)
	if hw := tr.HighWatermark(); hw != 0 {
		t.Fatalf("expected 0 below quorum, got %d", hw)
	}
}

func TestHighWatermarkAtQuorum(t *testing.T) {
	tr := NewTracker(2, clock.NewManualEpoch())
	tr.Observe("r1", 100)
	tr.Observe("r2", 80)
	tr.Observe("r3", 50)
	// Sorted descending: 100, 80, 50. minAcks=2 -> second highest is 80.
	if hw := tr.HighWatermark(); hw != 80 {
		t.Fatalf("HighWatermark = %d, want 80", hw)
	}
}

func TestHighWatermarkSingleReplicaQuorumOne(t *testing.T) {
	tr := NewTracker(1, clock.NewManualEpoch())
	tr.Observe("r1", 42)
	if hw := tr.HighWatermark(); hw != 42 {
		t.Fatalf("HighWatermark = %d, want 42", hw)
	}
}

func TestPreviewObserveReportsWithoutMutating(t *testing.T) {
	tr := NewTracker(2, clock.NewManualEpoch())
	tr.Observe("r1", 100)
	tr.Observe("r2", 80)
	// Current watermark is the 2nd highest of {100, 80} = 80.
	if hw := tr.HighWatermark(); hw != 80 {
		t.Fatalf("HighWatermark = %d, want 80", hw)
	}

	// A preview of a new replica at 90 lifts the 2nd highest of
	// {100, 90, 80} to 90, and must report that value without recording r3.
	hw, err := tr.PreviewObserve("r3", 90)
	if err != nil {
		t.Fatalf("PreviewObserve: %v", err)
	}
	if hw != 90 {
		t.Fatalf("preview high watermark = %d, want 90", hw)
	}
	if got := tr.Count(); got != 2 {
		t.Fatalf("Count after preview = %d, want 2 (preview must not record)", got)
	}
	if _, ok := tr.LastAck("r3"); ok {
		t.Fatalf("LastAck(r3) present after a preview")
	}
	// The previewed watermark must match the one a matching Observe produces.
	if err := tr.Observe("r3", 90); err != nil {
		t.Fatalf("Observe after preview: %v", err)
	}
	if got := tr.HighWatermark(); got != hw {
		t.Fatalf("HighWatermark after Observe = %d, want previewed %d", got, hw)
	}
}

func TestPreviewObserveSharesRejectionRules(t *testing.T) {
	tr := NewTracker(1, clock.NewManualEpoch())
	tr.Observe("r1", 10)

	if _, err := tr.PreviewObserve("", 5); errs.KindOf(err) != errs.KindInvalid {
		t.Fatalf("preview empty name = %v, want KindInvalid", err)
	}
	if _, err := tr.PreviewObserve("r1", 9); errs.KindOf(err) != errs.KindConflict {
		t.Fatalf("preview regressing offset = %v, want KindConflict", err)
	}
	// Neither rejected preview recorded anything.
	if got := tr.Count(); got != 1 {
		t.Fatalf("Count = %d, want 1", got)
	}
	if ack, _ := tr.LastAck("r1"); ack.Offset != 10 {
		t.Fatalf("r1 offset = %d, want 10 (regression preview overwrote it)", ack.Offset)
	}
}

func TestForgetRecomputesHighWatermark(t *testing.T) {
	tr := NewTracker(2, clock.NewManualEpoch())
	tr.Observe("r1", 100)
	tr.Observe("r2", 80)
	if hw := tr.HighWatermark(); hw != 80 {
		t.Fatalf("HighWatermark = %d, want 80", hw)
	}
	tr.Forget("r2")
	if got := tr.Count(); got != 1 {
		t.Fatalf("Count = %d, want 1", got)
	}
	if hw := tr.HighWatermark(); hw != 0 {
		t.Fatalf("expected 0 after dropping below quorum, got %d", hw)
	}
	if err := tr.Observe("r2", 90); err != nil {
		t.Fatalf("re-observing after Forget should not conflict: %v", err)
	}
	if hw := tr.HighWatermark(); hw != 90 {
		t.Fatalf("HighWatermark = %d, want 90", hw)
	}
}

func TestOffsetsReturnsCopy(t *testing.T) {
	tr := NewTracker(1, clock.NewManualEpoch())
	tr.Observe("r1", 5)
	got := tr.Offsets()
	got["r1"] = 999
	if v, _ := tr.LastAck("r1"); v.Offset != 5 {
		t.Fatalf("mutating the returned map affected the tracker")
	}
	want := map[string]uint64{"r1": 5}
	if !reflect.DeepEqual(tr.Offsets(), want) {
		t.Fatalf("Offsets = %v, want %v", tr.Offsets(), want)
	}
}

func TestLastAckMissing(t *testing.T) {
	tr := NewTracker(1, clock.NewManualEpoch())
	if _, ok := tr.LastAck("ghost"); ok {
		t.Fatalf("expected no ack for an unknown replica")
	}
}

func TestLagging(t *testing.T) {
	tr := NewTracker(1, clock.NewManualEpoch())
	tr.Observe("fast", 100)
	tr.Observe("slow", 50)
	tr.Observe("ahead", 150)

	got := tr.Lagging(100, 20)
	want := []string{"slow"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Lagging = %v, want %v", got, want)
	}
}

func TestLaggingNoneWhenWithinBound(t *testing.T) {
	tr := NewTracker(1, clock.NewManualEpoch())
	tr.Observe("r1", 95)
	if got := tr.Lagging(100, 10); len(got) != 0 {
		t.Fatalf("expected no lagging replicas, got %v", got)
	}
}

func TestObserveConcurrentRace(t *testing.T) {
	tr := NewTracker(4, clock.NewManualEpoch())
	var wg sync.WaitGroup
	replicas := []string{"a", "b", "c", "d", "e"}
	for _, name := range replicas {
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			for i := uint64(0); i < 100; i++ {
				if err := tr.Observe(name, i); err != nil {
					t.Errorf("unexpected error from %s: %v", name, err)
					return
				}
			}
		}(name)
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 100; i++ {
			_ = tr.HighWatermark()
			_ = tr.Offsets()
			_ = tr.Count()
			_ = tr.Lagging(50, 5)
		}
	}()
	wg.Wait()

	if got := tr.Count(); got != len(replicas) {
		t.Fatalf("Count = %d, want %d", got, len(replicas))
	}
	if hw := tr.HighWatermark(); hw != 99 {
		t.Fatalf("HighWatermark = %d, want 99", hw)
	}
}
