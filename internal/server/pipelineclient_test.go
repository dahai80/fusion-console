package server

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/dahai80/fusion-console/internal/config"
)

// fakeFactoryAI is a scripted factory-ai daemon: a UDS listener in a temp dir
// answering each request line with respond(method)'s response line, recording
// every raw request line for wire-format assertions.
type fakeFactoryAI struct {
	sock string
	mu   sync.Mutex
	reqs []string
}

func startFakeFactoryAI(t *testing.T, respond func(method string) string) *fakeFactoryAI {
	t.Helper()
	// Short temp dir: macOS caps unix socket paths at 104 chars and the
	// t.TempDir() tree is too deep (same trick as fakeStudio).
	dir, err := os.MkdirTemp("", "fc-biz-*")
	if err != nil {
		t.Fatalf("tempdir: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sock := filepath.Join(dir, "factory-ai.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	fb := &fakeFactoryAI{sock: sock}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			func() {
				defer conn.Close()
				line, err := bufio.NewReader(conn).ReadString('\n')
				if err != nil {
					return
				}
				fb.mu.Lock()
				fb.reqs = append(fb.reqs, line)
				fb.mu.Unlock()
				var req struct {
					Method string `json:"method"`
				}
				_ = json.Unmarshal([]byte(line), &req)
				if resp := respond(req.Method); resp != "" {
					_, _ = conn.Write([]byte(resp + "\n"))
				}
			}()
		}
	}()
	t.Cleanup(func() {
		ln.Close()
		<-done
	})
	return fb
}

func (fb *fakeFactoryAI) requests() []string {
	fb.mu.Lock()
	defer fb.mu.Unlock()
	return append([]string(nil), fb.reqs...)
}

func testFactoryAIClient(sock string) *factoryAIClient {
	return &factoryAIClient{cfg: &config.Config{FactoryAI: config.FactoryAIConfig{Enabled: true, SocketPath: sock}}}
}

