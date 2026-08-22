package journal

import (
	"github.com/nineteen1026-pixel/logspine/internal/clock"
	"github.com/nineteen1026-pixel/logspine/internal/errs"
	"github.com/nineteen1026-pixel/logspine/internal/manifest"
	"github.com/nineteen1026-pixel/logspine/internal/offsetmap"
	"github.com/nineteen1026-pixel/logspine/internal/record"
	"github.com/nineteen1026-pixel/logspine/internal/segment"
)

// Append writes r as the next record in the stream, assigning it the
// current NextOffset regardless of whatever r.Offset the caller filled in -
// offsets are the journal's to hand out, not the caller's to pick, since
// only the journal knows what has already been written.
func (j *Journal) Append(r record.Record) (uint64, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.closed {
		return 0, errs.New(errs.KindClosed, "journal.Append", "journal is closed")
	}
	return j.appendLocked(r)
}

// AppendBatch appends each of rs in order, stopping at the first error. The
// offsets assigned to every record that made it to disk before the failure
// are still returned alongside the error, so a caller can tell exactly
// where the batch stopped instead of having to assume nothing landed.
func (j *Journal) AppendBatch(rs []record.Record) ([]uint64, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.closed {
		return nil, errs.New(errs.KindClosed, "journal.AppendBatch", "journal is closed")
	}
	offsets := make([]uint64, 0, len(rs))
	for _, r := range rs {
		offset, err := j.appendLocked(r)
		if err != nil {
			return offsets, err
		}
		offsets = append(offsets, offset)
	}
	return offsets, nil
}

// appendLocked performs one append. Callers hold mu for writing.
func (j *Journal) appendLocked(r record.Record) (uint64, error) {
	r.Offset = j.nextOffset
	// Validate before touching segments or the manifest: a record that
	// record.Encode would reject later must fail here with no side
	// effect, so a rejected append never leaves behind a roll that only
	// happened because the size check ran ahead of the validity check.
	if err := r.Validate(); err != nil {
		return 0, err
	}

	active, ok := j.segs.Active()
	if !ok {
		return 0, errs.New(errs.KindInvalid, "journal.Append", "journal has no active segment")
	}
	if err := j.rollIfNeededLocked(active, r); err != nil {
		return 0, err
	}
	active, _ = j.segs.Active() // rollIfNeededLocked may have replaced it

	position, err := active.Append(r)
	if err != nil {
		return 0, err
	}
	encoded := record.EncodedLen(r)
	j.nextOffset++
	j.offsets.Put(r.Offset, offsetmap.Location{SegmentBase: active.BaseOffset(), Position: position})
	if err := j.updateActiveEntryLocked(active); err != nil {
		return r.Offset, err
	}

	j.metrics.Counter("journal.appends").Inc()
	j.metrics.Counter("journal.append_bytes").Add(int64(encoded))
	j.metrics.Gauge("journal.next_offset").Set(int64(j.nextOffset))

	if j.sched.Record(int64(encoded)) {
		if err := j.autoSyncLocked(active); err != nil {
			return r.Offset, err
		}
	}
	return r.Offset, nil
}

// autoSyncLocked runs the flush triggered automatically by the append that
// just crossed a Policy threshold. Callers hold mu for writing and it stays
// held across the fsync: the package's locking discipline is that Append,
// Sync and Close never interleave, so a concurrent append waits for the
// in-flight flush to finish rather than each waiting append deciding it too
// is due and firing its own redundant fsync. That serialization is what
// keeps journal.syncs close to one flush per threshold's worth of data
// under a burst instead of one per append.
func (j *Journal) autoSyncLocked(active *segment.Segment) error {
	if err := active.Sync(); err != nil {
		return err
	}
	if err := j.updateActiveEntryLocked(active); err != nil {
		return err
	}
	if err := j.man.Save(); err != nil {
		return err
	}
	j.sched.Synced()
	j.metrics.Counter("journal.syncs").Inc()
	return nil
}

