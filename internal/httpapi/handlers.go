package httpapi

// handlers.go holds the handler and response view type for every route in
// api.go. Each handler only reads Server.opts.Provider and never mutates
// state, which is why this surface needs no auth layer of its own.

import (
	"encoding/base64"
	"net/http"
	"strconv"

	"github.com/nineteen1026-pixel/logspine/internal/clock"
	"github.com/nineteen1026-pixel/logspine/internal/errs"
	"github.com/nineteen1026-pixel/logspine/internal/health"
)

type infoResponse struct {
	Name         string   `json:"name"`
	Version      string   `json:"version"`
	Routes       []string `json:"routes"`
	TimeUnixNano int64    `json:"time_unix_nano"`
}

func (s *Server) handleInfo(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, infoResponse{
		Name:         "logspine",
		Version:      s.opts.Version,
		Routes:       s.Routes(),
		TimeUnixNano: clock.UnixNano(s.opts.Clock.Now()),
	})
}

// checkView spells out health.Check's Status as text instead of its raw
// severity int.
type checkView struct {
	Name       string `json:"name"`
	Status     string `json:"status"`
	Detail     string `json:"detail"`
	AtUnixNano int64  `json:"at_unix_nano"`
}
type healthResponse struct {
	Status string      `json:"status"`
	Checks []checkView `json:"checks"`
}

// handleHealth answers 503 only for Failed; Degraded still answers 200 so
// a load balancer probe keeps routing until the node calls itself failed.
func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	overall := s.opts.Provider.Overall()
	checks := s.opts.Provider.Checks()
	views := make([]checkView, len(checks))
	for i, c := range checks {
		views[i] = checkView{Name: c.Name, Status: c.Status.String(), Detail: c.Detail, AtUnixNano: c.AtUnixNano}
	}
	status := http.StatusOK
	if overall == health.StatusFailed {
		status = http.StatusServiceUnavailable
	}
	writeJSON(w, status, healthResponse{Status: overall.String(), Checks: views})
}

type sampleView struct {
	Name  string `json:"name"`
	Kind  string `json:"kind"`
	Value int64  `json:"value"`
}
type metricsResponse struct {
	Samples []sampleView `json:"samples"`
}

func (s *Server) handleMetrics(w http.ResponseWriter, r *http.Request) {
	samples := s.opts.Provider.Samples()
	views := make([]sampleView, len(samples))
	for i, sm := range samples {
		views[i] = sampleView{Name: sm.Name, Kind: sm.Kind, Value: sm.Value}
	}
	writeJSON(w, http.StatusOK, metricsResponse{Samples: views})
}

type streamsResponse struct {
	Streams []StreamStats `json:"streams"`
}

func (s *Server) handleStreams(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, streamsResponse{Streams: s.opts.Provider.Streams()})
}

func (s *Server) handleStream(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	stats, ok := s.opts.Provider.Stream(name)
	if !ok {
		writeError(w, errs.New(errs.KindNotFound, "httpapi.handleStream", "unknown stream: "+name))
		return
	}
	writeJSON(w, http.StatusOK, stats)
}

// segmentView mirrors retention.SegmentInfo with snake_case JSON tags.
type segmentView struct {
	BaseOffset      uint64 `json:"base_offset"`
	EndOffset       uint64 `json:"end_offset"`
	Bytes           int64  `json:"bytes"`
	CreatedUnixNano int64  `json:"created_unix_nano"`
	Sealed          bool   `json:"sealed"`
}
type segmentsResponse struct {
	Segments []segmentView `json:"segments"`
}

func (s *Server) handleStreamSegments(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	segs, err := s.opts.Provider.Segments(name)
	if err != nil {
		writeError(w, err)
		return
	}
	views := make([]segmentView, len(segs))
	for i, sg := range segs {
		views[i] = segmentView{
			BaseOffset: sg.BaseOffset, EndOffset: sg.EndOffset,
			Bytes: sg.Bytes, CreatedUnixNano: sg.CreatedUnixNano, Sealed: sg.Sealed,
		}
	}
	writeJSON(w, http.StatusOK, segmentsResponse{Segments: views})
}

// recordView carries Key/Value as named base64 fields, since a record's
// payload need not be valid UTF-8.
type recordView struct {
	Offset       uint64 `json:"offset"`
	Kind         string `json:"kind"`
	TimeUnixNano int64  `json:"time_unix_nano"`
	KeyBase64    string `json:"key_base64"`
	ValueBase64  string `json:"value_base64"`
}
type recordsResponse struct {
	Offset  uint64       `json:"offset"`
	Count   int          `json:"count"`
	Records []recordView `json:"records"`
}

// defaultRecordsLimit is the page size used when "limit" is omitted.
const defaultRecordsLimit = 50

func (s *Server) handleStreamRecords(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	offset, err := parseUintParam(r, "offset", 0)
	if err != nil {
		writeError(w, err)
		return
	}
	limit, err := parseLimitParam(r, defaultRecordsLimit, s.opts.MaxRecords)
	if err != nil {
		writeError(w, err)
		return
	}
	recs, err := s.opts.Provider.Records(name, offset, limit)
	if err != nil {
		writeError(w, err)
		return
	}
	views := make([]recordView, len(recs))
	for i, rec := range recs {
		views[i] = recordView{
			Offset: rec.Offset, Kind: rec.Kind.String(), TimeUnixNano: rec.TimeUnixNano,
			KeyBase64:   base64.StdEncoding.EncodeToString(rec.Key),
			ValueBase64: base64.StdEncoding.EncodeToString(rec.Value),
		}
	}
	writeJSON(w, http.StatusOK, recordsResponse{Offset: offset, Count: len(views), Records: views})
}

// parseUintParam reads an optional uint64 parameter; a malformed value is
// rejected rather than silently treated as def.
func parseUintParam(r *http.Request, name string, def uint64) (uint64, error) {
	raw := r.URL.Query().Get(name)
	if raw == "" {
		return def, nil
	}
	v, err := strconv.ParseUint(raw, 10, 64)
	if err != nil {
		return 0, errs.Wrapf(errs.KindInvalid, "httpapi.parseUintParam", err, "invalid %s parameter", name)
	}
	return v, nil
}

// parseLimitParam reads "limit". Exceeding max is a hard error rather than
// a silent clamp: truncating a page without saying so would let an
// operator believe a stream holds fewer records than it actually does.
func parseLimitParam(r *http.Request, def, max int) (int, error) {
	raw := r.URL.Query().Get("limit")
	if raw == "" {
		return def, nil
	}
	v, err := strconv.Atoi(raw)
	if err != nil || v <= 0 {
		return 0, errs.New(errs.KindInvalid, "httpapi.parseLimitParam", "limit must be a positive integer")
	}
	if v > max {
		return 0, errs.New(errs.KindInvalid, "httpapi.parseLimitParam", "limit exceeds the maximum allowed")
	}
	return v, nil
}
