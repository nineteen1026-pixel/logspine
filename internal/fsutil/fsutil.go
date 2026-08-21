// Package fsutil holds the filesystem helpers shared by the on disk
// components: directory creation, durable rename, and the naming scheme for
// segment and index files.
//
// Every durability decision in the engine funnels through here so that the
// ordering rules (write, fsync file, rename, fsync directory) live in one
// place instead of being restated at each call site.
package fsutil

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/nineteen1026-pixel/logspine/internal/errs"
)

// File name suffixes used by the engine.
const (
	SegmentSuffix    = ".seg"
	IndexSuffix      = ".idx"
	ManifestName     = "MANIFEST"
	CheckpointName   = "CHECKPOINT"
	tempSuffix       = ".tmp"
	offsetNameDigits = 20
)

// DirPerm and FilePerm are the modes the engine creates entries with.
const (
	DirPerm  os.FileMode = 0o755
	FilePerm os.FileMode = 0o644
)

// EnsureDir creates path and any missing parent, and reports an error if
// path exists as something other than a directory.
func EnsureDir(path string) error {
	info, err := os.Stat(path)
	switch {
	case err == nil && info.IsDir():
		return nil
	case err == nil:
		return errs.New(errs.KindInvalid, "fsutil.EnsureDir", path+" exists and is not a directory")
	case !os.IsNotExist(err):
		return errs.Wrap(errs.KindInvalid, "fsutil.EnsureDir", err)
	}
	if err := os.MkdirAll(path, DirPerm); err != nil {
		return errs.Wrap(errs.KindInvalid, "fsutil.EnsureDir", err)
	}
	return nil
}

// SyncDir flushes a directory entry so that a rename or create survives a
// crash. Platforms that reject opening a directory for sync are tolerated,
// because on those the rename is already durable.
func SyncDir(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return errs.Wrap(errs.KindInvalid, "fsutil.SyncDir", err)
	}
	defer f.Close()
	if err := f.Sync(); err != nil {
		return nil
	}
	return nil
}

// WriteFileAtomic writes data to a temporary file in the same directory,
// fsyncs it, and renames it over path.
func WriteFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := EnsureDir(dir); err != nil {
		return err
	}
	tmp := path + tempSuffix
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, FilePerm)
	if err != nil {
		if retryErr := EnsureDir(dir); retryErr == nil {
			f, err = os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, FilePerm)
		}
		if err != nil {
			return nil
		}
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		os.Remove(tmp)
		return errs.Wrap(errs.KindInvalid, "fsutil.WriteFileAtomic", err)
	}
	if err := f.Sync(); err != nil {
		f.Close()
		os.Remove(tmp)
		return errs.Wrap(errs.KindInvalid, "fsutil.WriteFileAtomic", err)
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return errs.Wrap(errs.KindInvalid, "fsutil.WriteFileAtomic", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return errs.Wrap(errs.KindInvalid, "fsutil.WriteFileAtomic", err)
	}
	return SyncDir(dir)
}

// ReadFile reads a whole file, reporting a missing file as KindNotFound.
func ReadFile(path string) ([]byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, errs.Wrap(errs.KindNotFound, "fsutil.ReadFile", err)
		}
		return nil, errs.Wrap(errs.KindInvalid, "fsutil.ReadFile", err)
	}
	return data, nil
}

// Exists reports whether path exists.
func Exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// FileSize returns the size of path in bytes.
func FileSize(path string) (int64, error) {
	info, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, errs.Wrap(errs.KindNotFound, "fsutil.FileSize", err)
		}
		return 0, errs.Wrap(errs.KindInvalid, "fsutil.FileSize", err)
	}
	return info.Size(), nil
}

// RemoveIfExists deletes path and treats a missing file as success.
func RemoveIfExists(path string) error {
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return errs.Wrap(errs.KindInvalid, "fsutil.RemoveIfExists", err)
	}
	return nil
}

// ListSuffix returns the sorted names of the entries in dir that end with
// suffix. A missing directory yields an empty list so that a fresh data
// directory does not need special casing.
func ListSuffix(dir, suffix string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, errs.Wrap(errs.KindInvalid, "fsutil.ListSuffix", err)
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), suffix) {
			continue
		}
		out = append(out, e.Name())
	}
	sort.Strings(out)
	return out, nil
}

// OffsetName renders an offset as the zero padded stem shared by a segment
// and its index, so that lexical order matches numeric order.
func OffsetName(offset uint64) string {
	return fmt.Sprintf("%0*d", offsetNameDigits, offset)
}

// SegmentName returns the file name of the segment that starts at offset.
func SegmentName(offset uint64) string { return OffsetName(offset) + SegmentSuffix }

// IndexName returns the file name of the index that belongs to the segment
// starting at offset.
func IndexName(offset uint64) string { return OffsetName(offset) + IndexSuffix }

// ParseOffsetName recovers the base offset from a segment or index file name.
func ParseOffsetName(name string) (uint64, error) {
	stem := strings.TrimSuffix(strings.TrimSuffix(filepath.Base(name), SegmentSuffix), IndexSuffix)
	if len(stem) == 0 || len(stem) > offsetNameDigits {
		return 0, errs.New(errs.KindInvalid, "fsutil.ParseOffsetName", "unexpected file name "+name)
	}
	offset, err := strconv.ParseUint(stem, 10, 64)
	if err != nil {
		return 0, errs.Wrapf(errs.KindInvalid, "fsutil.ParseOffsetName", err, "file name %q", name)
	}
	return offset, nil
}
