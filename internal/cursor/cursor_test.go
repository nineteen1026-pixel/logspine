package cursor

import (
	"errors"
	"sync"
	"testing"

	"github.com/nineteen1026-pixel/logspine/internal/clock"
	"github.com/nineteen1026-pixel/logspine/internal/errs"
	"github.com/nineteen1026-pixel/logspine/internal/record"
)

// fakeSource is a minimal in-memory Source: a slice of records plus a high
// watermark a test can move independently, so cursor behavior at the HW
// boundary can be exercised without a real journal.
type fakeSource struct {
	mu    sync.Mutex
	start uint64
	recs  []record.Record
	hw    uint64
	err   error
}

func newFakeSource(n int, hw uint64) *fakeSource {
	c := clock.NewManualEpoch()
	recs := make([]record.Record, n)
	for i := 0; i < n; i++ {
		r := record.New(c, []byte("k"), []byte("v"))
		r.Offset = uint64(i)
		recs[i] = r
	}
	return &fakeSource{recs: recs, hw: hw}
}

func (f *fakeSource) StartOffset() uint64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.start
}

func (f *fakeSource) NextOffset() uint64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.start + uint64(len(f.recs))
}

func (f *fakeSource) HighWatermark() uint64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.hw
}

func (f *fakeSource) setHW(hw uint64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.hw = hw
}

func (f *fakeSource) setErr(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.err = err
}

func (f *fakeSource) ReadFrom(offset uint64, maxRecords int) ([]record.Record, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	next := f.start + uint64(len(f.recs))
	if offset < f.start || offset > next {
		return nil, errs.New(errs.KindInvalid, "fakeSource.ReadFrom", "offset out of range")
	}
	idx := int(offset - f.start)
	end := len(f.recs)
	if maxRecords > 0 && idx+maxRecords < end {
		end = idx + maxRecords
	}
	out := make([]record.Record, end-idx)
	copy(out, f.recs[idx:end])
	return out, nil
}

func TestNewRejectsNilSource(t *testing.T) {
	if _, err := New(nil, 0, 8); errs.KindOf(err) != errs.KindInvalid {
		t.Fatalf("New(nil) returned kind %v, want KindInvalid", errs.KindOf(err))
	}
}

func TestNewDefaultsBatch(t *testing.T) {
	src := newFakeSource(5, 5)
	cur, err := New(src, 0, 0)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if got := cur.Batch(); got != DefaultBatch {
		t.Fatalf("Batch() = %d, want %d", got, DefaultBatch)
	}
	if got := cur.Batch(); got <= 0 {
		t.Fatalf("Batch() = %d, want positive", got)
	}
	if _, err := New(src, 0, -3); err != nil {
		t.Fatalf("New with negative batch: %v", err)
	}
}

func TestNewClampsOffsetToStart(t *testing.T) {
	src := newFakeSource(5, 5)
	src.start = 5 // simulate retention having reclaimed offsets below 5
	cur, err := New(src, 0, 4)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if got := cur.Offset(); got != 5 {
		t.Fatalf("Offset() = %d, want 5 (clamped to StartOffset)", got)
	}
}

func TestNextDeliversInOrderThenExhausts(t *testing.T) {
	src := newFakeSource(10, 10)
	cur, err := New(src, 0, 3)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	for i := uint64(0); i < 10; i++ {
		r, err := cur.Next()
		if err != nil {
			t.Fatalf("Next() at %d: %v", i, err)
		}
		if r.Offset != i {
			t.Fatalf("Next() = offset %d, want %d", r.Offset, i)
		}
		if got := cur.Delivered(); got != i+1 {
			t.Fatalf("Delivered() = %d, want %d", got, i+1)
		}
	}
	if !cur.Caught() {
		t.Fatalf("Caught() = false after delivering everything visible")
	}
	if _, err := cur.Next(); errs.KindOf(err) != errs.KindExhausted {
		t.Fatalf("Next() past the end returned kind %v, want KindExhausted", errs.KindOf(err))
	}
}

func TestNextBatchReturnsRequestedSize(t *testing.T) {
	src := newFakeSource(10, 10)
	cur, err := New(src, 0, 64)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	batch, err := cur.NextBatch(4)
	if err != nil {
		t.Fatalf("NextBatch(4): %v", err)
	}
	if len(batch) != 4 {
		t.Fatalf("NextBatch(4) returned %d records, want 4", len(batch))
	}
	for i, r := range batch {
		if r.Offset != uint64(i) {
			t.Fatalf("batch[%d].Offset = %d, want %d", i, r.Offset, i)
		}
	}
	rest, err := cur.NextBatch(0) // 0 falls back to Batch()
	if err != nil {
		t.Fatalf("NextBatch(0): %v", err)
	}
	if len(rest) != 6 {
		t.Fatalf("NextBatch(0) returned %d records, want the remaining 6", len(rest))
	}
	empty, err := cur.NextBatch(4)
	if err != nil {
		t.Fatalf("NextBatch after exhaustion: %v", err)
	}
	if len(empty) != 0 {
		t.Fatalf("NextBatch after exhaustion = %v, want an empty slice, not an error", empty)
	}
}

