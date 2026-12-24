package server

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestServeIndexSendsNoStoreCacheHeader(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	w := httptest.NewRecorder()
	serveStatic(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d", w.Code)
	}
	if cc := w.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("root index Cache-Control = %q, want no-store (stale bundles broke deploys)", cc)
	}
	if !strings.Contains(w.Body.String(), "<div id=\"root\"") {
		t.Fatalf("root index body does not look like the SPA entry")
	}
}

func TestServeIndexFallbackSendsNoStoreCacheHeader(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/team", nil)
	w := httptest.NewRecorder()
	serveStatic(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d", w.Code)
	}
	if cc := w.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("SPA fallback Cache-Control = %q, want no-store", cc)
	}
}

// TestStaticAssetsKeepDefaultCaching resolves a real asset name from the
// embedded FS at runtime: a hardcoded hash would break on every rebuild.
func TestStaticAssetsKeepDefaultCaching(t *testing.T) {
	matches, err := fs.Glob(webFS, "webdist/assets/*.js")
	if err != nil || len(matches) == 0 {
		t.Fatalf("no built assets found (run scripts/build-web.sh): %v", err)
	}
	name := strings.TrimPrefix(matches[0], "webdist/")
	req := httptest.NewRequest(http.MethodGet, "/"+name, nil)
	w := httptest.NewRecorder()
	serveStatic(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("asset status=%d", w.Code)
	}
	if cc := w.Header().Get("Cache-Control"); cc == "no-store" {
		t.Fatalf("hashed assets must not be forced no-store")
	}
}
