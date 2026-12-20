package server

// The operator member ("console") is registered lazily by the chat flow, but
// the operator's typed-inbox reads and decisions ride /api/team/op — those
// must ensure the roster identity exists first, or the daemon rejects the
// whole op with member_unknown on teams where no chat turn ever ran.

import (
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTeamOpInboxEnsuresOperatorMember(t *testing.T) {
	var order []string
	sock := fakeStudioFunc(t, func(method string, params map[string]any) (map[string]any, error) {
		order = append(order, method)
		switch method {
		case "team.roster_register":
			return map[string]any{"status": "ok"}, nil
		case "teams.inbox_typed":
			return map[string]any{"cards": []any{
				map[string]any{"msg_id": "msg_1", "type": "plan_approval"},
			}}, nil
		case "teams.inbox_respond":
			return map[string]any{"status": "ok"}, nil
		}
		return nil, errors.New("unexpected method " + method)
	})
	s, _ := newTeamTestServer(t, sock)

	req := httptest.NewRequest("POST", "/api/team/op",
		strings.NewReader(`{"op":"inbox_typed","team":"team-x"}`))
	rec := httptest.NewRecorder()
	s.handleTeamOp(rec, req)
	if rec.Code != 200 {
		t.Fatalf("inbox_typed code = %d body=%s", rec.Code, rec.Body.String())
	}
	registered := false
	for i, m := range order {
		if m == "team.roster_register" {
			registered = true
			if i > 0 {
				t.Fatalf("roster_register ran after %v — operator must be ensured first", order[:i])
			}
		}
	}
	if !registered {
		t.Fatalf("teams.inbox_typed sent without ensuring operator member: %v", order)
	}

	order = nil
	req = httptest.NewRequest("POST", "/api/team/op",
		strings.NewReader(`{"op":"inbox_respond","team":"team-x","message_id":"msg_1","decision":"approve"}`))
	rec = httptest.NewRecorder()
	s.handleTeamOp(rec, req)
	if rec.Code != 200 {
		t.Fatalf("inbox_respond code = %d body=%s", rec.Code, rec.Body.String())
	}
	if len(order) == 0 || order[0] != "team.roster_register" {
		t.Fatalf("inbox_respond did not ensure operator member first: %v", order)
	}
}