func TestHighWatermarkGatesVisibility(t *testing.T) {
	src := newFakeSource(10, 3)
	cur, err := New(src, 0, 64)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	for i := uint64(0); i < 3; i++ {
		if _, err := cur.Next(); err != nil {
			t.Fatalf("Next() at %d: %v", i, err)
		}
	}
	if _, err := cur.Next(); errs.KindOf(err) != errs.KindExhausted {
		t.Fatalf("Next() at the high watermark returned kind %v, want KindExhausted", errs.KindOf(err))
	}
	if got, want := cur.Lag(), uint64(0); got != want {
		t.Fatalf("Lag() = %d, want %d while stuck at the high watermark", got, want)
	}

	src.setHW(10)
	if got, want := cur.Lag(), uint64(7); got != want {
		t.Fatalf("Lag() = %d, want %d once the high watermark advances", got, want)
	}
	r, err := cur.Next()
	if err != nil {
		t.Fatalf("Next() after the high watermark advanced: %v", err)
	}
	if r.Offset != 3 {
		t.Fatalf("Next().Offset = %d, want 3", r.Offset)
	}
}

func TestSeekOutOfRange(t *testing.T) {
	src := newFakeSource(5, 5)
	cur, err := New(src, 0, 8)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := cur.Seek(6); errs.KindOf(err) != errs.KindInvalid {
		t.Fatalf("Seek past NextOffset returned kind %v, want KindInvalid", errs.KindOf(err))
	}
	if err := cur.Seek(5); err != nil {
		t.Fatalf("Seek(NextOffset): %v", err)
	}
}

func TestSeekEndLagIsZero(t *testing.T) {
	src := newFakeSource(10, 4)
	cur, err := New(src, 0, 8)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := cur.SeekEnd(); err != nil {
		t.Fatalf("SeekEnd: %v", err)
	}
	if got := cur.Offset(); got != 10 {
		t.Fatalf("Offset() after SeekEnd = %d, want 10", got)
	}
	if !cur.Caught() {
		t.Fatalf("Caught() = false after SeekEnd, want true")
	}
	if _, err := cur.Next(); errs.KindOf(err) != errs.KindExhausted {
		t.Fatalf("Next() after SeekEnd returned kind %v, want KindExhausted", errs.KindOf(err))
	}
}

func TestSeekStartAndReset(t *testing.T) {
	src := newFakeSource(10, 10)
	cur, err := New(src, 0, 8)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	for i := 0; i < 5; i++ {
		if _, err := cur.Next(); err != nil {
			t.Fatalf("Next(): %v", err)
		}
	}
	if err := cur.SeekStart(); err != nil {
		t.Fatalf("SeekStart: %v", err)
	}
	if got := cur.Offset(); got != 0 {
		t.Fatalf("Offset() after SeekStart = %d, want 0", got)
	}
	if got := cur.Delivered(); got != 5 {
		t.Fatalf("Delivered() after SeekStart = %d, want 5 (unchanged)", got)
	}
	r, err := cur.Next()
	if err != nil {
		t.Fatalf("Next() after SeekStart: %v", err)
	}
	if r.Offset != 0 {
		t.Fatalf("Next().Offset after SeekStart = %d, want 0", r.Offset)
	}

	cur.Reset()
	if got := cur.Offset(); got != 0 {
		t.Fatalf("Offset() after Reset = %d, want 0", got)
	}
	if got := cur.Delivered(); got != 0 {
		t.Fatalf("Delivered() after Reset = %d, want 0", got)
	}
}

var errSourceUnavailable = errors.New("fake source unavailable")

func TestSourceErrorPropagates(t *testing.T) {
	src := newFakeSource(5, 5)
	cur, err := New(src, 0, 8)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	src.setErr(errSourceUnavailable)
	if _, err := cur.Next(); !errors.Is(err, errSourceUnavailable) {
		t.Fatalf("Next() error = %v, want %v", err, errSourceUnavailable)
	}
	if _, err := cur.NextBatch(4); !errors.Is(err, errSourceUnavailable) {
		t.Fatalf("NextBatch() error = %v, want %v", err, errSourceUnavailable)
	}
}

func TestConcurrentNextIsRace(t *testing.T) {
	const n = 2000
	src := newFakeSource(n, n)
	cur, err := New(src, 0, 17) // an odd batch size stresses the buffer boundary
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	const workers = 8
	var mu sync.Mutex
	seen := make(map[uint64]bool, n)
	var wg sync.WaitGroup
	wg.Add(workers)
	for w := 0; w < workers; w++ {
		go func() {
			defer wg.Done()
			for {
				r, err := cur.Next()
				if errs.KindOf(err) == errs.KindExhausted {
					return
				}
				if err != nil {
					t.Errorf("Next(): %v", err)
					return
				}
				mu.Lock()
				seen[r.Offset] = true
				mu.Unlock()
			}
		}()
	}
	wg.Wait()

	if len(seen) != n {
		t.Fatalf("delivered %d distinct offsets, want %d", len(seen), n)
	}
	if got := cur.Delivered(); got != n {
		t.Fatalf("Delivered() = %d, want %d", got, n)
	}
}
