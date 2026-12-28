package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dahai80/fusion-console/internal/config"
	"github.com/dahai80/fusion-console/internal/store"
)

// coworkRouteFixture mimics the upstream cowork web plane (issue #827/#834
// REST surface): POST /api/dispatch, GET /api/runs/{id}, cancel, SSE events
// carrying {event, run: record} frames.
type coworkRouteFixture struct {
	mu           sync.Mutex
	jobs         map[string]coworkRun
	text         map[string][]string
	cancelled    map[string]bool
	approvals    []coworkApproval
	lastEvent    []string
	signatures   []string
	expireStream context.CancelFunc
	failOpen     bool
	running      bool
}

func (f *coworkRouteFixture) approvalsEmpty() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.approvals) == 0
}

func (f *coworkRouteFixture) record(jobID, status string, stepCount int) map[string]any {
	steps := make([]map[string]any, 0, len(f.text[jobID]))
	for i, s := range f.text[jobID] {
		if i >= stepCount && stepCount > 0 {
			break
		}
		steps = append(steps, map[string]any{"node_id": fmt.Sprintf("n%d", i+1), "summary": s})
	}
	record := map[string]any{"run_id": jobID, "status": status, "steps": steps}
	if status == "success" {
		record["artifacts"] = []map[string]any{{"artifact_id": "art-1", "name": "result.md"}}
	}
	return record
}

func (f *coworkRouteFixture) eventFrame(name string, record map[string]any) string {
	encoded, _ := json.Marshal(map[string]any{"event": name, "run": record})
	return "event: " + name + "\ndata: " + string(encoded) + "\n\n"
}

