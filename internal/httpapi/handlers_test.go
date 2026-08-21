package httpapi

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/nineteen1026-pixel/logspine/internal/clock"
	"github.com/nineteen1026-pixel/logspine/internal/health"
	"github.com/nineteen1026-pixel/logspine/internal/metrics"
	"github.com/nineteen1026-pixel/logspine/internal/record"
	"github.com/nineteen1026-pixel/logspine/internal/retention"
)

func TestHandleInfo(t *testing.T) {
	p := newFakeProvider()
	srv := newTestServer(t, p)
	rec := doRequest(srv, http.MethodGet, "/api/info")
	if rec.Code != http.StatusOK {
		t.Fatalf("code = %d", rec.Code)
	}
	var got infoResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got.Name != "logspine" || got.Version != "test-version" {
		t.Fatalf("unexpected info: %+v", got)
	}
	if len(got.Routes) == 0 {
		t.Fatal("expected non-empty routes")
	}
	if got.TimeUnixNano != clock.UnixNano(clock.Epoch) {
		t.Fatalf("time_unix_nano = %d, want epoch", got.TimeUnixNano)
	}
}

func TestHandleHealth_StatusCodes(t *testing.T) {
	cases := []struct {
		overall  health.Status
		wantCode int
	}{
		{health.StatusHealthy, http.StatusOK},
		{health.StatusDegraded, http.StatusOK},
		{health.StatusFailed, http.StatusServiceUnavailable},
		{health.StatusUnknown, http.StatusOK},
	}
	for _, c := range cases {
		p := newFakeProvider()
		p.overall = c.overall
		p.checks = []health.Check{{Name: "wal", Status: c.overall, Detail: "d", AtUnixNano: 1}}
		srv := newTestServer(t, p)

		rec := doRequest(srv, http.MethodGet, "/api/health")
		if rec.Code != c.wantCode {
			t.Fatalf("overall=%v code = %d, want %d", c.overall, rec.Code, c.wantCode)
		}
		var got healthResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if got.Status != c.overall.String() {
			t.Fatalf("status = %q, want %q", got.Status, c.overall.String())
		}
		if len(got.Checks) != 1 || got.Checks[0].Name != "wal" {
			t.Fatalf("unexpected checks: %+v", got.Checks)
		}
	}
}

func TestHandleMetrics(t *testing.T) {
	p := newFakeProvider()
	p.samples = []metrics.Sample{{Name: "records.appended", Kind: "counter", Value: 42}}
	srv := newTestServer(t, p)

	rec := doRequest(srv, http.MethodGet, "/api/metrics")
	if rec.Code != http.StatusOK {
		t.Fatalf("code = %d", rec.Code)
	}
	var got metricsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(got.Samples) != 1 || got.Samples[0].Value != 42 {
		t.Fatalf("unexpected samples: %+v", got.Samples)
	}
}

func TestHandleStreams(t *testing.T) {
	p := newFakeProvider()
	p.addStream(StreamStats{Name: "orders", Records: 3})
	p.addStream(StreamStats{Name: "payments", Records: 7})
	srv := newTestServer(t, p)

	rec := doRequest(srv, http.MethodGet, "/api/streams")
	if rec.Code != http.StatusOK {
		t.Fatalf("code = %d", rec.Code)
	}
	var got streamsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(got.Streams) != 2 || got.Streams[0].Name != "orders" {
		t.Fatalf("unexpected streams: %+v", got.Streams)
	}
}

func TestHandleStream_OKAndNotFound(t *testing.T) {
	p := newFakeProvider()
	p.addStream(StreamStats{Name: "orders", Records: 3, HighWatermark: 9})
	srv := newTestServer(t, p)

	rec := doRequest(srv, http.MethodGet, "/api/streams/orders")
	if rec.Code != http.StatusOK {
		t.Fatalf("code = %d", rec.Code)
	}
	var got StreamStats
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got.Name != "orders" || got.HighWatermark != 9 {
		t.Fatalf("unexpected stream: %+v", got)
	}

	rec = doRequest(srv, http.MethodGet, "/api/streams/missing")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("code = %d, want 404", rec.Code)
	}
}

