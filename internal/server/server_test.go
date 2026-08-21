package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nineteen1026-pixel/logspine/internal/clock"
	"github.com/nineteen1026-pixel/logspine/internal/config"
	"github.com/nineteen1026-pixel/logspine/internal/errs"
	"github.com/nineteen1026-pixel/logspine/internal/fsutil"
	"github.com/nineteen1026-pixel/logspine/internal/health"
)

// testConfig returns a valid Config rooted at a fresh temporary directory,
// so every test starts from a configuration New would actually accept.
func testConfig(t *testing.T, streams ...string) config.Config {
	t.Helper()
	cfg := config.Default().WithDir(t.TempDir())
	// A concrete address keeps Config.Validate happy without ever being
	// bound: every test that listens does so through its own net.Listen
	// call on an OS assigned port instead of this string.
	cfg.Addr = "127.0.0.1:0"
	cfg.Streams = streams
	return cfg
}

func TestNewRejectsInvalidConfig(t *testing.T) {
	base := testConfig(t, "default")

	cases := []struct {
		name   string
		mutate func(config.Config) config.Config
	}{
		{"empty dir", func(c config.Config) config.Config { c.Dir = ""; return c }},
		{"empty streams", func(c config.Config) config.Config { c.Streams = nil; return c }},
		{"invalid stream name", func(c config.Config) config.Config { c.Streams = []string{"bad name!"}; return c }},
		{"duplicate stream name", func(c config.Config) config.Config { c.Streams = []string{"a", "a"}; return c }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := tc.mutate(base)
			srv, err := New(Options{Config: cfg, Clock: clock.NewManualEpoch()})
			if srv != nil {
				t.Fatalf("New(%s) returned a non-nil server alongside an error", tc.name)
			}
			if errs.KindOf(err) != errs.KindInvalid {
				t.Fatalf("New(%s) kind = %v, want KindInvalid", tc.name, errs.KindOf(err))
			}
		})
	}
}

func TestNewValidConfigExposesEverySurface(t *testing.T) {
	cfg := testConfig(t, "a", "b")
	srv, err := New(Options{Config: cfg, Clock: clock.NewManualEpoch()})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer srv.Close()

	if got := srv.Config().Dir; got != cfg.Dir {
		t.Fatalf("Config().Dir = %q, want %q", got, cfg.Dir)
	}
	if srv.Topics() == nil {
		t.Fatal("Topics() = nil")
	}
	if srv.Topics().Len() != 2 {
		t.Fatalf("Topics().Len() = %d, want 2", srv.Topics().Len())
	}
	if srv.Metrics() == nil {
		t.Fatal("Metrics() = nil")
	}
	if srv.Health() == nil {
		t.Fatal("Health() = nil")
	}
	if srv.Subscriptions() == nil {
		t.Fatal("Subscriptions() = nil")
	}
	if srv.Handler() == nil {
		t.Fatal("Handler() = nil")
	}
	if got := srv.Addr(); got != cfg.Addr {
		t.Fatalf("Addr() = %q, want %q", got, cfg.Addr)
	}
	if overall := srv.Health().Overall(); overall == health.StatusFailed {
		t.Fatalf("Health().Overall() = %v, want anything but failed right after New", overall)
	}
}

