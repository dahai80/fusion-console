package server

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dahai80/fusion-console/internal/config"
)

// newBusinessTestServer wires a full authenticated Server against a fake
// factory-ai UDS daemon with the commercial tenant pinned to "tenant-a".
func newBusinessTestServer(t *testing.T, respond func(method string) string) (*Server, *http.Cookie, *fakeFactoryAI) {
	t.Helper()
	fb := startFakeFactoryAI(t, respond)
	cfg := &config.Config{Server: config.ServerConfig{DataDir: t.TempDir()}}
	cfg.FactoryAI = config.FactoryAIConfig{Enabled: true, SocketPath: fb.sock, TenantID: "tenant-a"}
	s := New(cfg, t.TempDir(), nil)
	return s, loginCookie(t, s), fb
}

// newBusinessTestServerOffline wires the server to a socket path no daemon
// listens on (transport failure for every call).
func newBusinessTestServerOffline(t *testing.T) (*Server, *http.Cookie) {
	t.Helper()
	cfg := &config.Config{Server: config.ServerConfig{DataDir: t.TempDir()}}
	cfg.FactoryAI = config.FactoryAIConfig{Enabled: true, SocketPath: "/nonexistent/fc-biz-none.sock", TenantID: "tenant-a"}
	s := New(cfg, t.TempDir(), nil)
	return s, loginCookie(t, s)
}

func doBusiness(t *testing.T, s *Server, cookie *http.Cookie, method, path string, body string) *httptest.ResponseRecorder {
	t.Helper()
	var req *http.Request
	if body == "" {
		req = httptest.NewRequest(method, path, nil)
	} else {
		req = httptest.NewRequest(method, path, strings.NewReader(body))
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, req)
	return w
}

const okResult = `{"jsonrpc":"2.0","id":1,"result":{"status":"ok"}}`

func okRespond(method string) string { return okResult }

func TestBusinessRoutesRequireAuthentication(t *testing.T) {
	s, _, _ := newBusinessTestServer(t, okRespond)
	for _, path := range []string{
		"/api/business/policy",
		"/api/business/intent",
		"/api/business/intent/transition",
		"/api/business/operation",
		"/api/business/operation/reserve",
		"/api/business/operation/preflight",
		"/api/business/operation/dispatch",
		"/api/business/operation/manual",
		"/api/business/operation/reconcile",
		"/api/business/compliance/scan",
		"/api/business/compliance/approve",
		"/api/business/compliance/recheck",
		"/api/business/ownership",
		"/api/business/ownership/issue",
		"/api/business/ledger/available",
		"/api/business/ledger/reserve",
		"/api/business/ledger/settle",
		"/api/business/ledger/release",
		"/api/business/ledger/payment_fact",
		"/api/business/production/register",
		"/api/business/production/lookup",
		"/api/business/report",
	} {
		method := http.MethodGet
		if !strings.HasPrefix(path, "/api/business/policy") && !strings.Contains(path, "preflight") &&
			path != "/api/business/operation" && path != "/api/business/ownership" &&
			path != "/api/business/ledger/available" && path != "/api/business/report" &&
			path != "/api/business/production/lookup" {
			method = http.MethodPost
		}
		w := doBusiness(t, s, nil, method, path, "")
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("%s unauthenticated status=%d body=%s", path, w.Code, w.Body.String())
		}
	}
}

