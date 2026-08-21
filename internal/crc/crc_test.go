package crc

import (
	"testing"

	"github.com/nineteen1026-pixel/logspine/internal/errs"
)

func TestMaskRoundTrip(t *testing.T) {
	for _, raw := range []uint32{0, 1, 0xffffffff, 0x12345678} {
		if got := Unmask(Mask(raw)); got != raw {
			t.Fatalf("Unmask(Mask(%08x)) = %08x", raw, got)
		}
	}
}

func TestComputeNeverZero(t *testing.T) {
	// An all zero body is exactly the case masking is meant to protect
	// against: preallocated space must not decode as a valid record.
	body := make([]byte, 64)
	if Compute(body) == 0 {
		t.Fatal("masked checksum of zero bytes must not be zero")
	}
	if Compute(nil) == 0 {
		t.Fatal("masked checksum of an empty body must not be zero")
	}
}

func TestComputePartsMatchesCompute(t *testing.T) {
	whole := []byte("stream=orders offset=17 payload=hello")
	parts := [][]byte{whole[:7], whole[7:20], whole[20:]}
	if got, want := ComputeParts(parts...), Compute(whole); got != want {
		t.Fatalf("ComputeParts = %08x, Compute = %08x", got, want)
	}
}

func TestAppendRead(t *testing.T) {
	sum := Compute([]byte("payload"))
	buf := Append(nil, sum)
	if len(buf) != Size {
		t.Fatalf("encoded %d bytes, want %d", len(buf), Size)
	}
	got, err := Read(buf)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if got != sum {
		t.Fatalf("Read = %08x, want %08x", got, sum)
	}
	if _, err := Read(buf[:Size-1]); !errs.IsCorrupt(err) {
		t.Fatalf("short read: err = %v, want corrupt", err)
	}
}

func TestVerify(t *testing.T) {
	body := []byte("payload")
	if err := Verify(Compute(body), body); err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if err := Verify(Compute(body), []byte("payloae")); !errs.IsCorrupt(err) {
		t.Fatalf("flipped byte: err = %v, want corrupt", err)
	}
	if err := Verify(0, body); !errs.IsCorrupt(err) {
		t.Fatalf("zero checksum: err = %v, want corrupt", err)
	}
}

func TestHasher(t *testing.T) {
	h := NewHasher()
	if _, err := h.Write([]byte("abc")); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if _, err := h.Write([]byte("def")); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if got, want := h.Sum(), Compute([]byte("abcdef")); got != want {
		t.Fatalf("Hasher.Sum = %08x, want %08x", got, want)
	}
	if h.Raw() == 0 {
		t.Fatal("Raw should expose the accumulated checksum")
	}
	h.Reset()
	if h.Raw() != 0 {
		t.Fatal("Reset should clear the accumulator")
	}
	if got, want := h.Sum(), Compute(nil); got != want {
		t.Fatalf("after Reset Sum = %08x, want %08x", got, want)
	}
}
