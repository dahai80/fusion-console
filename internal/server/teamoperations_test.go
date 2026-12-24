package server

import (
	"bufio"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/dahai80/fusion-console/internal/store"
)

type teamOperationsFixture struct {
	socket     string
	failMethod string
	mu         sync.Mutex
	calls      []string
}

func newTeamOperationsFixture(t *testing.T) *teamOperationsFixture {
	t.Helper()
	dir, _ := os.MkdirTemp("", "fc-team-ops-*")
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "studio.sock")
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	f := &teamOperationsFixture{socket: socket}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				sc := bufio.NewScanner(c)
				sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
				for sc.Scan() {
					var req struct {
						ID     int64          `json:"id"`
						Method string         `json:"method"`
						Params map[string]any `json:"params"`
					}
					if json.Unmarshal(sc.Bytes(), &req) != nil {
						continue
					}
					result := map[string]any{"status": "ok"}
					if req.Method == "auth.login" {
						result = map[string]any{"jwt": "jwt-test"}
					} else {
						f.mu.Lock()
						f.calls = append(f.calls, req.Method)
						f.mu.Unlock()
						if req.Method == f.failMethod {
							_ = json.NewEncoder(c).Encode(map[string]any{"id": req.ID, "error": map[string]any{"code": -32000, "message": req.Method + " failed"}})
							continue
						}
						switch req.Method {
						case "teams.status":
							result = map[string]any{"status": "ok", "lifecycle": "ACTIVE",
								"members": []any{map[string]any{"name": "worker-1", "budget_tokens": 1000}},
								"tasks": map[string]any{
									"task-1": map[string]any{"title": "Build", "status": "running", "assignee": "worker-1"},
									"task-2": map[string]any{"title": "Review", "status": "done", "assignee": "worker-1"},
								}}
						case "teams.spend":
							result = map[string]any{"status": "ok", "spend": map[string]any{"worker-1": 321}}
						case "teams.runs_list":
							result = map[string]any{"status": "ok", "runs": []any{
								map[string]any{"attempt": 1, "member": "worker-1", "events": 2, "status": "failed"},
								map[string]any{"attempt": 2, "member": "worker-1", "events": 4, "status": "success"},
							}}
						case "teams.run_usage":
							if req.Params["task_id"] == "task-2" {
								result = map[string]any{"status": "error", "reason_code": "usage_unavailable", "message": "usage unavailable"}
							} else {
								result = map[string]any{"status": "ok", "usage": []any{map[string]any{"attempt": 2, "usage": map[string]any{"prompt_tokens": 100, "completion_tokens": 20}}}}
							}
						case "teams.run_messages":
							result = map[string]any{"status": "ok", "messages": []any{
								map[string]any{"seq": 1, "ts": 1700000000, "type": "run_started", "payload": map[string]any{"member": "worker-1", "detail": "started"}},
								map[string]any{"seq": 2, "ts": 1700000002, "type": "run_finished", "payload": map[string]any{"member": "worker-1", "status": "success"}},
							}}
						case "task.list", "team.roster_list", "team.health", "team.get_limits":
							result = map[string]any{"status": "ok"}
						}
					}
					_ = json.NewEncoder(c).Encode(map[string]any{"id": req.ID, "result": result})
				}
			}(conn)
		}
	}()
	return f
}

