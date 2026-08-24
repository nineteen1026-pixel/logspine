// Package topic turns a journal into the unit callers want to hold: a named
// stream with its own retention, compaction view and replica bookkeeping,
// plus a manager that keeps a set of those by name.
package topic

import (
	"sync"

	"github.com/nineteen1026-pixel/logspine/internal/checkpoint"
	"github.com/nineteen1026-pixel/logspine/internal/clock"
	"github.com/nineteen1026-pixel/logspine/internal/compact"
	"github.com/nineteen1026-pixel/logspine/internal/config"
	"github.com/nineteen1026-pixel/logspine/internal/cursor"
	"github.com/nineteen1026-pixel/logspine/internal/errs"
	"github.com/nineteen1026-pixel/logspine/internal/flush"
	"github.com/nineteen1026-pixel/logspine/internal/journal"
	"github.com/nineteen1026-pixel/logspine/internal/metrics"
	"github.com/nineteen1026-pixel/logspine/internal/quorum"
	"github.com/nineteen1026-pixel/logspine/internal/record"
	"github.com/nineteen1026-pixel/logspine/internal/retention"
	"github.com/nineteen1026-pixel/logspine/internal/subscribe"
)

// Stats is a cheap, point-in-time snapshot of one stream's position,
// footprint and replication state.
type Stats struct {
	Name            string
	StartOffset     uint64
	NextOffset      uint64
	HighWatermark   uint64
	StableOffset    uint64
	Records         int
	Bytes           int64
	Segments        int
	Replicas        int
	UpdatedUnixNano int64
}

// Stream is one named log: a journal plus the policy and bookkeeping that
// turn its append/read surface into something safe to run unattended. Every
// wrapped component is independently concurrency safe; mu only serializes
// ObserveAck and Close, which touch more than one of them at once.
type Stream struct {
	name        string
	clock       clock.Clock
	metrics     *metrics.Registry
	subs        *subscribe.Registry
	retention   retention.Policy
	compactOpts compact.Options
	j           *journal.Journal
	ckpt        *checkpoint.Store
	acks        *quorum.Tracker
	mu          sync.Mutex
	closed      bool
}

// openStream opens or creates the journal and checkpoint under
// cfg.StreamDir(name). reg is the caller's topic level registry, never the
// journal's own: each journal gets a private registry from journal.Open so
// that streams sharing one Manager never clobber each other's identically
// named "journal.*" instruments.
func openStream(cfg config.Config, name string, c clock.Clock, reg *metrics.Registry, subs *subscribe.Registry) (*Stream, error) {
	dir := cfg.StreamDir(name)
	j, err := journal.Open(journal.Options{
		Dir: dir, SegmentMaxBytes: cfg.SegmentMaxBytes, IndexInterval: cfg.IndexInterval,
		Flush: flush.Policy{MaxBytes: cfg.FlushMaxBytes, MaxRecords: cfg.FlushMaxRecords, MaxInterval: cfg.FlushInterval},
		Clock: c,
	})
	if err != nil {
		return nil, err
	}
	ckpt, err := checkpoint.Load(dir, c)
	if err != nil {
		j.Close()
		return nil, err
	}

	// Pin visibility to the last known durable point rather than the
	// journal's own "everything appended is visible" default: a restart
	// must not resurface records that never reached quorum before the
	// process stopped.
	initHW := ckpt.State().StableOffset
	if next := j.NextOffset(); initHW > next {
		initHW = next
	}
	if err := j.SetHighWatermark(initHW); err != nil {
		j.Close()
		return nil, err
	}

	return &Stream{
		name: name, clock: c, metrics: reg, subs: subs,
		retention: retention.Policy{
			MaxBytes: cfg.RetentionMaxBytes, MaxAge: cfg.RetentionMaxAge,
			MaxSegments: cfg.RetentionMaxSegments, MinSegments: cfg.RetentionMinSegments,
		},
		compactOpts: compact.DefaultOptions(),
		j:           j,
		ckpt:        ckpt,
		acks:        quorum.NewTracker(cfg.MinAcks, c),
	}, nil
}

// Name returns the stream's identity, matching its on-disk directory name.
func (s *Stream) Name() string { return s.name }

// Journal exposes the underlying journal for callers that need lower level
// access than Stream itself provides.
func (s *Stream) Journal() *journal.Journal { return s.j }

// Append writes a data record for key and value and returns its offset.
func (s *Stream) Append(key, value []byte) (uint64, error) {
	offset, err := s.j.Append(record.New(s.clock, key, value))
	if err != nil {
		return 0, err
	}
	s.metrics.Counter("topic.appends").Inc()
	s.publish(1)
	return offset, nil
}

// AppendTombstone writes a deletion marker for key, which compaction later
// uses to drop any earlier record sharing that key.
func (s *Stream) AppendTombstone(key []byte) (uint64, error) {
	offset, err := s.j.Append(record.NewTombstone(s.clock, key))
	if err != nil {
		return 0, err
	}
	s.metrics.Counter("topic.tombstones").Inc()
	s.publish(1)
	return offset, nil
}

// publish tells any subscribers the stream advanced; a no-op when the
// manager was opened without a subscribe.Registry.
func (s *Stream) publish(records int) {
	if s.subs == nil {
		return
	}
	s.subs.Publish(subscribe.Event{Stream: s.name, HighWatermark: s.j.HighWatermark(), Records: records})
}

