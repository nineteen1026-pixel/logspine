package recovery

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/nineteen1026-pixel/logspine/internal/clock"
	"github.com/nineteen1026-pixel/logspine/internal/errs"
	"github.com/nineteen1026-pixel/logspine/internal/fsutil"
	"github.com/nineteen1026-pixel/logspine/internal/manifest"
	"github.com/nineteen1026-pixel/logspine/internal/record"
	"github.com/nineteen1026-pixel/logspine/internal/segment"
)

const interval = 16

// rec builds a data record addressed at offset, mirroring the helper the
// segment package's own tests use.
func rec(c clock.Clock, offset uint64, key, value string) record.Record {
	r := record.New(c, []byte(key), []byte(value))
	r.Offset = offset
	return r
}

// writeSegment creates a segment at base holding n records and returns the
// path it was written to, closing it before returning so the file reflects
// exactly what a crashed process would have left on disk.
func writeSegment(t *testing.T, dir string, base uint64, n int) string {
	t.Helper()
	c := clock.NewManualEpoch()
	seg, err := segment.Create(dir, base, interval)
	if err != nil {
		t.Fatalf("segment.Create(%d): %v", base, err)
	}
	for i := 0; i < n; i++ {
		if _, err := seg.Append(rec(c, base+uint64(i), "key", "value")); err != nil {
			t.Fatalf("Append: %v", err)
		}
	}
	if err := seg.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	return seg.Path()
}

// appendTornTail appends bytes onto path that look like the start of a
// frame but never complete one, the shape a crash mid write leaves behind.
func appendTornTail(t *testing.T, path string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, fsutil.FilePerm)
	if err != nil {
		t.Fatalf("open for append: %v", err)
	}
	defer f.Close()
	if _, err := f.Write([]byte{0x05, 0x01, 0x02}); err != nil {
		t.Fatalf("write torn tail: %v", err)
	}
}

func TestOptionsValidate(t *testing.T) {
	if err := (Options{}).Validate(); errs.KindOf(err) != errs.KindInvalid {
		t.Fatalf("empty Options returned kind %v, want KindInvalid", errs.KindOf(err))
	}
	if err := (Options{Dir: "x"}).Validate(); errs.KindOf(err) != errs.KindInvalid {
		t.Fatalf("zero IndexInterval returned kind %v, want KindInvalid", errs.KindOf(err))
	}
	if err := (Options{Dir: "x", IndexInterval: -1}).Validate(); errs.KindOf(err) != errs.KindInvalid {
		t.Fatalf("negative IndexInterval returned kind %v, want KindInvalid", errs.KindOf(err))
	}
	if err := (Options{Dir: "x", IndexInterval: 1}).Validate(); err != nil {
		t.Fatalf("valid Options rejected: %v", err)
	}
}

func TestDiscoverMissingDir(t *testing.T) {
	offsets, err := Discover(filepath.Join(t.TempDir(), "does-not-exist"))
	if err != nil || offsets != nil {
		t.Fatalf("Discover(missing) = %v, %v, want nil, nil", offsets, err)
	}
}

func TestDiscoverSortsByOffset(t *testing.T) {
	dir := t.TempDir()
	writeSegment(t, dir, 20, 1)
	writeSegment(t, dir, 0, 1)
	writeSegment(t, dir, 5, 1)

	offsets, err := Discover(dir)
	if err != nil {
		t.Fatalf("Discover: %v", err)
	}
	want := []uint64{0, 5, 20}
	if len(offsets) != len(want) {
		t.Fatalf("Discover = %v, want %v", offsets, want)
	}
	for i, o := range want {
		if offsets[i] != o {
			t.Fatalf("Discover[%d] = %d, want %d", i, offsets[i], o)
		}
	}
}

func TestRunEmptyDirectory(t *testing.T) {
	dir := t.TempDir()
	report, err := Run(Options{Dir: dir, IndexInterval: interval})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if report.Segments != 0 || report.Records != 0 || report.NextOffset != 0 {
		t.Fatalf("Run on an empty dir = %+v, want zero counts", report)
	}
	if !report.Healthy() {
		t.Fatalf("Healthy() = false for an empty stream")
	}
	if report.RebuiltManifest {
		t.Fatalf("RebuiltManifest = true for an empty stream, want false")
	}
}

func TestRunCleanMultiSegment(t *testing.T) {
	dir := t.TempDir()
	writeSegment(t, dir, 0, 3)
	writeSegment(t, dir, 3, 2)

	report, err := Run(Options{Dir: dir, IndexInterval: interval, Clock: clock.NewManualEpoch()})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if report.Segments != 2 || report.Records != 5 || report.NextOffset != 5 {
		t.Fatalf("Run = %+v, want 2 segments, 5 records, NextOffset 5", report)
	}
	if !report.Healthy() || !report.RebuiltManifest {
		t.Fatalf("Run = %+v, want Healthy and RebuiltManifest", report)
	}

	man, err := manifest.Load(dir, clock.NewManualEpoch())
	if err != nil {
		t.Fatalf("manifest.Load: %v", err)
	}
	entries := man.Entries()
	if len(entries) != 2 {
		t.Fatalf("manifest has %d entries, want 2", len(entries))
	}
	if entries[0].BaseOffset != 0 || entries[0].EndOffset != 3 || entries[0].Records != 3 || !entries[0].Sealed {
		t.Fatalf("first entry = %+v", entries[0])
	}
	if entries[1].BaseOffset != 3 || entries[1].EndOffset != 5 || entries[1].Records != 2 || entries[1].Sealed {
		t.Fatalf("second entry = %+v", entries[1])
	}
}

