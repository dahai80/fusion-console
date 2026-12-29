package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dahai80/fusion-console/internal/config"
)

// reviewBPConfigGet: S1 binds a human+review gate, producer req (glm),
// independent reviewer valid (kimi, model kimi-k3).
const reviewBPConfigGet = `{"Team":{"Workers":[` +
	`{"Name":"req","CLI":"claude","ModelFamily":"glm","Model":"glm-5"},` +
	`{"Name":"valid","CLI":"codex","ModelFamily":"kimi","Model":"kimi-k3"}]},` +
	`"Pipeline":{"Gates":[{"ID":"G1","Type":"human+review"}],"Stages":[` +
	`{"ID":"S1","Role":"req","Gates":["G1"],"Inputs":["requirements-brief"],"Outputs":["quote.md"],"Reviews":["quote"]},` +
	`{"ID":"S2","Role":"req","Gates":[],"Inputs":[],"Outputs":["plan.md"],"Reviews":[]}]}}`

type fakeReviewer struct {
	reply string
	err   error
	model string
	user  string
	calls int
}

func stubReviewer(t *testing.T, f *fakeReviewer) {
	t.Helper()
	t.Setenv("FUSION_CONSOLE_DIR", t.TempDir())
	prev := pipelineReviewChat
	pipelineReviewChat = func(_ *Server, _ context.Context, model, _, user string) (string, error) {
		f.calls++
		f.model, f.user = model, user
		return f.reply, f.err
	}
	t.Cleanup(func() { pipelineReviewChat = prev })
}

func reviewGate(t *testing.T, s *Server, body string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/api/pipeline/task/ai-1001/gate", strings.NewReader(body))
	req.SetPathValue("id", "ai-1001")
	s.handlePipelineGate(rec, req)
	return rec
}

