package journal

import (
	"sync"
	"testing"

	"github.com/nineteen1026-pixel/logspine/internal/errs"
	"github.com/nineteen1026-pixel/logspine/internal/record"
)

func TestReadRoundTrip(t *testing.T) {
	j, clk := openTestJournal(t, nil)
	want := [][]byte{[]byte("v0"), []byte("v1"), []byte("v2")}
	for _, v := range want {
		if _, err := j.Append(record.New(clk, []byte("k"), v)); err != nil {
			t.Fatalf("Append: %v", err)
		}
	}
	for i, v := range want {
		r, err := j.Read(uint64(i))
		if err != nil {
			t.Fatalf("Read(%d): %v", i, err)
		}
		if string(r.Value) != string(v) {
			t.Fatalf("Read(%d).Value = %q, want %q", i, r.Value, v)
		}
	}
}

func TestReadOutOfRange(t *testing.T) {
	j, clk := openTestJournal(t, nil)
	if _, err := j.Append(record.New(clk, nil, nil)); err != nil {
		t.Fatalf("Append: %v", err)
	}
	if _, err := j.Read(1); errs.KindOf(err) != errs.KindNotFound {
		t.Fatalf("Read(next offset) kind = %v, want KindNotFound", errs.KindOf(err))
	}
	if _, err := j.Read(100); errs.KindOf(err) != errs.KindNotFound {
		t.Fatalf("Read(far future) kind = %v, want KindNotFound", errs.KindOf(err))
	}
}

func TestReadFromAcrossSegments(t *testing.T) {
	sample := record.EncodedLen(record.Record{Kind: record.KindData, Key: []byte("key"), Value: []byte("value")})
	j, clk := openTestJournal(t, func(o *Options) {
		o.SegmentMaxBytes = int64(sample)*2 + 1
	})
	const n = 11
	for i := 0; i < n; i++ {
		if _, err := j.Append(record.New(clk, []byte("key"), []byte("value"))); err != nil {
			t.Fatalf("Append(%d): %v", i, err)
		}
	}
	if j.SegmentCount() < 3 {
		t.Fatalf("SegmentCount() = %d, want at least 3 to exercise a multi-segment read", j.SegmentCount())
	}

	rs, err := j.ReadFrom(2, 5)
	if err != nil {
		t.Fatalf("ReadFrom(2,5): %v", err)
	}
	if len(rs) != 5 {
		t.Fatalf("ReadFrom(2,5) returned %d records, want 5", len(rs))
	}
	for i, r := range rs {
		if r.Offset != uint64(2+i) {
			t.Fatalf("record %d has Offset %d, want %d", i, r.Offset, 2+i)
		}
	}

	all, err := j.ReadFrom(0, 0)
	if err != nil {
		t.Fatalf("ReadFrom(0,0): %v", err)
	}
	if len(all) != n {
		t.Fatalf("ReadFrom(0,0) returned %d records, want %d", len(all), n)
	}
}

func TestReadFromAtNextOffsetReturnsEmpty(t *testing.T) {
	j, clk := openTestJournal(t, nil)
	if _, err := j.Append(record.New(clk, nil, nil)); err != nil {
		t.Fatalf("Append: %v", err)
	}
	rs, err := j.ReadFrom(j.NextOffset(), 10)
	if err != nil {
		t.Fatalf("ReadFrom(NextOffset): %v", err)
	}
	if len(rs) != 0 {
		t.Fatalf("ReadFrom(NextOffset) = %v, want empty", rs)
	}
}

func TestReadFromOutOfRange(t *testing.T) {
	j, clk := openTestJournal(t, nil)
	if _, err := j.Append(record.New(clk, nil, nil)); err != nil {
		t.Fatalf("Append: %v", err)
	}
	if _, err := j.ReadFrom(j.NextOffset()+1, 1); errs.KindOf(err) != errs.KindNotFound {
		t.Fatalf("ReadFrom(past next+1) kind = %v, want KindNotFound", errs.KindOf(err))
	}
}

