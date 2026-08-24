// Package quorum tracks replica acknowledgements and derives the high
// watermark a leader may expose to readers.
//
// A record only becomes visible once enough replicas hold a durable copy
// of it; until then a leader failover could lose it. Tracker is the piece
// that turns a stream of per-replica "I have up to offset N" reports into
// that single visibility boundary, without knowing anything about how the
// acknowledgements were transported.
package quorum

import (
	"sort"
	"sync"

	"github.com/nineteen1026-pixel/logspine/internal/clock"
	"github.com/nineteen1026-pixel/logspine/internal/errs"
)

// Ack records the last position a replica reported and when it did so.
type Ack struct {
	Replica    string
	Offset     uint64
	AtUnixNano int64
}

// Tracker accumulates the latest Ack from each replica. It is safe for
// concurrent use: acknowledgements typically arrive from independent
// network goroutines and the high watermark is read from yet another.
type Tracker struct {
	mu      sync.RWMutex
	minAcks int
	clock   clock.Clock
	acks    map[string]Ack
}

// NewTracker returns a Tracker that requires at least minAcks matching
// replicas before it will report a high watermark. A value below one is
// raised to one, since a quorum of zero would make every offset visible
// before anything has actually been durably stored anywhere.
func NewTracker(minAcks int, c clock.Clock) *Tracker {
	if minAcks < 1 {
		minAcks = 1
	}
	return &Tracker{minAcks: minAcks, clock: c, acks: make(map[string]Ack)}
}

// MinAcks reports the quorum size the tracker was constructed with.
func (t *Tracker) MinAcks() int {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.minAcks
}

// Observe records that replica has confirmed offset. Offsets must be
// monotonic per replica - a fetch protocol reporting a smaller offset than
// it already confirmed points at a bug in the caller, not a legitimate
// replication event, so it is rejected rather than silently accepted.
//
// A rejected observation records nothing: the map, Count, HighWatermark and
// every accessor stay exactly as they were, so a caller that folds the
// result into other components never finds a ghost acknowledgement left
// behind by a call that returned an error.
func (t *Tracker) Observe(replica string, offset uint64) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if err := t.validateAckLocked(replica, offset); err != nil {
		return err
	}
	t.acks[replica] = Ack{Replica: replica, Offset: offset, AtUnixNano: clock.UnixNano(t.clock.Now())}
	return nil
}

// PreviewObserve reports whether Observe would accept (replica, offset) and,
// if it would, the high watermark that recording it would produce - without
// changing any recorded state. A caller that folds the high watermark into
// other components (a journal, a checkpoint) can use it to reject an
// acknowledgement before any of those components has been touched, so a
// rejected acknowledgement leaves nothing behind in any of them.
func (t *Tracker) PreviewObserve(replica string, offset uint64) (newHighWatermark uint64, err error) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	if err := t.validateAckLocked(replica, offset); err != nil {
		return 0, err
	}
	return t.highWatermarkIfLocked(replica, offset), nil
}

// validateAckLocked enforces the Observe acceptance rules against the acks
// the caller already holds a lock over: a name must be present and the offset
// must not regress below the one already on record for that replica.
func (t *Tracker) validateAckLocked(replica string, offset uint64) error {
	const op = "quorum.Tracker.Observe"
	if replica == "" {
		return errs.New(errs.KindInvalid, op, "replica name must not be empty")
	}
	if prev, ok := t.acks[replica]; ok && offset < prev.Offset {
		return errs.New(errs.KindConflict, op, "replica offset must not regress")
	}
	return nil
}

// highWatermarkIfLocked returns the high watermark that would result from
// recording (replica, offset) on top of the current acks, without changing
// any state. It mirrors HighWatermark, including the below-quorum zero, so a
// preview and the value HighWatermark reports after a matching Observe agree.
func (t *Tracker) highWatermarkIfLocked(replica string, offset uint64) uint64 {
	count := len(t.acks)
	if _, ok := t.acks[replica]; !ok {
		count++
	}
	if count < t.minAcks {
		return 0
	}
	offsets := make([]uint64, 0, count)
	for name, a := range t.acks {
		if name == replica {
			continue
		}
		offsets = append(offsets, a.Offset)
	}
	offsets = append(offsets, offset)
	sort.Slice(offsets, func(i, j int) bool { return offsets[i] > offsets[j] })
	return offsets[t.minAcks-1]
}

// Forget removes a replica from tracking, typically once it has been
// decommissioned. A subsequent Observe for the same name starts fresh
// rather than being compared against its old position.
func (t *Tracker) Forget(replica string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.acks, replica)
}

// Count reports how many replicas currently have a recorded Ack.
func (t *Tracker) Count() int {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return len(t.acks)
}

// HighWatermark returns the highest offset acknowledged by at least
// MinAcks replicas. With fewer tracked replicas than the quorum size, no
// offset can be considered durable yet, so it returns zero rather than an
// optimistic guess.
func (t *Tracker) HighWatermark() uint64 {
	t.mu.RLock()
	defer t.mu.RUnlock()
	if len(t.acks) < t.minAcks {
		return 0
	}
	offsets := make([]uint64, 0, len(t.acks))
	for _, a := range t.acks {
		offsets = append(offsets, a.Offset)
	}
	sort.Slice(offsets, func(i, j int) bool { return offsets[i] > offsets[j] })
	return offsets[t.minAcks-1]
}

// Offsets returns a copy of every replica's last acknowledged offset.
// Callers get their own map so they cannot observe or corrupt the
// tracker's internal state.
func (t *Tracker) Offsets() map[string]uint64 {
	t.mu.RLock()
	defer t.mu.RUnlock()
	out := make(map[string]uint64, len(t.acks))
	for name, a := range t.acks {
		out[name] = a.Offset
	}
	return out
}

// LastAck returns the most recent Ack recorded for replica, if any.
func (t *Tracker) LastAck(replica string) (Ack, bool) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	a, ok := t.acks[replica]
	return a, ok
}

// Lagging reports, sorted by name, every tracked replica whose distance
// from leaderOffset exceeds maxLag. A replica that has somehow reported
// past leaderOffset is never considered lagging.
func (t *Tracker) Lagging(leaderOffset uint64, maxLag uint64) []string {
	t.mu.RLock()
	defer t.mu.RUnlock()
	var out []string
	for name, a := range t.acks {
		if a.Offset >= leaderOffset {
			continue
		}
		if leaderOffset-a.Offset > maxLag {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}
