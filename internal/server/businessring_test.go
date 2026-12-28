package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

// The business ring must fail visible on the workbench: the watcher records
// the outcome of every dispatched factory_ring run and the workbench read
// carries ring_health so a silently failing loop can never masquerade as a
// quiet pipeline again (2026-12-28 incident: 22 consecutive failed runs were
// only visible in cowork logs).

func TestBusinessRingHealthRecordsFailedRuns(t *testing.T) {
	var mu sync.Mutex
	runCount := 0
	startCoworkHTTPFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/dispatch":
			mu.Lock()
			runCount++
			id := fmt.Sprintf("run-e2e-%d", runCount)
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"run_id": id, "status": "queued", "created_at": "2026-12-28T00:00:00Z"})
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/runs/run-e2e-"):
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"run_id": "run-e2e-1", "status": "failed", "error": "factory stage 'scout' has no source"})
		default:
			http.NotFound(w, r)
		}
	}))
	s, cookie := newTestServerWithSocket(t, "")
	s.cfg.Features.BusinessCoworkDispatch = true
	s.cfg.Cowork.BusinessWorkflowID = "factory_ring"
	s.cfg.FactoryAI.TenantID = "default"
	businessRingPollInterval = time.Millisecond
	businessRingPollTimeout = 200 * time.Millisecond
	defer func() { businessRingPollInterval = 5 * time.Second; businessRingPollTimeout = 90 * time.Second }()

	// First pass: one failed run — health is recorded, state stays degraded
	// only after the threshold, but the failure counter is already visible.
	s.businessWatcherPass()
	health := s.businessRingHealth()
	if health == nil {
		t.Fatal("ring health not recorded after dispatch")
	}
	if health.ConsecutiveFailures != 1 || health.State != "ok" {
		t.Fatalf("after 1 failure health = %+v", health)
	}
	if !strings.Contains(health.LastError, "has no source") || health.LastRunID == "" {
		t.Fatalf("failure detail missing: %+v", health)
	}

	// Second consecutive failure crosses the threshold: the workbench must
	// carry the red banner payload.
	s.businessWatcherPass()
	health = s.businessRingHealth()
	if health.State != "failing" || health.ConsecutiveFailures != 2 {
		t.Fatalf("after 2 failures health = %+v", health)
	}

	// The workbench read surfaces it.
	_, _, body := getBusiness(t, s, cookie, "/api/team/business?team=freelancer-business")
	if !strings.Contains(body, `"ring_health"`) || !strings.Contains(body, `"failing"`) {
		t.Fatalf("workbench response missing failing ring_health: %s", body)
	}
}

func TestBusinessRingHealthWaitsForTerminalState(t *testing.T) {
	// The first poll of a fresh run sees RUNNING; the recorded outcome must
	// be the terminal state, not the first snapshot (a run recorded as
	// RUNNING would leave last_status stale and the failure unseen).
	var mu sync.Mutex
	polls := 0
	startCoworkHTTPFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/dispatch":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"run_id": "run-e2e-t", "status": "queued", "created_at": "2026-12-28T00:00:00Z"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/runs/run-e2e-t":
			mu.Lock()
			polls++
			current := polls
			mu.Unlock()
			status := "running"
			if current >= 2 {
				status = "failed"
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"run_id": "run-e2e-t", "status": status, "error": "boom on second poll"})
		default:
			http.NotFound(w, r)
		}
	}))
	s, _ := newTestServerWithSocket(t, "")
	s.cfg.Features.BusinessCoworkDispatch = true
	s.cfg.Cowork.BusinessWorkflowID = "factory_ring"
	s.cfg.FactoryAI.TenantID = "default"
	businessRingPollInterval = time.Millisecond
	businessRingPollTimeout = 200 * time.Millisecond
	defer func() { businessRingPollInterval = 5 * time.Second; businessRingPollTimeout = 90 * time.Second }()

	s.businessWatcherPass()
	health := s.businessRingHealth()
	if health == nil {
		t.Fatal("ring health not recorded")
	}
	if health.LastStatus != "FAILED" || health.ConsecutiveFailures != 1 {
		t.Fatalf("outcome must be the terminal state, got %+v (polls=%d)", health, polls)
	}
}

