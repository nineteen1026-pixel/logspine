package batcher

import (
	"sync"
	"testing"
	"time"

	"github.com/nineteen1026-pixel/logspine/internal/clock"
	"github.com/nineteen1026-pixel/logspine/internal/errs"
	"github.com/nineteen1026-pixel/logspine/internal/record"
)

func TestDefaultLimits(t *testing.T) {
	l := DefaultLimits()
	if l.MaxRecords != 256 || l.MaxBytes != 256<<10 || l.MaxDelay != 5*time.Millisecond {
		t.Fatalf("DefaultLimits() = %+v, unexpected values", l)
	}
	if err := l.Validate(); err != nil {
		t.Fatalf("DefaultLimits().Validate() = %v, want nil", err)
	}
}

func TestLimitsValidate(t *testing.T) {
	cases := []struct {
		name    string
		l       Limits
		wantErr bool
	}{
		{"negative records", Limits{MaxRecords: -1}, true},
		{"negative bytes", Limits{MaxBytes: -1}, true},
		{"negative delay", Limits{MaxDelay: -time.Second}, true},
		{"all zero", Limits{}, true},
		{"records only", Limits{MaxRecords: 1}, false},
		{"bytes only", Limits{MaxBytes: 1}, false},
		{"delay only", Limits{MaxDelay: time.Millisecond}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.l.Validate()
			if tc.wantErr && errs.KindOf(err) != errs.KindInvalid {
				t.Fatalf("Validate() = %v, want KindInvalid", err)
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("Validate() = %v, want nil", err)
			}
		})
	}
}

func TestNewFallsBackOnInvalidLimits(t *testing.T) {
	c := clock.NewManualEpoch()
	b := New(Limits{MaxRecords: -1}, c)
	if got := b.Limits(); got != DefaultLimits() {
		t.Fatalf("Limits() = %+v, want DefaultLimits()", got)
	}
}

func TestAddRejectsInvalidRecord(t *testing.T) {
	c := clock.NewManualEpoch()
	b := New(DefaultLimits(), c)
	bad := record.Record{Kind: 0}
	_, sealed, err := b.Add(bad)
	if err == nil {
		t.Fatalf("Add(invalid record) returned nil error")
	}
	if sealed {
		t.Fatalf("Add(invalid record) sealed a batch")
	}
	if got := b.Pending(); got != 0 {
		t.Fatalf("Pending() = %d after rejected Add, want 0", got)
	}
}

func TestAddSealsOnMaxRecords(t *testing.T) {
	c := clock.NewManualEpoch()
	b := New(Limits{MaxRecords: 2}, c)

	r1 := record.New(c, []byte("k1"), []byte("v1"))
	if _, sealed, err := b.Add(r1); err != nil || sealed {
		t.Fatalf("first Add: sealed=%v err=%v, want sealed=false err=nil", sealed, err)
	}
	r2 := record.New(c, []byte("k2"), []byte("v2"))
	batch, sealed, err := b.Add(r2)
	if err != nil || !sealed {
		t.Fatalf("second Add: sealed=%v err=%v, want sealed=true err=nil", sealed, err)
	}
	if batch.Len() != 2 {
		t.Fatalf("Batch.Len() = %d, want 2", batch.Len())
	}
	if b.Pending() != 0 {
		t.Fatalf("Pending() after seal = %d, want 0", b.Pending())
	}
}

func TestAddSealsOnMaxBytes(t *testing.T) {
	c := clock.NewManualEpoch()
	r := record.New(c, []byte("key"), []byte("value"))
	sz := int64(record.EncodedLen(r))

	b := New(Limits{MaxBytes: sz}, c)
	batch, sealed, err := b.Add(r)
	if err != nil || !sealed {
		t.Fatalf("Add: sealed=%v err=%v, want sealed=true err=nil", sealed, err)
	}
	if batch.Bytes != sz {
		t.Fatalf("Batch.Bytes = %d, want %d", batch.Bytes, sz)
	}
}

func TestAddSealsOnMaxDelay(t *testing.T) {
	c := clock.NewManualEpoch()
	b := New(Limits{MaxDelay: 10 * time.Millisecond}, c)

	r1 := record.New(c, []byte("k1"), nil)
	if _, sealed, err := b.Add(r1); err != nil || sealed {
		t.Fatalf("first Add: sealed=%v err=%v, want false/nil", sealed, err)
	}
	c.Advance(11 * time.Millisecond)
	r2 := record.New(c, []byte("k2"), nil)
	batch, sealed, err := b.Add(r2)
	if err != nil || !sealed {
		t.Fatalf("second Add: sealed=%v err=%v, want true/nil", sealed, err)
	}
	if batch.Len() != 2 {
		t.Fatalf("Batch.Len() = %d, want 2", batch.Len())
	}
}

