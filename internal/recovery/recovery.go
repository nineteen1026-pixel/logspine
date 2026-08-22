// Package recovery rebuilds a stream's manifest from what is actually on
// disk. It runs once at startup, before a journal accepts its first append,
// so that a crash mid write never leaves the manifest and the segment files
// disagreeing about how much data really exists.
package recovery

import (
	"github.com/nineteen1026-pixel/logspine/internal/clock"
	"github.com/nineteen1026-pixel/logspine/internal/errs"
	"github.com/nineteen1026-pixel/logspine/internal/fsutil"
	"github.com/nineteen1026-pixel/logspine/internal/manifest"
	"github.com/nineteen1026-pixel/logspine/internal/segment"
)

// Options configures a recovery pass.
type Options struct {
	// Dir is the stream directory holding segment files and the manifest.
	Dir string
	// IndexInterval is passed through to every segment.Open, matching
	// whatever interval the journal that will resume writing uses.
	IndexInterval int64
	// Clock supplies CreatedUnixNano for manifest entries rebuilt from
	// segments that predate this run. Nil uses clock.NewSystem.
	Clock clock.Clock
	// TruncateTorn, when true, cuts a torn trailing frame off the last
	// segment's file. When false, Run only reports the torn tail through
	// Report.Torn and leaves every byte on disk untouched, which lets an
	// operator inspect a suspicious directory before committing to a
	// destructive fix.
	TruncateTorn bool
}

// Validate rejects an Options that Run cannot act on safely.
func (o Options) Validate() error {
	const op = "recovery.Options.Validate"
	if o.Dir == "" {
		return errs.New(errs.KindInvalid, op, "dir must not be empty")
	}
	if o.IndexInterval <= 0 {
		return errs.New(errs.KindInvalid, op, "index interval must be positive")
	}
	return nil
}

// Repair records one corrective action Run took on a segment file.
type Repair struct {
	// BaseOffset identifies the segment that was repaired.
	BaseOffset uint64
	// TruncatedBytes is how many trailing bytes were cut from the file.
	TruncatedBytes int64
	// DroppedRecords is how many complete records were discarded along
	// with the torn tail. A torn tail is by definition an incomplete
	// frame, so this is ordinarily zero; the field exists so a caller
	// never has to guess whether a repair cost it real data.
	DroppedRecords int
}

// Report summarizes one recovery pass.
type Report struct {
	// Dir is the directory that was scanned.
	Dir string
	// Segments is the number of segment files found.
	Segments int
	// Records is the total number of complete, valid records across all
	// segments after any repair.
	Records int
	// Bytes is the total size of valid frame data across all segments.
	Bytes int64
	// NextOffset is the offset the stream's writer must resume at.
	NextOffset uint64
	// Repairs lists every corrective action Run applied.
	Repairs []Repair
	// RebuiltManifest reports whether Run wrote a fresh manifest.
	RebuiltManifest bool
	// Torn reports whether the last segment ended mid frame, regardless
	// of whether TruncateTorn asked Run to fix it.
	Torn bool
}

// Healthy reports whether the stream needed no corrective action at all.
func (r Report) Healthy() bool { return len(r.Repairs) == 0 && !r.Torn }

// Discover returns the base offsets of every segment file in dir, in
// ascending order. A missing directory is a brand new stream, not an
// error, so it yields a nil slice.
func Discover(dir string) ([]uint64, error) {
	names, err := fsutil.ListSuffix(dir, fsutil.SegmentSuffix)
	if err != nil {
		return nil, err
	}
	if len(names) == 0 {
		return nil, nil
	}
	offsets := make([]uint64, len(names))
	for i, name := range names {
		offset, err := fsutil.ParseOffsetName(name)
		if err != nil {
			return nil, err
		}
		offsets[i] = offset
	}
	return offsets, nil
}

// Run scans every segment in opts.Dir and rebuilds the manifest to match
// what is actually on disk, since the manifest a previous run last saved
// may predate the last few appends or a crash mid write.
//
// Only the final segment may end in a torn frame: every earlier segment
// was, by construction, sealed before the next one was created, so a torn
// tail found there means the file itself is damaged rather than merely
// unfinished, and Run reports that as KindCorrupt instead of guessing
// which bytes to keep. A checksum failure or an out of sequence offset
// anywhere is corruption for the same reason: those are not the shape an
// interrupted write leaves behind, so Run returns the error unchanged
// rather than truncating data it was never asked to discard.
func Run(opts Options) (Report, error) {
	if err := opts.Validate(); err != nil {
		return Report{}, err
	}
	c := opts.Clock
	if c == nil {
		c = clock.NewSystem()
	}

	offsets, err := Discover(opts.Dir)
	if err != nil {
		return Report{}, err
	}
	report := Report{Dir: opts.Dir}
	if len(offsets) == 0 {
		return report, nil
	}

	results := make([]segment.ScanResult, len(offsets))
	segs := make([]*segment.Segment, 0, len(offsets))
	defer func() {
		for _, s := range segs {
			s.Close()
		}
	}()

	for i, base := range offsets {
		seg, err := segment.Open(opts.Dir, base, opts.IndexInterval)
		if err != nil {
			return Report{}, errs.Wrapf(errs.KindCorrupt, "recovery.Run", err,
				"opening segment %q", fsutil.SegmentName(base))
		}
		segs = append(segs, seg)

		res, err := seg.Scan()
		if err != nil {
			return Report{}, errs.Wrapf(errs.KindCorrupt, "recovery.Run", err,
				"scanning segment %q", fsutil.SegmentName(base))
		}
		results[i] = res

		if res.Torn {
			if i != len(offsets)-1 {
				return Report{}, errs.New(errs.KindCorrupt, "recovery.Run",
					"a torn tail appears in a segment that is not the last one")
			}
			report.Torn = true
			if opts.TruncateTorn {
				size, err := fsutil.FileSize(seg.Path())
				if err != nil {
					return Report{}, err
				}
				if err := seg.Truncate(res.Bytes); err != nil {
					return Report{}, err
				}
				report.Repairs = append(report.Repairs, Repair{
					BaseOffset:     base,
					TruncatedBytes: size - res.Bytes,
				})
			}
		}

		report.Segments++
		report.Records += res.Records
		report.Bytes += res.Bytes
		report.NextOffset = res.NextOffset
	}

	man := manifest.New(opts.Dir, c)
	for i, base := range offsets {
		res := results[i]
		if err := man.Add(manifest.Entry{
			BaseOffset: base,
			EndOffset:  res.NextOffset,
			Bytes:      res.Bytes,
			Records:    res.Records,
			Sealed:     i != len(offsets)-1,
		}); err != nil {
			return Report{}, err
		}
	}
	if err := man.Save(); err != nil {
		return Report{}, err
	}
	report.RebuiltManifest = true
	return report, nil
}
