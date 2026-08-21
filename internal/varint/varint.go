// Package varint encodes integers in the little endian base 128 form used
// by record headers.
//
// The standard library already offers binary.PutUvarint and friends. This
// package exists because the engine needs decode helpers that report a
// typed error instead of the (0, 0) and (0, negative) conventions of
// encoding/binary, and because header fields are appended to a growing
// buffer rather than written into a pre sized array.
package varint

import (
	"github.com/nineteen1026-pixel/logspine/internal/errs"
)

// MaxLen is the largest number of bytes a uint64 can occupy.
const MaxLen = 10

// Len reports how many bytes AppendUvarint will write for v.
func Len(v uint64) int {
	n := 1
	for v >= 0x80 {
		v >>= 7
		n++
	}
	return n
}

// AppendUvarint appends the encoding of v to dst and returns the extended
// slice.
func AppendUvarint(dst []byte, v uint64) []byte {
	for v >= 0x80 {
		dst = append(dst, byte(v)|0x80)
		v >>= 7
	}
	return append(dst, byte(v))
}

// AppendVarint appends the zigzag encoding of v, which keeps small negative
// values short.
func AppendVarint(dst []byte, v int64) []byte {
	return AppendUvarint(dst, Zigzag(v))
}

// Zigzag maps a signed value onto an unsigned one so that values close to
// zero stay close to zero.
func Zigzag(v int64) uint64 {
	return uint64(v<<1) ^ uint64(v>>63)
}

// Unzigzag reverses Zigzag.
func Unzigzag(v uint64) int64 {
	return int64(v>>1) ^ -int64(v&1)
}

// Uvarint decodes the value at the front of src. It returns the value and
// the number of bytes consumed. A truncated encoding yields KindCorrupt, as
// does an encoding longer than MaxLen bytes.
func Uvarint(src []byte) (uint64, int, error) {
	var v uint64
	var shift uint
	for i := 0; i < len(src); i++ {
		b := src[i]
		if i == MaxLen-1 && b > 1 {
			return 0, 0, errs.New(errs.KindCorrupt, "varint.Uvarint", "value overflows uint64")
		}
		v |= uint64(b&0x7f) << shift
		if b < 0x80 {
			return v, i + 1, nil
		}
		shift += 7
		if i == MaxLen-1 {
			return 0, 0, errs.New(errs.KindCorrupt, "varint.Uvarint", "encoding exceeds 10 bytes")
		}
	}
	return 0, 0, errs.New(errs.KindCorrupt, "varint.Uvarint", "truncated encoding")
}

// Varint decodes a zigzag encoded signed value.
func Varint(src []byte) (int64, int, error) {
	v, n, err := Uvarint(src)
	if err != nil {
		return 0, 0, err
	}
	return Unzigzag(v), n, nil
}

// AppendBytes appends a length prefixed byte slice.
func AppendBytes(dst, b []byte) []byte {
	dst = AppendUvarint(dst, uint64(len(b)))
	return append(dst, b...)
}

// Bytes decodes a length prefixed byte slice. The returned slice aliases
// src, so callers that retain it past the lifetime of src must copy.
func Bytes(src []byte) ([]byte, int, error) {
	n, read, err := Uvarint(src)
	if err != nil {
		return nil, 0, err
	}
	end := read + int(n)
	if n > uint64(len(src)) || end > len(src) || end < read {
		return nil, 0, errs.New(errs.KindCorrupt, "varint.Bytes", "length prefix exceeds the buffer")
	}
	return src[read:end], end, nil
}

// AppendString appends a length prefixed string.
func AppendString(dst []byte, s string) []byte {
	dst = AppendUvarint(dst, uint64(len(s)))
	return append(dst, s...)
}

// String decodes a length prefixed string, copying it out of src.
func String(src []byte) (string, int, error) {
	b, n, err := Bytes(src)
	if err != nil {
		return "", 0, err
	}
	return string(b), n, nil
}
