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
}

func TestObserveRejectsRegression(t *testing.T) {
	tr := NewTracker(1, clock.NewManualEpoch())
	if err := tr.Observe("r1", 10); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	err := tr.Observe("r1", 9)
	if errs.KindOf(err) != errs.KindConflict {
		t.Fatalf("expected KindConflict, got %v", err)
	}
	// The rejected observation must not have overwritten the prior ack.
	ack, ok := tr.LastAck("r1")
	if !ok || ack.Offset != 10 {
		t.Fatalf("expected offset to remain 10, got %+v", ack)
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
