// Package batcher accumulates individually appended records into batches
// suitable for a single write syscall.
//
// Batcher hands back a sealed Batch exactly when one of the configured
// Limits is reached, putting the latency versus syscall count tradeoff
// under caller control.
package batcher

import (
	"sync"
	"time"

	"github.com/nineteen1026-pixel/logspine/internal/clock"
	"github.com/nineteen1026-pixel/logspine/internal/errs"
	"github.com/nineteen1026-pixel/logspine/internal/record"
)

// Limits names the thresholds that seal a batch. A zero field disables
// that trigger.
type Limits struct {
	MaxRecords int
	MaxBytes   int64
	MaxDelay   time.Duration
}

// DefaultLimits returns the default thresholds: 256 records, 256 KiB or
// 5ms of accumulated delay, whichever comes first.
func DefaultLimits() Limits {
	return Limits{
		MaxRecords: 256,
		MaxBytes:   256 << 10,
		MaxDelay:   5 * time.Millisecond,
	}
}

// Validate rejects negative thresholds and a Limits where every trigger is
// disabled, which would buffer records without ever handing back a Batch.
func (l Limits) Validate() error {
	if l.MaxRecords < 0 || l.MaxBytes < 0 || l.MaxDelay < 0 {
		return errs.New(errs.KindInvalid, "batcher.Limits.Validate", "threshold must not be negative")
	}
	if l.MaxRecords == 0 && l.MaxBytes == 0 && l.MaxDelay == 0 {
		return errs.New(errs.KindInvalid, "batcher.Limits.Validate", "limits never seal a batch")
	}
	return nil
}

// Batch is a sealed group of records ready to be written together.
// OpenedUnixNano and SealedUnixNano let callers measure queueing delay.
type Batch struct {
	Records        []record.Record
	Bytes          int64
	OpenedUnixNano int64
	SealedUnixNano int64
}

// Len returns the number of records in the batch.
func (b Batch) Len() int { return len(b.Records) }

// Empty reports whether the batch holds no records.
func (b Batch) Empty() bool { return len(b.Records) == 0 }

// Batcher accumulates records under a Limits and seals a Batch once a
// threshold is crossed. It is safe for concurrent use.
type Batcher struct {
	mu      sync.Mutex
	limits  Limits
	clock   clock.Clock
	records []record.Record
	bytes   int64
	opened  time.Time
}

// New returns a Batcher enforcing l with c as the delay clock. An invalid
// l falls back to DefaultLimits.
func New(l Limits, c clock.Clock) *Batcher {
	if l.Validate() != nil {
		l = DefaultLimits()
	}
	return &Batcher{limits: l, clock: c}
}

// Limits returns the threshold set this Batcher enforces.
func (b *Batcher) Limits() Limits {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.limits
}

// Add validates r and appends it to the open batch, sealing and returning
// it with true if that crosses a configured threshold. An invalid record
// is rejected before it joins the batch.
func (b *Batcher) Add(r record.Record) (Batch, bool, error) {
	if err := r.Validate(); err != nil {
		return Batch{}, false, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.records) == 0 {
		b.opened = b.clock.Now()
	}
	b.records = append(b.records, r)
	b.bytes += int64(record.EncodedLen(r))
	if b.sealDueLocked() {
		return b.sealLocked(), true, nil
	}
	return Batch{}, false, nil
}

// sealDueLocked reports whether a record count, byte or delay threshold
// has been crossed. Callers hold mu.
func (b *Batcher) sealDueLocked() bool {
	if len(b.records) == 0 {
		return false
	}
	l := b.limits
	if l.MaxRecords > 0 && len(b.records) >= l.MaxRecords {
		return true
	}
	if l.MaxBytes > 0 && b.bytes >= l.MaxBytes {
		return true
	}
	if l.MaxDelay > 0 && clock.Elapsed(b.clock, b.opened, l.MaxDelay) {
		return true
	}
	return false
}

// sealLocked closes the open batch and resets accumulation state. Callers
// hold mu; the next batch grows a fresh slice, so it never touches this
// one's backing array.
func (b *Batcher) sealLocked() Batch {
	batch := Batch{
		Records:        b.records,
		Bytes:          b.bytes,
		OpenedUnixNano: clock.UnixNano(b.opened),
		SealedUnixNano: clock.UnixNano(b.clock.Now()),
	}
	b.records = nil
	b.bytes = 0
	b.opened = time.Time{}
	return batch
}

// Flush seals the open batch regardless of whether a threshold was
// crossed. It returns false if there is nothing pending.
func (b *Batcher) Flush() (Batch, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.records) == 0 {
		return Batch{}, false
	}
	return b.sealLocked(), true
}

// Due reports whether the open batch has records waiting and its delay
// threshold has elapsed. Unlike Add's internal check, Due looks only at
// the delay trigger.
func (b *Batcher) Due() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.records) == 0 {
		return false
	}
	return b.limits.MaxDelay > 0 && clock.Elapsed(b.clock, b.opened, b.limits.MaxDelay)
}

// Pending returns the number of records in the open batch.
func (b *Batcher) Pending() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.records)
}

// PendingBytes returns the encoded byte size of the open batch.
func (b *Batcher) PendingBytes() int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.bytes
}
