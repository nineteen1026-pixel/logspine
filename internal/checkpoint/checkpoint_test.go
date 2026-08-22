package checkpoint

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nineteen1026-pixel/logspine/internal/clock"
	"github.com/nineteen1026-pixel/logspine/internal/errs"
	"github.com/nineteen1026-pixel/logspine/internal/fsutil"
)

func TestLoadEmptyDirYieldsZeroState(t *testing.T) {
	dir := t.TempDir()
	s, err := Load(dir, clock.NewManualEpoch())
	if err != nil {
		t.Fatalf("Load on empty dir: %v", err)
	}
	if !s.State().Empty() {
		t.Fatalf("expected zero state, got %+v", s.State())
	}
	if s.Dirty() {
		t.Fatal("freshly loaded empty store should not be dirty")
	}
	if s.Dir() != dir {
		t.Fatalf("Dir() = %q, want %q", s.Dir(), dir)
	}
	if s.Path() != filepath.Join(dir, fsutil.CheckpointName) {
		t.Fatalf("Path() = %q", s.Path())
	}
}

func TestSetSaveLoadRoundTrip(t *testing.T) {
	dir := t.TempDir()
	c := clock.NewManualEpoch()
	s := NewStore(dir, c)

	if err := s.Set(100, 50); err != nil {
		t.Fatalf("Set: %v", err)
	}
	if !s.Dirty() {
		t.Fatal("Set should mark the store dirty")
	}
	if err := s.Save(); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if s.Dirty() {
		t.Fatal("Save should clear dirty")
	}

	loaded, err := Load(dir, clock.NewManualEpoch())
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	want := State{StableOffset: 100, SegmentBase: 50, UpdatedUnixNano: clock.UnixNano(c.Now())}
	if loaded.State() != want {
		t.Fatalf("loaded state = %+v, want %+v", loaded.State(), want)
	}
	if loaded.Dirty() {
		t.Fatal("freshly loaded store should not be dirty")
	}
}

func TestSaveWithoutChangeIsNoop(t *testing.T) {
	dir := t.TempDir()
	s := NewStore(dir, clock.NewManualEpoch())
	if err := s.Save(); err != nil {
		t.Fatalf("Save on clean store: %v", err)
	}
	if fsutil.Exists(s.Path()) {
		t.Fatal("Save should not write anything when the store is clean")
	}
}

func TestSetRejectsInvalidSegmentBase(t *testing.T) {
	s := NewStore(t.TempDir(), clock.NewManualEpoch())
	err := s.Set(10, 20)
	if errs.KindOf(err) != errs.KindInvalid {
		t.Fatalf("Set(10, 20) kind = %v, want KindInvalid", errs.KindOf(err))
	}
	if !s.State().Empty() {
		t.Fatal("rejected Set must not mutate state")
	}
}

func TestSetRejectsRegression(t *testing.T) {
	s := NewStore(t.TempDir(), clock.NewManualEpoch())
	if err := s.Set(100, 50); err != nil {
		t.Fatalf("Set: %v", err)
	}
	if err := s.Set(60, 50); errs.KindOf(err) != errs.KindConflict {
		t.Fatalf("stable regression kind = %v, want KindConflict", errs.KindOf(err))
	}
	if err := s.Set(150, 40); errs.KindOf(err) != errs.KindConflict {
		t.Fatalf("segment base regression kind = %v, want KindConflict", errs.KindOf(err))
	}
	if got := s.State().StableOffset; got != 100 {
		t.Fatalf("rejected Set must not mutate state, stable = %d", got)
	}
}

func TestSetAllowsEqualPosition(t *testing.T) {
	s := NewStore(t.TempDir(), clock.NewManualEpoch())
	if err := s.Set(100, 50); err != nil {
		t.Fatalf("Set: %v", err)
	}
	if err := s.Set(100, 50); err != nil {
		t.Fatalf("repeating the same position should be accepted: %v", err)
	}
}

func TestLoadRejectsTamperedFile(t *testing.T) {
	dir := t.TempDir()
	c := clock.NewManualEpoch()
	s := NewStore(dir, c)
	if err := s.Set(10, 0); err != nil {
		t.Fatalf("Set: %v", err)
	}
	if err := s.Save(); err != nil {
		t.Fatalf("Save: %v", err)
	}

	data, err := os.ReadFile(s.Path())
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	tampered := strings.Replace(string(data), " 10 ", " 11 ", 1)
	if tampered == string(data) {
		t.Fatal("tamper did not change the file contents")
	}
	if err := os.WriteFile(s.Path(), []byte(tampered), fsutil.FilePerm); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	if _, err := Load(dir, clock.NewManualEpoch()); errs.KindOf(err) != errs.KindCorrupt {
		t.Fatalf("Load on tampered file kind = %v, want KindCorrupt", errs.KindOf(err))
	}
}

func TestLoadRejectsGarbageFile(t *testing.T) {
	dir := t.TempDir()
	if err := fsutil.WriteFileAtomic(filepath.Join(dir, fsutil.CheckpointName), []byte("not a checkpoint\n")); err != nil {
		t.Fatalf("WriteFileAtomic: %v", err)
	}
	if _, err := Load(dir, clock.NewManualEpoch()); errs.KindOf(err) != errs.KindCorrupt {
		t.Fatalf("Load on garbage file kind = %v, want KindCorrupt", errs.KindOf(err))
	}
}

func TestReset(t *testing.T) {
	s := NewStore(t.TempDir(), clock.NewManualEpoch())
	if err := s.Set(10, 5); err != nil {
		t.Fatalf("Set: %v", err)
	}
	s.Reset()
	if !s.State().Empty() {
		t.Fatal("Reset should clear the state")
	}
	if !s.Dirty() {
		t.Fatal("Reset should mark the store dirty")
	}
	if err := s.Set(1, 0); err != nil {
		t.Fatalf("Set after Reset should accept a fresh position: %v", err)
	}
}
