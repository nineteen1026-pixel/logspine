package record

import (
	"github.com/nineteen1026-pixel/logspine/internal/crc"
	"github.com/nineteen1026-pixel/logspine/internal/errs"
	"github.com/nineteen1026-pixel/logspine/internal/varint"
)

// The on disk frame is
//
//	[body length: uvarint][checksum: 4 bytes][body]
//
// and the body is
//
//	[kind: 1 byte][offset: uvarint][timestamp: zigzag varint]
//	[key: length prefixed][value: length prefixed]
//
// The length prefix sits outside the checksum on purpose: a reader has to
// know how many bytes to pull off the file before it can verify anything.
// A frame whose length prefix is damaged fails the checksum test, which is
// what makes torn tail detection work.

// MaxFrameLen bounds a complete encoded frame.
const MaxFrameLen = MaxKeyLen + MaxValueLen + 64

// EncodedLen reports the exact number of bytes Encode appends for r.
func EncodedLen(r Record) int {
	body := bodyLen(r)
	return varint.Len(uint64(body)) + crc.Size + body
}

func bodyLen(r Record) int {
	n := 1
	n += varint.Len(r.Offset)
	n += varint.Len(varint.Zigzag(r.TimeUnixNano))
	n += varint.Len(uint64(len(r.Key))) + len(r.Key)
	n += varint.Len(uint64(len(r.Value))) + len(r.Value)
	return n
}

// AppendBody appends the checksummed portion of the frame to dst.
func AppendBody(dst []byte, r Record) []byte {
	dst = append(dst, byte(r.Kind))
	dst = varint.AppendUvarint(dst, r.Offset)
	dst = varint.AppendVarint(dst, r.TimeUnixNano)
	dst = varint.AppendBytes(dst, r.Key)
	dst = varint.AppendBytes(dst, r.Value)
	return dst
}

// Encode appends the complete frame for r to dst and returns the extended
// slice. It validates r first, so a rejected record never reaches the file.
func Encode(dst []byte, r Record) ([]byte, error) {
	if err := r.Validate(); err != nil {
		return dst, err
	}
	body := AppendBody(make([]byte, 0, bodyLen(r)), r)
	dst = varint.AppendUvarint(dst, uint64(len(body)))
	dst = crc.Append(dst, crc.Compute(body))
	return append(dst, body...), nil
}

// Decode reads one frame from the front of src. It returns the record and
// the number of bytes consumed. A frame that is present but incomplete
// yields KindExhausted so that recovery can tell "nothing more was written"
// apart from "what was written is damaged".
func Decode(src []byte) (Record, int, error) {
	if len(src) == 0 {
		return Record{}, 0, errs.New(errs.KindExhausted, "record.Decode", "empty input")
	}
	bodyLen64, prefix, err := varint.Uvarint(src)
	if err != nil {
		return Record{}, 0, errs.Wrap(errs.KindExhausted, "record.Decode", err)
	}
	if bodyLen64 == 0 {
		return Record{}, 0, errs.New(errs.KindExhausted, "record.Decode", "zero length frame")
	}
	if bodyLen64 > uint64(MaxFrameLen) {
		return Record{}, 0, errs.New(errs.KindCorrupt, "record.Decode", "frame length exceeds the maximum")
	}
	body := int(bodyLen64)
	total := prefix + crc.Size + body
	if total > len(src) {
		return Record{}, 0, errs.New(errs.KindExhausted, "record.Decode", "frame extends past the buffer")
	}
	sum, err := crc.Read(src[prefix:])
	if err != nil {
		return Record{}, 0, err
	}
	payload := src[prefix+crc.Size : total]
	if err := crc.Verify(sum, payload); err != nil {
		return Record{}, 0, err
	}
	r, err := decodeBody(payload)
	if err != nil {
		return Record{}, 0, err
	}
	return r, total, nil
}

func decodeBody(body []byte) (Record, error) {
	var r Record
	r.Kind = Kind(body[0])
	if !r.Kind.Valid() {
		return Record{}, errs.New(errs.KindCorrupt, "record.Decode", "unknown record kind")
	}
	pos := 1

	offset, n, err := varint.Uvarint(body[pos:])
	if err != nil {
		return Record{}, errs.Wrap(errs.KindCorrupt, "record.Decode", err)
	}
	r.Offset = offset
	pos += n

	ts, n, err := varint.Varint(body[pos:])
	if err != nil {
		return Record{}, errs.Wrap(errs.KindCorrupt, "record.Decode", err)
	}
	r.TimeUnixNano = ts
	pos += n

	key, n, err := varint.Bytes(body[pos:])
	if err != nil {
		return Record{}, errs.Wrap(errs.KindCorrupt, "record.Decode", err)
	}
	if len(key) > 0 {
		r.Key = key
	}
	pos += n

	value, n, err := varint.Bytes(body[pos:])
	if err != nil {
		return Record{}, errs.Wrap(errs.KindCorrupt, "record.Decode", err)
	}
	if len(value) > 0 {
		r.Value = value
	}
	pos += n
	if pos != len(body) {
		return Record{}, errs.New(errs.KindCorrupt, "record.Decode", "trailing bytes after the value")
	}
	return r, nil
}

// FrameLen reports the length of the frame at the front of src without
// decoding the body. Callers use it to skip records cheaply.
func FrameLen(src []byte) (int, error) {
	bodyLen64, prefix, err := varint.Uvarint(src)
	if err != nil {
		return 0, errs.Wrap(errs.KindExhausted, "record.FrameLen", err)
	}
	if bodyLen64 == 0 || bodyLen64 > uint64(MaxFrameLen) {
		return 0, errs.New(errs.KindCorrupt, "record.FrameLen", "implausible frame length")
	}
	return prefix + crc.Size + int(bodyLen64), nil
}

// DecodeAll decodes every complete frame in src. It stops at the first
// incomplete frame and reports how many bytes were consumed, which is what
// recovery uses to truncate a torn tail.
func DecodeAll(src []byte) ([]Record, int, error) {
	var out []Record
	pos := 0
	for pos < len(src) {
		r, n, err := Decode(src[pos:])
		if err != nil {
			if errs.KindOf(err) == errs.KindExhausted {
				return out, pos, nil
			}
			return out, pos, err
		}
		out = append(out, r)
		pos += n
	}
	return out, pos, nil
}
