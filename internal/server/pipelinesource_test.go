package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dahai80/fusion-console/internal/config"
)

// TestPipelineSourceBrowsePassthrough pins the M4 source.browse proxy: the
// email-shaped payload passes through verbatim, the source rides the {id}
// path value, and the default limit (20) reaches the wire.
func TestPipelineSourceBrowsePassthrough(t *testing.T) {
	fb := startFakeBizplane(t, func(method string) string {
		if method == "source.browse" {
			return rpcResult(`{"source":"client@example.com","kind":"email","items":[` +
				`{"uid":101,"message_id":"<a@x>","subject":"ERP quote follow-up","from_addr":"client@example.com",` +
				`"date":"2026-12-01T09:00:00Z","excerpt":"re: quote...","ingested":true,"lead_id":"lead-1"},` +
				`{"uid":102,"message_id":"<b@x>","subject":"new inquiry","from_addr":"other@example.com",` +
				`"date":"2026-12-01T10:00:00Z","excerpt":"hello...","ingested":false}]}`)
		}
		return rpcErr(-32601, "method not found: "+method)
	})
	s := newPipelineTestServer(t, fb.sock)
	req := httptest.NewRequest("GET", "/api/pipeline/source/client@example.com/browse", nil)
	req.SetPathValue("id", "client@example.com")
	rec := httptest.NewRecorder()
	s.handlePipelineSourceBrowse(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	if body["source"] != "client@example.com" || body["kind"] != "email" {
		t.Errorf("envelope = %#v", body)
	}
	items, ok := body["items"].([]any)
	if !ok || len(items) != 2 {
		t.Fatalf("items = %#v, want 2 verbatim rows", body["items"])
	}
	first := items[0].(map[string]any)
	if first["uid"] != float64(101) || first["ingested"] != true || first["lead_id"] != "lead-1" {
		t.Errorf("email row = %#v", first)
	}
	params := fakeRequestParams(t, fb.requests()[0])
	if params["source"] != "client@example.com" {
		t.Errorf("upstream params = %#v, want source from the path value", params)
	}
	if params["limit"] != float64(20) {
		t.Errorf("upstream limit = %#v, want default 20", params["limit"])
	}
}

// TestPipelineSourceBrowseLimit pins the limit query param: a valid value
// rides the wire, garbage is a local 400.
func TestPipelineSourceBrowseLimit(t *testing.T) {
	fb := startFakeBizplane(t, func(method string) string {
		if method != "source.browse" {
			t.Errorf("method = %q, want source.browse", method)
		}
		return rpcResult(`{"source":"manual","kind":"manual","items":[],"note":"queue rows"}`)
	})
	s := newPipelineTestServer(t, fb.sock)
	req := httptest.NewRequest("GET", "/api/pipeline/source/manual/browse?limit=7", nil)
	req.SetPathValue("id", "manual")
	rec := httptest.NewRecorder()
	s.handlePipelineSourceBrowse(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
	}
	params := fakeRequestParams(t, fb.requests()[0])
	if params["limit"] != float64(7) {
		t.Errorf("upstream limit = %#v, want 7", params["limit"])
	}
	bad := httptest.NewRequest("GET", "/api/pipeline/source/manual/browse?limit=abc", nil)
	bad.SetPathValue("id", "manual")
	recBad := httptest.NewRecorder()
	s.handlePipelineSourceBrowse(recBad, bad)
	if recBad.Code != http.StatusBadRequest {
		t.Errorf("bad limit status = %d, want 400", recBad.Code)
	}
}

// TestPipelineSourceBrowseDaemonDown pins the read-leg degradation: a
// transport failure is the offline envelope HTTP 200 — the browse panel
// renders an offline badge, never demo data as API.
func TestPipelineSourceBrowseDaemonDown(t *testing.T) {
	s := newPipelineTestServer(t, "/nonexistent/fc-biz/browse.sock")
	req := httptest.NewRequest("GET", "/api/pipeline/source/x/browse", nil)
	req.SetPathValue("id", "x")
	rec := httptest.NewRecorder()
	s.handlePipelineSourceBrowse(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s, want offline envelope 200", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	if body["source"] != "offline" {
		t.Errorf("body = %#v, want source=offline", body)
	}
	if _, ok := body["items"]; ok {
		t.Errorf("body = %#v, want no items in the offline envelope", body)
	}
}

// TestPipelineSourceBrowseRPCErrorFailsVisible pins the RPC error path: the
// daemon answered (bad source name) -> 502 with the daemon message, never the
// offline envelope.
func TestPipelineSourceBrowseRPCErrorFailsVisible(t *testing.T) {
	fb := startFakeBizplane(t, func(string) string {
		return rpcErr(-32602, "rpc: source.browse: unknown source \"ghost\"")
	})
	s := newPipelineTestServer(t, fb.sock)
	req := httptest.NewRequest("GET", "/api/pipeline/source/ghost/browse", nil)
	req.SetPathValue("id", "ghost")
	rec := httptest.NewRecorder()
	s.handlePipelineSourceBrowse(rec, req)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, body %s, want 502", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "unknown source") {
		t.Errorf("body = %s, want the daemon message", rec.Body.String())
	}
}

