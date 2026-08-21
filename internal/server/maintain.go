package server

import (
	"strconv"
	"time"

	"github.com/nineteen1026-pixel/logspine/internal/clock"
	"github.com/nineteen1026-pixel/logspine/internal/errs"
	"github.com/nineteen1026-pixel/logspine/internal/health"
	"github.com/nineteen1026-pixel/logspine/internal/httpapi"
	"github.com/nineteen1026-pixel/logspine/internal/metrics"
	"github.com/nineteen1026-pixel/logspine/internal/record"
	"github.com/nineteen1026-pixel/logspine/internal/retention"
	"github.com/nineteen1026-pixel/logspine/internal/topic"
)

// staleCheck is how long a health check may go unrefreshed before the
// server reports it as degraded.
const staleCheck = 2 * time.Minute

// RunOnce performs a single maintenance pass: flush pending writes, enforce
// retention, persist checkpoints, and refresh the health view. The command
// line entry point calls it under -once so that a deployment can be verified
// without leaving a process behind, and the serve loop calls it on a timer.
func (s *Server) RunOnce() (Report, error) {
	if s.isClosed() {
		return Report{}, errs.New(errs.KindClosed, "server.RunOnce", "server is closed")
	}

	var first error
	if err := s.topics.Sync(); err != nil {
		first = err
		s.checks.Set("sync", health.StatusFailed, err.Error())
	} else {
		s.checks.Set("sync", health.StatusHealthy, "all streams flushed")
	}

	deleted, err := s.topics.EnforceRetention()
	if err != nil {
		if first == nil {
			first = err
		}
		s.checks.Set("retention", health.StatusDegraded, err.Error())
	} else {
		s.checks.Set("retention", health.StatusHealthy,
			"reclaimed "+strconv.Itoa(deleted)+" segments")
	}

	if err := s.topics.SaveCheckpoints(); err != nil {
		if first == nil {
			first = err
		}
		s.checks.Set("checkpoint", health.StatusFailed, err.Error())
	} else {
		s.checks.Set("checkpoint", health.StatusHealthy, "checkpoints persisted")
	}

	s.refreshChecks()
	report := s.snapshot()
	report.SegmentsDeleted = deleted
	s.metrics.Counter("server.maintenance_passes").Inc()
	s.metrics.Counter("server.segments_reclaimed").Add(int64(deleted))
	return report, first
}

// Maintain runs a maintenance pass every interval until stop is closed. It
// returns the number of completed passes so that callers can assert progress
// without reaching into the metrics registry.
func (s *Server) Maintain(interval time.Duration, stop <-chan struct{}) int {
	if interval <= 0 {
		interval = time.Minute
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	passes := 0
	for {
		select {
		case <-stop:
			return passes
		case <-ticker.C:
			if s.isClosed() {
				return passes
			}
			if _, err := s.RunOnce(); err == nil {
				passes++
			}
		}
	}
}

func (s *Server) isClosed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed
}

// snapshot aggregates the current stream statistics into a Report.
func (s *Server) snapshot() Report {
	stats := s.topics.Stats()
	report := Report{
		Streams:    len(stats),
		Status:     s.checks.Overall(),
		AtUnixNano: clock.UnixNano(s.clk.Now()),
	}
	for _, st := range stats {
		report.Records += st.Records
		report.Bytes += st.Bytes
	}
	return report
}

// refreshChecks recomputes the derived health signals and mirrors the
// aggregate state into the metrics registry, so an operator watching either
// surface sees the same thing.
func (s *Server) refreshChecks() {
	stats := s.topics.Stats()
	lagging := 0
	var records int
	var bytes int64
	for _, st := range stats {
		records += st.Records
		bytes += st.Bytes
		if st.HighWatermark < st.NextOffset {
			lagging++
		}
	}
	switch {
	case lagging == 0:
		s.checks.Set("watermark", health.StatusHealthy, "every stream is fully acknowledged")
	case lagging < len(stats):
		s.checks.Set("watermark", health.StatusDegraded,
			strconv.Itoa(lagging)+" streams have unacknowledged records")
	default:
		s.checks.Set("watermark", health.StatusDegraded, "no stream is fully acknowledged")
	}
	if stale := s.checks.Stale(staleCheck); len(stale) > 0 {
		s.checks.Set("freshness", health.StatusDegraded, "stale checks present")
	} else {
		s.checks.Set("freshness", health.StatusHealthy, "all checks are current")
	}

	s.metrics.Gauge("server.streams").Set(int64(len(stats)))
	s.metrics.Gauge("server.records").Set(int64(records))
	s.metrics.Gauge("server.bytes").Set(bytes)
	s.metrics.Gauge("server.health").Set(int64(s.checks.Overall()))
}

// provider adapts the engine to the read only view httpapi consumes. The
// indirection keeps httpapi free of any dependency on the storage packages,
// which is what lets it be tested against a hand written fake.
type provider struct {
	srv *Server
}

func toStreamStats(st topic.Stats) httpapi.StreamStats {
	return httpapi.StreamStats{
		Name:            st.Name,
		StartOffset:     st.StartOffset,
		NextOffset:      st.NextOffset,
		HighWatermark:   st.HighWatermark,
		StableOffset:    st.StableOffset,
		Records:         st.Records,
		Bytes:           st.Bytes,
		Segments:        st.Segments,
		Replicas:        st.Replicas,
		UpdatedUnixNano: st.UpdatedUnixNano,
	}
}

// Streams returns one view per configured stream.
func (p *provider) Streams() []httpapi.StreamStats {
	stats := p.srv.topics.Stats()
	out := make([]httpapi.StreamStats, 0, len(stats))
	for _, st := range stats {
		out = append(out, toStreamStats(st))
	}
	return out
}

// Stream returns the view of one stream.
func (p *provider) Stream(name string) (httpapi.StreamStats, bool) {
	stream, ok := p.srv.topics.Stream(name)
	if !ok {
		return httpapi.StreamStats{}, false
	}
	return toStreamStats(stream.Stats()), true
}

// Records reads a bounded window of records from a stream.
func (p *provider) Records(name string, offset uint64, limit int) ([]record.Record, error) {
	stream, ok := p.srv.topics.Stream(name)
	if !ok {
		return nil, errs.New(errs.KindNotFound, "server.Records", "unknown stream "+name)
	}
	return stream.Read(offset, limit)
}

// Segments lists the segments a stream currently retains.
func (p *provider) Segments(name string) ([]retention.SegmentInfo, error) {
	stream, ok := p.srv.topics.Stream(name)
	if !ok {
		return nil, errs.New(errs.KindNotFound, "server.Segments", "unknown stream "+name)
	}
	return stream.Segments(), nil
}

// Samples returns the current metric values.
func (p *provider) Samples() []metrics.Sample { return p.srv.metrics.Snapshot() }

// Checks returns the current health checks.
func (p *provider) Checks() []health.Check { return p.srv.checks.Checks() }

// Overall returns the aggregate health status.
func (p *provider) Overall() health.Status { return p.srv.checks.Overall() }