// rollIfNeededLocked seals active and starts a fresh one if appending r
// would push active over the configured size limit. An empty active
// segment is never rolled away from - otherwise a single record larger
// than SegmentMaxBytes would roll forever, leaving a trail of empty
// segments behind it instead of the one oversized segment that actually
// holds the record.
func (j *Journal) rollIfNeededLocked(active *segment.Segment, r record.Record) error {
	if active.Bytes() == 0 {
		return nil
	}
	if active.Bytes()+int64(record.EncodedLen(r)) <= j.segMaxBytes {
		return nil
	}
	return j.rollLocked()
}

// entryForLocked returns the manifest entry for baseOffset, or a zero value
// carrying just that base offset if none is tracked yet. Callers hold mu.
func (j *Journal) entryForLocked(baseOffset uint64) manifest.Entry {
	for _, e := range j.man.Entries() {
		if e.BaseOffset == baseOffset {
			return e
		}
	}
	return manifest.Entry{BaseOffset: baseOffset}
}

// updateActiveEntryLocked refreshes the manifest's in-memory record for
// active to match its current size. It deliberately does not call Save:
// persisting the manifest on every single append would turn one fsync per
// batch into two, so the on-disk copy is only guaranteed current at roll,
// Sync and Close time, and recovery falls back to rebuildManifestFromFiles
// to close that gap after a crash.
func (j *Journal) updateActiveEntryLocked(active *segment.Segment) error {
	e := j.entryForLocked(active.BaseOffset())
	e.EndOffset = active.NextOffset()
	e.Bytes = active.Bytes()
	e.Records = active.Count()
	e.Sealed = false
	return j.man.Update(e)
}

// rollLocked seals the current active segment and opens a new one starting
// at nextOffset. Callers hold mu.
func (j *Journal) rollLocked() error {
	active, ok := j.segs.Active()
	if !ok {
		return errs.New(errs.KindInvalid, "journal.roll", "no active segment to seal")
	}
	if err := active.Sync(); err != nil {
		return err
	}
	sealed := j.entryForLocked(active.BaseOffset())
	sealed.EndOffset = active.NextOffset()
	sealed.Bytes = active.Bytes()
	sealed.Records = active.Count()
	sealed.Sealed = true
	if err := j.man.Update(sealed); err != nil {
		return err
	}

	seg, err := segment.Create(j.dir, j.nextOffset, j.indexInterval)
	if err != nil {
		return err
	}
	if err := j.man.Add(manifest.Entry{
		BaseOffset:      j.nextOffset,
		EndOffset:       j.nextOffset,
		CreatedUnixNano: clock.UnixNano(j.clock.Now()),
	}); err != nil {
		seg.Close()
		return err
	}
	if err := j.segs.Add(seg); err != nil {
		seg.Close()
		return err
	}
	if err := j.man.Save(); err != nil {
		return err
	}
	j.metrics.Counter("journal.rolls").Inc()
	j.metrics.Gauge("journal.segments").Set(int64(j.segs.Len()))
	return nil
}

// Sync flushes the active segment and persists the manifest, then resets
// the flush scheduler so its interval trigger starts counting again from
// now.
func (j *Journal) Sync() error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.closed {
		return errs.New(errs.KindClosed, "journal.Sync", "journal is closed")
	}
	return j.syncLocked()
}

// syncLocked does the work behind Sync, shared with Close which must sync
// as its very last durable action before releasing file handles. Callers
// hold mu.
func (j *Journal) syncLocked() error {
	if active, ok := j.segs.Active(); ok {
		if err := active.Sync(); err != nil {
			return err
		}
		if err := j.updateActiveEntryLocked(active); err != nil {
			return err
		}
	}
	if err := j.man.Save(); err != nil {
		return err
	}
	j.sched.Synced()
	j.metrics.Counter("journal.syncs").Inc()
	return nil
}
