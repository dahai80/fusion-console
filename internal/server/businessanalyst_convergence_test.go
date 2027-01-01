package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"

	"strings"
	"sync"
	"testing"
)

// analystDaemonState is a stateful fake of the domain-factory control plane
// for analyst-convergence tests: lead.analyze marks the lead analyzed, the
// daemon owns the quote_drafted transition, and stage.put/stage.get round
// trip the stage map. Every method name is recorded for wire assertions.
type analystDaemonState struct {
	mu       sync.Mutex
	methods  []string
	analyzed map[string]bool
	stages   map[string]string
	rejects  map[string]string
}

func (st *analystDaemonState) handler(t *testing.T, exportRows []map[string]any) http.HandlerFunc {
	t.Helper()
	return func(w http.ResponseWriter, r *http.Request) {
		var env struct {
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		_ = json.NewDecoder(r.Body).Decode(&env)
		st.mu.Lock()
		st.methods = append(st.methods, env.Method)
		st.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		var result any
		switch env.Method {
		case "lead.analyze":
			var p struct {
				CanonicalID string `json:"canonical_id"`
			}
			_ = json.Unmarshal(env.Params, &p)
			st.mu.Lock()
			st.analyzed[p.CanonicalID] = true
			st.mu.Unlock()
			result = map[string]any{
				"canonical_id": p.CanonicalID, "stage": "quote_drafted",
				"source": "rules", "fit_score": 8, "fit_tier": "strong",
				"recommendation": "bid",
			}
		case "stage.put":
			var p struct {
				CanonicalID string          `json:"canonical_id"`
				Stage       string          `json:"stage"`
				Reject      json.RawMessage `json:"reject"`
			}
			_ = json.Unmarshal(env.Params, &p)
			st.mu.Lock()
			st.stages[p.CanonicalID] = p.Stage
			if len(p.Reject) > 0 {
				st.rejects[p.CanonicalID] = string(p.Reject)
			}
			st.mu.Unlock()
			result = map[string]any{"canonical_id": p.CanonicalID, "stage": p.Stage}
		case "stage.get":
			var p struct {
				CanonicalID string `json:"canonical_id"`
			}
			_ = json.Unmarshal(env.Params, &p)
			st.mu.Lock()
			stage := st.stages[p.CanonicalID]
			analyzed := st.analyzed[p.CanonicalID]
			st.mu.Unlock()
			if stage == "" && analyzed {
				stage = "quote_drafted"
			}
			result = map[string]any{"canonical_id": p.CanonicalID, "stage": stage}
		case "lead.export":
			result = map[string]any{"rows": exportRows, "hidden_count": 0}
		default:
			result = map[string]any{}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": 1, "result": result})
	}
}

func (st *analystDaemonState) methodCount(method string) int {
	st.mu.Lock()
	defer st.mu.Unlock()
	n := 0
	for _, m := range st.methods {
		if m == method {
			n++
		}
	}
	return n
}

func scoutedExportRow(id int64) map[string]any {
	cid := fmt.Sprintf("freelancer:%d", id)
	return map[string]any{
		"id": fmt.Sprintf("lead-%d", id), "source": "platform",
		"external_ref": cid, "title": fmt.Sprintf("Lead %d", id),
		"canonical_id": cid,
		"record": map[string]any{
			"canonical_id": cid, "project_id": id,
			"title": fmt.Sprintf("Lead %d", id), "collected_at": "2026-12-28T03:00:00Z",
			"budget":   map[string]any{"minimum": 250, "maximum": 900},
			"currency": map[string]any{"code": "USD"},
			"sources":  map[string]any{"platform": []map[string]any{{"source": "domain-factory", "lead_id": fmt.Sprintf("lead-%d", id)}}},
		},
	}
}

func scoutedEvidenceLine(id int64) string {
	return fmt.Sprintf(`{"canonical_id":"freelancer:%d","project_id":%d,"title":"Lead %d","budget":{"minimum":250,"maximum":900},"currency":"USD","sources":{"api":[{"raw_file":"api.json"}],"email":[]}}`+"\n", id, id, id)
}

// TestAnalystAdvanceDaemonConvergenceRoutesThroughLeadAnalyze: with daemon
// integration enabled, the manual Run Analyst entry calls lead.analyze and
// never spawns the legacy Python analyst, never drafts the quote console-side,
// and never stage.puts quote_drafted behind the daemon.
func TestAnalystAdvanceDaemonConvergenceRoutesThroughLeadAnalyze(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	s.lookupGatewayKey = func(string) (string, error) { return "", nil }
	writeBusinessEvidence(t, s, scoutedEvidenceLine(9001))
	st := &analystDaemonState{analyzed: map[string]bool{}, stages: map[string]string{}, rejects: map[string]string{}}
	daemon := httptest.NewServer(st.handler(t, nil))
	t.Cleanup(daemon.Close)
	s.domainFactory = testDomainFactoryClient(daemon.URL)

	payload := `{"team":"freelancer-business","stage":"analyst","lead_ids":["freelancer:9001"]}`
	req := httptest.NewRequest(http.MethodPost, "/api/team/business/advance", strings.NewReader(payload))
	req.AddCookie(cookie)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("analyst advance status=%d body=%s", w.Code, w.Body.String())
	}
	var resp businessAdvanceResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.Results) != 1 || resp.Results[0].CanonicalID != "freelancer:9001" || resp.Results[0].Status != "analyzed" {
		t.Fatalf("advance result wrong: %+v", resp)
	}
	if resp.Results[0].Detail != "strong" {
		t.Fatalf("fit tier not surfaced as detail: %+v", resp.Results[0])
	}
	if st.methodCount("lead.analyze") != 1 {
		t.Fatalf("lead.analyze calls = %d, want 1 (methods: %v)", st.methodCount("lead.analyze"), st.methods)
	}
	if n := st.methodCount("stage.put"); n != 0 {
		t.Fatalf("console must not stage.put quote_drafted behind the daemon, got %d stage.put calls", n)
	}
	// Legacy artifacts must stay untouched: no Python analyst run, no
	// console-side quote draft.
	analysisPath, quotePath := businessLiveArtifactPaths(s.cfg.Server.DataDir, "freelancer:9001")
	if _, err := os.Stat(analysisPath); !os.IsNotExist(err) {
		t.Fatalf("legacy analysis artifact written in daemon mode: %v", err)
	}
	if _, err := os.Stat(quotePath); !os.IsNotExist(err) {
		t.Fatalf("legacy quote artifact written in daemon mode: %v", err)
	}
}

