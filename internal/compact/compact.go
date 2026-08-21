// Package compact implements key based log compaction: given every record
// a stream has ever appended, decide which ones a reader still needs to
// see the same final state.
//
// The package is a pure function over a record slice. It has no notion of
// segments or files, so the caller decides how to turn the surviving
// records back into storage - typically by writing a fresh segment and
// retiring the old ones once the new one is durable.
package compact

import (
	"sort"
	"time"

	"github.com/nineteen1026-pixel/logspine/internal/clock"
	"github.com/nineteen1026-pixel/logspine/internal/errs"
	"github.com/nineteen1026-pixel/logspine/internal/record"
)

// Options tunes a compaction pass.
type Options struct {
	// TombstoneHorizon is how long a tombstone must live before it can be
	// dropped entirely. Keeping it around for a while after the key it
	// deletes has vanished protects consumers that read from an older
	// checkpoint and would otherwise resurrect the key from a still
	// present, older data record they have not seen yet.
	TombstoneHorizon time.Duration
	// KeepMarkers controls whether KindMarker records survive compaction.
	// Markers carry engine metadata rather than key/value data, so most
	// callers want them dropped; a caller replaying markers for recovery
	// bookkeeping sets this to true instead.
	KeepMarkers bool
}

// DefaultOptions returns the compaction shape most streams want: a day of
// tombstone grace and markers stripped out.
func DefaultOptions() Options {
	return Options{TombstoneHorizon: 24 * time.Hour, KeepMarkers: false}
}

// Validate rejects option values that cannot be interpreted as a duration.
func (o Options) Validate() error {
	if o.TombstoneHorizon < 0 {
		return errs.New(errs.KindInvalid, "compact.Options.Validate", "tombstone horizon must not be negative")
	}
	return nil
}

// Stats tallies what happened to the input during a pass, so callers can
// log or export compaction effectiveness without recomputing it.
type Stats struct {
	Input             int
	Kept              int
	DroppedSuperseded int
	DroppedTombstones int
	KeptTombstones    int
	DroppedMarkers    int
}

// Result is the outcome of a compaction pass.
type Result struct {
	Records []record.Record
	Stats   Stats
}

// KeyIndex maps every key present in in to the highest offset it appears
// at. Records with no key (markers) are skipped, since they never
// participate in key based deduplication.
func KeyIndex(in []record.Record) map[string]uint64 {
	idx := make(map[string]uint64)
	for _, r := range in {
		if len(r.Key) == 0 {
			continue
		}
		k := r.KeyString()
		if cur, ok := idx[k]; !ok || r.Offset > cur {
			idx[k] = r.Offset
		}
	}
	return idx
}

// LiveKeys reports which keys in in would still resolve to a data record
// after compaction: their most recent record is data rather than a
// tombstone. It ignores timing entirely, since a key that was just
// deleted is not "live" regardless of how long its tombstone is kept
// around for stragglers.
func LiveKeys(in []record.Record) []string {
	last := make(map[string]record.Record)
	for _, r := range in {
		if len(r.Key) == 0 {
			continue
		}
		k := r.KeyString()
		if cur, ok := last[k]; !ok || r.Offset > cur.Offset {
			last[k] = r
		}
	}
	keys := make([]string, 0, len(last))
	for k, r := range last {
		if r.Kind == record.KindData {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	return keys
}

// Run compacts in under opts, using c to judge tombstone age.
//
// The input is copied and sorted by Offset first, since a caller may hand
// records in whatever order they were read from disk. From there each
// record is classified independently:
//
//   - Keyless records (markers) never compete with anything; KeepMarkers
//     decides their fate on its own.
//   - Among records that share a key, only the one at the highest offset
//     can still be the current value - everything older is superseded and
//     dropped, whether it was data or an earlier tombstone for the same
//     key.
//   - The surviving record for a key is kept as is when it is data. When
//     it is a tombstone, it shadows every older record for that key by
//     construction (it has the highest offset), but the tombstone frame
//     itself is only worth keeping until stragglers had a chance to see
//     it: once it is older than TombstoneHorizon it is dropped too. A
//     record with no timestamp is treated as already past the horizon,
//     since a missing time can never justify keeping it around.
func Run(in []record.Record, opts Options, c clock.Clock) Result {
	stats := Stats{Input: len(in)}
	if len(in) == 0 {
		return Result{Stats: stats}
	}

	sorted := make([]record.Record, len(in))
	copy(sorted, in)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Offset < sorted[j].Offset })

	keyMax := KeyIndex(sorted)
	out := make([]record.Record, 0, len(sorted))

	for _, r := range sorted {
		switch {
		case r.Kind == record.KindMarker:
			if opts.KeepMarkers {
				out = append(out, r.Clone())
				stats.Kept++
			} else {
				stats.DroppedMarkers++
			}
		case len(r.Key) == 0:
			// No key means no competing record to be superseded by.
			out = append(out, r.Clone())
			stats.Kept++
		case r.Offset != keyMax[r.KeyString()]:
			stats.DroppedSuperseded++
		case r.IsTombstone():
			if clock.Elapsed(c, r.Time(), opts.TombstoneHorizon) {
				stats.DroppedTombstones++
			} else {
				out = append(out, r.Clone())
				stats.Kept++
				stats.KeptTombstones++
			}
		default:
			out = append(out, r.Clone())
			stats.Kept++
		}
	}

	return Result{Records: out, Stats: stats}
}
