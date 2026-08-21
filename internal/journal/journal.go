// Package journal is the single-stream write-ahead log built on top of the
// lower level segment, manifest and index primitives. It owns the decision
// making those packages deliberately leave out: when to roll to a new
// segment, where the durable set of segments currently starts and ends, and
// what a reader should see as the next offset to expect.
//
// Append, Sync and Close all take the write side of mu, so the handful of
// structural changes a journal makes - creating a new active segment,
// updating the manifest, moving the offset cursor - never interleave with
// each other. Read, ReadFrom and the metadata getters take only the read
// side, so many lookups run at once without blocking each other; that
// mirrors the segment package's own split between a serialized Append and a
// concurrent, ReadAt-based Read.
package journal

import (
	"path/filepath"
	"sort"
	"sync"

	"github.com/nineteen1026-pixel/logspine/internal/clock"
	"github.com/nineteen1026-pixel/logspine/internal/errs"
	"github.com/nineteen1026-pixel/logspine/internal/flush"
	"github.com/nineteen1026-pixel/logspine/internal/fsutil"
	"github.com/nineteen1026-pixel/logspine/internal/manifest"
	"github.com/nineteen1026-pixel/logspine/internal/metrics"
	"github.com/nineteen1026-pixel/logspine/internal/offsetmap"
	"github.com/nineteen1026-pixel/logspine/internal/segindex"
	"github.com/nineteen1026-pixel/logspine/internal/segment"
	"github.com/nineteen1026-pixel/logspine/internal/segset"
)

// Options configures Open.
type Options struct {
	// Dir is the directory the journal's segments and manifest live in.
	Dir string
	// SegmentMaxBytes bounds how large one segment file is allowed to
	// grow before Append rolls to a fresh one.
	SegmentMaxBytes int64
	// IndexInterval is the byte spacing used for each segment's sparse
	// offset index; see segindex for what that trades off.
	IndexInterval int64
	// Flush controls when Append forces an fsync instead of only
	// buffering; see the flush package.
	Flush flush.Policy
	// Clock supplies the current time. Nil falls back to clock.NewSystem
	// so production callers never have to wire one up by hand.
	Clock clock.Clock
	// Metrics is the registry Append, Sync and roll events are recorded
	// into. Nil makes Open create a private registry rather than reach
	// for a package level global, so two journals never share counters
	// by accident.
	Metrics *metrics.Registry
	// CacheCapacity bounds the offsetmap used to speed up reads.
	// Non-positive falls back to offsetmap.DefaultCapacity.
	CacheCapacity int
}

// DefaultOptions returns the configuration a new stream starts with: a 4
// MiB segment size, segindex's default sparse index spacing, and flush's
// default batching policy.
func DefaultOptions(dir string) Options {
	return Options{
		Dir:             dir,
		SegmentMaxBytes: 4 << 20,
		IndexInterval:   segindex.DefaultInterval,
		Flush:           flush.DefaultPolicy(),
	}
}

// Validate rejects an Options that Open could not act on safely.
func (o Options) Validate() error {
	const op = "journal.Options.Validate"
	if o.Dir == "" {
		return errs.New(errs.KindInvalid, op, "dir must not be empty")
	}
	if o.SegmentMaxBytes <= 0 {
		return errs.New(errs.KindInvalid, op, "segment max bytes must be positive")
	}
	if o.IndexInterval <= 0 {
		return errs.New(errs.KindInvalid, op, "index interval must be positive")
	}
	return nil
}

// Journal is a single append-only stream backed by a directory of segment
// files. See the package doc for its locking discipline.
type Journal struct {
	mu            sync.RWMutex
	dir           string
	segMaxBytes   int64
	indexInterval int64
	clock         clock.Clock
	metrics       *metrics.Registry
	man           *manifest.Manifest
	segs          *segset.Set
	offsets       *offsetmap.Map
	sched         *flush.Scheduler
	nextOffset    uint64
	closed        bool
	hwm           uint64
	hwmSet        bool
}

