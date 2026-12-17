package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dahai80/fusion-console/internal/config"
	"github.com/dahai80/fusion-console/internal/store"
)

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
	case r.Method == http.MethodPost && r.URL.Path == "/api/cowork/dispatch":
		var params coworkDispatchParams
		if err := json.NewDecoder(r.Body).Decode(&params); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		jobID := fmt.Sprintf("job-%d", len(f.jobs)+1)
		f.jobs[jobID] = coworkRun{JobID: jobID, RunState: "QUEUED", EventSeq: 1}
		w.WriteHeader(http.StatusAccepted)
		_ = json.NewEncoder(w).Encode(coworkDispatchResult{
			JobID: jobID, RunState: "QUEUED", EventsURL: "/api/cowork/run/" + jobID + "/events",
			StatusURL: "/api/cowork/run/" + jobID, CancelURL: "/api/cowork/run/" + jobID + "/cancel",
			CreatedAt: time.Now().UTC().Format(time.RFC3339),
		})
	case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/events"):
		jobID := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/cowork/run/"), "/events")
		f.lastEvent = append(f.lastEvent, r.Header.Get("Last-Event-ID"))
		if f.failOpen {
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(map[string]any{"message": "stream unavailable"})
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, ": heartbeat\n\n")
		seq := 1
		if r.Header.Get("Last-Event-ID") == "1" {
			seq = 2
		}
		if seq == 1 {
			_, _ = io.WriteString(w, "id: 1\nevent: job_state\ndata: {\"job_id\":\""+jobID+"\",\"run_state\":\"RUNNING\",\"phase\":\"CODING\",\"event_seq\":1}\n\n")
		}
		for i, text := range f.text[jobID] {
			_, _ = fmt.Fprintf(w, "id: %d\nevent: text_delta\ndata: {\"job_id\":%q,\"event_seq\":%d,\"agent_id\":\"lead\",\"subagent_id\":\"worker-%d\",\"text\":%q}\n\n", i+2, jobID, i+2, i+1, text)
		}
		finalSeq := len(f.text[jobID]) + 2
		_, _ = fmt.Fprintf(w, "id: %d\nevent: job_state\ndata: {\"job_id\":%q,\"run_state\":\"SUCCEEDED\",\"phase\":\"DONE\",\"event_seq\":%d,\"artifacts\":[{\"artifact_id\":\"art-1\",\"name\":\"result.md\"}],\"final_artifact_id\":\"art-1\"}\n\n", finalSeq, jobID, finalSeq)
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/cowork/run/"):
		jobID := strings.TrimPrefix(r.URL.Path, "/api/cowork/run/")
		run := f.jobs[jobID]
		if f.running {
			run.RunState = "RUNNING"
		} else if f.cancelled[jobID] {
			run.RunState = "CANCELLED"
		} else {
			run.RunState = "SUCCEEDED"
		}
		run.EventSeq = int64(len(f.text[jobID]) + 2)
		run.Artifacts = []coworkArtifact{{ArtifactID: "art-1", Name: "result.md"}}
		_ = json.NewEncoder(w).Encode(run)
	case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/cancel"):
		jobID := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/cowork/run/"), "/cancel")
		f.cancelled[jobID] = true
		w.WriteHeader(http.StatusAccepted)
		_ = json.NewEncoder(w).Encode(coworkCancelResult{CascadedTo: []string{"sub-1"}})
	case r.Method == http.MethodGet && r.URL.Path == "/api/cowork/approvals/pending":
		_ = json.NewEncoder(w).Encode(map[string]any{"approvals": f.approvals})
	case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/cowork/approvals/"):
		var decision coworkApprovalDecision
		_ = json.NewDecoder(r.Body).Decode(&decision)
		if decision.ExpectedVersion != f.approvals[0].Version {
			w.WriteHeader(http.StatusConflict)
			_ = json.NewEncoder(w).Encode(map[string]any{"code": "version_conflict", "message": "version changed"})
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

func TestCoworkRunEventsRouteForwardsLastEventID(t *testing.T) {
	fixture := &coworkRouteFixture{jobs: map[string]coworkRun{"job-1": {JobID: "job-1", RunState: "RUNNING", EventSeq: 1}}, text: map[string][]string{"job-1": {"after reconnect"}}, cancelled: map[string]bool{}}
	s, _ := newCoworkRouteServer(t, fixture)
	req := httptest.NewRequest(http.MethodGet, "/api/cowork/run/job-1/events", nil)
	req.Header.Set("Last-Event-ID", "1")
	req.AddCookie(loginCookie(t, s))
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "after reconnect") {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if len(fixture.lastEvent) != 1 || fixture.lastEvent[0] != "1" {
		t.Fatalf("last event IDs = %v", fixture.lastEvent)
	}
}

func TestCoworkRunCancelRoute(t *testing.T) {
	fixture := &coworkRouteFixture{jobs: map[string]coworkRun{"job-1": {JobID: "job-1", RunState: "RUNNING"}}, text: map[string][]string{}, cancelled: map[string]bool{}}
	s, _ := newCoworkRouteServer(t, fixture)
	req := httptest.NewRequest(http.MethodPost, "/api/cowork/run/job-1/cancel", strings.NewReader(`{}`))
	req.AddCookie(loginCookie(t, s))
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusAccepted || !fixture.cancelled["job-1"] || !strings.Contains(rec.Body.String(), "sub-1") {
		t.Fatalf("status=%d body=%s cancelled=%v", rec.Code, rec.Body.String(), fixture.cancelled)
	}
}

func TestCoworkApprovalRoutesAndCASConflict(t *testing.T) {
	fixture := &coworkRouteFixture{jobs: map[string]coworkRun{}, text: map[string][]string{}, cancelled: map[string]bool{}, approvals: []coworkApproval{{ApprovalID: "approval-1", JobID: "job-1", Version: 2}}}
	s, _ := newCoworkRouteServer(t, fixture)
	pending := httptest.NewRequest(http.MethodGet, "/api/cowork/approvals/pending", nil)
	pending.AddCookie(loginCookie(t, s))
	pendingRec := httptest.NewRecorder()
	s.mux.ServeHTTP(pendingRec, pending)
	if pendingRec.Code != http.StatusOK || !strings.Contains(pendingRec.Body.String(), "approval-1") {
		t.Fatalf("pending status=%d body=%s", pendingRec.Code, pendingRec.Body.String())
	}
	conflict := httptest.NewRequest(http.MethodPost, "/api/cowork/approvals/approval-1", strings.NewReader(`{"decision":"approve","comment":"ok","expected_version":1}`))
	conflict.AddCookie(loginCookie(t, s))
	conflictRec := httptest.NewRecorder()
	s.mux.ServeHTTP(conflictRec, conflict)
	if conflictRec.Code != http.StatusConflict {
		t.Fatalf("conflict status=%d body=%s", conflictRec.Code, conflictRec.Body.String())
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
			_, _ = io.WriteString(w, "id: 1\nevent: text_delta\ndata: {\"job_id\":\"job-1\",\"event_seq\":1,\"text\":\"partial\"}\n\n")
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

func TestCoworkClientRequiresHMACSecret(t *testing.T) {
	startCoworkHTTPFixture(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(coworkRun{JobID: "job-1", RunState: "RUNNING"})
	}))
	t.Setenv("FUSION_INTERNAL_HMAC_SECRET", "")
	client := &coworkClient{cfg: coworkSocketConfig{}, baseURL: "http://cowork.local"}
	_, err := client.runStatus(context.Background(), "job-1")
	if err == nil || !strings.Contains(err.Error(), "FUSION_INTERNAL_HMAC_SECRET") {
		t.Fatalf("error = %v", err)
	}
}

var _ net.Conn
