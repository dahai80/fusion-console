package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// fakeCorrelationGateway answers the correlation records route with a row
// per correlation id (keyed by id suffix) and reports correlationDisabled
// via 503 when set.
func fakeCorrelationGateway(t *testing.T, rows map[string][]gatewayCorrRow, disabled *atomic.Bool) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/admin/api/login":
			http.SetCookie(w, &http.Cookie{Name: "admin_token", Value: "jwt-ok", Path: "/"})
			w.WriteHeader(http.StatusOK)
		case strings.HasPrefix(r.URL.Path, "/admin/api/correlation/records/"):
			if disabled.Load() {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			id := strings.TrimPrefix(r.URL.Path, "/admin/api/correlation/records/")
			w.Header().Set("Content-Type", "application/json")
			writeJSON(w, http.StatusOK, map[string]any{"correlation_id": id, "rows": rows[id]})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestAggregateCorrRows(t *testing.T) {
	got := aggregateCorrRows([]gatewayCorrRow{
		{InputTokens: 100, OutputTokens: 20, CachedTokens: 80},
		{InputTokens: 50, OutputTokens: 10, StatusCode: 500},
	})
	if got.Requests != 2 || got.InputTokens != 150 || got.OutputTokens != 30 || got.CachedTokens != 80 {
		t.Fatalf("aggregate = %+v", got)
	}
	if aggregateCorrRows(nil).Requests != 0 {
		t.Fatal("empty rows must aggregate to zero-usage, not nil")
	}
}

func TestGatewayBillUsageForAggregates(t *testing.T) {
	var disabled atomic.Bool
	rows := map[string][]gatewayCorrRow{
		"fcon-WI-4-brain":     {{InputTokens: 1000, OutputTokens: 100}},
		"fcon-WI-4-a1-worker": {{InputTokens: 2000, OutputTokens: 300, CachedTokens: 1500}, {InputTokens: 100, OutputTokens: 5}},
		"fcon-WI-4-a2-worker": {{InputTokens: 2200, OutputTokens: 400, CachedTokens: 1800}},
		"fcon-WI-4-a3-worker": nil, // retried but never reached the gateway
	}
	s := gatewayServerFor(t, fakeCorrelationGateway(t, rows, &disabled).URL)

	got := s.gatewayBillUsageFor(httptest.NewRequest("GET", "/", nil), "WI-4", 3)
	if got.Source != "gateway" {
		t.Fatalf("source = %q note=%q", got.Source, got.Note)
	}
	if got.Brain.Requests != 1 || got.Brain.InputTokens != 1000 {
		t.Fatalf("brain usage = %+v", got.Brain)
	}
	if got.Worker.Requests != 3 || got.Worker.InputTokens != 4300 || got.Worker.CachedTokens != 3300 {
		t.Fatalf("worker usage = %+v", got.Worker)
	}
	if a1 := got.Attempts["1"]; a1.Requests != 2 || a1.InputTokens != 2100 {
		t.Fatalf("attempt 1 usage = %+v", a1)
	}
	// The empty attempt stays present with zero requests — counted, never dropped.
	if a3 := got.Attempts["3"]; a3.Requests != 0 {
		t.Fatalf("attempt 3 usage = %+v", a3)
	}
}

func TestGatewayBillUsageForDegrades(t *testing.T) {
	var disabled atomic.Bool
	disabled.Store(true)
	s := gatewayServerFor(t, fakeCorrelationGateway(t, nil, &disabled).URL)

	got := s.gatewayBillUsageFor(httptest.NewRequest("GET", "/", nil), "WI-5", 2)
	if got.Source != "unavailable" {
		t.Fatalf("source = %q", got.Source)
	}
	if got.Note == "" || !strings.Contains(got.Note, "correlation.enabled") {
		t.Fatalf("note = %q", got.Note)
	}
	// Degraded responses carry no partial numbers — the console-side bill
	// stands alone instead of mixing two accounting planes.
	if got.Brain.Requests != 0 || got.Worker.Requests != 0 || len(got.Attempts) != 0 {
		t.Fatalf("degraded usage must be empty, got %+v", got)
	}
}
