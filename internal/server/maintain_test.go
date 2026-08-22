package server

import (
	"testing"
	"time"

	"github.com/nineteen1026-pixel/logspine/internal/clock"
	"github.com/nineteen1026-pixel/logspine/internal/config"
	"github.com/nineteen1026-pixel/logspine/internal/health"
)

func TestRunOnceReportMatchesTopicStats(t *testing.T) {
	cfg := testConfig(t, "a", "b")
	srv, err := New(Options{Config: cfg, Clock: clock.NewManualEpoch()})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer srv.Close()

	streamA, _ := srv.Topics().Stream("a")
	streamB, _ := srv.Topics().Stream("b")
	for i := 0; i < 3; i++ {
		if _, err := streamA.Append([]byte("k"), []byte("v")); err != nil {
			t.Fatalf("append a: %v", err)
		}
	}
	for i := 0; i < 2; i++ {
		if _, err := streamB.Append([]byte("k"), []byte("v")); err != nil {
			t.Fatalf("append b: %v", err)
		}
	}

	report, err := srv.RunOnce()
	if err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	if report.Streams != 2 {
		t.Fatalf("Streams = %d, want 2", report.Streams)
	}

	var wantRecords int
	var wantBytes int64
	for _, st := range srv.Topics().Stats() {
		wantRecords += st.Records
		wantBytes += st.Bytes
	}
	if report.Records != wantRecords {
		t.Fatalf("Records = %d, want %d (sum of Topics().Stats())", report.Records, wantRecords)
	}
	if report.Bytes != wantBytes {
		t.Fatalf("Bytes = %d, want %d (sum of Topics().Stats())", report.Bytes, wantBytes)
	}
	if report.Status != srv.Health().Overall() {
		t.Fatalf("Status = %v, want %v (Health().Overall())", report.Status, srv.Health().Overall())
	}
}

func TestRunOnceUpdatesMaintenanceMetrics(t *testing.T) {
	cfg := testConfig(t, "a")
	srv, err := New(Options{Config: cfg, Clock: clock.NewManualEpoch()})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer srv.Close()

	if _, err := srv.RunOnce(); err != nil {
		t.Fatalf("RunOnce (1st): %v", err)
	}
	if _, err := srv.RunOnce(); err != nil {
		t.Fatalf("RunOnce (2nd): %v", err)
	}

	if got := srv.Metrics().Counter("server.maintenance_passes").Value(); got != 2 {
		t.Fatalf("server.maintenance_passes = %d, want 2 after two RunOnce calls", got)
	}
	if got := srv.Metrics().Gauge("server.streams").Value(); got != 1 {
		t.Fatalf("server.streams gauge = %d, want 1", got)
	}
}

func TestWatermarkCheckReflectsAckLag(t *testing.T) {
	cfg := testConfig(t, "a")
	srv, err := New(Options{Config: cfg, Clock: clock.NewManualEpoch()})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer srv.Close()

	stream, ok := srv.Topics().Stream("a")
	if !ok {
		t.Fatal("stream a was not opened")
	}
	var last uint64
	for i := 0; i < 3; i++ {
		off, err := stream.Append([]byte("k"), []byte("v"))
		if err != nil {
			t.Fatalf("Append: %v", err)
		}
		last = off
	}

	if _, err := srv.RunOnce(); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	check, ok := srv.Health().Get("watermark")
	if !ok {
		t.Fatal("no watermark check recorded")
	}
	if check.Status != health.StatusDegraded {
		t.Fatalf("watermark status = %v, want degraded while records are unacknowledged", check.Status)
	}

	if err := stream.ObserveAck("r", last+1); err != nil {
		t.Fatalf("ObserveAck: %v", err)
	}
	if _, err := srv.RunOnce(); err != nil {
		t.Fatalf("RunOnce after ack: %v", err)
	}
	check, ok = srv.Health().Get("watermark")
	if !ok {
		t.Fatal("no watermark check recorded after ack")
	}
	if check.Status != health.StatusHealthy {
		t.Fatalf("watermark status = %v, want healthy once every record is acknowledged", check.Status)
	}
}

func TestRunOnceEnforcesRetentionAndAdvancesStartOffset(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Default().WithDir(dir)
	cfg.Addr = "127.0.0.1:0"
	cfg.Streams = []string{"a"}
	// A small segment size forces frequent rolls, and a tiny retention
	// budget makes every rolled, fully acknowledged segment eligible for
	// deletion; this mirrors the shape internal/topic's own tests use.
	cfg.SegmentMaxBytes = 48
	cfg.IndexInterval = 64
	cfg.RetentionMaxBytes = 1
	cfg.RetentionMaxSegments = 2
	cfg.RetentionMinSegments = 1
	cfg.MinAcks = 1

	srv, err := New(Options{Config: cfg, Clock: clock.NewManualEpoch()})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer srv.Close()

	stream, ok := srv.Topics().Stream("a")
	if !ok {
		t.Fatal("stream a was not opened")
	}
	var last uint64
	for i := 0; i < 12; i++ {
		off, err := stream.Append([]byte("k"), []byte("v"))
		if err != nil {
			t.Fatalf("Append: %v", err)
		}
		last = off
	}
	if err := stream.ObserveAck("r", last+1); err != nil {
		t.Fatalf("ObserveAck: %v", err)
	}

	var before uint64
	for _, st := range srv.Topics().Stats() {
		if st.Name == "a" {
			before = st.StartOffset
		}
	}

	report, err := srv.RunOnce()
	if err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	if report.SegmentsDeleted <= 0 {
		t.Fatalf("SegmentsDeleted = %d, want > 0", report.SegmentsDeleted)
	}

	var after uint64
	for _, st := range srv.Topics().Stats() {
		if st.Name == "a" {
			after = st.StartOffset
		}
	}
	if after <= before {
		t.Fatalf("StartOffset = %d, want it to have advanced past %d after retention ran", after, before)
	}
}

func TestMaintainRunsUntilStoppedAndReturnsPassCount(t *testing.T) {
	cfg := testConfig(t, "a")
	srv, err := New(Options{Config: cfg, Clock: clock.NewManualEpoch()})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer srv.Close()

	stop := make(chan struct{})
	done := make(chan int, 1)
	go func() { done <- srv.Maintain(5*time.Millisecond, stop) }()

	counter := srv.Metrics().Counter("server.maintenance_passes")
	deadline := time.Now().Add(5 * time.Second)
	for counter.Value() == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if counter.Value() == 0 {
		t.Fatal("server.maintenance_passes never increased before the deadline")
	}
	close(stop)

	select {
	case passes := <-done:
		if passes < 1 {
			t.Fatalf("Maintain returned %d passes, want >= 1", passes)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Maintain did not return after stop was closed")
	}
}
