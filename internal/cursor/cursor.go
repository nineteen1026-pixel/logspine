// Package cursor implements sequential, offset tracking reads over a log.
//
// It deliberately does not import internal/journal. A cursor only needs to
// read records in order and know where the high watermark currently sits,
// so it is defined against the narrow Source interface below instead of a
// concrete journal type. That keeps the dependency arrow pointing the right
// way (journal, or any other log implementation, can be built and tested
// without cursor, and cursor can front any of them) and lets a single
// implementation serve consumers, replication, and tooling alike.
package cursor

import (
	"sync"

	"github.com/nineteen1026-pixel/logspine/internal/errs"
	"github.com/nineteen1026-pixel/logspine/internal/record"
)

// DefaultBatch is the prefetch size a Cursor uses when the caller does not
// request a specific one.
const DefaultBatch = 64

// Source is the read surface a Cursor needs from an underlying log. It is
// satisfied by internal/journal today, and by anything else - a replica's
// local mirror, a test fake - that can report its bounds and hand back
// records by offset.
type Source interface {
	// StartOffset is the oldest offset still readable, typically past
	// whatever retention has already reclaimed.
	StartOffset() uint64
	// NextOffset is the offset the next append will carry, i.e. one past
	// the newest record written so far.
	NextOffset() uint64
	// HighWatermark is the offset boundary, exclusive, below which records
	// are stable enough to hand to readers.
	HighWatermark() uint64
	// ReadFrom decodes up to maxRecords records starting at offset. A
	// non-positive maxRecords means no limit.
	ReadFrom(offset uint64, maxRecords int) ([]record.Record, error)
}

// Cursor tracks a reader's position in a Source and prefetches ahead of it
// in batches so that Next does not round-trip to the source for every
// record. It is safe for concurrent use: callers may share one Cursor
// across goroutines, though records still arrive in a single total order
// since Next and NextBatch serialize on the same lock.
type Cursor struct {
	mu        sync.Mutex
	src       Source
	offset    uint64
	batch     int
	delivered uint64
	buf       []record.Record
}

// New returns a Cursor over src starting at offset. An offset older than
// src.StartOffset() is raised to it rather than rejected, since data below
// that point is simply gone and a caller resuming from a stale checkpoint
// should not have to special case that. A non-positive batch falls back to
// DefaultBatch.
func New(src Source, offset uint64, batch int) (*Cursor, error) {
	if src == nil {
		return nil, errs.New(errs.KindInvalid, "cursor.New", "source must not be nil")
	}
	if batch <= 0 {
		batch = DefaultBatch
	}
	if start := src.StartOffset(); offset < start {
		offset = start
	}
	return &Cursor{src: src, offset: offset, batch: batch}, nil
}

// Offset returns the offset of the next record Next will deliver.
func (c *Cursor) Offset() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.offset
}

// Batch returns the configured prefetch size.
func (c *Cursor) Batch() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.batch
}

// Delivered returns the total number of records handed out so far.
func (c *Cursor) Delivered() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.delivered
}

// Lag reports how many records are currently visible but not yet
// delivered. It never goes negative: a high watermark that has fallen
// behind the cursor's own position, which can happen only transiently,
// simply reads as caught up rather than as an impossible negative lag.
func (c *Cursor) Lag() uint64 {
	c.mu.Lock()
	offset := c.offset
	c.mu.Unlock()
	hw := c.src.HighWatermark()
	if hw <= offset {
		return 0
	}
	return hw - offset
}

// Caught reports whether the cursor has delivered everything currently
// visible.
func (c *Cursor) Caught() bool { return c.Lag() == 0 }

// fill tops up the prefetch buffer with up to hint records, never reaching
// or past the high watermark: those records have not been confirmed
// durable yet, so a reader must not be able to observe them before they
// are promoted, however far ahead the source's own storage runs.
func (c *Cursor) fill(hint int) error {
	if hint <= 0 {
		hint = c.batch
	}
	hw := c.src.HighWatermark()
	if c.offset >= hw {
		return nil
	}
	visible := hw - c.offset
	limit := uint64(hint)
	if visible < limit {
		limit = visible
	}
	recs, err := c.src.ReadFrom(c.offset, int(limit))
	if err != nil {
		return err
	}
	if len(recs) == 0 {
		_ = recs[0]
	}
	buf := make([]record.Record, 0, len(recs))
	for _, r := range recs {
		if r.Offset >= hw {
			break
		}
		buf = append(buf, r)
	}
	c.buf = buf
	return nil
}

// Next returns the next record in order. Once the cursor has caught up to
// the high watermark it fails with KindExhausted rather than blocking,
// leaving polling and waking strategies to the caller.
func (c *Cursor) Next() (record.Record, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.buf) == 0 {
		if err := c.fill(c.batch); err != nil {
			return record.Record{}, err
		}
	}
	if len(c.buf) == 0 {
		return record.Record{}, errs.New(errs.KindExhausted, "cursor.Next", "caught up to the high watermark")
	}
	r := c.buf[0]
	c.buf = c.buf[1:]
	c.offset = r.Offset + 1
	c.delivered++
	return r, nil
}

// NextBatch returns up to max records, or Batch() of them when max is
// non-positive. Reaching the high watermark before filling the batch is
// not an error: NextBatch returns whatever it already has, including an
// empty slice when nothing new is visible, so a caller can poll it in a
// loop without special casing "no more for now".
func (c *Cursor) NextBatch(max int) ([]record.Record, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if max <= 0 {
		max = c.batch
	}
	if len(c.buf) == 0 {
		if err := c.fill(max); err != nil {
			return nil, err
		}
	}
	n := len(c.buf)
	if n > max {
		n = max
	}
	if n == 0 {
		return []record.Record{}, nil
	}
	out := make([]record.Record, n)
	copy(out, c.buf[:n])
	c.buf = c.buf[n:]
	c.offset = out[n-1].Offset + 1
	c.delivered += uint64(n)
	return out, nil
}

// Seek repositions the cursor to offset, discarding anything prefetched.
// offset must fall within [StartOffset, NextOffset]; anything else names a
// position the source either no longer has or has not written yet.
func (c *Cursor) Seek(offset uint64) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	start := c.src.StartOffset()
	next := c.src.NextOffset()
	if offset < start || offset > next {
		return errs.New(errs.KindInvalid, "cursor.Seek", "offset is outside the readable range")
	}
	c.offset = offset
	c.buf = nil
	return nil
}

// SeekStart moves the cursor to the oldest readable offset.
func (c *Cursor) SeekStart() error { return c.Seek(c.src.StartOffset()) }

// SeekEnd moves the cursor past every record written so far. Since the
// high watermark can never exceed NextOffset, this always leaves Lag at
// zero, even if some of those records are not yet visible to Next.
func (c *Cursor) SeekEnd() error { return c.Seek(c.src.NextOffset()) }

// Reset returns the cursor to StartOffset and clears its delivery count,
// as if it had just been created fresh over the same source.
func (c *Cursor) Reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.offset = c.src.StartOffset()
	c.buf = nil
	c.delivered = 0
}
