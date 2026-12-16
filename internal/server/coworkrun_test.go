package server

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type coworkHTTPFixture struct {
	listener net.Listener
	server   *http.Server
	baseURL  string
}

func startCoworkHTTPFixture(t *testing.T, handler http.Handler) *coworkHTTPFixture {
	t.Helper()
	t.Setenv("FUSION_INTERNAL_HMAC_SECRET", "cowork-test-secret")
	dir, err := os.MkdirTemp("", "fc-http-*")
	if err != nil {
		t.Fatalf("fixture directory: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "cowork.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatalf("listen cowork HTTP fixture: %v", err)
	}
	fixture := &coworkHTTPFixture{listener: listener, baseURL: "http://cowork.local"}
	fixture.server = &http.Server{Handler: handler, ReadHeaderTimeout: time.Second}
	go func() { _ = fixture.server.Serve(listener) }()
	t.Cleanup(func() {
		_ = fixture.server.Close()
		_ = listener.Close()
	})
	t.Setenv("FUSION_COWORK_SOCKET", socket)
	return fixture
}

func TestCoworkRunStatusSnapshot(t *testing.T) {
	startCoworkHTTPFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/cowork/run/job-1" {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"job_id": "job-1", "run_state": "WAITING_HUMAN_APPROVAL", "phase": "RESEARCHING",
			"event_seq": 7, "artifacts": []map[string]any{{"artifact_id": "art-1", "name": "report.md"}},
			"gate_verdicts":     []map[string]any{{"gate": "G1", "decision": "pass"}},
			"pending_approvals": []map[string]any{{"approval_id": "approval-1", "version": 2}},
			"degradation_flags": []string{"PARTIAL_ARTIFACT"},
		})
	}))
	client := &coworkClient{cfg: coworkSocketConfig{}, baseURL: "http://cowork.local"}
	run, err := client.runStatus(context.Background(), "job-1")
	if err != nil {
		t.Fatalf("runStatus: %v", err)
	}
	if run.JobID != "job-1" || run.RunState != "WAITING_HUMAN_APPROVAL" || run.EventSeq != 7 {
		t.Fatalf("run = %+v", run)
	}
	if len(run.Artifacts) != 1 || run.Artifacts[0].ArtifactID != "art-1" || len(run.PendingApprovals) != 1 {
		t.Fatalf("hydration = %+v", run)
	}
	if len(run.DegradationFlags) != 1 || run.DegradationFlags[0] != "PARTIAL_ARTIFACT" {
		t.Fatalf("degradation = %+v", run)
	}
}

