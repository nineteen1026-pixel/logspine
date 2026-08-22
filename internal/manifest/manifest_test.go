package manifest

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/nineteen1026-pixel/logspine/internal/clock"
	"github.com/nineteen1026-pixel/logspine/internal/errs"
)

func entry(base, end uint64) Entry {
	return Entry{BaseOffset: base, EndOffset: end, Bytes: int64(end - base), Records: int(end - base)}
}

func TestEntryContains(t *testing.T) {
	e := entry(10, 20)
	if e.Contains(9) || e.Contains(20) {
		t.Fatalf("Contains must exclude the boundaries outside [10, 20)")
	}
	if !e.Contains(10) || !e.Contains(19) {
		t.Fatalf("Contains must include [10, 20)")
	}
}

func TestAddAssignsCreatedTime(t *testing.T) {
	c := clock.NewManualEpoch()
	m := New(t.TempDir(), c)
	if err := m.Add(entry(0, 10)); err != nil {
		t.Fatalf("Add: %v", err)
	}
	got := m.Entries()[0]
	if got.CreatedUnixNano != clock.UnixNano(c.Now()) {
		t.Fatalf("CreatedUnixNano = %d, want %d", got.CreatedUnixNano, clock.UnixNano(c.Now()))
	}

	c.Advance(1)
	e := entry(10, 20)
	e.CreatedUnixNano = 555
	if err := m.Add(e); err != nil {
		t.Fatalf("Add: %v", err)
	}
	if got := m.Entries()[1].CreatedUnixNano; got != 555 {
		t.Fatalf("explicit CreatedUnixNano was overwritten: got %d, want 555", got)
	}
}

func TestAddRejectsOutOfOrder(t *testing.T) {
	m := New(t.TempDir(), clock.NewManualEpoch())
	if err := m.Add(entry(10, 20)); err != nil {
		t.Fatalf("Add: %v", err)
	}
	if err := m.Add(entry(10, 30)); errs.KindOf(err) != errs.KindConflict {
		t.Fatalf("duplicate BaseOffset returned kind %v, want KindConflict", errs.KindOf(err))
	}
	if err := m.Add(entry(5, 10)); errs.KindOf(err) != errs.KindConflict {
		t.Fatalf("BaseOffset below the maximum returned kind %v, want KindConflict", errs.KindOf(err))
	}
}

func TestUpdateAndRemove(t *testing.T) {
	m := New(t.TempDir(), clock.NewManualEpoch())
	if err := m.Add(entry(0, 10)); err != nil {
		t.Fatalf("Add: %v", err)
	}
	sealed := entry(0, 10)
	sealed.Sealed = true
	if err := m.Update(sealed); err != nil {
		t.Fatalf("Update: %v", err)
	}
	if got, ok := m.Find(5); !ok || !got.Sealed {
		t.Fatalf("Find(5) after Update = %+v, %v; want sealed entry", got, ok)
	}
	if err := m.Update(entry(99, 100)); errs.KindOf(err) != errs.KindNotFound {
		t.Fatalf("Update of an unknown base offset returned kind %v, want KindNotFound", errs.KindOf(err))
	}

	if err := m.Remove(0); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if m.Len() != 0 {
		t.Fatalf("Len() after Remove = %d, want 0", m.Len())
	}
	if err := m.Remove(0); errs.KindOf(err) != errs.KindNotFound {
		t.Fatalf("Remove of an unknown base offset returned kind %v, want KindNotFound", errs.KindOf(err))
	}
}

func TestFindAndActive(t *testing.T) {
	m := New(t.TempDir(), clock.NewManualEpoch())
	first := entry(0, 10)
	first.Sealed = true
	second := entry(10, 20)
	if err := m.Add(first); err != nil {
		t.Fatalf("Add: %v", err)
	}
	if err := m.Add(second); err != nil {
		t.Fatalf("Add: %v", err)
	}

	if got, ok := m.Find(5); !ok || got.BaseOffset != 0 {
		t.Fatalf("Find(5) = %+v, %v; want the first entry", got, ok)
	}
	if got, ok := m.Find(15); !ok || got.BaseOffset != 10 {
		t.Fatalf("Find(15) = %+v, %v; want the second entry", got, ok)
	}
	if _, ok := m.Find(20); ok {
		t.Fatalf("Find(20) must miss, EndOffset is an open bound")
	}
	if _, ok := m.Find(1000); ok {
		t.Fatalf("Find far past every entry must report false")
	}

	active, ok := m.Active()
	if !ok || active.BaseOffset != 10 {
		t.Fatalf("Active() = %+v, %v; want the unsealed second entry", active, ok)
	}
}

func TestActiveWhenLastIsSealed(t *testing.T) {
	m := New(t.TempDir(), clock.NewManualEpoch())
	sealed := entry(0, 10)
	sealed.Sealed = true
	if err := m.Add(sealed); err != nil {
		t.Fatalf("Add: %v", err)
	}
	if _, ok := m.Active(); ok {
		t.Fatalf("Active() must report false when the last entry is sealed")
	}
}

