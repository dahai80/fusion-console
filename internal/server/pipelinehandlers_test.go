package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/dahai80/fusion-console/internal/config"
)

// PascalCase config.get result as factory-ai emits it (no json tags on its
// config struct) — the adapter must not assume yaml snake_case keys.
const testBPConfigGet = `{"Team":{"Workers":[` +
	`{"Name":"req","CLI":"claude","ProviderPolicy":"local-only","ModelFamily":"glm","WorkDir":"/w/req"},` +
	`{"Name":"prd","CLI":"claude","ProviderPolicy":"local-only","ModelFamily":"glm","WorkDir":"/w/prd"},` +
	`{"Name":"valid","CLI":"codex","ProviderPolicy":"cloud-allowed-with-approval","ModelFamily":"kimi","WorkDir":"/w/valid"}]},` +
	`"Pipeline":{"Gates":[{"ID":"G1","Type":"human"},{"ID":"G2","Type":"review"}],"Stages":[` +
	`{"ID":"S0","Role":"req","Gates":[],"Inputs":[],"Outputs":["requirements-brief"],"Reviews":[]},` +
	`{"ID":"S1","Role":"req","Gates":["G1"],"Inputs":["requirements-brief"],"Outputs":["quote.md"],"Reviews":["quote"]},` +
	`{"ID":"S2","Role":"prd","Gates":[],"Inputs":["award-plan"],"Outputs":["prd.md"],"Reviews":[]},` +
	`{"ID":"S4","Role":"valid","Gates":["G2"],"Inputs":["acceptance-pack"],"Outputs":["acceptance-report.md"],"Reviews":["acceptance-report"]}]},` +
	`"Sources":{"client@example.com":{"Kind":"email"}}}`

const testBPReadiness = `{"open":false,"items":[` +
	`{"id":"P1","name":"config integrity","status":"pass","detail":"ok","checked_at":"2026-11-28T10:00:00Z"},` +
	`{"id":"P2","name":"project template","status":"fail","detail":"template missing deploy/","checked_at":"2026-11-28T10:00:00Z"}]}`

const testBPLeads = `[{"id":"lead-1","source":"email","external_ref":"ref-1","title":"ERP lead","status":"intake","raw_hash":"","created_at":"2026-11-28T09:00:00Z","updated_at":"2026-11-28T09:00:00Z"}]`

const testBPProjects = `[` +
	`{"id":"proj-1","lead_id":"lead-1","code":"ai-1001","repo_url":"","status":"active","created_at":"t1"},` +
	`{"id":"proj-2","lead_id":"lead-2","code":"ai-1002","repo_url":"","status":"archived","created_at":"t2","archived_at":"2026-12-07T07:57:20Z"},` +
	`{"id":"proj-3","lead_id":"lead-3","code":"ai-1003","repo_url":"","status":"rejected","created_at":"t3"},` +
	`{"id":"proj-4","lead_id":"lead-4","code":"ai-1004","repo_url":"","status":"active","created_at":"t4"}]`

const testBPAuditAll = `{"events":[` +
	`{"seq":1,"id":"e1","ts":"t","type":"stage.started","entity":"project","entity_id":"proj-1","payload":{"stage_id":"S1","to_state":"running"}},` +
	`{"seq":2,"id":"e2","ts":"t","type":"stage.started","entity":"project","entity_id":"proj-2","payload":{"stage_id":"S0","to_state":"running"}},` +
	`{"seq":3,"id":"e3","ts":"t","type":"stage.completed","entity":"project","entity_id":"proj-2","payload":{"stage_id":"S0","from_state":"running"}},` +
	`{"seq":4,"id":"e4","ts":"t","type":"project.archived","entity":"project","entity_id":"proj-2","payload":{"stage_id":"S0"}},` +
	`{"seq":5,"id":"e5","ts":"t","type":"project.rejected","entity":"project","entity_id":"proj-3","payload":{"reason":"below policy floor","stage_id":"S1"}},` +
	`{"seq":6,"id":"e6","ts":"t","type":"stage.started","entity":"project","entity_id":"proj-4","payload":{"stage_id":"S1","to_state":"running"}},` +
	`{"seq":7,"id":"e7","ts":"t","type":"gate.failed","entity":"project","entity_id":"proj-4","payload":{"stage_id":"S1","from_state":"running","to_state":"blocked"}}` +
	`],"count":7,"next_after_seq":7}`

func rpcResult(result string) string {
	return `{"jsonrpc":"2.0","id":1,"result":` + result + `}`
}

