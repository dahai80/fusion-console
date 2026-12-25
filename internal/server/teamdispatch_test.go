package server

// v1.6 spec: team delivery stays on agent-studio (teams.send mailbox), but
// EXECUTION dispatches to cowork via workflow_id=team_session (explicit
// config; no guessed workflow id). CRUD/read routes never touch cowork.

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/dahai80/fusion-console/internal/config"
)

func TestTeamSendDispatchesCoworkTeamSession(t *testing.T) {
	sock := fakeStudio(t, false)
	t.Setenv("FUSION_STUDIO_SOCKET", sock)
	// CI has no keychain: inject the studio apikey via the documented env override.
	t.Setenv("FUSION_CONSOLE_APIKEY_AGENT_STUDIO", "test-key")
	var mu sync.Mutex
	var dispatches []map[string]any
	fx := startCoworkHTTPFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/dispatch" {
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			dispatches = append(dispatches, body)
			mu.Unlock()
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(map[string]any{"run_id": "job-team-1", "status": "queued", "events_url": "/api/runs/job-team-1/events"})
			return
		}
		http.NotFound(w, r)
	}))
	_ = fx
	cfg := &config.Config{}
	cfg.Features.CoworkDispatch = true
	cfg.Cowork.SocketPath = teamFixtureCoworkSocket(t)
	cfg.Cowork.TeamSessionWorkflowID = "team_session"
	s := &Server{cfg: cfg, cowork: &coworkClient{cfg: cfg}}

	body := `{"team":"alpha","from":"operator","to":"lead","body":"ship it"}`
	req := httptest.NewRequest("POST", "/api/team/send", strings.NewReader(body))
	rec := httptest.NewRecorder()
	s.handleTeamSend(rec, req)
	if rec.Code != 200 {
		t.Fatalf("code = %d body=%s", rec.Code, rec.Body.String())
	}
	var out map[string]any
	_ = json.NewDecoder(rec.Body).Decode(&out)
	if out["msg_id"] == nil || out["dispatched"] != true {
		t.Fatalf("response = %v", out)
	}
	if out["run_id"] != "job-team-1" {
		t.Fatalf("run_id = %v", out["run_id"])
	}
	mu.Lock()
	defer mu.Unlock()
	if len(dispatches) != 1 {
		t.Fatalf("dispatches = %d", len(dispatches))
	}
	d := dispatches[0]
	if d["workflow_id"] != "team_session" {
		t.Fatalf("workflow_id = %v", d["workflow_id"])
	}
	params, _ := d["params"].(map[string]any)
	if params["team"] != "alpha" || params["msg_id"] == nil {
		t.Fatalf("dispatch params = %v", params)
	}
}

func TestTeamSendWithoutWorkflowIDDeliversOnly(t *testing.T) {
	sock := fakeStudio(t, false)
	t.Setenv("FUSION_STUDIO_SOCKET", sock)
	// CI has no keychain: inject the studio apikey via the documented env override.
	t.Setenv("FUSION_CONSOLE_APIKEY_AGENT_STUDIO", "test-key")
	called := false
	fx := startCoworkHTTPFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		http.NotFound(w, r)
	}))
	_ = fx
	cfg := &config.Config{}
	cfg.Features.CoworkDispatch = true
	cfg.Cowork.SocketPath = teamFixtureCoworkSocket(t)
	cfg.Cowork.TeamSessionWorkflowID = "" // unset: mailbox delivery only
	s := &Server{cfg: cfg, cowork: &coworkClient{cfg: cfg}}

	req := httptest.NewRequest("POST", "/api/team/send", strings.NewReader(`{"team":"alpha","from":"operator","to":"lead","body":"hi"}`))
	rec := httptest.NewRecorder()
	s.handleTeamSend(rec, req)
	if rec.Code != 200 {
		t.Fatalf("code = %d", rec.Code)
	}
	var out map[string]any
	_ = json.NewDecoder(rec.Body).Decode(&out)
	if out["dispatched"] != false {
		t.Fatalf("dispatched = %v, want false", out["dispatched"])
	}
	if called {
		t.Fatal("cowork must not be called without an explicit workflow id")
	}
}

func TestTeamSendCoworkFailureFailsVisible(t *testing.T) {
	sock := fakeStudio(t, false)
	t.Setenv("FUSION_STUDIO_SOCKET", sock)
	// CI has no keychain: inject the studio apikey via the documented env override.
	t.Setenv("FUSION_CONSOLE_APIKEY_AGENT_STUDIO", "test-key")
	// Cowork socket absent: dispatch error surfaces, delivery still succeeds.
	cfg := &config.Config{}
	cfg.Features.CoworkDispatch = true
	cfg.Cowork.SocketPath = "/tmp/absent-cowork-test.sock"
	cfg.Cowork.TeamSessionWorkflowID = "team_session"
	s := &Server{cfg: cfg, cowork: &coworkClient{cfg: cfg}}

	req := httptest.NewRequest("POST", "/api/team/send", strings.NewReader(`{"team":"alpha","from":"operator","to":"lead","body":"hi"}`))
	rec := httptest.NewRecorder()
	s.handleTeamSend(rec, req)
	if rec.Code != 200 {
		t.Fatalf("code = %d (delivery succeeded; dispatch error rides the body)", rec.Code)
	}
	var out map[string]any
	_ = json.NewDecoder(rec.Body).Decode(&out)
	if out["msg_id"] == nil {
		t.Fatalf("mailbox delivery lost: %v", out)
	}
	if out["dispatched"] != false || out["dispatch_error"] == "" {
		t.Fatalf("dispatch error not visible: %v", out)
	}
}

// teamFixtureCoworkSocket recovers the cowork fixture socket path from the
// env the fixture set (the fixture returns a baseURL, not the path).
func teamFixtureCoworkSocket(t *testing.T) string {
	t.Helper()
	return coworkSocketPath(&config.Config{})
}
