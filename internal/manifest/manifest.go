// Package manifest tracks the segments that make up a stream: which base
// offsets exist, how big each is, and which one is still open for writes.
// It is the source of truth recovery consults before touching any segment.
package manifest

import (
	"bytes"
	"fmt"
	"path/filepath"
	"strings"
	"sync"

	"github.com/nineteen1026-pixel/logspine/internal/clock"
	"github.com/nineteen1026-pixel/logspine/internal/errs"
	"github.com/nineteen1026-pixel/logspine/internal/fsutil"
)

const header = "logspine-manifest v1"

// Entry describes one segment's place in the stream.
type Entry struct {
	BaseOffset      uint64
	EndOffset       uint64 // open upper bound: the segment holds [BaseOffset, EndOffset)
	Bytes           int64
	Records         int
	CreatedUnixNano int64
	Sealed          bool
}

// Contains reports whether offset falls within this entry's range.
func (e Entry) Contains(offset uint64) bool { return offset >= e.BaseOffset && offset < e.EndOffset }

// Manifest is the durable, ordered list of segments in a stream. It is safe
// for concurrent use: a writer rolling to a fresh segment and a reader
// resolving an offset routinely run at the same time.
type Manifest struct {
	mu      sync.RWMutex
	dir     string
	clock   clock.Clock
	entries []Entry
	version uint64
}

// New returns an empty Manifest rooted at dir. Use Load instead when dir may
// already hold one written by a previous run.
func New(dir string, c clock.Clock) *Manifest { return &Manifest{dir: dir, clock: c} }

// Load reads the manifest in dir. A missing file yields an empty Manifest
// instead of an error, since a brand new stream has not written one yet.
func Load(dir string, c clock.Clock) (*Manifest, error) {
	m := New(dir, c)
	data, err := fsutil.ReadFile(m.Path())
	if err != nil {
		if errs.IsNotFound(err) {
			return m, nil
		}
		return nil, err
	}
	entries, err := parseManifest(data)
	if err != nil {
		return nil, err
	}
	m.entries = entries
	return m, nil
}

// Dir returns the directory this manifest is rooted at.
func (m *Manifest) Dir() string { return m.dir }

// Path returns the file Save writes to and Load reads from.
func (m *Manifest) Path() string { return filepath.Join(m.dir, fsutil.ManifestName) }

// search returns the smallest index i for which ok(entries[i].BaseOffset)
// holds, given entries sorted by BaseOffset and ok monotonically false then
// true. indexOf and Find both reduce to this one binary search.
func search(entries []Entry, ok func(uint64) bool) int {
	lo, hi := 0, len(entries)
	for lo < hi {
		mid := (lo + hi) / 2
		if ok(entries[mid].BaseOffset) {
			hi = mid
		} else {
			lo = mid + 1
		}
	}
	return lo
}

// indexOf returns the slice index of baseOffset, or -1. Callers hold mu.
func (m *Manifest) indexOf(baseOffset uint64) int {
	i := search(m.entries, func(b uint64) bool { return b >= baseOffset })
	if i < len(m.entries) && m.entries[i].BaseOffset == baseOffset {
		return i
	}
	return -1
}

// Add appends e. Segments are created in increasing base offset order, so a
// BaseOffset that repeats or falls below the current maximum is
// KindConflict rather than a silent reorder of the list.
func (m *Manifest) Add(e Entry) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if n := len(m.entries); n > 0 && e.BaseOffset <= m.entries[n-1].BaseOffset {
		return errs.New(errs.KindConflict, "manifest.Add", "base offset must exceed the current maximum")
	}
	if e.CreatedUnixNano == 0 {
		e.CreatedUnixNano = clock.UnixNano(m.clock.Now())
	}
	m.entries, m.version = append(m.entries, e), m.version+1
	return nil
}

// Update replaces the entry sharing e's BaseOffset. An unknown BaseOffset is
// KindNotFound rather than silently inserted, since Update never creates.
func (m *Manifest) Update(e Entry) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	idx := m.indexOf(e.BaseOffset)
	if idx < 0 {
		return errs.New(errs.KindNotFound, "manifest.Update", "unknown base offset")
	}
	m.entries[idx], m.version = e, m.version+1
	return nil
}

// Remove deletes the entry for baseOffset, typically after compaction has
// merged or dropped that segment.
func (m *Manifest) Remove(baseOffset uint64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	idx := m.indexOf(baseOffset)
	if idx < 0 {
		return errs.New(errs.KindNotFound, "manifest.Remove", "unknown base offset")
	}
	m.entries = append(m.entries[:idx], m.entries[idx+1:]...)
	m.version++
	return nil
}

