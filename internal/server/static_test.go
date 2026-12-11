package server

import (
	"net/http/httptest"
	"strings"
	"testing"
)

// Unknown /api paths must answer JSON 404 instead of the SPA index: the
// Setup > Pipeline card once called an unimplemented route, got 200
// text/html, and the browser showed "JSON.parse: unexpected character".
func TestUnknownAPIPathIsJSON404(t *testing.T) {
	s := newGatewayTestServer(t)
	for _, p := range []string{"/api/pipeline/install/status", "/api/nope", "/api"} {
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, httptest.NewRequest("GET", p, nil))
		if rec.Code != 404 {
			t.Fatalf("%s: status %d, want 404", p, rec.Code)
		}
		if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
			t.Fatalf("%s: content-type %q, want JSON", p, ct)
		}
		if !strings.Contains(rec.Body.String(), `"error"`) {
			t.Fatalf("%s: body %s", p, rec.Body.String())
		}
	}
	// Client-side routes still get the SPA index.
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/setup", nil))
	if rec.Code != 200 || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("/setup: status %d content-type %q", rec.Code, rec.Header().Get("Content-Type"))
	}
}
