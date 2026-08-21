package journal

import (
	"testing"

	"github.com/nineteen1026-pixel/logspine/internal/clock"
	"github.com/nineteen1026-pixel/logspine/internal/errs"
	"github.com/nineteen1026-pixel/logspine/internal/record"
)

func openTestJournal(t *testing.T, mutate func(*Options)) (*Journal, *clock.Manual) {
	t.Helper()
	clk := clock.NewManualEpoch()
	opts := DefaultOptions(t.TempDir())
	opts.Clock = clk
	if mutate != nil {
		mutate(&opts)
	}
	j, err := Open(opts)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { j.Close() })
	return j, clk
}

func TestOpenFreshDirCreatesFirstSegment(t *testing.T) {
	j, _ := openTestJournal(t, nil)
	if got := j.StartOffset(); got != 0 {
		t.Fatalf("StartOffset() = %d, want 0", got)
	}
	if got := j.NextOffset(); got != 0 {
		t.Fatalf("NextOffset() = %d, want 0", got)
	}
	if got := j.SegmentCount(); got != 1 {
		t.Fatalf("SegmentCount() = %d, want 1", got)
	}
	if j.Closed() {
		t.Fatalf("Closed() = true right after Open")
	}
	if j.Manifest() == nil || j.Metrics() == nil {
		t.Fatalf("Manifest()/Metrics() must never be nil")
	}
}

func TestOptionsValidate(t *testing.T) {
	base := DefaultOptions("/tmp/x")
	cases := []struct {
		name    string
		mutate  func(*Options)
		wantErr bool
	}{
		{"valid", func(o *Options) {}, false},
		{"empty dir", func(o *Options) { o.Dir = "" }, true},
		{"zero segment bytes", func(o *Options) { o.SegmentMaxBytes = 0 }, true},
		{"negative segment bytes", func(o *Options) { o.SegmentMaxBytes = -1 }, true},
		{"zero index interval", func(o *Options) { o.IndexInterval = 0 }, true},
	}
	for _, c := range cases {
		o := base
		c.mutate(&o)
		err := o.Validate()
		if c.wantErr && errs.KindOf(err) != errs.KindInvalid {
			t.Errorf("%s: Validate() kind = %v, want KindInvalid", c.name, errs.KindOf(err))
		}
		if !c.wantErr && err != nil {
			t.Errorf("%s: Validate() = %v, want nil", c.name, err)
		}
	}
}

func TestOpenRejectsInvalidOptions(t *testing.T) {
	if _, err := Open(Options{}); errs.KindOf(err) != errs.KindInvalid {
		t.Fatalf("Open(zero Options) kind = %v, want KindInvalid", errs.KindOf(err))
	}
}

func TestCloseIsIdempotentAndReopenPreservesState(t *testing.T) {
	clk := clock.NewManualEpoch()
	dir := t.TempDir()
	j, err := Open(Options{Dir: dir, SegmentMaxBytes: 4 << 20, IndexInterval: 64, Clock: clk})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	for i := 0; i < 5; i++ {
		if _, err := j.Append(record.New(clk, []byte("k"), []byte("v"))); err != nil {
			t.Fatalf("Append: %v", err)
		}
	}
	if err := j.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := j.Close(); err != nil {
		t.Fatalf("second Close() = %v, want nil", err)
	}
	if _, err := j.Append(record.New(clk, nil, nil)); errs.KindOf(err) != errs.KindClosed {
		t.Fatalf("Append after Close kind = %v, want KindClosed", errs.KindOf(err))
	}

	reopened, err := Open(Options{Dir: dir, SegmentMaxBytes: 4 << 20, IndexInterval: 64, Clock: clk})
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer reopened.Close()
	if got := reopened.NextOffset(); got != 5 {
		t.Fatalf("NextOffset() after reopen = %d, want 5", got)
	}
	if got := reopened.StartOffset(); got != 0 {
		t.Fatalf("StartOffset() after reopen = %d, want 0", got)
	}
	r, err := reopened.Read(2)
	if err != nil {
		t.Fatalf("Read(2) after reopen: %v", err)
	}
	if r.Offset != 2 {
		t.Fatalf("Read(2).Offset = %d, want 2", r.Offset)
	}
}

func TestHighWatermarkDefaultsToNextOffset(t *testing.T) {
	j, clk := openTestJournal(t, nil)
	if got := j.HighWatermark(); got != 0 {
		t.Fatalf("HighWatermark() on empty journal = %d, want 0", got)
	}
	for i := 0; i < 3; i++ {
		if _, err := j.Append(record.New(clk, nil, nil)); err != nil {
			t.Fatalf("Append: %v", err)
		}
	}
	if got, want := j.HighWatermark(), j.NextOffset(); got != want {
		t.Fatalf("HighWatermark() = %d, want %d (tracks NextOffset)", got, want)
	}
}

func TestSetHighWatermarkRules(t *testing.T) {
	j, clk := openTestJournal(t, nil)
	for i := 0; i < 4; i++ {
		if _, err := j.Append(record.New(clk, nil, nil)); err != nil {
			t.Fatalf("Append: %v", err)
		}
	}
	if err := j.SetHighWatermark(2); err != nil {
		t.Fatalf("SetHighWatermark(2): %v", err)
	}
	if got := j.HighWatermark(); got != 2 {
		t.Fatalf("HighWatermark() = %d, want 2", got)
	}
	// Appending more must not move an explicitly pinned watermark.
	if _, err := j.Append(record.New(clk, nil, nil)); err != nil {
		t.Fatalf("Append: %v", err)
	}
	if got := j.HighWatermark(); got != 2 {
		t.Fatalf("HighWatermark() after Append = %d, want unchanged 2", got)
	}
	if err := j.SetHighWatermark(1); errs.KindOf(err) != errs.KindConflict {
		t.Fatalf("SetHighWatermark(rollback) kind = %v, want KindConflict", errs.KindOf(err))
	}
	if err := j.SetHighWatermark(j.NextOffset() + 1); errs.KindOf(err) != errs.KindInvalid {
		t.Fatalf("SetHighWatermark(past next offset) kind = %v, want KindInvalid", errs.KindOf(err))
	}
	if err := j.SetHighWatermark(j.NextOffset()); err != nil {
		t.Fatalf("SetHighWatermark(next offset): %v", err)
	}
}

func TestCountBytesAndSegmentCount(t *testing.T) {
	j, clk := openTestJournal(t, nil)
	if j.Count() != 0 || j.Bytes() != 0 {
		t.Fatalf("fresh journal Count/Bytes = %d/%d, want 0/0", j.Count(), j.Bytes())
	}
	for i := 0; i < 3; i++ {
		if _, err := j.Append(record.New(clk, []byte("k"), []byte("v"))); err != nil {
			t.Fatalf("Append: %v", err)
		}
	}
	if j.Count() != 3 {
		t.Fatalf("Count() = %d, want 3", j.Count())
	}
	if j.Bytes() <= 0 {
		t.Fatalf("Bytes() = %d, want > 0", j.Bytes())
	}
	if j.SegmentCount() != 1 {
		t.Fatalf("SegmentCount() = %d, want 1", j.SegmentCount())
	}
}
