package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dahai80/fusion-console/internal/store"
)

func TestTeamDisplayNameWriteReadAndClear(t *testing.T) {
	rec := newFakeStudioRecord(t, map[string]any{
		"status":  "ok",
		"members": []any{map[string]any{"name": "worker-1", "role": "builder"}},
	})
	s, cookie := newTestServerWithSocket(t, rec.socket)
	st, err := store.Open(t.TempDir() + "/test.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	s.store = st
	body := `{"team":"alpha","member_name":"worker-1","display_name":" 实现工程师 "}`
	req := httptest.NewRequest(http.MethodPut, "/api/team/display-names", strings.NewReader(body))
	req.AddCookie(cookie)
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("write status=%d body=%s", w.Code, w.Body.String())
	}
	var out struct {
		DisplayNames map[string]string `json:"display_names"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || out.DisplayNames["worker-1"] != "实现工程师" {
		t.Fatalf("write result=%s err=%v", w.Body.String(), err)
	}
	if method, _ := rec.last(t); method == "register_member" {
		t.Fatal("alias write mutated immutable membership")
	}

	req = httptest.NewRequest(http.MethodGet, "/api/team/display-names?team=alpha", nil)
	req.AddCookie(cookie)
	w = httptest.NewRecorder()
	s.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "实现工程师") {
		t.Fatalf("read status=%d body=%s", w.Code, w.Body.String())
	}

	req = httptest.NewRequest(http.MethodPut, "/api/team/display-names", strings.NewReader(`{"team":"alpha","member_name":"worker-1","display_name":" "}`))
	req.AddCookie(cookie)
	w = httptest.NewRecorder()
	s.Handler().ServeHTTP(w, req)
	out.DisplayNames = nil
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || len(out.DisplayNames) != 0 {
		t.Fatalf("clear result=%s err=%v", w.Body.String(), err)
	}
}

func TestTeamDisplayNameValidationAndIdentity(t *testing.T) {
	rec := newFakeStudioRecord(t, map[string]any{
		"status": "ok", "members": []any{map[string]any{"name": "worker-1"}},
	})
	s, cookie := newTestServerWithSocket(t, rec.socket)
	st, err := store.Open(t.TempDir() + "/test.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	s.store = st
	for _, body := range []string{
		`{"team":"alpha","member_name":"worker-1","display_name":"` + strings.Repeat("界", 65) + `"}`,
		`{"team":"alpha","member_name":"unknown","display_name":"Other"}`,
		`{"member_name":"worker-1","display_name":"Other"}`,
	} {
		req := httptest.NewRequest(http.MethodPut, "/api/team/display-names", strings.NewReader(body))
		req.AddCookie(cookie)
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, req)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("body=%s status=%d response=%s", body, w.Code, w.Body.String())
		}
	}
	aliases, err := s.store.TeamDisplayNames("alpha")
	if err != nil || len(aliases) != 0 {
		t.Fatalf("invalid write persisted: %#v %v", aliases, err)
	}
}

func TestTeamDisplayNamesRequiresAuthentication(t *testing.T) {
	rec := newFakeStudioRecord(t, map[string]any{})
	s, _ := newTestServerWithSocket(t, rec.socket)
	st, err := store.Open(t.TempDir() + "/test.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	s.store = st
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/team/display-names?team=alpha", nil))
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
}
