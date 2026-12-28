package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTeamBusinessFiltersRoundTrip(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	resp := postBusinessJSON(t, s, cookie, "/api/team/business/filters", `{"team":"freelancer-business","min_budget_max":300}`)
	if resp.Code != http.StatusOK {
		t.Fatalf("save filters status=%d body=%s", resp.Code, resp.Body.String())
	}
	req := httptest.NewRequest(http.MethodGet, "/api/team/business/filters?team=freelancer-business", nil)
	req.AddCookie(cookie)
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("get filters status=%d body=%s", w.Code, w.Body.String())
	}
	var out struct {
		Team         string   `json:"team"`
		MinBudgetMax *float64 `json:"min_budget_max"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Team != "freelancer-business" || out.MinBudgetMax == nil || *out.MinBudgetMax != 300 {
		t.Fatalf("filters round trip mismatch: %+v", out)
	}
}

func TestTeamBusinessFiltersValidation(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	for _, body := range []string{
		`{"team":"freelancer-business","min_budget_max":-1}`,
		`{"team":"freelancer-business","min_budget_max":"300"}`,
		`{"team":"other-team","min_budget_max":300}`,
	} {
		resp := postBusinessJSON(t, s, cookie, "/api/team/business/filters", body)
		if resp.Code != http.StatusBadRequest {
			t.Fatalf("invalid filters status=%d body=%s", resp.Code, resp.Body.String())
		}
	}
}

func TestTeamBusinessMinBudgetFilterHidesLowBudgetLeads(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	var lines strings.Builder
	lines.WriteString("{\"canonical_id\":\"freelancer:9001\",\"project_id\":9001,\"title\":\"Big\",\"currency\":\"USD\",\"budget\":{\"minimum\":400,\"maximum\":500},\"sources\":{\"api\":[{\"raw_file\":\"a.json\"}],\"email\":[]}}\n")
	lines.WriteString("{\"canonical_id\":\"freelancer:9002\",\"project_id\":9002,\"title\":\"Small\",\"currency\":\"USD\",\"budget\":{\"minimum\":100,\"maximum\":200},\"sources\":{\"api\":[{\"raw_file\":\"b.json\"}],\"email\":[]}}\n")
	lines.WriteString("{\"canonical_id\":\"freelancer:9003\",\"project_id\":9003,\"title\":\"Euro\",\"currency\":\"EUR\",\"budget\":{\"minimum\":100,\"maximum\":200},\"sources\":{\"api\":[{\"raw_file\":\"c.json\"}],\"email\":[]}}\n")
	lines.WriteString("{\"canonical_id\":\"freelancer:9004\",\"project_id\":9004,\"title\":\"NoBudget\",\"sources\":{\"api\":[{\"raw_file\":\"d.json\"}],\"email\":[]}}\n")
	writeBusinessEvidence(t, s, lines.String())

	code, out, body := getBusiness(t, s, cookie, "/api/team/business?team=freelancer-business&limit=500")
	if code != http.StatusOK || out.Total != 4 {
		t.Fatalf("unfiltered read status=%d body=%s", code, body)
	}

	resp := postBusinessJSON(t, s, cookie, "/api/team/business/filters", `{"team":"freelancer-business","min_budget_max":300}`)
	if resp.Code != http.StatusOK {
		t.Fatalf("save filters status=%d body=%s", resp.Code, resp.Body.String())
	}

	code, out, body = getBusiness(t, s, cookie, "/api/team/business?team=freelancer-business&limit=500")
	if code != http.StatusOK {
		t.Fatalf("filtered read status=%d body=%s", code, body)
	}
	seen := map[string]bool{}
	for _, lead := range out.Leads {
		seen[lead.CanonicalID] = true
	}
	if seen["freelancer:9002"] {
		t.Fatalf("low budget USD lead not filtered: %s", body)
	}
	if !seen["freelancer:9001"] || !seen["freelancer:9003"] || !seen["freelancer:9004"] {
		t.Fatalf("expected leads missing after filter: %s", body)
	}
	if out.Total != 3 || out.Returned != 3 {
		t.Fatalf("counts not rebuilt after filter: total=%d returned=%d", out.Total, out.Returned)
	}
	for _, card := range out.Cards {
		if card.Role == "scout" && card.Count != 3 {
			t.Fatalf("scout card count not filtered: %+v", card)
		}
	}
	// 2026-12-28 incident: the filtered view silently hid 49 of 100 leads and
	// the operator read the remaining count as the full pipeline. The response
	// must state how many leads the operator filter hid.
	if out.HiddenByFilter != 1 {
		t.Fatalf("hidden_by_filter = %d, want 1 (body=%s)", out.HiddenByFilter, body)
	}
	if out.Total != 3 {
		t.Fatalf("total must stay the filtered count, got %d", out.Total)
	}
}

func TestTeamBusinessFiltersClear(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	resp := postBusinessJSON(t, s, cookie, "/api/team/business/filters", `{"team":"freelancer-business","min_budget_max":300}`)
	if resp.Code != http.StatusOK {
		t.Fatal("save failed")
	}
	req := httptest.NewRequest(http.MethodGet, "/api/team/business/filters?team=freelancer-business", nil)
	req.AddCookie(cookie)
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, req)
	var out struct {
		MinBudgetMax *float64 `json:"min_budget_max"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.MinBudgetMax == nil {
		t.Fatal("filter not persisted before clear")
	}
	resp = postBusinessJSON(t, s, cookie, "/api/team/business/filters", `{"team":"freelancer-business","min_budget_max":null}`)
	if resp.Code != http.StatusOK {
		t.Fatalf("clear filters status=%d body=%s", resp.Code, resp.Body.String())
	}
	req = httptest.NewRequest(http.MethodGet, "/api/team/business/filters?team=freelancer-business", nil)
	req.AddCookie(cookie)
	w = httptest.NewRecorder()
	s.Handler().ServeHTTP(w, req)
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.MinBudgetMax != nil {
		t.Fatalf("filter not cleared: %+v", out)
	}
}
