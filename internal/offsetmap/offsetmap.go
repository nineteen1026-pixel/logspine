// Package offsetmap caches the on-disk location of recently touched
// offsets so that readers do not have to rescan a segment index on every
// fetch.
//
// The cache is deliberately small and bounded: it is a speedup for hot
// offsets, not a replacement for the index, so a miss must always fall
// back to the authoritative on-disk lookup.
package offsetmap

import (
	"sort"
	"sync"
)

// DefaultCapacity bounds the cache when New is given a non-positive size.
const DefaultCapacity = 1024

// Location pins an offset to the segment and byte position that hold its
// encoded frame.
type Location struct {
	SegmentBase uint64
	Position    int64
}

// Map is a bounded, offset ordered cache from offset to Location. It is
// safe for concurrent use.
type Map struct {
	mu       sync.Mutex
	capacity int
	entries  map[uint64]Location
	order    []uint64 // ascending offsets, kept in step with entries
	hits     uint64
	misses   uint64
}

// New returns a Map that holds at most capacity entries. A non-positive
// capacity falls back to DefaultCapacity rather than producing a cache
// that can never retain anything.
func New(capacity int) *Map {
	if capacity <= 0 {
		capacity = DefaultCapacity
	}
	return &Map{capacity: capacity, entries: make(map[uint64]Location)}
}

// Capacity returns the maximum number of entries the Map retains.
func (m *Map) Capacity() int { return m.capacity }

// Put records loc for offset, evicting the smallest cached offset once the
// Map is full. Eviction targets the minimum offset because, in a
// sequential or tailing workload, the oldest cached data is the least
// likely to be read again.
func (m *Map) Put(offset uint64, loc Location) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.entries[offset]; ok {
		m.entries[offset] = loc
		return
	}
	idx := sort.Search(len(m.order), func(i int) bool { return m.order[i] >= offset })
	m.order = append(m.order, 0)
	copy(m.order[idx+1:], m.order[idx:])
	m.order[idx] = offset
	m.entries[offset] = loc
	if len(m.entries) > m.capacity {
		oldest := m.order[0]
		m.order = m.order[1:]
		delete(m.entries, oldest)
	}
}

// Get returns the Location cached for offset, recording the lookup as a
// hit or a miss for the counters exposed by Hits and Misses.
func (m *Map) Get(offset uint64) (Location, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	loc, ok := m.entries[offset]
	if ok {
		m.hits++
	} else {
		m.misses++
	}
	return loc, ok
}

// Nearest returns the largest cached offset that does not exceed offset,
// along with its Location, so that a reader who misses an exact lookup
// can still start its scan close to the target rather than at the start
// of the segment. It deliberately tolerates an inexact match instead of
// failing one, so it does not affect Hits or Misses.
func (m *Map) Nearest(offset uint64) (uint64, Location, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	idx := sort.Search(len(m.order), func(i int) bool { return m.order[i] > offset })
	if idx == 0 {
		return 0, Location{}, false
	}
	found := m.order[idx-1]
	return found, m.entries[found], true
}

// Len returns the number of entries currently cached.
func (m *Map) Len() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.entries)
}

// DropSegment removes every cached entry that belongs to segmentBase. It
// returns the number of entries removed, so a caller compacting or
// truncating that segment can tell whether the cache actually held
// anything for it.
func (m *Map) DropSegment(segmentBase uint64) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	kept := m.order[:0:0]
	removed := 0
	for _, off := range m.order {
		if m.entries[off].SegmentBase == segmentBase {
			delete(m.entries, off)
			removed++
			continue
		}
		kept = append(kept, off)
	}
	m.order = kept
	return removed
}

// Clear empties the Map. The hit and miss counters are left untouched
// since they track lifetime cache effectiveness independent of any one
// segment's contents.
func (m *Map) Clear() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.entries = make(map[uint64]Location)
	m.order = nil
}

// Hits returns the number of Get calls that found a cached Location.
func (m *Map) Hits() uint64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.hits
}

// Misses returns the number of Get calls that found nothing cached.
func (m *Map) Misses() uint64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.misses
}
