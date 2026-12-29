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
	fb := startFakeDomainFactory(t, func(method string) string {
		if method == "source.browse" {
			return rpcResult(`{"source":"client@example.com","kind":"email","items":[` +
				`{"uid":101,"message_id":"<a@x>","subject":"ERP quote follow-up","from_addr":"client@example.com",` +
				`"date":"2026-12-01T09:00:00Z","excerpt":"re: quote...","ingested":true,"lead_id":"lead-1"},` +
				`{"uid":102,"message_id":"<b@x>","subject":"new inquiry","from_addr":"other@example.com",` +
				`"date":"2026-12-01T10:00:00Z","excerpt":"hello...","ingested":false}]}`)
		}
		return rpcErr(-32601, "method not found: "+method)
	})
	s := newPipelineTestServer(t, fb.url)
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
	fb := startFakeDomainFactory(t, func(method string) string {
		if method != "source.browse" {
			t.Errorf("method = %q, want source.browse", method)
		}
		return rpcResult(`{"source":"manual","kind":"manual","items":[],"note":"queue rows"}`)
	})
	s := newPipelineTestServer(t, fb.url)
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
	fb := startFakeDomainFactory(t, func(string) string {
		return rpcErr(-32602, "rpc: source.browse: unknown source \"ghost\"")
	})
	s := newPipelineTestServer(t, fb.url)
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
	fb := startFakeDomainFactory(t, func(method string) string {
		if method == "source.ingest" {
			return rpcResult(`{"lead_id":"lead-9","created":true}`)
		}
		return rpcErr(-32601, "method not found: "+method)
	})
	s := newPipelineTestServer(t, fb.url)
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
	fb := startFakeDomainFactory(t, func(string) string {
		return rpcErr(-32000, "ingest: email has no Message-ID")
	})
	s := newPipelineTestServer(t, fb.url)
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

