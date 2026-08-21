// Package record defines the unit of storage: a keyed, timestamped entry
// that carries its own checksum.
//
// A record is self describing on disk. Recovery can walk a segment from the
// first byte without an index, because every frame starts with its own
// length and checksum.
package record

import (
	"time"

	"github.com/nineteen1026-pixel/logspine/internal/clock"
	"github.com/nineteen1026-pixel/logspine/internal/errs"
)

// Kind distinguishes the roles a record can play in a stream.
type Kind uint8

// The recognised record kinds.
const (
	// KindData carries a key and a value.
	KindData Kind = 1
	// KindTombstone marks a key as deleted. Compaction removes the key
	// once the tombstone is older than the retention horizon.
	KindTombstone Kind = 2
	// KindMarker carries engine metadata such as a segment roll or a
	// checkpoint barrier. Markers have no key.
	KindMarker Kind = 3
)

// String renders the kind for diagnostics.
func (k Kind) String() string {
	switch k {
	case KindData:
		return "data"
	case KindTombstone:
		return "tombstone"
	case KindMarker:
		return "marker"
	default:
		return "invalid"
	}
}

// Valid reports whether k is a known kind.
func (k Kind) Valid() bool {
	return k == KindData || k == KindTombstone || k == KindMarker
}

// MaxKeyLen bounds the key size so that a corrupt length prefix cannot make
// the decoder allocate without limit.
const MaxKeyLen = 1 << 16

// MaxValueLen bounds the payload size of a single record.
const MaxValueLen = 8 << 20

// Record is one entry in a stream.
type Record struct {
	// Kind is the role of this entry.
	Kind Kind
	// Offset is the position of this entry in its stream. It is assigned
	// by the journal on append and is monotonic within a stream.
	Offset uint64
	// TimeUnixNano is the append time as reported by the injected clock.
	TimeUnixNano int64
	// Key groups entries for compaction. Markers leave it empty.
	Key []byte
	// Value is the opaque payload.
	Value []byte
}

// New builds a data record stamped with the clock reading.
func New(c clock.Clock, key, value []byte) Record {
	return Record{
		Kind:         KindData,
		TimeUnixNano: clock.UnixNano(c.Now()),
		Key:          key,
		Value:        value,
	}
}

// NewTombstone builds a deletion marker for key.
func NewTombstone(c clock.Clock, key []byte) Record {
	return Record{
		Kind:         KindTombstone,
		TimeUnixNano: clock.UnixNano(c.Now()),
		Key:          key,
	}
}

// NewMarker builds an engine metadata record.
func NewMarker(c clock.Clock, value []byte) Record {
	return Record{
		Kind:         KindMarker,
		TimeUnixNano: clock.UnixNano(c.Now()),
		Value:        value,
	}
}

// Time returns the append time as an instant.
func (r Record) Time() time.Time { return clock.FromUnixNano(r.TimeUnixNano) }

// IsTombstone reports whether the record deletes its key.
func (r Record) IsTombstone() bool { return r.Kind == KindTombstone }

// KeyString returns the key as a map friendly string.
func (r Record) KeyString() string { return string(r.Key) }

// Size reports the payload footprint used by retention accounting.
func (r Record) Size() int { return len(r.Key) + len(r.Value) }

// Clone returns a copy that shares no backing array with r. Readers that
// hand records to callers must clone, because decoding aliases the segment
// read buffer.
func (r Record) Clone() Record {
	out := r
	if r.Key != nil {
		out.Key = make([]byte, len(r.Key))
		copy(out.Key, r.Key)
	}
	if r.Value != nil {
		out.Value = make([]byte, len(r.Value))
		copy(out.Value, r.Value)
	}
	return out
}

// Validate rejects records that must never reach the disk.
func (r Record) Validate() error {
	if !r.Kind.Valid() {
		return errs.New(errs.KindInvalid, "record.Validate", "unknown record kind")
	}
	if len(r.Key) > MaxKeyLen {
		return errs.New(errs.KindInvalid, "record.Validate", "key exceeds the maximum length")
	}
	if len(r.Value) > MaxValueLen {
		return errs.New(errs.KindInvalid, "record.Validate", "value exceeds the maximum length")
	}
	if r.Kind == KindTombstone && len(r.Key) == 0 {
		return errs.New(errs.KindInvalid, "record.Validate", "tombstone without a key")
	}
	if r.Kind == KindMarker && len(r.Key) != 0 {
		return errs.New(errs.KindInvalid, "record.Validate", "marker with a key")
	}
	return nil
}

// CloneAll returns independent copies of every record in rs.
func CloneAll(rs []Record) []Record {
	if rs == nil {
		return nil
	}
	out := make([]Record, len(rs))
	for i, r := range rs {
		out[i] = r.Clone()
	}
	return out
}
