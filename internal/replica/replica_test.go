package replica

import (
	"sync"
	"testing"
	"time"

	"github.com/nineteen1026-pixel/logspine/internal/clock"
	"github.com/nineteen1026-pixel/logspine/internal/errs"
)

func TestStateString(t *testing.T) {
	cases := map[State]string{
		StateUnknown:    "unknown",
		StateTruncating: "truncating",
		StateFetching:   "fetching",
		StateInSync:     "in_sync",
		State(99):       "unknown",
	}
	for s, want := range cases {
		if got := s.String(); got != want {
			t.Errorf("State(%d).String() = %q, want %q", s, got, want)
		}
	}
}

func TestLeaderValidate(t *testing.T) {
	cases := []struct {
		name string
		l    Leader
		ok   bool
	}{
		{"empty", Leader{}, true},
		{"consistent", Leader{LogStartOffset: 5, LogEndOffset: 10, HighWatermark: 8}, true},
		{"start above end", Leader{LogStartOffset: 10, LogEndOffset: 5}, false},
		{"hw above end", Leader{LogEndOffset: 5, HighWatermark: 6}, false},
	}
	for _, tc := range cases {
		err := tc.l.Validate()
		if tc.ok && err != nil {
			t.Errorf("%s: expected valid, got %v", tc.name, err)
		}
		if !tc.ok && errs.KindOf(err) != errs.KindInvalid {
			t.Errorf("%s: expected KindInvalid, got %v", tc.name, err)
		}
	}
}

func TestNewFollowerInitialState(t *testing.T) {
	f := NewFollower("r1", clock.NewManualEpoch())
	st := f.Status()
	if st.Name != "r1" || st.LogEndOffset != 0 || st.LastFetchUnixNano != 0 || st.State != StateUnknown || st.Lag != 0 {
		t.Fatalf("unexpected initial status: %+v", st)
	}
	if f.Name() != "r1" {
		t.Fatalf("Name() = %q, want r1", f.Name())
	}
	if f.LogEndOffset() != 0 {
		t.Fatalf("LogEndOffset() = %d, want 0", f.LogEndOffset())
	}
}

func TestLagBasics(t *testing.T) {
	f := NewFollower("r1", clock.NewManualEpoch())
	l := Leader{LogEndOffset: 100}
	if got := f.Lag(l); got != 100 {
		t.Fatalf("Lag = %d, want 100", got)
	}
}

func TestLagLeaderBehindFollower(t *testing.T) {
	f := NewFollower("r1", clock.NewManualEpoch())
	if _, err := f.Advance(Leader{LogEndOffset: 50}, 50); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// Leader with a smaller end offset than the follower's own position
	// must never report negative lag.
	if got := f.Lag(Leader{LogEndOffset: 10}); got != 0 {
		t.Fatalf("Lag = %d, want 0", got)
	}
}

func TestPlanInvalidLeader(t *testing.T) {
	f := NewFollower("r1", clock.NewManualEpoch())
	_, err := f.Plan(Leader{LogStartOffset: 10, LogEndOffset: 5})
	if errs.KindOf(err) != errs.KindInvalid {
		t.Fatalf("expected KindInvalid, got %v", err)
	}
}

func TestPlanDoesNotMutateState(t *testing.T) {
	f := NewFollower("r1", clock.NewManualEpoch())
	before := f.Status()

	action, err := f.Plan(Leader{LogStartOffset: 0, LogEndOffset: 50, HighWatermark: 40})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if action.State != StateFetching || action.FetchOffset != 0 || action.Lag != 50 {
		t.Fatalf("unexpected action: %+v", action)
	}

	after := f.Status()
	if before != after {
		t.Fatalf("Plan mutated status: before %+v after %+v", before, after)
	}
}

func TestPlanTruncatingBelowStart(t *testing.T) {
	f := NewFollower("r1", clock.NewManualEpoch())
	if _, err := f.Advance(Leader{LogEndOffset: 5}, 5); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	l := Leader{LogStartOffset: 20, LogEndOffset: 30}
	action, err := f.Plan(l)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if action.State != StateTruncating || action.TruncateTo != 20 {
		t.Fatalf("unexpected action: %+v", action)
	}
	if action.Lag != 25 {
		t.Fatalf("Lag = %d, want 25", action.Lag)
	}
}

func TestPlanTruncatingAboveEnd(t *testing.T) {
	f := NewFollower("r1", clock.NewManualEpoch())
	if _, err := f.Advance(Leader{LogEndOffset: 100}, 100); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	l := Leader{LogStartOffset: 0, LogEndOffset: 40}
	action, err := f.Plan(l)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if action.State != StateTruncating || action.TruncateTo != 40 {
		t.Fatalf("unexpected action: %+v", action)
	}
	if action.Lag != 0 {
		t.Fatalf("Lag = %d, want 0", action.Lag)
	}
}

func TestPlanInSync(t *testing.T) {
	f := NewFollower("r1", clock.NewManualEpoch())
	if _, err := f.Advance(Leader{LogEndOffset: 30}, 30); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	action, err := f.Plan(Leader{LogEndOffset: 30})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if action.State != StateInSync || action.FetchOffset != 30 || action.Lag != 0 {
		t.Fatalf("unexpected action: %+v", action)
	}
}