func TestFactoryAIClientConfigGetSuccess(t *testing.T) {
	fb := startFakeFactoryAI(t, func(method string) string {
		if method != "config.get" {
			return fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"error":{"code":-32601,"message":"method not found: %s"}}`, method)
		}
		return `{"jsonrpc":"2.0","id":1,"result":{"Pipeline":{"Stages":[{"ID":"S0"}]}}}`
	})
	c := testFactoryAIClient(fb.sock)
	res, err := c.configGet()
	if err != nil {
		t.Fatalf("configGet: %v", err)
	}
	pipeline, ok := res["Pipeline"].(map[string]any)
	if !ok {
		t.Fatalf("result missing Pipeline: %#v", res)
	}
	stages, ok := pipeline["Stages"].([]any)
	if !ok || len(stages) != 1 {
		t.Fatalf("unexpected Pipeline.Stages: %#v", pipeline)
	}
	reqs := fb.requests()
	if len(reqs) != 1 {
		t.Fatalf("got %d requests, want 1", len(reqs))
	}
	var req map[string]any
	if err := json.Unmarshal([]byte(reqs[0]), &req); err != nil {
		t.Fatalf("decode request: %v", err)
	}
	if req["jsonrpc"] != "2.0" || req["method"] != "config.get" {
		t.Fatalf("bad request envelope: %#v", req)
	}
	if _, hasID := req["id"]; !hasID {
		t.Fatalf("request missing id: %s", reqs[0])
	}
	params, _ := req["params"].(map[string]any)
	if _, hasAuth := params["_auth"]; hasAuth {
		t.Fatalf("factory-ai client must not inject _auth: %s", reqs[0])
	}
}

func TestFactoryAIClientNumericError(t *testing.T) {
	fb := startFakeFactoryAI(t, func(string) string {
		return `{"jsonrpc":"2.0","id":1,"error":{"code":-32000,"message":"lead: source must not be empty"}}`
	})
	c := testFactoryAIClient(fb.sock)
	_, err := c.leadCreate("", "", "", "", nil)
	if err == nil {
		t.Fatal("expected error")
	}
	var rpcErr *pipelineRPCError
	if !errors.As(err, &rpcErr) {
		t.Fatalf("expected *pipelineRPCError, got %T: %v", err, err)
	}
	if rpcErr.Code != -32000 {
		t.Errorf("Code = %d, want -32000 (numeric decode)", rpcErr.Code)
	}
	if rpcErr.Message != "lead: source must not be empty" {
		t.Errorf("Message = %q", rpcErr.Message)
	}
	want := "factory-ai rpc lead.create: code -32000: lead: source must not be empty"
	if rpcErr.Error() != want {
		t.Errorf("Error() = %q, want %q", rpcErr.Error(), want)
	}
}

func TestFactoryAIClientDialFailure(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "missing.sock")
	c := testFactoryAIClient(sock)
	_, err := c.leadList()
	if err == nil {
		t.Fatal("expected dial error")
	}
	var rpcErr *pipelineRPCError
	if errors.As(err, &rpcErr) {
		t.Fatalf("dial failure must not surface as pipelineRPCError: %v", err)
	}
	if !strings.Contains(err.Error(), sock) {
		t.Errorf("dial error should name the socket: %v", err)
	}
}

func TestFactoryAIClientParamsExact(t *testing.T) {
	fb := startFakeFactoryAI(t, func(string) string {
		return `{"jsonrpc":"2.0","id":1,"result":{"id":"lead-abc","created":true,"status":"intake"}}`
	})
	c := testFactoryAIClient(fb.sock)
	res, err := c.leadCreate("email-x", "", "", "", nil)
	if err != nil {
		t.Fatalf("leadCreate: %v", err)
	}
	if res.ID != "lead-abc" || !res.Created || res.Status != "intake" {
		t.Fatalf("unexpected result: %#v", res)
	}
	var req struct {
		Params map[string]any `json:"params"`
	}
	if err := json.Unmarshal([]byte(fb.requests()[0]), &req); err != nil {
		t.Fatalf("decode request: %v", err)
	}
	// factory-ai decodes params with DisallowUnknownFields: empty optional
	// fields and injected extras must never reach the wire.
	want := map[string]any{"source": "email-x"}
	if !reflect.DeepEqual(req.Params, want) {
		t.Fatalf("params = %#v, want %#v", req.Params, want)
	}
}

func TestFactoryAIClientLeadListArray(t *testing.T) {
	fb := startFakeFactoryAI(t, func(string) string {
		return `{"jsonrpc":"2.0","id":1,"result":[{"id":"lead-abc","source":"email","external_ref":"","title":"","status":"intake","raw_hash":"","created_at":"2026-11-28T00:00:00Z","updated_at":"2026-11-28T00:00:00Z"}]}`
	})
	c := testFactoryAIClient(fb.sock)
	rows, err := c.leadList()
	if err != nil {
		t.Fatalf("leadList: %v", err)
	}
	if len(rows) != 1 || rows[0].ID != "lead-abc" || rows[0].Status != "intake" {
		t.Fatalf("unexpected rows: %#v", rows)
	}
}

func TestFactoryAIClientApprovalRequest(t *testing.T) {
	fb := startFakeFactoryAI(t, func(method string) string {
		if method != "approval.request" {
			t.Errorf("method = %q, want approval.request", method)
		}
		return `{"jsonrpc":"2.0","id":1,"result":{"id":42}}`
	})
	c := testFactoryAIClient(fb.sock)
	id, err := c.approvalRequest("quote", "sha256:abc", "quote-approve", "proj-1")
	if err != nil {
		t.Fatalf("approvalRequest: %v", err)
	}
	if id != 42 {
		t.Fatalf("id = %d, want 42", id)
	}
	var req struct {
		Params map[string]any `json:"params"`
	}
	if err := json.Unmarshal([]byte(fb.requests()[0]), &req); err != nil {
		t.Fatalf("decode request: %v", err)
	}
	want := map[string]any{"subject_type": "quote", "subject_hash": "sha256:abc", "action": "quote-approve", "project_id": "proj-1"}
	if !reflect.DeepEqual(req.Params, want) {
		t.Fatalf("params = %#v, want %#v", req.Params, want)
	}
}

func TestFactoryAIClientTransitionAndAudit(t *testing.T) {
	fb := startFakeFactoryAI(t, func(method string) string {
		switch method {
		case "project.transition":
			return `{"jsonrpc":"2.0","id":1,"result":{"project_id":"proj-1","to_state":"S1","current_stage":"S1","status":"active"}}`
		case "audit.query":
			return `{"jsonrpc":"2.0","id":1,"result":{"events":[{"seq":7,"id":"evt-1","ts":"2026-11-28T00:00:00Z","type":"lead.created","entity":"lead","entity_id":"lead-abc","payload":{"source":"email"},"prev_hash":""}],"count":1,"next_after_seq":7}}`
		default:
			return fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"error":{"code":-32601,"message":"method not found: %s"}}`, method)
		}
	})
	c := testFactoryAIClient(fb.sock)
	tr, err := c.projectTransition("proj-1", "S1", "gate passed")
	if err != nil {
		t.Fatalf("projectTransition: %v", err)
	}
	if tr.CurrentStage != "S1" || tr.Status != "active" {
		t.Fatalf("unexpected transition result: %#v", tr)
	}
	audit, err := c.auditQuery("lead", "lead-abc", 3, 50)
	if err != nil {
		t.Fatalf("auditQuery: %v", err)
	}
	if audit.Count != 1 || len(audit.Events) != 1 || audit.NextAfterSeq != 7 {
		t.Fatalf("unexpected audit result: %#v", audit)
	}
	if audit.Events[0].Seq != 7 || audit.Events[0].Type != "lead.created" {
		t.Fatalf("unexpected event: %#v", audit.Events[0])
	}
}

func TestFactoryAIClientDisabled(t *testing.T) {
	c := &factoryAIClient{cfg: &config.Config{}}
	if _, err := c.leadList(); err == nil || !strings.Contains(err.Error(), "not enabled") {
		t.Fatalf("expected disabled error, got %v", err)
	}
}