func newTeamOperationsServer(t *testing.T, socket string) (*Server, *http.Cookie) {
	t.Helper()
	s, cookie := newTestServerWithSocket(t, socket)
	st, err := store.Open(t.TempDir() + "/test.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	s.store = st
	return s, cookie
}

func TestTeamOperationsKeepsIndependentSourcesAndLatestAttempt(t *testing.T) {
	f := newTeamOperationsFixture(t)
	s, cookie := newTeamOperationsServer(t, f.socket)
	if err := s.store.SetTeamDisplayName("alpha", "worker-1", "Builder Alias"); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/team/operations?team=alpha", nil)
	req.AddCookie(cookie)
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	var out struct {
		Spend        map[string]float64 `json:"spend"`
		DisplayNames map[string]string  `json:"display_names"`
		Attempts     []struct {
			TaskID          string `json:"task_id"`
			LatestAttempt   int    `json:"latest_attempt"`
			RunStatus       string `json:"run_status"`
			UsageAvailable  bool   `json:"usage_available"`
			TokensIn        *int64 `json:"tokens_in"`
			ActivityProblem string `json:"error"`
		} `json:"attempts"`
		Activity []struct {
			Timestamp *string `json:"timestamp"`
			Type      string  `json:"type"`
		} `json:"activity"`
		Warnings []string `json:"warnings"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Spend["worker-1"] != 321 || out.DisplayNames["worker-1"] != "Builder Alias" {
		t.Fatalf("sources missing: %s", w.Body.String())
	}
	if len(out.Attempts) != 2 {
		t.Fatalf("attempts=%s", w.Body.String())
	}
	byTask := map[string]int{}
	for _, a := range out.Attempts {
		byTask[a.TaskID] = a.LatestAttempt
		if a.TaskID == "task-1" && (a.LatestAttempt != 2 || a.RunStatus != "success" || !a.UsageAvailable || a.TokensIn == nil || *a.TokensIn != 100) {
			t.Fatalf("latest attempt wrong: %+v", a)
		}
		if a.TaskID == "task-2" && a.UsageAvailable {
			t.Fatalf("missing usage became available: %+v", a)
		}
	}
	if byTask["task-1"] != 2 || len(out.Activity) != 4 || out.Activity[0].Timestamp == nil || out.Activity[0].Type != "run_finished" {
		t.Fatalf("activity wrong: %s", w.Body.String())
	}
	if len(out.Warnings) == 0 {
		t.Fatal("usage error not visible")
	}
}

func TestTeamOperationsPartialFailureAndNoTaskFanout(t *testing.T) {
	// An empty live board must not issue task-scoped reads.
	empty := newFakeStudioRecord(t, map[string]any{"status": "ok", "tasks": []any{}, "members": []any{}})
	emptyServer, emptyCookie := newTeamOperationsServer(t, empty.socket)
	req := httptest.NewRequest(http.MethodGet, "/api/team/operations?team=alpha", nil)
	req.AddCookie(emptyCookie)
	w := httptest.NewRecorder()
	emptyServer.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("empty status=%d body=%s", w.Code, w.Body.String())
	}
	if method, _ := empty.last(t); method == "teams.runs_list" || method == "teams.run_usage" || method == "teams.run_messages" {
		t.Fatalf("empty board fanned out: %s", method)
	}
}

func TestTeamOperationsSpendFailureKeepsTasksAndWarnings(t *testing.T) {
	f := newTeamOperationsFixture(t)
	f.failMethod = "teams.spend"
	s, cookie := newTeamOperationsServer(t, f.socket)
	req := httptest.NewRequest(http.MethodGet, "/api/team/operations?team=alpha", nil)
	req.AddCookie(cookie)
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, req)
	var out struct {
		Spend    map[string]float64 `json:"spend"`
		Attempts []any              `json:"attempts"`
		Warnings []string           `json:"warnings"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Spend != nil || len(out.Attempts) != 2 || len(out.Warnings) == 0 {
		t.Fatalf("spend failure response=%s", w.Body.String())
	}
}

func TestTeamOperationsMessageFailureKeepsOtherTasks(t *testing.T) {
	f := newTeamOperationsFixture(t)
	f.failMethod = "teams.run_messages"
	s, cookie := newTeamOperationsServer(t, f.socket)
	req := httptest.NewRequest(http.MethodGet, "/api/team/operations?team=alpha", nil)
	req.AddCookie(cookie)
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, req)
	var out struct {
		Activity []any    `json:"activity"`
		Warnings []string `json:"warnings"`
		Attempts []struct {
			TaskID string `json:"task_id"`
			Error  string `json:"error"`
		} `json:"attempts"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Attempts) != 2 || len(out.Warnings) == 0 || len(out.Activity) != 0 {
		t.Fatalf("message failure response=%s", w.Body.String())
	}
	for _, attempt := range out.Attempts {
		if attempt.Error == "" {
			t.Fatalf("message failure not preserved on task: %+v", attempt)
		}
	}
}

func TestTeamOperationsMissingTimestampIsNull(t *testing.T) {
	got := teamEventTime(0)
	if got != nil {
		t.Fatalf("zero timestamp became epoch: %v", *got)
	}
}

func TestTeamOperationsMalformedTokenValueIsUnknown(t *testing.T) {
	for _, value := range []any{"not-a-number", true, nil} {
		got := teamOptionalInt(map[string]any{"tokens_in": value}, "tokens_in")
		if got != nil {
			t.Fatalf("malformed token value %#v became %d", value, *got)
		}
	}
	zero := teamOptionalInt(map[string]any{"tokens_in": float64(0)}, "tokens_in")
	if zero == nil || *zero != 0 {
		t.Fatalf("recorded zero must remain known: %v", zero)
	}
}
