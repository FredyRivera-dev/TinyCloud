package api

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"tinycloud/backend/internal/metrics"
)

func discardServerLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func scrapeMetrics(t *testing.T, m *metrics.Metrics) string {
	t.Helper()
	rec := httptest.NewRecorder()
	m.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("metrics scrape status = %d", rec.Code)
	}
	return rec.Body.String()
}

func TestMetricsEndpointIsUnauthenticated(t *testing.T) {
	m := metrics.New("api", "1.2.3")
	s := &Server{logger: discardServerLogger(), metrics: m}
	s.routes()
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("/metrics status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, `tinycloud_build_info{component="api",version="1.2.3"} 1`) {
		t.Fatalf("metrics response missing build info: %s", body)
	}
	if !strings.Contains(body, "go_goroutines") {
		t.Fatalf("metrics response missing Go collector: %s", body)
	}

	// The dashboard endpoint exposes the same data but stays admin-only.
	adminRec := httptest.NewRecorder()
	s.Handler().ServeHTTP(adminRec, httptest.NewRequest(http.MethodGet, "/admin/stats/metrics", nil))
	if adminRec.Code != http.StatusUnauthorized {
		t.Fatalf("/admin/stats/metrics unauthenticated status = %d, want 401", adminRec.Code)
	}
}

func TestStatsMetricsHandlerReturnsSnapshot(t *testing.T) {
	m := metrics.New("api", "1.2.3")
	s := &Server{logger: discardServerLogger(), metrics: m}
	rec := httptest.NewRecorder()
	s.handleStatsMetrics(rec, httptest.NewRequest(http.MethodGet, "/admin/stats/metrics", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("stats metrics status = %d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		`"captured_at"`,
		`"version":"1.2.3"`,
		`"http_routes":[]`,
		`"configured":false`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("stats metrics response missing %q: %s", want, body)
		}
	}
}

func TestRequestLoggerLabelsByServeMuxPattern(t *testing.T) {
	m := metrics.New("api", "test")
	mux := http.NewServeMux()
	mux.HandleFunc("GET /projects/{projectID}/items/{itemID}", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	s := &Server{logger: discardServerLogger(), metrics: m, mux: mux}
	handler := s.requestLogger(mux)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/projects/project-123/items/item-456", nil))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204", rec.Code)
	}

	body := scrapeMetrics(t, m)
	if !strings.Contains(body, `tinycloud_http_requests_total{method="GET",route="/projects/{projectID}/items/{itemID}",status="204"} 1`) {
		t.Fatalf("metric not labeled by route pattern:\n%s", body)
	}
	if strings.Contains(body, "project-123") || strings.Contains(body, "item-456") {
		t.Fatalf("raw path leaked into metric labels:\n%s", body)
	}
}

func TestEventStreamMetricsTrackActiveAndRejected(t *testing.T) {
	m := metrics.New("api", "test")
	s := &Server{logger: discardServerLogger(), metrics: m, sseSlots: make(chan struct{}, 1)}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/events", nil)
	ctx, release, ok := s.beginEventStream(rec, req)
	if !ok || ctx.Err() != nil {
		t.Fatal("first stream should be accepted")
	}
	if body := scrapeMetrics(t, m); !strings.Contains(body, "tinycloud_sse_streams_active 1") {
		t.Fatalf("active stream metric missing:\n%s", body)
	}

	rejected := httptest.NewRecorder()
	if _, _, ok := s.beginEventStream(rejected, req); ok {
		t.Fatal("second stream should be rejected")
	}
	if rejected.Code != http.StatusServiceUnavailable {
		t.Fatalf("rejected status = %d, want 503", rejected.Code)
	}
	release()
	release()
	body := scrapeMetrics(t, m)
	for _, want := range []string{
		"tinycloud_sse_streams_active 0",
		"tinycloud_sse_streams_rejected_total 1",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("metric %q missing:\n%s", want, body)
		}
	}
}
