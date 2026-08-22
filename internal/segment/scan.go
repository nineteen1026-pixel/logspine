package segment

import (
	"github.com/nineteen1026-pixel/logspine/internal/errs"
	"github.com/nineteen1026-pixel/logspine/internal/fsutil"
	"github.com/nineteen1026-pixel/logspine/internal/record"
	"github.com/nineteen1026-pixel/logspine/internal/segindex"
)

// ScanResult summarizes what a scan found in a segment's frame stream.
type ScanResult struct {
	Records    int    // number of complete, in-sequence frames found
	Bytes      int64  // bytes those frames occupy; never includes a torn tail
	NextOffset uint64 // offset the next appended record must carry
	Torn       bool   // true when data ended mid frame, e.g. after a crash
}

// scanFrames walks data as record frames starting at baseOffset, invoking
// visit with each complete frame and its byte position; Open and Truncate
// share it so a rebuilt index matches the one built while writing. A
// KindExhausted decode is a torn tail (reported via Torn, not an error); any
// other failure, including an out of sequence Offset, is real corruption.
func scanFrames(data []byte, baseOffset uint64, visit func(r record.Record, position int64) error) (ScanResult, error) {
	res := ScanResult{NextOffset: baseOffset}
	pos := 0
	for pos < len(data) {
		r, n, err := record.Decode(data[pos:])
		if err != nil {
			if errs.KindOf(err) == errs.KindExhausted {
				res.Torn = true
				return res, nil
			}
			return res, err
		}
		want := baseOffset + uint64(res.Records)
		if r.Offset != want {
			return res, errs.New(errs.KindCorrupt, "segment.Scan", "frame offset out of sequence")
		}
		if visit != nil {
			if err := visit(r, int64(pos)); err != nil {
				return res, err
			}
		}
		res.Records++
		res.Bytes += int64(n)
		res.NextOffset = want + 1
		pos += n
	}
	return res, nil
}

// Scan reports how many complete, correctly sequenced frames data holds
// starting at baseOffset; see scanFrames for the torn-tail rules.
func Scan(data []byte, baseOffset uint64) (ScanResult, error) {
	return scanFrames(data, baseOffset, nil)
}

// Scan reads the whole segment file and reports what it contains, typically
// so a caller can compute where Truncate should cut back to.
func (s *Segment) Scan() (ScanResult, error) {
	s.mu.RLock()
	path := s.path
	base := s.baseOffset
	s.mu.RUnlock()

	data, err := fsutil.ReadFile(path)
	if err != nil {
		return ScanResult{}, err
	}
	return Scan(data, base)
}

// readRange locates where to start scanning for offset and reads to the
// end of written data, all under one lock so readers see a consistent view.
func (s *Segment) readRange(offset uint64) (buf []byte, startOffset, base, next uint64, err error) {
	s.mu.RLock()
	base = s.baseOffset
	next = base + uint64(s.count)
	total := s.bytes
	closed := s.closed
	startOffset = base
	var start int64
	if e, ok := s.index.Lookup(offset); ok {
		start, startOffset = e.Position, e.Offset
	}
	f := s.file
	s.mu.RUnlock()

	if closed {
		return nil, 0, base, next, errs.New(errs.KindClosed, "segment.read", "segment is closed")
	}
	buf = make([]byte, total-start)
	if _, err := f.ReadAt(buf, start); err != nil {
		return nil, 0, base, next, errs.Wrap(errs.KindInvalid, "segment.read", err)
	}
	return buf, startOffset, base, next, nil
}

// Read returns the record at offset, cloned so callers cannot alias it.
func (s *Segment) Read(offset uint64) (record.Record, error) {
	buf, startOffset, base, next, err := s.readRange(offset)
	if err != nil {
		return record.Record{}, err
	}
	if offset < base || offset >= next {
		return record.Record{}, errs.New(errs.KindNotFound, "segment.Read", "offset out of range")
	}
	pos := 0
	for cur := startOffset; ; cur++ {
		r, n, err := record.Decode(buf[pos:])
		if err != nil {
			return record.Record{}, errs.Wrap(errs.KindCorrupt, "segment.Read", err)
		}
		if cur == offset {
			return r.Clone(), nil
		}
		pos += n
	}
}

// ReadFrom decodes up to maxRecords records from offset; a non-positive
// maxRecords means no limit, and reaching the end just stops the read.
// The returned slice is freshly allocated per call, so a caller may hold it
// across later reads without it being overwritten. ReadFrom holds no write
// lock, so it runs concurrently with other readers and a serialized Append.
func (s *Segment) ReadFrom(offset uint64, maxRecords int) ([]record.Record, error) {
	buf, startOffset, base, next, err := s.readRange(offset)
	if err != nil {
		return nil, err
	}
	if offset < base || offset > next {
		return nil, errs.New(errs.KindNotFound, "segment.ReadFrom", "offset out of range")
	}
	// next-base equals count (an int), so int(next-offset) cannot overflow;
	// maxRecords tightens the bound when set.
	cap := int(next - offset)
	if maxRecords > 0 && maxRecords < cap {
		cap = maxRecords
	}
	out := make([]record.Record, 0, cap)
	pos := 0
	for cur := startOffset; cur < next; cur++ {
		r, n, err := record.Decode(buf[pos:])
		if err != nil {
			return out, errs.Wrap(errs.KindCorrupt, "segment.ReadFrom", err)
		}
		pos += n
		if cur < offset {
			continue
		}
		out = append(out, r.Clone())
		if maxRecords > 0 && len(out) >= maxRecords {
			break
		}
	}
	return out, nil
}

// Truncate discards position and everything after it, then rescans the
// remainder to fix Count and Index (dropping any torn frame retained too).
func (s *Segment) Truncate(position int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return errs.New(errs.KindClosed, "segment.Truncate", "segment is closed")
	}
	if position < 0 || position > s.bytes {
		return errs.New(errs.KindInvalid, "segment.Truncate", "position out of range")
	}
	data := make([]byte, position)
	if position > 0 {
		if _, err := s.file.ReadAt(data, 0); err != nil {
			return errs.Wrap(errs.KindInvalid, "segment.Truncate", err)
		}
	}
	ix := segindex.New(s.interval)
	res, err := scanFrames(data, s.baseOffset, func(r record.Record, pos int64) error {
		ix.Add(r.Offset, pos)
		return nil
	})
	if err != nil {
		return err
	}
	if err := s.file.Truncate(res.Bytes); err != nil {
		return errs.Wrap(errs.KindInvalid, "segment.Truncate", err)
	}
	s.index, s.count, s.bytes = ix, res.Records, res.Bytes
	return nil
}