func TestRunTruncatesTornTailOnLastSegment(t *testing.T) {
	dir := t.TempDir()
	writeSegment(t, dir, 0, 3)
	path := writeSegment(t, dir, 3, 2)
	cleanSize, err := fsutil.FileSize(path)
	if err != nil {
		t.Fatalf("FileSize: %v", err)
	}
	appendTornTail(t, path)

	report, err := Run(Options{Dir: dir, IndexInterval: interval, TruncateTorn: true})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !report.Torn {
		t.Fatalf("Report.Torn = false, want true")
	}
	if report.Records != 5 || report.NextOffset != 5 {
		t.Fatalf("Run = %+v, want Records 5, NextOffset 5 (unchanged by the repair)", report)
	}
	if len(report.Repairs) != 1 {
		t.Fatalf("Repairs = %v, want exactly one", report.Repairs)
	}
	repair := report.Repairs[0]
	if repair.BaseOffset != 3 || repair.TruncatedBytes <= 0 {
		t.Fatalf("Repair = %+v, want BaseOffset 3 and positive TruncatedBytes", repair)
	}
	if report.Healthy() {
		t.Fatalf("Healthy() = true, want false after a repair")
	}

	gotSize, err := fsutil.FileSize(path)
	if err != nil {
		t.Fatalf("FileSize: %v", err)
	}
	if gotSize != cleanSize {
		t.Fatalf("file size after truncate = %d, want %d", gotSize, cleanSize)
	}

	man, err := manifest.Load(dir, clock.NewManualEpoch())
	if err != nil {
		t.Fatalf("manifest.Load: %v", err)
	}
	entries := man.Entries()
	if len(entries) != 2 || entries[1].Records != 2 || entries[1].Sealed {
		t.Fatalf("manifest entries = %+v", entries)
	}
}

func TestRunReportOnlyLeavesFileUntouched(t *testing.T) {
	dir := t.TempDir()
	path := writeSegment(t, dir, 0, 3)
	beforeSize, err := fsutil.FileSize(path)
	if err != nil {
		t.Fatalf("FileSize: %v", err)
	}
	appendTornTail(t, path)
	afterAppendSize, err := fsutil.FileSize(path)
	if err != nil {
		t.Fatalf("FileSize: %v", err)
	}

	report, err := Run(Options{Dir: dir, IndexInterval: interval, TruncateTorn: false})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !report.Torn {
		t.Fatalf("Report.Torn = false, want true")
	}
	if len(report.Repairs) != 0 {
		t.Fatalf("Repairs = %v, want none when TruncateTorn is false", report.Repairs)
	}
	if report.Records != 3 {
		t.Fatalf("Records = %d, want 3", report.Records)
	}

	gotSize, err := fsutil.FileSize(path)
	if err != nil {
		t.Fatalf("FileSize: %v", err)
	}
	if gotSize != afterAppendSize || gotSize == beforeSize {
		t.Fatalf("file size = %d, want untouched at %d", gotSize, afterAppendSize)
	}
}

func TestRunTornMiddleSegmentIsCorrupt(t *testing.T) {
	dir := t.TempDir()
	path := writeSegment(t, dir, 0, 2)
	appendTornTail(t, path)
	writeSegment(t, dir, 2, 2)

	if _, err := Run(Options{Dir: dir, IndexInterval: interval}); errs.KindOf(err) != errs.KindCorrupt {
		t.Fatalf("Run with a torn middle segment returned kind %v, want KindCorrupt", errs.KindOf(err))
	}
}

func TestRunCorruptChecksumIsReturned(t *testing.T) {
	dir := t.TempDir()
	path := writeSegment(t, dir, 0, 3)

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	data[len(data)-1] ^= 0xff
	if err := os.WriteFile(path, data, fsutil.FilePerm); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	if _, err := Run(Options{Dir: dir, IndexInterval: interval}); errs.KindOf(err) != errs.KindCorrupt {
		t.Fatalf("Run over a flipped payload byte returned kind %v, want KindCorrupt", errs.KindOf(err))
	}
}

func TestRunClosesSegmentsOnSuccess(t *testing.T) {
	dir := t.TempDir()
	writeSegment(t, dir, 0, 1)

	if _, err := Run(Options{Dir: dir, IndexInterval: interval}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	// A held-open file handle from Run would make a second Create fail with
	// KindConflict regardless, but on some platforms an open handle also
	// blocks removal; reopening the segment for another scan is a more
	// direct probe that Run released it.
	seg, err := segment.Open(dir, 0, interval)
	if err != nil {
		t.Fatalf("segment.Open after Run: %v", err)
	}
	if err := seg.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}
