package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

// fake domain-factory daemon that serves filter.get/filter.set (and records the
// set calls) — the console filter endpoints are thin proxies to it.
func newFilterDaemon(t *testing.T) (*httptest.Server, *any, *int) {
	t.Helper()
	stored := any(nil)
	sets := 0
	stages := map[string]stageGetResult{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var env struct {
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		_ = json.NewDecoder(r.Body).Decode(&env)
		w.Header().Set("Content-Type", "application/json")
		var result any
		switch env.Method {
		case "filter.set":
			var params struct {
				MinBudgetMax *float64 `json:"min_budget_max"`
			}
			_ = json.Unmarshal(env.Params, &params)
			if params.MinBudgetMax == nil {
				stored = nil
			} else {
				stored = *params.MinBudgetMax
			}
			sets++
			result = map[string]any{"min_budget_max": stored}
		case "filter.get":
			result = map[string]any{"min_budget_max": stored}
		case "stage.put":
			var params stageGetResult
			_ = json.Unmarshal(env.Params, &params)
			prev := stages[params.CanonicalID]
			if params.AnalysisJSON == "" {
				params.AnalysisJSON = prev.AnalysisJSON
			}
			if params.QuoteJSON == "" {
				params.QuoteJSON = prev.QuoteJSON
			}
			if params.RejectJSON == "" {
				params.RejectJSON = prev.RejectJSON
			}
			stages[params.CanonicalID] = params
			result = map[string]any{"canonical_id": params.CanonicalID, "stage": params.Stage}
		case "stage.get":
			var params struct {
				CanonicalID string `json:"canonical_id"`
			}
			_ = json.Unmarshal(env.Params, &params)
			state, ok := stages[params.CanonicalID]
			if !ok {
				_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": 1, "error": map[string]any{"code": -32000, "message": "lead stage state not found: " + params.CanonicalID}})
				return
			}
			result = state
		default:
			result = map[string]any{}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": 1, "result": result})
	}))
	return srv, &stored, &sets
}

// newFilterDaemonWithExport is a filter daemon that also answers
// lead.export with the given records (rows the daemon store already holds).
func newFilterDaemonWithExport(t *testing.T, rows []map[string]any) *httptest.Server {
	t.Helper()
	base, _, _ := newFilterDaemon(t)
	old := base.Config.Handler
	base.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var env struct {
			Method string `json:"method"`
		}
		_ = json.Unmarshal(body, &env)
		if env.Method == "lead.export" {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0", "id": 1,
				"result": map[string]any{"rows": rows, "hidden_count": 0},
			})
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		old.ServeHTTP(w, r)
	})
	return base
}

func TestTeamBusinessFiltersProxyDomainFactory(t *testing.T) {
	srv, stored, sets := newFilterDaemon(t)
	t.Cleanup(srv.Close)
	s, cookie := newTeamOperationsServer(t, "")
	s.domainFactory = testDomainFactoryClient(srv.URL)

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
	if *sets != 1 {
		t.Fatalf("filter.set calls = %d, want 1", *sets)
	}
	if f, ok := (*stored).(float64); !ok || f != 300 {
		t.Fatalf("daemon stored filter = %v, want 300", stored)
	}

	// Clear is forwarded too: the daemon reports null afterwards.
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

// The workbench read no longer filters locally: the domain-factory export comes
// back already narrowed, with hidden_count stating what the operator filter
// hid (2026-12-28 incident: the filtered view read as the full pipeline).
func TestTeamBusinessHiddenCountFromDomainFactoryExport(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var env struct {
			Method string `json:"method"`
		}
		_ = json.NewDecoder(r.Body).Decode(&env)
		w.Header().Set("Content-Type", "application/json")
		var result any
		switch env.Method {
		case "lead.export":
			record := func(id int64, max float64) map[string]any {
				return map[string]any{
					"canonical_id": fmt.Sprintf("freelancer:%d", id), "project_id": id,
					"title": fmt.Sprintf("Lead %d", id), "collected_at": "2026-12-28T03:00:00Z",
					"budget":   map[string]any{"minimum": max / 2, "maximum": max},
					"currency": map[string]any{"code": "USD"},
					"sources":  map[string]any{"platform": []map[string]any{{"source": "domain-factory", "lead_id": fmt.Sprintf("lead-%d", id)}}},
				}
			}
			result = map[string]any{
				"rows": []map[string]any{
					{"id": "lead-1", "source": "platform", "external_ref": "freelancer:9001", "title": "Lead 9001", "canonical_id": "freelancer:9001", "record": record(9001, 500)},
					{"id": "lead-3", "source": "platform", "external_ref": "freelancer:9003", "title": "Lead 9003", "canonical_id": "freelancer:9003", "record": record(9003, 200)},
				},
				"hidden_count": 1,
			}
		default:
			result = map[string]any{}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": 1, "result": result})
	}))
	t.Cleanup(srv.Close)
	s, cookie := newTeamOperationsServer(t, "")
	s.domainFactory = testDomainFactoryClient(srv.URL)

	code, out, body := getBusiness(t, s, cookie, "/api/team/business?team=freelancer-business&limit=500")
	if code != http.StatusOK {
		t.Fatalf("read status=%d body=%s", code, body)
	}
	if out.Total != 2 || out.HiddenByFilter != 1 {
		t.Fatalf("total=%d hidden=%d body=%s", out.Total, out.HiddenByFilter, body)
	}
}

