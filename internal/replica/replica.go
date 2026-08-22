// Package replica is the follower side of catch-up replication: given a leader snapshot and a follower's local log end, it decides whether to fetch forward, truncate back, or stay put, without ever performing the fetch or truncate itself.
package replica

import (
	"sync"

	"github.com/nineteen1026-pixel/logspine/internal/clock"
	"github.com/nineteen1026-pixel/logspine/internal/errs"
)

// State names the phase of catch-up a follower is in.
type State int

// The recognised follower states.
const (
	// StateUnknown precedes any evaluated leader snapshot.
	StateUnknown State = iota
	// StateTruncating means the log must be cut back before fetching.
	StateTruncating
	// StateFetching means the follower is behind on the same log.
	StateFetching
	// StateInSync means the follower has caught up to the leader's end.
	StateInSync
)

// String renders the state for logs and metrics labels.
func (s State) String() string {
	switch s {
	case StateTruncating:
		return "truncating"
	case StateFetching:
		return "fetching"
	case StateInSync:
		return "in_sync"
	default:
		return "unknown"
	}
}

// Leader is the leader-side facts a follower compares itself against.
type Leader struct {
	LogStartOffset, LogEndOffset, HighWatermark uint64
}

// Validate rejects a snapshot whose offsets are inconsistent, since a decision built on it could target a position that never existed.
func (l Leader) Validate() error {
	const op = "replica.Leader.Validate"
	if l.LogStartOffset > l.LogEndOffset {
		return errs.New(errs.KindInvalid, op, "log start offset exceeds log end offset")
	}
	if l.HighWatermark > l.LogEndOffset {
		return errs.New(errs.KindInvalid, op, "high watermark exceeds log end offset")
	}
	return nil
}

// Status is a point-in-time snapshot of a Follower's tracked position.
type Status struct {
	Name              string
	LogEndOffset, Lag uint64
	LastFetchUnixNano int64
	State             State
}

// Action is the decision for a Leader snapshot: a fetch to issue or a truncate to perform, never both.
type Action struct {
	State                        State
	FetchOffset, TruncateTo, Lag uint64
}

// Follower tracks one replica's catch-up progress and is safe for concurrent use.
type Follower struct {
	mu                sync.RWMutex
	name              string
	clock             clock.Clock
	logEnd, lag       uint64
	lastFetchUnixNano int64
	state             State
}

// NewFollower returns a Follower for name, starting unknown until the first Advance evaluates a Leader.
func NewFollower(name string, c clock.Clock) *Follower {
	return &Follower{name: name, clock: c}
}

// Name returns the replica name the Follower was constructed with.
func (f *Follower) Name() string { return f.name }

// Status returns the Follower's last recorded position and decision.
func (f *Follower) Status() Status {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return Status{f.name, f.logEnd, f.lag, f.lastFetchUnixNano, f.state}
}

// LogEndOffset returns the follower's last known local position.
func (f *Follower) LogEndOffset() uint64 {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return f.logEnd
}

// Lag reports how far behind l.LogEndOffset the follower is; a leader behind the follower (possible right after a failover) contributes none.
func (f *Follower) Lag(l Leader) uint64 {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return lagFor(f.logEnd, l)
}

// lagFor is lock free so Lag and planFor can share it under whatever lock, if any, their caller already holds.
func lagFor(own uint64, l Leader) uint64 {
	if l.LogEndOffset < own {
		return 0
	}
	return l.LogEndOffset - own
}

// planFor is shared by Plan and Advance: a position below the leader's start had that data deleted out from under it and must truncate up to the new start; one past the leader's end diverged (a stale leader election) and must truncate down to the shared end; otherwise the follower is caught up or behind on the same log.
func planFor(own uint64, l Leader) (Action, error) {
	if err := l.Validate(); err != nil {
		return Action{}, err
	}
	lag := lagFor(own, l)
	switch {
	case own < l.LogStartOffset:
		return Action{State: StateTruncating, TruncateTo: l.LogStartOffset, Lag: lag}, nil
	case own > l.LogEndOffset:
		return Action{State: StateTruncating, TruncateTo: l.LogEndOffset, Lag: lag}, nil
	case own == l.LogEndOffset:
		return Action{State: StateInSync, FetchOffset: own, Lag: lag}, nil
	default:
		return Action{State: StateFetching, FetchOffset: own, Lag: lag}, nil
	}
}

// Plan computes the Action for l without changing recorded state, so it is safe to call speculatively.
func (f *Follower) Plan(l Leader) (Action, error) {
	f.mu.RLock()
	own := f.logEnd
	f.mu.RUnlock()
	return planFor(own, l)
}

// Advance records that the follower fetched up to fetchedTo and returns the resulting decision against l; position and fetch time update unconditionally other than the monotonicity check, so a caller that already fetched can record it even when l turns out invalid.
func (f *Follower) Advance(l Leader, fetchedTo uint64) (Action, error) {
	const op = "replica.Follower.Advance"
	f.mu.Lock()
	defer f.mu.Unlock()
	if fetchedTo < f.logEnd {
		return Action{}, errs.New(errs.KindConflict, op, "fetch offset must not regress")
	}
	f.logEnd = fetchedTo
	f.lastFetchUnixNano = clock.UnixNano(f.clock.Now())
	action, err := planFor(f.logEnd, l)
	if err != nil {
		return Action{}, err
	}
	f.state, f.lag = action.State, action.Lag
	return action, nil
}

// TruncateTo forces the recorded position down to offset; it never moves the position forward.
func (f *Follower) TruncateTo(offset uint64) error {
	const op = "replica.Follower.TruncateTo"
	f.mu.Lock()
	defer f.mu.Unlock()
	if offset > f.logEnd {
		return errs.New(errs.KindInvalid, op, "truncate target must not exceed the current position")
	}
	f.logEnd = offset
	return nil
}

// Reset returns the Follower to the state it was in right after construction.
func (f *Follower) Reset() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.logEnd, f.lastFetchUnixNano, f.state, f.lag = 0, 0, StateUnknown, 0
}
