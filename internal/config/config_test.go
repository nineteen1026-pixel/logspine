package config

import (
	"strings"
	"testing"
	"time"

	"github.com/nineteen1026-pixel/logspine/internal/errs"
)

func TestDefaultIsValid(t *testing.T) {
	if err := Default().Validate(); err != nil {
		t.Fatalf("Default().Validate() = %v", err)
	}
}

func TestDefaultFields(t *testing.T) {
	d := Default()
	if d.Dir != "data" || d.Addr != "127.0.0.1:8717" {
		t.Fatalf("unexpected Dir/Addr: %q %q", d.Dir, d.Addr)
	}
	if d.SegmentMaxBytes != 4<<20 || d.IndexInterval != 4096 {
		t.Fatalf("unexpected segment defaults: %d %d", d.SegmentMaxBytes, d.IndexInterval)
	}
	if len(d.Streams) != 1 || d.Streams[0] != "default" {
		t.Fatalf("unexpected default streams: %v", d.Streams)
	}
}

func TestWithDirAndStreamDir(t *testing.T) {
	c := Default().WithDir("/var/lib/logspine")
	if c.Dir != "/var/lib/logspine" {
		t.Fatalf("WithDir did not update Dir: %q", c.Dir)
	}
	if got, want := c.StreamDir("orders"), "/var/lib/logspine/orders"; got != want {
		t.Fatalf("StreamDir() = %q, want %q", got, want)
	}
}

func TestHasStream(t *testing.T) {
	c := Default()
	if !c.HasStream("default") {
		t.Fatal("HasStream(\"default\") should be true")
	}
	if c.HasStream("missing") {
		t.Fatal("HasStream(\"missing\") should be false")
	}
}

func TestValidateRejectsEmptyDirAndAddr(t *testing.T) {
	c := Default().WithDir("")
	if errs.KindOf(c.Validate()) != errs.KindInvalid {
		t.Fatalf("empty dir kind = %v, want KindInvalid", errs.KindOf(c.Validate()))
	}
	c = Default()
	c.Addr = ""
	if errs.KindOf(c.Validate()) != errs.KindInvalid {
		t.Fatalf("empty addr kind = %v, want KindInvalid", errs.KindOf(c.Validate()))
	}
}

func TestValidateRejectsNonPositiveNumbers(t *testing.T) {
	cases := []func(*Config){
		func(c *Config) { c.SegmentMaxBytes = 0 },
		func(c *Config) { c.IndexInterval = -1 },
		func(c *Config) { c.FlushMaxBytes = 0 },
		func(c *Config) { c.FlushMaxRecords = 0 },
		func(c *Config) { c.FlushInterval = 0 },
		func(c *Config) { c.RetentionMinSegments = 0 },
		func(c *Config) { c.BatchMaxRecords = 0 },
		func(c *Config) { c.BatchMaxBytes = 0 },
		func(c *Config) { c.BatchMaxDelay = 0 },
		func(c *Config) { c.SubscribeBuffer = 0 },
		func(c *Config) { c.MinAcks = 0 },
	}
	for i, mutate := range cases {
		c := Default()
		mutate(&c)
		if errs.KindOf(c.Validate()) != errs.KindInvalid {
			t.Fatalf("case %d: kind = %v, want KindInvalid", i, errs.KindOf(c.Validate()))
		}
	}
}

func TestValidateAllowsZeroRetention(t *testing.T) {
	c := Default()
	c.RetentionMaxBytes = 0
	c.RetentionMaxAge = 0
	c.RetentionMaxSegments = 0
	if err := c.Validate(); err != nil {
		t.Fatalf("zero retention should be valid: %v", err)
	}
}

func TestValidateRejectsNegativeRetention(t *testing.T) {
	c := Default()
	c.RetentionMaxBytes = -1
	if errs.KindOf(c.Validate()) != errs.KindInvalid {
		t.Fatal("negative retention_max_bytes should be invalid")
	}
	c = Default()
	c.RetentionMaxSegments = -1
	if errs.KindOf(c.Validate()) != errs.KindInvalid {
		t.Fatal("negative retention_max_segments should be invalid")
	}
}