// TestPipelineSourceIngestPassthrough pins the source.ingest proxy: {uid}
// rides the body, the result {lead_id, created} passes through.
func TestPipelineSourceIngestPassthrough(t *testing.T) {
	fb := startFakeBizplane(t, func(method string) string {
		if method == "source.ingest" {
			return rpcResult(`{"lead_id":"lead-9","created":true}`)
		}
		return rpcErr(-32601, "method not found: "+method)
	})
	s := newPipelineTestServer(t, fb.sock)
	req := httptest.NewRequest("POST", "/api/pipeline/source/client@example.com/ingest", strings.NewReader(`{"uid":102}`))
	req.SetPathValue("id", "client@example.com")
	rec := httptest.NewRecorder()
	s.handlePipelineSourceIngest(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	if body["lead_id"] != "lead-9" || body["created"] != true {
		t.Errorf("body = %#v, want lead-9/created passthrough", body)
	}
	params := fakeRequestParams(t, fb.requests()[0])
	if params["source"] != "client@example.com" || params["uid"] != float64(102) {
		t.Errorf("upstream params = %#v, want source+uid", params)
	}
}

// TestPipelineSourceIngestDaemonError pins the mutation rule: an RPC error
// (no Message-ID, mailbox unwired, unknown source) is a 502 carrying the
// daemon message — fail visible, never an offline fallback.
func TestPipelineSourceIngestDaemonError(t *testing.T) {
	fb := startFakeBizplane(t, func(string) string {
		return rpcErr(-32000, "ingest: email has no Message-ID")
	})
	s := newPipelineTestServer(t, fb.sock)
	req := httptest.NewRequest("POST", "/api/pipeline/source/x/ingest", strings.NewReader(`{"uid":7}`))
	req.SetPathValue("id", "x")
	rec := httptest.NewRecorder()
	s.handlePipelineSourceIngest(rec, req)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, body %s, want 502", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "no Message-ID") {
		t.Errorf("body = %s, want the daemon message", rec.Body.String())
	}
}

// TestPipelineSourceIngestTransportDownStillFails pins that ingest never
// degrades: with the daemon unreachable the mutation must 502, not fall back
// to the read-leg offline envelope.
func TestPipelineSourceIngestTransportDownStillFails(t *testing.T) {
	s := newPipelineTestServer(t, "/nonexistent/fc-biz/ingest.sock")
	req := httptest.NewRequest("POST", "/api/pipeline/source/x/ingest", strings.NewReader(`{"uid":7}`))
	req.SetPathValue("id", "x")
	rec := httptest.NewRecorder()
	s.handlePipelineSourceIngest(rec, req)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, body %s, want 502 (never degrade a mutation)", rec.Code, rec.Body.String())
	}
}

// TestPipelineSourceIngestDisabled pins the disabled path: no bizplane
// section in config.json is a 502, never a silent success.
func TestPipelineSourceIngestDisabled(t *testing.T) {
	s := &Server{cfg: &config.Config{}}
	req := httptest.NewRequest("POST", "/api/pipeline/source/x/ingest", strings.NewReader(`{"uid":7}`))
	req.SetPathValue("id", "x")
	rec := httptest.NewRecorder()
	s.handlePipelineSourceIngest(rec, req)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, body %s, want 502", rec.Code, rec.Body.String())
	}
}

// TestPipelineSourceIngestBadBody pins the invalid body path: 400.
func TestPipelineSourceIngestBadBody(t *testing.T) {
	s := newPipelineTestServer(t, "/nonexistent/fc-biz/ingest.sock")
	req := httptest.NewRequest("POST", "/api/pipeline/source/x/ingest", strings.NewReader(`{`))
	req.SetPathValue("id", "x")
	rec := httptest.NewRecorder()
	s.handlePipelineSourceIngest(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, body %s, want 400", rec.Code, rec.Body.String())
	}
}

// TestPipelineSourceKindRaw pins the M4 kind_raw passthrough: the state
// snapshot must carry the raw bizplane kind beside the mapped prototype kind
// so the S0 browse tabs can label with the bizplane vocabulary.
func TestPipelineSourceKindRaw(t *testing.T) {
	raw := `{"Pipeline":{"Stages":[{"ID":"S0","Role":"req","Gates":[],"Inputs":[],"Outputs":[],"Reviews":[]}]},"Sources":{` +
		`"client@example.com":{"Kind":"email"},"platform-inbox":{"Kind":"platform"},"manual-entry":{"Kind":"manual"}}}`
	fb := startFakeBizplane(t, func(method string) string {
		if method != "config.get" {
			return rpcErr(-32601, "method not found: "+method)
		}
		return rpcResult(raw)
	})
	c := testBizplaneClient(fb.sock)
	rawCfg, err := c.configGet()
	if err != nil {
		t.Fatalf("configGet: %v", err)
	}
	bp := parseBPConfig(rawCfg)
	if len(bp.Sources) != 3 {
		t.Fatalf("sources = %#v, want 3", bp.Sources)
	}
	byID := map[string]pipelineSourceOut{}
	for _, src := range bp.Sources {
		byID[src.ID] = src
	}
	if byID["client@example.com"].KindRaw != "email" || byID["client@example.com"].Kind != "email" {
		t.Errorf("email source = %#v", byID["client@example.com"])
	}
	if byID["platform-inbox"].KindRaw != "platform" || byID["platform-inbox"].Kind != "chat" {
		t.Errorf("platform source = %#v", byID["platform-inbox"])
	}
	if byID["manual-entry"].KindRaw != "manual" || byID["manual-entry"].Kind != "upload" {
		t.Errorf("manual source = %#v", byID["manual-entry"])
	}
}