func TestFactoryAISocketPath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("FUSION_FACTORY_AI_SOCKET", "")
	cfg := &config.Config{}
	want := filepath.Join(home, ".fusion", "factory-ai", "factory-ai.sock")
	if got := factoryAISocketPath(cfg); got != want {
		t.Errorf("default = %q, want %q", got, want)
	}
	cfg.FactoryAI.SocketPath = "/tmp/custom.sock"
	if got := factoryAISocketPath(cfg); got != "/tmp/custom.sock" {
		t.Errorf("cfg value = %q, want /tmp/custom.sock", got)
	}
	t.Setenv("FUSION_FACTORY_AI_SOCKET", "/tmp/env.sock")
	if got := factoryAISocketPath(cfg); got != "/tmp/env.sock" {
		t.Errorf("env override = %q, want /tmp/env.sock", got)
	}
}

func TestFactoryAIConfigLoad(t *testing.T) {
	defaultSocket := config.DefaultFactoryAISocketPath

	t.Run("absent section disabled", func(t *testing.T) {
		cfg := loadTestConfig(t, `{"server":{"port":11480}}`)
		if cfg.FactoryAI.Enabled {
			t.Error("absent section must stay disabled (opt-in)")
		}
		if cfg.FactoryAI.SocketPath != defaultSocket {
			t.Errorf("SocketPath = %q, want default %q", cfg.FactoryAI.SocketPath, defaultSocket)
		}
	})
	t.Run("present section opts in", func(t *testing.T) {
		cfg := loadTestConfig(t, `{"factory_ai":{}}`)
		if !cfg.FactoryAI.Enabled {
			t.Error("present section should default to enabled")
		}
		if cfg.FactoryAI.SocketPath != defaultSocket {
			t.Errorf("SocketPath = %q, want default %q", cfg.FactoryAI.SocketPath, defaultSocket)
		}
	})
	t.Run("explicit enabled false", func(t *testing.T) {
		cfg := loadTestConfig(t, `{"factory_ai":{"enabled":false}}`)
		if cfg.FactoryAI.Enabled {
			t.Error("explicit enabled=false must stay disabled")
		}
	})
	t.Run("socket override", func(t *testing.T) {
		cfg := loadTestConfig(t, `{"factory_ai":{"socket_path":"/tmp/bp.sock"}}`)
		if cfg.FactoryAI.SocketPath != "/tmp/bp.sock" {
			t.Errorf("SocketPath = %q, want /tmp/bp.sock", cfg.FactoryAI.SocketPath)
		}
		if !cfg.FactoryAI.Enabled {
			t.Error("present section should default to enabled")
		}
	})
}

func loadTestConfig(t *testing.T, body string) *config.Config {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(config.Path(dir), []byte(body), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	cfg, err := config.Load(dir)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	return cfg
}

func TestFactoryAICostsReportAggregatesProjectsAndRejectsMalformedRows(t *testing.T) {
	t.Run("aggregate", func(t *testing.T) {
		f := startFakeFactoryAI(t, func(method string) string {
			return `{"jsonrpc":"2.0","id":1,"result":{"rows":[{"project_id":"p-open","tokens_in":100,"tokens_out":30,"est_cost":1.25},{"project_id":"p-open","tokens_in":50,"tokens_out":20,"est_cost":0.75},{"project_id":"p-closed","tokens_in":5,"tokens_out":2,"est_cost":0.1}]}}`
		})
		got, err := testFactoryAIClient(f.sock).costsReport()
		if err != nil {
			t.Fatal(err)
		}
		if got["p-open"].TokensIn != 150 || got["p-open"].TokensOut != 50 || got["p-open"].ModelCost != 2 || !got["p-open"].Recorded {
			t.Fatalf("p-open aggregation = %+v", got["p-open"])
		}
		if got["p-closed"].ModelCost != 0.1 || !got["p-closed"].Recorded {
			t.Fatalf("closed project must survive client aggregation: %+v", got["p-closed"])
		}
		if !strings.Contains(f.requests()[0], `"method":"costs.report"`) || strings.Contains(f.requests()[0], `"project_id"`) {
			t.Fatalf("cost report must be one unfiltered call: %s", f.requests()[0])
		}
	})
	t.Run("missing project id fails visibly", func(t *testing.T) {
		f := startFakeFactoryAI(t, func(method string) string {
			return `{"jsonrpc":"2.0","id":1,"result":{"rows":[{"project_id":"","tokens_in":1,"tokens_out":1,"est_cost":0}]}}`
		})
		if _, err := testFactoryAIClient(f.sock).costsReport(); err == nil {
			t.Fatal("expected malformed cost row error")
		}
	})
	t.Run("missing or malformed rows fails visibly", func(t *testing.T) {
		for _, result := range []string{`{}`, `{"rows":{}}`} {
			f := startFakeFactoryAI(t, func(method string) string {
				return `{"jsonrpc":"2.0","id":1,"result":` + result + `}`
			})
			if _, err := testFactoryAIClient(f.sock).costsReport(); err == nil {
				t.Fatalf("expected malformed costs response error for %s", result)
			}
		}
	})
}
