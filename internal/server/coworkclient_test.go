package server

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type coworkSocketConfig struct {
	path   string
	webURL string
}

func (c coworkSocketConfig) CoworkSocket() string { return c.path }

func (c coworkSocketConfig) CoworkWebURL() string { return c.webURL }

func startCoworkFixture(t *testing.T, result map[string]any) {
	t.Helper()
	dir, err := os.MkdirTemp("", "fc-cowork-*")
	if err != nil {
		t.Fatalf("fixture directory: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "cowork.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatalf("listen cowork fixture: %v", err)
	}
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				line, err := bufio.NewReader(conn).ReadString('\n')
				if err != nil {
					return
				}
				var req map[string]any
				if err := json.Unmarshal([]byte(line), &req); err != nil {
					return
				}
				_ = json.NewEncoder(conn).Encode(map[string]any{
					"jsonrpc": "2.0", "id": req["id"], "result": result,
				})
			}()
		}
	}()
	t.Cleanup(func() { _ = listener.Close() })
	t.Setenv("FUSION_COWORK_SOCKET", socket)
}

func TestCoworkDispatchPostsWebPlaneDispatch(t *testing.T) {
	startCoworkHTTPFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/dispatch" {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode body: %v", err)
		}
		if body["workflow_id"] != "INIT_TRIAGE" {
			t.Errorf("workflow_id = %v", body["workflow_id"])
		}
		params, _ := body["params"].(map[string]any)
		if params == nil || params["message"] != "hello" {
			t.Errorf("params = %+v", body["params"])
		}
		if tc, ok := body["trace_context"].(map[string]any); !ok || tc["dispatch_id"] != "trace-1" {
			t.Errorf("trace_context = %+v", body["trace_context"])
		}
		if r.Header.Get("Idempotency-Key") == "" || r.Header.Get("X-Signature") == "" {
			t.Error("missing idempotency or service signature")
		}
		w.WriteHeader(http.StatusAccepted)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"run_id": "job-1", "status": "queued", "workflow_id": "INIT_TRIAGE",
			"events_url": "/api/runs/job-1/events", "created_at": "2026-12-17T00:00:00Z",
		})
	}))
	client := &coworkClient{cfg: coworkSocketConfig{}}
	result, err := client.dispatch("INIT_TRIAGE", map[string]any{"message": "hello", "model": "glm-5"}, map[string]any{"dispatch_id": "trace-1"})
	if err != nil {
		t.Fatalf("dispatch: %v", err)
	}
	if result.JobID != "job-1" || result.RunState != "QUEUED" || result.EventsURL != "/api/runs/job-1/events" || result.CreatedAt == "" {
		t.Fatalf("result = %+v", result)
	}
	if result.StatusURL != "/api/runs/job-1" || result.CancelURL != "/api/runs/job-1/cancel" {
		t.Fatalf("urls = %+v", result)
	}
}

func TestCoworkDispatchNumericHTTPError(t *testing.T) {
	startCoworkHTTPFixture(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"detail": map[string]any{"code": "unknown_workflow", "message": "workflow_id 未注册: INIT_TRIAGE"},
		})
	}))
	client := &coworkClient{cfg: coworkSocketConfig{}}
	_, err := client.dispatch("INIT_TRIAGE", nil, nil)
	var httpErr *coworkHTTPError
	if !errors.As(err, &httpErr) {
		t.Fatalf("want *coworkHTTPError, got %T: %v", err, err)
	}
	if httpErr.Code != "unknown_workflow" || httpErr.StatusCode != http.StatusNotFound {
		t.Fatalf("error = %+v", httpErr)
	}
}

func TestCoworkDispatchUnreachableWebPlane(t *testing.T) {
	t.Setenv("FUSION_INTERNAL_HMAC_SECRET", "cowork-test-secret")
	t.Setenv("FUSION_COWORK_WEB_URL", "http://127.0.0.1:1")
	client := &coworkClient{cfg: coworkSocketConfig{}}
	if _, err := client.dispatch("INIT_TRIAGE", nil, nil); err == nil {
		t.Fatal("unreachable web plane must error")
	}
}

func TestCoworkWebURLPrecedence(t *testing.T) {
	t.Setenv("FUSION_COWORK_WEB_URL", "http://env:1/")
	if got := coworkWebURL(coworkSocketConfig{webURL: "http://cfg:2"}); got != "http://env:1" {
		t.Fatalf("environment url = %q", got)
	}
	t.Setenv("FUSION_COWORK_WEB_URL", "")
	if got := coworkWebURL(coworkSocketConfig{webURL: "http://cfg:2/"}); got != "http://cfg:2" {
		t.Fatalf("config url = %q", got)
	}
	if got := coworkWebURL(coworkSocketConfig{}); got != "http://127.0.0.1:11461" {
		t.Fatalf("default url = %q", got)
	}
}

func TestCoworkClientRequiresHMACSecret(t *testing.T) {
	startCoworkHTTPFixture(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"run_id": "job-1", "status": "running"})
	}))
	t.Setenv("FUSION_INTERNAL_HMAC_SECRET", "")
	// Blank the keychain override path too: hosts with an internal-hmac
	// keychain entry would otherwise satisfy the fallback and mask the
	// required-secret error.
	t.Setenv("FUSION_CONSOLE_APIKEY_INTERNAL_HMAC", " ")
	client := &coworkClient{cfg: coworkSocketConfig{}}
	_, err := client.runStatus(context.Background(), "job-1")
	if err == nil || !strings.Contains(err.Error(), "FUSION_INTERNAL_HMAC_SECRET") {
		t.Fatalf("error = %v", err)
	}
}

func TestCoworkStatusDeskRPC(t *testing.T) {
	startCoworkFixture(t, map[string]any{"running": true, "version": "test"})
	client := &coworkClient{cfg: coworkSocketConfig{}}
	status, err := client.status()
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if !status.Running || status.Version != "test" {
		t.Fatalf("status = %+v", status)
	}
}

// Upstream cowork web plane requires an API key whenever the daemon sets
// FUSION_COWORK_WEB_API_KEY — every web-plane request must carry
// Authorization: Bearer <key> (env override first, then OS keychain).
func TestCoworkDispatchSendsWebAPIKey(t *testing.T) {
	t.Setenv("FUSION_COWORK_WEB_API_KEY", "cowork-key-1")
	startCoworkHTTPFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer cowork-key-1" {
			t.Errorf("authorization = %q", r.Header.Get("Authorization"))
		}
		w.WriteHeader(http.StatusAccepted)
		_ = json.NewEncoder(w).Encode(map[string]any{"run_id": "job-1", "status": "queued"})
	}))
	client := &coworkClient{cfg: coworkSocketConfig{}}
	if _, err := client.dispatch("INIT_TRIAGE", map[string]any{}, nil); err != nil {
		t.Fatalf("dispatch: %v", err)
	}
}

func TestCoworkWebAPIKeyEmptyWhenUnset(t *testing.T) {
	t.Setenv("FUSION_COWORK_WEB_API_KEY", "")
	startCoworkHTTPFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Errorf("unexpected authorization %q when no key configured", r.Header.Get("Authorization"))
		}
		w.WriteHeader(http.StatusAccepted)
		_ = json.NewEncoder(w).Encode(map[string]any{"run_id": "job-1", "status": "queued"})
	}))
	client := &coworkClient{cfg: coworkSocketConfig{}}
	if _, err := client.dispatch("INIT_TRIAGE", map[string]any{}, nil); err != nil {
		t.Fatalf("dispatch: %v", err)
	}
}