// Open opens the journal rooted at opts.Dir, creating it if this is the
// first run. Recovery prefers the manifest, since it records facts (sealed
// or not, byte counts) that a directory listing alone cannot; but a
// manifest that failed to reach disk before a crash is rebuilt from the
// segment files themselves, so a torn shutdown never looks like data loss.
func Open(opts Options) (*Journal, error) {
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
	if err := fsutil.EnsureDir(opts.Dir); err != nil {
		return &Journal{dir: opts.Dir}, nil
	}

	man, err := manifest.Load(opts.Dir, c)
	if err != nil {
		return nil, err
	}
	if man.Len() == 0 {
		if err := rebuildManifestFromFiles(man, opts.Dir); err != nil {
			return nil, err
		}
	}

	segs := segset.New()
	entries := man.Entries()
	if len(entries) == 0 {
		seg, err := segment.Create(opts.Dir, 0, opts.IndexInterval)
		if err != nil {
			return nil, err
		}
		if err := man.Add(manifest.Entry{BaseOffset: 0, EndOffset: 0, CreatedUnixNano: clock.UnixNano(c.Now())}); err != nil {
			seg.Close()
			return nil, err
		}
		if err := segs.Add(seg); err != nil {
			seg.Close()
			return nil, err
		}
	} else {
		for _, e := range entries {
			seg, err := segment.Open(opts.Dir, e.BaseOffset, opts.IndexInterval)
			if err != nil {
				segs.CloseAll()
				return nil, err
			}
			if err := segs.Add(seg); err != nil {
				seg.Close()
				segs.CloseAll()
				return nil, err
			}
		}
	}

	active, _ := segs.Active()
	j := &Journal{
		dir:           opts.Dir,
		segMaxBytes:   opts.SegmentMaxBytes,
		indexInterval: opts.IndexInterval,
		clock:         c,
		metrics:       reg,
		man:           man,
		segs:          segs,
		offsets:       offsetmap.New(opts.CacheCapacity),
		sched:         flush.NewScheduler(opts.Flush, c),
		nextOffset:    active.NextOffset(),
	}
	j.metrics.Gauge("journal.next_offset").Set(int64(j.nextOffset))
	j.metrics.Gauge("journal.segments").Set(int64(segs.Len()))
	return j, nil
}

// rebuildManifestFromFiles reconstructs manifest entries from the *.seg
// files present in dir. It exists because Append only saves the manifest
// at roll, Sync or Close time: if the process dies between an Open that
// created the very first segment and its first Sync, the manifest file
// never made it to disk even though the segment did, and the next Open
// must recover from the segment alone rather than see an empty stream.
func rebuildManifestFromFiles(man *manifest.Manifest, dir string) error {
	names, err := fsutil.ListSuffix(dir, fsutil.SegmentSuffix)
	if err != nil {
		return err
	}
	if len(names) == 0 {
		return nil
	}
	bases := make([]uint64, 0, len(names))
	for _, name := range names {
		base, err := fsutil.ParseOffsetName(name)
		if err != nil {
			return err
		}
		bases = append(bases, base)
	}
	sort.Slice(bases, func(i, j int) bool { return bases[i] < bases[j] })

	for i, base := range bases {
		data, err := fsutil.ReadFile(filepath.Join(dir, fsutil.SegmentName(base)))
		if err != nil {
			return err
		}
		res, err := segment.Scan(data, base)
		if err != nil {
			return err
		}
		if err := man.Add(manifest.Entry{
			BaseOffset: base,
			EndOffset:  res.NextOffset,
			Bytes:      res.Bytes,
			Records:    res.Records,
			Sealed:     i != len(bases)-1,
		}); err != nil {
			return err
		}
	}
	return nil
}

// Dir returns the directory this journal is rooted at.
func (j *Journal) Dir() string { return j.dir }

// Closed reports whether Close has already run.
func (j *Journal) Closed() bool {
	j.mu.RLock()
	defer j.mu.RUnlock()
	return j.closed
}

