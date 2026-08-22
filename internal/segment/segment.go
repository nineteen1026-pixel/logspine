// Package segment implements a single append-only segment file paired with
// the sparse index that makes random reads on it cheap. A segment owns a
// contiguous, gap free range of offsets starting at its base offset; rolling
// from one segment to the next is a concern of the caller (internal/journal).
package segment

import (
	"os"
	"path/filepath"
	"sync"

	"github.com/nineteen1026-pixel/logspine/internal/errs"
	"github.com/nineteen1026-pixel/logspine/internal/fsutil"
	"github.com/nineteen1026-pixel/logspine/internal/record"
	"github.com/nineteen1026-pixel/logspine/internal/segindex"
)

// Segment is one append-only file plus its sparse index. Append, Sync,
// Truncate and Close mutate state and must be serialized by the caller,
// exactly as a single writer owns a WAL segment. Read and ReadFrom only
// read and may run concurrently with a serialized Append, because file
// access goes through os.File.ReadAt rather than a shared cursor.
type Segment struct {
	mu         sync.RWMutex
	baseOffset uint64
	path       string
	interval   int64
	file       *os.File
	index      *segindex.Index
	count      int
	bytes      int64
	closed     bool
}

// Create makes a brand new segment file for baseOffset in dir, creating dir
// first. Two segments can never share a base offset, so an existing file at
// that path fails with KindConflict instead of being overwritten.
func Create(dir string, baseOffset uint64, indexInterval int64) (*Segment, error) {
	if err := fsutil.EnsureDir(dir); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, fsutil.SegmentName(baseOffset))
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, fsutil.FilePerm)
	if err != nil {
		if os.IsExist(err) {
			return nil, errs.Wrap(errs.KindConflict, "segment.Create", err)
		}
		return nil, errs.Wrap(errs.KindInvalid, "segment.Create", err)
	}
	return &Segment{
		baseOffset: baseOffset, path: path, interval: indexInterval,
		file: f, index: segindex.New(indexInterval),
	}, nil
}

// Open reopens an existing segment file and rebuilds its index and record
// count by scanning it from the start. A torn trailing frame is left on
// disk rather than truncated away; it only surfaces later through Scan, so
// recovery decides deliberately instead of Open discarding bytes on its own.
func Open(dir string, baseOffset uint64, indexInterval int64) (*Segment, error) {
	path := filepath.Join(dir, fsutil.SegmentName(baseOffset))
	data, err := fsutil.ReadFile(path)
	if err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_RDWR, fsutil.FilePerm)
	if err != nil {
		return nil, errs.Wrap(errs.KindInvalid, "segment.Open", err)
	}
	ix := segindex.New(indexInterval)
	res, err := scanFrames(data, baseOffset, func(r record.Record, position int64) error {
		ix.Add(r.Offset, position)
		return nil
	})
	if err != nil {
		f.Close()
		return nil, err
	}
	return &Segment{
		baseOffset: baseOffset, path: path, interval: indexInterval,
		file: f, index: ix, count: res.Records, bytes: res.Bytes,
	}, nil
}

// BaseOffset returns the offset of the first record this segment holds.
func (s *Segment) BaseOffset() uint64 { return s.baseOffset }

// NextOffset returns the offset the next Append must carry.
func (s *Segment) NextOffset() uint64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.baseOffset + uint64(s.count)
}

// Count returns the number of records currently held.
func (s *Segment) Count() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.count
}

// Bytes returns the number of bytes occupied by complete, valid frames.
func (s *Segment) Bytes() int64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.bytes
}

// Path returns the file path backing this segment.
func (s *Segment) Path() string { return s.path }

// Index returns the sparse index built for this segment.
func (s *Segment) Index() *segindex.Index {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.index
}

// IndexDensity reports actual and expected checkpoints in [fromOffset, toOffset).
// The upper bound is exclusive: a checkpoint sitting exactly on toOffset belongs
// to the next range, so a span that is a whole multiple of the interval yields
// span/interval + 1 checkpoints only when the trailing boundary is interior.
func (s *Segment) IndexDensity(fromOffset, toOffset uint64) (count, expected int) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	count = s.index.CountBetween(fromOffset, toOffset)
	if toOffset <= fromOffset || s.interval <= 0 {
		return count, 0
	}
	span := toOffset - fromOffset
	expected = int(span/uint64(s.interval)) + 1
	if span%uint64(s.interval) == 0 {
		expected--
	}
	return count, expected
}

// Append writes r to the end of the segment and returns the byte position
// its frame starts at. r.Offset must equal NextOffset, since a segment can
// never hold a gap or a repeat; a caller out of sync gets KindInvalid
// instead of a silently misordered file.
func (s *Segment) Append(r record.Record) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return 0, errs.New(errs.KindClosed, "segment.Append", "segment is closed")
	}
	if want := s.baseOffset + uint64(s.count); r.Offset != want {
		return 0, errs.New(errs.KindInvalid, "segment.Append", "offset is out of sequence")
	}
	frame, err := record.Encode(nil, r)
	if err != nil {
		return 0, err
	}
	position := s.bytes
	if _, err := s.file.WriteAt(frame, position); err != nil {
		return 0, errs.Wrap(errs.KindInvalid, "segment.Append", err)
	}
	s.index.Add(r.Offset, position)
	s.count++
	s.bytes += int64(len(frame))
	return position, nil
}

// Sync flushes the segment file to stable storage.
func (s *Segment) Sync() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return errs.New(errs.KindClosed, "segment.Sync", "segment is closed")
	}
	if err := s.file.Sync(); err != nil {
		return errs.Wrap(errs.KindInvalid, "segment.Sync", err)
	}
	return nil
}

// Close closes the underlying file. It is idempotent, so shutdown code and
// error handling can both call it without checking who closed it first.
func (s *Segment) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	if err := s.file.Close(); err != nil {
		return errs.Wrap(errs.KindInvalid, "segment.Close", err)
	}
	return nil
}
