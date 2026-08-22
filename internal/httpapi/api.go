// Package httpapi exposes a read-only operations surface for a running
// logspine instance: a small JSON API plus a single embedded HTML page
// that polls it. Every route only ever answers GET or HEAD.
//
// It deliberately does not import internal/topic, which owns the stream
// engine and registry; it declares its own narrow Provider interface and
// StreamStats view instead, keeping httpapi testable against a fake and
// the dependency direction inward toward engine types like record.Record.
package httpapi

import (
	"encoding/json"
	"net/http"
	"sort"

	"github.com/nineteen1026-pixel/logspine/internal/clock"
	"github.com/nineteen1026-pixel/logspine/internal/errs"
	"github.com/nineteen1026-pixel/logspine/internal/health"
	"github.com/nineteen1026-pixel/logspine/internal/metrics"
	"github.com/nineteen1026-pixel/logspine/internal/record"
	"github.com/nineteen1026-pixel/logspine/internal/retention"
)

// DefaultMaxRecords bounds Options.MaxRecords when the caller leaves it at
// zero, so a stray "limit=1000000" cannot page an entire stream into one
// response.
const DefaultMaxRecords = 200

// StreamStats is httpapi's own view of a stream's shape, kept separate
// from any richer engine type so its internal bookkeeping can change freely.
type StreamStats struct {
	Name            string `json:"name"`
	StartOffset     uint64 `json:"start_offset"`
	NextOffset      uint64 `json:"next_offset"`
	HighWatermark   uint64 `json:"high_watermark"`
	StableOffset    uint64 `json:"stable_offset"`
	Records         int    `json:"records"`
	Bytes           int64  `json:"bytes"`
	Segments        int    `json:"segments"`
	Replicas        int    `json:"replicas"`
	UpdatedUnixNano int64  `json:"updated_unix_nano"`
}

// Provider is the entire read surface httpapi needs from whatever engine
// hosts it; its narrowness is what lets it be tested against a fake.
type Provider interface {
	Streams() []StreamStats
	Stream(name string) (StreamStats, bool)
	Records(stream string, offset uint64, limit int) ([]record.Record, error)
	Segments(stream string) ([]retention.SegmentInfo, error)
	Samples() []metrics.Sample
	Checks() []health.Check
	Overall() health.Status
}

// Options configures a Server.
type Options struct {
	Provider   Provider    // required; New rejects nil
	Clock      clock.Clock // nil defaults to clock.NewSystem()
	Version    string      // echoed on /api/info and the embedded page
	MaxRecords int         // <=0 falls back to DefaultMaxRecords
}

// Server serves the read-only operations API and its embedded page.
type Server struct {
	opts   Options
	mux    *http.ServeMux
	routes []string
}

// routeEntry pairs a URL pattern with its handler for New's mux setup.
type routeEntry struct {
	pattern string
	handler http.HandlerFunc
}

// apiRoutes lists every JSON endpoint; guard applies GET/HEAD-only.
func (s *Server) apiRoutes() []routeEntry {
	return []routeEntry{
		{"/api/info", s.handleInfo},
		{"/api/health", s.handleHealth},
		{"/api/metrics", s.handleMetrics},
		{"/api/streams", s.handleStreams},
		{"/api/streams/{name}", s.handleStream},
		{"/api/streams/{name}/segments", s.handleStreamSegments},
		{"/api/streams/{name}/records", s.handleStreamRecords},
	}
}

// New builds a Server around opts. A nil Provider is rejected up front so
// a missing dependency fails at construction, not on the first request.
func New(opts Options) (*Server, error) {
	const op = "httpapi.New"
	if opts.Provider == nil {
		return nil, errs.New(errs.KindInvalid, op, "provider must not be nil")
	}
	if opts.Clock == nil {
		opts.Clock = clock.NewSystem()
	}
	if opts.MaxRecords <= 0 {
		opts.MaxRecords = DefaultMaxRecords
	}

	s := &Server{opts: opts, mux: http.NewServeMux()}

	var routes []string
	for _, rt := range s.apiRoutes() {
		s.mux.HandleFunc(rt.pattern, guard(rt.handler))
		routes = append(routes, "GET "+rt.pattern)
	}
	routes = append(routes, s.registerUI()...)

	sort.Strings(routes)
	s.routes = routes
	return s, nil
}

// Handler returns the http.Handler that serves every route on Server.
func (s *Server) Handler() http.Handler { return s.mux }

// Routes returns the sorted "METHOD pattern" list Server serves; it backs
// /api/info and lets tests assert on the route surface directly.
func (s *Server) Routes() []string {
	out := make([]string, len(s.routes))
	copy(out, s.routes)
	return out
}

// guard is the sole gate that keeps this operations surface read-only: it
// wraps h so the endpoint answers only GET and HEAD, no matter what h does.
func guard(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			methodNotAllowed(w)
			return
		}
		h(w, r)
	}
}

// writeJSON encodes v as the response body with the given status code.
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// apiError is the body of the "error" field in every error response.
type apiError struct {
	Kind    string `json:"kind"`
	Message string `json:"message"`
}

// errorEnvelope is the uniform shape of every non-2xx response, decodable
// with one struct regardless of which endpoint produced it.
type errorEnvelope struct {
	Error apiError `json:"error"`
}

// statusForKind maps an errs.Kind to an HTTP status; kinds other than the
// three named here become 500, since only these have an obvious mapping.
func statusForKind(k errs.Kind) int {
	switch k {
	case errs.KindNotFound:
		return http.StatusNotFound
	case errs.KindInvalid:
		return http.StatusBadRequest
	case errs.KindClosed:
		return http.StatusServiceUnavailable
	default:
		return http.StatusInternalServerError
	}
}

// writeError renders err with the status statusForKind derives from it.
func writeError(w http.ResponseWriter, err error) {
	kind := errs.KindOf(err)
	writeJSON(w, statusForKind(kind), errorEnvelope{Error: apiError{Kind: kind.String(), Message: err.Error()}})
}

// methodNotAllowed rejects a non GET/HEAD request with the Allow header
// the HTTP spec requires alongside a 405.
func methodNotAllowed(w http.ResponseWriter) {
	w.Header().Set("Allow", "GET, HEAD")
	writeJSON(w, http.StatusMethodNotAllowed, errorEnvelope{
		Error: apiError{Kind: "invalid", Message: "method not allowed: this is a read-only endpoint, use GET or HEAD"},
	})
}
