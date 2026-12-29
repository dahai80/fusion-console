package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestPipelineStateRunsAttribution pins the per-project runs attribution
// (M2 task 10): each task carries the latest run per stage for ITS project
// only — no cross-project leakage, newest row wins per stage.
func TestPipelineStateRunsAttribution(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("FUSION_BUSINESS_CONFIG_ROOT", dir)
	fb := startFakeDomainFactory(t, func(method string) string {
		switch method {
		case "config.get":
			return rpcResult(testBPConfigGet)
		case "readiness.status":
			return rpcResult(testBPReadiness)
		case "lead.list":
			return rpcResult(testBPLeads)
		case "project.list":
			return rpcResult(testBPProjects)
		case "audit.query":
			return rpcResult(testBPAuditAll)
		case "approval.list":
			return rpcResult(`{"approvals":[],"count":0}`)
		case "outbound.list":
			return rpcResult(`{"deliveries":[],"count":0}`)
		case "run.list":
			// Newest first on the wire: the FIRST row seen for a project+stage
			// wins; proj-2 rows must not leak into proj-1's attribution.
			return rpcResult(`{"runs":[` +
				`{"id":"run-1","project_id":"proj-1","stage":"S1","status":"capped","tokens_spent":10,"error":"budget"},` +
				`{"id":"run-2","project_id":"proj-2","stage":"S0","status":"ok","tokens_spent":20,"summary":"done"},` +
				`{"id":"run-3","project_id":"proj-1","stage":"S1","status":"ok","tokens_spent":30,"summary":"older pass"},` +
				`{"id":"run-4","project_id":"proj-1","stage":"S0","status":"ok","tokens_spent":40}` +
				`],"count":4}`)
		default:
			return rpcErr(-32601, "method not found: "+method)
		}
	})
	s := newPipelineTestServer(t, fb.url)
	rec := httptest.NewRecorder()
	s.handlePipelineState(rec, httptest.NewRequest("GET", "/api/pipeline/state", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	cfgMap := body["config"].(map[string]any)
	tasks := cfgMap["tasks"].([]any)
	byID := map[string]map[string]any{}
	for _, raw := range tasks {
		task := raw.(map[string]any)
		byID[task["id"].(string)] = task
	}
	runs1, ok := byID["ai-1001"]["runs"].(map[string]any)
	if !ok {
		t.Fatalf("ai-1001 runs missing: %#v", byID["ai-1001"])
	}
	if len(runs1) != 2 {
		t.Errorf("ai-1001 runs = %#v, want 2 stages", runs1)
	}
	s1 := runs1["S1"].(map[string]any)
	if s1["status"] != "capped" || s1["tokens_spent"] != float64(10) {
		t.Errorf("ai-1001 S1 run = %#v, want the newest row (first seen on the newest-first wire)", s1)
	}
	if runs1["S0"].(map[string]any)["tokens_spent"] != float64(40) {
		t.Errorf("ai-1001 S0 run = %#v", runs1["S0"])
	}
	runs2, ok := byID["ai-1002"]["runs"].(map[string]any)
	if !ok {
		t.Fatalf("ai-1002 runs missing: %#v", byID["ai-1002"])
	}
	s0p2 := runs2["S0"].(map[string]any)
	if s0p2["status"] != "ok" || s0p2["tokens_spent"] != float64(20) {
		t.Errorf("ai-1002 S0 run = %#v, want its own ok run (proj-2 attribution)", s0p2)
	}
}

// TestPipelineReportsProxy pins the report.list proxy: passthrough of the
// ledger rows and the exact upstream method name.
func TestPipelineReportsProxy(t *testing.T) {
	fb := startFakeDomainFactory(t, func(method string) string {
		if method == "report.list" {
			return rpcResult(`{"reports":[` +
				`{"id":"rpt-aa","generated_at":"2026-11-23T00:00:00Z","sent_at":"2026-11-23T00:00:05Z"},` +
				`{"id":"rpt-bb","generated_at":"2026-11-30T00:00:00Z","sent_at":""}` +
				`],"count":2}`)
		}
		return rpcErr(-32601, "method not found: "+method)
	})
	s := newPipelineTestServer(t, fb.url)
	rec := httptest.NewRecorder()
	s.handlePipelineReports(rec, httptest.NewRequest("GET", "/api/pipeline/reports", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	reports := body["reports"].([]any)
	if len(reports) != 2 {
		t.Fatalf("reports = %#v, want 2 rows", reports)
	}
	first := reports[0].(map[string]any)
	if first["id"] != "rpt-aa" || first["sent_at"] == "" {
		t.Errorf("first row = %#v, want rpt-aa with sent_at set", first)
	}
	second := reports[1].(map[string]any)
	if second["id"] != "rpt-bb" || second["sent_at"] != "" {
		t.Errorf("second row = %#v, want rpt-bb with empty sent_at (self-send pending)", second)
	}
	methods := fakeRequestMethods(t, fb)
	if len(methods) != 1 || methods[0] != "report.list" {
		t.Errorf("upstream methods = %v, want exactly [report.list]", methods)
	}
}

// TestPipelineReportGetProxy pins report.get: the markdown passes through,
// the id rides the {id} path value, and an upstream error fails visible 502
// (never a silent empty-content 200).
func TestPipelineReportGetProxy(t *testing.T) {
	fb := startFakeDomainFactory(t, func(method string) string {
		if method == "report.get" {
			return rpcResult(`{"id":"rpt-aa","generated_at":"2026-11-23T00:00:00Z","sent_at":"2026-11-23T00:00:05Z","markdown":"# Weekly commercial report\n\n- ai-0001"}`)
		}
		return rpcErr(-32601, "method not found: "+method)
	})
	s := newPipelineTestServer(t, fb.url)
	req := httptest.NewRequest("GET", "/api/pipeline/report/rpt-aa", nil)
	req.SetPathValue("id", "rpt-aa")
	rec := httptest.NewRecorder()
	s.handlePipelineReportGet(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	if !strings.Contains(body["markdown"].(string), "ai-0001") {
		t.Errorf("markdown = %v", body["markdown"])
	}
	params := fakeRequestParams(t, fb.requests()[0])
	if params["id"] != "rpt-aa" {
		t.Errorf("upstream params = %#v, want id rpt-aa", params)
	}

	errFB := startFakeDomainFactory(t, func(string) string {
		return rpcErr(-32000, "report: report rpt-x not found")
	})
	s2 := newPipelineTestServer(t, errFB.url)
	req2 := httptest.NewRequest("GET", "/api/pipeline/report/rpt-x", nil)
	req2.SetPathValue("id", "rpt-x")
	rec2 := httptest.NewRecorder()
	s2.handlePipelineReportGet(rec2, req2)
	if rec2.Code != http.StatusBadGateway {
		t.Fatalf("error path status = %d, want 502 fail visible", rec2.Code)
	}
	if !strings.Contains(rec2.Body.String(), "not found") {
		t.Errorf("error body = %s, want the daemon message", rec2.Body.String())
	}
}