func TestBusinessPolicyViewProxiesAuthorize(t *testing.T) {
	s, cookie, fb := newBusinessTestServer(t, func(method string) string {
		if method != "policy.authorize" {
			return fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"error":{"code":-32601,"message":"method not found: %s"}}`, method)
		}
		return `{"jsonrpc":"2.0","id":1,"result":{"policy_key":"k1","decision":"allowed","version":3}}`
	})
	w := doBusiness(t, s, cookie, http.MethodGet, "/api/business/policy?policy_key=k1&tenant_id=tenant-a", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"policy_key":"k1"`) || !strings.Contains(w.Body.String(), `"decision":"allowed"`) {
		t.Fatalf("result not passed through: %s", w.Body.String())
	}
	reqs := fakeRequestMethods(t, fb)
	if len(reqs) != 1 || reqs[0] != "policy.authorize" {
		t.Fatalf("methods=%v", reqs)
	}
	if params := fakeRequestParams(t, fb.requests()[0]); params["policy_key"] != "k1" {
		t.Fatalf("params=%v", params)
	}
}

func TestBusinessIntentCreateMapsKind(t *testing.T) {
	cases := map[string]string{
		"bid":      "commercial.bid",
		"delivery": "commercial.delivery",
		"external": "commercial.external_action",
	}
	for kind, want := range cases {
		t.Run(kind, func(t *testing.T) {
			s, cookie, fb := newBusinessTestServer(t, okRespond)
			body := fmt.Sprintf(`{"kind":%q,"tenant_id":"tenant-a","platform":"freelancer","project_id":"p1"}`, kind)
			w := doBusiness(t, s, cookie, http.MethodPost, "/api/business/intent", body)
			if w.Code != http.StatusOK {
				t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
			}
			reqs := fakeRequestMethods(t, fb)
			if len(reqs) != 1 || reqs[0] != want {
				t.Fatalf("kind %q routed to %v, want %s", kind, reqs, want)
			}
			params := fakeRequestParams(t, fb.requests()[0])
			if params["tenant_id"] != "tenant-a" || params["platform"] != "freelancer" {
				t.Fatalf("params=%v", params)
			}
		})
	}
}

func TestBusinessIntentCreateUnknownKindRejected(t *testing.T) {
	s, cookie, fb := newBusinessTestServer(t, okRespond)
	w := doBusiness(t, s, cookie, http.MethodPost, "/api/business/intent",
		`{"kind":"withdraw","tenant_id":"tenant-a","platform":"freelancer"}`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if len(fb.requests()) != 0 {
		t.Fatalf("daemon called for unknown kind: %v", fb.requests())
	}
}

func TestBusinessIntentTransition(t *testing.T) {
	s, cookie, fb := newBusinessTestServer(t, okRespond)
	w := doBusiness(t, s, cookie, http.MethodPost, "/api/business/intent/transition",
		`{"tenant_id":"tenant-a","platform":"freelancer","intent_id":"i1","transition":"approve","expected_version":2,"evidence_ref":"ev1"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	reqs := fakeRequestMethods(t, fb)
	if len(reqs) != 1 || reqs[0] != "commercial.transition" {
		t.Fatalf("methods=%v", reqs)
	}
	params := fakeRequestParams(t, fb.requests()[0])
	if params["expected_version"] != float64(2) {
		t.Fatalf("params=%v", params)
	}
}

func TestBusinessOperationRoutes(t *testing.T) {
	cases := []struct {
		method, path, body, want string
	}{
		{http.MethodPost, "/api/business/operation/reserve", `{"tenant_id":"tenant-a","channel":"api"}`, "operation.reserve"},
		{http.MethodGet, "/api/business/operation/preflight?tenant_id=tenant-a&operation_id=op1", "", "operation.preflight"},
		{http.MethodPost, "/api/business/operation/dispatch", `{"tenant_id":"tenant-a","operation_id":"op1"}`, "operation.begin_dispatch"},
		{http.MethodPost, "/api/business/operation/manual", `{"tenant_id":"tenant-a","operation_id":"op1"}`, "operation.begin_manual_handoff"},
		{http.MethodPost, "/api/business/operation/reconcile", `{"tenant_id":"tenant-a","operation_id":"op1"}`, "operation.reconcile"},
		{http.MethodGet, "/api/business/operation?tenant_id=tenant-a&operation_id=op1", "", "operation.get"},
	}
	for _, tc := range cases {
		t.Run(tc.want, func(t *testing.T) {
			s, cookie, fb := newBusinessTestServer(t, okRespond)
			w := doBusiness(t, s, cookie, tc.method, tc.path, tc.body)
			if w.Code != http.StatusOK {
				t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
			}
			reqs := fakeRequestMethods(t, fb)
			if len(reqs) != 1 || reqs[0] != tc.want {
				t.Fatalf("methods=%v want %s", reqs, tc.want)
			}
		})
	}
}

func TestBusinessComplianceRoutes(t *testing.T) {
	for _, op := range []string{"scan", "approve", "recheck"} {
		t.Run(op, func(t *testing.T) {
			s, cookie, fb := newBusinessTestServer(t, okRespond)
			w := doBusiness(t, s, cookie, http.MethodPost, "/api/business/compliance/"+op,
				fmt.Sprintf(`{"tenant_id":"tenant-a","target_id":"t1"}`))
			if w.Code != http.StatusOK {
				t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
			}
			reqs := fakeRequestMethods(t, fb)
			if len(reqs) != 1 || reqs[0] != "compliance."+op {
				t.Fatalf("methods=%v", reqs)
			}
		})
	}
}

func TestBusinessOwnershipRoutes(t *testing.T) {
	s, cookie, fb := newBusinessTestServer(t, okRespond)
	w := doBusiness(t, s, cookie, http.MethodGet, "/api/business/ownership?tenant_id=tenant-a&resource=imap", "")
	if w.Code != http.StatusOK {
		t.Fatalf("get status=%d body=%s", w.Code, w.Body.String())
	}
	w = doBusiness(t, s, cookie, http.MethodPost, "/api/business/ownership/issue",
		`{"tenant_id":"tenant-a","resource":"imap"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("issue status=%d body=%s", w.Code, w.Body.String())
	}
	reqs := fakeRequestMethods(t, fb)
	if len(reqs) != 2 || reqs[0] != "ownership.get" || reqs[1] != "ownership.issue" {
		t.Fatalf("methods=%v", reqs)
	}
}

func TestBusinessLedgerAndReportRoutes(t *testing.T) {
	cases := []struct {
		method, path, body, want string
	}{
		{http.MethodGet, "/api/business/ledger/available?tenant_id=tenant-a", "", "ledger.available"},
		{http.MethodPost, "/api/business/ledger/reserve", `{"tenant_id":"tenant-a","amount":100}`, "ledger.reserve"},
		{http.MethodPost, "/api/business/ledger/settle", `{"tenant_id":"tenant-a"}`, "ledger.settle"},
		{http.MethodPost, "/api/business/ledger/release", `{"tenant_id":"tenant-a"}`, "ledger.release"},
		{http.MethodPost, "/api/business/ledger/payment_fact", `{"tenant_id":"tenant-a"}`, "ledger.payment_fact"},
		{http.MethodPost, "/api/business/production/register", `{"tenant_id":"tenant-a","run_id":"run-1"}`, "commercial.register_production"},
		{http.MethodGet, "/api/business/production/lookup?tenant_id=tenant-a&run_id=run-1", "", "production.lookup"},
		{http.MethodGet, "/api/business/report?tenant_id=tenant-a&report_id=r1", "", "business.report"},
	}
	for _, tc := range cases {
		t.Run(tc.want, func(t *testing.T) {
			s, cookie, fb := newBusinessTestServer(t, okRespond)
			w := doBusiness(t, s, cookie, tc.method, tc.path, tc.body)
			if w.Code != http.StatusOK {
				t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
			}
			reqs := fakeRequestMethods(t, fb)
			if len(reqs) != 1 || reqs[0] != tc.want {
				t.Fatalf("methods=%v want %s", reqs, tc.want)
			}
		})
	}
}

func TestBusinessMutationDaemonErrorFailsVisible(t *testing.T) {
	s, cookie, fb := newBusinessTestServer(t, func(method string) string {
		return `{"jsonrpc":"2.0","id":1,"error":{"code":-32000,"message":"policy denied: lease expired"}}`
	})
	w := doBusiness(t, s, cookie, http.MethodPost, "/api/business/intent",
		`{"kind":"bid","tenant_id":"tenant-a","platform":"freelancer"}`)
	if w.Code != http.StatusBadGateway {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "policy denied: lease expired") {
		t.Fatalf("daemon message not surfaced: %s", w.Body.String())
	}
	if strings.Contains(w.Body.String(), `"source":"offline"`) {
		t.Fatalf("mutation returned offline envelope: %s", w.Body.String())
	}
	if len(fb.requests()) != 1 {
		t.Fatalf("requests=%v", fb.requests())
	}
}

func TestBusinessMutationNoDaemonFailsVisible(t *testing.T) {
	s, cookie := newBusinessTestServerOffline(t)
	w := doBusiness(t, s, cookie, http.MethodPost, "/api/business/intent",
		`{"kind":"bid","tenant_id":"tenant-a","platform":"freelancer"}`)
	if w.Code != http.StatusBadGateway {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), `"source":"offline"`) {
		t.Fatalf("mutation returned offline envelope: %s", w.Body.String())
	}
}

func TestBusinessReadOfflineDegrades(t *testing.T) {
	s, cookie := newBusinessTestServerOffline(t)
	w := doBusiness(t, s, cookie, http.MethodGet, "/api/business/policy?policy_key=k1&tenant_id=tenant-a", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"source":"offline"`) {
		t.Fatalf("read did not degrade honestly: %s", w.Body.String())
	}
}

func TestBusinessTypedConflictPassthrough(t *testing.T) {
	s, cookie, _ := newBusinessTestServer(t, func(method string) string {
		return `{"jsonrpc":"2.0","id":1,"result":{"status":"conflict","reason":"version_mismatch","expected_version":7,"evidence_ref":"ev-9"}}`
	})
	w := doBusiness(t, s, cookie, http.MethodPost, "/api/business/intent/transition",
		`{"tenant_id":"tenant-a","intent_id":"i1","transition":"approve","expected_version":2,"evidence_ref":"ev1"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"status":"conflict"`) || !strings.Contains(w.Body.String(), `"evidence_ref":"ev-9"`) {
		t.Fatalf("typed conflict not passed through: %s", w.Body.String())
	}
}

func TestBusinessTenantMismatchRejectedLocally(t *testing.T) {
	s, cookie, fb := newBusinessTestServer(t, okRespond)
	w := doBusiness(t, s, cookie, http.MethodPost, "/api/business/intent",
		`{"kind":"bid","tenant_id":"tenant-b","platform":"freelancer"}`)
	if w.Code != http.StatusForbidden {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if len(fb.requests()) != 0 {
		t.Fatalf("mismatched tenant proxied upstream: %v", fb.requests())
	}
}

func TestBusinessUpworkRejectedLocally(t *testing.T) {
	s, cookie, fb := newBusinessTestServer(t, okRespond)
	w := doBusiness(t, s, cookie, http.MethodPost, "/api/business/intent",
		`{"kind":"bid","tenant_id":"tenant-a","platform":"upwork"}`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "upwork") {
		t.Fatalf("rejection does not name platform: %s", w.Body.String())
	}
	if len(fb.requests()) != 0 {
		t.Fatalf("upwork proxied upstream: %v", fb.requests())
	}
}

func TestBusinessUnknownRouteNotFound(t *testing.T) {
	s, cookie, _ := newBusinessTestServer(t, okRespond)
	w := doBusiness(t, s, cookie, http.MethodPost, "/api/business/bogus", `{}`)
	// The mux resolves unknown POST paths against the "GET /" SPA pattern and
	// answers 405 Method Not Allowed (same behavior as every other /api tree).
	if w.Code != http.StatusNotFound && w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
}