func TestHandleStreamSegments(t *testing.T) {
	p := newFakeProvider()
	p.segs["orders"] = []retention.SegmentInfo{
		{BaseOffset: 0, EndOffset: 10, Bytes: 1024, Sealed: true},
	}
	srv := newTestServer(t, p)

	rec := doRequest(srv, http.MethodGet, "/api/streams/orders/segments")
	if rec.Code != http.StatusOK {
		t.Fatalf("code = %d", rec.Code)
	}
	var got segmentsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(got.Segments) != 1 || got.Segments[0].EndOffset != 10 || !got.Segments[0].Sealed {
		t.Fatalf("unexpected segments: %+v", got.Segments)
	}

	rec = doRequest(srv, http.MethodGet, "/api/streams/missing/segments")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("code = %d, want 404", rec.Code)
	}
}

func TestHandleStreamRecords_OKWithBase64(t *testing.T) {
	c := clock.NewManualEpoch()
	p := newFakeProvider()
	r0 := record.New(c, []byte("k0"), []byte("v0"))
	r0.Offset = 0
	r1 := record.NewTombstone(c, []byte("k1"))
	r1.Offset = 1
	p.recs["orders"] = []record.Record{r0, r1}
	srv := newTestServer(t, p)

	rec := doRequest(srv, http.MethodGet, "/api/streams/orders/records?offset=0&limit=50")
	if rec.Code != http.StatusOK {
		t.Fatalf("code = %d, body=%s", rec.Code, rec.Body.String())
	}
	var got recordsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got.Count != 2 || len(got.Records) != 2 {
		t.Fatalf("unexpected records response: %+v", got)
	}
	if got.Records[0].Kind != "data" || got.Records[1].Kind != "tombstone" {
		t.Fatalf("unexpected kinds: %+v", got.Records)
	}
	wantKey := base64.StdEncoding.EncodeToString([]byte("k0"))
	if got.Records[0].KeyBase64 != wantKey {
		t.Fatalf("key_base64 = %q, want %q", got.Records[0].KeyBase64, wantKey)
	}
	wantValue := base64.StdEncoding.EncodeToString([]byte("v0"))
	if got.Records[0].ValueBase64 != wantValue {
		t.Fatalf("value_base64 = %q, want %q", got.Records[0].ValueBase64, wantValue)
	}
}

func TestHandleStreamRecords_DefaultAndCappedLimit(t *testing.T) {
	c := clock.NewManualEpoch()
	p := newFakeProvider()
	var recs []record.Record
	for i := 0; i < 300; i++ {
		rec := record.New(c, nil, nil)
		rec.Offset = uint64(i)
		recs = append(recs, rec)
	}
	p.recs["big"] = recs
	srv := newTestServer(t, p)

	rec := doRequest(srv, http.MethodGet, "/api/streams/big/records")
	var got recordsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got.Count != defaultRecordsLimit {
		t.Fatalf("count = %d, want default limit %d", got.Count, defaultRecordsLimit)
	}
}

func TestHandleStreamRecords_BadParams(t *testing.T) {
	p := newFakeProvider()
	p.recs["orders"] = nil
	srv := newTestServer(t, p)

	cases := []string{
		"/api/streams/orders/records?offset=not-a-number",
		"/api/streams/orders/records?limit=not-a-number",
		"/api/streams/orders/records?limit=0",
		"/api/streams/orders/records?limit=-1",
	}
	for _, target := range cases {
		rec := doRequest(srv, http.MethodGet, target)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s code = %d, want 400", target, rec.Code)
		}
	}
}

func TestHandleStreamRecords_LimitExceedsMax(t *testing.T) {
	p := newFakeProvider()
	p.recs["orders"] = nil
	srv, err := New(Options{Provider: p, Clock: clock.NewManualEpoch(), MaxRecords: 10})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	rec := doRequest(srv, http.MethodGet, "/api/streams/orders/records?limit=11")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("code = %d, want 400", rec.Code)
	}

	rec = doRequest(srv, http.MethodGet, "/api/streams/orders/records?limit=10")
	if rec.Code != http.StatusOK {
		t.Fatalf("limit == max should be accepted, code = %d", rec.Code)
	}
}

func TestHandleStreamRecords_UnknownStreamNotFound(t *testing.T) {
	srv := newTestServer(t, newFakeProvider())
	rec := doRequest(srv, http.MethodGet, "/api/streams/missing/records")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("code = %d, want 404", rec.Code)
	}
}

func TestUIAndRobots(t *testing.T) {
	srv := newTestServer(t, newFakeProvider())

	rec := doRequest(srv, http.MethodGet, "/ui/")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /ui/ = %d", rec.Code)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", got)
	}

	rec = doRequest(srv, http.MethodGet, "/robots.txt")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /robots.txt = %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "Disallow: /") {
		t.Fatalf("robots.txt body = %q", rec.Body.String())
	}
}