// serveJSON drives one request through srv's handler and decodes the
// response body into v, failing the test on a non-2xx status.
func serveJSON(t *testing.T, h http.Handler, method, target string, v any) *http.Response {
	t.Helper()
	req := httptest.NewRequest(method, target, nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	resp := rec.Result()
	if v != nil {
		if err := json.NewDecoder(resp.Body).Decode(v); err != nil {
			t.Fatalf("decoding response for %s %s: %v", method, target, err)
		}
	}
	return resp
}

func TestHandlerServesEveryReadEndpoint(t *testing.T) {
	cfg := testConfig(t, "events")
	srv, err := New(Options{Config: cfg, Clock: clock.NewManualEpoch(), Version: "test-version"})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer srv.Close()

	stream, ok := srv.Topics().Stream("events")
	if !ok {
		t.Fatal("stream events was not opened")
	}
	const wantRecords = 3
	var lastOffset uint64
	for i := 0; i < wantRecords; i++ {
		off, err := stream.Append([]byte("key"), []byte("value"))
		if err != nil {
			t.Fatalf("Append: %v", err)
		}
		lastOffset = off
	}
	// A fresh stream's high watermark trails NextOffset until quorum
	// promotes it; without this the records below stay invisible to Read.
	if err := stream.ObserveAck("tester", lastOffset+1); err != nil {
		t.Fatalf("ObserveAck: %v", err)
	}

	h := srv.Handler()

	var info struct {
		Name    string   `json:"name"`
		Version string   `json:"version"`
		Routes  []string `json:"routes"`
	}
	if resp := serveJSON(t, h, http.MethodGet, "/api/info", &info); resp.StatusCode != http.StatusOK {
		t.Fatalf("/api/info status = %d, want 200", resp.StatusCode)
	}
	if info.Name != "logspine" || info.Version != "test-version" || len(info.Routes) == 0 {
		t.Fatalf("/api/info = %+v, want name=logspine version=test-version with routes", info)
	}

	var healthResp struct {
		Status string `json:"status"`
		Checks []struct {
			Name   string `json:"name"`
			Status string `json:"status"`
		} `json:"checks"`
	}
	if resp := serveJSON(t, h, http.MethodGet, "/api/health", &healthResp); resp.StatusCode != http.StatusOK {
		t.Fatalf("/api/health status = %d, want 200", resp.StatusCode)
	}
	if healthResp.Status == "failed" || len(healthResp.Checks) == 0 {
		t.Fatalf("/api/health = %+v, want a non-failed status with checks", healthResp)
	}

	var streamsResp struct {
		Streams []struct {
			Name string `json:"name"`
		} `json:"streams"`
	}
	if resp := serveJSON(t, h, http.MethodGet, "/api/streams", &streamsResp); resp.StatusCode != http.StatusOK {
		t.Fatalf("/api/streams status = %d, want 200", resp.StatusCode)
	}
	if len(streamsResp.Streams) != 1 || streamsResp.Streams[0].Name != "events" {
		t.Fatalf("/api/streams = %+v, want one stream named events", streamsResp)
	}

	var recordsResp struct {
		Offset  uint64 `json:"offset"`
		Count   int    `json:"count"`
		Records []struct {
			Offset      uint64 `json:"offset"`
			Kind        string `json:"kind"`
			KeyBase64   string `json:"key_base64"`
			ValueBase64 string `json:"value_base64"`
		} `json:"records"`
	}
	target := "/api/streams/events/records?offset=0&limit=10"
	if resp := serveJSON(t, h, http.MethodGet, target, &recordsResp); resp.StatusCode != http.StatusOK {
		t.Fatalf("%s status = %d, want 200", target, resp.StatusCode)
	}
	if recordsResp.Offset != 0 || recordsResp.Count != wantRecords || len(recordsResp.Records) != wantRecords {
		t.Fatalf("%s = %+v, want offset=0 count=%d", target, recordsResp, wantRecords)
	}
	for _, rec := range recordsResp.Records {
		key, err := base64.StdEncoding.DecodeString(rec.KeyBase64)
		if err != nil {
			t.Fatalf("decoding key_base64: %v", err)
		}
		if string(key) != "key" {
			t.Fatalf("record key = %q, want %q", key, "key")
		}
	}
}

func TestHandlerRejectsNonGetMethods(t *testing.T) {
	cfg := testConfig(t, "s")
	srv, err := New(Options{Config: cfg, Clock: clock.NewManualEpoch()})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer srv.Close()

	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete} {
		req := httptest.NewRequest(method, "/api/streams", nil)
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s /api/streams = %d, want 405", method, rec.Code)
		}
	}
}

