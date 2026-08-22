// Package flush decides when a journal has buffered enough unsynced data
// that it must call fsync before acknowledging more writes.
//
// Deferring fsync lets a writer batch several appends into one disk flush,
// which is where most of the throughput in a WAL comes from. Policy names
// the thresholds that end the deferral and Scheduler tracks how close the
// current batch is to hitting one of them.
package flush

import (
	"sync"
	"time"

	"github.com/nineteen1026-pixel/logspine/internal/clock"
	"github.com/nineteen1026-pixel/logspine/internal/errs"
)

// Policy names the thresholds that force a flush. Each field set to zero
// disables that particular trigger; a Policy with all three at zero would
// never flush and is rejected by Validate.
type Policy struct {
	MaxBytes    int64
	MaxRecords  int
	MaxInterval time.Duration
}

// DefaultPolicy returns the threshold set used when no explicit Policy is
// supplied: 1 MiB, 1024 records or 200ms of elapsed time, whichever comes
// first. The interval bound exists so a quiet stream still reaches disk in
// bounded time even though it never fills a byte or record threshold.
func DefaultPolicy() Policy {
	return Policy{
		MaxBytes:    1 << 20,
		MaxRecords:  1024,
		MaxInterval: 200 * time.Millisecond,
	}
}

// Validate rejects a Policy that cannot make a sensible flush decision:
// negative thresholds have no meaning, and a Policy where every trigger is
// disabled would silently buffer forever and eventually lose unsynced data
// on crash.
func (p Policy) Validate() error {
	if p.MaxBytes < 0 || p.MaxRecords < 0 || p.MaxInterval < 0 {
		return errs.New(errs.KindInvalid, "flush.Policy.Validate", "threshold must not be negative")
	}
	if p.MaxBytes == 0 && p.MaxRecords == 0 && p.MaxInterval == 0 {
		return errs.New(errs.KindInvalid, "flush.Policy.Validate", "policy never triggers a flush")
	}
	return nil
}

// Always reports whether this Policy demands a flush after every single
// record, which is the degenerate but sometimes desirable "sync on every
// write" mode. It is true only when MaxRecords is exactly 1; a small
// MaxBytes or MaxInterval can incidentally flush almost as often but does
// not give the same guarantee for a zero byte record.
func (p Policy) Always() bool {
	return p.MaxRecords == 1
}

// Scheduler tracks the bytes and records appended since the last fsync and
// reports when the configured Policy says it is time to flush again. It is
// safe for concurrent use.
type Scheduler struct {
	mu       sync.Mutex
	policy   Policy
	clock    clock.Clock
	bytes    int64
	records  int
	lastSync time.Time
}

// NewScheduler returns a Scheduler enforcing p using c as the time source.
// An invalid p falls back to DefaultPolicy rather than propagating the
// error, so that a Scheduler can always be constructed and misconfiguration
// shows up as a documented, safe default instead of a nil pointer deeper in
// the write path.
func NewScheduler(p Policy, c clock.Clock) *Scheduler {
	if p.Validate() != nil {
		p = DefaultPolicy()
	}
	return &Scheduler{policy: p, clock: c}
}

// Policy returns the threshold set this Scheduler enforces.
func (s *Scheduler) Policy() Policy {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.policy
}

// Record accounts for a newly appended entry of the given encoded size and
// reports whether a flush is due now that it has been counted.
func (s *Scheduler) Record(bytes int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.bytes += bytes
	s.records++
	return s.dueLocked()
}

// Due reports whether a flush is warranted right now, without recording a
// new append. A background ticker uses this to catch the interval trigger
// on a stream that has gone quiet after a partial batch.
func (s *Scheduler) Due() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.dueLocked()
}

func (s *Scheduler) dueLocked() bool {
	p := s.policy
	if p.MaxBytes > 0 && s.bytes >= p.MaxBytes {
		return true
	}
	if p.MaxRecords > 0 && s.records >= p.MaxRecords {
		return true
	}
	if p.MaxInterval > 0 && clock.Elapsed(s.clock, s.lastSync, p.MaxInterval) {
		return true
	}
	return false
}

// Synced records that a flush just completed: the accumulated bytes and
// record count reset to zero and the interval trigger starts counting again
// from the current clock reading.
func (s *Scheduler) Synced() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.bytes = 0
	s.records = 0
	s.lastSync = s.clock.Now()
}

// Pending returns the bytes and records accumulated since the last Synced
// call.
func (s *Scheduler) Pending() (bytes int64, records int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.bytes, s.records
}

// MarkFlushed reduces the pending counters by the amount captured in a
// snapshot taken before an in-flight fsync started, so a Sync that runs
// without holding the caller's lock doesn't have to fall back to a full
// reset that would also discard whatever activity landed during the fsync.
// Both counters must be subtracted together: dropping only bytes would
// leave records growing unbounded, so every append past the first
// threshold would look due again.
func (s *Scheduler) MarkFlushed(bytes int64, records int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.bytes -= bytes
	if s.bytes < 0 {
		s.bytes = 0
	}
	s.records -= records
	if s.records < 0 {
		s.records = 0
	}
	s.lastSync = s.clock.Now()
}

// LastSync returns the clock reading recorded by the most recent Synced
// call, or the zero Time if no flush has happened yet.
func (s *Scheduler) LastSync() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastSync
}
