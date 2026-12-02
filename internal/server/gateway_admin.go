package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/dahai80/fusion-console/internal/config"
)

// Factory admin account of a stock fusion-gateway install, tried only when no
// gateway admin credentials are stored.
const (
	gatewayFactoryUser = "admin"
	gatewayFactoryPass = "fusion-admin-2026"
)

// gatewayAdminTokenTTL bounds how long a gateway admin session token is
// reused. The gateway issues longer-lived tokens; a short reuse window keeps
// the console from logging in once per proxied admin request while still
// picking up revocations quickly. A 401 on a cached token drops it early.
const gatewayAdminTokenTTL = 10 * time.Minute

// gatewayAdminSecret resolves a stored gateway admin secret (env override,
// then OS keychain). A variable so tests never touch the host keychain.
var gatewayAdminSecret = config.GetAPIKey

// gatewayAdminSession serializes and caches gateway admin logins.
//
// fusion-gateway locks an admin account for 15 minutes after 5 failed logins
// and answers 429 for every attempt during the lockout, correct password or
// not. Before this cache every proxied admin request (keys, backends,
// routing, SSO, key auto-provisioning) did its own login, and the Gateway
// page fires several of them at once — so a single page load with wrong or
// missing credentials burned several attempts and locked the account within
// two reloads, after which the UI only said "check the admin credentials".
//
// Now concurrent callers share one login, a successful token is reused, a
// credential set the gateway rejected is not retried until it changes, and a
// lockout is reported as such (with the remaining time) without contacting
// the gateway again until it expires.
type gatewayAdminSession struct {
	mu          sync.Mutex
	key         string    // base + user + password digest of the cached token
	token       string    // admin_token session value
	expires     time.Time // reuse deadline for token
	rejected    string    // credential key the gateway answered 401 to
	lockedBase  string    // gateway base the lockout applies to
	lockedUntil time.Time // gateway-reported lockout end (Retry-After)
}

// gatewayAdminError is a gateway admin login failure. Status is the HTTP
// status the console should answer with; RetryAfter is set for lockouts.
// Rejected gateway credentials map to 502, never 401: the SPA treats any 401
// from the console API as an expired console session and logs the user out.
type gatewayAdminError struct {
	Status     int
	RetryAfter time.Duration
	msg        string
}

func (e *gatewayAdminError) Error() string { return e.msg }

// writeGatewayAdminError writes err with gatewayAdminStatus, adding
// Retry-After for lockouts so clients can back off.
func writeGatewayAdminError(w http.ResponseWriter, err error, status int) {
	var ge *gatewayAdminError
	if errors.As(err, &ge) {
		status = ge.Status
		if ge.RetryAfter > 0 {
			w.Header().Set("Retry-After", strconv.Itoa(int(ge.RetryAfter.Seconds()+0.5)))
		}
	}
	writeJSON(w, status, map[string]string{"error": err.Error()})
}

func gatewayCredKey(base, user, pass string) string {
	sum := sha256.Sum256([]byte(pass))
	return fmt.Sprintf("%s\x00%s\x00%x", base, user, sum[:8])
}

// gatewayAdminCreds returns the stored gateway admin credentials, or the
// factory account (factory=true) when none are stored and allowFactory is set.
func gatewayAdminCreds(allowFactory bool) (user, pass string, factory bool, err error) {
	user, _ = gatewayAdminSecret("gateway-admin-user")
	pass, _ = gatewayAdminSecret("gateway-admin-pass")
	if user != "" && pass != "" {
		return user, pass, false, nil
	}
	if !allowFactory {
		if user == "" {
			return "", "", false, &gatewayAdminError{Status: http.StatusBadRequest,
				msg: "gateway admin username not set — save it on the Gateway page first"}
		}
		return "", "", false, &gatewayAdminError{Status: http.StatusBadRequest,
			msg: "gateway admin password not set — save it on the Gateway page first"}
	}
	return gatewayFactoryUser, gatewayFactoryPass, true, nil
}

// gatewayAdminToken returns an admin_token session for the gateway at base,
// logging in at most once per credential set and TTL window. allowFactory
// lets the stock factory account stand in when nothing is stored.
func (s *Server) gatewayAdminToken(ctx context.Context, base string, allowFactory bool) (string, error) {
	user, pass, factory, err := gatewayAdminCreds(allowFactory)
	if err != nil {
		return "", err
	}
	key := gatewayCredKey(base, user, pass)
	g := &s.gwAdmin
	g.mu.Lock()
	defer g.mu.Unlock()

	now := time.Now()
	if g.token != "" && g.key == key && now.Before(g.expires) {
		return g.token, nil
	}
	if g.lockedBase == base && now.Before(g.lockedUntil) {
		return "", gatewayLockedError(g.lockedUntil.Sub(now))
	}
	if g.rejected == key {
		return "", gatewayRejectedError(factory)
	}

	body, _ := json.Marshal(map[string]string{"username": user, "password": pass})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/admin/api/login", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		return "", fmt.Errorf("gateway unreachable: %w", err)
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusTooManyRequests:
		wait := 15 * time.Minute // gateway default lockout when Retry-After is absent
		if sec, perr := strconv.Atoi(resp.Header.Get("Retry-After")); perr == nil && sec > 0 {
			wait = time.Duration(sec) * time.Second
		}
		g.lockedBase, g.lockedUntil = base, now.Add(wait)
		return "", gatewayLockedError(wait)
	case http.StatusUnauthorized:
		g.rejected = key
		return "", gatewayRejectedError(factory)
	default:
		return "", &gatewayAdminError{Status: http.StatusBadGateway,
			msg: fmt.Sprintf("gateway admin login failed (HTTP %d)", resp.StatusCode)}
	}
	for _, c := range resp.Cookies() {
		if c.Name == "admin_token" && c.Value != "" {
			g.key, g.token, g.expires = key, c.Value, now.Add(gatewayAdminTokenTTL)
			g.rejected, g.lockedBase, g.lockedUntil = "", "", time.Time{}
			return c.Value, nil
		}
	}
	return "", &gatewayAdminError{Status: http.StatusBadGateway, msg: "gateway login returned no session cookie"}
}

// dropGatewayAdminToken forgets a cached token the gateway no longer accepts.
func (s *Server) dropGatewayAdminToken(token string) {
	g := &s.gwAdmin
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.token == token {
		g.token, g.key, g.expires = "", "", time.Time{}
	}
}

func gatewayLockedError(wait time.Duration) error {
	mins := int((wait + time.Minute - 1) / time.Minute)
	if mins < 1 {
		mins = 1
	}
	return &gatewayAdminError{Status: http.StatusTooManyRequests, RetryAfter: wait,
		msg: fmt.Sprintf("gateway admin account is temporarily locked after repeated failed logins — try again in about %d min (the console will not retry until then)", mins)}
}

func gatewayRejectedError(factory bool) error {
	if factory {
		return &gatewayAdminError{Status: http.StatusBadGateway,
			msg: "gateway rejected the factory admin account — save the gateway admin username and password on the Gateway page"}
	}
	return &gatewayAdminError{Status: http.StatusBadGateway,
		msg: "gateway rejected the saved admin credentials (HTTP 401) — save the correct username and password on the Gateway page; the console will not retry these until they change"}
}
