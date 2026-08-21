package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"

	"github.com/nineteen1026-pixel/logspine/internal/clock"
	"github.com/nineteen1026-pixel/logspine/internal/errs"
	"github.com/nineteen1026-pixel/logspine/internal/health"
	"github.com/nineteen1026-pixel/logspine/internal/metrics"
	"github.com/nineteen1026-pixel/logspine/internal/record"
	"github.com/nineteen1026-pixel/logspine/internal/retention"
)

// fakeProvider is a deterministic, hand-written Provider used by every
// test in this package instead of a real engine.
type fakeProvider struct {
	order   []string
	streams map[string]StreamStats
	recs    map[string][]record.Record
	segs    map[string][]retention.SegmentInfo
	samples []metrics.Sample
	checks  []health.Check
	overall health.Status
}

func newFakeProvider() *fakeProvider {
	return &fakeProvider{
		streams: make(map[string]StreamStats),
		recs:    make(map[string][]record.Record),
		segs:    make(map[string][]retention.SegmentInfo),
	}
}

func (f *fakeProvider) addStream(st StreamStats) {
	f.order = append(f.order, st.Name)
	f.streams[st.Name] = st
}

func (f *fakeProvider) Streams() []StreamStats {
	out := make([]StreamStats, 0, len(f.order))
	for _, name := range f.order {
		out = append(out, f.streams[name])
	}
	return out
}

func (f *fakeProvider) Stream(name string) (StreamStats, bool) {
	st, ok := f.streams[name]
	return st, ok
}

func (f *fakeProvider) Records(stream string, offset uint64, limit int) ([]record.Record, error) {
	all, ok := f.recs[stream]
	if !ok {
		return nil, errs.New(errs.KindNotFound, "fakeProvider.Records", "unknown stream: "+stream)
	}
	if offset >= uint64(len(all)) {
		return nil, nil
	}
	end := int(offset) + limit
	if end > len(all) {
		end = len(all)
	}
	return record.CloneAll(all[offset:end]), nil
}

func (f *fakeProvider) Segments(stream string) ([]retention.SegmentInfo, error) {
	segs, ok := f.segs[stream]
	if !ok {
		return nil, errs.New(errs.KindNotFound, "fakeProvider.Segments", "unknown stream: "+stream)
	}
	return segs, nil
}

func (f *fakeProvider) Samples() []metrics.Sample { return f.samples }
func (f *fakeProvider) Checks() []health.Check    { return f.checks }
func (f *fakeProvider) Overall() health.Status    { return f.overall }

// newTestServer builds a Server around a fresh fakeProvider and a Manual
// clock parked at clock.Epoch, so every test sees the same timestamps.
func newTestServer(t *testing.T, p *fakeProvider) *Server {
	t.Helper()
	srv, err := New(Options{Provider: p, Clock: clock.NewManualEpoch(), Version: "test-version"})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return srv
}

func doRequest(srv *Server, method, target string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, nil)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	return rec
}

func TestNew_RejectsNilProvider(t *testing.T) {
	_, err := New(Options{})
	if errs.KindOf(err) != errs.KindInvalid {
		t.Fatalf("New(nil provider) kind = %v, want KindInvalid", errs.KindOf(err))
	}
}

func TestNew_DefaultsClockAndMaxRecords(t *testing.T) {
	p := newFakeProvider()
	srv, err := New(Options{Provider: p})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if srv.opts.Clock == nil {
		t.Fatal("Clock was not defaulted")
	}
	if srv.opts.MaxRecords != DefaultMaxRecords {
		t.Fatalf("MaxRecords = %d, want DefaultMaxRecords", srv.opts.MaxRecords)
	}
}

func TestRoutes_SortedAndComplete(t *testing.T) {
	srv := newTestServer(t, newFakeProvider())
	routes := srv.Routes()

	want := []string{
		"GET /", "GET /api/health", "GET /api/info", "GET /api/metrics",
		"GET /api/streams", "GET /api/streams/{name}",
		"GET /api/streams/{name}/records", "GET /api/streams/{name}/segments",
		"GET /robots.txt", "GET /ui/",
	}
	if len(routes) != len(want) {
		t.Fatalf("Routes() = %v, want %v", routes, want)
	}
	for i := range want {
		if routes[i] != want[i] {
			t.Fatalf("Routes()[%d] = %q, want %q", i, routes[i], want[i])
		}
	}
	if !sort.StringsAreSorted(routes) {
		t.Fatalf("Routes() is not sorted: %v", routes)
	}
}

func TestMethodNotAllowed(t *testing.T) {
	srv := newTestServer(t, newFakeProvider())
	for _, target := range []string{"/api/info", "/api/health", "/api/streams"} {
		for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete} {
			rec := doRequest(srv, method, target)
			if rec.Code != http.StatusMethodNotAllowed {
				t.Fatalf("%s %s = %d, want 405", method, target, rec.Code)
			}
			if got := rec.Header().Get("Allow"); got != "GET, HEAD" {
				t.Fatalf("%s %s Allow header = %q, want %q", method, target, got, "GET, HEAD")
			}
			var body errorEnvelope
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("decode body: %v", err)
			}
			if body.Error.Kind == "" {
				t.Fatalf("%s %s: empty error kind in body", method, target)
			}
		}
	}
}

func TestMethodGetAndHead_Allowed(t *testing.T) {
	srv := newTestServer(t, newFakeProvider())
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		rec := doRequest(srv, method, "/api/info")
		if rec.Code != http.StatusOK {
			t.Fatalf("%s /api/info = %d, want 200", method, rec.Code)
		}
	}
}

func TestStatusForKind(t *testing.T) {
	cases := []struct {
		kind errs.Kind
		want int
	}{
		{errs.KindNotFound, http.StatusNotFound},
		{errs.KindInvalid, http.StatusBadRequest},
		{errs.KindClosed, http.StatusServiceUnavailable},
		{errs.KindCorrupt, http.StatusInternalServerError},
		{errs.KindExhausted, http.StatusInternalServerError},
		{errs.KindConflict, http.StatusInternalServerError},
		{errs.KindUnknown, http.StatusInternalServerError},
	}
	for _, c := range cases {
		if got := statusForKind(c.kind); got != c.want {
			t.Errorf("statusForKind(%v) = %d, want %d", c.kind, got, c.want)
		}
	}
}

func TestWriteError_Envelope(t *testing.T) {
	rec := httptest.NewRecorder()
	writeError(rec, errs.New(errs.KindNotFound, "op", "missing thing"))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("code = %d, want 404", rec.Code)
	}
	var body errorEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Error.Kind != "not_found" {
		t.Fatalf("kind = %q, want not_found", body.Error.Kind)
	}
	if body.Error.Message == "" {
		t.Fatal("message is empty")
	}
}

func TestWriteError_UnwrappedErrorMapsToInternal(t *testing.T) {
	rec := httptest.NewRecorder()
	writeError(rec, errors.New("boom"))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("code = %d, want 500", rec.Code)
	}
}

func TestIndexPage(t *testing.T) {
	srv := newTestServer(t, newFakeProvider())
	rec := doRequest(srv, http.MethodGet, "/")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET / = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/html; charset=utf-8" {
		t.Fatalf("Content-Type = %q", ct)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "<title>logspine operations</title>") {
		t.Fatalf("index page missing expected title, body: %s", body)
	}
}