// TestAnalystAdvanceDaemonSkipStaysVisible: a skip recommendation must
// retire the lead (daemon stage.put rejected) and surface the verdict.
func TestAnalystAdvanceDaemonSkipStaysVisible(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	s.lookupGatewayKey = func(string) (string, error) { return "", nil }
	writeBusinessEvidence(t, s, scoutedEvidenceLine(9002))
	handler := func(w http.ResponseWriter, r *http.Request) {
		var env struct {
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		_ = json.NewDecoder(r.Body).Decode(&env)
		w.Header().Set("Content-Type", "application/json")
		var result any
		switch env.Method {
		case "lead.analyze":
			var p struct {
				CanonicalID string `json:"canonical_id"`
			}
			_ = json.Unmarshal(env.Params, &p)
			result = map[string]any{
				"canonical_id": p.CanonicalID, "stage": "quote_drafted",
				"source": "rules", "fit_score": 2, "fit_tier": "weak",
				"recommendation": "skip",
			}
		case "stage.put":
			result = map[string]any{}
		case "stage.get":
			result = map[string]any{"canonical_id": "freelancer:9002", "stage": "rejected"}
		default:
			result = map[string]any{}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": 1, "result": result})
	}
	daemon := httptest.NewServer(http.HandlerFunc(handler))
	t.Cleanup(daemon.Close)
	s.domainFactory = testDomainFactoryClient(daemon.URL)

	payload := `{"team":"freelancer-business","stage":"analyst","lead_ids":["freelancer:9002"]}`
	req := httptest.NewRequest(http.MethodPost, "/api/team/business/advance", strings.NewReader(payload))
	req.AddCookie(cookie)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("analyst advance status=%d body=%s", w.Code, w.Body.String())
	}
	var resp businessAdvanceResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.Errors) != 1 || resp.Errors[0].CanonicalID != "freelancer:9002" || resp.Errors[0].Status != "rejected" {
		t.Fatalf("skip verdict not visible: %+v", resp)
	}
	if !strings.Contains(resp.Errors[0].Detail, "skip") {
		t.Fatalf("skip reason missing: %+v", resp.Errors[0])
	}
	if stage, stageErr := s.businessLeadStageFor("freelancer:9002"); stageErr != nil || stage != "rejected" {
		t.Fatalf("skipped lead stage = %q err=%v, want rejected", stage, stageErr)
	}
}

