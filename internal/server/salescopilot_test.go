package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// salesFakeDaemon records sales.* calls and answers with a scripted result.
type salesFakeDaemon struct {
	mu      sync.Mutex
	methods []string
	params  []map[string]any
	respond func(method string, params map[string]any) (any, int)
}

func newSalesFakeDaemon(respond func(method string, params map[string]any) (any, int)) *httptest.Server {
	fake := &salesFakeDaemon{respond: respond}
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var env struct {
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		_ = json.NewDecoder(r.Body).Decode(&env)
		fake.mu.Lock()
		fake.methods = append(fake.methods, env.Method)
		fake.params = append(fake.params, env.Params)
		fake.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		result, code := fake.respond(env.Method, env.Params)
		if code != 0 {
			_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": 1,
				"error": map[string]any{"code": code, "message": "daemon says no"}})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": 1, "result": result})
	}))
}

func (fake *salesFakeDaemon) calls() (int, string, map[string]any) {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if len(fake.methods) == 0 {
		return 0, "", nil
	}
	return len(fake.methods), fake.methods[len(fake.methods)-1], fake.params[len(fake.params)-1]
}

// TestSalesCopilotGenerationDoesNotBlockControlPlane reproduces review
// finding #2: a 120s sales.reply.draft round trip must not hold the shared
// client mutex, or every other console-to-daemon call queues behind it.
func TestSalesCopilotGenerationDoesNotBlockControlPlane(t *testing.T) {
	draftEntered := make(chan struct{})
	releaseDraft := make(chan struct{})
	srv := newSalesFakeDaemon(func(method string, params map[string]any) (any, int) {
		if method == "sales.reply.draft" {
			close(draftEntered)
			<-releaseDraft
			return map[string]any{}, 0
		}
		return map[string]any{"canonical_id": params["canonical_id"], "messages": []any{}, "drafts": []any{}}, 0
	})
	t.Cleanup(srv.Close)
	c := testDomainFactoryClient(srv.URL)
	go func() {
		var out map[string]any
		_ = c.salesCall(context.Background(), "sales.reply.draft",
			map[string]any{"canonical_id": "freelancer:1"}, &out)
	}()
	select {
	case <-draftEntered:
	case <-time.After(2 * time.Second):
		close(releaseDraft)
		t.Fatal("draft request never reached the daemon")
	}
	errCh := make(chan error, 1)
	go func() {
		var out map[string]any
		errCh <- c.salesCall(context.Background(), "sales.thread.get",
			map[string]any{"canonical_id": "freelancer:1"}, &out)
	}()
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("thread.get while generation in flight: %v", err)
		}
	case <-time.After(2 * time.Second):
		close(releaseDraft)
		t.Fatal("thread.get blocked behind an in-flight generation round trip")
	}
	close(releaseDraft)
}

func TestSalesCopilotAuthRequiredNoInvite(t *testing.T) {
	s, _ := newTeamOperationsServer(t, "")
	req := httptest.NewRequest(http.MethodPost, "/api/team/business/sales/thread/append",
		strings.NewReader(`{"canonical_id":"freelancer:1","direction":"inbound","body":"hi"}`))
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated sales call status=%d, want 401", w.Code)
	}
}

func TestSalesCopilotThreadGetForwardsAndDegrades(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	srv := newSalesFakeDaemon(func(method string, params map[string]any) (any, int) {
		return map[string]any{"canonical_id": params["canonical_id"], "messages": []any{}, "drafts": []any{}}, 0
	})
	t.Cleanup(srv.Close)
	s.domainFactory = testDomainFactoryClient(srv.URL)
	req := httptest.NewRequest(http.MethodGet, "/api/team/business/sales/thread?canonical_id=freelancer:40886500", nil)
	req.AddCookie(cookie)
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("thread get status=%d body=%s", w.Code, w.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out["canonical_id"] != "freelancer:40886500" {
		t.Fatalf("thread result wrong: %s", w.Body.String())
	}
}

func TestSalesCopilotLearningGetForwardsCapability(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	var mu sync.Mutex
	var methods []string
	var params []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var env struct {
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		_ = json.NewDecoder(r.Body).Decode(&env)
		mu.Lock()
		methods = append(methods, env.Method)
		params = append(params, env.Params)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": 1,
			"result": map[string]any{"capability": "quote", "state": "baseline"}})
	}))
	t.Cleanup(srv.Close)
	s.domainFactory = testDomainFactoryClient(srv.URL)
	req := httptest.NewRequest(http.MethodGet, "/api/team/business/sales/learning?capability=quote", nil)
	req.AddCookie(cookie)
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "baseline") {
		t.Fatalf("learning get status=%d body=%s", w.Code, w.Body.String())
	}
	mu.Lock()
	defer mu.Unlock()
	if len(methods) != 1 || methods[0] != "sales.learning.get" || params[0]["capability"] != "quote" {
		t.Fatalf("learning forward wrong: %v %v", methods, params)
	}
}

