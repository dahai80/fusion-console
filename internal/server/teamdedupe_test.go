package server

// Board convergence for self-sustaining team loops (#947 mitigation,
// console-side): the lead's verdict loop re-creates plan steps as new tasks
// every round, so the operator needs a deterministic dedupe that keeps the
// canonical copy (lowest task id) and cancels the rest. The daemon's
// transition table has no todo->cancelled edge, so todo duplicates go
// blocked (blocked_by = canonical id) then cancelled.

import (
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTeamDedupeCancelsDuplicateTitles(t *testing.T) {
	var transitions []string
	sock := fakeStudioFunc(t, func(method string, params map[string]any) (map[string]any, error) {
		switch method {
		case "teams.status":
			// Live wire shape: tasks is an id->task map. t23 is canonical
			// (lowest id with that title); t45/t67 duplicate it. t80 is a
			// done duplicate — never touched. t90 is in_progress — skipped.
			return map[string]any{
				"members": []any{map[string]any{"name": "a"}},
				"tasks": map[string]any{
					"t23": map[string]any{"status": "todo", "title": "verify board"},
					"t45": map[string]any{"status": "todo", "title": "verify board"},
					"t67": map[string]any{"status": "blocked", "title": "verify board"},
					"t80": map[string]any{"status": "done", "title": "verify board"},
					"t90": map[string]any{"status": "in_progress", "title": "verify board"},
					"t31": map[string]any{"status": "todo", "title": "unique task"},
				},
			}, nil
		case "teams.transition":
			transitions = append(transitions,
				params["task_id"].(string)+"->"+params["to"].(string))
			return map[string]any{"status": "ok"}, nil
		}
		return nil, errors.New("unexpected method " + method)
	})
	s, _ := newTeamTestServer(t, sock)

	req := httptest.NewRequest("POST", "/api/team/op",
		strings.NewReader(`{"op":"dedupe","team":"team-x"}`))
	rec := httptest.NewRecorder()
	s.handleTeamOp(rec, req)
	if rec.Code != 200 {
		t.Fatalf("code = %d body=%s", rec.Code, rec.Body.String())
	}
	want := []string{"t45->blocked", "t45->cancelled", "t67->cancelled"}
	if len(transitions) != len(want) {
		t.Fatalf("transitions = %v, want %v", transitions, want)
	}
	for i, w := range want {
		if transitions[i] != w {
			t.Fatalf("transitions[%d] = %s, want %s", i, transitions[i], w)
		}
	}
}

func TestTeamDedupeNoDuplicatesIsNoop(t *testing.T) {
	var transitionCalls int
	sock := fakeStudioFunc(t, func(method string, params map[string]any) (map[string]any, error) {
		switch method {
		case "teams.status":
			return map[string]any{
				"members": []any{},
				"tasks": map[string]any{
					"t1": map[string]any{"status": "todo", "title": "a"},
					"t2": map[string]any{"status": "todo", "title": "b"},
				},
			}, nil
		case "teams.transition":
			transitionCalls++
			return map[string]any{"status": "ok"}, nil
		}
		return nil, errors.New("unexpected method " + method)
	})
	s, _ := newTeamTestServer(t, sock)

	req := httptest.NewRequest("POST", "/api/team/op",
		strings.NewReader(`{"op":"dedupe","team":"team-x"}`))
	rec := httptest.NewRecorder()
	s.handleTeamOp(rec, req)
	if rec.Code != 200 {
		t.Fatalf("code = %d body=%s", rec.Code, rec.Body.String())
	}
	if transitionCalls != 0 {
		t.Fatalf("unique board should not transition anything, got %d calls", transitionCalls)
	}
}
