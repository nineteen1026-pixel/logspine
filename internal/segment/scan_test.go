package segment

import (
	"testing"

	"github.com/nineteen1026-pixel/logspine/internal/clock"
	"github.com/nineteen1026-pixel/logspine/internal/errs"
	"github.com/nineteen1026-pixel/logspine/internal/record"
)

func encodeSeq(t *testing.T, c clock.Clock, baseOffset uint64, n int) []byte {
	t.Helper()
	var buf []byte
	for i := 0; i < n; i++ {
		r := rec(c, baseOffset+uint64(i), "key", "value")
		frame, err := record.Encode(nil, r)
		if err != nil {
			t.Fatalf("record.Encode: %v", err)
		}
		buf = append(buf, frame...)
	}
	return buf
}

func TestScanCompleteFrames(t *testing.T) {
	c := clock.NewManualEpoch()
	data := encodeSeq(t, c, 10, 4)

	res, err := Scan(data, 10)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if res.Records != 4 || res.Torn {
		t.Fatalf("Scan() = %+v, want 4 complete records", res)
	}
	if res.Bytes != int64(len(data)) {
		t.Fatalf("Scan().Bytes = %d, want %d", res.Bytes, len(data))
	}
	if res.NextOffset != 14 {
		t.Fatalf("Scan().NextOffset = %d, want 14", res.NextOffset)
	}
}

func TestScanTornTail(t *testing.T) {
	c := clock.NewManualEpoch()
	data := encodeSeq(t, c, 0, 3)
	torn := append(data, 0x05, 0x01, 0x02) // a length prefix promising more than is present

	res, err := Scan(torn, 0)
	if err != nil {
		t.Fatalf("Scan on a torn tail must not error, got %v", err)
	}
	if !res.Torn {
		t.Fatalf("Scan did not flag the torn tail: %+v", res)
	}
	if res.Records != 3 {
		t.Fatalf("Scan().Records = %d, want 3", res.Records)
	}
	if res.Bytes != int64(len(data)) {
		t.Fatalf("Scan().Bytes = %d, want %d", res.Bytes, len(data))
	}
}

func TestScanEmptyInput(t *testing.T) {
	res, err := Scan(nil, 42)
	if err != nil {
		t.Fatalf("Scan(nil, ...): %v", err)
	}
	if res.Records != 0 || res.Torn || res.NextOffset != 42 {
		t.Fatalf("Scan(nil, 42) = %+v", res)
	}
}

func TestScanRejectsOutOfSequenceOffset(t *testing.T) {
	c := clock.NewManualEpoch()
	// Encode a frame whose Offset does not match baseOffset.
	r := rec(c, 5, "key", "value")
	frame, err := record.Encode(nil, r)
	if err != nil {
		t.Fatalf("record.Encode: %v", err)
	}
	if _, err := Scan(frame, 0); errs.KindOf(err) != errs.KindCorrupt {
		t.Fatalf("Scan of an out of sequence offset returned kind %v, want KindCorrupt", errs.KindOf(err))
	}
}

func TestScanRejectsCorruptFrame(t *testing.T) {
	c := clock.NewManualEpoch()
	data := encodeSeq(t, c, 0, 2)
	corrupt := append([]byte(nil), data...)
	corrupt[len(corrupt)-1] ^= 0xff // flip a byte inside the second frame's payload

	res, err := Scan(corrupt, 0)
	if errs.KindOf(err) != errs.KindCorrupt {
		t.Fatalf("Scan of a corrupt frame returned kind %v, want KindCorrupt", errs.KindOf(err))
	}
	if res.Records != 1 {
		t.Fatalf("Scan().Records on partial corruption = %d, want 1 (the frame before the damage)", res.Records)
	}
}
