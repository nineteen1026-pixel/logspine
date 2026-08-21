// Package checkpoint records the offset up to which the engine considers
// its data stable and safe to expose to readers.
//
// A checkpoint is small and rewritten often, so it lives in its own file
// rather than inside a segment or the manifest: replaying it on startup
// tells the engine where readers may resume without having to rescan every
// segment for a high watermark that was already known before the crash.
package checkpoint

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/nineteen1026-pixel/logspine/internal/clock"
	"github.com/nineteen1026-pixel/logspine/internal/crc"
	"github.com/nineteen1026-pixel/logspine/internal/errs"
	"github.com/nineteen1026-pixel/logspine/internal/fsutil"
)

// magic identifies the file format and its version so that a future
// incompatible layout can be rejected instead of misread.
const magic = "logspine-checkpoint v1"

// State is the durable position tracked by a Store: the offset up to
// which records are stable, and the base offset of the segment that
// currently owns that boundary.
type State struct {
	StableOffset    uint64
	SegmentBase     uint64
	UpdatedUnixNano int64
}

// Empty reports whether s is the zero value, meaning no checkpoint has
// ever been recorded.
func (s State) Empty() bool {
	return s == State{}
}

// Store guards a State behind a mutex and persists it to a single file
// under dir through the atomic write helpers in fsutil, so that a crash
// between two Set calls never leaves a half written checkpoint behind.
type Store struct {
	mu    sync.Mutex
	dir   string
	clock clock.Clock
	state State
	dirty bool
}

// NewStore returns a Store rooted at dir with no recorded state. Callers
// that want to resume from whatever was last saved should use Load
// instead.
func NewStore(dir string, c clock.Clock) *Store {
	return &Store{dir: dir, clock: c}
}

// Load reads the checkpoint file from dir. A missing file is not treated
// as an error: it just means the engine has never checkpointed, so Load
// returns a Store at the zero State. A present but damaged file reports
// KindCorrupt rather than silently resuming from a wrong position.
func Load(dir string, c clock.Clock) (*Store, error) {
	s := NewStore(dir, c)
	data, err := fsutil.ReadFile(s.Path())
	if errs.IsNotFound(err) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	state, err := decode(data)
	if err != nil {
		return nil, err
	}
	s.state = state
	return s, nil
}

// Dir returns the directory the Store persists into.
func (s *Store) Dir() string { return s.dir }

// Path returns the checkpoint file path inside Dir.
func (s *Store) Path() string { return filepath.Join(s.dir, fsutil.CheckpointName) }

// State returns a copy of the currently held position.
func (s *Store) State() State {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state
}

// Set records a new stable offset and the base offset of the segment that
// currently owns it. A segmentBase past stableOffset cannot describe a
// real segment layout and is rejected as KindInvalid. Moving either value
// backwards is rejected as KindConflict, since a regressing checkpoint
// would expose readers to data that had already been declared stable and
// then withdrawn.
func (s *Store) Set(stableOffset, segmentBase uint64) error {
	if segmentBase > stableOffset {
		return errs.New(errs.KindInvalid, "checkpoint.Set", "segment base past stable offset")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if stableOffset < s.state.StableOffset || segmentBase < s.state.SegmentBase {
		return errs.New(errs.KindConflict, "checkpoint.Set", "checkpoint position moved backwards")
	}
	s.state.StableOffset = stableOffset
	s.state.SegmentBase = segmentBase
	s.state.UpdatedUnixNano = clock.UnixNano(s.clock.Now())
	s.dirty = true
	return nil
}

// Dirty reports whether the held State has changes not yet written to
// disk.
func (s *Store) Dirty() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.dirty
}

// Save writes the current State to disk atomically. It is a no-op when
// nothing has changed since the last successful Save, so a caller can
// invoke it on a fixed schedule without paying for a redundant fsync.
func (s *Store) Save() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.dirty {
		return nil
	}
	s.dirty = false
	if err := fsutil.WriteFileAtomic(s.Path(), encode(s.state)); err != nil {
		return err
	}
	return nil
}

// Reset clears the held State back to zero and marks the Store dirty so
// that a subsequent Save persists the cleared position.
func (s *Store) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state = State{}
	s.dirty = true
}

// encode renders state as the single line checkpoint format:
// "logspine-checkpoint v1 <stable> <segbase> <updated> <crc>".
func encode(state State) []byte {
	body := fmt.Sprintf("%s %d %d %d", magic, state.StableOffset, state.SegmentBase, state.UpdatedUnixNano)
	sum := crc.Compute([]byte(body))
	return []byte(fmt.Sprintf("%s %d\n", body, sum))
}

// decode parses and verifies the single line checkpoint format, returning
// KindCorrupt for anything that does not match it exactly.
func decode(data []byte) (State, error) {
	fields := strings.Fields(string(data))
	if len(fields) != 6 || fields[0]+" "+fields[1] != magic {
		return State{}, errs.New(errs.KindCorrupt, "checkpoint.decode", "unrecognised checkpoint format")
	}
	stable, errStable := strconv.ParseUint(fields[2], 10, 64)
	segbase, errSegbase := strconv.ParseUint(fields[3], 10, 64)
	updated, errUpdated := strconv.ParseInt(fields[4], 10, 64)
	sum, errSum := strconv.ParseUint(fields[5], 10, 32)
	if errStable != nil || errSegbase != nil || errUpdated != nil || errSum != nil {
		return State{}, errs.New(errs.KindCorrupt, "checkpoint.decode", "malformed checkpoint fields")
	}
	body := fmt.Sprintf("%s %d %d %d", magic, stable, segbase, updated)
	if err := crc.Verify(uint32(sum), []byte(body)); err != nil {
		return State{}, err
	}
	return State{StableOffset: stable, SegmentBase: segbase, UpdatedUnixNano: updated}, nil
}
