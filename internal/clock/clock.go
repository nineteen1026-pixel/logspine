// Package clock provides an injectable time source.
//
// Every component in logspine that needs the current time takes a Clock
// instead of calling time.Now directly. Tests use Manual so that timing
// driven behaviour (flush intervals, retention ages, lease expiry) becomes
// fully deterministic.
package clock

import (
	"sync"
	"time"
)

// Clock is the minimal time surface used across the engine.
type Clock interface {
	// Now returns the current instant.
	Now() time.Time
	// Since returns the duration elapsed since t.
	Since(t time.Time) time.Duration
}

// System is a Clock backed by the operating system.
type System struct{}

// NewSystem returns a Clock backed by the operating system.
func NewSystem() System { return System{} }

// Now returns the wall clock reading of the host.
func (System) Now() time.Time { return time.Now() }

// Since returns the duration elapsed since t according to the host.
func (System) Since(t time.Time) time.Duration { return time.Since(t) }

// Manual is a Clock whose reading only changes when the test advances it.
// It is safe for concurrent use.
type Manual struct {
	mu  sync.Mutex
	now time.Time
}

// NewManual returns a Manual positioned at start.
func NewManual(start time.Time) *Manual {
	return &Manual{now: start}
}

// Now returns the current reading.
func (m *Manual) Now() time.Time {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.now
}

// Since returns the duration between t and the current reading. A reading
// that precedes t yields a negative duration, matching time.Since.
func (m *Manual) Since(t time.Time) time.Duration {
	return m.Now().Sub(t)
}

// Advance moves the reading forward by d. A non positive d leaves the
// reading untouched, which keeps callers from silently moving time
// backwards.
func (m *Manual) Advance(d time.Duration) time.Time {
	m.mu.Lock()
	defer m.mu.Unlock()
	if d > 0 {
		m.now = m.now.Add(d)
	}
	return m.now
}

// Set positions the reading at t.
func (m *Manual) Set(t time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.now = t
}

// Epoch is the reference instant used by tests and by the default Manual
// clock. It is deliberately a round UTC value so that encoded timestamps
// stay readable in failure output.
var Epoch = time.Date(2024, time.January, 1, 0, 0, 0, 0, time.UTC)

// NewManualEpoch returns a Manual positioned at Epoch.
func NewManualEpoch() *Manual { return NewManual(Epoch) }

// UnixNano converts an instant into the integer representation stored in
// record headers. The zero instant maps to zero rather than to the large
// negative value time.Time.UnixNano would produce.
func UnixNano(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixNano()
}

// FromUnixNano converts a stored timestamp back into an instant in UTC.
// Zero maps back to the zero instant.
func FromUnixNano(ns int64) time.Time {
	if ns == 0 {
		return time.Time{}
	}
	return time.Unix(0, ns).UTC()
}

// Elapsed reports whether at least d has passed between from and the
// clock reading. A zero from is treated as "never happened", which makes
// first-time triggers fire immediately.
func Elapsed(c Clock, from time.Time, d time.Duration) bool {
	if from.IsZero() {
		return true
	}
	if d <= 0 {
		return true
	}
	return c.Since(from) >= d
}