func TestValidateStreams(t *testing.T) {
	c := Default()
	c.Streams = nil
	if errs.KindOf(c.Validate()) != errs.KindInvalid {
		t.Fatal("empty Streams should be invalid")
	}
	c.Streams = []string{"a", "a"}
	if errs.KindOf(c.Validate()) != errs.KindInvalid {
		t.Fatal("duplicated stream name should be invalid")
	}
	c.Streams = []string{"has/slash"}
	if errs.KindOf(c.Validate()) != errs.KindInvalid {
		t.Fatal("stream name with a slash should be invalid")
	}
	c.Streams = []string{""}
	if errs.KindOf(c.Validate()) != errs.KindInvalid {
		t.Fatal("empty stream name should be invalid")
	}
	c.Streams = []string{strings.Repeat("a", 65)}
	if errs.KindOf(c.Validate()) != errs.KindInvalid {
		t.Fatal("stream name longer than 64 bytes should be invalid")
	}
	c.Streams = []string{"orders-1", "orders_2"}
	if err := c.Validate(); err != nil {
		t.Fatalf("valid stream names rejected: %v", err)
	}
}

func TestStringIsStable(t *testing.T) {
	a := Default().String()
	b := Default().String()
	if a != b {
		t.Fatalf("String() is not stable: %q vs %q", a, b)
	}
	if !strings.Contains(a, "dir=data") || !strings.Contains(a, "streams=default") {
		t.Fatalf("String() missing expected fields: %q", a)
	}
}

func TestParseOverridesDefaults(t *testing.T) {
	c, err := Parse([]string{
		"dir=/tmp/logspine",
		"segment_max_bytes=1048576",
		"flush_interval=50ms",
		"streams=a,b, c",
		"min_acks=2",
	})
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if c.Dir != "/tmp/logspine" {
		t.Fatalf("Dir = %q", c.Dir)
	}
	if c.SegmentMaxBytes != 1048576 {
		t.Fatalf("SegmentMaxBytes = %d", c.SegmentMaxBytes)
	}
	if c.FlushInterval != 50*time.Millisecond {
		t.Fatalf("FlushInterval = %v", c.FlushInterval)
	}
	if want := []string{"a", "b", "c"}; !equalStrings(c.Streams, want) {
		t.Fatalf("Streams = %v, want %v", c.Streams, want)
	}
	if c.MinAcks != 2 {
		t.Fatalf("MinAcks = %d", c.MinAcks)
	}
	if c.Addr != Default().Addr {
		t.Fatalf("unset field Addr changed: %q", c.Addr)
	}
}

func TestParseRejectsUnknownKey(t *testing.T) {
	if _, err := Parse([]string{"nope=1"}); errs.KindOf(err) != errs.KindInvalid {
		t.Fatalf("unknown key kind = %v, want KindInvalid", errs.KindOf(err))
	}
}

func TestParseRejectsBadValue(t *testing.T) {
	if _, err := Parse([]string{"segment_max_bytes=not-a-number"}); errs.KindOf(err) != errs.KindInvalid {
		t.Fatalf("bad value kind = %v, want KindInvalid", errs.KindOf(err))
	}
	if _, err := Parse([]string{"flush_interval=nope"}); errs.KindOf(err) != errs.KindInvalid {
		t.Fatalf("bad duration kind = %v, want KindInvalid", errs.KindOf(err))
	}
}

func TestParseRejectsMalformedPair(t *testing.T) {
	if _, err := Parse([]string{"no-equals-sign"}); errs.KindOf(err) != errs.KindInvalid {
		t.Fatalf("malformed pair kind = %v, want KindInvalid", errs.KindOf(err))
	}
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