// TestAnalystAdvanceDaemonErrorStaysVisible: a daemon RPC error surfaces
// verbatim as a per-lead error, not an offline envelope.
func TestAnalystAdvanceDaemonErrorStaysVisible(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	s.lookupGatewayKey = func(string) (string, error) { return "", nil }
	writeBusinessEvidence(t, s, scoutedEvidenceLine(9003))
	daemon := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var env struct {
			Method string `json:"method"`
		}
		_ = json.NewDecoder(r.Body).Decode(&env)
		w.Header().Set("Content-Type", "application/json")
		if env.Method == "lead.analyze" {
			_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": 1,
				"error": map[string]any{"code": -32000, "message": "lead.analyze: lead not found: freelancer:9003"}})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": 1, "result": map[string]any{}})
	}))
	t.Cleanup(daemon.Close)
	s.domainFactory = testDomainFactoryClient(daemon.URL)

	payload := `{"team":"freelancer-business","stage":"analyst","lead_ids":["freelancer:9003"]}`
	req := httptest.NewRequest(http.MethodPost, "/api/team/business/advance", strings.NewReader(payload))
	req.AddCookie(cookie)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("batch advance must not hard-fail on one lead, status=%d body=%s", w.Code, w.Body.String())
	}
	var resp businessAdvanceResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.Errors) != 1 || !strings.Contains(resp.Errors[0].Detail, "lead not found") {
		t.Fatalf("daemon error not visible: %+v", resp)
	}
}