func TestCoworkRunStatusRejectsMalformedRunState(t *testing.T) {
	startCoworkHTTPFixture(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"job_id":"job-1","run_state":"done"}`)
	}))
	client := &coworkClient{cfg: coworkSocketConfig{}, baseURL: "http://cowork.local"}
	_, err := client.runStatus(context.Background(), "job-1")
	if err == nil || !strings.Contains(err.Error(), "invalid run_state") {
		t.Fatalf("error = %v", err)
	}
}

func TestCoworkRunCancel(t *testing.T) {
	startCoworkHTTPFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/cowork/run/job-1/cancel" {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusAccepted)
		_ = json.NewEncoder(w).Encode(map[string]any{"cascaded_to": []string{"sub-1", "sub-2"}})
	}))
	client := &coworkClient{cfg: coworkSocketConfig{}, baseURL: "http://cowork.local"}
	result, err := client.cancelRun(context.Background(), "job-1")
	if err != nil {
		t.Fatalf("cancelRun: %v", err)
	}
	if len(result.CascadedTo) != 2 || result.CascadedTo[1] != "sub-2" {
		t.Fatalf("result = %+v", result)
	}
}

func TestCoworkApprovalDecisionCAS(t *testing.T) {
	startCoworkHTTPFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/cowork/approvals/approval-1" {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode body: %v", err)
		}
		if body["decision"] != "approve" || body["comment"] != "looks safe" || body["expected_version"] != float64(3) {
			t.Errorf("body = %+v", body)
		}
		if r.Header.Get("Idempotency-Key") == "" {
			t.Error("missing Idempotency-Key")
		}
		w.WriteHeader(http.StatusConflict)
		_ = json.NewEncoder(w).Encode(map[string]any{"code": "version_conflict", "message": "version changed"})
	}))
	client := &coworkClient{cfg: coworkSocketConfig{}, baseURL: "http://cowork.local"}
	err := client.decideApproval(context.Background(), "approval-1", coworkApprovalDecision{
		Decision: "approve", Comment: "looks safe", ExpectedVersion: 3,
	})
	var httpErr *coworkHTTPError
	if !errors.As(err, &httpErr) || httpErr.StatusCode != http.StatusConflict {
		t.Fatalf("error = %T %v", err, err)
	}
}

func TestCoworkPendingApprovals(t *testing.T) {
	startCoworkHTTPFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/cowork/approvals/pending" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"approvals": []map[string]any{{
			"approval_id": "approval-1", "job_id": "job-1", "version": 1,
			"tool_name": "ShellExec", "created_at": "2026-12-16T00:00:00Z",
		}}})
	}))
	client := &coworkClient{cfg: coworkSocketConfig{}, baseURL: "http://cowork.local"}
	approvals, err := client.pendingApprovals(context.Background())
	if err != nil {
		t.Fatalf("pendingApprovals: %v", err)
	}
	if len(approvals) != 1 || approvals[0].ApprovalID != "approval-1" || approvals[0].Version != 1 {
		t.Fatalf("approvals = %+v", approvals)
	}
}

func TestCoworkEventsResumeNextConnection(t *testing.T) {
	var mu sync.Mutex
	var resumeIDs []string
	startCoworkHTTPFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		resumeIDs = append(resumeIDs, r.Header.Get("Last-Event-ID"))
		request := len(resumeIDs)
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		flusher := w.(http.Flusher)
		if request == 1 {
			_, _ = io.WriteString(w, "id: 1\nevent: text_delta\ndata: {\"job_id\":\"job-1\",\"event_seq\":1,\"text\":\"first\"}\n\n")
			flusher.Flush()
			time.Sleep(50 * time.Millisecond)
			hj, ok := w.(http.Hijacker)
			if !ok {
				t.Error("response writer cannot hijack")
				return
			}
			conn, _, err := hj.Hijack()
			if err == nil {
				_ = conn.Close()
			}
			return
		}
		_, _ = io.WriteString(w, "id: 2\nevent: job_state\ndata: {\"job_id\":\"job-1\",\"run_state\":\"SUCCEEDED\",\"event_seq\":2}\n\n")
		flusher.Flush()
	}))
	client := &coworkClient{cfg: coworkSocketConfig{}, baseURL: "http://cowork.local"}
	events, err := client.streamRunEvents(context.Background(), "job-1", "")
	if err != nil {
		t.Fatalf("first stream: %v", err)
	}
	first, err := events.Next()
	if err != nil || first.Text != "first" {
		t.Fatalf("first = %+v err=%v", first, err)
	}
	if _, err := events.Next(); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("disconnect error = %v", err)
	}
	_ = events.Close()
	resumed, err := client.streamRunEvents(context.Background(), "job-1", events.LastEventID())
	if err != nil {
		t.Fatalf("resumed stream: %v", err)
	}
	defer resumed.Close()
	second, err := resumed.Next()
	if err != nil || second.Run == nil || second.Run.RunState != "SUCCEEDED" {
		t.Fatalf("second = %+v err=%v", second, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(resumeIDs) != 2 || resumeIDs[1] != "1" {
		t.Fatalf("resume IDs = %v", resumeIDs)
	}
}

func TestCoworkEventsCancelUnblocksNext(t *testing.T) {
	startCoworkHTTPFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	client := &coworkClient{cfg: coworkSocketConfig{}, baseURL: "http://cowork.local"}
	ctx, cancel := context.WithCancel(context.Background())
	events, err := client.streamRunEvents(ctx, "job-1", "")
	if err != nil {
		t.Fatalf("stream: %v", err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := events.Next()
		done <- err
	}()
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("Next returned nil after cancellation")
		}
	case <-time.After(time.Second):
		t.Fatal("Next remained blocked after cancellation")
	}
	_ = events.Close()
}

func TestCoworkEventsResumeAndMultiplex(t *testing.T) {
	var lastEventID string
	startCoworkHTTPFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/cowork/run/job-1/events" || r.Header.Get("Accept") != "text/event-stream" {
			t.Errorf("request = %s accept=%q", r.URL.Path, r.Header.Get("Accept"))
			w.WriteHeader(http.StatusNotFound)
			return
		}
		lastEventID = r.Header.Get("Last-Event-ID")
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(w, ": heartbeat\n\n")
		_, _ = fmt.Fprint(w, "id: 8\nevent: job_state\ndata: {\"job_id\":\"job-1\",\"run_state\":\"RUNNING\",\"phase\":\"CODING\",\"agent_id\":\"lead\",\"subagent_id\":\"worker-1\",\"event_seq\":8}\n\n")
		_, _ = fmt.Fprint(w, "id: 9\nevent: text_delta\ndata: {\"job_id\":\"job-1\",\"agent_id\":\"lead\",\"subagent_id\":\"worker-1\",\"text\":\"hello\",\"event_seq\":9}\n\n")
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
	}))
	client := &coworkClient{cfg: coworkSocketConfig{}, baseURL: "http://cowork.local"}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	events, err := client.streamRunEvents(ctx, "job-1", "7")
	if err != nil {
		t.Fatalf("streamRunEvents: %v", err)
	}
	defer events.Close()
	first, err := events.Next()
	if err != nil {
		t.Fatalf("first event: %v", err)
	}
	second, err := events.Next()
	if err != nil {
		t.Fatalf("second event: %v", err)
	}
	if lastEventID != "7" {
		t.Fatalf("Last-Event-ID = %q", lastEventID)
	}
	if first.ID != "8" || first.Event != "job_state" || first.Run.AgentID != "lead" || first.Run.SubagentID != "worker-1" {
		t.Fatalf("first = %+v run=%+v", first, first.Run)
	}
	if second.Event != "text_delta" || second.Text != "hello" || second.SubagentID != "worker-1" || events.LastEventID() != "9" {
		t.Fatalf("second = %+v last=%q", second, events.LastEventID())
	}
}

func TestCoworkEventsMultilineData(t *testing.T) {
	startCoworkHTTPFixture(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "id: 10\nevent: text_delta\ndata: {\"job_id\":\"job-1\",\ndata: \"text\":\"hello\",\"event_seq\":10}\n\n")
	}))
	client := &coworkClient{cfg: coworkSocketConfig{}, baseURL: "http://cowork.local"}
	events, err := client.streamRunEvents(context.Background(), "job-1", "")
	if err != nil {
		t.Fatalf("streamRunEvents: %v", err)
	}
	defer events.Close()
	event, err := events.Next()
	if err != nil || event.Text != "hello" || event.ID != "10" {
		t.Fatalf("event = %+v err=%v", event, err)
	}
}

func TestCoworkEventsReplayLossRecoversSnapshot(t *testing.T) {
	requests := 0
	startCoworkHTTPFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/cowork/run/job-1/events":
			requests++
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "id: 99\nevent: replay_lost\ndata: {\"job_id\":\"job-1\",\"event_seq\":99}\n\n")
		case "/api/cowork/run/job-1":
			_ = json.NewEncoder(w).Encode(map[string]any{"job_id": "job-1", "run_state": "SUCCEEDED", "event_seq": 100})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	client := &coworkClient{cfg: coworkSocketConfig{}, baseURL: "http://cowork.local"}
	events, err := client.streamRunEvents(context.Background(), "job-1", "7")
	if err != nil {
		t.Fatalf("streamRunEvents: %v", err)
	}
	defer events.Close()
	event, err := events.Next()
	if err != nil {
		t.Fatalf("Next: %v", err)
	}
	if event.Event != "snapshot" || event.Run == nil || event.Run.RunState != "SUCCEEDED" || event.Run.EventSeq != 100 || requests != 1 {
		t.Fatalf("event = %+v run=%+v requests=%d", event, event.Run, requests)
	}
}

func TestCoworkEventsHTTPReplayConflict(t *testing.T) {
	startCoworkHTTPFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/cowork/run/job-1/events" {
			w.WriteHeader(http.StatusConflict)
			_, _ = io.WriteString(w, `{"code":"replay_window_lost"}`)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"job_id": "job-1", "run_state": "RUNNING", "event_seq": 11})
	}))
	client := &coworkClient{cfg: coworkSocketConfig{}, baseURL: "http://cowork.local"}
	events, err := client.streamRunEvents(context.Background(), "job-1", "7")
	if err != nil {
		t.Fatalf("streamRunEvents: %v", err)
	}
	defer events.Close()
	event, err := events.Next()
	if err != nil || event.Event != "snapshot" || event.Run == nil || event.Run.EventSeq != 11 {
		t.Fatalf("event = %+v err=%v", event, err)
	}
}

func TestCoworkEventsHTTPErrorVisible(t *testing.T) {
	startCoworkHTTPFixture(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = io.WriteString(w, `{"message":"cowork offline"}`)
	}))
	client := &coworkClient{cfg: coworkSocketConfig{}, baseURL: "http://cowork.local"}
	_, err := client.streamRunEvents(context.Background(), "job-1", "")
	var httpErr *coworkHTTPError
	if !errors.As(err, &httpErr) || httpErr.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("error = %T %v", err, err)
	}
}

var _ = bufio.NewReader
