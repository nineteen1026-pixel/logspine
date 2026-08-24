package topic

import (
	"sort"
	"sync"

	"github.com/nineteen1026-pixel/logspine/internal/clock"
	"github.com/nineteen1026-pixel/logspine/internal/config"
	"github.com/nineteen1026-pixel/logspine/internal/errs"
	"github.com/nineteen1026-pixel/logspine/internal/metrics"
	"github.com/nineteen1026-pixel/logspine/internal/subscribe"
)

// maxStreamNameLen and validStreamNameChar mirror config's stream name
// rule: Manager.Create takes names from callers directly, not from a
// pre-validated Config.Streams list, so it must reject the same shapes
// config.Validate would rather than let an unusable directory get created.
const maxStreamNameLen = 64

func validStreamName(name string) bool {
	if len(name) == 0 || len(name) > maxStreamNameLen {
		return false
	}
	for _, r := range name {
		ok := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_'
		if !ok {
			return false
		}
	}
	return true
}

// Options configures Open.
type Options struct {
	Config config.Config
	// Clock supplies the current time; nil falls back to clock.NewSystem.
	Clock clock.Clock
	// Metrics is the topic level registry Append, Read and retention events
	// are counted into; nil makes Open create a private one.
	Metrics *metrics.Registry
	// Subscriptions, when non-nil, receives one subscribe.Event per
	// successful append so readers can be woken instead of polling.
	Subscriptions *subscribe.Registry
}

// Validate delegates to Config.Validate, since every other Options field
// has its own safe default and cannot be malformed on its own.
func (o Options) Validate() error { return o.Config.Validate() }

// Manager owns every stream a running engine currently exposes, keyed by
// name. It is safe for concurrent use.
type Manager struct {
	mu      sync.RWMutex
	cfg     config.Config
	clock   clock.Clock
	metrics *metrics.Registry
	subs    *subscribe.Registry
	streams map[string]*Stream
}

// Open builds a Manager with one Stream per name in opts.Config.Streams,
// each rooted at Config.StreamDir(name). It closes whatever it already
// opened before returning an error, so a failed Open never leaks file
// handles for the streams that did succeed.
func Open(opts Options) (*Manager, error) {
	if err := opts.Validate(); err != nil {
		return nil, err
	}
	c := opts.Clock
	if c == nil {
		c = clock.NewSystem()
	}
	reg := opts.Metrics
	if reg == nil {
		reg = metrics.NewRegistry()
	}
	m := &Manager{
		cfg:     opts.Config,
		clock:   c,
		metrics: reg,
		subs:    opts.Subscriptions,
		streams: make(map[string]*Stream, len(opts.Config.Streams)),
	}
	for _, name := range opts.Config.Streams {
		s, err := openStream(m.cfg, name, m.clock, m.metrics, m.subs)
		if err != nil {
			m.Close()
			return nil, err
		}
		m.streams[name] = s
	}
	m.metrics.Gauge("topic.streams").Set(int64(len(m.streams)))
	return m, nil
}

// Names returns every stream name currently tracked, sorted.
func (m *Manager) Names() []string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	names := make([]string, 0, len(m.streams))
	for name := range m.streams {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// Len returns the number of streams currently tracked.
func (m *Manager) Len() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.streams)
}

// Stream returns the named stream, if tracked. ok is true only when the
// name maps to a non-nil stream: a name that was never added, or one whose
// Create is still in flight (Create stores a nil placeholder to guard
// against re-entrant creation), reads as not tracked so callers never
// receive a nil pointer they might otherwise dereference.
func (m *Manager) Stream(name string) (*Stream, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	s := m.streams[name]
	return s, s != nil
}