// TestQueueRefreshAnalystDaemonRoutesThroughLeadAnalyze: in daemon mode the
// queue's auto-draft leg calls lead.analyze per scouted lead and never
// spawns the Python analyst.
func TestQueueRefreshAnalystDaemonRoutesThroughLeadAnalyze(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	s.lookupGatewayKey = func(string) (string, error) { return "", nil }
	writeBusinessEvidence(t, s, scoutedEvidenceLine(9101))
	st := &analystDaemonState{analyzed: map[string]bool{}, stages: map[string]string{}, rejects: map[string]string{}}
	daemon := httptest.NewServer(st.handler(t, []map[string]any{scoutedExportRow(9101)}))
	t.Cleanup(daemon.Close)
	s.domainFactory = testDomainFactoryClient(daemon.URL)
	// Phase 2 preflights the freshly quote_drafted lead against Freelancer.
	fl := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"result":{"id":9101,"status":"open","currency":{"code":"USD"}}}`))
	}))
	defer fl.Close()
	restore := overrideFreelancerClient(s, fl.URL, "tok")
	defer restore()

	w := postBusinessJSON(t, s, cookie, "/api/team/business/bids/refresh-queue", `{"team":"freelancer-business"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	var out struct {
		Checked int      `json:"checked"`
		Open    int      `json:"open"`
		Errors  []string `json:"errors"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Errors) != 0 {
		t.Fatalf("queue errors: %v", out.Errors)
	}
	if st.methodCount("lead.analyze") != 1 {
		t.Fatalf("lead.analyze calls = %d, want 1 (methods: %v)", st.methodCount("lead.analyze"), st.methods)
	}
	if n := st.methodCount("stage.put"); n != 0 {
		t.Fatalf("console must not mirror quote_drafted stage.put in daemon mode, got %d", n)
	}
	if stage, stageErr := s.businessLeadStageFor("freelancer:9101"); stageErr != nil || stage != "quote_drafted" {
		t.Fatalf("stage = %q err=%v, want quote_drafted", stage, stageErr)
	}
	analysisPath, quotePath := businessLiveArtifactPaths(s.cfg.Server.DataDir, "freelancer:9101")
	if _, err := os.Stat(analysisPath); !os.IsNotExist(err) {
		t.Fatalf("legacy analysis artifact written in daemon mode: %v", err)
	}
	if _, err := os.Stat(quotePath); !os.IsNotExist(err) {
		t.Fatalf("legacy quote artifact written in daemon mode: %v", err)
	}
}

// TestQueueRefreshAnalystDaemonBatchCap: the scouted backlog is analyzed at
// most 25 per pass, same cap as the manual advance route.
func TestQueueRefreshAnalystDaemonBatchCap(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	s.lookupGatewayKey = func(string) (string, error) { return "", nil }
	var evidence strings.Builder
	rows := make([]map[string]any, 0, 26)
	for i := 0; i < 26; i++ {
		id := int64(9200 + i)
		evidence.WriteString(scoutedEvidenceLine(id))
		rows = append(rows, scoutedExportRow(id))
	}
	writeBusinessEvidence(t, s, evidence.String())
	st := &analystDaemonState{analyzed: map[string]bool{}, stages: map[string]string{}, rejects: map[string]string{}}
	daemon := httptest.NewServer(st.handler(t, rows))
	t.Cleanup(daemon.Close)
	s.domainFactory = testDomainFactoryClient(daemon.URL)
	fl := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"result":{"id":1,"status":"open","currency":{"code":"USD"}}}`))
	}))
	defer fl.Close()
	restore := overrideFreelancerClient(s, fl.URL, "tok")
	defer restore()

	w := postBusinessJSON(t, s, cookie, "/api/team/business/bids/refresh-queue", `{"team":"freelancer-business"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	var out struct {
		Errors []string `json:"errors"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if st.methodCount("lead.analyze") != 25 {
		t.Fatalf("lead.analyze calls = %d, want 25 (batch cap)", st.methodCount("lead.analyze"))
	}
	found := false
	for _, e := range out.Errors {
		if strings.Contains(e, "first 25") {
			found = true
		}
	}
	if !found {
		t.Fatalf("backlog cap not surfaced: %v", out.Errors)
	}
}

// TestQueueRefreshAnalystLegacyPathUnchanged: integration disabled keeps the
// Python analyst path (existing legacy tests assert the file effects; this
// test asserts the daemon route is simply never dialed).
func TestQueueRefreshAnalystLegacyPathUnchanged(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	s.lookupGatewayKey = func(string) (string, error) { return "", nil }
	writeBusinessEvidence(t, s, scoutedEvidenceLine(9301))
	st := &analystDaemonState{analyzed: map[string]bool{}, stages: map[string]string{}, rejects: map[string]string{}}
	daemon := httptest.NewServer(st.handler(t, nil))
	t.Cleanup(daemon.Close)
	// domainFactory stays nil: integration disabled.
	fl := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"result":{"id":9301,"status":"open","currency":{"code":"USD"}}}`))
	}))
	defer fl.Close()
	restore := overrideFreelancerClient(s, fl.URL, "tok")
	defer restore()

	w := postBusinessJSON(t, s, cookie, "/api/team/business/bids/refresh-queue", `{"team":"freelancer-business"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if st.methodCount("lead.analyze") != 0 {
		t.Fatalf("integration-disabled install must not dial lead.analyze, got %d calls", st.methodCount("lead.analyze"))
	}
	analysisPath, _ := businessLiveArtifactPaths(s.cfg.Server.DataDir, "freelancer:9301")
	if _, err := os.Stat(analysisPath); err != nil {
		t.Fatalf("legacy python analyst path must stay unchanged (analysis file missing): %v", err)
	}
}
