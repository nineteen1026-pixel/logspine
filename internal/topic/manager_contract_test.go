package topic

import (
	"os"
	"testing"

	"github.com/nineteen1026-pixel/logspine/internal/errs"
)

// TestStreamMissingReportsNotTracked pins the not-found contract: a stream
// that was never created must return ok=false, not a nil pointer paired with
// ok=true. The ok check is the public surface callers depend on; returning a
// nil *Stream with ok=true hides a missing stream from every caller that does
// `s, ok := m.Stream(name)`.
func TestStreamMissingReportsNotTracked(t *testing.T) {
	dir := t.TempDir()
	m, err := Open(managerConfig(dir, "a"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer m.Close()

	if _, ok := m.Stream("missing"); ok {
		t.Fatalf("Stream(missing) ok = true, want false")
	}
}

// TestCreateFailureIsRetriable reproduces a Create that fails because the
// target stream directory is occupied by a regular file. The first Create
// must fail; the failure must leave no trace behind (Len unchanged, the name
// not reported as tracked). Once the blocking file is removed, a retry with
// the same name must succeed.
func TestCreateFailureIsRetriable(t *testing.T) {
	dir := t.TempDir()
	m, err := Open(managerConfig(dir, "a"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer m.Close()

	const name = "blocked"
	streamDir := m.Config().StreamDir(name)

	// Occupy the stream's target directory path with a regular file so the
	// journal cannot create its directory there. streamDir is <Dir>/<name>;
	// <Dir> is the temp dir, which already exists.
	if err := os.WriteFile(streamDir, []byte("not a dir"), 0o644); err != nil {
		t.Fatalf("seed blocking file: %v", err)
	}

	before := m.Len()
	if _, err := m.Create(name); err == nil {
		t.Fatalf("Create(%q) with a blocking file = nil, want error", name)
	}
	if m.Len() != before {
		t.Fatalf("Len after failed Create = %d, want %d (no residual state)", m.Len(), before)
	}
	if _, ok := m.Stream(name); ok {
		t.Fatalf("Stream(%q) ok = true after failed Create, want untracked", name)
	}

	// Clear the path fault and retry: the same name must now succeed.
	if err := os.Remove(streamDir); err != nil {
		t.Fatalf("remove blocking file: %v", err)
	}
	s, err := m.Create(name)
	if err != nil {
		t.Fatalf("Create(%q) retry after clearing the path fault = %v, want nil", name, err)
	}
	if s == nil {
		t.Fatalf("Create(%q) retry returned nil stream", name)
	}
	if _, ok := m.Stream(name); !ok {
		t.Fatalf("Stream(%q) ok = false after successful retry, want tracked", name)
	}
	if m.Len() != before+1 {
		t.Fatalf("Len after retry = %d, want %d", m.Len(), before+1)
	}
}

// TestCreateConflictAfterDrop confirms a dropped name is free again: after
// Drop, Create with the same name must succeed rather than report a conflict
// from a stale placeholder.
func TestCreateConflictAfterDrop(t *testing.T) {
	dir := t.TempDir()
	m, err := Open(managerConfig(dir, "a"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer m.Close()

	if _, err := m.Create("a"); errs.KindOf(err) != errs.KindConflict {
		t.Fatalf("Create(existing) = %v, want KindConflict", err)
	}
	if err := m.Drop("a"); err != nil {
		t.Fatalf("Drop(a): %v", err)
	}
	if _, err := m.Create("a"); err != nil {
		t.Fatalf("Create(a) after Drop = %v, want nil", err)
	}
}