func writeBrief(t *testing.T) {
	t.Helper()
	docs := filepath.Join(os.Getenv("FUSION_BUSINESS_CONFIG_ROOT"), "ai-1001", "docs")
	if err := os.WriteFile(filepath.Join(docs, "requirements-brief.md"), []byte("snake game brief"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(docs, "quote-ai-1001.md"), []byte("i have nothing to add"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// A reviewer fail stops the approve before any approval is filed, files the
// real verdict, and returns the reasons.
func TestPipelineGateReviewFailBlocksApprove(t *testing.T) {
	f := &fakeReviewer{reply: `{"verdict":"fail","summary":"不是报价","issues":["只有一句 nothing to add"]}`}
	stubReviewer(t, f)
	fb, _ := gateTestDaemonConfig(t, reviewBPConfigGet, rpcResult(`{"current_stage":"S2"}`))
	writeBrief(t)
	s := newPipelineTestServer(t, fb.url)
	rec := reviewGate(t, s, `{"action":"approve"}`)
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	if !strings.Contains(body["error"].(string), "不是报价") || !strings.Contains(body["error"].(string), "nothing to add") {
		t.Fatalf("error must carry the reviewer reasons: %v", body["error"])
	}
	if f.model != "kimi-k3" {
		t.Errorf("reviewer model = %q, want the independent worker's model kimi-k3", f.model)
	}
	if !strings.Contains(f.user, "snake game brief") || !strings.Contains(f.user, "i have nothing to add") {
		t.Errorf("reviewer must see inputs and artifact, got %q", f.user)
	}
	for _, m := range fakeRequestMethods(t, fb) {
		if m == "approval.request" || m == "project.transition" {
			t.Fatalf("failed review must not reach %s", m)
		}
	}
	var verdict string
	for _, line := range fb.requests() {
		if strings.Contains(line, "review.submit") {
			verdict, _ = fakeRequestParams(t, line)["verdict"].(string)
		}
	}
	if verdict != "fail" {
		t.Fatalf("filed verdict = %q, want the reviewer's fail", verdict)
	}
	if got := loadStageReviews("ai-1001")["S1"]; got.Verdict != "fail" || got.Hash == "" {
		t.Fatalf("stored review = %#v", got)
	}
}

func TestPipelineGateReviewPassProceeds(t *testing.T) {
	f := &fakeReviewer{reply: "结论如下\n{\"verdict\":\"PASS\",\"summary\":\"报价完整\"}"}
	stubReviewer(t, f)
	fb, _ := gateTestDaemonConfig(t, reviewBPConfigGet, rpcResult(`{"project_id":"proj-1","to_state":"S2","current_stage":"S2","status":"active"}`))
	writeBrief(t)
	s := newPipelineTestServer(t, fb.url)
	if rec := reviewGate(t, s, `{"action":"approve"}`); rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
	}
	methods := fakeRequestMethods(t, fb)
	if methods[len(methods)-1] != "project.transition" {
		t.Fatalf("pass must proceed to the transition, methods %v", methods)
	}
}

// An unreachable reviewer is an error, never an implicit pass.
func TestPipelineGateReviewerErrorIsNotPass(t *testing.T) {
	f := &fakeReviewer{err: errors.New("dial tcp: connection refused")}
	stubReviewer(t, f)
	fb, _ := gateTestDaemonConfig(t, reviewBPConfigGet, rpcResult(`{}`))
	writeBrief(t)
	s := newPipelineTestServer(t, fb.url)
	rec := reviewGate(t, s, `{"action":"approve"}`)
	if rec.Code < 400 {
		t.Fatalf("status = %d, want an error", rec.Code)
	}
	for _, m := range fakeRequestMethods(t, fb) {
		if m == "review.submit" || m == "approval.request" {
			t.Fatalf("reviewer error must not file %s", m)
		}
	}
}

func TestParseStageReview(t *testing.T) {
	if _, err := parseStageReview("looks fine to me"); err == nil {
		t.Error("prose without a verdict object must be an error")
	}
	if _, err := parseStageReview(`{"verdict":"maybe"}`); err == nil {
		t.Error("a verdict other than pass/fail must be an error")
	}
	rv, err := parseStageReview("```json\n{\"verdict\":\"Fail\",\"summary\":\" x \",\"issues\":[\"a\"]}\n```")
	if err != nil || rv.Verdict != "fail" || rv.Summary != "x" || len(rv.Issues) != 1 {
		t.Fatalf("rv = %#v, err %v", rv, err)
	}
}

func TestStageReadsFromTrajectory(t *testing.T) {
	home := t.TempDir()
	prevH, prevT := studioHome, trajectoryDir
	studioHome = func() string { return filepath.Join(home, "studio") }
	trajectoryDir = func() string { return filepath.Join(home, "traj") }
	t.Cleanup(func() { studioHome, trajectoryDir = prevH, prevT })

	runDir := filepath.Join(home, "studio", "teams", "domain-factory", "runs", "proj-1-S1")
	_ = os.MkdirAll(runDir, 0o755)
	_ = os.MkdirAll(filepath.Join(home, "traj"), 0o755)
	_ = os.WriteFile(filepath.Join(runDir, "1.jsonl"), []byte(`{"ts":1000.0,"type":"run_started","payload":{"member":"prd"}}`+"\n"+`{"ts":1001.0,"type":"run_finished","payload":{"member":"prd"}}`+"\n"), 0o644)
	_ = os.WriteFile(filepath.Join(runDir, "2.jsonl"), []byte(`{"ts":2000.0,"type":"run_started","payload":{"member":"prd"}}`+"\n"+`{"ts":2050.0,"type":"run_finished","payload":{"member":"prd"}}`+"\n"), 0o644)
	// Another member's trajectory in the same window must be skipped.
	_ = os.WriteFile(filepath.Join(home, "traj", "2000100_a.jsonl"), []byte(`{"event":"start","node_id":"sub:rnd"}`+"\n"+
		`{"event":"tool_call","node_id":"sub_llm:rnd","payload":{"name":"file_read","event_id":"x","args":{"path":"/other"}}}`+"\n"), 0o644)
	_ = os.WriteFile(filepath.Join(home, "traj", "2000200_b.jsonl"), []byte(`{"event":"start","node_id":"sub:prd"}`+"\n"+
		`{"event":"tool_call","node_id":"sub_llm:prd","payload":{"name":"file_read","event_id":"c1","args":{"path":"/p/brief.md"}}}`+"\n"+
		`{"event":"tool_result","node_id":"sub_llm:prd","payload":{"parent_id":"c1","content":"# brief"}}`+"\n"+
		`{"event":"tool_call","node_id":"sub_llm:prd","payload":{"name":"file_glob","event_id":"c2","args":{"path":"/ws","pattern":"**/*"}}}`+"\n"+
		`{"event":"tool_result","node_id":"sub_llm:prd","payload":{"parent_id":"c2","content":"Error: Path not found"}}`+"\n"), 0o644)
	// A run-1-era trajectory must not leak into the latest attempt.
	_ = os.WriteFile(filepath.Join(home, "traj", "1000100_c.jsonl"), []byte(`{"event":"start","node_id":"sub:prd"}`+"\n"), 0o644)

	reads := stageReads("proj-1", "S1")
	if len(reads) != 2 || reads[0] != (stageRead{Tool: "file_read", Path: "/p/brief.md", OK: true}) ||
		reads[1] != (stageRead{Tool: "file_glob", Path: "/ws/**/*", OK: false}) {
		t.Fatalf("reads = %#v", reads)
	}
	// A matched trajectory with no file calls is an empty list, not unknown.
	_ = os.MkdirAll(filepath.Join(home, "studio", "teams", "domain-factory", "runs", "proj-1-S2"), 0o755)
	_ = os.WriteFile(filepath.Join(home, "studio", "teams", "domain-factory", "runs", "proj-1-S2", "1.jsonl"), []byte(`{"ts":3000.0,"type":"run_started","payload":{"member":"req"}}`+"\n"+`{"ts":3010.0,"type":"run_finished","payload":{"member":"req"}}`+"\n"), 0o644)
	_ = os.WriteFile(filepath.Join(home, "traj", "3000100_d.jsonl"), []byte(`{"event":"start","node_id":"sub:req"}`+"\n"), 0o644)
	if got := stageReads("proj-1", "S2"); got == nil || len(got) != 0 {
		t.Fatalf("matched run with no reads = %#v, want empty non-nil", got)
	}
	if got := stageReads("proj-1", "S9"); got != nil {
		t.Fatalf("no run stream -> no reads, got %#v", got)
	}
}

func TestReviewProviderPrefersLocalGatewayServingModel(t *testing.T) {
	s := &Server{cfg: &config.Config{Provider: []config.Provider{
		{ID: "remote-glm", Type: config.ProviderOpenAICompat, BaseURL: "https://glm.example/v1", Model: "glm-5", Enabled: true},
		{ID: "off", Type: config.ProviderOpenAICompat, BaseURL: "http://127.0.0.1:11432/v1", Models: []string{"glm-5"}, Enabled: false},
		{ID: "local", Type: config.ProviderOpenAICompat, BaseURL: "http://127.0.0.1:11432/v1", Model: "gpt-6.2-astra", Models: []string{"glm-5", "gpt-6.1-terra"}, Enabled: true},
	}}}
	if p, ok := s.reviewProvider("glm-5"); !ok || p.ID != "local" {
		t.Fatalf("glm-5 -> %v, want the enabled local gateway", p)
	}
	if p, ok := s.reviewProvider("kimi-k3"); ok {
		t.Fatalf("a model no provider serves must not resolve, got %s", p.ID)
	}
}

func TestPipelineGateReviewShortCircuitsUnchangedFailedArtifactAndRetriesAfterRedo(t *testing.T) {
	f := &fakeReviewer{reply: `{"verdict":"fail","summary":"缺少实测","issues":["未在浏览器验证"]}`}
	stubReviewer(t, f)
	fb, _ := gateTestDaemonConfig(t, reviewBPConfigGet, rpcResult(`{"project_id":"proj-1","to_state":"S2","current_stage":"S2","status":"active"}`))
	writeBrief(t)
	s := newPipelineTestServer(t, fb.url)

	// 1st approve: calls reviewer -> fail -> 409.
	if rec := reviewGate(t, s, `{"action":"approve"}`); rec.Code != http.StatusConflict {
		t.Fatalf("1st approve status = %d, want 409", rec.Code)
	}
	if f.calls != 1 {
		t.Fatalf("reviewer calls = %d, want 1", f.calls)
	}

	// 2nd approve on unchanged artifact: short-circuits without calling reviewer
	// again (even if the model would now flip to pass).
	f.reply = `{"verdict":"pass","summary":"通过"}`
	if rec := reviewGate(t, s, `{"action":"approve"}`); rec.Code != http.StatusConflict {
		t.Fatalf("2nd approve unchanged status = %d, want 409", rec.Code)
	}
	if f.calls != 1 {
		t.Fatalf("unchanged failed artifact must not re-invoke reviewer, calls = %d", f.calls)
	}

	// Redo writes a new artifact version (new sha256) -> reviewer runs and passes.
	docs := filepath.Join(os.Getenv("FUSION_BUSINESS_CONFIG_ROOT"), "ai-1001", "docs")
	if err := os.WriteFile(filepath.Join(docs, "quote-ai-1001.md"), []byte("updated quote with real breakdown"), 0o644); err != nil {
		t.Fatal(err)
	}
	if rec := reviewGate(t, s, `{"action":"approve"}`); rec.Code != http.StatusOK {
		t.Fatalf("approve after redo status = %d, body %s", rec.Code, rec.Body.String())
	}
	if f.calls != 2 {
		t.Fatalf("reviewer calls after redo = %d, want 2", f.calls)
	}
}
