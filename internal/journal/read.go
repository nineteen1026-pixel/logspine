package journal

import (
	"github.com/nineteen1026-pixel/logspine/internal/errs"
	"github.com/nineteen1026-pixel/logspine/internal/fsutil"
	"github.com/nineteen1026-pixel/logspine/internal/record"
	"github.com/nineteen1026-pixel/logspine/internal/retention"
	"github.com/nineteen1026-pixel/logspine/internal/segment"
)

// segmentForLocked resolves the segment holding offset. It tries the
// offsetmap first: a hit names the segment's base offset directly, turning
// what would otherwise be a second binary search over segset into a single
// exact lookup. A miss, or a hit that no longer matches a tracked segment
// because of a concurrent DeleteSegments, falls back to segset's own
// search, which is always correct on its own. Callers hold mu.
func (j *Journal) segmentForLocked(offset uint64) (*segment.Segment, bool) {
	if loc, ok := j.offsets.Get(offset); ok {
		if seg, ok := j.segs.FindFloor(loc.SegmentBase); ok && seg.BaseOffset() == loc.SegmentBase {
			return seg, true
		}
	}
	return j.segs.Find(offset)
}

// Read returns the record stored at offset. An offset that was never
// written, or that has since been dropped by DeleteSegments, is
// KindNotFound rather than any lower level decode error, since from the
// caller's perspective both look the same: there is nothing there to read.
func (j *Journal) Read(offset uint64) (record.Record, error) {
	j.mu.RLock()
	defer j.mu.RUnlock()
	if offset < j.startOffsetLocked() || offset >= j.nextOffset {
		return record.Record{}, errs.New(errs.KindNotFound, "journal.Read", "offset out of range")
	}
	seg, ok := j.segmentForLocked(offset)
	if !ok {
		return record.Record{}, errs.New(errs.KindNotFound, "journal.Read", "offset out of range")
	}
	r, err := seg.Read(offset)
	if err != nil {
		return record.Record{}, err
	}
	j.metrics.Counter("journal.reads").Inc()
	return r, nil
}

// ReadFrom decodes up to maxRecords records starting at offset, stitching
// segments together as the read crosses a roll boundary. A non-positive
// maxRecords means no limit. Reaching NextOffset simply ends the read
// instead of erroring, since a tailing reader asking for more than exists
// yet is the normal case, not a mistake; offset equal to NextOffset returns
// an empty slice for the same reason.
func (j *Journal) ReadFrom(offset uint64, maxRecords int) ([]record.Record, error) {
	j.mu.RLock()
	defer j.mu.RUnlock()
	if offset < j.startOffsetLocked() || offset > j.nextOffset {
		return nil, errs.New(errs.KindNotFound, "journal.ReadFrom", "offset out of range")
	}
	if offset == j.nextOffset {
		return nil, nil
	}

	var out []record.Record
	cur := offset
	for cur < j.nextOffset {
		if maxRecords > 0 && len(out) >= maxRecords {
			break
		}
		seg, ok := j.segmentForLocked(cur)
		if !ok {
			break
		}
		limit := 0
		if maxRecords > 0 {
			limit = maxRecords - len(out)
		}
		rs, err := seg.ReadFrom(cur, limit)
		if err != nil {
			return out, err
		}
		if len(rs) == 0 {
			break
		}
		out = append(out, rs...)
		cur = rs[len(rs)-1].Offset + 1
	}
	if len(out) > 0 {
		j.metrics.Counter("journal.reads").Inc()
	}
	return out, nil
}

// Segments reports every segment this journal currently tracks, in the
// shape retention.Compute expects. It is a snapshot: retention plans
// against it and then calls DeleteSegments, rather than holding any lock
// across its own decision making.
func (j *Journal) Segments() []retention.SegmentInfo {
	j.mu.RLock()
	defer j.mu.RUnlock()
	entries := j.man.Entries()
	out := make([]retention.SegmentInfo, len(entries))
	for i, e := range entries {
		out[i] = retention.SegmentInfo{
			BaseOffset:      e.BaseOffset,
			EndOffset:       e.EndOffset - 1,
			Bytes:           e.Bytes,
			CreatedUnixNano: e.CreatedUnixNano,
			Sealed:          e.Sealed,
		}
	}
	return out
}

// DeleteSegments removes the segments named by baseOffsets: their files,
// their manifest entries and any offsetmap cache pinned to them. It refuses
// the whole request if any named segment is the active one - a writer
// always needs somewhere to append next - rather than deleting the safe
// subset and silently ignoring the rest. Base offsets that are not
// currently tracked are skipped rather than treated as an error, since a
// retention pass racing a previous one asking for the same segment twice is
// not a bug. It reports how many segments were actually deleted.
func (j *Journal) DeleteSegments(baseOffsets []uint64) (int, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.closed {
		return 0, errs.New(errs.KindClosed, "journal.DeleteSegments", "journal is closed")
	}

	active, hasActive := j.segs.Active()
	if hasActive {
		for _, b := range baseOffsets {
			if b == active.BaseOffset() {
				return 0, errs.New(errs.KindInvalid, "journal.DeleteSegments", "refusing to delete the active segment")
			}
		}
	}

	deleted := 0
	for _, b := range baseOffsets {
		seg, err := j.segs.Remove(b)
		if err != nil {
			continue
		}
		path := seg.Path()
		if err := seg.Close(); err != nil {
			return deleted, err
		}
		if err := fsutil.RemoveIfExists(path); err != nil {
			return deleted, err
		}
		if err := j.man.Remove(b); err != nil && errs.KindOf(err) != errs.KindNotFound {
			return deleted, err
		}
		j.offsets.DropSegment(b)
		deleted++
	}

	if deleted > 0 {
		if err := j.man.Save(); err != nil {
			return deleted, err
		}
		j.metrics.Gauge("journal.segments").Set(int64(j.segs.Len()))
	}
	return deleted, nil
}
