package server

// Disband is destructive and the CLAUDE.md contract promises a confirmation
// boundary: a disband op without confirm must return 409 with member and
// open-task counts and never reach the daemon; confirm:true proceeds.

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTeamDisbandWithoutConfirmReturnsCounts(t *testing.T) {
	var disbandCalls int
	sock := fakeStudioFunc(t, func(method string, params map[string]any) (map[string]any, error) {
		switch method {
		case "teams.status":
			// Live daemon wire shape (0.19.x): members is a top-level array,
			// tasks is an id->task map, team is a plain string.
			return map[string]any{
				"team": "team-x",
				"members": []any{
					map[string]any{"name": "alice"},
					map[string]any{"name": "bob"},
				},
				"tasks": map[string]any{
					"t1": map[string]any{"status": "todo"},
					"t2": map[string]any{"status": "in_progress"},
					"t3": map[string]any{"status": "done"},
				},
			}, nil
		case "teams.disband":
			disbandCalls++
			return map[string]any{"lifecycle": "DISBANDED", "status": "ok"}, nil
		}
		return nil, errors.New("unexpected method " + method)
	})
	s, _ := newTeamTestServer(t, sock)

	req := httptest.NewRequest("POST", "/api/team/op",
		strings.NewReader(`{"op":"disband","team":"team-x"}`))
	rec := httptest.NewRecorder()
	s.handleTeamOp(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("code = %d body=%s, want 409 confirm gate", rec.Code, rec.Body.String())
	}
	var out map[string]any
	_ = json.NewDecoder(rec.Body).Decode(&out)
	if out["reason_code"] != "confirm_required" {
		t.Fatalf("reason_code = %v", out["reason_code"])
	}
	if out["members"] != float64(2) || out["open_tasks"] != float64(2) {
		t.Fatalf("counts = %v, want members=2 open_tasks=2", out)
	}
	if disbandCalls != 0 {
		t.Fatalf("teams.disband called %d times without confirm", disbandCalls)
	}

	// confirm:true goes through and disbands.
	req = httptest.NewRequest("POST", "/api/team/op",
		strings.NewReader(`{"op":"disband","team":"team-x","confirm":true}`))
	rec = httptest.NewRecorder()
	s.handleTeamOp(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("confirm code = %d body=%s", rec.Code, rec.Body.String())
	}
	if disbandCalls != 1 {
		t.Fatalf("teams.disband calls = %d after confirm, want 1", disbandCalls)
	}
}
