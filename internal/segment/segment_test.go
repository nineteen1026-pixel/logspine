package segment

import (
	"bytes"
	"os"
	"sync"
	"testing"

	"github.com/nineteen1026-pixel/logspine/internal/clock"
	"github.com/nineteen1026-pixel/logspine/internal/errs"
	"github.com/nineteen1026-pixel/logspine/internal/record"
)

func rec(c clock.Clock, offset uint64, key, value string) record.Record {
	r := record.New(c, []byte(key), []byte(value))
	r.Offset = offset
	return r
}

func TestAppendAndRead(t *testing.T) {
	dir := t.TempDir()
	c := clock.NewManualEpoch()
	seg, err := Create(dir, 0, 16)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	defer seg.Close()

	for i := uint64(0); i < 5; i++ {
		if _, err := seg.Append(rec(c, i, "k", "v")); err != nil {
			t.Fatalf("Append(%d): %v", i, err)
		}
	}
	if got, want := seg.Count(), 5; got != want {
		t.Fatalf("Count() = %d, want %d", got, want)
	}
	if got, want := seg.NextOffset(), uint64(5); got != want {
		t.Fatalf("NextOffset() = %d, want %d", got, want)
	}

	got, err := seg.Read(3)
	if err != nil {
		t.Fatalf("Read(3): %v", err)
	}
	if got.Offset != 3 || string(got.Key) != "k" || string(got.Value) != "v" {
		t.Fatalf("Read(3) = %+v", got)
	}
}

func TestAppendRejectsOutOfSequence(t *testing.T) {
	dir := t.TempDir()
	c := clock.NewManualEpoch()
	seg, err := Create(dir, 0, DefaultTestInterval)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	defer seg.Close()

	if _, err := seg.Append(rec(c, 1, "k", "v")); errs.KindOf(err) != errs.KindInvalid {
		t.Fatalf("Append with wrong offset returned kind %v, want KindInvalid", errs.KindOf(err))
	}
	if _, err := seg.Append(rec(c, 0, "k", "v")); err != nil {
		t.Fatalf("Append(0): %v", err)
	}
	if _, err := seg.Append(rec(c, 0, "k", "v")); errs.KindOf(err) != errs.KindInvalid {
		t.Fatalf("repeat Append(0) returned kind %v, want KindInvalid", errs.KindOf(err))
	}
}

func TestCreateConflict(t *testing.T) {
	dir := t.TempDir()
	seg, err := Create(dir, 0, DefaultTestInterval)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	defer seg.Close()

	if _, err := Create(dir, 0, DefaultTestInterval); errs.KindOf(err) != errs.KindConflict {
		t.Fatalf("second Create returned kind %v, want KindConflict", errs.KindOf(err))
	}
}

func TestOpenMissing(t *testing.T) {
	if _, err := Open(t.TempDir(), 0, DefaultTestInterval); errs.KindOf(err) != errs.KindNotFound {
		t.Fatalf("Open of a missing segment returned kind %v, want KindNotFound", errs.KindOf(err))
	}
}

func TestReopenPreservesState(t *testing.T) {
	dir := t.TempDir()
	c := clock.NewManualEpoch()
	seg, err := Create(dir, 100, 8)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	for i := uint64(0); i < 4; i++ {
		if _, err := seg.Append(rec(c, 100+i, "key", "value")); err != nil {
			t.Fatalf("Append: %v", err)
		}
	}
	wantBytes := seg.Bytes()
	if err := seg.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	reopened, err := Open(dir, 100, 8)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer reopened.Close()

	if got := reopened.NextOffset(); got != 104 {
		t.Fatalf("NextOffset() after reopen = %d, want 104", got)
	}
	if got := reopened.Count(); got != 4 {
		t.Fatalf("Count() after reopen = %d, want 4", got)
	}
	if got := reopened.Bytes(); got != wantBytes {
		t.Fatalf("Bytes() after reopen = %d, want %d", got, wantBytes)
	}
	r, err := reopened.Read(102)
	if err != nil {
		t.Fatalf("Read(102) after reopen: %v", err)
	}
	if r.Offset != 102 {
		t.Fatalf("Read(102) = %+v", r)
	}
	if _, err := reopened.Append(rec(c, 104, "key", "value")); err != nil {
		t.Fatalf("Append after reopen: %v", err)
	}
}

