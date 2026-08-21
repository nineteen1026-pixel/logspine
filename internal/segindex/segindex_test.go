package segindex

import (
	"testing"

	"github.com/nineteen1026-pixel/logspine/internal/errs"
)

func TestNewDefaultsInterval(t *testing.T) {
	if got := New(0).Interval(); got != DefaultInterval {
		t.Fatalf("New(0).Interval() = %d, want %d", got, DefaultInterval)
	}
	if got := New(-5).Interval(); got != DefaultInterval {
		t.Fatalf("New(-5).Interval() = %d, want %d", got, DefaultInterval)
	}
	if got := New(128).Interval(); got != 128 {
		t.Fatalf("New(128).Interval() = %d, want 128", got)
	}
}

func TestAddSpacing(t *testing.T) {
	ix := New(100)
	if !ix.Add(0, 0) {
		t.Fatalf("first Add on an empty index must record")
	}
	if ix.Add(1, 50) {
		t.Fatalf("Add before the interval elapsed must not record")
	}
	if !ix.Add(2, 100) {
		t.Fatalf("Add exactly at the interval must record")
	}
	if !ix.Add(3, 250) {
		t.Fatalf("Add well past the interval must record")
	}
	if got, want := ix.Len(), 3; got != want {
		t.Fatalf("Len() = %d, want %d", got, want)
	}
	if got, want := ix.LastPosition(), int64(250); got != want {
		t.Fatalf("LastPosition() = %d, want %d", got, want)
	}
}

func TestLookup(t *testing.T) {
	ix := New(1)
	entries := []Entry{{Offset: 0, Position: 0}, {Offset: 5, Position: 100}, {Offset: 9, Position: 300}}
	for _, e := range entries {
		ix.entries = append(ix.entries, e)
	}

	cases := []struct {
		offset uint64
		want   Entry
		ok     bool
	}{
		{0, entries[0], true},
		{3, entries[0], true},
		{5, entries[1], true},
		{8, entries[1], true},
		{9, entries[2], true},
		{100, entries[2], true},
	}
	for _, c := range cases {
		got, ok := ix.Lookup(c.offset)
		if ok != c.ok || got != c.want {
			t.Fatalf("Lookup(%d) = %+v, %v; want %+v, %v", c.offset, got, ok, c.want, c.ok)
		}
	}
}

func TestLookupBeforeEverything(t *testing.T) {
	ix := New(1)
	ix.entries = []Entry{{Offset: 5, Position: 50}}
	if _, ok := ix.Lookup(0); ok {
		t.Fatalf("Lookup before the first entry must report false")
	}
}

func TestLookupEmpty(t *testing.T) {
	if _, ok := New(1).Lookup(0); ok {
		t.Fatalf("Lookup on an empty index must report false")
	}
}

func TestEntriesIsACopy(t *testing.T) {
	ix := New(1)
	ix.Add(0, 0)
	got := ix.Entries()
	got[0].Offset = 999
	if ix.entries[0].Offset == 999 {
		t.Fatalf("Entries must return a copy, mutation leaked into the index")
	}
}

func TestLastPositionEmpty(t *testing.T) {
	if got := New(1).LastPosition(); got != -1 {
		t.Fatalf("LastPosition() on an empty index = %d, want -1", got)
	}
}

func TestTruncateAfter(t *testing.T) {
	ix := New(1)
	ix.entries = []Entry{
		{Offset: 0, Position: 0},
		{Offset: 1, Position: 10},
		{Offset: 2, Position: 20},
		{Offset: 3, Position: 30},
	}
	removed := ix.TruncateAfter(20)
	if removed != 2 {
		t.Fatalf("TruncateAfter(20) removed %d entries, want 2", removed)
	}
	if got, want := ix.Len(), 2; got != want {
		t.Fatalf("Len() after truncate = %d, want %d", got, want)
	}
	if got := ix.LastPosition(); got != 10 {
		t.Fatalf("LastPosition() after truncate = %d, want 10", got)
	}
	if removed := ix.TruncateAfter(1000); removed != 0 {
		t.Fatalf("TruncateAfter above every position removed %d, want 0", removed)
	}
}

func TestReset(t *testing.T) {
	ix := New(1)
	ix.Add(0, 0)
	ix.Add(1, 10)
	ix.Reset()
	if got := ix.Len(); got != 0 {
		t.Fatalf("Len() after Reset = %d, want 0", got)
	}
	if got := ix.LastPosition(); got != -1 {
		t.Fatalf("LastPosition() after Reset = %d, want -1", got)
	}
	if got := ix.Interval(); got != 1 {
		t.Fatalf("Reset must not change the interval, got %d", got)
	}
}

func TestEncodeDecodeRoundTrip(t *testing.T) {
	ix := New(64)
	for i, pos := range []int64{0, 100, 500, 1200, 999999} {
		ix.entries = append(ix.entries, Entry{Offset: uint64(i * 10), Position: pos})
	}

	encoded := ix.Encode()
	decoded, err := Decode(encoded, 64)
	if err != nil {
		t.Fatalf("Decode returned an error: %v", err)
	}
	if got, want := decoded.Len(), ix.Len(); got != want {
		t.Fatalf("Len() after round trip = %d, want %d", got, want)
	}
	for i, want := range ix.Entries() {
		if got := decoded.Entries()[i]; got != want {
			t.Fatalf("entry %d = %+v, want %+v", i, got, want)
		}
	}
	if got := decoded.Interval(); got != 64 {
		t.Fatalf("Decode(_, 64).Interval() = %d, want 64", got)
	}
}

func TestDecodeEmptyInput(t *testing.T) {
	ix, err := Decode(nil, 0)
	if err != nil {
		t.Fatalf("Decode(nil, ...) returned an error: %v", err)
	}
	if got := ix.Len(); got != 0 {
		t.Fatalf("Decode(nil, ...).Len() = %d, want 0", got)
	}
	if got := ix.Interval(); got != DefaultInterval {
		t.Fatalf("Decode(nil, 0).Interval() = %d, want %d", got, DefaultInterval)
	}
}

func TestDecodeRejectsDamagedInput(t *testing.T) {
	ix := New(16)
	ix.Add(0, 0)
	ix.Add(1, 20)
	encoded := ix.Encode()

	damaged := append([]byte(nil), encoded...)
	damaged[len(damaged)-1] ^= 0xff
	if _, err := Decode(damaged, 16); errs.KindOf(err) != errs.KindCorrupt {
		t.Fatalf("Decode of a flipped checksum returned kind %v, want KindCorrupt", errs.KindOf(err))
	}

	if _, err := Decode(encoded[:crcTestSize(encoded)], 16); err == nil {
		t.Fatalf("Decode of a truncated buffer must fail")
	}

	if _, err := Decode([]byte{1, 2}, 16); errs.KindOf(err) != errs.KindCorrupt {
		t.Fatalf("Decode of garbage returned kind %v, want KindCorrupt", errs.KindOf(err))
	}
}

// crcTestSize trims a handful of bytes off the end of encoded so the buffer
// is short without landing exactly on a checksum boundary by accident.
func crcTestSize(encoded []byte) int {
	if len(encoded) <= 2 {
		return 0
	}
	return len(encoded) - 2
}
