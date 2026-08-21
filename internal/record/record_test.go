package record

import (
	"bytes"
	"testing"
	"time"

	"github.com/nineteen1026-pixel/logspine/internal/clock"
	"github.com/nineteen1026-pixel/logspine/internal/errs"
)

func TestKindString(t *testing.T) {
	if got := KindData.String(); got != "data" {
		t.Fatalf("KindData = %q", got)
	}
	if got := KindTombstone.String(); got != "tombstone" {
		t.Fatalf("KindTombstone = %q", got)
	}
	if got := KindMarker.String(); got != "marker" {
		t.Fatalf("KindMarker = %q", got)
	}
	if got := Kind(99).String(); got != "invalid" {
		t.Fatalf("Kind(99) = %q", got)
	}
	if Kind(0).Valid() {
		t.Fatal("zero kind must not be valid")
	}
}

func TestConstructors(t *testing.T) {
	c := clock.NewManualEpoch()
	c.Advance(5 * time.Second)

	data := New(c, []byte("k"), []byte("v"))
	if data.Kind != KindData || data.KeyString() != "k" || string(data.Value) != "v" {
		t.Fatalf("New produced %+v", data)
	}
	if !data.Time().Equal(clock.Epoch.Add(5 * time.Second)) {
		t.Fatalf("timestamp = %v", data.Time())
	}
	if data.Size() != 2 {
		t.Fatalf("Size = %d, want 2", data.Size())
	}

	tomb := NewTombstone(c, []byte("k"))
	if !tomb.IsTombstone() || len(tomb.Value) != 0 {
		t.Fatalf("NewTombstone produced %+v", tomb)
	}

	marker := NewMarker(c, []byte("roll"))
	if marker.Kind != KindMarker || len(marker.Key) != 0 {
		t.Fatalf("NewMarker produced %+v", marker)
	}
	if marker.IsTombstone() {
		t.Fatal("a marker is not a tombstone")
	}
}

func TestValidate(t *testing.T) {
	c := clock.NewManualEpoch()
	if err := New(c, []byte("k"), []byte("v")).Validate(); err != nil {
		t.Fatalf("valid record rejected: %v", err)
	}
	bad := []Record{
		{Kind: Kind(0)},
		{Kind: KindData, Key: make([]byte, MaxKeyLen+1)},
		{Kind: KindData, Value: make([]byte, MaxValueLen+1)},
		{Kind: KindTombstone},
		{Kind: KindMarker, Key: []byte("k")},
	}
	for i, r := range bad {
		if err := r.Validate(); !errs.IsInvalid(err) {
			t.Fatalf("case %d: err = %v, want invalid", i, err)
		}
	}
}

func TestCloneIsIndependent(t *testing.T) {
	r := Record{Kind: KindData, Key: []byte("key"), Value: []byte("value")}
	cp := r.Clone()
	r.Key[0] = 'K'
	r.Value[0] = 'V'
	if cp.KeyString() != "key" || string(cp.Value) != "value" {
		t.Fatalf("Clone aliased the source: %+v", cp)
	}

	if CloneAll(nil) != nil {
		t.Fatal("CloneAll(nil) should stay nil")
	}
	batch := []Record{{Kind: KindData, Key: []byte("a")}, {Kind: KindMarker, Value: []byte("m")}}
	cloned := CloneAll(batch)
	batch[0].Key[0] = 'z'
	if cloned[0].KeyString() != "a" || string(cloned[1].Value) != "m" {
		t.Fatalf("CloneAll aliased the source: %+v", cloned)
	}
}

func TestZeroTimestampStaysZero(t *testing.T) {
	var r Record
	if !r.Time().IsZero() {
		t.Fatalf("zero timestamp decoded to %v", r.Time())
	}
}

func TestSizeCountsKeyAndValue(t *testing.T) {
	r := Record{Kind: KindData, Key: bytes.Repeat([]byte("k"), 3), Value: bytes.Repeat([]byte("v"), 7)}
	if got := r.Size(); got != 10 {
		t.Fatalf("Size = %d, want 10", got)
	}
}
