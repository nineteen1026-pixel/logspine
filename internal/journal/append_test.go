package journal

import (
	"testing"

	"github.com/nineteen1026-pixel/logspine/internal/clock"
	"github.com/nineteen1026-pixel/logspine/internal/errs"
	"github.com/nineteen1026-pixel/logspine/internal/record"
)

func TestAppendIgnoresCallerOffsetAndIsSequential(t *testing.T) {
	j, clk := openTestJournal(t, nil)
	r := record.New(clk, []byte("k"), []byte("v"))
	r.Offset = 999 // must be overwritten, not honored
	offset, err := j.Append(r)
	if err != nil {
		t.Fatalf("Append: %v", err)
	}
	if offset != 0 {
		t.Fatalf("first Append offset = %d, want 0", offset)
	}
	next, err := j.Append(record.New(clk, []byte("k2"), nil))
	if err != nil {
		t.Fatalf("Append: %v", err)
	}
	if next != 1 {
		t.Fatalf("second Append offset = %d, want 1", next)
	}
	if j.NextOffset() != 2 {
		t.Fatalf("NextOffset() = %d, want 2", j.NextOffset())
	}
}

func TestAppendRejectsInvalidRecordWithoutSideEffects(t *testing.T) {
	j, clk := openTestJournal(t, nil)
	bad := record.NewTombstone(clk, nil) // tombstone with no key is invalid
	if _, err := j.Append(bad); errs.KindOf(err) != errs.KindInvalid {
		t.Fatalf("Append(invalid) kind = %v, want KindInvalid", errs.KindOf(err))
	}
	if j.NextOffset() != 0 {
		t.Fatalf("NextOffset() after rejected append = %d, want 0", j.NextOffset())
	}
	if j.SegmentCount() != 1 {
		t.Fatalf("SegmentCount() after rejected append = %d, want 1 (no spurious roll)", j.SegmentCount())
	}
}

func TestAppendOnClosedJournal(t *testing.T) {
	j, clk := openTestJournal(t, nil)
	if err := j.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, err := j.Append(record.New(clk, nil, nil)); errs.KindOf(err) != errs.KindClosed {
		t.Fatalf("Append kind = %v, want KindClosed", errs.KindOf(err))
	}
	if _, err := j.AppendBatch([]record.Record{record.New(clk, nil, nil)}); errs.KindOf(err) != errs.KindClosed {
		t.Fatalf("AppendBatch kind = %v, want KindClosed", errs.KindOf(err))
	}
	if err := j.Sync(); errs.KindOf(err) != errs.KindClosed {
		t.Fatalf("Sync kind = %v, want KindClosed", errs.KindOf(err))
	}
}

func TestAppendBatchReturnsOffsetsUpToTheFailure(t *testing.T) {
	j, clk := openTestJournal(t, nil)
	rs := []record.Record{
		record.New(clk, []byte("a"), nil),
		record.New(clk, []byte("b"), nil),
		record.NewTombstone(clk, nil), // invalid: stops the batch here
		record.New(clk, []byte("d"), nil),
	}
	offsets, err := j.AppendBatch(rs)
	if errs.KindOf(err) != errs.KindInvalid {
		t.Fatalf("AppendBatch kind = %v, want KindInvalid", errs.KindOf(err))
	}
	if len(offsets) != 2 || offsets[0] != 0 || offsets[1] != 1 {
		t.Fatalf("AppendBatch offsets = %v, want [0 1]", offsets)
	}
	if j.NextOffset() != 2 {
		t.Fatalf("NextOffset() = %d, want 2", j.NextOffset())
	}
}

func TestAppendBatchAllSucceed(t *testing.T) {
	j, clk := openTestJournal(t, nil)
	rs := []record.Record{
		record.New(clk, []byte("a"), nil),
		record.New(clk, []byte("b"), nil),
		record.New(clk, []byte("c"), nil),
	}
	offsets, err := j.AppendBatch(rs)
	if err != nil {
		t.Fatalf("AppendBatch: %v", err)
	}
	if len(offsets) != 3 || offsets[0] != 0 || offsets[1] != 1 || offsets[2] != 2 {
		t.Fatalf("AppendBatch offsets = %v, want [0 1 2]", offsets)
	}
}

