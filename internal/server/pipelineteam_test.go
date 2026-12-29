package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dahai80/fusion-console/internal/chat"
	"github.com/dahai80/fusion-console/internal/config"
)

func TestPipelineTeamGetIncludesWorkersModelsAndCapabilities(t *testing.T) {
	liveGW := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/models" {
			_, _ = w.Write([]byte(`{"data":[{"id":"gpt-6.2-astra"},{"id":"gpt-6.2-live"}]}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer liveGW.Close()
	t.Setenv("FUSION_CONSOLE_APIKEY_TEST_GW_KEY", "test-secret")

	fb := startFakeDomainFactory(t, func(method string) string {
		if method == "team.get" {
			return rpcResult(`{"team":"domain-factory","workers":[{"name":"req","cli":"claude","provider_policy":"local-only","model":""}],"stages":[{"id":"S0","role":"req","gates":[],"outputs":[]}],"limits":{"max_budget_tokens":500000,"default_budget_tokens":50000,"max_concurrency":8,"max_run_timeout_minutes":240,"default_run_timeout_minutes":30}}`)
		}
		return rpcErr(-32601, "unknown")
	})

	oldProbe := probeStudioMemberModel
	probeStudioMemberModel = func(string) bool { return false }
	t.Cleanup(func() { probeStudioMemberModel = oldProbe })

	s := newPipelineTestServer(t, fb.url)
	s.models = chat.NewModelList()
	s.cfg.Provider = []config.Provider{
		{
			ID: "remote", Name: "Remote", Type: config.ProviderOpenAICompat,
			BaseURL: "https://example.invalid/v1", Model: "remote-only", Enabled: true, APIKeyID: "remote-key",
		},
		{
			ID: "gw-local", Name: "Local GW", Type: config.ProviderOpenAICompat,
			BaseURL: liveGW.URL + "/v1", Model: "gpt-6.2-astra",
			Models: []string{"gpt-6.2-astra", "gpt-6.2-sol"}, Enabled: true, APIKeyID: "test-gw-key",
		},
	}
	s.cfg.Agent = []config.AgentSettings{
		{Name: "claude", Enabled: true, PermissionMode: "bypassPermissions"},
	}
	s.cfg.Orchestrator.Workers = []config.WorkerConfig{
		{Name: "ASTRA", Agent: "claude", Enabled: true, ProviderID: "gw-local", Model: "gpt-6.2-astra", PermissionMode: "bypassPermissions", WorkDir: "/tmp/w-astra"},
		{Name: "SOL", Agent: "codex", Enabled: true, Model: "gpt-6.2-sol", WorkDir: "/tmp/w-sol"},
		{Name: "OFF", Agent: "claude", Enabled: false, Model: "glm-5"},
	}

	req := httptest.NewRequest(http.MethodGet, "/api/pipeline/team", nil)
	rec := httptest.NewRecorder()
	s.handlePipelineTeamGet(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	var got struct {
		MyWorkers           []pipelineUserWorker     `json:"my_workers"`
		AvailableModels     []pipelineAvailableModel `json:"available_models"`
		EngineSupportsModel bool                     `json:"engine_supports_model"`
		StudioSupportsModel bool                     `json:"studio_supports_model"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(got.MyWorkers) != 2 || got.MyWorkers[0].Name != "ASTRA" || got.MyWorkers[1].Name != "SOL" {
		t.Fatalf("my_workers = %#v", got.MyWorkers)
	}
	if got.MyWorkers[0].WorkDir != "/tmp/w-astra" || got.MyWorkers[0].PermissionMode != "bypassPermissions" {
		t.Fatalf("ASTRA details = %#v", got.MyWorkers[0])
	}
	if len(got.AvailableModels) != 3 {
		t.Fatalf("available_models = %#v (want 3 from local gw + live /v1/models)", got.AvailableModels)
	}
	if got.AvailableModels[0].ID != "gpt-6.2-astra" || !got.AvailableModels[0].IsDefault || !got.AvailableModels[0].OnStudioGW {
		t.Fatalf("default model = %#v", got.AvailableModels[0])
	}
	if !got.EngineSupportsModel {
		t.Errorf("engine_supports_model = false, want true")
	}
	if got.StudioSupportsModel {
		t.Errorf("studio_supports_model = true, want false")
	}
}

func TestPipelineTeamGetDetectsLegacyEngineWithoutModelField(t *testing.T) {
	fb := startFakeDomainFactory(t, func(method string) string {
		if method == "team.get" {
			return rpcResult(`{"team":"domain-factory","workers":[{"name":"req","cli":"claude","provider_policy":"local-only"}],"stages":[],"limits":{}}`)
		}
		return rpcErr(-32601, "unknown")
	})

	oldProbe := probeStudioMemberModel
	probeStudioMemberModel = func(string) bool { return true }
	t.Cleanup(func() { probeStudioMemberModel = oldProbe })

	s := newPipelineTestServer(t, fb.url)
	rec := httptest.NewRecorder()
	s.handlePipelineTeamGet(rec, httptest.NewRequest(http.MethodGet, "/api/pipeline/team", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var got struct {
		EngineSupportsModel bool `json:"engine_supports_model"`
		StudioSupportsModel bool `json:"studio_supports_model"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &got)
	if got.EngineSupportsModel {
		t.Errorf("engine_supports_model = true, want false for legacy daemon")
	}
	if !got.StudioSupportsModel {
		t.Errorf("studio_supports_model = false, want true")
	}
}

func TestPipelineTeamUpdateLegacyEngineCompatibility(t *testing.T) {
	calls := 0
	fb := startFakeDomainFactory(t, func(method string) string {
		if method == "team.update" {
			calls++
			if calls == 1 || calls == 3 {
				return rpcErr(-32602, `invalid params: json: unknown field "model"`)
			}
			return rpcResult(`{"team":"domain-factory","workers":[{"name":"req","cli":"claude"}],"stages":[],"limits":{}}`)
		}
		return rpcErr(-32601, "unknown")
	})

	s := newPipelineTestServer(t, fb.url)

	// 1. Empty model pins strip and retry cleanly against an older daemon.
	body1 := `{"workers":[{"name":"req","cli":"claude","model":""}]}`
	rec1 := httptest.NewRecorder()
	s.handlePipelineTeamUpdate(rec1, httptest.NewRequest(http.MethodPost, "/api/pipeline/team", bytes.NewBufferString(body1)))
	if rec1.Code != http.StatusOK {
		t.Fatalf("empty model retry: status = %d, body = %s", rec1.Code, rec1.Body.String())
	}
	reqs := fb.requests()
	if len(reqs) != 2 || strings.Contains(reqs[1], `"model"`) {
		t.Fatalf("expected stripped retry without model key, got reqs = %#v", reqs)
	}

	// 2. Non-empty model pin returns 409 engine_outdated with Chinese upgrade guidance.
	body2 := `{"workers":[{"name":"req","cli":"claude","model":"gpt-6.2-astra"}]}`
	rec2 := httptest.NewRecorder()
	s.handlePipelineTeamUpdate(rec2, httptest.NewRequest(http.MethodPost, "/api/pipeline/team", bytes.NewBufferString(body2)))
	if rec2.Code != http.StatusConflict {
		t.Fatalf("pinned model on legacy daemon: status = %d, body = %s", rec2.Code, rec2.Body.String())
	}
	if !strings.Contains(rec2.Body.String(), "engine_outdated") {
		t.Fatalf("body = %s, want code engine_outdated", rec2.Body.String())
	}
}

func TestPipelineTeamUpdatePermModesFollowEngineVersion(t *testing.T) {
	for _, tc := range []struct {
		name    string
		engine  string // "" = no configured binary
		forward bool
	}{
		{"no binary", "", false},
		{"old engine", "v0.1.4", false},
		{"mapping engine", "v0.1.5", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fb := startFakeDomainFactory(t, func(method string) string {
				if method == "team.update" {
					return rpcResult(`{"team":"domain-factory","workers":[],"stages":[],"limits":{}}`)
				}
				return rpcErr(-32601, "unknown")
			})
			s := newPipelineTestServer(t, fb.url)
			if tc.engine != "" {
				bin := filepath.Join(t.TempDir(), "domain-factory")
				if err := os.WriteFile(bin, []byte("#!/bin/sh\necho "+tc.engine+"\n"), 0o755); err != nil {
					t.Fatal(err)
				}
				s.cfg.DomainFactory.Binary = bin
			}

			body := `{"workers":[{"name":"req","cli":"claude","permission_mode":"bypassPermissions"},` +
				`{"name":"prd","cli":"claude","permission_mode":"acceptEdits"},` +
				`{"name":"rnd","cli":"claude","permission_mode":"plan"}]}`
			rec := httptest.NewRecorder()
			s.handlePipelineTeamUpdate(rec, httptest.NewRequest(http.MethodPost, "/api/pipeline/team", bytes.NewBufferString(body)))
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
			}
			reqs := fb.requests()
			if len(reqs) != 1 {
				t.Fatalf("reqs = %#v", reqs)
			}
			got := strings.Contains(reqs[0], `"permission_mode":"bypassPermissions"`) && strings.Contains(reqs[0], `"permission_mode":"acceptEdits"`)
			dropped := !strings.Contains(reqs[0], "bypassPermissions") && !strings.Contains(reqs[0], "acceptEdits")
			if tc.forward && !got {
				t.Fatalf("mapping engine must receive both modes: %s", reqs[0])
			}
			if !tc.forward && !dropped {
				t.Fatalf("old engine must not receive unmapped modes: %s", reqs[0])
			}
			if !strings.Contains(reqs[0], `"permission_mode":"plan"`) {
				t.Fatalf("supported mode lost: %s", reqs[0])
			}
		})
	}
}
