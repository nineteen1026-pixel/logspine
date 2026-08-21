package record

import (
	"bytes"
	"testing"

	"github.com/nineteen1026-pixel/logspine/internal/crc"
	"github.com/nineteen1026-pixel/logspine/internal/errs"
)

func sample() Record {
	return Record{
		Kind:         KindData,
		Offset:       1234,
		TimeUnixNano: 1704067200000000000,
		Key:          []byte("account-42"),
		Value:        []byte("balance=1700"),
	}
}

func TestEncodeDecodeRoundTrip(t *testing.T) {
	want := sample()
	buf, err := Encode(nil, want)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if len(buf) != EncodedLen(want) {
		t.Fatalf("EncodedLen = %d, encoded %d bytes", EncodedLen(want), len(buf))
	}
	got, n, err := Decode(buf)
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if n != len(buf) {
		t.Fatalf("Decode consumed %d of %d bytes", n, len(buf))
	}
	if got.Kind != want.Kind || got.Offset != want.Offset || got.TimeUnixNano != want.TimeUnixNano {
		t.Fatalf("header mismatch: %+v", got)
	}
	if !bytes.Equal(got.Key, want.Key) || !bytes.Equal(got.Value, want.Value) {
		t.Fatalf("payload mismatch: %+v", got)
	}
}

func TestEncodeRejectsInvalid(t *testing.T) {
	if _, err := Encode(nil, Record{Kind: Kind(0)}); !errs.IsInvalid(err) {
		t.Fatalf("err = %v, want invalid", err)
	}
}

func TestEncodeAppendsToExistingBuffer(t *testing.T) {
	prefix := []byte("keep-me")
	buf, err := Encode(prefix, sample())
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if !bytes.HasPrefix(buf, prefix) {
		t.Fatal("Encode overwrote the destination prefix")
	}
	if _, _, err := Decode(buf[len(prefix):]); err != nil {
		t.Fatalf("Decode after prefix: %v", err)
	}
}

func TestDecodeEmptyAndTruncated(t *testing.T) {
	if _, _, err := Decode(nil); errs.KindOf(err) != errs.KindExhausted {
		t.Fatalf("empty: err = %v, want exhausted", err)
	}
	buf, err := Encode(nil, sample())
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	for _, cut := range []int{1, 3, len(buf) - 1} {
		if _, _, err := Decode(buf[:cut]); errs.KindOf(err) != errs.KindExhausted {
			t.Fatalf("cut at %d: err = %v, want exhausted", cut, err)
		}
	}
	if _, _, err := Decode([]byte{0x00}); errs.KindOf(err) != errs.KindExhausted {
		t.Fatalf("zero length frame: err = %v, want exhausted", err)
	}
}

func TestDecodeDetectsCorruption(t *testing.T) {
	buf, err := Encode(nil, sample())
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	flipped := append([]byte(nil), buf...)
	flipped[len(flipped)-1] ^= 0xff
	if _, _, err := Decode(flipped); !errs.IsCorrupt(err) {
		t.Fatalf("flipped payload byte: err = %v, want corrupt", err)
	}

	badKind := append([]byte(nil), buf...)
	body := badKind[len(badKind)-len(buf)+0:]
	_ = body
	start := len(buf) - bodyLen(sample())
	badKind[start] = 0x7f
	fixChecksum(badKind, start)
	if _, _, err := Decode(badKind); !errs.IsCorrupt(err) {
		t.Fatalf("unknown kind: err = %v, want corrupt", err)
	}
}

// fixChecksum recomputes the frame checksum after a test mutates the body,
// so that the decoder reaches the field level checks instead of stopping at
// the checksum.
func fixChecksum(frame []byte, bodyStart int) {
	sum := crc.Compute(frame[bodyStart:])
	copy(frame[bodyStart-crc.Size:bodyStart], crc.Append(nil, sum))
}

func TestDecodeRejectsImplausibleLength(t *testing.T) {
	frame := []byte{0xff, 0xff, 0xff, 0xff, 0x7f}
	frame = append(frame, make([]byte, 8)...)
	if _, _, err := Decode(frame); !errs.IsCorrupt(err) {
		t.Fatalf("huge length prefix: err = %v, want corrupt", err)
	}
	if _, err := FrameLen(frame); !errs.IsCorrupt(err) {
		t.Fatalf("FrameLen: err = %v, want corrupt", err)
	}
}

func TestFrameLenMatchesDecode(t *testing.T) {
	buf, err := Encode(nil, sample())
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	got, err := FrameLen(buf)
	if err != nil {
		t.Fatalf("FrameLen: %v", err)
	}
	if got != len(buf) {
		t.Fatalf("FrameLen = %d, want %d", got, len(buf))
	}
	if _, err := FrameLen(nil); errs.KindOf(err) != errs.KindExhausted {
		t.Fatalf("FrameLen(nil): err = %v, want exhausted", err)
	}
}

func TestDecodeAllStopsAtTornTail(t *testing.T) {
	var buf []byte
	var err error
	for i := 0; i < 3; i++ {
		r := sample()
		r.Offset = uint64(i)
		buf, err = Encode(buf, r)
		if err != nil {
			t.Fatalf("Encode: %v", err)
		}
	}
	complete := len(buf)
	buf = append(buf, 0x40, 0x01, 0x02)

	got, consumed, err := DecodeAll(buf)
	if err != nil {
		t.Fatalf("DecodeAll: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("decoded %d records, want 3", len(got))
	}
	if consumed != complete {
		t.Fatalf("consumed %d bytes, want %d", consumed, complete)
	}
	for i, r := range got {
		if r.Offset != uint64(i) {
			t.Fatalf("record %d has offset %d", i, r.Offset)
		}
	}
}

func TestDecodeAllReportsCorruption(t *testing.T) {
	buf, err := Encode(nil, sample())
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	good := len(buf)
	second := sample()
	second.Offset = 2
	buf, err = Encode(buf, second)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	buf[len(buf)-1] ^= 0xff

	got, consumed, err := DecodeAll(buf)
	if !errs.IsCorrupt(err) {
		t.Fatalf("err = %v, want corrupt", err)
	}
	if len(got) != 1 || consumed != good {
		t.Fatalf("DecodeAll = (%d records, %d bytes)", len(got), consumed)
	}
}

func TestDecodedPayloadAliasesInput(t *testing.T) {
	buf, err := Encode(nil, sample())
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	got, _, err := Decode(buf)
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	// Clone is the documented way to keep a record past the read buffer.
	cloned := got.Clone()
	for i := range buf {
		buf[i] = 0
	}
	if cloned.KeyString() != "account-42" {
		t.Fatalf("clone did not survive buffer reuse: %q", cloned.KeyString())
	}
}

func TestEmptyKeyAndValueRoundTrip(t *testing.T) {
	r := Record{Kind: KindMarker, Offset: 7, TimeUnixNano: 1}
	buf, err := Encode(nil, r)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	got, n, err := Decode(buf)
	if err != nil || n != len(buf) {
		t.Fatalf("Decode = (%v, %d, %v)", got, n, err)
	}
	if got.Key != nil || got.Value != nil {
		t.Fatalf("empty fields decoded as %+v", got)
	}
}