func TestRollsAcrossMultipleSegmentsBySize(t *testing.T) {
	calibration := clock.NewManualEpoch()
	sample := record.New(calibration, []byte("key"), []byte("value"))
	perRecord := int64(record.EncodedLen(sample))

	j, clk := openTestJournal(t, func(o *Options) {
		o.SegmentMaxBytes = perRecord*2 + 1 // room for 2 records per segment
	})
	const n = 9
	for i := 0; i < n; i++ {
		if _, err := j.Append(record.New(clk, []byte("key"), []byte("value"))); err != nil {
			t.Fatalf("Append(%d): %v", i, err)
		}
	}
	if got := j.SegmentCount(); got <= 1 {
		t.Fatalf("SegmentCount() = %d, want > 1 after rolling", got)
	}
	if got := j.NextOffset(); got != n {
		t.Fatalf("NextOffset() = %d, want %d", got, n)
	}

	rs, err := j.ReadFrom(0, 0)
	if err != nil {
		t.Fatalf("ReadFrom: %v", err)
	}
	if len(rs) != n {
		t.Fatalf("ReadFrom returned %d records, want %d", len(rs), n)
	}
	for i, r := range rs {
		if r.Offset != uint64(i) {
			t.Fatalf("record %d has Offset %d, want %d", i, r.Offset, i)
		}
	}
}

func TestOversizedRecordNeverRollsAnEmptySegment(t *testing.T) {
	j, clk := openTestJournal(t, func(o *Options) {
		o.SegmentMaxBytes = 4 // smaller than any real record
	})
	if _, err := j.Append(record.New(clk, []byte("k"), []byte("a value bigger than four bytes"))); err != nil {
		t.Fatalf("Append: %v", err)
	}
	if got := j.SegmentCount(); got != 1 {
		t.Fatalf("SegmentCount() after one oversized record = %d, want 1", got)
	}
	// The active segment is no longer empty, so the next append must roll.
	if _, err := j.Append(record.New(clk, []byte("k"), []byte("another oversized value"))); err != nil {
		t.Fatalf("Append: %v", err)
	}
	if got := j.SegmentCount(); got != 2 {
		t.Fatalf("SegmentCount() after second record = %d, want 2", got)
	}
}

func TestSyncPersistsManifestAndResetsScheduler(t *testing.T) {
	j, clk := openTestJournal(t, func(o *Options) {
		o.Flush.MaxRecords = 1000 // avoid an automatic flush inside Append
		o.Flush.MaxBytes = 1 << 30
		o.Flush.MaxInterval = 0
	})
	if _, err := j.Append(record.New(clk, []byte("k"), []byte("v"))); err != nil {
		t.Fatalf("Append: %v", err)
	}
	before := j.Metrics().Counter("journal.syncs").Value()
	if err := j.Sync(); err != nil {
		t.Fatalf("Sync: %v", err)
	}
	after := j.Metrics().Counter("journal.syncs").Value()
	if after != before+1 {
		t.Fatalf("journal.syncs went from %d to %d, want +1", before, after)
	}
	if got := j.Manifest().Len(); got != 1 {
		t.Fatalf("Manifest().Len() = %d, want 1", got)
	}
}

func TestAppendMetricsAccumulate(t *testing.T) {
	j, clk := openTestJournal(t, nil)
	for i := 0; i < 4; i++ {
		if _, err := j.Append(record.New(clk, []byte("k"), []byte("v"))); err != nil {
			t.Fatalf("Append: %v", err)
		}
	}
	if got := j.Metrics().Counter("journal.appends").Value(); got != 4 {
		t.Fatalf("journal.appends = %d, want 4", got)
	}
	if got := j.Metrics().Gauge("journal.next_offset").Value(); got != 4 {
		t.Fatalf("journal.next_offset = %d, want 4", got)
	}
}
