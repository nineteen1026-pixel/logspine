// Package segset keeps the segments of one stream in base-offset order so
// that the journal can resolve an offset to a segment, and roll to a new
// active segment, without ever scanning the directory again.
//
// A stream's segments only ever change at the ends: the newest one is
// created when the active segment rolls, and the oldest ones are dropped by
// retention. An ordered slice with binary search fits that access pattern
// far better than a map, and it is what lets Oldest, Active and FindFloor
// all run in O(log n) instead of a linear scan.
package segset

import (
	"sort"
	"sync"

	"github.com/nineteen1026-pixel/logspine/internal/errs"
	"github.com/nineteen1026-pixel/logspine/internal/segment"
)

// Set is the ordered collection of segments that make up one stream. It is
// safe for concurrent use: a reader resolving an offset routinely runs
// while the journal is rolling to a fresh active segment.
type Set struct {
	mu   sync.RWMutex
	segs []*segment.Segment // ascending by BaseOffset
}

// New returns an empty Set.
func New() *Set {
	return &Set{}
}

// search returns the smallest index i for which segs[i].BaseOffset() >= base,
// which is either the insertion point for base or its exact location.
// Callers hold mu.
func search(segs []*segment.Segment, base uint64) int {
	return sort.Search(len(segs), func(i int) bool { return segs[i].BaseOffset() >= base })
}

// Add inserts seg, keeping the set sorted by BaseOffset. Two segments can
// never share a base offset - that would mean two files claim the same
// range of the stream - so a repeat is rejected instead of silently
// replacing the earlier segment.
func (s *Set) Add(seg *segment.Segment) error {
	if seg == nil {
		return errs.New(errs.KindInvalid, "segset.Add", "segment must not be nil")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := search(s.segs, seg.BaseOffset())
	if idx < len(s.segs) && s.segs[idx].BaseOffset() == seg.BaseOffset() {
		return errs.New(errs.KindConflict, "segset.Add", "base offset already present")
	}
	s.segs = append(s.segs, nil)
	copy(s.segs[idx+1:], s.segs[idx:])
	s.segs[idx] = seg
	return nil
}

// Remove takes the segment with the given base offset out of the set and
// returns it, so the caller can close and delete its file. It reports
// KindNotFound rather than doing nothing, since a caller asking to remove a
// segment that was never tracked usually indicates a bookkeeping bug.
func (s *Set) Remove(baseOffset uint64) (*segment.Segment, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := search(s.segs, baseOffset)
	if idx >= len(s.segs) || s.segs[idx].BaseOffset() != baseOffset {
		return nil, errs.New(errs.KindNotFound, "segset.Remove", "unknown base offset")
	}
	seg := s.segs[idx]
	s.segs = append(s.segs[:idx], s.segs[idx+1:]...)
	return seg, nil
}

// floorLocked returns the segment with the largest BaseOffset not exceeding
// offset. Callers hold mu (read or write).
func (s *Set) floorLocked(offset uint64) (*segment.Segment, bool) {
	idx := sort.Search(len(s.segs), func(i int) bool { return s.segs[i].BaseOffset() > offset })
	if idx == 0 {
		return nil, false
	}
	return s.segs[idx-1], true
}

// Find returns the segment whose range [BaseOffset, NextOffset) contains
// offset. Unlike FindFloor, it fails once offset runs past the end of the
// segment it would otherwise land on, which is what a reader needs: a gap
// past the last written record must not resolve to the last segment.
func (s *Set) Find(offset uint64) (*segment.Segment, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	seg, ok := s.floorLocked(offset)
	if !ok || offset >= seg.NextOffset() {
		return nil, false
	}
	return seg, true
}

// FindFloor returns the segment with the largest BaseOffset not exceeding
// offset, regardless of whether offset actually falls inside it. Callers
// that already know a segment's base offset - such as the journal
// resolving an offsetmap hit - use it as an exact lookup that costs the
// same O(log n) search as Find.
func (s *Set) FindFloor(offset uint64) (*segment.Segment, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.floorLocked(offset)
}

// Oldest returns the segment with the smallest base offset, i.e. the one
// retention would consider deleting first.
func (s *Set) Oldest() (*segment.Segment, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if len(s.segs) == 0 {
		return nil, false
	}
	return s.segs[0], true
}

// Active returns the segment with the largest base offset, i.e. the one a
// writer appends new records to.
func (s *Set) Active() (*segment.Segment, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if len(s.segs) == 0 {
		return nil, false
	}
	return s.segs[len(s.segs)-1], true
}

// All returns a copy of the tracked segments in ascending base offset
// order. It is a copy so that a caller iterating it does not need to hold
// any lock, and so it cannot observe a concurrent Add or Remove half done.
func (s *Set) All() []*segment.Segment {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]*segment.Segment, len(s.segs))
	copy(out, s.segs)
	return out
}

// BaseOffsets returns the base offset of every tracked segment, ascending.
func (s *Set) BaseOffsets() []uint64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]uint64, len(s.segs))
	for i, seg := range s.segs {
		out[i] = seg.BaseOffset()
	}
	return out
}

// Len reports how many segments are tracked.
func (s *Set) Len() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.segs)
}

// TotalBytes sums the on-disk footprint of every tracked segment.
func (s *Set) TotalBytes() int64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var total int64
	for _, seg := range s.segs {
		total += seg.Bytes()
	}
	return total
}

// CloseAll closes every tracked segment and empties the set. It keeps
// trying after a failure - a shutdown path must not leak file descriptors
// for the segments that come after the one that errored - and reports only
// the first error it saw, since that is almost always the actionable one.
func (s *Set) CloseAll() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var first error
	for _, seg := range s.segs {
		if err := seg.Close(); err != nil && first == nil {
			first = err
		}
	}
	s.segs = nil
	return first
}