func TestBusinessRingHealthPausedRunIsNotFailure(t *testing.T) {
	startCoworkHTTPFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/dispatch":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"run_id": "run-e2e-p", "status": "queued", "created_at": "2026-12-28T00:00:00Z"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/runs/run-e2e-p":
			// G1 human gate wait: progressing as designed, not a failure.
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"run_id": "run-e2e-p", "status": "paused"})
		default:
			http.NotFound(w, r)
		}
	}))
	s, _ := newTestServerWithSocket(t, "")
	s.cfg.Features.BusinessCoworkDispatch = true
	s.cfg.Cowork.BusinessWorkflowID = "factory_ring"
	s.cfg.FactoryAI.TenantID = "default"
	businessRingPollInterval = time.Millisecond
	businessRingPollTimeout = 200 * time.Millisecond
	defer func() { businessRingPollInterval = 5 * time.Second; businessRingPollTimeout = 90 * time.Second }()

	s.businessWatcherPass()
	health := s.businessRingHealth()
	if health == nil {
		t.Fatal("ring health not recorded")
	}
	if health.ConsecutiveFailures != 0 || health.State != "ok" || health.LastStatus != "WAITING_HUMAN_APPROVAL" {
		t.Fatalf("paused run must not count as failure: %+v", health)
	}
}

func TestBusinessRingHealthSuccessResetsFailures(t *testing.T) {
	fail := true
	var mu sync.Mutex
	startCoworkHTTPFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/dispatch":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"run_id": "run-e2e-r", "status": "queued", "created_at": "2026-12-28T00:00:00Z"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/runs/run-e2e-r":
			mu.Lock()
			current := fail
			mu.Unlock()
			status := "failed"
			if !current {
				status = "success"
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"run_id": "run-e2e-r", "status": status})
		default:
			http.NotFound(w, r)
		}
	}))
	s, _ := newTestServerWithSocket(t, "")
	s.cfg.Features.BusinessCoworkDispatch = true
	s.cfg.Cowork.BusinessWorkflowID = "factory_ring"
	s.cfg.FactoryAI.TenantID = "default"
	businessRingPollInterval = time.Millisecond
	businessRingPollTimeout = 200 * time.Millisecond
	defer func() { businessRingPollInterval = 5 * time.Second; businessRingPollTimeout = 90 * time.Second }()

	s.businessWatcherPass()
	s.businessWatcherPass()
	if h := s.businessRingHealth(); h.State != "failing" {
		t.Fatalf("expected failing before reset, got %+v", h)
	}
	mu.Lock()
	fail = false
	mu.Unlock()
	s.businessWatcherPass()
	if h := s.businessRingHealth(); h.State != "ok" || h.ConsecutiveFailures != 0 {
		t.Fatalf("success must reset the failure counter: %+v", h)
	}
}

func TestBusinessRingHealthDispatchErrorCountsAsFailure(t *testing.T) {
	// Dead endpoint: dispatch transport fails (the 2026-12-28 401 incident).
	// The env pin is mandatory — without a fixture the client would fall
	// back to the real cowork web plane on :11461 and fire a live run.
	t.Setenv("FUSION_COWORK_WEB_URL", "http://127.0.0.1:1")
	s, _ := newTestServerWithSocket(t, "")
	s.cfg.Features.BusinessCoworkDispatch = true
	s.cfg.Cowork.BusinessWorkflowID = "factory_ring"
	s.cfg.FactoryAI.TenantID = "default"

	s.businessWatcherPass()
	s.businessWatcherPass()
	h := s.businessRingHealth()
	if h == nil || h.State != "failing" || h.ConsecutiveFailures != 2 {
		t.Fatalf("dispatch transport errors must count: %+v", h)
	}
	if h.LastError == "" {
		t.Fatal("dispatch error text missing from health")
	}
}