func TestFlushEmptyReturnsFalse(t *testing.T) {
	c := clock.NewManualEpoch()
	b := New(DefaultLimits(), c)
	batch, ok := b.Flush()
	if ok {
		t.Fatalf("Flush() on empty batcher returned true")
	}
	if !batch.Empty() {
		t.Fatalf("Flush() on empty batcher returned non-empty batch")
	}
}

func TestFlushForcesSeal(t *testing.T) {
	c := clock.NewManualEpoch()
	b := New(Limits{MaxRecords: 1000}, c)
	r := record.New(c, []byte("k"), []byte("v"))
	if _, sealed, err := b.Add(r); err != nil || sealed {
		t.Fatalf("Add: sealed=%v err=%v, want false/nil", sealed, err)
	}
	batch, ok := b.Flush()
	if !ok {
		t.Fatalf("Flush() = false, want true")
	}
	if batch.Len() != 1 {
		t.Fatalf("Flush() batch.Len() = %d, want 1", batch.Len())
	}
	if b.Pending() != 0 {
		t.Fatalf("Pending() after Flush = %d, want 0", b.Pending())
	}
}

func TestDueChecksOnlyDelay(t *testing.T) {
	c := clock.NewManualEpoch()
	b := New(Limits{MaxRecords: 1000, MaxDelay: 10 * time.Millisecond}, c)
	if b.Due() {
		t.Fatalf("Due() = true with no pending records")
	}
	r := record.New(c, []byte("k"), nil)
	b.Add(r)
	if b.Due() {
		t.Fatalf("Due() = true immediately after Add")
	}
	c.Advance(11 * time.Millisecond)
	if !b.Due() {
		t.Fatalf("Due() = false after MaxDelay elapsed")
	}
}

func TestSealedBatchRecordsAreIndependent(t *testing.T) {
	c := clock.NewManualEpoch()
	b := New(Limits{MaxRecords: 1}, c)

	r1 := record.New(c, []byte("k1"), []byte("v1"))
	batch1, sealed, err := b.Add(r1)
	if err != nil || !sealed {
		t.Fatalf("Add r1: sealed=%v err=%v", sealed, err)
	}

	r2 := record.New(c, []byte("k2"), []byte("v2"))
	batch2, sealed, err := b.Add(r2)
	if err != nil || !sealed {
		t.Fatalf("Add r2: sealed=%v err=%v", sealed, err)
	}

	if batch1.Records[0].KeyString() != "k1" {
		t.Fatalf("batch1 was mutated by a later Add: %+v", batch1.Records)
	}
	if batch2.Records[0].KeyString() != "k2" {
		t.Fatalf("batch2 has unexpected content: %+v", batch2.Records)
	}
}

func TestPendingBytesTracksAccumulation(t *testing.T) {
	c := clock.NewManualEpoch()
	b := New(Limits{MaxRecords: 1000}, c)
	r := record.New(c, []byte("k"), []byte("v"))
	b.Add(r)
	if got := b.PendingBytes(); got != int64(record.EncodedLen(r)) {
		t.Fatalf("PendingBytes() = %d, want %d", got, record.EncodedLen(r))
	}
}

func TestBatcherConcurrentAdd(t *testing.T) {
	c := clock.NewManualEpoch()
	b := New(Limits{MaxRecords: 5}, c)

	const goroutines = 20
	const perGoroutine = 50
	totalSealed := make(chan int, goroutines*perGoroutine)

	var wg sync.WaitGroup
	wg.Add(goroutines)
	for g := 0; g < goroutines; g++ {
		go func(id int) {
			defer wg.Done()
			for i := 0; i < perGoroutine; i++ {
				r := record.New(c, []byte("k"), []byte("v"))
				batch, sealed, err := b.Add(r)
				if err != nil {
					t.Errorf("Add returned error: %v", err)
					return
				}
				if sealed {
					totalSealed <- batch.Len()
				}
			}
		}(g)
	}
	wg.Wait()
	close(totalSealed)

	sum := 0
	for n := range totalSealed {
		sum += n
	}
	final, ok := b.Flush()
	if ok {
		sum += final.Len()
	}
	want := goroutines * perGoroutine
	if sum != want {
		t.Fatalf("total records across sealed batches = %d, want %d", sum, want)
	}
}
