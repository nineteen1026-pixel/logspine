// Package subscribe lets readers learn when a stream has new data without
// polling the journal. A slow reader must never stall the writer, so
// Publish drops rather than blocks when a subscriber's buffer is full; the
// dropped count lets that reader notice and resynchronise from the last
// high watermark it saw.
package subscribe

import (
	"sync"
	"sync/atomic"

	"github.com/nineteen1026-pixel/logspine/internal/clock"
	"github.com/nineteen1026-pixel/logspine/internal/errs"
)

// DefaultBuffer is the channel capacity used when NewRegistry is given a
// non-positive bufferSize.
const DefaultBuffer = 16

// Event announces that a stream has advanced. HighWatermark is the new
// exclusive upper bound on visible offsets; Records lets a reader tell a
// single append apart from a batch without decoding anything.
type Event struct {
	Stream        string
	HighWatermark uint64
	Records       int
	AtUnixNano    int64
}

// Subscription is one reader's registration for Events. The zero value is
// not usable; obtain one through Registry.Subscribe.
type Subscription struct {
	id        uint64
	stream    string
	ch        chan Event
	dropped   atomic.Uint64
	closeOnce sync.Once
}

// ID returns the identifier assigned when the subscription was created.
// IDs are unique within their Registry and never reused.
func (s *Subscription) ID() uint64 { return s.id }

// Stream returns the name this subscription was registered for, or "" for
// a wildcard subscription matching every stream.
func (s *Subscription) Stream() string { return s.stream }

// Events returns the channel Publish delivers matching Events on. The
// channel is closed by Unsubscribe or by the owning Registry's Close.
func (s *Subscription) Events() <-chan Event { return s.ch }

// Dropped returns the count of Events discarded because the buffer was
// full when Publish tried to deliver.
func (s *Subscription) Dropped() uint64 { return s.dropped.Load() }

// Registry fans Events out to the live subscriptions for a set of streams.
// It is safe for concurrent use.
type Registry struct {
	mu         sync.Mutex
	clock      clock.Clock
	bufferSize int
	nextID     uint64
	subs       map[uint64]*Subscription
	closed     bool
}

// NewRegistry returns an empty Registry whose subscriptions buffer up to
// bufferSize Events before Publish starts dropping. A non-positive
// bufferSize is replaced with DefaultBuffer.
func NewRegistry(bufferSize int, c clock.Clock) *Registry {
	if bufferSize <= 0 {
		bufferSize = DefaultBuffer
	}
	return &Registry{
		clock:      c,
		bufferSize: bufferSize,
		subs:       make(map[uint64]*Subscription),
	}
}

// Subscribe registers a new Subscription for stream, or for every stream
// when stream is empty. It fails with errs.KindClosed once the Registry
// has been closed.
func (r *Registry) Subscribe(stream string) (*Subscription, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return nil, errs.New(errs.KindClosed, "subscribe.Registry.Subscribe", "registry is closed")
	}
	r.nextID++
	sub := &Subscription{
		id:     r.nextID,
		stream: stream,
		ch:     make(chan Event, r.bufferSize),
	}
	r.subs[sub.id] = sub
	return sub, nil
}

// Unsubscribe removes sub from the registry and closes its Events channel.
// It is a no-op for a nil Subscription and idempotent for one already
// removed.
func (r *Registry) Unsubscribe(sub *Subscription) {
	if sub == nil {
		return
	}
	r.mu.Lock()
	delete(r.subs, sub.id)
	r.mu.Unlock()
	sub.closeOnce.Do(func() { close(sub.ch) })
}

// Publish delivers ev to every subscription matching ev.Stream (wildcard
// included) and returns how many received it. A zero AtUnixNano is filled
// in from the clock; a full buffer increments Dropped instead of blocking.
func (r *Registry) Publish(ev Event) int {
	if ev.AtUnixNano == 0 {
		ev.AtUnixNano = clock.UnixNano(r.clock.Now())
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	delivered := 0
	for _, sub := range r.subs {
		if sub.stream != "" && sub.stream != ev.Stream {
			continue
		}
		select {
		case sub.ch <- ev:
			delivered++
		default:
			sub.dropped.Add(1)
		}
	}
	return delivered
}

// Count returns the number of subscriptions registered for stream, or the
// total subscription count when stream is empty. A specific name counts
// only exact matches, not wildcard subscriptions that also receive it.
func (r *Registry) Count(stream string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	if stream == "" {
		return len(r.subs)
	}
	n := 0
	for _, sub := range r.subs {
		if sub.stream == stream {
			n++
		}
	}
	return n
}

// HasSubscribers reports whether an exact subscription matches stream.
func (r *Registry) HasSubscribers(stream string) bool {
	for _, sub := range r.subs {
		if sub.stream == stream {
			return true
		}
	}
	return false
}

// Close unsubscribes every live subscription and marks the Registry
// closed. It is idempotent.
func (r *Registry) Close() {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return
	}
	r.closed = true
	subs := make([]*Subscription, 0, len(r.subs))
	for _, sub := range r.subs {
		subs = append(subs, sub)
	}
	r.subs = make(map[uint64]*Subscription)
	r.mu.Unlock()
	for _, sub := range subs {
		sub.closeOnce.Do(func() { close(sub.ch) })
	}
}

// Closed reports whether Close has been called.
func (r *Registry) Closed() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.closed
}