// TestPipelineSourceIngestDisabled pins the disabled path: no domain-factory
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
// snapshot must carry the raw domain-factory kind beside the mapped prototype kind
// so the S0 browse tabs can label with the domain-factory vocabulary.
func TestPipelineSourceKindRaw(t *testing.T) {
	raw := `{"Pipeline":{"Stages":[{"ID":"S0","Role":"req","Gates":[],"Inputs":[],"Outputs":[],"Reviews":[]}]},"Sources":{` +
		`"client@example.com":{"Kind":"email"},"platform-inbox":{"Kind":"platform"},"manual-entry":{"Kind":"manual"}}}`
	fb := startFakeDomainFactory(t, func(method string) string {
		if method != "config.get" {
			return rpcErr(-32601, "method not found: "+method)
		}
		return rpcResult(raw)
	})
	c := testDomainFactoryClient(fb.url)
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

// TestPipelineSourceFeedbackPassthrough pins the source.feedback proxy: the
// markup rides the body verbatim, the result passes through, and a daemon
// RPC error is a 502 with the daemon message (never degrades).
func TestPipelineSourceFeedbackPassthrough(t *testing.T) {
	fb := startFakeDomainFactory(t, func(method string) string {
		if method == "source.feedback" {
			return rpcResult(`{"feedback_id":7,"lead_id":"lead-9","created":true}`)
		}
		return rpcErr(-32601, "method not found: "+method)
	})
	s := newPipelineTestServer(t, fb.url)
	req := httptest.NewRequest("POST", "/api/pipeline/source/client@example.com/feedback",
		strings.NewReader(`{"external_ref":"<b@x>","decision":"accept","ingest":true,`+
			`"snapshot":{"subject":"new inquiry","from_addr":"other@example.com","excerpt":"hello..."}}`))
	req.SetPathValue("id", "client@example.com")
	rec := httptest.NewRecorder()
	s.handlePipelineSourceFeedback(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	if body["feedback_id"] != float64(7) || body["lead_id"] != "lead-9" || body["created"] != true {
		t.Errorf("body = %#v", body)
	}
	params := fakeRequestParams(t, fb.requests()[0])
	if params["source"] != "client@example.com" || params["external_ref"] != "<b@x>" ||
		params["decision"] != "accept" || params["ingest"] != true {
		t.Errorf("upstream params = %#v", params)
	}
	snap, _ := params["snapshot"].(map[string]any)
	if snap == nil || snap["subject"] != "new inquiry" || snap["from_addr"] != "other@example.com" {
		t.Errorf("upstream snapshot = %#v", snap)
	}

	// Local input validation: bad decision and empty ref are 400s before the
	// daemon is dialed.
	fb2 := startFakeDomainFactory(t, func(string) string { return rpcResult(`{}`) })
	s2 := newPipelineTestServer(t, fb2.url)
	for _, body := range []string{
		`{"external_ref":"<b@x>","decision":"maybe"}`,
		`{"external_ref":"","decision":"accept"}`,
		`{invalid`,
	} {
		rec := httptest.NewRecorder()
		r := httptest.NewRequest("POST", "/api/pipeline/source/x/feedback", strings.NewReader(body))
		r.SetPathValue("id", "x")
		s2.handlePipelineSourceFeedback(rec, r)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("body %q: status = %d, want 400", body, rec.Code)
		}
	}
	if len(fb2.requests()) != 0 {
		t.Fatalf("invalid feedback must not reach the daemon, got %d calls", len(fb2.requests()))
	}

	// Daemon RPC error -> 502 with the daemon message.
	fb3 := startFakeDomainFactory(t, func(string) string {
		return rpcErr(-32602, "rpc: source.feedback: decision must be accept or reject")
	})
	s3 := newPipelineTestServer(t, fb3.url)
	rec3 := httptest.NewRecorder()
	r3 := httptest.NewRequest("POST", "/api/pipeline/source/x/feedback", strings.NewReader(`{"external_ref":"<b@x>","decision":"accept"}`))
	r3.SetPathValue("id", "x")
	s3.handlePipelineSourceFeedback(rec3, r3)
	if rec3.Code != http.StatusBadGateway {
		t.Errorf("rpc error status = %d, want 502", rec3.Code)
	}
}

// TestPipelineSourceRulesProposeOfflineEnvelope pins the propose read leg:
// transport failure -> offline envelope 200 (the proposal card simply does
// not render); daemon payload passes through verbatim.
func TestPipelineSourceRulesProposeOfflineEnvelope(t *testing.T) {
	s := newPipelineTestServer(t, "/nonexistent/fc-biz/browse.sock")
	req := httptest.NewRequest("GET", "/api/pipeline/source/email/rules/propose", nil)
	req.SetPathValue("id", "email")
	rec := httptest.NewRecorder()
	s.handlePipelineSourceRulesPropose(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want offline envelope 200", rec.Code)
	}
	if decodeBody(t, rec)["source"] != "offline" {
		t.Errorf("body = %s, want source=offline", rec.Body.String())
	}

	fb := startFakeDomainFactory(t, func(method string) string {
		if method == "source.rules.propose" {
			return rpcResult(`{"source":"email","rules":[{"field":"subject","matches":"quotation","matched_accept":3,"matched_reject":0}],"based_on":{"accept":3,"reject":2}}`)
		}
		return rpcErr(-32601, "method not found: "+method)
	})
	s2 := newPipelineTestServer(t, fb.url)
	rec2 := httptest.NewRecorder()
	r2 := httptest.NewRequest("GET", "/api/pipeline/source/email/rules/propose", nil)
	r2.SetPathValue("id", "email")
	s2.handlePipelineSourceRulesPropose(rec2, r2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("passthrough status = %d, body %s", rec2.Code, rec2.Body.String())
	}
	body := decodeBody(t, rec2)
	rules, _ := body["rules"].([]any)
	if len(rules) != 1 {
		t.Fatalf("rules = %#v, want 1 verbatim rule", body["rules"])
	}
	params := fakeRequestParams(t, fb.requests()[0])
	if params["source"] != "email" {
		t.Errorf("upstream params = %#v, want source from the path value", params)
	}
}

// TestPipelineSourceRulesApplyPassthrough pins the apply mutation leg: rules
// ride the body, {applied} passes through, empty rules are a local 400,
// daemon errors are 502s (never degrades).
func TestPipelineSourceRulesApplyPassthrough(t *testing.T) {
	fb := startFakeDomainFactory(t, func(method string) string {
		if method == "source.rules.apply" {
			return rpcResult(`{"applied":2}`)
		}
		return rpcErr(-32601, "method not found: "+method)
	})
	s := newPipelineTestServer(t, fb.url)
	req := httptest.NewRequest("POST", "/api/pipeline/source/email/rules/apply",
		strings.NewReader(`{"rules":[{"field":"subject","matches":"quotation"},{"field":"from","matches":"corp.com"}]}`))
	req.SetPathValue("id", "email")
	rec := httptest.NewRecorder()
	s.handlePipelineSourceRulesApply(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
	}
	if decodeBody(t, rec)["applied"] != float64(2) {
		t.Errorf("body = %s, want applied=2", rec.Body.String())
	}
	params := fakeRequestParams(t, fb.requests()[0])
	if params["source"] != "email" {
		t.Errorf("upstream params = %#v", params)
	}

	fb2 := startFakeDomainFactory(t, func(string) string { return rpcResult(`{}`) })
	s2 := newPipelineTestServer(t, fb2.url)
	rec2 := httptest.NewRecorder()
	r2 := httptest.NewRequest("POST", "/api/pipeline/source/email/rules/apply", strings.NewReader(`{"rules":[]}`))
	r2.SetPathValue("id", "email")
	s2.handlePipelineSourceRulesApply(rec2, r2)
	if rec2.Code != http.StatusBadRequest {
		t.Errorf("empty rules status = %d, want 400", rec2.Code)
	}
	if len(fb2.requests()) != 0 {
		t.Fatalf("empty rules must not reach the daemon")
	}

	fb3 := startFakeDomainFactory(t, func(string) string {
		return rpcErr(-32602, "rpc: source.rules.apply: rule 0 field must be subject, from, or body")
	})
	s3 := newPipelineTestServer(t, fb3.url)
	rec3 := httptest.NewRecorder()
	r3 := httptest.NewRequest("POST", "/api/pipeline/source/email/rules/apply",
		strings.NewReader(`{"rules":[{"field":"sender","matches":"x"}]}`))
	r3.SetPathValue("id", "email")
	s3.handlePipelineSourceRulesApply(rec3, r3)
	if rec3.Code != http.StatusBadGateway {
		t.Errorf("daemon error status = %d, want 502", rec3.Code)
	}
}

// TestPipelineOutboundConfigRoutes pins the P4 editor proxy: get passes the
// daemon payload through (offline envelope when the transport is down),
// update posts the edited fields and passes the refreshed payload back;
// update is a mutation — never degraded.
func TestPipelineOutboundConfigRoutes(t *testing.T) {
	getPayload := `{"smtp_host":"smtp.example.local","smtp_port":25,"from":"pipeline@example.local",` +
		`"username":"pipeline@example.local","credential":"outbound-smtp",` +
		`"transmit":{"enabled":false,"credential":""},` +
		`"report":{"to":"operator@example.local","credential":"report-smtp","interval":"168h"}}`
	fb := startFakeDomainFactory(t, func(method string) string {
		switch method {
		case "outbound.config.get":
			return rpcResult(getPayload)
		case "outbound.config.update":
			return rpcResult(getPayload)
		}
		return rpcErr(-32601, "method not found: "+method)
	})
	s := newPipelineTestServer(t, fb.url)

	rec := httptest.NewRecorder()
	s.handlePipelineOutboundConfigGet(rec, httptest.NewRequest("GET", "/api/pipeline/outbound/config", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("get status = %d, body %s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	if body["smtp_host"] != "smtp.example.local" || body["smtp_port"] != float64(25) {
		t.Errorf("get body = %#v", body)
	}

	upReq := httptest.NewRequest("POST", "/api/pipeline/outbound/config",
		strings.NewReader(`{"smtp_host":"smtp.new.example","smtp_port":587,"from":"new@example.local","username":"new@example.local","credential":"outbound-smtp-v2","transmit":{"enabled":true,"credential":"outbound-smtp-v2"},"report":{"to":"operator@example.local","credential":"report-smtp","interval":"168h"}}`))
	rec2 := httptest.NewRecorder()
	s.handlePipelineOutboundConfigUpdate(rec2, upReq)
	if rec2.Code != http.StatusOK {
		t.Fatalf("update status = %d, body %s", rec2.Code, rec2.Body.String())
	}
	params := fakeRequestParams(t, fb.requests()[1])
	if params["smtp_host"] != "smtp.new.example" || params["smtp_port"] != float64(587) {
		t.Errorf("update params = %#v", params)
	}

	// Get leg degrades offline (no daemon socket).
	s2 := newPipelineTestServer(t, "/nonexistent/fc-biz/outbound.sock")
	rec3 := httptest.NewRecorder()
	s2.handlePipelineOutboundConfigGet(rec3, httptest.NewRequest("GET", "/api/pipeline/outbound/config", nil))
	if rec3.Code != http.StatusOK || decodeBody(t, rec3)["source"] != "offline" {
		t.Errorf("offline get = %d %s", rec3.Code, rec3.Body.String())
	}
	// Update leg never degrades: a valid body over a dead socket always lands
	// in pipelineMutationError, so exactly 502.
	rec4 := httptest.NewRecorder()
	s2.handlePipelineOutboundConfigUpdate(rec4, httptest.NewRequest("POST", "/api/pipeline/outbound/config",
		strings.NewReader(`{"smtp_host":"h","smtp_port":25,"from":"a@b.c"}`)))
	if rec4.Code != http.StatusBadGateway {
		t.Errorf("offline update = %d, want 502 (fail visible)", rec4.Code)
	}
}