func rpcErr(code int, msg string) string {
	return fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"error":{"code":%d,"message":%q}}`, code, msg)
}

// newPipelineTestServer builds a Server wired to a fake factory-ai socket with
// the integration enabled and ambient socket env neutralized. Business tree
// roots (FUSION_BUSINESS_CONFIG_ROOT / FUSION_BUSINESS_DIR) stay caller-owned
// — several tests point them at fixture trees.
func newPipelineTestServer(t *testing.T, endpoint string) *Server {
	t.Helper()
	t.Setenv("FUSION_FACTORY_AI_URL", "")
	// SocketPath mirrors the endpoint so daemon-lifecycle tests (health dial
	// on a nonexistent socket) stay isolated from a real local daemon; RPC
	// tests only exercise the URL transport.
	return &Server{
		cfg:       &config.Config{FactoryAI: config.FactoryAIConfig{Enabled: true, URL: endpoint, SocketPath: endpoint}},
		factoryAI: testFactoryAIClient(endpoint),
	}
}

func fakeRequestMethods(t *testing.T, fb *fakeFactoryAI) []string {
	t.Helper()
	var out []string
	for _, line := range fb.requests() {
		var req struct {
			Method string `json:"method"`
		}
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			t.Fatalf("decode recorded request %q: %v", line, err)
		}
		out = append(out, req.Method)
	}
	return out
}

func fakeRequestParams(t *testing.T, line string) map[string]any {
	t.Helper()
	var req struct {
		Params map[string]any `json:"params"`
	}
	if err := json.Unmarshal([]byte(line), &req); err != nil {
		t.Fatalf("decode request %q: %v", line, err)
	}
	return req.Params
}

func decodeBody(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response body %q: %v", rec.Body.String(), err)
	}
	return body
}

func TestPipelineStateAggregates(t *testing.T) {
	dir := t.TempDir() // config root with no docs tree: hash lookups miss, that is fine here
	t.Setenv("FUSION_BUSINESS_CONFIG_ROOT", dir)
	emptyApproval := rpcResult(`{"approvals":[],"count":0}`)
	fb := startFakeFactoryAI(t, func(method string) string {
		switch method {
		case "config.get":
			return rpcResult(testBPConfigGet)
		case "readiness.status":
			return rpcResult(testBPReadiness)
		case "lead.list":
			return rpcResult(testBPLeads)
		case "project.list":
			return rpcResult(testBPProjects)
		case "audit.query":
			return rpcResult(testBPAuditAll)
		case "approval.list":
			return emptyApproval
		case "outbound.list":
			return rpcResult(`{"deliveries":[],"count":0}`)
		case "run.list":
			return rpcResult(`{"runs":[],"count":0}`)
		default:
			return rpcErr(-32601, "method not found: "+method)
		}
	})
	s := newPipelineTestServer(t, fb.url)
	rec := httptest.NewRecorder()
	s.handlePipelineState(rec, httptest.NewRequest("GET", "/api/pipeline/state", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	if body["source"] != "api" {
		t.Fatalf("source = %v, want api", body["source"])
	}
	cfgMap, ok := body["config"].(map[string]any)
	if !ok {
		t.Fatalf("missing config object: %v", body)
	}

	// setup: readiness pass -> done + probe ok; fail -> pending + probe fail
	setup, ok := cfgMap["setup"].([]any)
	if !ok || len(setup) != 2 {
		t.Fatalf("setup = %#v", cfgMap["setup"])
	}
	p1 := setup[0].(map[string]any)
	if p1["id"] != "P1" || p1["status"] != "done" {
		t.Errorf("P1 = %#v, want id P1 status done", p1)
	}
	probe1 := p1["probe"].(map[string]any)
	if probe1["status"] != "ok" {
		t.Errorf("P1 probe = %#v, want ok", probe1)
	}
	p2 := setup[1].(map[string]any)
	if p2["status"] != "pending" {
		t.Errorf("P2 status = %v, want pending (TS SetupItem has no fail status)", p2["status"])
	}
	probe2 := p2["probe"].(map[string]any)
	if probe2["status"] != "fail" || probe2["detail"] != "template missing deploy/" {
		t.Errorf("P2 probe = %#v", probe2)
	}

	// sources: PascalCase Sources{} -> snake sources[]
	sources, ok := cfgMap["sources"].([]any)
	if !ok || len(sources) != 1 {
		t.Fatalf("sources = %#v", cfgMap["sources"])
	}
	src := sources[0].(map[string]any)
	if src["id"] != "client@example.com" || src["kind"] != "email" {
		t.Errorf("source = %#v", src)
	}

	// stages: PascalCase Stages[] -> snake stages[] with merged docs and gate
	stages, ok := cfgMap["stages"].([]any)
	if !ok || len(stages) != 4 {
		t.Fatalf("stages = %#v", cfgMap["stages"])
	}
	s1 := stages[1].(map[string]any)
	if s1["id"] != "S1" || s1["role"] != "req" {
		t.Errorf("S1 = %#v", s1)
	}
	wantDocs := []any{"requirements-brief", "quote.md"}
	if !reflect.DeepEqual(s1["docs"], wantDocs) {
		t.Errorf("S1 docs = %#v, want %#v (inputs+outputs merged)", s1["docs"], wantDocs)
	}
	gate := s1["gate"].(map[string]any)
	if gate["human"] != true || gate["artifact"] != "quote-*.md" {
		t.Errorf("S1 gate = %#v, want human gate on quote-*.md (G1 binding)", gate)
	}
	s0 := stages[0].(map[string]any)
	if _, hasGate := s0["gate"]; hasGate {
		t.Errorf("S0 must have no gate (no binding): %#v", s0)
	}

	// leads: created_at surfaces as receivedAt for the TS type
	leads, ok := cfgMap["leads"].([]any)
	if !ok || len(leads) != 1 {
		t.Fatalf("leads = %#v", cfgMap["leads"])
	}
	lead := leads[0].(map[string]any)
	if lead["id"] != "lead-1" || lead["state"] != "intake" || lead["receivedAt"] != "2026-11-28T09:00:00Z" {
		t.Errorf("lead = %#v", lead)
	}

	// tasks: state derived from project.status + event trail
	tasks, ok := cfgMap["tasks"].([]any)
	if !ok || len(tasks) != 4 {
		t.Fatalf("tasks = %#v", cfgMap["tasks"])
	}
	states := map[string]map[string]any{}
	for _, raw := range tasks {
		task := raw.(map[string]any)
		states[task["id"].(string)] = task
	}
	if task := states["ai-1001"]; task["state"] != "approval" || task["stageId"] != "S1" || task["worker"] != "req" {
		t.Errorf("ai-1001 = %#v, want approval at S1 by req (open stage with a G1 gate binding, Ruling 10)", task)
	}
	if task := states["ai-1002"]; task["state"] != "done" || task["stageId"] != "S0" {
		t.Errorf("ai-1002 = %#v, want done at S0 (archived)", task)
	}
	if task := states["ai-1003"]; task["state"] != "rejected" {
		t.Errorf("ai-1003 = %#v, want rejected (terminal status)", task)
	}
	if detail, _ := states["ai-1003"]["detail"].(string); !strings.Contains(detail, "below policy floor") {
		t.Errorf("ai-1003 detail = %v, want the reject reason", detail)
	}
	// finished_at feeds the done bar's "most recent deliveries" row.
	if got := states["ai-1002"]["finished_at"]; got != "2026-12-07T07:57:20Z" {
		t.Errorf("ai-1002 finished_at = %v, want archived_at", got)
	}
	if got := states["ai-1003"]["finished_at"]; got != "t" {
		t.Errorf("ai-1003 finished_at = %v, want the newest event ts", got)
	}
	if _, has := states["ai-1001"]["finished_at"]; has {
		t.Errorf("ai-1001 finished_at present on an open project")
	}
	if task := states["ai-1004"]; task["state"] != "gated" || task["stageId"] != "S1" {
		t.Errorf("ai-1004 = %#v, want gated at S1 (gate.failed after start)", task)
	}
	docs := states["ai-1001"]["docs"].(map[string]any)
	if !reflect.DeepEqual(docs, map[string]any{"quote.md": "pending"}) {
		t.Errorf("ai-1001 docs = %#v, want declared outputs pending (Ruling 6)", docs)
	}
}

func TestPipelineStateApprovalPending(t *testing.T) {
	root := t.TempDir()
	t.Setenv("FUSION_BUSINESS_CONFIG_ROOT", root)
	docsDir := filepath.Join(root, "ai-1001", "docs")
	if err := os.MkdirAll(docsDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	quote := []byte("quote body v1\n")
	if err := os.WriteFile(filepath.Join(docsDir, "quote-ai-1001.md"), quote, 0o644); err != nil {
		t.Fatalf("write artifact: %v", err)
	}
	sum := sha256.Sum256(quote)
	hash := hex.EncodeToString(sum[:])
	activeProject := `[{"id":"proj-1","lead_id":"lead-1","code":"ai-1001","repo_url":"","status":"active","created_at":"t1"}]`
	auditOpenS1 := `{"events":[{"seq":1,"id":"e1","ts":"t","type":"stage.started","entity":"project","entity_id":"proj-1","payload":{"stage_id":"S1"}}],"count":1,"next_after_seq":1}`
	pending := rpcResult(fmt.Sprintf(`{"approvals":[{"id":7,"ref":"apr-1","subject_type":"quote-approve","subject_hash":%q,"action":"quote-approve","status":"pending","requested_at":"t"}],"count":1}`, hash))
	fb := startFakeFactoryAI(t, func(method string) string {
		switch method {
		case "config.get":
			return rpcResult(testBPConfigGet)
		case "readiness.status":
			return rpcResult(testBPReadiness)
		case "lead.list":
			return rpcResult(`[]`)
		case "project.list":
			return rpcResult(activeProject)
		case "audit.query":
			return rpcResult(auditOpenS1)
		case "approval.list":
			return pending
		case "outbound.list":
			return rpcResult(`{"deliveries":[],"count":0}`)
		case "run.list":
			return rpcResult(`{"runs":[],"count":0}`)
		default:
			return rpcErr(-32601, "method not found: "+method)
		}
	})
	s := newPipelineTestServer(t, fb.url)
	rec := httptest.NewRecorder()
	s.handlePipelineState(rec, httptest.NewRequest("GET", "/api/pipeline/state", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	tasks := body["config"].(map[string]any)["tasks"].([]any)
	if len(tasks) != 1 {
		t.Fatalf("tasks = %#v", tasks)
	}
	task := tasks[0].(map[string]any)
	if task["state"] != "approval" {
		t.Fatalf("state = %v, want approval (pending approval bound to current artifact hash)", task["state"])
	}
}

func TestPipelineStateOffline(t *testing.T) {
	t.Run("dial failure", func(t *testing.T) {
		sock := filepath.Join(t.TempDir(), "missing.sock")
		s := newPipelineTestServer(t, sock)
		rec := httptest.NewRecorder()
		s.handlePipelineState(rec, httptest.NewRequest("GET", "/api/pipeline/state", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 offline envelope", rec.Code)
		}
		if body := decodeBody(t, rec); body["source"] != "offline" {
			t.Fatalf("body = %s, want {\"source\":\"offline\"}", rec.Body.String())
		}
	})
	t.Run("integration disabled", func(t *testing.T) {
		s := &Server{cfg: &config.Config{}}
		rec := httptest.NewRecorder()
		s.handlePipelineState(rec, httptest.NewRequest("GET", "/api/pipeline/state", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		if body := decodeBody(t, rec); body["source"] != "offline" {
			t.Fatalf("body = %s, want offline", rec.Body.String())
		}
	})
}

func TestPipelineStateRPCErrorFailsVisible(t *testing.T) {
	fb := startFakeFactoryAI(t, func(string) string {
		return rpcErr(-32000, "readiness not initialized")
	})
	s := newPipelineTestServer(t, fb.url)
	rec := httptest.NewRecorder()
	s.handlePipelineState(rec, httptest.NewRequest("GET", "/api/pipeline/state", nil))
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502 (daemon answered with an error — not offline)", rec.Code)
	}
	if body := decodeBody(t, rec); body["error"] != "readiness not initialized" {
		t.Fatalf("body = %s", rec.Body.String())
	}
}

func TestPipelineLeadSubmit(t *testing.T) {
	fb := startFakeFactoryAI(t, func(method string) string {
		if method != "lead.create" {
			return rpcErr(-32601, "method not found: "+method)
		}
		return rpcResult(`{"id":"lead-abc","created":true,"status":"intake"}`)
	})
	s := newPipelineTestServer(t, fb.url)
	body := `{"source":"email","external_ref":"ref-9","title":"ERP","raw":"need","attachments":{"a.txt":"x"}}`
	rec := httptest.NewRecorder()
	s.handlePipelineLeadSubmit(rec, httptest.NewRequest("POST", "/api/pipeline/lead", strings.NewReader(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
	}
	got := decodeBody(t, rec)
	want := map[string]any{"id": "lead-abc", "created": true, "status": "intake"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("result = %#v, want %#v (verbatim passthrough)", got, want)
	}
	params := fakeRequestParams(t, fb.requests()[0])
	wantParams := map[string]any{
		"source": "email", "external_ref": "ref-9", "title": "ERP", "raw": "need",
		"attachments": map[string]any{"a.txt": "x"},
	}
	if !reflect.DeepEqual(params, wantParams) {
		t.Fatalf("params = %#v, want %#v", params, wantParams)
	}
}

func TestPipelineLeadSubmitEmptySource(t *testing.T) {
	fb := startFakeFactoryAI(t, func(string) string { return rpcResult(`{}`) })
	s := newPipelineTestServer(t, fb.url)
	rec := httptest.NewRecorder()
	s.handlePipelineLeadSubmit(rec, httptest.NewRequest("POST", "/api/pipeline/lead", strings.NewReader(`{"source":""}`)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
	if len(fb.requests()) != 0 {
		t.Fatalf("empty source must not reach the daemon, got %d calls", len(fb.requests()))
	}
}

func TestPipelineLeadSubmitFactoryAIError(t *testing.T) {
	fb := startFakeFactoryAI(t, func(string) string {
		return rpcErr(-32000, "lead: unsafe external_ref name")
	})
	s := newPipelineTestServer(t, fb.url)
	rec := httptest.NewRecorder()
	s.handlePipelineLeadSubmit(rec, httptest.NewRequest("POST", "/api/pipeline/lead", strings.NewReader(`{"source":"email","external_ref":"../evil"}`)))
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502", rec.Code)
	}
	if body := decodeBody(t, rec); body["error"] != "lead: unsafe external_ref name" {
		t.Fatalf("error = %v, want the raw factory-ai message", body["error"])
	}
}

func TestPipelineLeadOpProject(t *testing.T) {
	fb := startFakeFactoryAI(t, func(method string) string {
		if method != "project.create" {
			return rpcErr(-32601, "method not found: "+method)
		}
		return rpcResult(`{"id":"proj-9","lead_id":"lead-1","code":"ai-0042","status":"active"}`)
	})
	s := newPipelineTestServer(t, fb.url)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/api/pipeline/lead/lead-1/op", strings.NewReader(`{"op":"project"}`))
	req.SetPathValue("id", "lead-1")
	s.handlePipelineLeadOp(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
	}
	got := decodeBody(t, rec)
	want := map[string]any{"id": "proj-9", "lead_id": "lead-1", "code": "ai-0042", "status": "active"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("result = %#v, want %#v", got, want)
	}
	params := fakeRequestParams(t, fb.requests()[0])
	if !reflect.DeepEqual(params, map[string]any{"lead_id": "lead-1"}) {
		t.Fatalf("params = %#v", params)
	}
}

func TestPipelineLeadOpBareLeadReject(t *testing.T) {
	fb := startFakeFactoryAI(t, func(string) string { return rpcResult(`{}`) })
	s := newPipelineTestServer(t, fb.url)
	for _, op := range []string{"reject", "lose"} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/api/pipeline/lead/lead-1/op", strings.NewReader(`{"op":"`+op+`"}`))
		req.SetPathValue("id", "lead-1")
		s.handlePipelineLeadOp(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("op %s: status = %d, want 400 (Ruling 7)", op, rec.Code)
		}
		if body := decodeBody(t, rec); !strings.Contains(body["error"].(string), "project") {
			t.Errorf("op %s: error = %v, want an honest pointer to project ops", op, body["error"])
		}
	}
	if len(fb.requests()) != 0 {
		t.Fatalf("bare-lead reject/lose must not reach the daemon (Ruling 7)")
	}
	rec := httptest.NewRecorder()
	reqUnknown := httptest.NewRequest("POST", "/api/pipeline/lead/lead-1/op", strings.NewReader(`{"op":"nonsense"}`))
	reqUnknown.SetPathValue("id", "lead-1")
	s.handlePipelineLeadOp(rec, reqUnknown)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown op: status = %d, want 400", rec.Code)
	}
}

// gateTestDaemon wires a fake daemon for gate-handler tests: active project
// ai-1001 sitting in S1 (G1 human gate, quote artifact on disk).
func gateTestDaemon(t *testing.T, transitionResp string) (*fakeFactoryAI, string) {
	return gateTestDaemonConfig(t, testBPConfigGet, transitionResp)
}

// gateTestDaemonConfig is gateTestDaemon with a caller-supplied config.get
// payload (for multi-gate stage variants).
func gateTestDaemonConfig(t *testing.T, configGet, transitionResp string) (*fakeFactoryAI, string) {
	t.Helper()
	root := t.TempDir()
	t.Setenv("FUSION_BUSINESS_CONFIG_ROOT", root)
	docsDir := filepath.Join(root, "ai-1001", "docs")
	if err := os.MkdirAll(docsDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	quote := []byte("quote body v1\n")
	quotePath := filepath.Join(docsDir, "quote-ai-1001.md")
	if err := os.WriteFile(quotePath, quote, 0o644); err != nil {
		t.Fatalf("write artifact: %v", err)
	}
	sum := sha256.Sum256(quote)
	fb := startFakeFactoryAI(t, func(method string) string {
		switch method {
		case "config.get":
			return rpcResult(configGet)
		case "project.list":
			return rpcResult(`[{"id":"proj-1","lead_id":"lead-1","code":"ai-1001","repo_url":"","status":"active","created_at":"t1"}]`)
		case "audit.query":
			return rpcResult(`{"events":[{"seq":1,"id":"e1","ts":"t","type":"stage.started","entity":"project","entity_id":"proj-1","payload":{"stage_id":"S1"}}],"count":1,"next_after_seq":1}`)
		case "approval.request":
			return rpcResult(`{"id":42}`)
		case "approval.decide":
			return rpcResult(`{"id":42,"decision":"approve"}`)
		case "project.transition":
			return transitionResp
		case "review.submit":
			return rpcResult(`{"id":"rev-1","project_id":"proj-1","reviewer_model_family":"kimi"}`)
		default:
			return rpcErr(-32601, "method not found: "+method)
		}
	})
	return fb, hex.EncodeToString(sum[:])
}

func TestPipelineGateApproveSequence(t *testing.T) {
	fb, hash := gateTestDaemon(t, rpcResult(`{"project_id":"proj-1","to_state":"S2","current_stage":"S2","status":"active"}`))
	s := newPipelineTestServer(t, fb.url)
	rec := httptest.NewRecorder()
	gateReq := httptest.NewRequest("POST", "/api/pipeline/task/ai-1001/gate", strings.NewReader(`{"action":"approve"}`))
	gateReq.SetPathValue("id", "ai-1001")
	s.handlePipelineGate(rec, gateReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
	}
	if body := decodeBody(t, rec); body["ok"] != true {
		t.Fatalf("body = %s, want ok:true", rec.Body.String())
	}

	// Ruling 4: the human-gate approve legs must run in order, back to back:
	// approval.request -> approval.decide -> project.transition.
	methods := fakeRequestMethods(t, fb)
	wantTail := []string{"approval.request", "approval.decide", "project.transition"}
	tail := methods[len(methods)-3:]
	if !reflect.DeepEqual(tail, wantTail) {
		t.Fatalf("request tail = %v, want %v (all methods: %v)", tail, wantTail, methods)
	}
	byMethod := map[string]string{}
	for _, line := range fb.requests() {
		var req struct {
			Method string `json:"method"`
		}
		_ = json.Unmarshal([]byte(line), &req)
		byMethod[req.Method] = line
	}
	reqParams := fakeRequestParams(t, byMethod["approval.request"])
	wantReq := map[string]any{"subject_type": "quote-approve", "subject_hash": hash, "action": "quote-approve", "project_id": "proj-1"}
	if !reflect.DeepEqual(reqParams, wantReq) {
		t.Fatalf("approval.request params = %#v, want %#v", reqParams, wantReq)
	}
	decideParams := fakeRequestParams(t, byMethod["approval.decide"])
	wantDecide := map[string]any{"id": float64(42), "decision": "approve"}
	if !reflect.DeepEqual(decideParams, wantDecide) {
		t.Fatalf("approval.decide params = %#v, want %#v (int64 rowid from request)", decideParams, wantDecide)
	}
	trParams := fakeRequestParams(t, byMethod["project.transition"])
	wantTr := map[string]any{"project_id": "proj-1", "to_state": "S2", "reason": "gate approved via console"}
	if !reflect.DeepEqual(trParams, wantTr) {
		t.Fatalf("project.transition params = %#v, want %#v (next declared stage)", trParams, wantTr)
	}
}

// TestPipelineGatePriceOverride pins the M3a quote price capture at G1: a
// non-blank price rides approval.decide as price_override (trimmed); a blank
// price keeps the legacy no-price decide (key absent on the wire).
func TestPipelineGatePriceOverride(t *testing.T) {
	fb, _ := gateTestDaemon(t, rpcResult(`{"project_id":"proj-1","to_state":"S2","current_stage":"S2","status":"active"}`))
	s := newPipelineTestServer(t, fb.url)
	rec := httptest.NewRecorder()
	gateReq := httptest.NewRequest("POST", "/api/pipeline/task/ai-1001/gate", strings.NewReader(`{"action":"approve","price":" 12800.00 "}`))
	gateReq.SetPathValue("id", "ai-1001")
	s.handlePipelineGate(rec, gateReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("priced approve: status = %d, body %s", rec.Code, rec.Body.String())
	}
	byMethod := map[string]string{}
	for _, line := range fb.requests() {
		var req struct {
			Method string `json:"method"`
		}
		_ = json.Unmarshal([]byte(line), &req)
		byMethod[req.Method] = line
	}
	decideParams := fakeRequestParams(t, byMethod["approval.decide"])
	wantDecide := map[string]any{"id": float64(42), "decision": "approve", "price_override": "12800.00"}
	if !reflect.DeepEqual(decideParams, wantDecide) {
		t.Fatalf("priced approval.decide params = %#v, want %#v", decideParams, wantDecide)
	}
	reqParams := fakeRequestParams(t, byMethod["approval.request"])
	if reqParams["project_id"] != "proj-1" {
		t.Fatalf("priced approval.request must carry project_id, got %#v", reqParams)
	}

	// Blank price = decide without price (existing behavior, key absent).
	fb2, _ := gateTestDaemon(t, rpcResult(`{"project_id":"proj-1","to_state":"S2","current_stage":"S2","status":"active"}`))
	s2 := newPipelineTestServer(t, fb2.url)
	rec2 := httptest.NewRecorder()
	blankReq := httptest.NewRequest("POST", "/api/pipeline/task/ai-1001/gate", strings.NewReader(`{"action":"approve","price":"   "}`))
	blankReq.SetPathValue("id", "ai-1001")
	s2.handlePipelineGate(rec2, blankReq)
	if rec2.Code != http.StatusOK {
		t.Fatalf("blank-price approve: status = %d, body %s", rec2.Code, rec2.Body.String())
	}
	blankParams := map[string]string{}
	for _, line := range fb2.requests() {
		var req struct {
			Method string `json:"method"`
		}
		_ = json.Unmarshal([]byte(line), &req)
		blankParams[req.Method] = line
	}
	got := fakeRequestParams(t, blankParams["approval.decide"])
	if _, present := got["price_override"]; present {
		t.Fatalf("blank price must omit price_override, got %#v", got)
	}
}

// TestPipelineGateMultiLegApprove pins BP-10: a stage binding TWO
// action-bearing gates (S1 = G1 quote-approve + G1b award, the real
// pipeline.yaml shape) must file BOTH approval legs in one approve call,
// with the operator price riding only the first leg.
func TestPipelineGateMultiLegApprove(t *testing.T) {
	cfg := strings.Replace(testBPConfigGet,
		`"ID":"S1","Role":"req","Gates":["G1"]`,
		`"ID":"S1","Role":"req","Gates":["G1","G1b"]`, 1)
	if cfg == testBPConfigGet {
		t.Fatalf("multi-gate config substitution did not apply")
	}
	fb, hash := gateTestDaemonConfig(t, cfg, rpcResult(`{"project_id":"proj-1","to_state":"S2","current_stage":"S2","status":"active"}`))
	s := newPipelineTestServer(t, fb.url)
	rec := httptest.NewRecorder()
	gateReq := httptest.NewRequest("POST", "/api/pipeline/task/ai-1001/gate", strings.NewReader(`{"action":"approve","price":" 9800.00 "}`))
	gateReq.SetPathValue("id", "ai-1001")
	s.handlePipelineGate(rec, gateReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
	}
	// BP-14: the notice must name each leg's bound output so the operator
	// sees which artifact every approval binds.
	if notice, _ := decodeBody(t, rec)["notice"].(string); !strings.Contains(notice, "approval bound to: quote-approve -> quote-ai-1001.md, award -> quote-ai-1001.md") {
		t.Fatalf("notice = %q, want per-leg bound artifact names", notice)
	}
	var requests, decides []string
	for _, line := range fb.requests() {
		switch fakeRequestMethod(line) {
		case "approval.request":
			requests = append(requests, line)
		case "approval.decide":
			decides = append(decides, line)
		}
	}
	if len(requests) != 2 || len(decides) != 2 {
		t.Fatalf("got %d approval.request / %d approval.decide, want 2/2 (every action-bearing gate leg filed)", len(requests), len(decides))
	}
	first := fakeRequestParams(t, requests[0])
	second := fakeRequestParams(t, requests[1])
	if first["action"] != "quote-approve" || second["action"] != "award" {
		t.Fatalf("actions = %v, %v; want quote-approve then award in declared gate order", first["action"], second["action"])
	}
	if first["subject_hash"] != hash || second["subject_hash"] != hash {
		t.Fatalf("both legs must bind the quote artifact hash %s, got %v / %v", hash, first["subject_hash"], second["subject_hash"])
	}
	firstDecide := fakeRequestParams(t, decides[0])
	secondDecide := fakeRequestParams(t, decides[1])
	if firstDecide["price_override"] != "9800.00" {
		t.Fatalf("first-leg decide = %#v, want price_override 9800.00", firstDecide)
	}
	if _, present := secondDecide["price_override"]; present {
		t.Fatalf("second-leg decide = %#v, price must ride only the first leg", secondDecide)
	}
	if fakeRequestMethod(fb.requests()[len(fb.requests())-1]) != "project.transition" {
		t.Fatalf("last call must be project.transition")
	}
}

func fakeRequestMethod(line string) string {
	var req struct {
		Method string `json:"method"`
	}
	_ = json.Unmarshal([]byte(line), &req)
	return req.Method
}

func TestPipelineGateTransitionFailureSurfaces(t *testing.T) {
	fb, _ := gateTestDaemon(t, rpcErr(-32000, "rpc: transition S1->S2 blocked: gate G1: artifact quote-*.md missing"))
	s := newPipelineTestServer(t, fb.url)
	rec := httptest.NewRecorder()
	gateReq := httptest.NewRequest("POST", "/api/pipeline/task/ai-1001/gate", strings.NewReader(`{"action":"approve"}`))
	gateReq.SetPathValue("id", "ai-1001")
	s.handlePipelineGate(rec, gateReq)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502 (transition failure after approval must surface)", rec.Code)
	}
	if body := decodeBody(t, rec); !strings.Contains(body["error"].(string), "blocked: gate G1") {
		t.Fatalf("error = %v, want the factory-ai gate reason", body["error"])
	}
	methods := fakeRequestMethods(t, fb)
	if len(methods) < 3 || methods[len(methods)-3] != "approval.request" || methods[len(methods)-2] != "approval.decide" {
		t.Fatalf("approval legs must still have run before the failed transition: %v", methods)
	}
	if methods[len(methods)-1] != "project.transition" {
		t.Fatalf("last call = %s, want project.transition", methods[len(methods)-1])
	}
}

func TestPipelineGateUnknownTask(t *testing.T) {
	fb, _ := gateTestDaemon(t, rpcResult(`{}`))
	s := newPipelineTestServer(t, fb.url)
	rec := httptest.NewRecorder()
	missReq := httptest.NewRequest("POST", "/api/pipeline/task/ai-9999/gate", strings.NewReader(`{"action":"approve"}`))
	missReq.SetPathValue("id", "ai-9999")
	s.handlePipelineGate(rec, missReq)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
	for _, m := range fakeRequestMethods(t, fb) {
		if m == "approval.request" || m == "project.transition" {
			t.Fatalf("unknown task must not reach gate legs, saw %s", m)
		}
	}
}

func TestPipelineGateReviewAction(t *testing.T) {
	fb, _ := gateTestDaemon(t, rpcResult(`{}`))
	s := newPipelineTestServer(t, fb.url)
	rec := httptest.NewRecorder()
	revReq := httptest.NewRequest("POST", "/api/pipeline/task/ai-1001/gate", strings.NewReader(`{"action":"review","verdict":"pass"}`))
	revReq.SetPathValue("id", "ai-1001")
	s.handlePipelineGate(rec, revReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
	}
	methods := fakeRequestMethods(t, fb)
	if len(methods) != 4 {
		t.Fatalf("methods = %v, want config.get+project.list+audit.query+review.submit only", methods)
	}
	var reviewLine string
	for _, line := range fb.requests() {
		if strings.Contains(line, "review.submit") {
			reviewLine = line
		}
	}
	if reviewLine == "" {
		t.Fatal("review.submit not called")
	}
	params := fakeRequestParams(t, reviewLine)
	// Ruling 3: auto reviewer = first worker whose family differs from the
	// stage role's family (S1 role req=glm -> valid=kimi).
	want := map[string]any{
		"project_id": "proj-1", "stage": "S1", "artifact": "quote-ai-1001.md",
		"verdict": "pass", "reviewer": "valid",
	}
	if !reflect.DeepEqual(params, want) {
		t.Fatalf("review.submit params = %#v, want %#v", params, want)
	}
}

func TestPipelineGateReviewerIndependenceFailVisible(t *testing.T) {
	// Every worker shares the glm family: no independent reviewer exists, the
	// handler must fail visibly instead of guessing.
	t.Setenv("FUSION_BUSINESS_CONFIG_ROOT", "")
	fb2 := startFakeFactoryAI(t, func(method string) string {
		switch method {
		case "config.get":
			return rpcResult(strings.Replace(testBPConfigGet, `"ModelFamily":"kimi"`, `"ModelFamily":"glm"`, 1))
		case "project.list":
			return rpcResult(`[{"id":"proj-1","lead_id":"lead-1","code":"ai-1001","repo_url":"","status":"active","created_at":"t1"}]`)
		case "audit.query":
			return rpcResult(`{"events":[{"seq":1,"id":"e1","ts":"t","type":"stage.started","entity":"project","entity_id":"proj-1","payload":{"stage_id":"S1"}}],"count":1,"next_after_seq":1}`)
		default:
			return rpcErr(-32601, "method not found: "+method)
		}
	})
	s2 := newPipelineTestServer(t, fb2.url)
	rec := httptest.NewRecorder()
	indepReq := httptest.NewRequest("POST", "/api/pipeline/task/ai-1001/gate", strings.NewReader(`{"action":"review"}`))
	indepReq.SetPathValue("id", "ai-1001")
	s2.handlePipelineGate(rec, indepReq)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502 (no independent reviewer)", rec.Code)
	}
	if body := decodeBody(t, rec); !strings.Contains(body["error"].(string), "model family") {
		t.Fatalf("error = %v, want a model-family independence message", body["error"])
	}
}

func TestPipelineGateInvalidAction(t *testing.T) {
	fb, _ := gateTestDaemon(t, rpcResult(`{}`))
	s := newPipelineTestServer(t, fb.url)
	rec := httptest.NewRecorder()
	badReq := httptest.NewRequest("POST", "/api/pipeline/task/ai-1001/gate", strings.NewReader(`{"action":"reprice"}`))
	badReq.SetPathValue("id", "ai-1001")
	s.handlePipelineGate(rec, badReq)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
}

func TestPipelineProjectAuditPassthrough(t *testing.T) {
	fb := startFakeFactoryAI(t, func(method string) string {
		if method != "audit.query" {
			return rpcErr(-32601, "method not found: "+method)
		}
		return rpcResult(`{"events":[{"seq":3,"id":"evt-1","ts":"t","type":"stage.started","entity":"project","entity_id":"proj-1","payload":{"stage_id":"S1"}}],"count":1,"next_after_seq":3}`)
	})
	s := newPipelineTestServer(t, fb.url)
	rec := httptest.NewRecorder()
	auditReq := httptest.NewRequest("GET", "/api/pipeline/project/proj-1/audit", nil)
	auditReq.SetPathValue("id", "proj-1")
	s.handlePipelineProjectAudit(rec, auditReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	if body["count"] != float64(1) || body["next_after_seq"] != float64(3) {
		t.Fatalf("body = %#v, want verbatim audit result", body)
	}
	params := fakeRequestParams(t, fb.requests()[0])
	want := map[string]any{"entity": "project", "entity_id": "proj-1"}
	if !reflect.DeepEqual(params, want) {
		t.Fatalf("params = %#v, want %#v", params, want)
	}
}

// Fix round 1 (Important 1): a user-supplied artifact name is validated
// before any join/glob and is always a literal filename — traversal strings
// must be rejected with 400 and must never reach the gate legs.
func TestPipelineGateArtifactTraversalRejected(t *testing.T) {
	fb, _ := gateTestDaemon(t, rpcResult(`{}`))
	s := newPipelineTestServer(t, fb.url)
	for _, name := range []string{
		"../../../../etc/passwd", "..\\..\\evil.md", "../outside.md", "..", ".hidden", "quote-*.md",
	} {
		rec := httptest.NewRecorder()
		body := fmt.Sprintf(`{"action":"approve","artifact":%q}`, name)
		req := httptest.NewRequest("POST", "/api/pipeline/task/ai-1001/gate", strings.NewReader(body))
		req.SetPathValue("id", "ai-1001")
		s.handlePipelineGate(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("artifact %q: status = %d body %s, want 400", name, rec.Code, rec.Body.String())
		}
	}
	for _, m := range fakeRequestMethods(t, fb) {
		if m == "approval.request" || m == "approval.decide" || m == "project.transition" {
			t.Fatalf("traversal artifact must not reach gate legs, saw %s", m)
		}
	}
}

// Fix round 1 (Important 1): valid explicit names resolve to a literal file
// strictly inside the project docs tree (or the leads tree for screen-accept);
// only the hardcoded spec.pattern is ever globbed.
func TestResolveGateArtifactPathContainment(t *testing.T) {
	root := t.TempDir()
	t.Setenv("FUSION_BUSINESS_CONFIG_ROOT", root)
	docsDir := filepath.Join(root, "ai-1001", "docs")
	if err := os.MkdirAll(docsDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(docsDir, "quote-ai-1001.md"), []byte("quote body\n"), 0o644); err != nil {
		t.Fatalf("write artifact: %v", err)
	}
	spec := gateSpec{action: "quote-approve", pattern: "quote-*.md"}

	path, err := resolveGateArtifact(spec, "ai-1001", "", "quote-ai-1001.md")
	if err != nil {
		t.Fatalf("valid explicit name: %v", err)
	}
	if filepath.Dir(path) != docsDir {
		t.Errorf("resolved %q, want inside %q", path, docsDir)
	}
	if strings.Contains(path, "..") {
		t.Errorf("resolved path %q must never contain ..", path)
	}

	for _, bad := range []string{"../../etc/passwd", "..\\evil.md", "../outside.md", "..", ".secret"} {
		if _, err := resolveGateArtifact(spec, "ai-1001", "", bad); err == nil {
			t.Errorf("artifact %q must be rejected", bad)
		}
	}

	// internal glob still resolves, and only inside the docs tree
	globPath, err := resolveGateArtifact(spec, "ai-1001", "", "")
	if err != nil {
		t.Fatalf("internal pattern glob: %v", err)
	}
	if filepath.Dir(globPath) != docsDir {
		t.Errorf("glob resolved %q, want inside %q", globPath, docsDir)
	}

	// screen-accept scope: valid explicit name stays under the leads root
	dataDir := t.TempDir()
	t.Setenv("FUSION_BUSINESS_DIR", dataDir)
	leadDir := filepath.Join(dataDir, "leads", "lead-abc123def456")
	if err := os.MkdirAll(leadDir, 0o755); err != nil {
		t.Fatalf("mkdir leads: %v", err)
	}
	if err := os.WriteFile(filepath.Join(leadDir, "intake-form.md"), []byte("lead doc\n"), 0o644); err != nil {
		t.Fatalf("write lead artifact: %v", err)
	}
	leadPath, err := resolveGateArtifact(gateSpec{action: "screen-accept"}, "", "lead-abc123def456", "intake-form.md")
	if err != nil {
		t.Fatalf("screen-accept explicit name: %v", err)
	}
	if filepath.Dir(leadPath) != leadDir || strings.Contains(leadPath, "..") {
		t.Errorf("screen-accept resolved %q, want inside %q with no .. escape", leadPath, leadDir)
	}
}

// Fix round 1 (Important 2): factory-ai source kinds map onto the prototype
// SourceKind union (chat|upload|email|folder) — platform->chat, manual->upload.
func TestParseBPConfigSourceKinds(t *testing.T) {
	raw := `{"Sources":{` +
		`"inbox@example.com":{"Kind":"email"},` +
		`"douyin":{"Kind":"platform"},` +
		`"dropzone":{"Kind":"upload"},` +
		`"clipboard":{"Kind":"manual"}}}`
	var decoded map[string]any
	if err := json.Unmarshal([]byte(raw), &decoded); err != nil {
		t.Fatalf("decode fixture: %v", err)
	}
	bp := parseBPConfig(decoded)
	kinds := map[string]string{}
	for _, s := range bp.Sources {
		kinds[s.ID] = s.Kind
	}
	want := map[string]string{
		"inbox@example.com": "email",
		"douyin":            "chat",
		"dropzone":          "upload",
		"clipboard":         "upload",
	}
	if !reflect.DeepEqual(kinds, want) {
		t.Fatalf("source kinds = %#v, want %#v (frontend SourceKind union)", kinds, want)
	}
}

// Fix wave (C1, Ruling 9): project.create opens no stage run, so a fresh
// active project has no open stage — gate approve must first transition to
// the first declared stage, then run the normal approval legs.
const testBPFreshConfigGet = `{"Team":{"Workers":[` +
	`{"Name":"req","CLI":"claude","ProviderPolicy":"local-only","ModelFamily":"glm","WorkDir":"/w/req"},` +
	`{"Name":"valid","CLI":"codex","ProviderPolicy":"cloud-allowed-with-approval","ModelFamily":"kimi","WorkDir":"/w/valid"}]},` +
	`"Pipeline":{"Gates":[{"ID":"G1","Type":"human"}],"Stages":[` +
	`{"ID":"S0","Role":"req","Gates":["G1"],"Inputs":[],"Outputs":["quote.md"],"Reviews":["quote"]},` +
	`{"ID":"S1","Role":"valid","Gates":[],"Inputs":[],"Outputs":["done.md"],"Reviews":[]}]}}`

func TestPipelineGateAutoStartFreshProject(t *testing.T) {
	root := t.TempDir()
	t.Setenv("FUSION_BUSINESS_CONFIG_ROOT", root)
	docsDir := filepath.Join(root, "ai-1001", "docs")
	if err := os.MkdirAll(docsDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(docsDir, "quote-ai-1001.md"), []byte("quote body v1\n"), 0o644); err != nil {
		t.Fatalf("write artifact: %v", err)
	}
	fb := startFakeFactoryAI(t, func(method string) string {
		switch method {
		case "config.get":
			return rpcResult(testBPFreshConfigGet)
		case "project.list":
			return rpcResult(`[{"id":"proj-1","lead_id":"lead-1","code":"ai-1001","repo_url":"","status":"active","created_at":"t1"}]`)
		case "audit.query":
			return rpcResult(`{"events":[],"count":0,"next_after_seq":0}`)
		case "approval.request":
			return rpcResult(`{"id":42}`)
		case "approval.decide":
			return rpcResult(`{"id":42,"decision":"approve"}`)
		case "project.transition":
			return rpcResult(`{"project_id":"proj-1","to_state":"S1","current_stage":"S1","status":"active"}`)
		default:
			return rpcErr(-32601, "method not found: "+method)
		}
	})
	s := newPipelineTestServer(t, fb.url)
	rec := httptest.NewRecorder()
	gateReq := httptest.NewRequest("POST", "/api/pipeline/task/ai-1001/gate", strings.NewReader(`{"action":"approve"}`))
	gateReq.SetPathValue("id", "ai-1001")
	s.handlePipelineGate(rec, gateReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
	}

	// The auto-start leg (to the first declared stage S0) must fire before
	// the approval legs, and the gate advance (S0 -> S1) after them.
	methods := fakeRequestMethods(t, fb)
	wantTail := []string{"project.transition", "approval.request", "approval.decide", "project.transition"}
	tail := methods[len(methods)-4:]
	if !reflect.DeepEqual(tail, wantTail) {
		t.Fatalf("request tail = %v, want %v (all methods: %v)", tail, wantTail, methods)
	}
	trParams := fakeRequestParams(t, fb.requests()[len(fb.requests())-4])
	wantFirst := map[string]any{"project_id": "proj-1", "to_state": "S0", "reason": "auto-start first stage via console"}
	if !reflect.DeepEqual(trParams, wantFirst) {
		t.Fatalf("auto-start transition params = %#v, want %#v (first declared stage)", trParams, wantFirst)
	}
	advParams := fakeRequestParams(t, fb.requests()[len(fb.requests())-1])
	wantAdv := map[string]any{"project_id": "proj-1", "to_state": "S1", "reason": "gate approved via console"}
	if !reflect.DeepEqual(advParams, wantAdv) {
		t.Fatalf("advance transition params = %#v, want %#v", advParams, wantAdv)
	}
}

// M1 Task 6: run.dispatch proxy. The route id is the project code (same
// convention as task/{id}/gate); the handler resolves it to the factory-ai
// project id before dispatching — the daemon never sees the code.
func TestPipelineTaskRunDispatch(t *testing.T) {
	fb := startFakeFactoryAI(t, func(method string) string {
		switch method {
		case "project.list":
			return rpcResult(`[{"id":"proj-1","lead_id":"lead-1","code":"ai-1001","repo_url":"","status":"active","created_at":"t1"}]`)
		case "run.dispatch":
			return rpcResult(`{"run_id":"run-9","task_id":"T1","status":"running"}`)
		default:
			return rpcErr(-32601, "method not found: "+method)
		}
	})
	s := newPipelineTestServer(t, fb.url)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/api/pipeline/task/ai-1001/run", strings.NewReader(`{"stage":"S0"}`))
	req.SetPathValue("id", "ai-1001")
	s.handlePipelineTaskRun(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
	}
	got := decodeBody(t, rec)
	want := map[string]any{"run_id": "run-9", "task_id": "T1", "status": "running"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("result = %#v, want %#v (verbatim passthrough)", got, want)
	}
	if len(fb.requests()) != 2 {
		t.Fatalf("got %d daemon calls, want 2 (project.list + run.dispatch)", len(fb.requests()))
	}
	params := fakeRequestParams(t, fb.requests()[1])
	wantParams := map[string]any{"project_id": "proj-1", "stage": "S0"}
	if !reflect.DeepEqual(params, wantParams) {
		t.Fatalf("run.dispatch params = %#v, want %#v", params, wantParams)
	}
}

func TestPipelineTaskRunValidation(t *testing.T) {
	fb := startFakeFactoryAI(t, func(method string) string {
		if method == "project.list" {
			return rpcResult(`[]`)
		}
		return rpcResult(`{}`)
	})
	s := newPipelineTestServer(t, fb.url)

	t.Run("empty stage", func(t *testing.T) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/api/pipeline/task/ai-1001/run", strings.NewReader(`{"stage":""}`))
		req.SetPathValue("id", "ai-1001")
		s.handlePipelineTaskRun(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400", rec.Code)
		}
	})
	t.Run("unknown task", func(t *testing.T) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/api/pipeline/task/ai-9999/run", strings.NewReader(`{"stage":"S0"}`))
		req.SetPathValue("id", "ai-9999")
		s.handlePipelineTaskRun(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404", rec.Code)
		}
	})
	for _, line := range fb.requests() {
		if strings.Contains(line, "run.dispatch") {
			t.Fatalf("invalid run request must not reach the daemon: %s", line)
		}
	}
	t.Run("socket dead fails visible", func(t *testing.T) {
		dead := newPipelineTestServer(t, "http://127.0.0.1:1/svc/factory-ai/rpc")
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/api/pipeline/task/ai-1001/run", strings.NewReader(`{"stage":"S0"}`))
		req.SetPathValue("id", "ai-1001")
		dead.handlePipelineTaskRun(rec, req)
		if rec.Code != http.StatusBadGateway {
			t.Fatalf("status = %d, want 502 (mutations never degrade to offline)", rec.Code)
		}
	})
}

// M1 Task 6: outbound.send proxy. The route id is the factory-ai project id
// (same convention as project/{id}/audit); channel defaults to email — the
// only transport factory-ai M1 renders drafts for.
func TestPipelineOutboundSend(t *testing.T) {
	fb := startFakeFactoryAI(t, func(method string) string {
		if method != "outbound.send" {
			return rpcErr(-32601, "method not found: "+method)
		}
		return rpcResult(`{"draft_path":"/d/proj-1-delivery-package.md.eml","package_hash":"abc123","sent":false}`)
	})
	s := newPipelineTestServer(t, fb.url)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/api/pipeline/project/proj-1/outbound", strings.NewReader(`{"artifact":"delivery-package.md"}`))
	req.SetPathValue("id", "proj-1")
	s.handlePipelineProjectOutbound(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
	}
	got := decodeBody(t, rec)
	want := map[string]any{"draft_path": "/d/proj-1-delivery-package.md.eml", "package_hash": "abc123", "sent": false}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("result = %#v, want %#v (verbatim passthrough)", got, want)
	}
	params := fakeRequestParams(t, fb.requests()[0])
	wantParams := map[string]any{"project_id": "proj-1", "channel": "email", "payload_ref": "delivery-package.md"}
	if !reflect.DeepEqual(params, wantParams) {
		t.Fatalf("outbound.send params = %#v, want %#v", params, wantParams)
	}

	missing := httptest.NewRecorder()
	reqMissing := httptest.NewRequest("POST", "/api/pipeline/project/proj-1/outbound", strings.NewReader(`{}`))
	reqMissing.SetPathValue("id", "proj-1")
	s.handlePipelineProjectOutbound(missing, reqMissing)
	if missing.Code != http.StatusBadRequest {
		t.Fatalf("missing artifact: status = %d, want 400", missing.Code)
	}
	if len(fb.requests()) != 1 {
		t.Fatalf("missing artifact must not reach the daemon, got %d calls", len(fb.requests()))
	}
}

func TestPipelineOutboundAccept(t *testing.T) {
	fb := startFakeFactoryAI(t, func(method string) string {
		if method != "outbound.accept" {
			return rpcErr(-32601, "method not found: "+method)
		}
		return rpcResult(`{"delivery_id":"dlv-1","accepted_at":"2026-11-28T12:00:00Z"}`)
	})
	s := newPipelineTestServer(t, fb.url)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/api/pipeline/project/proj-1/accept", nil)
	req.SetPathValue("id", "proj-1")
	s.handlePipelineProjectAccept(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
	}
	got := decodeBody(t, rec)
	want := map[string]any{"delivery_id": "dlv-1", "accepted_at": "2026-11-28T12:00:00Z"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("result = %#v, want %#v (verbatim passthrough)", got, want)
	}
	params := fakeRequestParams(t, fb.requests()[0])
	if !reflect.DeepEqual(params, map[string]any{"project_id": "proj-1"}) {
		t.Fatalf("outbound.accept params = %#v", params)
	}
}

// M1 Task 6: the state adapter gains runs{} latest-per-stage from run.list
// (rows arrive newest first — the first row seen per stage wins).
func TestPipelineStateIncludesRuns(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("FUSION_BUSINESS_CONFIG_ROOT", dir)
	emptyApproval := rpcResult(`{"approvals":[],"count":0}`)
	runList := rpcResult(`{"runs":[` +
		`{"id":"run-2","project_id":"proj-1","stage":"S0","role":"req","task_id":"T2","status":"ok","subagent_id":"sub-2","summary":"done","artifact_ref":"","tokens_spent":900,"error":"","created_at":"t9","finished_at":"t10"},` +
		`{"id":"run-1","project_id":"proj-1","stage":"S0","role":"req","task_id":"T1","status":"capped","subagent_id":"sub-1","summary":"partial","artifact_ref":"","tokens_spent":5000,"error":"budget cap","created_at":"t1","finished_at":"t2"},` +
		`{"id":"run-3","project_id":"proj-1","stage":"S1","role":"req","task_id":"T3","status":"error","subagent_id":"","summary":"","artifact_ref":"","tokens_spent":120,"error":"agent crashed","created_at":"t3","finished_at":"t4"}` +
		`],"count":3}`)
	fb := startFakeFactoryAI(t, func(method string) string {
		switch method {
		case "config.get":
			return rpcResult(testBPConfigGet)
		case "readiness.status":
			return rpcResult(testBPReadiness)
		case "lead.list":
			return rpcResult(`[]`)
		case "project.list":
			return rpcResult(`[]`)
		case "audit.query":
			return rpcResult(`{"events":[],"count":0,"next_after_seq":0}`)
		case "approval.list":
			return emptyApproval
		case "outbound.list":
			return rpcResult(`{"deliveries":[],"count":0}`)
		case "run.list":
			return runList
		default:
			return rpcErr(-32601, "method not found: "+method)
		}
	})
	s := newPipelineTestServer(t, fb.url)
	rec := httptest.NewRecorder()
	s.handlePipelineState(rec, httptest.NewRequest("GET", "/api/pipeline/state", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
	}
	runs, ok := decodeBody(t, rec)["config"].(map[string]any)["runs"].(map[string]any)
	if !ok {
		t.Fatalf("missing runs map in state config")
	}
	if len(runs) != 2 {
		t.Fatalf("runs = %#v, want 2 stages (latest per stage)", runs)
	}
	s0 := runs["S0"].(map[string]any)
	if s0["status"] != "ok" || s0["tokens_spent"] != float64(900) || s0["summary"] != "done" {
		t.Errorf("runs[S0] = %#v, want the newest row (status ok, 900 tokens)", s0)
	}
	s1 := runs["S1"].(map[string]any)
	if s1["status"] != "error" || s1["error"] != "agent crashed" {
		t.Errorf("runs[S1] = %#v, want the error surfaced", s1)
	}
}

// Fix wave (C2, Ruling 10): an open stage with any gate binding is an
// approval task even with NO approval rows — the pending-hash match is only
// a refinement signal.
func TestPipelineStateApprovalDerivedFromGateBinding(t *testing.T) {
	dir := t.TempDir() // no docs tree: the hash refinement cannot resolve, state must still be approval
	t.Setenv("FUSION_BUSINESS_CONFIG_ROOT", dir)
	fb := startFakeFactoryAI(t, func(method string) string {
		switch method {
		case "config.get":
			return rpcResult(testBPConfigGet)
		case "readiness.status":
			return rpcResult(testBPReadiness)
		case "lead.list":
			return rpcResult(`[]`)
		case "project.list":
			return rpcResult(`[{"id":"proj-1","lead_id":"lead-1","code":"ai-1001","repo_url":"","status":"active","created_at":"t1"}]`)
		case "audit.query":
			return rpcResult(`{"events":[{"seq":1,"id":"e1","ts":"t","type":"stage.started","entity":"project","entity_id":"proj-1","payload":{"stage_id":"S1"}}],"count":1,"next_after_seq":1}`)
		case "approval.list":
			return rpcResult(`{"approvals":[],"count":0}`)
		case "outbound.list":
			return rpcResult(`{"deliveries":[],"count":0}`)
		case "run.list":
			return rpcResult(`{"runs":[],"count":0}`)
		default:
			return rpcErr(-32601, "method not found: "+method)
		}
	})
	s := newPipelineTestServer(t, fb.url)
	rec := httptest.NewRecorder()
	s.handlePipelineState(rec, httptest.NewRequest("GET", "/api/pipeline/state", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
	}
	tasks := decodeBody(t, rec)["config"].(map[string]any)["tasks"].([]any)
	if len(tasks) != 1 {
		t.Fatalf("tasks = %#v", tasks)
	}
	task := tasks[0].(map[string]any)
	if task["state"] != "approval" {
		t.Fatalf("state = %v, want approval (open stage S1 binds G1, no approval rows needed — Ruling 10)", task["state"])
	}
}

// M2 task 4: outbound.transmit proxy. The result passes through verbatim —
// sent=false with draft_mode=true is the normal sidecar-unavailable fallback
// (200, never degraded to offline); a daemon refusal is a 502.
func TestPipelineProjectTransmit(t *testing.T) {
	fb := startFakeFactoryAI(t, func(method string) string {
		if method != "outbound.transmit" {
			return rpcErr(-32601, "method not found: "+method)
		}
		return rpcResult(`{"delivery_id":"dlv-1","message_id":"<m@sidecar>","sent":true,"draft_mode":false}`)
	})
	s := newPipelineTestServer(t, fb.url)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/api/pipeline/project/proj-1/transmit", nil)
	req.SetPathValue("id", "proj-1")
	s.handlePipelineProjectTransmit(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
	}
	got := decodeBody(t, rec)
	want := map[string]any{"delivery_id": "dlv-1", "message_id": "<m@sidecar>", "sent": true, "draft_mode": false}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("result = %#v, want %#v (verbatim passthrough)", got, want)
	}
	params := fakeRequestParams(t, fb.requests()[0])
	if !reflect.DeepEqual(params, map[string]any{"project_id": "proj-1"}) {
		t.Fatalf("outbound.transmit params = %#v", params)
	}

	fbErr := startFakeFactoryAI(t, func(method string) string {
		if method != "outbound.transmit" {
			return rpcErr(-32601, "method not found: "+method)
		}
		return rpcErr(-32000, "no approved delivery-approve approval bound to the current artifact hash (fail-closed)")
	})
	sErr := newPipelineTestServer(t, fbErr.url)
	recErr := httptest.NewRecorder()
	reqErr := httptest.NewRequest("POST", "/api/pipeline/project/proj-1/transmit", nil)
	reqErr.SetPathValue("id", "proj-1")
	sErr.handlePipelineProjectTransmit(recErr, reqErr)
	if recErr.Code != http.StatusBadGateway {
		t.Fatalf("refused transmit: status = %d, want 502 (mutations never degrade)", recErr.Code)
	}
	if !strings.Contains(decodeBody(t, recErr)["error"].(string), "delivery-approve") {
		t.Fatalf("502 body must carry the daemon message, got %s", recErr.Body.String())
	}
}

// M3a per-task budget pause: project.resume proxy. The daemon result
// (project_id/stage/state) passes through verbatim; a daemon refusal (run
// not paused, unknown project) is a 502 with the daemon message, and a dead
// daemon is a 502 too — mutations never degrade.
func TestPipelineResume(t *testing.T) {
	fb := startFakeFactoryAI(t, func(method string) string {
		if method != "project.resume" {
			return rpcErr(-32601, "method not found: "+method)
		}
		return rpcResult(`{"project_id":"proj-1","stage":"S5","state":"running"}`)
	})
	s := newPipelineTestServer(t, fb.url)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/api/pipeline/project/proj-1/resume", nil)
	req.SetPathValue("id", "proj-1")
	s.handlePipelineProjectResume(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
	}
	got := decodeBody(t, rec)
	want := map[string]any{"project_id": "proj-1", "stage": "S5", "state": "running"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("result = %#v, want %#v (verbatim passthrough)", got, want)
	}
	params := fakeRequestParams(t, fb.requests()[0])
	if !reflect.DeepEqual(params, map[string]any{"project_id": "proj-1"}) {
		t.Fatalf("project.resume params = %#v", params)
	}

	// Daemon refusal: fail visible 502 carrying the daemon message.
	fbErr := startFakeFactoryAI(t, func(method string) string {
		if method != "project.resume" {
			return rpcErr(-32601, "method not found: "+method)
		}
		return rpcErr(-32000, "sm: resume project=proj-1 stage=S1: no transition rules from state \"running\" (only paused can resume)")
	})
	sErr := newPipelineTestServer(t, fbErr.url)
	recErr := httptest.NewRecorder()
	reqErr := httptest.NewRequest("POST", "/api/pipeline/project/proj-1/resume", nil)
	reqErr.SetPathValue("id", "proj-1")
	sErr.handlePipelineProjectResume(recErr, reqErr)
	if recErr.Code != http.StatusBadGateway {
		t.Fatalf("refused resume: status = %d, want 502 (mutations never degrade)", recErr.Code)
	}
	if !strings.Contains(decodeBody(t, recErr)["error"].(string), "only paused can resume") {
		t.Fatalf("502 body must carry the daemon message, got %s", recErr.Body.String())
	}

	// Daemon down: dial failure is also a 502, never an offline envelope.
	sDown := newPipelineTestServer(t, "http://127.0.0.1:1/svc/factory-ai/rpc")
	recDown := httptest.NewRecorder()
	reqDown := httptest.NewRequest("POST", "/api/pipeline/project/proj-1/resume", nil)
	reqDown.SetPathValue("id", "proj-1")
	sDown.handlePipelineProjectResume(recDown, reqDown)
	if recDown.Code != http.StatusBadGateway {
		t.Fatalf("daemon down: status = %d, want 502 (mutations never degrade)", recDown.Code)
	}
}

// M2 task 4: the state adapter attaches delivery_id + delivery_approved to
// the task only while the latest delivery is pending (not accepted, no
// transmit receipt); accepted/sent deliveries wire nothing.
func TestPipelineStateIncludesPendingDelivery(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("FUSION_BUSINESS_CONFIG_ROOT", dir)
	deliveries := rpcResult(`{"deliveries":[` +
		`{"delivery_id":"dlv-1","project_id":"proj-1","package_hash":"h1","channel":"email","accepted":false,"sent":false,"approved":true},` +
		`{"delivery_id":"dlv-2","project_id":"proj-4","package_hash":"h2","channel":"email","accepted":true,"sent":false,"approved":true}` +
		`],"count":2}`)
	fb := startFakeFactoryAI(t, func(method string) string {
		switch method {
		case "config.get":
			return rpcResult(testBPConfigGet)
		case "readiness.status":
			return rpcResult(testBPReadiness)
		case "lead.list":
			return rpcResult(`[]`)
		case "project.list":
			return rpcResult(testBPProjects)
		case "audit.query":
			return rpcResult(`{"events":[],"count":0,"next_after_seq":0}`)
		case "approval.list":
			return rpcResult(`{"approvals":[],"count":0}`)
		case "outbound.list":
			return deliveries
		case "run.list":
			return rpcResult(`{"runs":[],"count":0}`)
		default:
			return rpcErr(-32601, "method not found: "+method)
		}
	})
	s := newPipelineTestServer(t, fb.url)
	rec := httptest.NewRecorder()
	s.handlePipelineState(rec, httptest.NewRequest("GET", "/api/pipeline/state", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
	}
	tasks, ok := decodeBody(t, rec)["config"].(map[string]any)["tasks"].([]any)
	if !ok {
		t.Fatalf("missing tasks in state config")
	}
	byID := map[string]map[string]any{}
	for _, tk := range tasks {
		m, _ := tk.(map[string]any)
		byID[m["id"].(string)] = m
	}
	p1 := byID["ai-1001"]
	if p1 == nil {
		t.Fatalf("task ai-1001 missing")
	}
	if p1["delivery_id"] != "dlv-1" || p1["delivery_approved"] != true {
		t.Errorf("ai-1001 delivery wiring = %#v, want delivery_id dlv-1 + delivery_approved true", p1)
	}
	if p4 := byID["ai-1004"]; p4 != nil {
		if _, has := p4["delivery_id"]; has {
			t.Errorf("accepted delivery must not wire a transmit button, got %#v", p4)
		}
	}
}

// The transmit button must target the delivery row factory-ai's
// outbound.transmit actually resolves (the project's LATEST row): when an
// older row is still pending but a newer row is accepted/sent, the pending
// row is unreachable for transmit (the daemon would refuse with
// "already accepted/transmitted"), so no delivery_id is surfaced.
func TestPipelineStateSkipsStalePendingDelivery(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("FUSION_BUSINESS_CONFIG_ROOT", dir)
	// Newest first on the wire: the latest row (dlv-new) is accepted, an
	// older row (dlv-old) is still pending — the pending row is unreachable
	// for transmit.
	deliveries := rpcResult(`{"deliveries":[` +
		`{"delivery_id":"dlv-new","project_id":"proj-1","package_hash":"h1","channel":"email","accepted":true,"sent":false,"approved":true},` +
		`{"delivery_id":"dlv-old","project_id":"proj-1","package_hash":"h0","channel":"email","accepted":false,"sent":false,"approved":true}` +
		`],"count":2}`)
	fb := startFakeFactoryAI(t, func(method string) string {
		switch method {
		case "config.get":
			return rpcResult(testBPConfigGet)
		case "readiness.status":
			return rpcResult(testBPReadiness)
		case "lead.list":
			return rpcResult(`[]`)
		case "project.list":
			return rpcResult(`[{"id":"proj-1","lead_id":"lead-1","code":"ai-1001","repo_url":"","status":"active","created_at":"t1"}]`)
		case "audit.query":
			return rpcResult(`{"events":[],"count":0,"next_after_seq":0}`)
		case "approval.list":
			return rpcResult(`{"approvals":[],"count":0}`)
		case "outbound.list":
			return deliveries
		case "run.list":
			return rpcResult(`{"runs":[],"count":0}`)
		default:
			return rpcErr(-32601, "method not found: "+method)
		}
	})
	s := newPipelineTestServer(t, fb.url)
	rec := httptest.NewRecorder()
	s.handlePipelineState(rec, httptest.NewRequest("GET", "/api/pipeline/state", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
	}
	tasks := decodeBody(t, rec)["config"].(map[string]any)["tasks"].([]any)
	if len(tasks) != 1 {
		t.Fatalf("tasks = %#v", tasks)
	}
	task := tasks[0].(map[string]any)
	if _, has := task["delivery_id"]; has {
		t.Errorf("stale pending delivery must not wire a transmit button (latest row is accepted), got %#v", task)
	}
}

// TestPipelineDaemonStatusDisabled pins the disabled-integration leg: no
// factory-ai section in config means enabled=false, running=false — the
// frontend must render no daemon controls at all.
func TestPipelineDaemonStatusDisabled(t *testing.T) {
	t.Setenv("FUSION_FACTORY_AI_URL", "")
	s := &Server{cfg: &config.Config{FactoryAI: config.FactoryAIConfig{Enabled: false}}}
	rec := httptest.NewRecorder()
	s.handlePipelineDaemonStatus(rec, httptest.NewRequest("GET", "/api/pipeline/daemon/status", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	if body["enabled"] != false || body["running"] != false {
		t.Fatalf("body = %#v, want enabled=false running=false", body)
	}
}

// TestPipelineDaemonStartDisabled pins fail-visible on a start attempt with
// the integration off: 400-class error, never a silent OK.
func TestPipelineDaemonStartDisabled(t *testing.T) {
	t.Setenv("FUSION_FACTORY_AI_URL", "")
	s := &Server{cfg: &config.Config{FactoryAI: config.FactoryAIConfig{Enabled: false}}}
	rec := httptest.NewRecorder()
	s.handlePipelineDaemonStart(rec, httptest.NewRequest("POST", "/api/pipeline/daemon/start", nil))
	if rec.Code == http.StatusOK {
		t.Fatalf("start with integration disabled must not succeed, body %s", rec.Body.String())
	}
}

// TestPipelineDaemonStartMissingScript pins the first-run state without a
// factory-ai checkout: a 412 naming the script path and the config key, never
// bash's bare "exit status 127".
func TestPipelineDaemonStartMissingScript(t *testing.T) {
	s := newPipelineTestServer(t, filepath.Join(t.TempDir(), "down.sock"))
	missing := filepath.Join(t.TempDir(), "missing-start.sh")
	s.cfg.FactoryAI.StartScript = missing
	rec := httptest.NewRecorder()
	s.handlePipelineDaemonStart(rec, httptest.NewRequest("POST", "/api/pipeline/daemon/start", nil))
	if rec.Code != http.StatusPreconditionFailed {
		t.Fatalf("status = %d, want 412, body %s", rec.Code, rec.Body.String())
	}
	msg, _ := decodeBody(t, rec)["error"].(string)
	if !strings.Contains(msg, missing) || !strings.Contains(msg, "factory_ai.start_script") {
		t.Fatalf("error = %q, want script path and config key", msg)
	}
}

// TestPipelineDaemonStartScriptFailureCarriesOutput pins that a failing
// script's last output line rides the error text the UI renders.
func TestPipelineDaemonStartScriptFailureCarriesOutput(t *testing.T) {
	s := newPipelineTestServer(t, filepath.Join(t.TempDir(), "down.sock"))
	script := filepath.Join(t.TempDir(), "start.sh")
	if err := os.WriteFile(script, []byte("echo booting\necho 'python3: No module named factory-ai' >&2\nexit 3\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	s.cfg.FactoryAI.StartScript = script
	rec := httptest.NewRecorder()
	s.handlePipelineDaemonStart(rec, httptest.NewRequest("POST", "/api/pipeline/daemon/start", nil))
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502, body %s", rec.Code, rec.Body.String())
	}
	msg, _ := decodeBody(t, rec)["error"].(string)
	if !strings.Contains(msg, "exit status 3") || !strings.Contains(msg, "No module named factory-ai") {
		t.Fatalf("error = %q, want exit status and last output line", msg)
	}
}

// TestPipelineDaemonStartAlreadyRunning pins the idempotent leg: when the
// socket already answers, start reports already=true without touching the
// lifecycle script (the script path points at a nonexistent file — an
// invocation would fail).
func TestPipelineDaemonStartAlreadyRunning(t *testing.T) {
	fb := startFakeFactoryAI(t, func(string) string { return "" })
	s := newPipelineTestServer(t, fb.url)
	// The daemon-liveness probe dials the lifecycle SocketPath — answer it
	// with a real listening unix socket (P7: the RPC fake is HTTP now, the
	// socket probe stays UDS).
	f, err := os.CreateTemp("", "fai-alive-*.sock")
	if err != nil {
		t.Fatal(err)
	}
	sock := f.Name()
	_ = f.Close()
	_ = os.Remove(sock)
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	s.cfg.FactoryAI.SocketPath = sock
	s.cfg.FactoryAI.StartScript = t.TempDir() + "/definitely-missing-start.sh"
	rec := httptest.NewRecorder()
	s.handlePipelineDaemonStart(rec, httptest.NewRequest("POST", "/api/pipeline/daemon/start", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	if body["already"] != true || body["running"] != true {
		t.Fatalf("body = %#v, want already=true running=true", body)
	}
}

func TestOpenStageFromEventsClearsGateFailedAfterArtifactRecorded(t *testing.T) {
	evs := []auditEvent{
		{Seq: 1, Type: "stage.started", Payload: map[string]any{"stage_id": "S4", "to_state": "running"}},
		{Seq: 2, Type: "gate.failed", Payload: map[string]any{"stage_id": "S4", "to_state": "blocked", "reason": "gate G2: review verdict fail"}},
	}
	stage, failed, reason := openStageFromEvents(evs)
	if stage != "S4" || !failed || reason != "gate G2: review verdict fail" {
		t.Fatalf("before redo = (%q, %v, %q), want (S4, true, gate G2 reason)", stage, failed, reason)
	}
	// An artifact recorded for an earlier stage must NOT clear S4's gate failure.
	evsOther := append(append([]auditEvent{}, evs...), auditEvent{
		Seq: 3, Type: "artifact.recorded", Payload: map[string]any{"stage": "S3", "artifact": "build-report.md"},
	})
	if _, failed, _ := openStageFromEvents(evsOther); !failed {
		t.Fatal("artifact.recorded on another stage must not clear S4 gateFailed")
	}
	// Redo run completing on S4 records a fresh artifact -> unblocks back to review/approval.
	evsRedo := append(evsOther, auditEvent{
		Seq: 4, Type: "artifact.recorded", Payload: map[string]any{"stage": "S4", "artifact": "acceptance-report.md"},
	})
	stage, failed, reason = openStageFromEvents(evsRedo)
	if stage != "S4" || failed || reason != "" {
		t.Fatalf("after redo = (%q, %v, %q), want (S4, false, empty)", stage, failed, reason)
	}
}
