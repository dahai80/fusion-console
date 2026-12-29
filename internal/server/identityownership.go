package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"time"
)

// Identity ownership cutover (settlement P5, dahai80/fusion-identity#137):
// the commercial workbench ownership routes consult the fusion-identity
// ownership plane instead of the domain-factory daemon once config.identity is
// set. A missing resource is a STRUCTURED ownership_missing state at HTTP
// 200 — never a transport error (red-team audit 2026-12-25 defect #1).
// The service token resolves from FUSION_IDENTITY_SERVICE_TOKEN only; it
// never lives in the config file (keychain/env model, guard §12.1 parity).

const identityServiceTokenEnv = "FUSION_IDENTITY_SERVICE_TOKEN"

func (s *Server) identityOwnershipClient() (*http.Client, string) {
	timeout := time.Duration(s.cfg.Identity.TimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	return &http.Client{Timeout: timeout}, os.Getenv(identityServiceTokenEnv)
}

func (s *Server) identityOwnershipCall(method, path string, body any) (int, map[string]any, error) {
	client, token := s.identityOwnershipClient()
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return 0, nil, fmt.Errorf("identity ownership encode: %w", err)
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, strings.TrimRight(s.cfg.Identity.BaseURL, "/")+path, reader)
	if err != nil {
		return 0, nil, fmt.Errorf("identity ownership request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("identity ownership transport: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return resp.StatusCode, nil, fmt.Errorf("identity ownership read: %w", err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return resp.StatusCode, nil, fmt.Errorf("identity ownership decode (status %d): %w", resp.StatusCode, err)
	}
	return resp.StatusCode, out, nil
}

// handleIdentityOwnership serves the two ownership routes against the
// identity plane. get relays declared/missing records verbatim (missing is
// a structured 200); issue maps to declare and relays 409 epoch_below_floor
// fail-visible. Authority failures: the read leg degrades like other
// commercial reads, the mutation leg fails visible 502.
func (s *Server) handleIdentityOwnership(w http.ResponseWriter, issue bool, params map[string]any) {
	if s.cfg == nil || s.cfg.Identity.BaseURL == "" {
		// P7: the legacy domain-factory ownership proxy is deleted (the daemon
		// unregistered the lease verbs); an unconfigured identity plane is a
		// fail-visible misconfiguration, never a silent fallback.
		log.Printf("server: business ownership route refused: identity authority not configured")
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{
			"error": "identity ownership authority not configured (set config.identity.base_url)",
		})
		return
	}
	if !issue {
		ref, _ := params["resource_ref"].(string)
		if strings.TrimSpace(ref) == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "resource_ref is required"})
			return
		}
		status, out, err := s.identityOwnershipCall(http.MethodGet,
			"/v1/ownership/get?resource_ref="+ref, nil)
		if err != nil || status != http.StatusOK {
			log.Printf("server: business ownership get via identity failed (status %d): %v", status, err)
			pipelineStateFailure(w, err)
			return
		}
		writeJSON(w, http.StatusOK, out)
		return
	}
	if code, msg := businessLocalReject(businessTenant(s.cfg), params); code != 0 {
		writeJSON(w, code, map[string]string{"error": msg})
		return
	}
	ref, _ := params["resource_ref"].(string)
	resourceType, _ := params["resource_type"].(string)
	epoch, _ := params["epoch"].(float64)
	if strings.TrimSpace(ref) == "" || strings.TrimSpace(resourceType) == "" || epoch <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{
			"error": "resource_type, resource_ref and a positive epoch are required",
		})
		return
	}
	status, out, err := s.identityOwnershipCall(http.MethodPost, "/v1/ownership/declare", map[string]any{
		"tenant_id":     params["tenant_id"],
		"resource_type": resourceType,
		"resource_ref":  ref,
		"epoch":         int64(epoch),
	})
	if err != nil {
		log.Printf("server: business ownership declare via identity failed: %v", err)
		pipelineMutationError(w, err)
		return
	}
	switch status {
	case http.StatusOK, http.StatusConflict:
		// Declared, or fail-visible epoch regression (409 epoch_below_floor
		// relays the identity body verbatim).
		writeJSON(w, status, out)
	default:
		log.Printf("server: business ownership declare unexpected identity status %d", status)
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": "identity ownership authority error", "detail": out})
	}
}
