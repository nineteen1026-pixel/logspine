// Package retention decides which sealed segments a stream no longer needs
// to keep on disk.
//
// The package only computes a plan; it never touches the filesystem. That
// split lets the segment manager apply deletions inside whatever locking
// and fsync discipline it already uses, while the decision itself stays a
// pure function that is trivial to test against a manual clock.
package retention

import (
	"sort"
	"time"

	"github.com/nineteen1026-pixel/logspine/internal/clock"
	"github.com/nineteen1026-pixel/logspine/internal/errs"
)

// SegmentInfo is the subset of segment metadata retention needs to reason
// about. It deliberately mirrors on-disk facts (offsets, size, seal state)
// rather than anything derived, so callers can build it straight from a
// manifest entry.
type SegmentInfo struct {
	// BaseOffset is the first offset stored in the segment and doubles as
	// its identity: it is what the segment file is named after.
	BaseOffset uint64
	// EndOffset is one past the last offset the segment holds.
	EndOffset uint64
	// Bytes is the on-disk footprint used for size based eviction.
	Bytes int64
	// CreatedUnixNano is the clock reading captured when the segment was
	// rolled. Zero means "unknown", which Age treats as no age at all
	// rather than guessing an epoch that could look enormous.
	CreatedUnixNano int64
	// Sealed reports whether the segment is closed for writes. The
	// currently active segment is never sealed and must never be deleted.
	Sealed bool
}

// Age reports how long ago the segment was created, according to c. A
// segment with no recorded creation time is treated as brand new instead
// of infinitely old, since an unknown timestamp must never accelerate
// deletion.
func (s SegmentInfo) Age(c clock.Clock) time.Duration {
	if s.CreatedUnixNano == 0 {
		return 0
	}
	return c.Since(clock.FromUnixNano(s.CreatedUnixNano))
}

// Policy bounds how much a stream is allowed to retain. Every limit is a
// ceiling that, when zero, is treated as "unbounded" so that operators can
// disable one dimension without disabling the others.
type Policy struct {
	// MaxBytes caps the total size of segments eligible for deletion. Zero
	// disables the size based check.
	MaxBytes int64
	// MaxAge caps how long a sealed segment may live. Zero disables the
	// age based check.
	MaxAge time.Duration
	// MaxSegments caps the segment count. Zero disables the count based
	// check.
	MaxSegments int
	// MinSegments is a floor: retention never deletes past this many
	// segments, even if every other limit is exceeded. It exists so a
	// stream always keeps at least one segment to append to and recover
	// from.
	MinSegments int
}

// DefaultPolicy returns the retention shape a new stream starts with: a
// generous one gigabyte budget, a week of history, and a cap of 128
// segments so that directory listings and recovery scans stay cheap.
func DefaultPolicy() Policy {
	return Policy{
		MaxBytes:    1 << 30,
		MaxAge:      168 * time.Hour,
		MaxSegments: 128,
		MinSegments: 1,
	}
}

// Validate rejects policies that could either delete everything or that
// contradict themselves.
func (p Policy) Validate() error {
	const op = "retention.Policy.Validate"
	if p.MaxBytes < 0 || p.MaxAge < 0 || p.MaxSegments < 0 {
		return errs.New(errs.KindInvalid, op, "limits must not be negative")
	}
	if p.MinSegments < 1 {
		return errs.New(errs.KindInvalid, op, "at least one segment must always be retained")
	}
	if p.MaxSegments > 0 && p.MaxSegments < p.MinSegments {
		return errs.New(errs.KindInvalid, op, "max segments is smaller than min segments")
	}
	return nil
}

// Plan is the outcome of a retention pass: which segments should go, which
// must stay, and why. Reasons is keyed by BaseOffset because that is the
// stable identity a caller can log or match back to a file name.
type Plan struct {
	Delete         []SegmentInfo
	Keep           []SegmentInfo
	ReclaimedBytes int64
	Reasons        map[uint64]string
}

// Empty reports whether the plan deletes nothing, which lets callers skip
// the deletion pass entirely without inspecting slice lengths themselves.
func (p Plan) Empty() bool { return len(p.Delete) == 0 }

// Compute decides which of segs may be deleted under p, given safeOffset
// as the boundary below which data is still needed (typically the
// consumer checkpoint or replication high watermark).
//
// The pass runs in three stages:
//
//  1. Segments are copied and sorted by BaseOffset so the oldest data is
//     considered first, without mutating the caller's slice - the caller
//     may be holding it under a read lock shared with other goroutines.
//  2. Three conditions make a segment permanently ineligible no matter how
//     far over budget the stream is: it is still the active (unsealed)
//     segment, it holds data at or above safeOffset, or deleting it would
//     drop the surviving count below MinSegments. These are correctness
//     constraints, not tuning knobs, so they are checked before any of the
//     soft limits.
//  3. Starting from the oldest eligible segment, the pass deletes while
//     any soft limit is still exceeded: accumulated bytes over MaxBytes,
//     age over MaxAge, or count over MaxSegments. Because the walk is
//     oldest-first, each deletion can only make the remaining segments
//     younger, smaller in total, and fewer - so once a segment no longer
//     needs to go, none of the newer ones will either.
//
// An invalid policy returns a plan that keeps everything: retention must
// fail safe, never fail open into deleting data under a broken policy.
func Compute(p Policy, segs []SegmentInfo, safeOffset uint64, c clock.Clock) Plan {
	sorted := make([]SegmentInfo, len(segs))
	copy(sorted, segs)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].BaseOffset < sorted[j].BaseOffset })

	if err := p.Validate(); err != nil {
		return Plan{Keep: sorted, Reasons: map[uint64]string{}}
	}

	plan := Plan{Reasons: map[uint64]string{}}
	remainingCount := len(sorted)
	var remainingBytes int64
	for _, s := range sorted {
		remainingBytes += s.Bytes
	}
	for _, s := range sorted {
		if !s.Sealed || s.EndOffset > safeOffset || remainingCount-1 < p.MinSegments {
			plan.Keep = append(plan.Keep, s)
			continue
		}

		reason := ""
		switch {
		case p.MaxBytes > 0 && remainingBytes > p.MaxBytes:
			reason = "size"
		case p.MaxAge > 0 && s.Age(c) >= p.MaxAge:
			reason = "age"
		case p.MaxSegments > 0 && remainingCount > p.MaxSegments:
			reason = "count"
		}

		if reason == "" {
			plan.Keep = append(plan.Keep, s)
			continue
		}

		plan.Delete = append(plan.Delete, s)
		plan.Reasons[s.BaseOffset] = reason
		plan.ReclaimedBytes += s.Bytes
		remainingBytes -= s.Bytes
		remainingCount--
	}

	return plan
}
