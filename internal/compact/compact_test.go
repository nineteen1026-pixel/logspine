package compact

import (
	"reflect"
	"testing"
	"time"

	"github.com/nineteen1026-pixel/logspine/internal/clock"
	"github.com/nineteen1026-pixel/logspine/internal/errs"
	"github.com/nineteen1026-pixel/logspine/internal/record"
)

func data(c clock.Clock, offset uint64, key, value string) record.Record {
	r := record.New(c, []byte(key), []byte(value))
	r.Offset = offset
	return r
}

func tombstone(c clock.Clock, offset uint64, key string) record.Record {
	r := record.NewTombstone(c, []byte(key))
	r.Offset = offset
	return r
}

func marker(c clock.Clock, offset uint64, value string) record.Record {
	r := record.NewMarker(c, []byte(value))
	r.Offset = offset
	return r
}

func TestDefaultOptions(t *testing.T) {
	o := DefaultOptions()
	if o.TombstoneHorizon != 24*time.Hour || o.KeepMarkers {
		t.Fatalf("unexpected defaults: %+v", o)
	}
	if err := o.Validate(); err != nil {
		t.Fatalf("default options should validate: %v", err)
	}
}

func TestOptionsValidate(t *testing.T) {
	if err := (Options{TombstoneHorizon: -time.Second}).Validate(); errs.KindOf(err) != errs.KindInvalid {
		t.Fatalf("expected KindInvalid for negative horizon, got %v", err)
	}
	if err := (Options{TombstoneHorizon: 0}).Validate(); err != nil {
		t.Fatalf("zero horizon should be valid, got %v", err)
	}
}

func TestRunEmptyInput(t *testing.T) {
	c := clock.NewManualEpoch()
	res := Run(nil, DefaultOptions(), c)
	if res.Stats.Input != 0 || len(res.Records) != 0 {
		t.Fatalf("expected empty result, got %+v", res)
	}
}

func TestRunKeepsLatestPerKey(t *testing.T) {
	c := clock.NewManualEpoch()
	in := []record.Record{
		data(c, 0, "a", "v1"),
		data(c, 1, "b", "v1"),
		data(c, 2, "a", "v2"),
	}
	res := Run(in, DefaultOptions(), c)

	if len(res.Records) != 2 {
		t.Fatalf("expected 2 surviving records, got %d", len(res.Records))
	}
	if res.Stats.DroppedSuperseded != 1 || res.Stats.Kept != 2 {
		t.Fatalf("unexpected stats: %+v", res.Stats)
	}
	if res.Records[0].Offset != 1 || res.Records[1].Offset != 2 {
		t.Fatalf("expected ascending offsets 1,2, got %d,%d", res.Records[0].Offset, res.Records[1].Offset)
	}
}

func TestRunUnsortedInput(t *testing.T) {
	c := clock.NewManualEpoch()
	in := []record.Record{
		data(c, 2, "a", "v2"),
		data(c, 0, "a", "v1"),
		data(c, 1, "b", "v1"),
	}
	res := Run(in, DefaultOptions(), c)
	if len(res.Records) != 2 {
		t.Fatalf("expected 2 records, got %d", len(res.Records))
	}
	if res.Records[0].Offset != 1 || res.Records[1].Offset != 2 {
		t.Fatalf("expected sorted ascending output, got %d,%d", res.Records[0].Offset, res.Records[1].Offset)
	}
}

func TestRunTombstoneShadowsOlderRecordForKey(t *testing.T) {
	c := clock.NewManualEpoch()
	in := []record.Record{
		data(c, 0, "a", "v1"),
		tombstone(c, 1, "a"),
	}
	res := Run(in, DefaultOptions(), c)

	if res.Stats.DroppedSuperseded != 1 {
		t.Fatalf("expected the older data record dropped as superseded, got %+v", res.Stats)
	}
	if len(res.Records) != 1 || !res.Records[0].IsTombstone() {
		t.Fatalf("expected the tombstone to survive, got %+v", res.Records)
	}
	if res.Stats.KeptTombstones != 1 {
		t.Fatalf("expected KeptTombstones=1, got %+v", res.Stats)
	}
}

func TestRunDropsExpiredTombstone(t *testing.T) {
	c := clock.NewManualEpoch()
	in := []record.Record{tombstone(c, 0, "a")}
	c.Advance(48 * time.Hour)

	res := Run(in, Options{TombstoneHorizon: 24 * time.Hour}, c)

	if len(res.Records) != 0 {
		t.Fatalf("expected the tombstone to be dropped, got %+v", res.Records)
	}
	if res.Stats.DroppedTombstones != 1 || res.Stats.KeptTombstones != 0 {
		t.Fatalf("unexpected stats: %+v", res.Stats)
	}
}

