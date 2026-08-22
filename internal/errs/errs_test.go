package errs

import (
	"errors"
	"io"
	"strings"
	"testing"
)

func TestKindString(t *testing.T) {
	cases := map[Kind]string{
		KindUnknown:   "unknown",
		KindCorrupt:   "corrupt",
		KindNotFound:  "not_found",
		KindClosed:    "closed",
		KindInvalid:   "invalid",
		KindExhausted: "exhausted",
		KindConflict:  "conflict",
	}
	for k, want := range cases {
		if got := k.String(); got != want {
			t.Fatalf("Kind(%d).String() = %q, want %q", int(k), got, want)
		}
	}
}

func TestErrorMessageShapes(t *testing.T) {
	if got := New(KindInvalid, "segment.Append", "record too large").Error(); got != "segment.Append: record too large: invalid" {
		t.Fatalf("unexpected message: %q", got)
	}
	if got := Wrap(KindCorrupt, "record.Decode", io.ErrUnexpectedEOF).Error(); !strings.Contains(got, "corrupt") {
		t.Fatalf("wrapped message lost the kind: %q", got)
	}
	if got := New(KindClosed, "", "").Error(); got != "closed" {
		t.Fatalf("bare sentinel message = %q", got)
	}
}

func TestWrapNilStaysNil(t *testing.T) {
	if err := Wrap(KindCorrupt, "op", nil); err != nil {
		t.Fatalf("Wrap(nil) = %v, want nil", err)
	}
	if err := Wrapf(KindCorrupt, "op", nil, "detail %d", 1); err != nil {
		t.Fatalf("Wrapf(nil) = %v, want nil", err)
	}
}

func TestUnwrapAndKindOf(t *testing.T) {
	err := Wrapf(KindCorrupt, "segment.scan", io.ErrUnexpectedEOF, "at position %d", 42)
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatal("cause is not reachable through errors.Is")
	}
	if KindOf(err) != KindCorrupt {
		t.Fatalf("KindOf = %v, want corrupt", KindOf(err))
	}
	if !strings.Contains(err.Error(), "at position 42") {
		t.Fatalf("detail missing: %q", err.Error())
	}
	if KindOf(io.EOF) != KindUnknown {
		t.Fatal("foreign errors should report KindUnknown")
	}
	if KindOf(nil) != KindUnknown {
		t.Fatal("nil should report KindUnknown")
	}
}

func TestSentinelMatching(t *testing.T) {
	err := Wrap(KindNotFound, "journal.Read", io.EOF)
	if !errors.Is(err, ErrNotFound) {
		t.Fatal("errors.Is should match the not_found sentinel")
	}
	if errors.Is(err, ErrCorrupt) {
		t.Fatal("errors.Is matched the wrong sentinel")
	}
	if !IsNotFound(err) || IsCorrupt(err) || IsClosed(err) || IsInvalid(err) {
		t.Fatal("helper predicates disagree with the kind")
	}
	if !IsClosed(ErrClosed) || !IsInvalid(ErrInvalid) || !IsCorrupt(ErrCorrupt) {
		t.Fatal("sentinels should satisfy their own predicate")
	}
}