func TestTeamBusinessStageStateFromDomainFactoryExport(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var env struct {
			Method string `json:"method"`
		}
		_ = json.NewDecoder(r.Body).Decode(&env)
		w.Header().Set("Content-Type", "application/json")
		var result any
		switch env.Method {
		case "lead.export":
			result = map[string]any{
				"rows": []map[string]any{
					{
						"id": "lead-1", "source": "platform", "external_ref": "freelancer:9101",
						"canonical_id": "freelancer:9101",
						"record": map[string]any{
							"canonical_id": "freelancer:9101", "project_id": 9101,
							"title": "Quoted lead", "collected_at": "2026-12-29T03:00:00Z",
							"sources": map[string]any{"platform": []map[string]any{{"source": "domain-factory", "lead_id": "lead-1"}}},
						},
						"stage":         "quote_drafted",
						"analysis_json": `{"fit_tier":"strong","summary":"fits"}`,
						"quote_json":    `{"amount":140,"currency":"USD","status":"draft"}`,
					},
					{
						"id": "lead-2", "source": "platform", "external_ref": "freelancer:9102",
						"canonical_id": "freelancer:9102",
						"record": map[string]any{
							"canonical_id": "freelancer:9102", "project_id": 9102,
							"title": "Rejected lead", "collected_at": "2026-12-29T04:00:00Z",
							"sources": map[string]any{"platform": []map[string]any{{"source": "domain-factory", "lead_id": "lead-2"}}},
						},
						"stage":       "rejected",
						"reject_json": `{"reason":"low budget","last_stage":"analyzed"}`,
					},
				},
				"hidden_count": 0,
			}
		default:
			result = map[string]any{}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": 1, "result": result})
	}))
	t.Cleanup(srv.Close)
	s, cookie := newTeamOperationsServer(t, "")
	s.domainFactory = testDomainFactoryClient(srv.URL)

	code, out, body := getBusiness(t, s, cookie, "/api/team/business?team=freelancer-business&limit=500")
	if code != http.StatusOK {
		t.Fatalf("read status=%d body=%s", code, body)
	}
	byID := map[string]*businessTestLead{}
	for i := range out.Leads {
		byID[out.Leads[i].CanonicalID] = &out.Leads[i]
	}
	quoted, ok := byID["freelancer:9101"]
	if !ok {
		t.Fatalf("quoted lead missing: %s", body)
	}
	if quoted.Stage != "quote_drafted" {
		t.Errorf("quoted stage = %q, want quote_drafted", quoted.Stage)
	}
	if quoted.Analysis == nil || quoted.Analysis.FitTier == nil || *quoted.Analysis.FitTier != "strong" {
		t.Errorf("quoted analysis = %+v", quoted.Analysis)
	}
	if quoted.Quote == nil || quoted.Quote.Amount == nil || *quoted.Quote.Amount != 140 {
		t.Errorf("quoted quote = %+v", quoted.Quote)
	}
	rejected, ok := byID["freelancer:9102"]
	if !ok {
		t.Fatalf("rejected lead missing: %s", body)
	}
	if rejected.Stage != "rejected" {
		t.Errorf("rejected stage = %q", rejected.Stage)
	}
	if rejected.Rejected == nil || rejected.Rejected.Reason == nil || *rejected.Rejected.Reason != "low budget" {
		t.Errorf("rejected tombstone = %+v", rejected.Rejected)
	}
}