func TestRunKeepsFreshTombstone(t *testing.T) {
	c := clock.NewManualEpoch()
	in := []record.Record{tombstone(c, 0, "a")}
	c.Advance(time.Hour)

	res := Run(in, Options{TombstoneHorizon: 24 * time.Hour}, c)

	if len(res.Records) != 1 {
		t.Fatalf("expected the tombstone to survive, got %+v", res.Records)
	}
	if res.Stats.KeptTombstones != 1 || res.Stats.DroppedTombstones != 0 {
		t.Fatalf("unexpected stats: %+v", res.Stats)
	}
}

func TestRunZeroTimestampTombstoneTreatedAsOld(t *testing.T) {
	c := clock.NewManualEpoch()
	r := tombstone(c, 0, "a")
	r.TimeUnixNano = 0
	in := []record.Record{r}

	res := Run(in, Options{TombstoneHorizon: 24 * time.Hour}, c)

	if len(res.Records) != 0 || res.Stats.DroppedTombstones != 1 {
		t.Fatalf("expected a zero timestamp tombstone to be dropped, got %+v / %+v", res.Records, res.Stats)
	}
}

func TestRunMarkersDroppedByDefault(t *testing.T) {
	c := clock.NewManualEpoch()
	in := []record.Record{marker(c, 0, "roll"), data(c, 1, "a", "v1")}
	res := Run(in, DefaultOptions(), c)

	if len(res.Records) != 1 || res.Records[0].Kind != record.KindData {
		t.Fatalf("expected only the data record to survive, got %+v", res.Records)
	}
	if res.Stats.DroppedMarkers != 1 {
		t.Fatalf("expected DroppedMarkers=1, got %+v", res.Stats)
	}
}

func TestRunMarkersKeptWhenRequested(t *testing.T) {
	c := clock.NewManualEpoch()
	in := []record.Record{marker(c, 0, "roll")}
	res := Run(in, Options{KeepMarkers: true}, c)

	if len(res.Records) != 1 || res.Stats.Kept != 1 || res.Stats.DroppedMarkers != 0 {
		t.Fatalf("expected marker kept, got %+v / %+v", res.Records, res.Stats)
	}
}

func TestRunEmptyKeyNeverSuperseded(t *testing.T) {
	c := clock.NewManualEpoch()
	in := []record.Record{
		data(c, 0, "", "v1"),
		data(c, 1, "", "v2"),
	}
	res := Run(in, DefaultOptions(), c)

	if len(res.Records) != 2 || res.Stats.DroppedSuperseded != 0 {
		t.Fatalf("keyless records must all survive, got %+v / %+v", res.Records, res.Stats)
	}
}

func TestRunOutputIsClonedNotAliased(t *testing.T) {
	c := clock.NewManualEpoch()
	key := []byte("a")
	in := []record.Record{data(c, 0, "a", "v1")}
	in[0].Key = key

	res := Run(in, DefaultOptions(), c)
	res.Records[0].Key[0] = 'z'

	if key[0] != 'a' {
		t.Fatalf("Run output must not alias the caller's backing arrays")
	}
}

func TestRunDoesNotMutateInput(t *testing.T) {
	c := clock.NewManualEpoch()
	in := []record.Record{
		data(c, 2, "a", "v2"),
		data(c, 0, "a", "v1"),
	}
	original := append([]record.Record(nil), in...)

	_ = Run(in, DefaultOptions(), c)

	if !reflect.DeepEqual(in, original) {
		t.Fatalf("Run mutated the caller's input slice")
	}
}

func TestKeyIndex(t *testing.T) {
	c := clock.NewManualEpoch()
	in := []record.Record{
		data(c, 0, "a", "v1"),
		data(c, 5, "a", "v2"),
		data(c, 1, "b", "v1"),
		marker(c, 2, "m"),
	}
	idx := KeyIndex(in)
	if idx["a"] != 5 || idx["b"] != 1 {
		t.Fatalf("unexpected index: %+v", idx)
	}
	if _, ok := idx[""]; ok {
		t.Fatalf("keyless records must not appear in the index")
	}
	if len(idx) != 2 {
		t.Fatalf("expected 2 keys, got %d", len(idx))
	}
}

func TestLiveKeys(t *testing.T) {
	c := clock.NewManualEpoch()
	in := []record.Record{
		data(c, 0, "a", "v1"),
		tombstone(c, 1, "b"),
		data(c, 2, "b", "v1"),
		data(c, 3, "c", "v1"),
		tombstone(c, 4, "c"),
	}
	live := LiveKeys(in)
	want := []string{"a", "b"}
	if !reflect.DeepEqual(live, want) {
		t.Fatalf("LiveKeys = %v, want %v", live, want)
	}
}

func TestLiveKeysEmptyInput(t *testing.T) {
	if got := LiveKeys(nil); len(got) != 0 {
		t.Fatalf("expected no live keys for empty input, got %v", got)
	}
}
