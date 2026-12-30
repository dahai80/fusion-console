package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dahai80/fusion-console/internal/config"
)

// fakeDomainFactory is a scripted domain-factory control plane: an httptest server
// answering each POST body with respond(method)'s JSON-RPC response,
// recording every raw request body for wire-format assertions.
type fakeDomainFactory struct {
	url  string
	mu   sync.Mutex
	reqs []string
}

func startFakeDomainFactory(t *testing.T, respond func(method string) string) *fakeDomainFactory {
	t.Helper()
	fb := &fakeDomainFactory{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			return
		}
		fb.mu.Lock()
		fb.reqs = append(fb.reqs, string(body))
		fb.mu.Unlock()
		var req struct {
			Method string `json:"method"`
		}
		_ = json.Unmarshal(body, &req)
		if resp := respond(req.Method); resp != "" {
			_, _ = w.Write([]byte(resp))
		}
	}))
	fb.url = srv.URL
	t.Cleanup(srv.Close)
	return fb
}

func (fb *fakeDomainFactory) requests() []string {
	fb.mu.Lock()
	defer fb.mu.Unlock()
	return append([]string(nil), fb.reqs...)
}

func testDomainFactoryClient(endpoint string) *domainFactoryClient {
	return &domainFactoryClient{cfg: &config.Config{DomainFactory: config.DomainFactoryConfig{Enabled: true, URL: endpoint}}}
}

func TestDomainFactoryClientConfigGetSuccess(t *testing.T) {
	fb := startFakeDomainFactory(t, func(method string) string {
		if method != "config.get" {
			return fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"error":{"code":-32601,"message":"method not found: %s"}}`, method)
		}
		return `{"jsonrpc":"2.0","id":1,"result":{"Pipeline":{"Stages":[{"ID":"S0"}]}}}`
	})
	c := testDomainFactoryClient(fb.url)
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
		t.Fatalf("domain-factory client must not inject _auth: %s", reqs[0])
	}
}

func TestDomainFactoryClientNumericError(t *testing.T) {
	fb := startFakeDomainFactory(t, func(string) string {
		return `{"jsonrpc":"2.0","id":1,"error":{"code":-32000,"message":"lead: source must not be empty"}}`
	})
	c := testDomainFactoryClient(fb.url)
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
	want := "domain-factory rpc lead.create: code -32000: lead: source must not be empty"
	if rpcErr.Error() != want {
		t.Errorf("Error() = %q, want %q", rpcErr.Error(), want)
	}
}

func TestDomainFactoryClientDialFailure(t *testing.T) {
	endpoint := "http://127.0.0.1:1/svc/domain-factory/rpc" // nothing listens there
	c := testDomainFactoryClient(endpoint)
	_, err := c.leadList()
	if err == nil {
		t.Fatal("expected transport error")
	}
	var rpcErr *pipelineRPCError
	if errors.As(err, &rpcErr) {
		t.Fatalf("transport failure must not surface as pipelineRPCError: %v", err)
	}
	if !strings.Contains(err.Error(), endpoint) {
		t.Errorf("transport error should name the endpoint: %v", err)
	}
}

func TestDomainFactoryClientParamsExact(t *testing.T) {
	fb := startFakeDomainFactory(t, func(string) string {
		return `{"jsonrpc":"2.0","id":1,"result":{"id":"lead-abc","created":true,"status":"intake"}}`
	})
	c := testDomainFactoryClient(fb.url)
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
	// domain-factory decodes params with DisallowUnknownFields: empty optional
	// fields and injected extras must never reach the wire.
	want := map[string]any{"source": "email-x"}
	if !reflect.DeepEqual(req.Params, want) {
		t.Fatalf("params = %#v, want %#v", req.Params, want)
	}
}

func TestDomainFactoryClientLeadListArray(t *testing.T) {
	fb := startFakeDomainFactory(t, func(string) string {
		return `{"jsonrpc":"2.0","id":1,"result":[{"id":"lead-abc","source":"email","external_ref":"","title":"","status":"intake","raw_hash":"","created_at":"2026-11-28T00:00:00Z","updated_at":"2026-11-28T00:00:00Z"}]}`
	})
	c := testDomainFactoryClient(fb.url)
	rows, err := c.leadList()
	if err != nil {
		t.Fatalf("leadList: %v", err)
	}
	if len(rows) != 1 || rows[0].ID != "lead-abc" || rows[0].Status != "intake" {
		t.Fatalf("unexpected rows: %#v", rows)
	}
}

func TestDomainFactoryClientApprovalRequest(t *testing.T) {
	fb := startFakeDomainFactory(t, func(method string) string {
		if method != "approval.request" {
			t.Errorf("method = %q, want approval.request", method)
		}
		return `{"jsonrpc":"2.0","id":1,"result":{"id":42}}`
	})
	c := testDomainFactoryClient(fb.url)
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

func TestDomainFactoryClientTransitionAndAudit(t *testing.T) {
	fb := startFakeDomainFactory(t, func(method string) string {
		switch method {
		case "project.transition":
			return `{"jsonrpc":"2.0","id":1,"result":{"project_id":"proj-1","to_state":"S1","current_stage":"S1","status":"active"}}`
		case "audit.query":
			return `{"jsonrpc":"2.0","id":1,"result":{"events":[{"seq":7,"id":"evt-1","ts":"2026-11-28T00:00:00Z","type":"lead.created","entity":"lead","entity_id":"lead-abc","payload":{"source":"email"},"prev_hash":""}],"count":1,"next_after_seq":7}}`
		default:
			return fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"error":{"code":-32601,"message":"method not found: %s"}}`, method)
		}
	})
	c := testDomainFactoryClient(fb.url)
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

