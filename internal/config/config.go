// Package config describes the engine's tunables as parsed, validated data.
package config

import (
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nineteen1026-pixel/logspine/internal/errs"
)

// Config holds every knob the storage engine exposes to its host process.
type Config struct {
	Dir                  string
	Addr                 string
	SegmentMaxBytes      int64
	IndexInterval        int64
	FlushMaxBytes        int64
	FlushMaxRecords      int
	FlushInterval        time.Duration
	RetentionMaxBytes    int64
	RetentionMaxAge      time.Duration
	RetentionMaxSegments int
	RetentionMinSegments int
	BatchMaxRecords      int
	BatchMaxBytes        int64
	BatchMaxDelay        time.Duration
	SubscribeBuffer      int
	MinAcks              int
	Streams              []string
}

// Default is a single "default" stream with every retention rule off.
func Default() Config {
	return Config{
		Dir:                  "data",
		Addr:                 "127.0.0.1:8717",
		SegmentMaxBytes:      4 << 20,
		IndexInterval:        4096,
		FlushMaxBytes:        1 << 20,
		FlushMaxRecords:      500,
		FlushInterval:        200 * time.Millisecond,
		RetentionMinSegments: 1,
		BatchMaxRecords:      500,
		BatchMaxBytes:        1 << 20,
		BatchMaxDelay:        10 * time.Millisecond,
		SubscribeBuffer:      256,
		MinAcks:              1,
		Streams:              []string{"default"},
	}
}

// WithDir returns a copy of c rooted at dir.
func (c Config) WithDir(dir string) Config { c.Dir = dir; return c }

// StreamDir returns the on-disk directory for stream, relative to Dir.
func (c Config) StreamDir(stream string) string { return path.Join(c.Dir, stream) }

// HasStream reports whether name is one of the configured Streams.
func (c Config) HasStream(name string) bool { return slices.Contains(c.Streams, name) }

func validStreamName(name string) bool {
	if len(name) == 0 || len(name) > 64 {
		return false
	}
	bad := func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_')
	}
	return strings.IndexFunc(name, bad) < 0
}

// field binds a key to the closures String, Parse and Validate use; raw is
// nil for the string/streams fields, and zeroAllowed lets a number be 0.
type field struct {
	key         string
	zeroAllowed bool
	get         func(Config) string
	set         func(*Config, string) error
	raw         func(Config) int64
}

var numField = func(key string, zeroAllowed bool, at func(*Config) *int64) field {
	return field{key, zeroAllowed, func(c Config) string { return strconv.FormatInt(*at(&c), 10) }, func(c *Config, v string) error { n, err := strconv.ParseInt(v, 10, 64); *at(c) = n; return err }, func(c Config) int64 { return *at(&c) }}
}
var intField = func(key string, zeroAllowed bool, at func(*Config) *int) field {
	return field{key, zeroAllowed, func(c Config) string { return strconv.Itoa(*at(&c)) }, func(c *Config, v string) error { n, err := strconv.ParseInt(v, 10, 64); *at(c) = int(n); return err }, func(c Config) int64 { return int64(*at(&c)) }}
}
var durField = func(key string, zeroAllowed bool, at func(*Config) *time.Duration) field {
	return field{key, zeroAllowed, func(c Config) string { return at(&c).String() }, func(c *Config, v string) error { d, err := time.ParseDuration(v); *at(c) = d; return err }, func(c Config) int64 { return int64(*at(&c)) }}
}
var strField = func(key string, at func(*Config) *string) field {
	return field{key, true, func(c Config) string { return *at(&c) }, func(c *Config, v string) error { *at(c) = v; return nil }, nil}
}

var fields = []field{
	strField("dir", func(c *Config) *string { return &c.Dir }),
	strField("addr", func(c *Config) *string { return &c.Addr }),
	numField("segment_max_bytes", false, func(c *Config) *int64 { return &c.SegmentMaxBytes }),
	numField("index_interval", false, func(c *Config) *int64 { return &c.IndexInterval }),
	numField("flush_max_bytes", false, func(c *Config) *int64 { return &c.FlushMaxBytes }),
	intField("flush_max_records", false, func(c *Config) *int { return &c.FlushMaxRecords }),
	durField("flush_interval", false, func(c *Config) *time.Duration { return &c.FlushInterval }),
	numField("retention_max_bytes", true, func(c *Config) *int64 { return &c.RetentionMaxBytes }),
	durField("retention_max_age", true, func(c *Config) *time.Duration { return &c.RetentionMaxAge }),
	intField("retention_max_segments", true, func(c *Config) *int { return &c.RetentionMaxSegments }),
	intField("retention_min_segments", false, func(c *Config) *int { return &c.RetentionMinSegments }),
	intField("batch_max_records", false, func(c *Config) *int { return &c.BatchMaxRecords }),
	numField("batch_max_bytes", false, func(c *Config) *int64 { return &c.BatchMaxBytes }),
	durField("batch_max_delay", false, func(c *Config) *time.Duration { return &c.BatchMaxDelay }),
	intField("subscribe_buffer", false, func(c *Config) *int { return &c.SubscribeBuffer }),
	intField("min_acks", false, func(c *Config) *int { return &c.MinAcks }),
	{"streams", true, func(c Config) string { return strings.Join(c.Streams, ",") }, func(c *Config, v string) error { c.Streams = splitStreams(v); return nil }, nil},
}

// Validate reports the first empty, out of range or invalid field in c.
func (c Config) Validate() error {
	const op = "config.Validate"
	for _, fl := range fields {
		if fl.raw != nil {
			if n := fl.raw(c); n < 0 || (n == 0 && !fl.zeroAllowed) {
				if fl.zeroAllowed {
					return errs.New(errs.KindInvalid, op, fl.key+" must not be negative")
				}
				return errs.New(errs.KindInvalid, op, fl.key+" must be greater than zero")
			}
		} else if fl.get(c) == "" {
			return errs.New(errs.KindInvalid, op, fl.key+" must not be empty")
		}
	}
	seen := make(map[string]bool, len(c.Streams))
	for _, s := range c.Streams {
		if !validStreamName(s) || seen[s] {
			return errs.New(errs.KindInvalid, op, fmt.Sprintf("stream name %q is invalid or duplicated", s))
		}
		seen[s] = true
	}
	return nil
}

// String renders c as "key=value" pairs in a fixed order, for logs and tests.
func (c Config) String() string {
	pairs := make([]string, len(fields))
	for i, fl := range fields {
		pairs[i] = fl.key + "=" + fl.get(c)
	}
	return strings.Join(pairs, " ")
}

// Parse applies "key=value" pairs on Default; a bad key or value is KindInvalid.
func Parse(pairs []string) (Config, error) {
	c := Default()
	const op = "config.Parse"
	for _, pair := range pairs {
		key, value, ok := strings.Cut(pair, "=")
		if !ok {
			return Config{}, errs.New(errs.KindInvalid, op, fmt.Sprintf("malformed entry %q, expected key=value", pair))
		}
		i := slices.IndexFunc(fields, func(fl field) bool { return fl.key == key })
		if i < 0 {
			return Config{}, errs.New(errs.KindInvalid, op, fmt.Sprintf("unknown key %q", key))
		}
		if err := fields[i].set(&c, value); err != nil {
			return Config{}, errs.Wrapf(errs.KindInvalid, op, err, "key %q value %q", key, value)
		}
	}
	return c, nil
}

func splitStreams(v string) []string {
	var out []string
	for _, p := range strings.Split(v, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
