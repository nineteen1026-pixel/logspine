package fsutil

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/nineteen1026-pixel/logspine/internal/errs"
)

func TestEnsureDir(t *testing.T) {
	root := t.TempDir()
	nested := filepath.Join(root, "a", "b")
	if err := EnsureDir(nested); err != nil {
		t.Fatalf("EnsureDir: %v", err)
	}
	if err := EnsureDir(nested); err != nil {
		t.Fatalf("EnsureDir is not idempotent: %v", err)
	}
	file := filepath.Join(root, "plain")
	if err := os.WriteFile(file, []byte("x"), FilePerm); err != nil {
		t.Fatal(err)
	}
	if err := EnsureDir(file); !errs.IsInvalid(err) {
		t.Fatalf("EnsureDir over a file: err = %v, want invalid", err)
	}
}

func TestWriteFileAtomic(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "sub", "MANIFEST")
	if err := WriteFileAtomic(path, []byte("v1")); err != nil {
		t.Fatalf("WriteFileAtomic: %v", err)
	}
	if err := WriteFileAtomic(path, []byte("v2-longer")); err != nil {
		t.Fatalf("WriteFileAtomic overwrite: %v", err)
	}
	got, err := ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if string(got) != "v2-longer" {
		t.Fatalf("ReadFile = %q", got)
	}
	names, err := ListSuffix(filepath.Dir(path), tempSuffix)
	if err != nil {
		t.Fatalf("ListSuffix: %v", err)
	}
	if len(names) != 0 {
		t.Fatalf("temporary files left behind: %v", names)
	}
}

func TestReadFileMissing(t *testing.T) {
	if _, err := ReadFile(filepath.Join(t.TempDir(), "absent")); !errs.IsNotFound(err) {
		t.Fatalf("err = %v, want not_found", err)
	}
	if _, err := FileSize(filepath.Join(t.TempDir(), "absent")); !errs.IsNotFound(err) {
		t.Fatalf("FileSize: err = %v, want not_found", err)
	}
}

func TestExistsSizeRemove(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "data")
	if Exists(path) {
		t.Fatal("Exists reported a missing file")
	}
	if err := WriteFileAtomic(path, []byte("12345")); err != nil {
		t.Fatal(err)
	}
	if !Exists(path) {
		t.Fatal("Exists reported an existing file as missing")
	}
	size, err := FileSize(path)
	if err != nil || size != 5 {
		t.Fatalf("FileSize = (%d, %v)", size, err)
	}
	if err := RemoveIfExists(path); err != nil {
		t.Fatalf("RemoveIfExists: %v", err)
	}
	if err := RemoveIfExists(path); err != nil {
		t.Fatalf("RemoveIfExists on a missing file: %v", err)
	}
}

func TestListSuffix(t *testing.T) {
	root := t.TempDir()
	for _, off := range []uint64{2, 0, 1} {
		if err := WriteFileAtomic(filepath.Join(root, SegmentName(off)), []byte("s")); err != nil {
			t.Fatal(err)
		}
		if err := WriteFileAtomic(filepath.Join(root, IndexName(off)), []byte("i")); err != nil {
			t.Fatal(err)
		}
	}
	if err := EnsureDir(filepath.Join(root, "nested"+SegmentSuffix)); err != nil {
		t.Fatal(err)
	}
	names, err := ListSuffix(root, SegmentSuffix)
	if err != nil {
		t.Fatalf("ListSuffix: %v", err)
	}
	if len(names) != 3 {
		t.Fatalf("ListSuffix = %v, want three segments", names)
	}
	for i, name := range names {
		off, err := ParseOffsetName(name)
		if err != nil {
			t.Fatalf("ParseOffsetName(%q): %v", name, err)
		}
		if off != uint64(i) {
			t.Fatalf("names are not in offset order: %v", names)
		}
	}
	missing, err := ListSuffix(filepath.Join(root, "absent"), SegmentSuffix)
	if err != nil || missing != nil {
		t.Fatalf("missing directory = (%v, %v)", missing, err)
	}
}

func TestNameHelpers(t *testing.T) {
	if got := SegmentName(42); got != "00000000000000000042"+SegmentSuffix {
		t.Fatalf("SegmentName = %q", got)
	}
	if got := IndexName(42); got != "00000000000000000042"+IndexSuffix {
		t.Fatalf("IndexName = %q", got)
	}
	off, err := ParseOffsetName(filepath.Join("data", IndexName(7)))
	if err != nil || off != 7 {
		t.Fatalf("ParseOffsetName = (%d, %v)", off, err)
	}
	for _, bad := range []string{"", "abc" + SegmentSuffix, "000000000000000000000000001" + SegmentSuffix} {
		if _, err := ParseOffsetName(bad); !errs.IsInvalid(err) {
			t.Fatalf("ParseOffsetName(%q): err = %v, want invalid", bad, err)
		}
	}
}

func TestSyncDir(t *testing.T) {
	if err := SyncDir(t.TempDir()); err != nil {
		t.Fatalf("SyncDir: %v", err)
	}
	if err := SyncDir(filepath.Join(t.TempDir(), "absent")); err == nil {
		t.Fatal("SyncDir on a missing directory should fail")
	}
}