func TestDomainFactoryClientDisabled(t *testing.T) {
	c := &domainFactoryClient{cfg: &config.Config{}}
	if _, err := c.leadList(); err == nil || !strings.Contains(err.Error(), "not enabled") {
		t.Fatalf("expected disabled error, got %v", err)
	}
}

func TestDomainFactorySocketPath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("FUSION_DOMAIN_FACTORY_URL", "")
	cfg := &config.Config{}
	want := filepath.Join(home, ".fusion", "domain-factory", "domain-factory.sock")
	if got := domainFactorySocketPath(cfg); got != want {
		t.Errorf("default = %q, want %q", got, want)
	}
	cfg.DomainFactory.SocketPath = "/tmp/custom.sock"
	if got := domainFactorySocketPath(cfg); got != "/tmp/custom.sock" {
		t.Errorf("cfg value = %q, want /tmp/custom.sock", got)
	}
	t.Setenv("FUSION_DOMAIN_FACTORY_SOCKET", "/tmp/env.sock")
	if got := domainFactorySocketPath(cfg); got != "/tmp/env.sock" {
		t.Errorf("env override = %q, want /tmp/env.sock", got)
	}
}

func TestDomainFactoryConfigLoad(t *testing.T) {
	defaultSocket := config.DefaultDomainFactorySocketPath

	t.Run("absent section disabled", func(t *testing.T) {
		cfg := loadTestConfig(t, `{"server":{"port":11480}}`)
		if cfg.DomainFactory.Enabled {
			t.Error("absent section must stay disabled (opt-in)")
		}
		if cfg.DomainFactory.SocketPath != defaultSocket {
			t.Errorf("SocketPath = %q, want default %q", cfg.DomainFactory.SocketPath, defaultSocket)
		}
	})
	t.Run("present section opts in", func(t *testing.T) {
		cfg := loadTestConfig(t, `{"domain_factory":{}}`)
		if !cfg.DomainFactory.Enabled {
			t.Error("present section should default to enabled")
		}
		if cfg.DomainFactory.SocketPath != defaultSocket {
			t.Errorf("SocketPath = %q, want default %q", cfg.DomainFactory.SocketPath, defaultSocket)
		}
	})
	t.Run("explicit enabled false", func(t *testing.T) {
		cfg := loadTestConfig(t, `{"domain_factory":{"enabled":false}}`)
		if cfg.DomainFactory.Enabled {
			t.Error("explicit enabled=false must stay disabled")
		}
	})
	t.Run("socket override", func(t *testing.T) {
		cfg := loadTestConfig(t, `{"domain_factory":{"socket_path":"/tmp/bp.sock"}}`)
		if cfg.DomainFactory.SocketPath != "/tmp/bp.sock" {
			t.Errorf("SocketPath = %q, want /tmp/bp.sock", cfg.DomainFactory.SocketPath)
		}
		if !cfg.DomainFactory.Enabled {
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

func TestDomainFactoryCostsReportAggregatesProjectsAndRejectsMalformedRows(t *testing.T) {
	t.Run("aggregate", func(t *testing.T) {
		f := startFakeDomainFactory(t, func(method string) string {
			return `{"jsonrpc":"2.0","id":1,"result":{"rows":[{"project_id":"p-open","tokens_in":100,"tokens_out":30,"est_cost":1.25},{"project_id":"p-open","tokens_in":50,"tokens_out":20,"est_cost":0.75},{"project_id":"p-closed","tokens_in":5,"tokens_out":2,"est_cost":0.1}]}}`
		})
		got, err := testDomainFactoryClient(f.url).costsReport()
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
		f := startFakeDomainFactory(t, func(method string) string {
			return `{"jsonrpc":"2.0","id":1,"result":{"rows":[{"project_id":"","tokens_in":1,"tokens_out":1,"est_cost":0}]}}`
		})
		if _, err := testDomainFactoryClient(f.url).costsReport(); err == nil {
			t.Fatal("expected malformed cost row error")
		}
	})
	t.Run("missing or malformed rows fails visibly", func(t *testing.T) {
		for _, result := range []string{`{}`, `{"rows":{}}`} {
			f := startFakeDomainFactory(t, func(method string) string {
				return `{"jsonrpc":"2.0","id":1,"result":` + result + `}`
			})
			if _, err := testDomainFactoryClient(f.url).costsReport(); err == nil {
				t.Fatalf("expected malformed costs response error for %s", result)
			}
		}
	})
}

func TestLeadExportAndProjectListCachedWithinTTL(t *testing.T) {
	fb := startFakeDomainFactory(t, func(method string) string {
		switch method {
		case "lead.export":
			return `{"jsonrpc":"2.0","id":1,"result":{"rows":[{"id":"l1","canonical_id":"c1","record":{"title":"T"}}],"hidden_count":0}}`
		case "project.list":
			return `{"jsonrpc":"2.0","id":1,"result":[{"id":"p1","lead_id":"l1"}]}`
		default:
			return `{"jsonrpc":"2.0","id":1,"error":{"code":-32601,"message":"method not found"}}`
		}
	})
	c := testDomainFactoryClient(fb.url)

	if _, err := c.leadExport(); err != nil {
		t.Fatalf("leadExport 1: %v", err)
	}
	if _, err := c.leadExport(); err != nil {
		t.Fatalf("leadExport 2: %v", err)
	}
	if _, err := c.projectList(); err != nil {
		t.Fatalf("projectList 1: %v", err)
	}
	if _, err := c.projectList(); err != nil {
		t.Fatalf("projectList 2: %v", err)
	}

	reqs := fb.requests()
	exportCalls, listCalls := 0, 0
	for _, body := range reqs {
		var req struct {
			Method string `json:"method"`
		}
		if err := json.Unmarshal([]byte(body), &req); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		switch req.Method {
		case "lead.export":
			exportCalls++
		case "project.list":
			listCalls++
		}
	}
	if exportCalls != 1 {
		t.Fatalf("lead.export called %d times within TTL, want 1", exportCalls)
	}
	if listCalls != 1 {
		t.Fatalf("project.list called %d times within TTL, want 1", listCalls)
	}
}

func TestLeadExportCacheExpiresAfterTTL(t *testing.T) {
	fb := startFakeDomainFactory(t, func(string) string {
		return `{"jsonrpc":"2.0","id":1,"result":{"rows":[],"hidden_count":0}}`
	})
	c := testDomainFactoryClient(fb.url)
	c.exportTTL = 5 * time.Millisecond
	if _, err := c.leadExport(); err != nil {
		t.Fatalf("leadExport 1: %v", err)
	}
	time.Sleep(10 * time.Millisecond)
	if _, err := c.leadExport(); err != nil {
		t.Fatalf("leadExport 2: %v", err)
	}
	// Stale-while-revalidate: the expired call answers from the stale
	// snapshot and revalidates in the background; wait for that refresh.
	deadline := time.Now().Add(2 * time.Second)
	for len(fb.requests()) < 2 {
		if time.Now().After(deadline) {
			t.Fatalf("lead.export called %d times after TTL expiry, want 2", len(fb.requests()))
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestLeadExportErrorNotCached(t *testing.T) {
	calls := 0
	fb := startFakeDomainFactory(t, func(string) string {
		calls++
		return `{"jsonrpc":"2.0","id":1,"error":{"code":-32000,"message":"boom"}}`
	})
	c := testDomainFactoryClient(fb.url)
	if _, err := c.leadExport(); err == nil {
		t.Fatal("expected error")
	}
	if _, err := c.leadExport(); err == nil {
		t.Fatal("expected second error")
	}
	if got := len(fb.requests()); got != 2 {
		t.Fatalf("lead.export called %d times despite errors, want 2 (errors must not be cached)", got)
	}
}

func TestLeadExportServesStaleWhileRefreshing(t *testing.T) {
	var payloadMu sync.Mutex
	payload := `{"jsonrpc":"2.0","id":1,"result":{"rows":[{"id":"l1","title":"T1"}],"hidden_count":0}}`
	blocking := false
	release := make(chan struct{})
	fb := startFakeDomainFactory(t, func(string) string {
		payloadMu.Lock()
		block := blocking
		p := payload
		payloadMu.Unlock()
		if block {
			<-release
		}
		return p
	})
	c := testDomainFactoryClient(fb.url)

	if _, err := c.leadExport(); err != nil {
		t.Fatalf("leadExport warm: %v", err)
	}

	payloadMu.Lock()
	payload = `{"jsonrpc":"2.0","id":1,"result":{"rows":[{"id":"l1","title":"T2"}],"hidden_count":0}}`
	blocking = true
	payloadMu.Unlock()
	c.exportTTL = 5 * time.Millisecond
	time.Sleep(10 * time.Millisecond)

	// Expired cache must answer from the stale snapshot immediately while a
	// background refresh (blocked on release here) runs.
	type call struct {
		res leadExportResult
		err error
	}
	done := make(chan call, 1)
	go func() {
		res, err := c.leadExport()
		done <- call{res, err}
	}()
	select {
	case got := <-done:
		if got.err != nil {
			t.Fatalf("stale leadExport: %v", got.err)
		}
		if len(got.res.Rows) != 1 || got.res.Rows[0].Title != "T1" {
			t.Fatalf("stale leadExport title = %+v, want T1", got.res.Rows)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("expired-cache leadExport blocked on the daemon; want stale answer")
	}

	close(release)
	deadline := time.Now().Add(2 * time.Second)
	for {
		res, err := c.leadExport()
		if err != nil {
			t.Fatalf("leadExport after refresh: %v", err)
		}
		if len(res.Rows) == 1 && res.Rows[0].Title == "T2" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("cache never refreshed to T2 in background")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestWarmReadCachesPrefetchesExportAndProjects(t *testing.T) {
	fb := startFakeDomainFactory(t, func(method string) string {
		switch method {
		case "lead.export":
			return `{"jsonrpc":"2.0","id":1,"result":{"rows":[],"hidden_count":0}}`
		case "project.list":
			return `{"jsonrpc":"2.0","id":1,"result":[]}`
		default:
			return `{"jsonrpc":"2.0","id":1,"error":{"code":-32601,"message":"method not found"}}`
		}
	})
	c := testDomainFactoryClient(fb.url)
	c.warmReadCaches()
	if _, err := c.leadExport(); err != nil {
		t.Fatalf("leadExport after warm: %v", err)
	}
	if _, err := c.projectList(); err != nil {
		t.Fatalf("projectList after warm: %v", err)
	}
	if got := len(fb.requests()); got != 2 {
		t.Fatalf("warm should prefetch both reads, got %d requests", got)
	}
}
