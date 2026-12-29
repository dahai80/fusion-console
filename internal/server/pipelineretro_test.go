package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dahai80/fusion-console/internal/config"
)

// TestPipelineProjectRetroProxy pins the M3a retro.get proxy: passthrough of
// the retro payload, the project_id riding the {id} path value, and the
// exact upstream method name.
func TestPipelineProjectRetroProxy(t *testing.T) {
	fb := startFakeDomainFactory(t, func(method string) string {
		if method == "retro.get" {
			return rpcResult(`{"retro":{` +
				`"project_id":"proj-1","code":"ai-0001","title":"internal title",` +
				`"quote_price":"12000","actual_cost":13500,` +
				`"actual_spend":{"tokens_in":800,"tokens_out":1200},` +
				`"variance_pct":12.5,"generated_at":"2026-11-30T00:00:00Z"}}`)
		}
		return rpcErr(-32601, "method not found: "+method)
	})
	s := newPipelineTestServer(t, fb.url)
	req := httptest.NewRequest("GET", "/api/pipeline/project/proj-1/retro", nil)
	req.SetPathValue("id", "proj-1")
	rec := httptest.NewRecorder()
	s.handlePipelineProjectRetro(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	retro := body["retro"].(map[string]any)
	if retro["code"] != "ai-0001" || retro["quote_price"] != "12000" {
		t.Errorf("retro = %#v, want the ai-0001 passthrough", retro)
	}
	spend := retro["actual_spend"].(map[string]any)
	if spend["tokens_in"] != float64(800) || spend["tokens_out"] != float64(1200) {
		t.Errorf("actual_spend = %#v", spend)
	}
	if retro["variance_pct"] != float64(12.5) {
		t.Errorf("variance_pct = %#v, want 12.5", retro["variance_pct"])
	}
	params := fakeRequestParams(t, fb.requests()[0])
	if params["project_id"] != "proj-1" {
		t.Errorf("upstream params = %#v, want project_id proj-1", params)
	}
	methods := fakeRequestMethods(t, fb)
	if len(methods) != 1 || methods[0] != "retro.get" {
		t.Errorf("upstream methods = %v, want exactly [retro.get]", methods)
	}
}

// TestPipelineProjectRetroNoRetro pins the -32000 mapping: "no retro for
// this project" (unknown project or not archived) is a clean 404-style
// response carrying the daemon message — never a scary 502.
func TestPipelineProjectRetroNoRetro(t *testing.T) {
	fb := startFakeDomainFactory(t, func(string) string {
		return rpcErr(-32000, "rpc: retro.get: no retro for project proj-1 (status \"active\"; only archived projects record a retro)")
	})
	s := newPipelineTestServer(t, fb.url)
	req := httptest.NewRequest("GET", "/api/pipeline/project/proj-1/retro", nil)
	req.SetPathValue("id", "proj-1")
	rec := httptest.NewRecorder()
	s.handlePipelineProjectRetro(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, body %s, want 404 clean no-retro", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "only archived projects record a retro") {
		t.Errorf("body = %s, want the daemon message", rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "\"retro\"") {
		t.Errorf("body = %s, want no retro payload on the no-retro path", rec.Body.String())
	}
}

// TestPipelineProjectRetroDaemonDown pins the read-leg degradation: a
// transport failure (daemon unreachable) is the offline envelope HTTP 200 —
// the panel renders an offline badge, never demo data as API.
func TestPipelineProjectRetroDaemonDown(t *testing.T) {
	s := newPipelineTestServer(t, "/nonexistent/fc-biz/retro.sock")
	req := httptest.NewRequest("GET", "/api/pipeline/project/proj-1/retro", nil)
	req.SetPathValue("id", "proj-1")
	rec := httptest.NewRecorder()
	s.handlePipelineProjectRetro(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s, want offline envelope 200", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	if body["source"] != "offline" {
		t.Errorf("body = %#v, want source=offline", body)
	}
	if _, ok := body["retro"]; ok {
		t.Errorf("body = %#v, want no retro payload in the offline envelope", body)
	}
}

// TestPipelineProjectRetroIntegrationDisabled pins the disabled path: no
// domain-factory section in config.json is the same offline envelope (HTTP 200).
func TestPipelineProjectRetroIntegrationDisabled(t *testing.T) {
	s := &Server{cfg: &config.Config{}}
	req := httptest.NewRequest("GET", "/api/pipeline/project/proj-1/retro", nil)
	req.SetPathValue("id", "proj-1")
	rec := httptest.NewRecorder()
	s.handlePipelineProjectRetro(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s, want offline envelope 200", rec.Code, rec.Body.String())
	}
	if got := decodeBody(t, rec)["source"]; got != "offline" {
		t.Errorf("source = %#v, want offline", got)
	}
}