func TestSegmentsReflectsManifest(t *testing.T) {
	sample := record.EncodedLen(record.Record{Kind: record.KindData, Key: []byte("key"), Value: []byte("value")})
	j, clk := openTestJournal(t, func(o *Options) {
		o.SegmentMaxBytes = int64(sample)*2 + 1
	})
	for i := 0; i < 6; i++ {
		if _, err := j.Append(record.New(clk, []byte("key"), []byte("value"))); err != nil {
			t.Fatalf("Append(%d): %v", i, err)
		}
	}
	segs := j.Segments()
	if len(segs) != j.SegmentCount() {
		t.Fatalf("len(Segments()) = %d, want %d", len(segs), j.SegmentCount())
	}
	for i, s := range segs {
		if i < len(segs)-1 && !s.Sealed {
			t.Fatalf("segment %d (base %d) is not sealed but is not the last segment", i, s.BaseOffset)
		}
		if i == len(segs)-1 && s.Sealed {
			t.Fatalf("last segment (base %d) is sealed but is the active segment", s.BaseOffset)
		}
	}
}

func TestDeleteSegmentsRejectsActiveSegment(t *testing.T) {
	j, clk := openTestJournal(t, nil)
	if _, err := j.Append(record.New(clk, nil, nil)); err != nil {
		t.Fatalf("Append: %v", err)
	}
	active, _ := j.segs.Active()
	n, err := j.DeleteSegments([]uint64{active.BaseOffset()})
	if errs.KindOf(err) != errs.KindInvalid {
		t.Fatalf("DeleteSegments(active) kind = %v, want KindInvalid", errs.KindOf(err))
	}
	if n != 0 {
		t.Fatalf("DeleteSegments(active) deleted %d, want 0", n)
	}
}

func TestDeleteSegmentsAdvancesStartOffset(t *testing.T) {
	sample := record.EncodedLen(record.Record{Kind: record.KindData, Key: []byte("key"), Value: []byte("value")})
	j, clk := openTestJournal(t, func(o *Options) {
		o.SegmentMaxBytes = int64(sample)*2 + 1
	})
	for i := 0; i < 9; i++ {
		if _, err := j.Append(record.New(clk, []byte("key"), []byte("value"))); err != nil {
			t.Fatalf("Append(%d): %v", i, err)
		}
	}
	sealedBases := []uint64{}
	for _, s := range j.Segments() {
		if s.Sealed {
			sealedBases = append(sealedBases, s.BaseOffset)
		}
	}
	if len(sealedBases) == 0 {
		t.Fatalf("expected at least one sealed segment to delete")
	}
	before := j.StartOffset()
	deleted, err := j.DeleteSegments(sealedBases)
	if err != nil {
		t.Fatalf("DeleteSegments: %v", err)
	}
	if deleted != len(sealedBases) {
		t.Fatalf("DeleteSegments deleted %d, want %d", deleted, len(sealedBases))
	}
	if got := j.StartOffset(); got <= before {
		t.Fatalf("StartOffset() = %d, want > %d after deleting the oldest segments", got, before)
	}
	for _, base := range sealedBases {
		if _, err := j.Read(base); errs.KindOf(err) != errs.KindNotFound {
			t.Fatalf("Read(%d) after deletion kind = %v, want KindNotFound", base, errs.KindOf(err))
		}
	}
}

func TestDeleteSegmentsIgnoresUnknownBaseOffsets(t *testing.T) {
	j, clk := openTestJournal(t, nil)
	if _, err := j.Append(record.New(clk, nil, nil)); err != nil {
		t.Fatalf("Append: %v", err)
	}
	deleted, err := j.DeleteSegments([]uint64{9999})
	if err != nil {
		t.Fatalf("DeleteSegments(unknown): %v", err)
	}
	if deleted != 0 {
		t.Fatalf("DeleteSegments(unknown) deleted %d, want 0", deleted)
	}
}

func TestConcurrentReadsDuringSerialAppends(t *testing.T) {
	j, clk := openTestJournal(t, nil)
	const total = 200
	var wg sync.WaitGroup
	stop := make(chan struct{})

	for r := 0; r < 4; r++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				n := j.NextOffset()
				if n == 0 {
					continue
				}
				if _, err := j.Read(n - 1); err != nil && errs.KindOf(err) != errs.KindNotFound {
					t.Errorf("Read: %v", err)
				}
				if _, err := j.ReadFrom(0, 10); err != nil {
					t.Errorf("ReadFrom: %v", err)
				}
			}
		}()
	}

	for i := 0; i < total; i++ {
		if _, err := j.Append(record.New(clk, []byte("k"), []byte("v"))); err != nil {
			t.Fatalf("Append(%d): %v", i, err)
		}
	}
	close(stop)
	wg.Wait()

	if got := j.NextOffset(); got != total {
		t.Fatalf("NextOffset() = %d, want %d", got, total)
	}
}