func (f *coworkRouteFixture) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Header.Get("X-Signature") == "" {
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(map[string]any{"message": "signature required"})
		return
	}
	f.signatures = append(f.signatures, r.Header.Get("X-Signature"))
	switch {
	case r.Method == http.MethodPost && r.URL.Path == "/api/dispatch":
		var params coworkDispatchParams
		if err := json.NewDecoder(r.Body).Decode(&params); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		jobID := fmt.Sprintf("job-%d", len(f.jobs)+1)
		f.jobs[jobID] = coworkRun{JobID: jobID, RunState: "QUEUED", EventSeq: 1}
		w.WriteHeader(http.StatusAccepted)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"run_id": jobID, "status": "queued", "workflow_id": params.WorkflowID,
			"events_url": "/api/runs/" + jobID + "/events", "created_at": time.Now().UTC().Format(time.RFC3339),
		})
	case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/events"):
		jobID := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/runs/"), "/events")
		f.lastEvent = append(f.lastEvent, r.Header.Get("Last-Event-ID"))
		failOpen, expire, holdOpen := f.failOpen, f.expireStream != nil, f.running
		stepText := append([]string(nil), f.text[jobID]...)
		f.mu.Unlock()
		defer f.mu.Lock()
		if failOpen {
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(map[string]any{"detail": map[string]any{"code": "stream_unavailable", "message": "stream unavailable"}})
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		flusher := w.(http.Flusher)
		_, _ = io.WriteString(w, f.eventFrame("snapshot", f.record(jobID, "running", 0)))
		flusher.Flush()
		for i := range stepText {
			_, _ = io.WriteString(w, f.eventFrame("run_update", f.record(jobID, "running", i+1)))
			flusher.Flush()
		}
		if expire {
			<-r.Context().Done()
			return
		}
		if !holdOpen {
			_, _ = io.WriteString(w, f.eventFrame("run_end", f.record(jobID, "success", 0)))
			flusher.Flush()
		}
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/runs/"):
		jobID := strings.TrimPrefix(r.URL.Path, "/api/runs/")
		status := "success"
		if f.running && !f.cancelled[jobID] {
			status = "running"
		} else if f.cancelled[jobID] {
			status = "cancelled"
		}
		_ = json.NewEncoder(w).Encode(f.record(jobID, status, 0))
	case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/cancel"):
		jobID := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/runs/"), "/cancel")
		f.cancelled[jobID] = true
		w.WriteHeader(http.StatusAccepted)
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "cancelling", "run_id": jobID})
	case r.Method == http.MethodGet && r.URL.Path == "/api/permissions/pending":
		encoded := make([]map[string]any, 0, len(f.approvals))
		for _, a := range f.approvals {
			encoded = append(encoded, map[string]any{
				"action_id": a.ApprovalID, "source": "local", "tool_name": a.ToolName,
				"workflow": a.Workflow, "node_id": a.NodeID, "execution_id": a.JobID,
				"restored": a.Restored,
			})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"approvals": encoded})
	case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/permissions/pending/") && strings.HasSuffix(r.URL.Path, "/confirm"):
		var body struct {
			Approved bool `json:"approved"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if !body.Approved {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]any{"detail": map[string]any{"code": "rejected", "message": "deny is not a fixture path"}})
			return
		}
		f.approvals = nil
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func newCoworkRouteServer(t *testing.T, fixture *coworkRouteFixture) (*Server, int64) {
	t.Helper()
	startCoworkHTTPFixture(t, fixture)
	t.Setenv("FUSION_INTERNAL_HMAC_SECRET", "route-test-secret")
	st, err := store.Open(t.TempDir() + "/test.db")
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	conv, err := st.CreateConversation("admin", "cowork", "chat", "", "")
	if err != nil {
		t.Fatalf("conversation: %v", err)
	}
	s := New(&config.Config{Server: config.ServerConfig{DataDir: t.TempDir()}}, t.TempDir(), st)
	s.cfg.Harness.Enabled = false
	s.cfg.Features.CoworkDispatch = true
	s.cfg.Orchestrator.Mode = "auto"
	s.cfg.Cowork.ChatWorkflowID = "INIT_TRIAGE"
	s.cfg.Provider = []config.Provider{{
		ID: "gateway", Name: "gateway", Type: config.ProviderGateway,
		BaseURL: "http://127.0.0.1:11432/v1", Model: "glm-5", Enabled: true,
	}}
	return s, conv
}

func serveCoworkChat(t *testing.T, s *Server, conv int64) []map[string]any {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/chat", strings.NewReader(fmt.Sprintf(`{"conversation_id":%d,"provider_id":"gateway","content":"build report","orchestrate":true}`, conv)))
	req.AddCookie(loginCookie(t, s))
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("chat status = %d body=%s", rec.Code, rec.Body.String())
	}
	var events []map[string]any
	for _, frame := range strings.Split(rec.Body.String(), "\n\n") {
		for _, line := range strings.Split(frame, "\n") {
			if strings.HasPrefix(line, "data: ") {
				var event map[string]any
				if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &event); err != nil {
					t.Fatalf("decode event %q: %v", line, err)
				}
				events = append(events, event)
			}
		}
	}
	return events
}

func TestCoworkChatStreamsToTerminalAndPersistsRun(t *testing.T) {
	fixture := &coworkRouteFixture{jobs: map[string]coworkRun{}, text: map[string][]string{"job-1": {"hello ", "world"}}, cancelled: map[string]bool{}}
	s, conv := newCoworkRouteServer(t, fixture)
	events := serveCoworkChat(t, s, conv)
	var deltas []string
	terminal := false
	for _, event := range events {
		if event["type"] == "delta" {
			deltas = append(deltas, event["text"].(string))
		}
		if event["type"] == "cowork_run" && event["run_state"] == "SUCCEEDED" {
			terminal = true
		}
	}
	if strings.Join(deltas, "") != "hello world" || !terminal {
		t.Fatalf("events = %+v", events)
	}
	messages, err := s.store.ListMessagesForUser("admin", conv)
	if err != nil {
		t.Fatalf("messages: %v", err)
	}
	if len(messages) != 2 || messages[1].Content != "hello world" || messages[1].JobID != "job-1" || len(messages[1].ArtifactIDs) != 1 || messages[1].ArtifactIDs[0] != "art-1" {
		t.Fatalf("messages = %+v", messages)
	}
}

func TestCoworkRunEventsRouteForwardsRunFrames(t *testing.T) {
	fixture := &coworkRouteFixture{jobs: map[string]coworkRun{"job-1": {JobID: "job-1", RunState: "RUNNING", EventSeq: 1}}, text: map[string][]string{"job-1": {"after reconnect"}}, cancelled: map[string]bool{}}
	s, _ := newCoworkRouteServer(t, fixture)
	req := httptest.NewRequest(http.MethodGet, "/api/cowork/run/job-1/events", nil)
	req.AddCookie(loginCookie(t, s))
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "after reconnect") {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestCoworkRunCancelRoute(t *testing.T) {
	fixture := &coworkRouteFixture{jobs: map[string]coworkRun{"job-1": {JobID: "job-1", RunState: "RUNNING"}}, text: map[string][]string{}, cancelled: map[string]bool{}}
	s, _ := newCoworkRouteServer(t, fixture)
	req := httptest.NewRequest(http.MethodPost, "/api/cowork/run/job-1/cancel", strings.NewReader(`{}`))
	req.AddCookie(loginCookie(t, s))
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusAccepted || !fixture.cancelled["job-1"] {
		t.Fatalf("status=%d body=%s cancelled=%v", rec.Code, rec.Body.String(), fixture.cancelled)
	}
}

func TestCoworkApprovalsProxyRoutes(t *testing.T) {
	fixture := &coworkRouteFixture{jobs: map[string]coworkRun{}, text: map[string][]string{}, cancelled: map[string]bool{}, approvals: []coworkApproval{{ApprovalID: "local_875664fa", JobID: "run_77e871ac5feb", ToolName: "factory_gate", Workflow: "工厂商业环", NodeID: "gate_g1"}}}
	s, _ := newCoworkRouteServer(t, fixture)
	pending := httptest.NewRequest(http.MethodGet, "/api/cowork/approvals/pending", nil)
	pending.AddCookie(loginCookie(t, s))
	pendingRec := httptest.NewRecorder()
	s.mux.ServeHTTP(pendingRec, pending)
	if pendingRec.Code != http.StatusOK || !strings.Contains(pendingRec.Body.String(), "local_875664fa") || !strings.Contains(pendingRec.Body.String(), "factory_gate") {
		t.Fatalf("pending status=%d body=%s", pendingRec.Code, pendingRec.Body.String())
	}
	decide := httptest.NewRequest(http.MethodPost, "/api/cowork/approvals/local_875664fa", strings.NewReader(`{"decision":"approve","comment":"g1 ok"}`))
	decide.AddCookie(loginCookie(t, s))
	decideRec := httptest.NewRecorder()
	s.mux.ServeHTTP(decideRec, decide)
	if decideRec.Code != http.StatusOK || !fixture.approvalsEmpty() {
		t.Fatalf("decide status=%d body=%s approvals=%+v", decideRec.Code, decideRec.Body.String(), fixture.approvals)
	}
}

func TestCoworkMessageHydrationIncludesRunSnapshot(t *testing.T) {
	fixture := &coworkRouteFixture{jobs: map[string]coworkRun{"job-1": {JobID: "job-1", RunState: "RUNNING", EventSeq: 1}}, text: map[string][]string{"job-1": {"saved"}}, cancelled: map[string]bool{}}
	s, conv := newCoworkRouteServer(t, fixture)
	if _, err := s.store.AppendRunMessage(conv, "assistant", "saved", "{}", "job-1", []string{"art-1"}); err != nil {
		t.Fatalf("append run message: %v", err)
	}
	req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/conversations/%d/messages", conv), nil)
	req.AddCookie(loginCookie(t, s))
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var body struct {
		Messages []struct {
			JobID       string     `json:"job_id"`
			ArtifactIDs []string   `json:"artifact_ids"`
			Run         *coworkRun `json:"Run"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(body.Messages) != 1 || body.Messages[0].Run == nil || body.Messages[0].Run.RunState != "SUCCEEDED" {
		t.Fatalf("body = %+v", body)
	}
	if body.Messages[0].JobID != "job-1" || len(body.Messages[0].ArtifactIDs) != 1 || body.Messages[0].ArtifactIDs[0] != "art-1" {
		t.Fatalf("run references = %+v", body.Messages[0])
	}
}

