package varint

import (
	"math"
	"testing"

	"github.com/nineteen1026-pixel/logspine/internal/errs"
)

func TestUvarintRoundTrip(t *testing.T) {
	values := []uint64{0, 1, 127, 128, 300, 16383, 16384, 1 << 20, math.MaxUint32, math.MaxUint64}
	for _, v := range values {
		buf := AppendUvarint(nil, v)
		if len(buf) != Len(v) {
			t.Fatalf("Len(%d) = %d, encoded %d bytes", v, Len(v), len(buf))
		}
		got, n, err := Uvarint(buf)
		if err != nil {
			t.Fatalf("Uvarint(%d): %v", v, err)
		}
		if got != v || n != len(buf) {
			t.Fatalf("Uvarint = (%d, %d), want (%d, %d)", got, n, v, len(buf))
		}
	}
}

func TestVarintRoundTrip(t *testing.T) {
	values := []int64{0, -1, 1, -64, 64, math.MinInt64, math.MaxInt64}
	for _, v := range values {
		buf := AppendVarint(nil, v)
		got, n, err := Varint(buf)
		if err != nil {
			t.Fatalf("Varint(%d): %v", v, err)
		}
		if got != v || n != len(buf) {
			t.Fatalf("Varint = (%d, %d), want (%d, %d)", got, n, v, len(buf))
		}
	}
	if Len(Zigzag(-1)) != 1 {
		t.Fatal("zigzag should keep small negatives short")
	}
}

func TestUvarintTruncated(t *testing.T) {
	buf := AppendUvarint(nil, 300)
	if _, _, err := Uvarint(buf[:1]); !errs.IsCorrupt(err) {
		t.Fatalf("truncated encoding: err = %v, want corrupt", err)
	}
	if _, _, err := Uvarint(nil); !errs.IsCorrupt(err) {
		t.Fatalf("empty input: err = %v, want corrupt", err)
	}
}

func TestUvarintOverflow(t *testing.T) {
	long := make([]byte, 0, MaxLen+1)
	for i := 0; i < MaxLen; i++ {
		long = append(long, 0x80)
	}
	long = append(long, 0x01)
	if _, _, err := Uvarint(long); !errs.IsCorrupt(err) {
		t.Fatalf("over long encoding: err = %v, want corrupt", err)
	}
	overflow := AppendUvarint(nil, math.MaxUint64)
	overflow[MaxLen-1] = 0x02
	if _, _, err := Uvarint(overflow); !errs.IsCorrupt(err) {
		t.Fatalf("overflowing tail byte: err = %v, want corrupt", err)
	}
}

func TestBytesRoundTrip(t *testing.T) {
	payload := []byte("segment-0000000042")
	buf := AppendBytes(nil, payload)
	got, n, err := Bytes(buf)
	if err != nil {
		t.Fatalf("Bytes: %v", err)
	}
	if string(got) != string(payload) || n != len(buf) {
		t.Fatalf("Bytes = (%q, %d), want (%q, %d)", got, n, payload, len(buf))
	}
	empty := AppendBytes(nil, nil)
	if got, n, err := Bytes(empty); err != nil || len(got) != 0 || n != 1 {
		t.Fatalf("empty payload = (%q, %d, %v)", got, n, err)
	}
}

func TestBytesRejectsOversizedPrefix(t *testing.T) {
	buf := AppendBytes(nil, []byte("abc"))
	if _, _, err := Bytes(buf[:2]); !errs.IsCorrupt(err) {
		t.Fatalf("short payload: err = %v, want corrupt", err)
	}
	huge := AppendUvarint(nil, math.MaxUint64)
	if _, _, err := Bytes(huge); !errs.IsCorrupt(err) {
		t.Fatalf("huge prefix: err = %v, want corrupt", err)
	}
}

func TestStringRoundTrip(t *testing.T) {
	buf := AppendString(nil, "orders")
	got, n, err := String(buf)
	if err != nil {
		t.Fatalf("String: %v", err)
	}
	if got != "orders" || n != len(buf) {
		t.Fatalf("String = (%q, %d)", got, n)
	}
	if _, _, err := String(buf[:1]); !errs.IsCorrupt(err) {
		t.Fatalf("truncated string: err = %v, want corrupt", err)
	}
}
