// Package health aggregates the self reported status of every subsystem
// in a process into one read-only view, so that an operations endpoint
// can expose a single answer without polling each subsystem itself.
package health

import (
	"sort"
	"sync"
	"time"

	"github.com/nineteen1026-pixel/logspine/internal/clock"
)

// Status is the severity of a subsystem's most recently reported
// condition.
type Status int

// The recognised states, in declaration rather than severity order; see
// severity below for how they compare.
const (
	StatusUnknown Status = iota
	StatusHealthy
	StatusDegraded
	StatusFailed
)

// severity ranks each Status from best to worst as Healthy < Unknown <
// Degraded < Failed. Unknown sits between Healthy and Degraded rather
// than at either extreme: a subsystem that has never reported is not
// proof of trouble, so it must not outrank a Degraded one, but it is also
// not proof of health, so a Healthy report must still beat it. Without
// this ordering, Overall could call a node healthy purely because half
// its subsystems had not checked in yet.
var severity = map[Status]int{
	StatusHealthy:  0,
	StatusUnknown:  1,
	StatusDegraded: 2,
	StatusFailed:   3,
}

// String renders the status the way it should appear in logs and on an
// operations page.
func (s Status) String() string {
	switch s {
	case StatusHealthy:
		return "healthy"
	case StatusDegraded:
		return "degraded"
	case StatusFailed:
		return "failed"
	default:
		return "unknown"
	}
}

// WorseThan reports whether s is a more severe condition than other,
// under the Healthy < Unknown < Degraded < Failed ordering.
func (s Status) WorseThan(other Status) bool {
	return severity[s] > severity[other]
}

// Check is a single subsystem's most recently reported status.
type Check struct {
	Name       string
	Status     Status
	Detail     string
	AtUnixNano int64
}

// Reporter collects the Checks reported by every subsystem in the
// process. It is safe for concurrent use.
type Reporter struct {
	mu     sync.Mutex
	clock  clock.Clock
	checks map[string]Check
}

// NewReporter returns an empty Reporter that timestamps reports using c.
func NewReporter(c clock.Clock) *Reporter {
	return &Reporter{clock: c, checks: make(map[string]Check)}
}

// Set records the current Status of the subsystem named name, overwriting
// any earlier report under the same name. An empty name is ignored rather
// than rejected, so that a caller deriving a name from an optional
// configuration field does not have to guard every call site.
func (r *Reporter) Set(name string, st Status, detail string) {
	if name == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.checks[name] = Check{
		Name:       name,
		Status:     st,
		Detail:     detail,
		AtUnixNano: clock.UnixNano(r.clock.Now()),
	}
}

// Clear removes any Check recorded for name.
func (r *Reporter) Clear(name string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.checks, name)
}

// Get returns the Check recorded for name, if any.
func (r *Reporter) Get(name string) (Check, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	c, ok := r.checks[name]
	return c, ok
}

// Checks returns every recorded Check sorted by Name, giving callers a
// deterministic snapshot suitable for rendering or for tests.
func (r *Reporter) Checks() []Check {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]Check, 0, len(r.checks))
	for _, c := range r.checks {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Overall reports the worst Status among every recorded Check. It reports
// StatusUnknown when nothing has ever been reported, since a Reporter
// with no checks makes no claim to being healthy.
func (r *Reporter) Overall() Status {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.checks) == 0 {
		return StatusUnknown
	}
	first := true
	var worst Status
	for _, c := range r.checks {
		if first || c.Status.WorseThan(worst) {
			worst = c.Status
			first = false
		}
	}
	return worst
}

// Stale returns the sorted names of every Check that has not been
// refreshed within max, measured against the injected clock so the
// answer stays deterministic under a Manual clock in tests.
func (r *Reporter) Stale(max time.Duration) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for name, c := range r.checks {
		if clock.Elapsed(r.clock, clock.FromUnixNano(c.AtUnixNano), max) {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

// Len returns the number of Checks currently recorded.
func (r *Reporter) Len() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.checks)
}