func TestAdvanceRejectsRegression(t *testing.T) {
	f := NewFollower("r1", clock.NewManualEpoch())
	if _, err := f.Advance(Leader{LogEndOffset: 50}, 50); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	_, err := f.Advance(Leader{LogEndOffset: 50}, 40)
	if errs.KindOf(err) != errs.KindConflict {
		t.Fatalf("expected KindConflict, got %v", err)
	}
	if f.LogEndOffset() != 50 {
		t.Fatalf("LogEndOffset = %d, want 50 (unchanged)", f.LogEndOffset())
	}
}

func TestAdvanceRecordsFetchTimeAndUpdatesStatus(t *testing.T) {
	c := clock.NewManualEpoch()
	f := NewFollower("r1", c)
	c.Advance(time.Hour)

	action, err := f.Advance(Leader{LogEndOffset: 10}, 5)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if action.State != StateFetching || action.FetchOffset != 5 {
		t.Fatalf("unexpected action: %+v", action)
	}

	st := f.Status()
	if st.LogEndOffset != 5 {
		t.Fatalf("Status.LogEndOffset = %d, want 5", st.LogEndOffset)
	}
	if st.LastFetchUnixNano != clock.UnixNano(c.Now()) {
		t.Fatalf("Status.LastFetchUnixNano = %d, want %d", st.LastFetchUnixNano, clock.UnixNano(c.Now()))
	}
	if st.State != StateFetching || st.Lag != 5 {
		t.Fatalf("unexpected status: %+v", st)
	}
}

func TestAdvanceInvalidLeaderStillRecordsPosition(t *testing.T) {
	f := NewFollower("r1", clock.NewManualEpoch())
	_, err := f.Advance(Leader{LogStartOffset: 10, LogEndOffset: 5}, 7)
	if errs.KindOf(err) != errs.KindInvalid {
		t.Fatalf("expected KindInvalid, got %v", err)
	}
	// The position and fetch time are recorded unconditionally; only the
	// state/lag caches are left untouched by a failed decision.
	if f.LogEndOffset() != 7 {
		t.Fatalf("LogEndOffset = %d, want 7", f.LogEndOffset())
	}
	if f.Status().State != StateUnknown {
		t.Fatalf("expected cached state to remain StateUnknown, got %v", f.Status().State)
	}
}

func TestTruncateTo(t *testing.T) {
	f := NewFollower("r1", clock.NewManualEpoch())
	if _, err := f.Advance(Leader{LogEndOffset: 100}, 100); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if err := f.TruncateTo(40); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if f.LogEndOffset() != 40 {
		t.Fatalf("LogEndOffset = %d, want 40", f.LogEndOffset())
	}
}

func TestTruncateToRejectsIncrease(t *testing.T) {
	f := NewFollower("r1", clock.NewManualEpoch())
	if _, err := f.Advance(Leader{LogEndOffset: 10}, 10); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	err := f.TruncateTo(20)
	if errs.KindOf(err) != errs.KindInvalid {
		t.Fatalf("expected KindInvalid, got %v", err)
	}
	if f.LogEndOffset() != 10 {
		t.Fatalf("LogEndOffset = %d, want unchanged 10", f.LogEndOffset())
	}
}

func TestTruncateToSamePositionAllowed(t *testing.T) {
	f := NewFollower("r1", clock.NewManualEpoch())
	if _, err := f.Advance(Leader{LogEndOffset: 10}, 10); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if err := f.TruncateTo(10); err != nil {
		t.Fatalf("truncating to the same offset should be allowed: %v", err)
	}
}

func TestReset(t *testing.T) {
	c := clock.NewManualEpoch()
	f := NewFollower("r1", c)
	c.Advance(time.Minute)
	if _, err := f.Advance(Leader{LogEndOffset: 10}, 10); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	f.Reset()

	st := f.Status()
	if st.LogEndOffset != 0 || st.LastFetchUnixNano != 0 || st.State != StateUnknown || st.Lag != 0 {
		t.Fatalf("expected zero status after Reset, got %+v", st)
	}
}

func TestFollowerConcurrentAdvancePlan(t *testing.T) {
	c := clock.NewManualEpoch()
	f := NewFollower("r1", c)
	var wg sync.WaitGroup

	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := uint64(1); i <= 100; i++ {
			if _, err := f.Advance(Leader{LogEndOffset: 200}, i); err != nil {
				t.Errorf("unexpected error: %v", err)
				return
			}
		}
	}()

	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 100; i++ {
			_, _ = f.Plan(Leader{LogEndOffset: 200})
			_ = f.Status()
			_ = f.LogEndOffset()
			_ = f.Lag(Leader{LogEndOffset: 200})
		}
	}()

	wg.Wait()
	if f.LogEndOffset() != 100 {
		t.Fatalf("LogEndOffset = %d, want 100", f.LogEndOffset())
	}
}
