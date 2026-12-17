package server

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

// coworkHTTPFixture serves the upstream cowork web plane over TCP (the real
// plane is REST on the registered fusion-cowork-web port, not a UDS socket).
type coworkHTTPFixture struct {
	listener net.Listener
	server   *http.Server
	baseURL  string
}

func startCoworkHTTPFixture(t *testing.T, handler http.Handler) *coworkHTTPFixture {
	t.Helper()
	t.Setenv("FUSION_INTERNAL_HMAC_SECRET", "cowork-test-secret")
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen cowork HTTP fixture: %v", err)
	}
	fixture := &coworkHTTPFixture{listener: listener, baseURL: "http://" + listener.Addr().String()}
	fixture.server = &http.Server{Handler: handler, ReadHeaderTimeout: time.Second}
	go func() { _ = fixture.server.Serve(listener) }()
	t.Cleanup(func() {
		_ = fixture.server.Close()
		_ = listener.Close()
	})
	t.Setenv("FUSION_COWORK_WEB_URL", fixture.baseURL)
	return fixture
}

func TestCoworkUpstreamStateMapping(t *testing.T) {
	cases := map[string]string{
		"queued": "QUEUED", "running": "RUNNING", "paused": "WAITING_HUMAN_APPROVAL",
		"success": "SUCCEEDED", "failed": "FAILED", "cancelled": "CANCELLED",
	}
	for upstream, want := range cases {
		got, err := mapCoworkUpstreamState(upstream)
		if err != nil || got != want {
			t.Fatalf("mapCoworkUpstreamState(%q) = %q, %v", upstream, got, err)
		}
	}
	if _, err := mapCoworkUpstreamState("done"); err == nil || !strings.Contains(err.Error(), "invalid run_state") {
		t.Fatalf("unknown state error = %v", err)
	}
}

func TestCoworkRunStatusRecord(t *testing.T) {
	startCoworkHTTPFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/runs/job-1" {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"run_id": "job-1", "status": "success", "workflow_id": "INIT_TRIAGE",
			"steps":     []map[string]any{{"node_id": "n1", "summary": "done"}},
			"artifacts": []map[string]any{{"artifact_id": "art-1", "name": "report.md"}},
			"error":     "boom",
		})
	}))
	client := &coworkClient{cfg: coworkSocketConfig{}}
	run, err := client.runStatus(context.Background(), "job-1")
	if err != nil {
		t.Fatalf("runStatus: %v", err)
	}
	if run.JobID != "job-1" || run.RunState != "SUCCEEDED" {
		t.Fatalf("run = %+v", run)
	}
	if run.Error == nil || run.Error.Message != "boom" {
		t.Fatalf("error = %+v", run.Error)
	}
	if len(run.Artifacts) != 1 || run.Artifacts[0].ArtifactID != "art-1" {
		t.Fatalf("artifacts = %+v", run.Artifacts)
	}
}