func TestCoworkChatDoesNotPersistRunningSnapshotAsFinal(t *testing.T) {
	s, conv := newCoworkRouteServer(t, &coworkRouteFixture{jobs: map[string]coworkRun{}, text: map[string][]string{"job-1": {"partial"}}, cancelled: map[string]bool{}, failOpen: true, running: true})
	ctx := s.coworkContext(httptest.NewRequest(http.MethodPost, "/api/chat", nil))
	var sent []map[string]any
	s.runCoworkChatTurn(ctx, coworkChatRequest{ConversationID: conv}, "admin", "glm-5", 0, func(event map[string]any) { sent = append(sent, event) })
	messages, err := s.store.ListMessagesForUser("admin", conv)
	if err != nil {
		t.Fatalf("messages: %v", err)
	}
	if len(messages) != 0 {
		t.Fatalf("nonterminal run persisted as final: %+v", messages)
	}
	if len(sent) < 2 || sent[len(sent)-1]["type"] != "cowork_run" || sent[len(sent)-1]["run_state"] != "RUNNING" {
		t.Fatalf("nonterminal recovery must stay visible: %+v", sent)
	}
}

func TestCoworkChatPersistsJobIDAtDispatchTime(t *testing.T) {
	s, conv := newCoworkRouteServer(t, &coworkRouteFixture{jobs: map[string]coworkRun{}, text: map[string][]string{}, cancelled: map[string]bool{}, failOpen: true, running: true})
	events := serveCoworkChat(t, s, conv)
	lastRun := map[string]any{}
	for _, event := range events {
		if event["type"] == "cowork_run" {
			lastRun = event
		}
	}
	if lastRun["run_state"] != "RUNNING" {
		t.Fatalf("nonterminal run must stay visible: %+v", events)
	}
	messages, err := s.store.ListMessagesForUser("admin", conv)
	if err != nil {
		t.Fatalf("messages: %v", err)
	}
	if len(messages) != 1 || messages[0].Role != "user" {
		t.Fatalf("expected only the user row before terminal, got %+v", messages)
	}
	if messages[0].JobID != "job-1" {
		t.Fatalf("user message must carry job_id at dispatch time: %+v", messages[0])
	}
}

