package server

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dahai80/fusion-console/internal/config"
	"github.com/dahai80/fusion-console/internal/store"
)

type coworkSocketConfig struct {
	path string
}

func (c coworkSocketConfig) CoworkSocket() string { return c.path }

func startCoworkFixture(t *testing.T, respond func(net.Conn, map[string]any)) {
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
	t.Cleanup(func() { _ = listener.Close() })
	t.Setenv("FUSION_COWORK_SOCKET", socket)
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				line, err := bufio.NewReader(conn).ReadBytes('\n')
				if err != nil {
					return
				}
				var request map[string]any
				if json.Unmarshal(line, &request) != nil {
					return
				}
				respond(conn, request)
			}()
		}
	}()
}

func TestCoworkDispatchSealedEnvelope(t *testing.T) {
	startCoworkHTTPFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/cowork/dispatch" {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		var params coworkDispatchParams
		if err := json.NewDecoder(r.Body).Decode(&params); err != nil {
			t.Errorf("decode: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if params.WorkflowID != "INIT_TRIAGE" {
			t.Errorf("workflow_id = %q", params.WorkflowID)
		}
		if params.Params["message"] != "hello" || params.Params["model"] != "glm-5" {
			t.Errorf("params = %v", params.Params)
		}
		if params.TraceContext["dispatch_id"] != "trace-1" {
			t.Errorf("trace_context = %v", params.TraceContext)
		}
		if r.Header.Get("Idempotency-Key") == "" || r.Header.Get("X-Signature") == "" {
			t.Error("missing idempotency or service signature")
		}
		w.WriteHeader(http.StatusAccepted)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"job_id": "job-1", "run_state": "QUEUED", "events_url": "/events/job-1",
			"status_url": "/jobs/job-1", "cancel_url": "/jobs/job-1/cancel",
			"created_at": "2026-12-16T00:00:00Z",
		})
	}))
	client := &coworkClient{cfg: coworkSocketConfig{}}
	result, err := client.dispatch("INIT_TRIAGE", map[string]any{"message": "hello", "model": "glm-5"}, map[string]any{"dispatch_id": "trace-1"})
	if err != nil {
		t.Fatalf("dispatch: %v", err)
	}
	if result.JobID != "job-1" || result.EventsURL != "/events/job-1" || result.CreatedAt == "" {
		t.Fatalf("result = %+v", result)
	}
}

func TestCoworkDispatchNumericRPCError(t *testing.T) {
	startCoworkHTTPFixture(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotImplemented)
		_ = json.NewEncoder(w).Encode(map[string]any{"code": "method_not_found", "message": "method not found"})
	}))
	client := &coworkClient{cfg: coworkSocketConfig{}}
	_, err := client.dispatch("INIT_TRIAGE", nil, nil)
	var httpErr *coworkHTTPError
	if !errors.As(err, &httpErr) {
		t.Fatalf("want *coworkHTTPError, got %T: %v", err, err)
	}
	if httpErr.Code != "method_not_found" || !strings.Contains(err.Error(), "method not found") {
		t.Fatalf("error = %+v (%v)", httpErr, err)
	}
}

func TestCoworkDispatchUnreachableSocket(t *testing.T) {
	t.Setenv("FUSION_INTERNAL_HMAC_SECRET", "cowork-test-secret")
	t.Setenv("FUSION_COWORK_SOCKET", filepath.Join(t.TempDir(), "missing.sock"))
	client := &coworkClient{cfg: coworkSocketConfig{}}
	if _, err := client.dispatch("INIT_TRIAGE", nil, nil); err == nil || !strings.Contains(err.Error(), "dial unix") {
		t.Fatalf("unreachable socket error = %v", err)
	}
}

func TestCoworkSocketPathPrecedence(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("FUSION_COWORK_SOCKET", "~/env.sock")
	if got := coworkSocketPath(coworkSocketConfig{path: "~/config.sock"}); !strings.HasSuffix(got, "/env.sock") {
		t.Fatalf("environment path = %q", got)
	}
	t.Setenv("FUSION_COWORK_SOCKET", "")
	if got := coworkSocketPath(coworkSocketConfig{path: "~/config.sock"}); !strings.HasSuffix(got, "/config.sock") {
		t.Fatalf("config path = %q", got)
	}
	if got := coworkSocketPath(coworkSocketConfig{}); got != config.DefaultCoworkSocketPath {
		t.Fatalf("default path = %q, want %q", got, config.DefaultCoworkSocketPath)
	}
}

func TestCoworkMissingWorkflowFailsBeforeStream(t *testing.T) {
	st, err := store.Open(t.TempDir() + "/test.db")
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	defer st.Close()
	conv, err := st.CreateConversation("admin", "cowork", "chat", "", "")
	if err != nil {
		t.Fatalf("conversation: %v", err)
	}
	s := New(&config.Config{Server: config.ServerConfig{DataDir: t.TempDir()}}, t.TempDir(), st)
	s.cfg.Harness.Enabled = false
	s.cfg.Features.CoworkDispatch = true
	s.cfg.Orchestrator.Mode = "auto"
	s.cfg.Provider = []config.Provider{{
		ID: "gateway", Name: "gateway", Type: config.ProviderGateway,
		BaseURL: "http://127.0.0.1:1/v1", Model: "glm-5", Enabled: true,
	}}
	req := httptest.NewRequest("POST", "/api/chat", strings.NewReader(fmt.Sprintf(`{"conversation_id":%d,"provider_id":"gateway","content":"hello","orchestrate":true}`, conv)))
	req.AddCookie(loginCookie(t, s))
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "cowork.chat_workflow_id") {
		t.Fatalf("body = %s", rec.Body.String())
	}
}