func TestServeRespondsAndShutdownStopsIt(t *testing.T) {
	cfg := testConfig(t, "s")
	srv, err := New(Options{Config: cfg, Clock: clock.NewManualEpoch()})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer srv.Close()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen: %v", err)
	}

	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.Serve(ln) }()

	url := "http://" + ln.Addr().String() + "/api/info"
	deadline := time.Now().Add(5 * time.Second)
	var reached bool
	for time.Now().Before(deadline) {
		resp, err := http.Get(url)
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				reached = true
				break
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !reached {
		t.Fatal("server never answered a request within the deadline")
	}

	if err := srv.Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}

	select {
	case err := <-serveErr:
		if err != nil {
			t.Fatalf("Serve returned %v after Shutdown, want nil", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve did not return after Shutdown")
	}
}

func TestCloseIsIdempotentAndRunOnceRejectsAfterClose(t *testing.T) {
	cfg := testConfig(t, "s")
	srv, err := New(Options{Config: cfg, Clock: clock.NewManualEpoch()})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	if err := srv.Close(); err != nil {
		t.Fatalf("first Close: %v", err)
	}
	if err := srv.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}

	if _, err := srv.RunOnce(); errs.KindOf(err) != errs.KindClosed {
		t.Fatalf("RunOnce after Close kind = %v, want KindClosed", errs.KindOf(err))
	}
}

// appendTornTail appends bytes onto path that look like the start of a
// frame but never complete one, the shape a crash mid write leaves behind.
func appendTornTail(t *testing.T, path string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, fsutil.FilePerm)
	if err != nil {
		t.Fatalf("open %s for append: %v", path, err)
	}
	defer f.Close()
	if _, err := f.Write([]byte{0x05, 0x01, 0x02}); err != nil {
		t.Fatalf("write torn tail: %v", err)
	}
}

func TestNewRecoversFromTornSegmentTail(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Default().WithDir(dir)
	cfg.Addr = "127.0.0.1:0"
	cfg.Streams = []string{"s1"}
	clk := clock.NewManualEpoch()

	srv1, err := New(Options{Config: cfg, Clock: clk})
	if err != nil {
		t.Fatalf("New (first run): %v", err)
	}
	stream1, ok := srv1.Topics().Stream("s1")
	if !ok {
		t.Fatal("stream s1 was not opened")
	}
	const wantRecords = 5
	var last uint64
	for i := 0; i < wantRecords; i++ {
		off, err := stream1.Append([]byte("k"), []byte("v"))
		if err != nil {
			t.Fatalf("Append: %v", err)
		}
		last = off
	}
	if err := stream1.ObserveAck("r", last+1); err != nil {
		t.Fatalf("ObserveAck: %v", err)
	}
	if err := srv1.Close(); err != nil {
		t.Fatalf("Close (first run): %v", err)
	}

	streamDir := cfg.StreamDir("s1")
	names, err := fsutil.ListSuffix(streamDir, fsutil.SegmentSuffix)
	if err != nil {
		t.Fatalf("ListSuffix: %v", err)
	}
	if len(names) == 0 {
		t.Fatal("no segment files were written by the first run")
	}
	appendTornTail(t, filepath.Join(streamDir, names[len(names)-1]))

	srv2, err := New(Options{Config: cfg, Clock: clk})
	if err != nil {
		t.Fatalf("New (second run) failed to recover from a torn tail: %v", err)
	}
	defer srv2.Close()

	check, ok := srv2.Health().Get("recovery")
	if !ok {
		t.Fatal("no recovery health check recorded after New")
	}
	if check.Status == health.StatusFailed {
		t.Fatalf("recovery check = %+v, want anything but failed", check)
	}

	stream2, ok := srv2.Topics().Stream("s1")
	if !ok {
		t.Fatal("stream s1 missing after recovery")
	}
	if got := stream2.Stats().Records; got != wantRecords {
		t.Fatalf("Records after recovery = %d, want %d (torn tail must be discarded, not counted)", got, wantRecords)
	}
}
