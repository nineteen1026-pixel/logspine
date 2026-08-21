// Package crc computes the checksums stored in segment records.
//
// The engine uses CRC-32 Castagnoli with the same masking trick as other
// log structured stores: a stored value of zero is never a valid checksum,
// so a run of zero bytes left behind by a preallocated file cannot be
// mistaken for a valid empty record.
package crc

import (
	"encoding/binary"
	"hash/crc32"

	"github.com/nineteen1026-pixel/logspine/internal/errs"
)

// Size is the width of an encoded checksum in bytes.
const Size = 4

const maskDelta = 0xa282ead8

var table = crc32.MakeTable(crc32.Castagnoli)

// Compute returns the masked checksum of b.
func Compute(b []byte) uint32 {
	return Mask(crc32.Checksum(b, table))
}

// ComputeParts returns the masked checksum of the concatenation of parts
// without allocating a joined buffer.
func ComputeParts(parts ...[]byte) uint32 {
	var sum uint32
	for _, p := range parts {
		sum = crc32.Update(sum, table, p)
	}
	return Mask(sum)
}

// Mask rotates a raw checksum so that zero is not a representable result.
func Mask(sum uint32) uint32 {
	return ((sum >> 15) | (sum << 17)) + maskDelta
}

// Unmask reverses Mask.
func Unmask(masked uint32) uint32 {
	rot := masked - maskDelta
	return (rot << 15) | (rot >> 17)
}

// Append writes the four byte big endian encoding of sum to dst.
func Append(dst []byte, sum uint32) []byte {
	return binary.BigEndian.AppendUint32(dst, sum)
}

// Read decodes a checksum from the front of src.
func Read(src []byte) (uint32, error) {
	if len(src) < Size {
		return 0, errs.New(errs.KindCorrupt, "crc.Read", "buffer shorter than a checksum")
	}
	return binary.BigEndian.Uint32(src[:Size]), nil
}

// Verify recomputes the checksum of body and compares it with want.
func Verify(want uint32, body []byte) error {
	if want == 0 {
		return errs.New(errs.KindCorrupt, "crc.Verify", "zero checksum marks unwritten space")
	}
	if got := Compute(body); got != want {
		return errs.Wrapf(errs.KindCorrupt, "crc.Verify", errs.ErrCorrupt,
			"checksum mismatch: stored %08x computed %08x", want, got)
	}
	return nil
}

// Hasher accumulates a checksum across several writes. It satisfies the
// io.Writer contract so that it can sit in an io.MultiWriter.
type Hasher struct {
	sum uint32
}

// NewHasher returns a zeroed Hasher.
func NewHasher() *Hasher { return &Hasher{} }

// Write folds p into the running checksum and never fails.
func (h *Hasher) Write(p []byte) (int, error) {
	h.sum = crc32.Update(h.sum, table, p)
	return len(p), nil
}

// Sum returns the masked checksum of everything written so far.
func (h *Hasher) Sum() uint32 { return Mask(h.sum) }

// Raw returns the unmasked checksum, which is what Reset restores.
func (h *Hasher) Raw() uint32 { return h.sum }

// Reset clears the running checksum.
func (h *Hasher) Reset() { h.sum = 0 }