func TestReadOutOfRange(t *testing.T) {
	dir := t.TempDir()
	c := clock.NewManualEpoch()
	seg, err := Create(dir, 10, DefaultTestInterval)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	defer seg.Close()
	if _, err := seg.Append(rec(c, 10, "k", "v")); err != nil {
		t.Fatalf("Append: %v", err)
	}
	if _, err := seg.Read(9); errs.KindOf(err) != errs.KindNotFound {
		t.Fatalf("Read(9) returned kind %v, want KindNotFound", errs.KindOf(err))
	}
	if _, err := seg.Read(11); errs.KindOf(err) != errs.KindNotFound {
		t.Fatalf("Read(11) returned kind %v, want KindNotFound", errs.KindOf(err))
	}
}

func TestReadFromStopsAtEnd(t *testing.T) {
	dir := t.TempDir()
	c := clock.NewManualEpoch()
	seg, err := Create(dir, 0, DefaultTestInterval)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	defer seg.Close()
	for i := uint64(0); i < 6; i++ {
		if _, err := seg.Append(rec(c, i, "k", "v")); err != nil {
			t.Fatalf("Append: %v", err)
		}
	}

	all, err := seg.ReadFrom(2, 0)
	if err != nil {
		t.Fatalf("ReadFrom(2, 0): %v", err)
	}
	if len(all) != 4 {
		t.Fatalf("ReadFrom(2, 0) returned %d records, want 4", len(all))
	}
	if all[0].Offset != 2 || all[len(all)-1].Offset != 5 {
		t.Fatalf("ReadFrom(2, 0) returned unexpected offsets: %+v", all)
	}

	limited, err := seg.ReadFrom(2, 2)
	if err != nil {
		t.Fatalf("ReadFrom(2, 2): %v", err)
	}
	if len(limited) != 2 {
		t.Fatalf("ReadFrom(2, 2) returned %d records, want 2", len(limited))
	}

	empty, err := seg.ReadFrom(6, 0)
	if err != nil {
		t.Fatalf("ReadFrom at NextOffset must not error, got %v", err)
	}
	if len(empty) != 0 {
		t.Fatalf("ReadFrom at NextOffset returned %d records, want 0", len(empty))
	}

	if _, err := seg.ReadFrom(7, 0); errs.KindOf(err) != errs.KindNotFound {
		t.Fatalf("ReadFrom past NextOffset returned kind %v, want KindNotFound", errs.KindOf(err))
	}
}

// TestReadFromResultOwnership locks in the ownership contract: a caller
// that holds a previous ReadFrom result across a later, non overlapping
// ReadFrom sees no mutation. This is the bug where a shared scratch slice
// let the second read overwrite the first reader's records.
func TestReadFromResultOwnership(t *testing.T) {
	dir := t.TempDir()
	c := clock.NewManualEpoch()
	seg, err := Create(dir, 0, DefaultTestInterval)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	defer seg.Close()
	for i, v := range []string{"zero", "one", "two", "three"} {
		if _, err := seg.Append(rec(c, uint64(i), v, "value-"+v)); err != nil {
			t.Fatalf("Append(%d): %v", i, err)
		}
	}

	first, err := seg.ReadFrom(0, 2)
	if err != nil {
		t.Fatalf("ReadFrom(0, 2): %v", err)
	}
	if len(first) != 2 {
		t.Fatalf("ReadFrom(0, 2) returned %d records, want 2", len(first))
	}
	// Snapshot what the caller is entitled to keep.
	snap := make([]record.Record, len(first))
	for i, r := range first {
		snap[i] = r.Clone()
	}

	if _, err := seg.ReadFrom(2, 2); err != nil {
		t.Fatalf("ReadFrom(2, 2): %v", err)
	}

	for i, want := range snap {
		got := first[i]
		if got.Offset != want.Offset {
			t.Fatalf("first[%d].Offset = %d, want %d (result mutated by a later read)", i, got.Offset, want.Offset)
		}
		if !bytes.Equal(got.Key, want.Key) {
			t.Fatalf("first[%d].Key = %q, want %q (result mutated by a later read)", i, got.Key, want.Key)
		}
		if !bytes.Equal(got.Value, want.Value) {
			t.Fatalf("first[%d].Value = %q, want %q (result mutated by a later read)", i, got.Value, want.Value)
		}
	}
}

