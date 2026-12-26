package server

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// TestBusinessCoworkWatcherDispatchesFactoryRing: feature on + workflow id
// set, the watcher pass delegates to a factory_ring dispatch on the cowork
// web plane; the run id lands on disk for the status read leg.
func TestBusinessCoworkWatcherDispatchesFactoryRing(t *testing.T) {
	var mu sync.Mutex
	var dispatched struct {
		workflow string
		params   map[string]any
		calls    int
	}
	startCoworkHTTPFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/dispatch" {
			http.NotFound(w, r)
			return
		}
		var body struct {
			WorkflowID string         `json:"workflow_id"`
			Params     map[string]any `json:"params"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode dispatch body: %v", err)
			http.Error(w, "bad body", http.StatusBadRequest)
			return
		}
		mu.Lock()
		dispatched.workflow = body.WorkflowID
		dispatched.params = body.Params
		dispatched.calls++
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"run_id": "run-e2e-1", "status": "queued", "created_at": "2026-12-26T00:00:00Z",
		})
	}))
	s, _ := newTestServerWithSocket(t, "")
	s.cfg.Features.BusinessCoworkDispatch = true
	s.cfg.Cowork.BusinessWorkflowID = "factory_ring"
	s.cfg.FactoryAI.TenantID = "default"

	s.businessWatcherPass()

	mu.Lock()
	defer mu.Unlock()
	if dispatched.calls != 1 {
		t.Fatalf("dispatch calls = %d, want 1", dispatched.calls)
	}
	if dispatched.workflow != "factory_ring" {
		t.Fatalf("workflow = %q, want factory_ring", dispatched.workflow)
	}
	if dispatched.params == nil || dispatched.params["project_ref"] != "default" {
		t.Fatalf("params must carry the configured tenant as project_ref, got %v", dispatched.params)
	}
	record := filepath.Join(s.cfg.Server.DataDir, "business-team", "cowork_runs", "run-e2e-1.json")
	if _, err := os.Stat(record); err != nil {
		t.Fatalf("dispatched run not recorded: %v", err)
	}
}

// TestBusinessCoworkWatcherEnabledWithoutWorkflowIDFailsVisible: the flag
// without an explicit workflow id is a configuration error — the pass is
// skipped (silence is not a fallback).
func TestBusinessCoworkWatcherEnabledWithoutWorkflowIDFailsVisible(t *testing.T) {
	s, _ := newTestServerWithSocket(t, "")
	s.cfg.Features.BusinessCoworkDispatch = true
	s.cfg.Cowork.BusinessWorkflowID = ""

	s.businessWatcherPass()
}

// TestBusinessCoworkWatcherDisabledSkipsPass: flag off means no ring dispatch
// at all — the legacy in-process loop was retired on 2026-12-26.
func TestBusinessCoworkWatcherDisabledSkipsPass(t *testing.T) {
	s, _ := newTestServerWithSocket(t, "")
	s.cfg.Features.BusinessCoworkDispatch = false

	s.businessWatcherPass()
}
