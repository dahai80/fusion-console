package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/dahai80/fusion-console/internal/agent"
	"github.com/dahai80/fusion-console/internal/auth"
	"github.com/dahai80/fusion-console/internal/config"
	"github.com/dahai80/fusion-console/internal/harness"
)

func TestWorkersStatusRecoveryCapabilities(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture uses a POSIX shell")
	}
	dir := t.TempDir()
	cli := filepath.Join(dir, "fixture-cli")
	if err := os.WriteFile(cli, []byte("#!/bin/sh\n[ \"$#\" = 1 ] && [ \"$1\" = --version ]\n"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, agentName, protocol, command string
		enabled, detected, cliResume       bool
	}{
		{"stream JSON", "fusion-code", "claude-stream-json", cli, true, true, true},
		{"disabled worker", "fusion-code", "claude-stream-json", cli, false, true, true},
		{"legacy default", "fusion-code", "", cli, true, true, true},
		{"not installed", "fusion-code", "claude-stream-json", filepath.Join(dir, "missing"), true, false, false},
		{"different protocol", "fusion-code", "codex-jsonl", cli, true, true, false},
		{"other agent", "claude", "claude-stream-json", cli, true, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			name := tc.agentName
			s := &Server{
				cfg: &config.Config{
					Agent:        []config.AgentSettings{{Name: name, Protocol: tc.protocol, Command: tc.command, Enabled: true}},
					Orchestrator: config.OrchestratorConfig{Workers: []config.WorkerConfig{{Agent: name, WorkDir: dir, Enabled: tc.enabled}}},
				},
				auth: auth.NewManager(), mux: http.NewServeMux(),
				harness: harness.New(filepath.Join(dir, "offline.sock")),
				agents:  map[string]agent.Adapter{name: agent.NewFor(name, tc.protocol, tc.command)},
			}
			s.runs.start(name, "fixture") // Stay on the registry path, never scan host processes.
			s.routes()
			req := httptest.NewRequest(http.MethodGet, "/api/workers/status", nil)
			req.AddCookie(loginCookie(t, s))
			rec := httptest.NewRecorder()
			s.mux.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("worker status returned %d", rec.Code)
			}
			var body struct {
				Workers []struct {
					Detected       bool  `json:"detected"`
					CLIResume      *bool `json:"cli_resume_supported"`
					ACPSessionLoad *bool `json:"acp_session_load_supported"`
					Capabilities   *struct {
						CLIResume      *bool `json:"cli_resume_supported"`
						ACPSessionLoad *bool `json:"acp_session_load_supported"`
					} `json:"adapter_capabilities"`
				} `json:"workers"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			if len(body.Workers) != 1 || body.Workers[0].Detected != tc.detected {
				t.Fatalf("unexpected worker detection result: %s", rec.Body.String())
			}
			worker := body.Workers[0]
			if worker.CLIResume != nil || worker.ACPSessionLoad != nil {
				t.Error("recovery capabilities must be scoped to the adapter")
			}
			caps := worker.Capabilities
			if name != "fusion-code" {
				if caps != nil {
					t.Error("another agent received Fusion Code's capability declaration")
				}
				return
			}
			if caps == nil || caps.CLIResume == nil || *caps.CLIResume != tc.cliResume || caps.ACPSessionLoad == nil || *caps.ACPSessionLoad {
				t.Fatalf("expected adapter cli_resume_supported=%t and acp_session_load_supported=false: %s", tc.cliResume, rec.Body.String())
			}
		})
	}
}
