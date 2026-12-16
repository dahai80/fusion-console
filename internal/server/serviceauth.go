package server

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/dahai80/fusion-console/internal/config"
)

const defaultLocalTenantID = "local"

type serviceIdentity struct {
	TenantID string
	UserID   string
	TraceID  string
}

type hmacRequestSigner struct {
	secret []byte
	now    func() time.Time
}

func newHMACRequestSigner() (*hmacRequestSigner, error) {
	secret := strings.TrimSpace(os.Getenv("FUSION_INTERNAL_HMAC_SECRET"))
	if secret == "" {
		encoded, err := config.GetAPIKey("internal-hmac")
		if err != nil || strings.TrimSpace(encoded) == "" {
			return nil, fmt.Errorf("FUSION_INTERNAL_HMAC_SECRET is required for signed core requests")
		}
		secret = strings.TrimSpace(encoded)
	}
	return &hmacRequestSigner{secret: []byte(secret), now: time.Now}, nil
}

func (s *hmacRequestSigner) sign(req *http.Request, identity serviceIdentity) error {
	if req == nil {
		return fmt.Errorf("cannot sign nil request")
	}
	body, err := req.GetBody()
	if err != nil {
		return fmt.Errorf("read request body for signing: %w", err)
	}
	var payload []byte
	if body != nil {
		payload, err = io.ReadAll(io.LimitReader(body, 1<<20))
		_ = body.Close()
		if err != nil {
			return fmt.Errorf("read request body for signing: %w", err)
		}
	}
	timestamp := strconv.FormatInt(s.now().Unix(), 10)
	nonce := randomHex(16)
	bodyHash := sha256.Sum256(payload)
	canonical := strings.Join([]string{
		req.Method, req.URL.EscapedPath(), identity.TenantID, identity.UserID,
		identity.TraceID, timestamp, nonce, hex.EncodeToString(bodyHash[:]),
	}, "\n")
	mac := hmac.New(sha256.New, s.secret)
	_, _ = mac.Write([]byte(canonical))
	req.Header.Set("X-Tenant-Id", identity.TenantID)
	req.Header.Set("X-User-Id", identity.UserID)
	req.Header.Set("X-Trace-Id", identity.TraceID)
	req.Header.Set("X-Timestamp", timestamp)
	req.Header.Set("X-Nonce", nonce)
	req.Header.Set("X-Signature", "v1="+hex.EncodeToString(mac.Sum(nil)))
	return nil
}

func signedRequestBody(body []byte) io.ReadCloser {
	return io.NopCloser(bytes.NewReader(body))
}

type serviceIdentityContextKey struct{}

func withServiceIdentity(ctx context.Context, identity serviceIdentity) context.Context {
	return context.WithValue(ctx, serviceIdentityContextKey{}, identity)
}

func serviceIdentityFromContext(ctx context.Context) serviceIdentity {
	identity, _ := ctx.Value(serviceIdentityContextKey{}).(serviceIdentity)
	if identity.TenantID == "" {
		identity.TenantID = defaultLocalTenantID
	}
	if identity.UserID == "" {
		identity.UserID = "system"
	}
	if identity.TraceID == "" {
		identity.TraceID = randomHex(16)
	}
	return identity
}

func serviceIdentityForRequest(r *http.Request, user string) serviceIdentity {
	tenant := strings.TrimSpace(os.Getenv("FUSION_TENANT_ID"))
	if tenant == "" {
		tenant = defaultLocalTenantID
	}
	return serviceIdentity{
		TenantID: tenant, UserID: strings.TrimSpace(user),
		TraceID: strings.TrimSpace(r.Header.Get("X-Trace-Id")),
	}
}
