package server

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestHMACRequestSignerCoversIdentityAndBody(t *testing.T) {
	signer := &hmacRequestSigner{secret: []byte("test-secret"), now: func() time.Time { return time.Unix(1780000000, 0) }}
	req := httptest.NewRequest(http.MethodPost, "http://cowork.local/api/cowork/dispatch", strings.NewReader(`{"workflow_id":"INIT_TRIAGE"}`))
	req.GetBody = func() (io.ReadCloser, error) { return signedRequestBody([]byte(`{"workflow_id":"INIT_TRIAGE"}`)), nil }
	identity := serviceIdentity{TenantID: "local", UserID: "admin", TraceID: "trace-1"}
	if err := signer.sign(req, identity); err != nil {
		t.Fatalf("sign: %v", err)
	}
	if req.Header.Get("X-Tenant-Id") != "local" || req.Header.Get("X-User-Id") != "admin" || req.Header.Get("X-Trace-Id") != "trace-1" {
		t.Fatalf("identity headers = %v", req.Header)
	}
	if req.Header.Get("X-Timestamp") != "1780000000" || req.Header.Get("X-Nonce") == "" {
		t.Fatalf("replay headers = %v", req.Header)
	}
	bodyHash := sha256.Sum256([]byte(`{"workflow_id":"INIT_TRIAGE"}`))
	canonical := strings.Join([]string{"POST", "/api/cowork/dispatch", "local", "admin", "trace-1", "1780000000", req.Header.Get("X-Nonce"), hex.EncodeToString(bodyHash[:])}, "\n")
	mac := hmac.New(sha256.New, []byte("test-secret"))
	_, _ = mac.Write([]byte(canonical))
	if got, want := req.Header.Get("X-Signature"), "v1="+hex.EncodeToString(mac.Sum(nil)); got != want {
		t.Fatalf("signature = %s, want %s", got, want)
	}
}

func TestServiceIdentityForRequestUsesAuthenticatedUser(t *testing.T) {
	t.Setenv("FUSION_TENANT_ID", "tenant-a")
	req := httptest.NewRequest(http.MethodGet, "/api/cowork/run/job-1", nil)
	req.Header.Set("X-Trace-Id", "upstream-trace")
	identity := serviceIdentityForRequest(req, "admin")
	if identity.TenantID != "tenant-a" || identity.UserID != "admin" || identity.TraceID != "upstream-trace" {
		t.Fatalf("identity = %+v", identity)
	}
}

func TestServiceIdentityDefaultsToLocalTenant(t *testing.T) {
	t.Setenv("FUSION_TENANT_ID", "")
	identity := serviceIdentityFromContext(context.Background())
	if identity.TenantID != defaultLocalTenantID || identity.UserID == "" || identity.TraceID == "" {
		t.Fatalf("identity = %+v", identity)
	}
}

func TestSignedContextSurvivesTurnDetachment(t *testing.T) {
	ctx := withServiceIdentity(context.Background(), serviceIdentity{TenantID: "tenant-a", UserID: "admin", TraceID: "trace-a"})
	detached := context.WithoutCancel(ctx)
	identity := serviceIdentityFromContext(detached)
	if identity != (serviceIdentity{TenantID: "tenant-a", UserID: "admin", TraceID: "trace-a"}) {
		t.Fatalf("identity = %+v", identity)
	}
}

func TestHMACSecretRequired(t *testing.T) {
	t.Setenv("FUSION_INTERNAL_HMAC_SECRET", "")
	// Blank the keychain override path too: hosts with an internal-hmac
	// keychain entry would otherwise satisfy the fallback and mask the
	// required-secret error. A whitespace-only env override makes
	// config.GetAPIKey succeed with a value the signer rejects.
	t.Setenv("FUSION_CONSOLE_APIKEY_INTERNAL_HMAC", " ")
	if _, err := newHMACRequestSigner(); err == nil || !strings.Contains(err.Error(), "FUSION_INTERNAL_HMAC_SECRET") {
		t.Fatalf("error = %v", err)
	}
}

func TestHMACRequestSignerRejectsNilRequest(t *testing.T) {
	signer := &hmacRequestSigner{secret: []byte("test-secret"), now: time.Now}
	if err := signer.sign(nil, serviceIdentity{}); err == nil {
		t.Fatal("nil request accepted")
	}
}

func TestCoworkDispatchHTTPError(t *testing.T) {
	startCoworkHTTPFixture(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusConflict)
		_, _ = fmt.Fprint(w, `{"code":"idempotency_conflict","message":"different payload"}`)
	}))
	client := &coworkClient{cfg: coworkSocketConfig{}}
	_, err := client.dispatch("INIT_TRIAGE", nil, nil)
	if err == nil || !strings.Contains(err.Error(), "idempotency_conflict") {
		t.Fatalf("error = %v", err)
	}
}