func TestCoworkChatRecoversTerminalAfterTurnTimeout(t *testing.T) {
	fixture := &coworkRouteFixture{jobs: map[string]coworkRun{}, text: map[string][]string{"job-1": {"partial"}}, cancelled: map[string]bool{}}
	expireCtx, expire := context.WithCancel(context.Background())
	fixture.expireStream = expire
	t.Cleanup(expire)
	streaming := fixture.ServeHTTP
	fixtureHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/events") {
			flusher := w.(http.Flusher)
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, fixture.eventFrame("snapshot", fixture.record("job-1", "running", 0)))
			_, _ = io.WriteString(w, fixture.eventFrame("run_update", fixture.record("job-1", "running", 1)))
			flusher.Flush()
			<-expireCtx.Done()
			return
		}
		streaming(w, r)
	})
	startCoworkHTTPFixture(t, fixtureHandler)
	t.Setenv("FUSION_INTERNAL_HMAC_SECRET", "route-test-secret")
	st, err := store.Open(t.TempDir() + "/test.db")
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	conv, err := st.CreateConversation("admin", "cowork", "chat", "", "")
	if err != nil {
		t.Fatalf("conversation: %v", err)
	}
	s := New(&config.Config{Server: config.ServerConfig{DataDir: t.TempDir()}}, t.TempDir(), st)
	s.cfg.Features.CoworkDispatch = true
	s.cfg.Cowork.ChatWorkflowID = "INIT_TRIAGE"
	ctx, cancel := context.WithCancel(s.coworkContext(httptest.NewRequest(http.MethodPost, "/api/chat", nil)))
	defer cancel()
	var sent []map[string]any
	s.runCoworkChatTurn(ctx, coworkChatRequest{ConversationID: conv}, "admin", "glm-5", 0, func(event map[string]any) {
		sent = append(sent, event)
		if event["type"] == "delta" {
			expire()
			cancel()
		}
	})
	messages, err := s.store.ListMessagesForUser("admin", conv)
	if err != nil {
		t.Fatalf("messages: %v", err)
	}
	if len(messages) != 1 || messages[0].Content != "partial" || messages[0].JobID != "job-1" {
		t.Fatalf("terminal was not recovered: messages=%+v events=%+v", messages, sent)
	}
}

func TestCoworkHTTPRequestsHaveSignedContext(t *testing.T) {
	fixture := &coworkRouteFixture{jobs: map[string]coworkRun{}, text: map[string][]string{"job-1": {"ok"}}, cancelled: map[string]bool{}}
	s, conv := newCoworkRouteServer(t, fixture)
	_ = serveCoworkChat(t, s, conv)
	if len(fixture.signatures) == 0 || fixture.signatures[0] == "" {
		t.Fatal("missing request signatures")
	}
}