func TestSalesCopilotThreadAppendForwardsExactParams(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	var mu sync.Mutex
	var methods []string
	var params []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var env struct {
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		_ = json.NewDecoder(r.Body).Decode(&env)
		mu.Lock()
		methods = append(methods, env.Method)
		params = append(params, env.Params)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": 1, "result": map[string]any{"id": "3"}})
	}))
	t.Cleanup(srv.Close)
	s.domainFactory = testDomainFactoryClient(srv.URL)
	body := `{"canonical_id":"freelancer:40886500","direction":"inbound","body":"client reply","upstream_message_id":"upm-1","created_at":"2027-01-01T00:00:00Z"}`
	req := httptest.NewRequest(http.MethodPost, "/api/team/business/sales/thread/append", strings.NewReader(body))
	req.AddCookie(cookie)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("append status=%d body=%s", w.Code, w.Body.String())
	}
	mu.Lock()
	defer mu.Unlock()
	if len(methods) != 1 || methods[0] != "sales.thread.append" {
		t.Fatalf("methods=%v", methods)
	}
	got := params[0]
	for _, k := range []string{"canonical_id", "direction", "body", "upstream_message_id", "created_at"} {
		if _, ok := got[k]; !ok {
			t.Fatalf("param %s missing: %v", k, got)
		}
	}
	if got["canonical_id"] != "freelancer:40886500" || got["direction"] != "inbound" {
		t.Fatalf("params wrong: %v", got)
	}
}

func TestSalesCopilotUnknownFieldRejected(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	srv := newSalesFakeDaemon(func(string, map[string]any) (any, int) { return map[string]any{}, 0 })
	t.Cleanup(srv.Close)
	s.domainFactory = testDomainFactoryClient(srv.URL)
	req := httptest.NewRequest(http.MethodPost, "/api/team/business/sales/thread/append",
		strings.NewReader(`{"canonical_id":"freelancer:1","direction":"inbound","body":"hi","bogus_field":true}`))
	req.AddCookie(cookie)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("unknown field must 400, got %d body=%s", w.Code, w.Body.String())
	}
}

func TestSalesCopilotOversizedBodyRejected(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	srv := newSalesFakeDaemon(func(string, map[string]any) (any, int) { return map[string]any{}, 0 })
	t.Cleanup(srv.Close)
	s.domainFactory = testDomainFactoryClient(srv.URL)
	big := `{"canonical_id":"freelancer:1","direction":"inbound","body":"` + strings.Repeat("x", 200*1024) + `"}`
	req := httptest.NewRequest(http.MethodPost, "/api/team/business/sales/thread/append", strings.NewReader(big))
	req.AddCookie(cookie)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, req)
	if w.Code == http.StatusOK {
		t.Fatalf("oversized body must be rejected, got 200")
	}
}

func TestSalesCopilotMutationsFailVisibleOffline(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	// Nothing listens on this endpoint.
	s.domainFactory = testDomainFactoryClient("http://127.0.0.1:1/svc/domain-factory/rpc")
	for _, tc := range []struct {
		route string
		body  string
	}{
		{"/api/team/business/sales/thread/append", `{"canonical_id":"freelancer:1","direction":"inbound","body":"hi"}`},
		{"/api/team/business/sales/reply/draft", `{"canonical_id":"freelancer:1","capability":"negotiation"}`},
		{"/api/team/business/sales/reply/update", `{"canonical_id":"freelancer:1","draft_id":"1","expected_version":1}`},
		{"/api/team/business/sales/pitch/refine", `{"canonical_id":"freelancer:1","base_revision_id":1}`},
		{"/api/team/business/sales/quote/revise", `{"canonical_id":"freelancer:1","kind":"commercial","amount":100,"currency":"USD","duration_days":7,"pitch":"p"}`},
		{"/api/team/business/sales/outcome", `{"canonical_id":"freelancer:1","outcome":"completed","occurred_at":"2027-01-01T00:00:00Z"}`},
		{"/api/team/business/sales/learning/rollback", `{"capability":"quote","profile_id":"3"}`},
	} {
		req := httptest.NewRequest(http.MethodPost, tc.route, strings.NewReader(tc.body))
		req.AddCookie(cookie)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, req)
		if w.Code != http.StatusBadGateway {
			t.Fatalf("%s offline status=%d body=%s, want 502", tc.route, w.Code, w.Body.String())
		}
		var out map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		if _, ok := out["source"]; ok {
			t.Fatalf("%s must never serve an offline envelope on mutation: %s", tc.route, w.Body.String())
		}
	}
}