// Entries returns a copy of the segment list in ascending BaseOffset order.
func (m *Manifest) Entries() []Entry {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]Entry, len(m.entries))
	copy(out, m.entries)
	return out
}

// Len reports how many segments the manifest tracks.
func (m *Manifest) Len() int { m.mu.RLock(); defer m.mu.RUnlock(); return len(m.entries) }

// Find returns the entry whose range contains offset, if any.
func (m *Manifest) Find(offset uint64) (Entry, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	i := search(m.entries, func(b uint64) bool { return b > offset })
	if i == 0 {
		return Entry{}, false
	}
	if e := m.entries[i-1]; e.Contains(offset) {
		return e, true
	}
	return Entry{}, false
}

// Active returns the last entry if it is not sealed, i.e. the segment a
// writer should be appending to.
func (m *Manifest) Active() (Entry, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if len(m.entries) == 0 {
		return Entry{}, false
	}
	if last := m.entries[len(m.entries)-1]; !last.Sealed {
		return last, true
	}
	return Entry{}, false
}

// TotalBytes sums the Bytes of every tracked segment.
func (m *Manifest) TotalBytes() int64 {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var total int64
	for _, e := range m.entries {
		total += e.Bytes
	}
	return total
}

// Version reports how many mutations this manifest has accepted, so a
// caller can cheaply detect whether it needs to re-read Entries.
func (m *Manifest) Version() uint64 { m.mu.RLock(); defer m.mu.RUnlock(); return m.version }

// Save writes the manifest to disk atomically.
func (m *Manifest) Save() error {
	m.mu.RLock()
	data := formatManifest(m.entries)
	path := m.Path()
	m.mu.RUnlock()
	return fsutil.WriteFileAtomic(path, data)
}

// formatManifest renders entries as the on disk format: a fixed header
// line followed by one space separated line per entry.
func formatManifest(entries []Entry) []byte {
	var buf bytes.Buffer
	buf.WriteString(header)
	buf.WriteByte('\n')
	for _, e := range entries {
		sealed := 0
		if e.Sealed {
			sealed = 1
		}
		fmt.Fprintf(&buf, "%d %d %d %d %d %d\n",
			e.BaseOffset, e.EndOffset, e.Bytes, e.Records, e.CreatedUnixNano, sealed)
	}
	return buf.Bytes()
}

// parseManifest parses the format formatManifest writes. It is strict on
// purpose: a wrong field count, an unparsable number, or entries not in
// strictly increasing BaseOffset order all mean hand edited or damaged
// data, and recovery should stop rather than guess.
func parseManifest(data []byte) ([]Entry, error) {
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	if len(lines) == 0 || lines[0] != header {
		return nil, errs.New(errs.KindCorrupt, "manifest.parse", "missing or unexpected header")
	}
	var entries []Entry
	var prevBase uint64
	havePrev := false
	for _, line := range lines[1:] {
		if line == "" {
			continue
		}
		e, base, err := parseEntry(line)
		if err != nil {
			return nil, err
		}
		if havePrev && base <= prevBase {
			return nil, errs.New(errs.KindCorrupt, "manifest.parse", "entries out of order")
		}
		prevBase, havePrev = base, true
		entries = append(entries, e)
	}
	return entries, nil
}

// parseEntry decodes one manifest line, returning its BaseOffset too so
// parseManifest can check ordering without unpacking the struct again.
func parseEntry(line string) (Entry, uint64, error) {
	fields := strings.Fields(line)
	if len(fields) != 6 {
		return Entry{}, 0, errs.New(errs.KindCorrupt, "manifest.parse", "wrong field count")
	}
	var e Entry
	var sealed int
	n, err := fmt.Sscanf(strings.Join(fields, " "), "%d %d %d %d %d %d",
		&e.BaseOffset, &e.EndOffset, &e.Bytes, &e.Records, &e.CreatedUnixNano, &sealed)
	if err != nil || n != 6 {
		return Entry{}, 0, errs.Wrap(errs.KindCorrupt, "manifest.parse", err)
	}
	if sealed != 0 && sealed != 1 {
		return Entry{}, 0, errs.New(errs.KindCorrupt, "manifest.parse", "invalid sealed flag")
	}
	e.Sealed = sealed == 1
	return e, e.BaseOffset, nil
}