func TestActiveEmpty(t *testing.T) {
	if _, ok := New(t.TempDir(), clock.NewManualEpoch()).Active(); ok {
		t.Fatalf("Active() on an empty manifest must report false")
	}
}

func TestTotalBytesAndVersion(t *testing.T) {
	m := New(t.TempDir(), clock.NewManualEpoch())
	if err := m.Add(entry(0, 10)); err != nil {
		t.Fatalf("Add: %v", err)
	}
	if err := m.Add(entry(10, 25)); err != nil {
		t.Fatalf("Add: %v", err)
	}
	if got, want := m.TotalBytes(), int64(10+15); got != want {
		t.Fatalf("TotalBytes() = %d, want %d", got, want)
	}
	if got := m.Version(); got != 2 {
		t.Fatalf("Version() = %d, want 2", got)
	}
	if err := m.Remove(0); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if got := m.Version(); got != 3 {
		t.Fatalf("Version() after Remove = %d, want 3", got)
	}
}

func TestSaveLoadRoundTrip(t *testing.T) {
	dir := t.TempDir()
	c := clock.NewManualEpoch()
	m := New(dir, c)
	if err := m.Add(entry(0, 10)); err != nil {
		t.Fatalf("Add: %v", err)
	}
	sealed := entry(10, 25)
	sealed.Sealed = true
	if err := m.Add(sealed); err != nil {
		t.Fatalf("Add: %v", err)
	}
	if err := m.Save(); err != nil {
		t.Fatalf("Save: %v", err)
	}

	loaded, err := Load(dir, c)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got, want := loaded.Entries(), m.Entries(); len(got) != len(want) {
		t.Fatalf("Load returned %d entries, want %d", len(got), len(want))
	} else {
		for i := range got {
			if got[i] != want[i] {
				t.Fatalf("entry %d = %+v, want %+v", i, got[i], want[i])
			}
		}
	}
}

func TestLoadMissingFileIsEmpty(t *testing.T) {
	m, err := Load(t.TempDir(), clock.NewManualEpoch())
	if err != nil {
		t.Fatalf("Load of a missing manifest returned an error: %v", err)
	}
	if m.Len() != 0 {
		t.Fatalf("Load of a missing manifest returned %d entries, want 0", m.Len())
	}
}

func TestLoadRejectsBadHeader(t *testing.T) {
	dir := t.TempDir()
	writeManifestFile(t, dir, "not-the-right-header\n")
	if _, err := Load(dir, clock.NewManualEpoch()); errs.KindOf(err) != errs.KindCorrupt {
		t.Fatalf("bad header returned kind %v, want KindCorrupt", errs.KindOf(err))
	}
}

func TestLoadRejectsWrongFieldCount(t *testing.T) {
	dir := t.TempDir()
	writeManifestFile(t, dir, header+"\n0 10 10 10 0\n")
	if _, err := Load(dir, clock.NewManualEpoch()); errs.KindOf(err) != errs.KindCorrupt {
		t.Fatalf("wrong field count returned kind %v, want KindCorrupt", errs.KindOf(err))
	}
}

func TestLoadRejectsGarbageNumber(t *testing.T) {
	dir := t.TempDir()
	writeManifestFile(t, dir, header+"\nabc 10 10 10 0 0\n")
	if _, err := Load(dir, clock.NewManualEpoch()); errs.KindOf(err) != errs.KindCorrupt {
		t.Fatalf("garbage number returned kind %v, want KindCorrupt", errs.KindOf(err))
	}
}

func TestLoadRejectsOutOfOrder(t *testing.T) {
	dir := t.TempDir()
	writeManifestFile(t, dir, header+"\n10 20 10 10 0 0\n0 10 10 10 0 0\n")
	if _, err := Load(dir, clock.NewManualEpoch()); errs.KindOf(err) != errs.KindCorrupt {
		t.Fatalf("out of order entries returned kind %v, want KindCorrupt", errs.KindOf(err))
	}
}

func TestLoadRejectsBadSealedFlag(t *testing.T) {
	dir := t.TempDir()
	writeManifestFile(t, dir, header+"\n0 10 10 10 0 2\n")
	if _, err := Load(dir, clock.NewManualEpoch()); errs.KindOf(err) != errs.KindCorrupt {
		t.Fatalf("invalid sealed flag returned kind %v, want KindCorrupt", errs.KindOf(err))
	}
}

func TestPathAndDir(t *testing.T) {
	dir := t.TempDir()
	m := New(dir, clock.NewManualEpoch())
	if m.Dir() != dir {
		t.Fatalf("Dir() = %q, want %q", m.Dir(), dir)
	}
	if want := filepath.Join(dir, "MANIFEST"); m.Path() != want {
		t.Fatalf("Path() = %q, want %q", m.Path(), want)
	}
}

func writeManifestFile(t *testing.T, dir, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "MANIFEST"), []byte(content), 0o644); err != nil {
		t.Fatalf("writing manifest fixture: %v", err)
	}
}
