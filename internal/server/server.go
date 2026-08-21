// Package server wires the engine together: crash recovery, the stream
// manager, the read only HTTP surface, and the periodic maintenance pass
// that enforces retention and persists checkpoints.
//
// The package deliberately owns no storage logic of its own. Everything it
// does is sequencing: recover before opening, open before serving, and stop
// serving before closing the journals.
package server

import (
	"context"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/nineteen1026-pixel/logspine/internal/clock"
	"github.com/nineteen1026-pixel/logspine/internal/config"
	"github.com/nineteen1026-pixel/logspine/internal/errs"
	"github.com/nineteen1026-pixel/logspine/internal/health"
	"github.com/nineteen1026-pixel/logspine/internal/httpapi"
	"github.com/nineteen1026-pixel/logspine/internal/metrics"
	"github.com/nineteen1026-pixel/logspine/internal/recovery"
	"github.com/nineteen1026-pixel/logspine/internal/segindex"
	"github.com/nineteen1026-pixel/logspine/internal/subscribe"
	"github.com/nineteen1026-pixel/logspine/internal/topic"
)

// Version identifies the build. It is reported on /api/info.
const Version = "0.1.0"

// shutdownGrace bounds how long Close waits for in flight requests.
const shutdownGrace = 5 * time.Second

// Options configures a Server.
type Options struct {
	// Config is the engine configuration. An invalid configuration is
	// rejected by New rather than silently repaired.
	Config config.Config
	// Clock supplies the current time; nil falls back to clock.NewSystem.
	Clock clock.Clock
	// Version overrides the reported build version.
	Version string
}

// Report summarises one maintenance pass.
type Report struct {
	Streams         int
	Records         int
	Bytes           int64
	SegmentsDeleted int
	Repairs         int
	Status          health.Status
	AtUnixNano      int64
}

// Healthy reports whether the pass left every subsystem healthy.
func (r Report) Healthy() bool { return r.Status == health.StatusHealthy }

// Server owns the engine lifecycle.
type Server struct {
	cfg     config.Config
	clk     clock.Clock
	version string

	metrics *metrics.Registry
	subs    *subscribe.Registry
	checks  *health.Reporter
	topics  *topic.Manager
	api     *httpapi.Server

	mu     sync.Mutex
	http   *http.Server
	closed bool
}

// New recovers the data directory, opens every configured stream, and builds
// the HTTP surface. It does not listen on the network; call Serve or
// ListenAndServe for that.
func New(opts Options) (*Server, error) {
	cfg := opts.Config
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	clk := opts.Clock
	if clk == nil {
		clk = clock.NewSystem()
	}
	version := opts.Version
	if version == "" {
		version = Version
	}

	s := &Server{
		cfg:     cfg,
		clk:     clk,
		version: version,
		metrics: metrics.NewRegistry(),
		checks:  health.NewReporter(clk),
	}
	s.subs = subscribe.NewRegistry(cfg.SubscribeBuffer, clk)

	repairs, err := s.recoverStreams()
	if err != nil {
		return nil, err
	}

	topics, err := topic.Open(topic.Options{
		Config:        cfg,
		Clock:         clk,
		Metrics:       s.metrics,
		Subscriptions: s.subs,
	})
	if err != nil {
		return nil, err
	}
	s.topics = topics

	api, err := httpapi.New(httpapi.Options{
		Provider:   &provider{srv: s},
		Clock:      clk,
		Version:    version,
		MaxRecords: httpapi.DefaultMaxRecords,
	})
	if err != nil {
		topics.Close()
		return nil, err
	}
	s.api = api

	s.checks.Set("recovery", health.StatusHealthy, describeRepairs(repairs))
	s.refreshChecks()
	return s, nil
}

// recoverStreams runs crash recovery over every configured stream directory
// before any journal is opened. Recovery has to come first: opening a
// journal on top of a torn tail would append after damaged bytes and make
// the segment permanently unreadable.
func (s *Server) recoverStreams() (int, error) {
	total := 0
	for _, name := range s.cfg.Streams {
		report, err := recovery.Run(recovery.Options{
			Dir:           s.cfg.StreamDir(name),
			IndexInterval: indexInterval(s.cfg),
			Clock:         s.clk,
			TruncateTorn:  true,
		})
		if err != nil {
			s.checks.Set("recovery", health.StatusFailed, name+": "+err.Error())
			if errs.KindOf(err) == errs.KindInvalid {
				continue
			}
			return total, errs.Wrapf(errs.KindCorrupt, "server.New", err, "recovering stream %q", name)
		}
		total += len(report.Repairs)
	}
	return total, nil
}

func indexInterval(cfg config.Config) int64 {
	if cfg.IndexInterval > 0 {
		return cfg.IndexInterval
	}
	return segindex.DefaultInterval
}

func describeRepairs(n int) string {
	if n == 0 {
		return "no torn segment tails found"
	}
	return "truncated torn tails on recovery"
}

// Config returns the configuration the server was built with.
func (s *Server) Config() config.Config { return s.cfg }

// Topics exposes the stream manager for embedding callers.
func (s *Server) Topics() *topic.Manager { return s.topics }

// Metrics exposes the shared registry.
func (s *Server) Metrics() *metrics.Registry { return s.metrics }

// Health exposes the health reporter.
func (s *Server) Health() *health.Reporter { return s.checks }

// Subscriptions exposes the append notification registry.
func (s *Server) Subscriptions() *subscribe.Registry { return s.subs }

// Handler returns the read only HTTP handler.
func (s *Server) Handler() http.Handler { return s.api.Handler() }

// Addr returns the configured listen address.
func (s *Server) Addr() string { return s.cfg.Addr }

// Serve accepts connections on ln until Close is called.
func (s *Server) Serve(ln net.Listener) error {
	srv := &http.Server{
		Handler:           s.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return errs.New(errs.KindClosed, "server.Serve", "server is closed")
	}
	s.http = srv
	s.mu.Unlock()

	err := srv.Serve(ln)
	if err == http.ErrServerClosed {
		return nil
	}
	return errs.Wrap(errs.KindInvalid, "server.Serve", err)
}

// ListenAndServe binds the configured address and serves until Close.
func (s *Server) ListenAndServe() error {
	ln, err := net.Listen("tcp", s.cfg.Addr)
	if err != nil {
		return errs.Wrap(errs.KindInvalid, "server.ListenAndServe", err)
	}
	return s.Serve(ln)
}

// Shutdown stops accepting requests, leaving the journals open.
func (s *Server) Shutdown(ctx context.Context) error {
	s.mu.Lock()
	srv := s.http
	s.http = nil
	s.mu.Unlock()
	if srv == nil {
		return nil
	}
	return errs.Wrap(errs.KindInvalid, "server.Shutdown", srv.Shutdown(ctx))
}

// Close stops the HTTP surface and then closes every stream. It is
// idempotent, so a deferred Close next to an explicit one is harmless.
func (s *Server) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	s.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), shutdownGrace)
	defer cancel()
	first := s.Shutdown(ctx)
	s.subs.Close()
	if err := s.topics.Close(); err != nil && first == nil {
		first = err
	}
	return first
}
