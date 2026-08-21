// Package metrics collects the small set of counters and gauges the write
// path exposes about itself: bytes appended, batches sealed, flushes done,
// subscribers dropped and so on.
//
// The package does not know about any specific exporter format. Registry.
// Snapshot hands back a plain, deterministically ordered slice that a
// caller can render however it needs to.
package metrics

import (
	"sort"
	"sync"
	"sync/atomic"
)

// Sample is one point-in-time reading taken from a Registry. Kind is either
// "counter" or "gauge" so that a renderer can tell the two apart without a
// type switch.
type Sample struct {
	Name  string
	Kind  string
	Value int64
}

// Counter is a monotonically increasing count, such as records appended or
// flushes performed. It is safe for concurrent use.
type Counter struct {
	v atomic.Int64
}

// Add increases the counter by delta. A negative delta is ignored rather
// than rejected, since a counter that could go backwards would no longer
// be a counter.
func (c *Counter) Add(delta int64) {
	if delta < 0 {
		return
	}
	c.v.Add(delta)
}

// Inc increases the counter by one.
func (c *Counter) Inc() {
	c.v.Add(1)
}

// Value returns the current count.
func (c *Counter) Value() int64 {
	return c.v.Load()
}

// Gauge is a value that can move in either direction, such as bytes
// currently buffered or the number of live subscribers. It is safe for
// concurrent use.
type Gauge struct {
	v atomic.Int64
}

// Set overwrites the gauge with v.
func (g *Gauge) Set(v int64) {
	g.v.Store(v)
}

// Add adjusts the gauge by delta, which may be negative.
func (g *Gauge) Add(delta int64) {
	g.v.Add(delta)
}

// Value returns the current reading.
func (g *Gauge) Value() int64 {
	return g.v.Load()
}

// Registry is the set of named counters and gauges a component publishes.
// It is meant to be shared by every goroutine in a writer, which is why
// name lookup takes a RWMutex while the instruments use atomics for the
// hot increment path.
type Registry struct {
	mu       sync.RWMutex
	counters map[string]*Counter
	gauges   map[string]*Gauge
}

// NewRegistry returns an empty Registry.
func NewRegistry() *Registry {
	return &Registry{
		counters: make(map[string]*Counter),
		gauges:   make(map[string]*Gauge),
	}
}

// Counter returns the named counter, creating it on first use. Repeated
// calls with the same name return the same instance, so unrelated callers
// asking for "records.appended" share one accumulator.
func (r *Registry) Counter(name string) *Counter {
	r.mu.RLock()
	if c, ok := r.counters[name]; ok {
		r.mu.RUnlock()
		return c
	}
	r.mu.RUnlock()

	r.mu.Lock()
	defer r.mu.Unlock()
	if c, ok := r.counters[name]; ok {
		return c
	}
	c := &Counter{}
	r.counters[name] = c
	return c
}

// Gauge returns the named gauge, creating it on first use. If name is
// already registered as a Counter, Gauge returns a fresh, unregistered
// Gauge instead of panicking or aliasing the counter, which keeps the
// mistake local instead of corrupting Snapshot output for everyone else.
func (r *Registry) Gauge(name string) *Gauge {
	r.mu.RLock()
	if g, ok := r.gauges[name]; ok {
		r.mu.RUnlock()
		return g
	}
	if _, taken := r.counters[name]; taken {
		r.mu.RUnlock()
		return &Gauge{}
	}
	r.mu.RUnlock()

	r.mu.Lock()
	defer r.mu.Unlock()
	if g, ok := r.gauges[name]; ok {
		return g
	}
	if _, taken := r.counters[name]; taken {
		return &Gauge{}
	}
	g := &Gauge{}
	r.gauges[name] = g
	return g
}

// Names returns every registered instrument name in sorted order.
func (r *Registry) Names() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	names := make([]string, 0, len(r.counters)+len(r.gauges))
	for name := range r.counters {
		names = append(names, name)
	}
	for name := range r.gauges {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// Snapshot returns a reading of every instrument, sorted by name so that
// two snapshots of an unchanged registry are directly comparable.
func (r *Registry) Snapshot() []Sample {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Sample, 0, len(r.counters)+len(r.gauges))
	for name, c := range r.counters {
		out = append(out, Sample{Name: name, Kind: "counter", Value: c.Value()})
	}
	for name, g := range r.gauges {
		out = append(out, Sample{Name: name, Kind: "gauge", Value: g.Value()})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Reset discards every registered instrument. A pointer obtained before
// Reset keeps working; it simply stops being reachable through the
// registry, which is the behaviour tests rely on for a clean slate.
func (r *Registry) Reset() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.counters = make(map[string]*Counter)
	r.gauges = make(map[string]*Gauge)
}
