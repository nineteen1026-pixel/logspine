// Package segindex maintains the sparse, in-memory offset index that lets a
// segment translate a logical offset into a byte position without scanning
// the file from the start. Recording every offset would make the index as
// large as the segment it describes, so an entry is kept only once enough
// bytes have accumulated since the last one.
package segindex

import (
	"github.com/nineteen1026-pixel/logspine/internal/crc"
	"github.com/nineteen1026-pixel/logspine/internal/errs"
	"github.com/nineteen1026-pixel/logspine/internal/varint"
)

// DefaultInterval is the byte spacing used when a caller does not pick one.
const DefaultInterval = 4096

// Entry maps one indexed offset to the byte position of its frame.
type Entry struct {
	Offset   uint64
	Position int64
}

// Index is a sparse offset-to-position index for a single segment. It is not
// safe for concurrent use: the owning segment must serialize Add,
// TruncateAfter and Reset exactly as it serializes writes to the file.
type Index struct {
	interval int64
	entries  []Entry
}

// New returns an empty Index that records an entry every interval bytes. A
// non positive interval falls back to DefaultInterval.
func New(interval int64) *Index {
	if interval <= 0 {
		interval = DefaultInterval
	}
	return &Index{interval: interval}
}

// Interval reports the byte spacing this index was built with.
func (ix *Index) Interval() int64 { return ix.interval }

// Add records offset at position if enough bytes have passed since the last
// entry, and reports whether it did. The first call on an empty index
// always records, anchoring later spacing to the start of the segment.
func (ix *Index) Add(offset uint64, position int64) bool {
	if n := len(ix.entries); n > 0 {
		if position-ix.entries[n-1].Position < ix.interval {
			return false
		}
	}
	ix.entries = append(ix.entries, Entry{Offset: offset, Position: position})
	return true
}

// Lookup returns the entry with the largest Offset that does not exceed
// offset, so the caller can start a linear scan at Position instead of at
// the front of the file. It reports false when offset precedes every
// recorded entry.
func (ix *Index) Lookup(offset uint64) (Entry, bool) {
	lo, hi := 0, len(ix.entries)
	for lo < hi {
		mid := (lo + hi) / 2
		if ix.entries[mid].Offset <= offset {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	if lo == 0 {
		return Entry{}, false
	}
	return ix.entries[lo-1], true
}

// Entries returns a copy of the recorded entries in ascending offset order.
func (ix *Index) Entries() []Entry {
	out := make([]Entry, len(ix.entries))
	copy(out, ix.entries)
	return out
}

// Len reports the number of recorded entries.
func (ix *Index) Len() int { return len(ix.entries) }

// LastPosition returns the Position of the last recorded entry, or -1 when
// the index is empty, so "no entries" is never mistaken for position zero.
func (ix *Index) LastPosition() int64 {
	if len(ix.entries) == 0 {
		return -1
	}
	return ix.entries[len(ix.entries)-1].Position
}

// TruncateAfter drops every entry whose Position is at or beyond position,
// which keeps the index consistent after the underlying file is truncated
// to that length. It reports how many entries were removed.
func (ix *Index) TruncateAfter(position int64) int {
	cut := len(ix.entries)
	for cut > 0 && ix.entries[cut-1].Position >= position {
		cut--
	}
	removed := len(ix.entries) - cut
	ix.entries = ix.entries[:cut]
	return removed
}

// CountBetween reports how many entries fall in [fromOffset, toOffset). The
// upper bound is exclusive so that adjacent ranges — [a, b) and [b, c) —
// partition the entries without the shared boundary being counted twice.
func (ix *Index) CountBetween(fromOffset, toOffset uint64) int {
	n := 0
	for _, e := range ix.entries {
		if e.Offset >= fromOffset && e.Offset < toOffset {
			n++
		}
	}
	return n
}

// Reset discards every recorded entry, leaving the interval unchanged.
func (ix *Index) Reset() { ix.entries = nil }

// Encode serializes the index as a delta encoded varint stream followed by a
// trailing checksum, so a saved index can be verified independently of the
// segment file it describes. Deltas keep the encoding small even for a
// segment with millions of records, since both offsets and positions only
// ever increase.
func (ix *Index) Encode() []byte {
	buf := varint.AppendUvarint(nil, uint64(len(ix.entries)))
	var prevOffset uint64
	var prevPosition int64
	for _, e := range ix.entries {
		buf = varint.AppendUvarint(buf, e.Offset-prevOffset)
		buf = varint.AppendUvarint(buf, uint64(e.Position-prevPosition))
		prevOffset = e.Offset
		prevPosition = e.Position
	}
	return crc.Append(buf, crc.Compute(buf))
}

// Decode rebuilds an Index from bytes produced by Encode. Empty input yields
// an empty index rather than an error, so a brand new segment can start
// without a persisted index file. Damaged input is reported as KindCorrupt.
func Decode(b []byte, interval int64) (*Index, error) {
	ix := New(interval)
	if len(b) == 0 {
		return ix, nil
	}
	if len(b) < crc.Size {
		return nil, errs.New(errs.KindCorrupt, "segindex.Decode", "truncated index")
	}
	body := b[:len(b)-crc.Size]
	sum, err := crc.Read(b[len(body):])
	if err != nil {
		return nil, err
	}
	if err := crc.Verify(sum, body); err != nil {
		return nil, err
	}

	count, n, err := varint.Uvarint(body)
	if err != nil {
		return nil, err
	}
	if count > uint64(len(body)) {
		return nil, errs.New(errs.KindCorrupt, "segindex.Decode", "implausible entry count")
	}
	pos := n
	entries := make([]Entry, 0, count)
	var prevOffset uint64
	var prevPosition int64
	for i := uint64(0); i < count; i++ {
		deltaOffset, n, err := varint.Uvarint(body[pos:])
		if err != nil {
			return nil, err
		}
		pos += n
		deltaPosition, n, err := varint.Uvarint(body[pos:])
		if err != nil {
			return nil, err
		}
		pos += n
		prevOffset += deltaOffset
		prevPosition += int64(deltaPosition)
		entries = append(entries, Entry{Offset: prevOffset, Position: prevPosition})
	}
	if pos != len(body) {
		return nil, errs.New(errs.KindCorrupt, "segindex.Decode", "trailing bytes after entries")
	}
	ix.entries = entries
	return ix, nil
}