// Create opens a brand new stream named name and starts tracking it. It
// rejects a name config's own Streams list would have rejected, and a name
// already tracked, rather than silently reopening or overwriting it. A
// failure leaves no residue: the name is free to retry as soon as the
// underlying fault (a blocked path, a bad checkpoint, ...) clears, so a
// transient obstruction does not wedge the name as "already exists".
func (m *Manager) Create(name string) (*Stream, error) {
	const op = "topic.Manager.Create"
	if !validStreamName(name) {
		return nil, errs.New(errs.KindInvalid, op, "invalid stream name")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if s, exists := m.streams[name]; exists && s != nil {
		return nil, errs.New(errs.KindConflict, op, "stream already exists")
	}
	// Reserve the name with a nil placeholder so a re-entrant Create sees
	// the slot taken while openStream runs. Drop it on any failure so the
	// map never holds a nil that Len would count, Stream would surface, or
	// Close would deref via forEach.
	m.streams[name] = nil
	s, err := openStream(m.cfg, name, m.clock, m.metrics, m.subs)
	if err != nil {
		delete(m.streams, name)
		return nil, err
	}
	m.streams[name] = s
	m.metrics.Gauge("topic.streams").Set(int64(len(m.streams)))
	return s, nil
}

// Drop closes name's stream and stops tracking it. The stream's on-disk
// data is left untouched: deleting it is an operational decision with
// consequences (irreversible data loss) that this method should not make
// implicitly on a caller's behalf.
func (m *Manager) Drop(name string) error {
	m.mu.Lock()
	s, ok := m.streams[name]
	if !ok {
		m.mu.Unlock()
		return errs.New(errs.KindNotFound, "topic.Manager.Drop", "stream not found")
	}
	delete(m.streams, name)
	m.metrics.Gauge("topic.streams").Set(int64(len(m.streams)))
	m.mu.Unlock()
	return s.Close()
}

// Stats reports every tracked stream's Stats, sorted by name.
func (m *Manager) Stats() []Stats {
	m.mu.RLock()
	streams := make([]*Stream, 0, len(m.streams))
	for _, s := range m.streams {
		streams = append(streams, s)
	}
	m.mu.RUnlock()
	out := make([]Stats, len(streams))
	for i, s := range streams {
		out[i] = s.Stats()
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// EnforceRetention runs a retention pass over every tracked stream and
// returns how many segments were deleted in total. One stream's failure
// does not stop the rest from being processed; the first error seen is
// returned once every stream has had its turn.
func (m *Manager) EnforceRetention() (int, error) {
	m.mu.RLock()
	streams := make([]*Stream, 0, len(m.streams))
	for _, s := range m.streams {
		streams = append(streams, s)
	}
	m.mu.RUnlock()

	total := 0
	var firstErr error
	for _, s := range streams {
		plan, err := s.EnforceRetention()
		total += len(plan.Delete)
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return total, firstErr
}

// Sync flushes every tracked stream's journal to disk.
func (m *Manager) Sync() error { return m.forEach((*Stream).Sync) }

// SaveCheckpoints persists every tracked stream's checkpoint to disk.
func (m *Manager) SaveCheckpoints() error { return m.forEach((*Stream).SaveCheckpoint) }

// Close closes every tracked stream. It is idempotent, since Stream.Close
// itself is; every stream is still given a chance to close even if an
// earlier one failed, and the first error seen is returned.
func (m *Manager) Close() error { return m.forEach((*Stream).Close) }

// forEach runs fn against every tracked stream, continuing past individual
// failures and returning the first error encountered.
func (m *Manager) forEach(fn func(*Stream) error) error {
	m.mu.RLock()
	streams := make([]*Stream, 0, len(m.streams))
	for _, s := range m.streams {
		streams = append(streams, s)
	}
	m.mu.RUnlock()

	var firstErr error
	for _, s := range streams {
		if err := fn(s); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// Metrics returns the topic level registry this Manager and its streams
// record into.
func (m *Manager) Metrics() *metrics.Registry { return m.metrics }

// Config returns the configuration this Manager was opened with.
func (m *Manager) Config() config.Config { return m.cfg }