// TestReadFromConcurrentReaders keeps a ReadFrom result across concurrent,
// overlapping reads and appends, so the race detector and the ownership
// contract both have to hold under contention.
func TestReadFromConcurrentReaders(t *testing.T) {
	dir := t.TempDir()
	c := clock.NewManualEpoch()
	seg, err := Create(dir, 0, 4)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	defer seg.Close()
	for i := 0; i < 8; i++ {
		if _, err := seg.Append(rec(c, uint64(i), "k", "v")); err != nil {
			t.Fatalf("Append(%d): %v", i, err)
		}
	}

	first, err := seg.ReadFrom(0, 2)
	if err != nil {
		t.Fatalf("ReadFrom(0, 2): %v", err)
	}
	snap := make([]record.Record, len(first))
	for i, r := range first {
		snap[i] = r.Clone()
	}

	var wg sync.WaitGroup
	for range 50 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 20 {
				_, _ = seg.ReadFrom(2, 4)
				_, _ = seg.ReadFrom(0, 0)
				_, _ = seg.Read(0)
			}
		}()
	}
	wg.Wait()

	for i, want := range snap {
		if got := first[i]; got.Offset != want.Offset || !bytes.Equal(got.Key, want.Key) || !bytes.Equal(got.Value, want.Value) {
			t.Fatalf("first[%d] mutated by concurrent readers: got %+v, want %+v", i, got, want)
		}
	}
}

func TestReadDoesNotAliasBuffer(t *testing.T) {
	dir := t.TempDir()
	c := clock.NewManualEpoch()
	seg, err := Create(dir, 0, DefaultTestInterval)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	defer seg.Close()
	if _, err := seg.Append(rec(c, 0, "key", "value")); err != nil {
		t.Fatalf("Append: %v", err)
	}

	first, err := seg.Read(0)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	first.Key[0] = 'X'
	first.Value[0] = 'Y'

	second, err := seg.Read(0)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if !bytes.Equal(second.Key, []byte("key")) || !bytes.Equal(second.Value, []byte("value")) {
		t.Fatalf("mutating a Read result affected the segment: %+v", second)
	}
}

func TestCloseIsIdempotentAndBlocksAppend(t *testing.T) {
	dir := t.TempDir()
	c := clock.NewManualEpoch()
	seg, err := Create(dir, 0, DefaultTestInterval)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := seg.Close(); err != nil {
		t.Fatalf("first Close: %v", err)
	}
	if err := seg.Close(); err != nil {
		t.Fatalf("second Close must be a no-op, got %v", err)
	}
	if _, err := seg.Append(rec(c, 0, "k", "v")); errs.KindOf(err) != errs.KindClosed {
		t.Fatalf("Append after Close returned kind %v, want KindClosed", errs.KindOf(err))
	}
	if err := seg.Sync(); errs.KindOf(err) != errs.KindClosed {
		t.Fatalf("Sync after Close returned kind %v, want KindClosed", errs.KindOf(err))
	}
}

