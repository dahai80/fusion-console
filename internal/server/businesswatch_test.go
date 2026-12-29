package server

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/dahai80/fusion-console/internal/config"
)

// The console watcher no longer dispatches the cowork factory_ring (2026-12-30
// duplicate-scheduler retirement): the cowork lead_trigger scheduler is the
// only ring loop. Even with the legacy flag and workflow id set, a watcher
// pass must not dispatch and must not write run records.
func TestBusinessWatcherPassNeverDispatches(t *testing.T) {
	var dispatches atomic.Int64
	coworkPlane := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		dispatches.Add(1)
		_, _ = w.Write([]byte(`{"run_id":"x","status":"queued","events_url":"/e"}`))
	}))
	t.Cleanup(coworkPlane.Close)

	t.Setenv("FUSION_COWORK_WEB_URL", coworkPlane.URL)
	cfg := &config.Config{Server: config.ServerConfig{DataDir: t.TempDir()}}
	cfg.Cowork.BusinessWorkflowID = "factory_ring"
	cfg.Cowork.WebURL = coworkPlane.URL
	s := New(cfg, t.TempDir(), nil)

	s.businessWatcherPass()

	if n := dispatches.Load(); n != 0 {
		t.Fatalf("watcher dispatched to the cowork plane %d time(s); the ring loop belongs to cowork only", n)
	}
}
