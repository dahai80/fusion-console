package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/dahai80/fusion-console/internal/config"
)

// fakeAdminGateway answers /admin/api/login with the given status (and a
// session cookie on 200) and /admin/api/keys with 200, counting logins.
func fakeAdminGateway(t *testing.T, loginStatus *atomic.Int32, logins *atomic.Int32, hdr map[string]string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/admin/api/login":
			logins.Add(1)
			for k, v := range hdr {
				w.Header().Set(k, v)
			}
			code := int(loginStatus.Load())
			if code == http.StatusOK {
				http.SetCookie(w, &http.Cookie{Name: "admin_token", Value: "jwt-ok", Path: "/"})
			}
			w.WriteHeader(code)
		case "/admin/api/keys":
			if c, err := r.Cookie("admin_token"); err != nil || c.Value != "jwt-ok" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`[]`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// useAdminCreds pins the gateway admin credentials the console sees without
// reading the host keychain; empty values mean "nothing stored".
func useAdminCreds(t *testing.T, user, pass string) {
	t.Helper()
	var mu sync.Mutex
	vals := map[string]string{"gateway-admin-user": user, "gateway-admin-pass": pass}
	prev := gatewayAdminSecret
	gatewayAdminSecret = func(id string) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		return vals[id], nil
	}
	t.Cleanup(func() { gatewayAdminSecret = prev })
}

func gatewayServerFor(t *testing.T, base string) *Server {
	s := newGatewayTestServer(t)
	s.cfg.Provider = []config.Provider{{ID: "gw", Type: config.ProviderGateway, BaseURL: base, Enabled: true}}
	return s
}

func getKeys(t *testing.T, s *Server, cookie ...*http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest("GET", "/api/gateway/keys", nil)
	if len(cookie) > 0 {
		req.AddCookie(cookie[0])
	} else {
		req.AddCookie(loginCookie(t, s))
	}
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	return rec
}

// Concurrent and repeated admin calls share one gateway login.
func TestGatewayAdminLoginCached(t *testing.T) {
	var status, logins atomic.Int32
	status.Store(http.StatusOK)
	srv := fakeAdminGateway(t, &status, &logins, nil)
	useAdminCreds(t, "admin", "pw")
	s := gatewayServerFor(t, srv.URL)

	cookie := loginCookie(t, s) // console session, fetched once: the helper is not goroutine-safe
	var wg sync.WaitGroup
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if rec := getKeys(t, s, cookie); rec.Code != http.StatusOK {
				t.Errorf("keys status %d: %s", rec.Code, rec.Body.String())
			}
		}()
	}
	wg.Wait()
	if rec := getKeys(t, s); rec.Code != http.StatusOK {
		t.Fatalf("keys status %d", rec.Code)
	}
	if n := logins.Load(); n != 1 {
		t.Fatalf("gateway logins = %d, want 1", n)
	}
}

// A rejected credential set is not retried until it changes, so page loads
// with a wrong password cannot walk the gateway into its lockout.
func TestGatewayAdminRejectedNotRetried(t *testing.T) {
	var status, logins atomic.Int32
	status.Store(http.StatusUnauthorized)
	srv := fakeAdminGateway(t, &status, &logins, nil)
	useAdminCreds(t, "admin", "wrong")
	s := gatewayServerFor(t, srv.URL)

	for i := 0; i < 4; i++ {
		rec := getKeys(t, s)
		// 502, not 401: a 401 would log the user out of the console itself.
		if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "rejected the saved admin credentials") {
			t.Fatalf("attempt %d: status %d body %s", i, rec.Code, rec.Body.String())
		}
	}
	if n := logins.Load(); n != 1 {
		t.Fatalf("gateway logins = %d, want 1", n)
	}

	// Saving new credentials retries.
	status.Store(http.StatusOK)
	useAdminCreds(t, "admin", "right")
	if rec := getKeys(t, s); rec.Code != http.StatusOK {
		t.Fatalf("after fix: status %d %s", rec.Code, rec.Body.String())
	}
	if n := logins.Load(); n != 2 {
		t.Fatalf("gateway logins = %d, want 2", n)
	}
}

// Without stored credentials the factory account is tried once only.
func TestGatewayAdminFactoryTriedOnce(t *testing.T) {
	var status, logins atomic.Int32
	status.Store(http.StatusUnauthorized)
	srv := fakeAdminGateway(t, &status, &logins, nil)
	useAdminCreds(t, "", "")
	s := gatewayServerFor(t, srv.URL)
	for i := 0; i < 3; i++ {
		rec := getKeys(t, s)
		if !strings.Contains(rec.Body.String(), "factory admin account") {
			t.Fatalf("attempt %d: %s", i, rec.Body.String())
		}
	}
	if n := logins.Load(); n != 1 {
		t.Fatalf("gateway logins = %d, want 1", n)
	}
}

// A gateway lockout surfaces as 429 with Retry-After and a clear message,
// and the console stops contacting the gateway until it expires.
func TestGatewayAdminLockout(t *testing.T) {
	var status, logins atomic.Int32
	status.Store(http.StatusTooManyRequests)
	srv := fakeAdminGateway(t, &status, &logins, map[string]string{"Retry-After": "300"})
	useAdminCreds(t, "admin", "pw")
	s := gatewayServerFor(t, srv.URL)

	for i := 0; i < 3; i++ {
		rec := getKeys(t, s)
		if rec.Code != http.StatusTooManyRequests {
			t.Fatalf("attempt %d: status %d", i, rec.Code)
		}
		if !strings.Contains(rec.Body.String(), "temporarily locked") || !strings.Contains(rec.Body.String(), "5 min") {
			t.Fatalf("attempt %d body: %s", i, rec.Body.String())
		}
		if rec.Header().Get("Retry-After") == "" {
			t.Fatalf("attempt %d: missing Retry-After", i)
		}
	}
	if n := logins.Load(); n != 1 {
		t.Fatalf("gateway logins = %d, want 1", n)
	}

	req := httptest.NewRequest("POST", "/api/gateway/sso", nil)
	req.AddCookie(loginCookie(t, s))
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("sso status %d, want 429", rec.Code)
	}
}

// A cached token the gateway stops accepting is dropped and renewed once.
func TestGatewayAdminTokenRenewedOn401(t *testing.T) {
	var status, logins atomic.Int32
	status.Store(http.StatusOK)
	srv := fakeAdminGateway(t, &status, &logins, nil)
	useAdminCreds(t, "admin", "pw")
	s := gatewayServerFor(t, srv.URL)
	if rec := getKeys(t, s); rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	s.gwAdmin.mu.Lock()
	s.gwAdmin.token = "stale"
	s.gwAdmin.mu.Unlock()
	if rec := getKeys(t, s); rec.Code != http.StatusOK {
		t.Fatalf("after stale token: status %d %s", rec.Code, rec.Body.String())
	}
	if n := logins.Load(); n != 2 {
		t.Fatalf("gateway logins = %d, want 2", n)
	}
}