func TestTornTailScanAndTruncate(t *testing.T) {
	dir := t.TempDir()
	c := clock.NewManualEpoch()
	seg, err := Create(dir, 0, DefaultTestInterval)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	defer seg.Close()
	for i := uint64(0); i < 3; i++ {
		if _, err := seg.Append(rec(c, i, "key", "value")); err != nil {
			t.Fatalf("Append: %v", err)
		}
	}
	cleanBytes := seg.Bytes()

	f, err := os.OpenFile(seg.Path(), os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatalf("opening segment file for corruption: %v", err)
	}
	if _, err := f.Write([]byte{0x01, 0x02, 0x03}); err != nil {
		t.Fatalf("writing torn tail: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("closing corruption handle: %v", err)
	}

	res, err := seg.Scan()
	if err != nil {
		t.Fatalf("Scan on a torn tail must not error, got %v", err)
	}
	if !res.Torn {
		t.Fatalf("Scan did not detect the torn tail: %+v", res)
	}
	if res.Records != 3 {
		t.Fatalf("Scan().Records = %d, want 3", res.Records)
	}
	if res.Bytes != cleanBytes {
		t.Fatalf("Scan().Bytes = %d, want %d", res.Bytes, cleanBytes)
	}

	if err := seg.Truncate(res.Bytes); err != nil {
		t.Fatalf("Truncate: %v", err)
	}
	clean, err := seg.Scan()
	if err != nil {
		t.Fatalf("Scan after Truncate: %v", err)
	}
	if clean.Torn {
		t.Fatalf("Scan after Truncate still reports a torn tail: %+v", clean)
	}
	if clean.Records != 3 || clean.Bytes != cleanBytes {
		t.Fatalf("Scan after Truncate = %+v, want 3 records and %d bytes", clean, cleanBytes)
	}
	if seg.Count() != 3 || seg.Bytes() != cleanBytes {
		t.Fatalf("segment state after Truncate = count %d bytes %d, want 3 and %d", seg.Count(), seg.Bytes(), cleanBytes)
	}
}

func TestTruncateRejectsOutOfRange(t *testing.T) {
	dir := t.TempDir()
	c := clock.NewManualEpoch()
	seg, err := Create(dir, 0, DefaultTestInterval)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	defer seg.Close()
	if _, err := seg.Append(rec(c, 0, "k", "v")); err != nil {
		t.Fatalf("Append: %v", err)
	}
	if err := seg.Truncate(-1); errs.KindOf(err) != errs.KindInvalid {
		t.Fatalf("Truncate(-1) returned kind %v, want KindInvalid", errs.KindOf(err))
	}
	if err := seg.Truncate(seg.Bytes() + 1); errs.KindOf(err) != errs.KindInvalid {
		t.Fatalf("Truncate past Bytes() returned kind %v, want KindInvalid", errs.KindOf(err))
	}
}

func TestConcurrentReadDuringAppend(t *testing.T) {
	dir := t.TempDir()
	c := clock.NewManualEpoch()
	seg, err := Create(dir, 0, 4)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	defer seg.Close()

	const total = 200
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := uint64(0); i < total; i++ {
			if _, err := seg.Append(rec(c, i, "k", "v")); err != nil {
				t.Errorf("Append(%d): %v", i, err)
				return
			}
		}
	}()

	for i := 0; i < 50; i++ {
		_, _ = seg.Read(0)
		_, _ = seg.ReadFrom(0, 5)
		_ = seg.Count()
		_ = seg.Bytes()
		_ = seg.NextOffset()
	}
	wg.Wait()

	if got := seg.Count(); got != total {
		t.Fatalf("Count() = %d, want %d", got, total)
	}
}

// DefaultTestInterval is a small, deterministic interval that keeps the
// sparse index dense enough for tests to exercise Lookup without needing
// thousands of records.
const DefaultTestInterval = 32