func TestSalesCopilotReadsDegradeOffline(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	s.domainFactory = testDomainFactoryClient("http://127.0.0.1:1/svc/domain-factory/rpc")
	req := httptest.NewRequest(http.MethodGet, "/api/team/business/sales/learning?capability=quote", nil)
	req.AddCookie(cookie)
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("read offline status=%d", w.Code)
	}
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out["source"] != "offline" {
		t.Fatalf("read must degrade to offline envelope: %s", w.Body.String())
	}
}

func TestSalesCopilotNumericErrorSurfaces(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	srv := newSalesFakeDaemon(func(string, map[string]any) (any, int) { return nil, -32020 })
	t.Cleanup(srv.Close)
	s.domainFactory = testDomainFactoryClient(srv.URL)
	req := httptest.NewRequest(http.MethodPost, "/api/team/business/sales/reply/update",
		strings.NewReader(`{"canonical_id":"freelancer:1","draft_id":"1","expected_version":1}`))
	req.AddCookie(cookie)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusBadGateway {
		t.Fatalf("numeric rpc error status=%d body=%s, want 502", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "daemon says no") {
		t.Fatalf("daemon message must surface: %s", w.Body.String())
	}
}

func TestSalesCopilotGenerationUsesLongTimeoutClient(t *testing.T) {
	if salesHTTPClientFor("sales.reply.draft") != salesGenerationHTTPClient {
		t.Fatal("reply.draft must use the long-latency generation client")
	}
	if salesHTTPClientFor("sales.pitch.refine") != salesGenerationHTTPClient {
		t.Fatal("pitch.refine must use the long-latency generation client")
	}
	if salesHTTPClientFor("sales.quote.revise") != domainFactoryHTTPClient {
		t.Fatal("non-generation ops keep the shared client")
	}
}

func TestSalesCopilotNoUpstreamMessageSend(t *testing.T) {
	for _, route := range salesCopilotRoutes {
		if strings.Contains(route.rpc, "message.send") || strings.Contains(route.rpc, "SendMessage") {
			t.Fatalf("sales copilot must never proxy an upstream send: %s -> %s", route.pattern, route.rpc)
		}
		if strings.Contains(strings.ToLower(route.pattern), "/send") && !strings.HasSuffix(route.pattern, "/mark_sent") {
			t.Fatalf("unexpected send-shaped route: %s", route.pattern)
		}
	}
}

func TestSalesCopilotReplyUpdateForwardsPointerFields(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	var mu sync.Mutex
	var gotParams []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var env struct {
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		_ = json.NewDecoder(r.Body).Decode(&env)
		mu.Lock()
		gotParams = append(gotParams, env.Params)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": 1,
			"result": map[string]any{"draft_id": "1", "version": 2}})
	}))
	t.Cleanup(srv.Close)
	s.domainFactory = testDomainFactoryClient(srv.URL)
	req := httptest.NewRequest(http.MethodPost, "/api/team/business/sales/reply/update",
		strings.NewReader(`{"canonical_id":"freelancer:1","draft_id":"7","body":"edited text","expected_version":1}`))
	req.AddCookie(cookie)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("reply update status=%d body=%s", w.Code, w.Body.String())
	}
	mu.Lock()
	defer mu.Unlock()
	if len(gotParams) != 1 {
		t.Fatalf("calls=%d", len(gotParams))
	}
	p := gotParams[0]
	if p["draft_id"] != "7" {
		t.Fatalf("draft_id type/value wrong: %v (%T)", p["draft_id"], p["draft_id"])
	}
	if p["body"] != "edited text" {
		t.Fatalf("body wrong: %v", p["body"])
	}
	if v, ok := p["expected_version"].(float64); !ok || v != 1 {
		t.Fatalf("expected_version must stay numeric: %v (%T)", p["expected_version"], p["expected_version"])
	}
	if _, ok := p["requires_requote"]; ok {
		t.Fatalf("unset optional pointer must not be forwarded as null: %v", p)
	}
}