// Read returns up to max records starting at offset, never crossing the
// current HighWatermark: unacknowledged records already sit in the journal
// but must stay invisible until quorum promotes them. Non-positive max is
// capped at whatever is visible instead of being treated as unlimited.
func (s *Stream) Read(offset uint64, max int) ([]record.Record, error) {
	const op = "topic.Stream.Read"
	hw := s.j.HighWatermark()
	if offset >= hw {
		if offset < s.j.StartOffset() || offset > s.j.NextOffset() {
			return nil, errs.New(errs.KindNotFound, op, "offset out of range")
		}
		return nil, nil
	}
	limit := int(hw - offset)
	if max > 0 && max < limit {
		limit = max
	}
	recs, err := s.j.ReadFrom(offset, limit)
	if err != nil {
		return nil, err
	}
	if len(recs) > 0 {
		s.metrics.Counter("topic.reads").Inc()
	}
	return recs, nil
}

// Cursor returns a sequential reader positioned at offset.
func (s *Stream) Cursor(offset uint64) (*cursor.Cursor, error) {
	return cursor.New(s.j, offset, cursor.DefaultBatch)
}

// Stats reports the stream's current position, footprint and replication
// state.
func (s *Stream) Stats() Stats {
	st := s.ckpt.State()
	return Stats{
		Name: s.name, StartOffset: s.j.StartOffset(), NextOffset: s.j.NextOffset(),
		HighWatermark: s.j.HighWatermark(), StableOffset: st.StableOffset,
		Records: s.j.Count(), Bytes: s.j.Bytes(), Segments: s.j.SegmentCount(),
		Replicas: s.acks.Count(), UpdatedUnixNano: st.UpdatedUnixNano,
	}
}

// Segments reports the stream's current segments in the shape the
// retention package expects.
func (s *Stream) Segments() []retention.SegmentInfo { return s.j.Segments() }

// EnforceRetention computes and applies a retention pass using the last
// checkpointed stable offset as the safe boundary, so a segment still
// holding unconfirmed data is never deleted regardless of age or budget.
func (s *Stream) EnforceRetention() (retention.Plan, error) {
	safe := s.ckpt.State().StableOffset
	plan := retention.Compute(s.retention, s.j.Segments(), safe, s.clock)
	if plan.Empty() {
		return plan, nil
	}
	bases := make([]uint64, len(plan.Delete))
	for i, seg := range plan.Delete {
		bases[i] = seg.BaseOffset
	}
	deleted, err := s.j.DeleteSegments(bases)
	if deleted > 0 {
		s.metrics.Counter("topic.retention_deletes").Add(int64(deleted))
	}
	return plan, err
}

// CompactedView runs compaction over every record the stream currently
// retains and returns the resulting view without touching disk: segments
// are immutable once sealed, so rewriting them would force every stream to
// pay for a re-encode whether or not the caller ever looks at the result.
// A read-only view leaves that cost, and whether to pay it, to the caller.
func (s *Stream) CompactedView() (compact.Result, error) {
	recs, err := s.j.ReadFrom(s.j.StartOffset(), 0)
	if err != nil {
		return compact.Result{}, err
	}
	return compact.Run(recs, s.compactOpts, s.clock), nil
}

// ObserveAck records that replica has durably stored up to offset, then
// folds the resulting quorum high watermark into the journal and the
// checkpoint together under mu, so neither is ever seen out of step with
// the other.
//
// A rejected acknowledgement changes nothing. The quorum preview and the
// log-end check both run before any component is touched, so an empty
// replica name, a regressing offset or an offset past the end of the log
// returns an error leaving the replica map, the high watermark and the
// checkpoint exactly as they were - and a subsequent valid acknowledgement
// proceeds normally.
func (s *Stream) ObserveAck(replica string, offset uint64) error {
	const op = "topic.Stream.ObserveAck"
	hw, err := s.acks.PreviewObserve(replica, offset)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	// An acknowledgement that would promote a high watermark past the log
	// end promises readers data the journal cannot yet back; reject it
	// before the quorum or the checkpoint are advanced, since neither can
	// be un-advanced once written.
	if hw > s.j.NextOffset() {
		return errs.New(errs.KindInvalid, op, "acknowledgement offset exceeds the log end")
	}
	if err := s.acks.Observe(replica, offset); err != nil {
		return err
	}
	if err := s.ckpt.Set(hw, segmentBaseFor(s.j.Segments(), hw)); err != nil {
		return err
	}
	return s.j.SetHighWatermark(hw)
}

// segmentBaseFor returns the highest segment BaseOffset not past hw, or
// zero if none qualifies.
func segmentBaseFor(segs []retention.SegmentInfo, hw uint64) uint64 {
	var base uint64
	for _, seg := range segs {
		if seg.BaseOffset <= hw && seg.BaseOffset >= base {
			base = seg.BaseOffset
		}
	}
	return base
}

// Replicas returns a copy of every replica's last acknowledged offset.
func (s *Stream) Replicas() map[string]uint64 { return s.acks.Offsets() }

// Checkpoint returns the stream's currently held checkpoint state.
func (s *Stream) Checkpoint() checkpoint.State { return s.ckpt.State() }

// SaveCheckpoint persists the checkpoint state to disk if it changed since
// the last save.
func (s *Stream) SaveCheckpoint() error { return s.ckpt.Save() }

// Sync flushes the journal's active segment and manifest to disk.
func (s *Stream) Sync() error { return s.j.Sync() }

// Close syncs the journal, persists the checkpoint, and releases the
// journal's file handles. It is idempotent, so shutdown code can call it
// unconditionally.
func (s *Stream) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	syncErr := s.j.Sync()
	ckptErr := s.ckpt.Save()
	closeErr := s.j.Close()
	if syncErr != nil {
		return syncErr
	}
	if ckptErr != nil {
		return ckptErr
	}
	return closeErr
}
