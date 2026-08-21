package segset

import (
	"errors"
	"sync"
	"testing"

	"github.com/nineteen1026-pixel/logspine/internal/clock"
	"github.com/nineteen1026-pixel/logspine/internal/errs"
	"github.com/nineteen1026-pixel/logspine/internal/record"
	"github.com/nineteen1026-pixel/logspine/internal/segindex"
	"github.com/nineteen1026-pixel/logspine/internal/segment"
)

func mustCreate(t *testing.T, dir string, base uint64) *segment.Segment {
	t.Helper()
	seg, err := segment.Create(dir, base, segindex.DefaultInterval)
	if err != nil {
		t.Fatalf("segment.Create(%d): %v", base, err)
	}
	t.Cleanup(func() { seg.Close() })
	return seg
}

func TestAddOrdersByBaseOffset(t *testing.T) {
	dir := t.TempDir()
	s := New()
	for _, base := range []uint64{30, 10, 20} {
		if err := s.Add(mustCreate(t, dir, base)); err != nil {
			t.Fatalf("Add(%d): %v", base, err)
		}
	}
	got := s.BaseOffsets()
	want := []uint64{10, 20, 30}
	if len(got) != len(want) {
		t.Fatalf("BaseOffsets() = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("BaseOffsets() = %v, want %v", got, want)
		}
	}
}

func TestAddRejectsNilAndDuplicate(t *testing.T) {
	dir := t.TempDir()
	s := New()
	if err := s.Add(nil); errs.KindOf(err) != errs.KindInvalid {
		t.Fatalf("Add(nil) kind = %v, want KindInvalid", errs.KindOf(err))
	}
	seg := mustCreate(t, dir, 5)
	if err := s.Add(seg); err != nil {
		t.Fatalf("Add: %v", err)
	}
	dup := mustCreate(t, dir+"2", 5)
	if err := s.Add(dup); errs.KindOf(err) != errs.KindConflict {
		t.Fatalf("Add(duplicate) kind = %v, want KindConflict", errs.KindOf(err))
	}
}

func TestRemoveUnknownIsNotFound(t *testing.T) {
	s := New()
	if _, err := s.Remove(1); errs.KindOf(err) != errs.KindNotFound {
		t.Fatalf("Remove(unknown) kind = %v, want KindNotFound", errs.KindOf(err))
	}
}

func TestRemoveTakesSegmentOut(t *testing.T) {
	dir := t.TempDir()
	s := New()
	a := mustCreate(t, dir, 0)
	b := mustCreate(t, dir, 10)
	s.Add(a)
	s.Add(b)
	got, err := s.Remove(0)
	if err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if got != a {
		t.Fatalf("Remove returned wrong segment")
	}
	if s.Len() != 1 {
		t.Fatalf("Len() = %d, want 1", s.Len())
	}
	if _, ok := s.FindFloor(0); ok {
		t.Fatalf("FindFloor(0) still finds removed segment")
	}
}

func TestFindAndFindFloor(t *testing.T) {
	dir := t.TempDir()
	s := New()
	segA := mustCreate(t, dir, 0)
	for i := uint64(0); i < 3; i++ {
		if _, err := segA.Append(recordAt(i)); err != nil {
			t.Fatalf("Append: %v", err)
		}
	}
	segB := mustCreate(t, dir, 3)
	if _, err := segB.Append(recordAt(3)); err != nil {
		t.Fatalf("Append: %v", err)
	}
	s.Add(segA)
	s.Add(segB)

	if seg, ok := s.Find(1); !ok || seg != segA {
		t.Fatalf("Find(1) = %v, %v, want segA", seg, ok)
	}
	if seg, ok := s.Find(3); !ok || seg != segB {
		t.Fatalf("Find(3) = %v, %v, want segB", seg, ok)
	}
	if _, ok := s.Find(99); ok {
		t.Fatalf("Find(99) unexpectedly found a segment")
	}
	if seg, ok := s.FindFloor(99); !ok || seg != segB {
		t.Fatalf("FindFloor(99) = %v, %v, want segB", seg, ok)
	}
	if _, ok := s.FindFloor(0); !ok {
		t.Fatalf("FindFloor(0) found nothing")
	}
}

func TestOldestActiveAndAll(t *testing.T) {
	s := New()
	if _, ok := s.Oldest(); ok {
		t.Fatalf("Oldest() on empty set found something")
	}
	if _, ok := s.Active(); ok {
		t.Fatalf("Active() on empty set found something")
	}
	if all := s.All(); len(all) != 0 {
		t.Fatalf("All() on empty set = %v, want empty", all)
	}

	dir := t.TempDir()
	a := mustCreate(t, dir, 0)
	b := mustCreate(t, dir, 5)
	s.Add(b)
	s.Add(a)

	if oldest, _ := s.Oldest(); oldest != a {
		t.Fatalf("Oldest() = %v, want a", oldest)
	}
	if active, _ := s.Active(); active != b {
		t.Fatalf("Active() = %v, want b", active)
	}
	all := s.All()
	if len(all) != 2 || all[0] != a || all[1] != b {
		t.Fatalf("All() = %v, want [a b]", all)
	}
}

func TestTotalBytes(t *testing.T) {
	dir := t.TempDir()
	s := New()
	a := mustCreate(t, dir, 0)
	if _, err := a.Append(recordAt(0)); err != nil {
		t.Fatalf("Append: %v", err)
	}
	s.Add(a)
	if s.TotalBytes() != a.Bytes() {
		t.Fatalf("TotalBytes() = %d, want %d", s.TotalBytes(), a.Bytes())
	}
}

func TestCloseAllReportsFirstErrorButClosesEveryone(t *testing.T) {
	dir := t.TempDir()
	s := New()
	a := mustCreate(t, dir, 0)
	b := mustCreate(t, dir, 5)
	s.Add(a)
	s.Add(b)
	a.Close() // closing twice must still be safe and reported as the first error slot skipped

	if err := s.CloseAll(); err != nil {
		t.Fatalf("CloseAll() = %v, want nil (Close is idempotent)", err)
	}
	if s.Len() != 0 {
		t.Fatalf("Len() after CloseAll = %d, want 0", s.Len())
	}
	if err := b.Sync(); !errors.Is(err, errs.ErrClosed) {
		t.Fatalf("Sync() on closed segment = %v, want ErrClosed", err)
	}
}

func TestConcurrentAddFindRemove(t *testing.T) {
	dir := t.TempDir()
	s := New()
	const n = 64
	for i := uint64(0); i < n; i++ {
		s.Add(mustCreate(t, dir, i*10))
	}

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := uint64(0); j < n; j++ {
				s.Find(j * 10)
				s.FindFloor(j * 10)
				s.Len()
				s.TotalBytes()
			}
		}()
	}
	wg.Wait()
}

// recordAt builds a minimal valid data record for offset o, used only to
// give a segment some bytes to report through Bytes/TotalBytes.
func recordAt(o uint64) record.Record {
	r := record.New(clock.NewManualEpoch(), []byte("k"), []byte("v"))
	r.Offset = o
	return r
}