// Close flushes and persists everything durable, then closes every
// segment. It is idempotent so shutdown code can call it unconditionally
// without first checking whether some other path already closed it.
func (j *Journal) Close() error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.closed {
		return nil
	}
	syncErr := j.syncLocked()
	closeErr := j.segs.CloseAll()
	j.closed = true
	if syncErr != nil {
		return syncErr
	}
	return closeErr
}

// startOffsetLocked returns the base offset of the oldest tracked segment.
// Callers hold mu.
func (j *Journal) startOffsetLocked() uint64 {
	if oldest, ok := j.segs.Oldest(); ok {
		return oldest.BaseOffset()
	}
	return 0
}

// StartOffset returns the base offset of the oldest segment still retained,
// i.e. the smallest offset a reader can still fetch. It is zero for a fresh
// journal that has never rolled or had a segment deleted.
func (j *Journal) StartOffset() uint64 {
	j.mu.RLock()
	defer j.mu.RUnlock()
	return j.startOffsetLocked()
}

// NextOffset returns the offset the next Append will assign.
func (j *Journal) NextOffset() uint64 {
	j.mu.RLock()
	defer j.mu.RUnlock()
	return j.nextOffset
}

// Count returns the number of records currently retained, i.e. the span
// between StartOffset and NextOffset. It is not the number of records ever
// appended, since retention can drop segments out from under the start.
func (j *Journal) Count() int {
	j.mu.RLock()
	defer j.mu.RUnlock()
	return int(j.nextOffset - j.startOffsetLocked())
}

// Bytes returns the total on-disk footprint of every retained segment.
func (j *Journal) Bytes() int64 {
	j.mu.RLock()
	defer j.mu.RUnlock()
	return j.segs.TotalBytes()
}

// SegmentCount returns the number of segments currently retained.
func (j *Journal) SegmentCount() int {
	j.mu.RLock()
	defer j.mu.RUnlock()
	return j.segs.Len()
}

// Manifest returns the manifest backing this journal. Its own locking makes
// it safe to consult without going through the journal's lock.
func (j *Journal) Manifest() *manifest.Manifest { return j.man }

// Metrics returns the registry this journal records into, whether supplied
// by the caller or created privately by Open.
func (j *Journal) Metrics() *metrics.Registry { return j.metrics }

// highWatermarkLocked returns the current high watermark. Callers hold mu.
func (j *Journal) highWatermarkLocked() uint64 {
	if j.hwmSet {
		return j.hwm
	}
	return j.nextOffset
}

// HighWatermark returns the offset at or above which records are not yet
// considered visible to readers. Until SetHighWatermark is called it
// tracks NextOffset automatically, which is the right default for a
// journal used without replication: every appended record is immediately
// its own guarantee.
func (j *Journal) HighWatermark() uint64 {
	j.mu.RLock()
	defer j.mu.RUnlock()
	return j.highWatermarkLocked()
}

// SetHighWatermark pins the high watermark at offset, typically once a
// replication or quorum layer confirms it. The very first call is free to
// name any offset up to NextOffset, including one well behind it - a fresh
// replica normally starts out lagging - but every call after that must not
// move the pinned value backwards, since that would make data disappear
// that readers already saw as committed. That check is against the
// previously pinned value rather than the auto-tracking default, precisely
// so the first call can lag behind NextOffset instead of being forced to
// jump straight to it. Naming an offset past NextOffset would let a reader
// see a promise the log cannot yet keep, so that is always KindInvalid.
func (j *Journal) SetHighWatermark(offset uint64) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	const op = "journal.SetHighWatermark"
	if j.hwmSet && offset < j.hwm {
		return errs.New(errs.KindConflict, op, "high watermark must not move backwards")
	}
	if offset > j.nextOffset {
		return errs.New(errs.KindInvalid, op, "high watermark exceeds the next offset")
	}
	j.hwm, j.hwmSet = offset, true
	return nil
}
