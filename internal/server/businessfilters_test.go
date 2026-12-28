package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

// fake factory-ai daemon that serves filter.get/filter.set (and records the
// set calls) — the console filter endpoints are thin proxies to it.
func newFilterDaemon(t *testing.T) (*httptest.Server, *any, *int) {
	t.Helper()
	stored := any(nil)
	sets := 0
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
		var env struct {
			Method string `json:"method"`
		}
		_ = json.NewDecoder(r.Body).Decode(&env)
		if env.Method == "lead.export" {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0", "id": 1,
				"result": map[string]any{"rows": rows, "hidden_count": 0},
			})
			return
		}
		old.ServeHTTP(w, r)
	})
	return base
}

func TestTeamBusinessFiltersProxyFactoryAI(t *testing.T) {
	srv, stored, sets := newFilterDaemon(t)
	t.Cleanup(srv.Close)
	s, cookie := newTeamOperationsServer(t, "")
	s.factoryAI = testFactoryAIClient(srv.URL)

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

// The workbench read no longer filters locally: the factory-ai export comes
// back already narrowed, with hidden_count stating what the operator filter
// hid (2026-12-28 incident: the filtered view read as the full pipeline).
func TestTeamBusinessHiddenCountFromFactoryAIExport(t *testing.T) {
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
					"sources":  map[string]any{"platform": []map[string]any{{"source": "factory-ai", "lead_id": fmt.Sprintf("lead-%d", id)}}},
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
	s.factoryAI = testFactoryAIClient(srv.URL)

	code, out, body := getBusiness(t, s, cookie, "/api/team/business?team=freelancer-business&limit=500")
	if code != http.StatusOK {
		t.Fatalf("read status=%d body=%s", code, body)
	}
	if out.Total != 2 || out.HiddenByFilter != 1 {
		t.Fatalf("total=%d hidden=%d body=%s", out.Total, out.HiddenByFilter, body)
	}
}