func TestCoworkRunStatusRejectsUnknownStatus(t *testing.T) {
	startCoworkHTTPFixture(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"run_id":"job-1","status":"done"}`)
	}))
	client := &coworkClient{cfg: coworkSocketConfig{}}
	_, err := client.runStatus(context.Background(), "job-1")
	if err == nil || !strings.Contains(err.Error(), "invalid run_state") {
		t.Fatalf("error = %v", err)
	}
}

func TestCoworkRunCancel(t *testing.T) {
	startCoworkHTTPFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/runs/job-1/cancel" {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusAccepted)
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "cancelling", "run_id": "job-1"})
	}))
	client := &coworkClient{cfg: coworkSocketConfig{}}
	result, err := client.cancelRun(context.Background(), "job-1")
	if err != nil {
		t.Fatalf("cancelRun: %v", err)
	}
	if len(result.CascadedTo) != 0 {
		t.Fatalf("upstream has no cascade; result = %+v", result)
	}
}

func TestCoworkApprovalsUpstreamGap(t *testing.T) {
	startCoworkHTTPFixture(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("no approval HTTP call expected — upstream exposes no approval endpoints")
		w.WriteHeader(http.StatusNotFound)
	}))
	client := &coworkClient{cfg: coworkSocketConfig{}}
	approvals, err := client.pendingApprovals(context.Background())
	if err != nil || len(approvals) != 0 {
		t.Fatalf("pendingApprovals = %+v, %v", approvals, err)
	}
	err = client.decideApproval(context.Background(), "approval-1", coworkApprovalDecision{Decision: "approve", ExpectedVersion: 1})
	if err == nil || !strings.Contains(err.Error(), "no approval decision endpoint") {
		t.Fatalf("decideApproval error = %v", err)
	}
}

// recordFrame builds one upstream SSE frame ({event, run: record}).
func recordFrame(name string, record map[string]any) string {
	encoded, _ := json.Marshal(map[string]any{"event": name, "run": record})
	return "event: " + name + "\ndata: " + string(encoded) + "\n\n"
}

func recordWithSteps(status string, summaries ...string) map[string]any {
	steps := make([]map[string]any, 0, len(summaries))
	for i, s := range summaries {
		steps = append(steps, map[string]any{"node_id": "n" + string(rune('1'+i)), "summary": s})
	}
	return map[string]any{"run_id": "job-1", "status": status, "steps": steps}
}

func TestCoworkEventStreamMapsSnapshotAndSteps(t *testing.T) {
	startCoworkHTTPFixture(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher := w.(http.Flusher)
		_, _ = io.WriteString(w, ": hello\n\n")
		_, _ = io.WriteString(w, recordFrame("snapshot", recordWithSteps("running")))
		flusher.Flush()
		_, _ = io.WriteString(w, recordFrame("run_update", recordWithSteps("running", "hello ")))
		_, _ = io.WriteString(w, "event: ping\ndata: \n\n")
		_, _ = io.WriteString(w, recordFrame("run_update", recordWithSteps("running", "hello ", "world")))
		_, _ = io.WriteString(w, recordFrame("run_end", recordWithSteps("success", "hello ", "world")))
		flusher.Flush()
	}))
	client := &coworkClient{cfg: coworkSocketConfig{}}
	stream, err := client.streamRunEvents(context.Background(), "job-1", "")
	if err != nil {
		t.Fatalf("streamRunEvents: %v", err)
	}
	defer stream.Close()
	type ev struct {
		name  string
		text  string
		state string
	}
	var events []ev
	for {
		event, err := stream.Next()
		if err != nil {
			t.Fatalf("Next: %v", err)
		}
		events = append(events, ev{event.Event, event.Text, event.RunState})
		if event.Event == "job_state" && event.RunState == "SUCCEEDED" {
			break
		}
	}
	want := []ev{
		{"job_state", "", "RUNNING"},
		{"text_delta", "hello ", ""},
		{"job_state", "", "RUNNING"},
		{"text_delta", "world", ""},
		{"job_state", "", "RUNNING"},
		{"job_state", "", "SUCCEEDED"},
	}
	if len(events) != len(want) {
		t.Fatalf("events = %+v", events)
	}
	for i := range want {
		if events[i] != want[i] {
			t.Fatalf("event %d = %+v, want %+v", i, events[i], want[i])
		}
	}
}

func TestCoworkEventStreamRejectsUnknownUpstreamStatus(t *testing.T) {
	startCoworkHTTPFixture(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, recordFrame("snapshot", map[string]any{"run_id": "job-1", "status": "detached"}))
	}))
	client := &coworkClient{cfg: coworkSocketConfig{}}
	stream, err := client.streamRunEvents(context.Background(), "job-1", "")
	if err != nil {
		t.Fatalf("streamRunEvents: %v", err)
	}
	defer stream.Close()
	if _, err := stream.Next(); err == nil || !strings.Contains(err.Error(), "invalid run_state") {
		t.Fatalf("error = %v", err)
	}
}

func TestCoworkEventsReconnectFreshSnapshot(t *testing.T) {
	// Upstream ignores Last-Event-ID and always opens with a snapshot —
	// reconnects self-heal without a replay cursor.
	startCoworkHTTPFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/runs/job-1/events" {
			t.Errorf("path = %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.Header.Get("Last-Event-ID") != "" {
			t.Error("Last-Event-ID must not be sent upstream")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, recordFrame("snapshot", recordWithSteps("running", "after reconnect")))
	}))
	client := &coworkClient{cfg: coworkSocketConfig{}}
	stream, err := client.streamRunEvents(context.Background(), "job-1", "7")
	if err != nil {
		t.Fatalf("streamRunEvents: %v", err)
	}
	defer stream.Close()
	// The snapshot carries one step, so the summary text precedes the
	// state event of the same frame.
	event, err := stream.Next()
	if err != nil {
		t.Fatalf("Next: %v", err)
	}
	if event.Event != "text_delta" || event.Text != "after reconnect" {
		t.Fatalf("event = %+v", event)
	}
	event, err = stream.Next()
	if err != nil {
		t.Fatalf("Next: %v", err)
	}
	if event.Event != "job_state" || event.RunState != "RUNNING" || event.Run == nil || event.Run.Steps() != 1 {
		t.Fatalf("event = %+v", event)
	}
}

func TestCoworkEventStreamUnreachable(t *testing.T) {
	t.Setenv("FUSION_INTERNAL_HMAC_SECRET", "cowork-test-secret")
	t.Setenv("FUSION_COWORK_WEB_URL", "http://127.0.0.1:1")
	client := &coworkClient{cfg: coworkSocketConfig{}}
	if _, err := client.streamRunEvents(context.Background(), "job-1", ""); err == nil {
		t.Fatal("unreachable web plane must error")
	}
}
