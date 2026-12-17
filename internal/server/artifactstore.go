package server

// Core Artifact Blob Store client (v1.6 spec, upstream issue #833):
// attachment and artifact bytes live in the shared store served by cowork on
// the web plane (POST /v1/artifacts stream upload, GET /v1/artifacts/{id}
// full-body stream download, X-Tenant-Id required). Upstream honors no Range
// header — segment reads slice locally. The console persists artifact_id
// references only; byte transfer is always streamed so a large document
// never buffers whole in console memory.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"
)

// artifactTenant is the console's tenant identity on the shared store. The
// console is single-tenant local-first; the store requires the header.
const artifactTenant = "console"

// artifactStore talks to the shared store on the cowork web plane.
type artifactStore struct {
	baseURL string
}

func newArtifactStore(baseURL string) *artifactStore {
	return &artifactStore{baseURL: strings.TrimRight(baseURL, "/")}
}

func (a *artifactStore) client() *http.Client {
	return &http.Client{Timeout: 5 * time.Minute}
}

// upload streams one blob into the store and returns its artifact_id.
func (a *artifactStore) upload(ctx context.Context, name string, r io.Reader) (string, int64, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ""+a.baseURL+"/v1/artifacts", r)
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("X-Tenant-Id", artifactTenant)
	req.Header.Set("X-Artifact-Name", name)
	if key := coworkAPIKey(); key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	resp, err := a.client().Do(req)
	if err != nil {
		return "", 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return "", 0, fmt.Errorf("artifact store upload: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	var out struct {
		ArtifactID string `json:"artifact_id"`
		Size       int64  `json:"size"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return "", 0, fmt.Errorf("artifact store upload: decode: %v", err)
	}
	if out.ArtifactID == "" {
		return "", 0, fmt.Errorf("artifact store upload: empty artifact_id")
	}
	return out.ArtifactID, out.Size, nil
}

// download opens the store's full-body stream for one artifact. Upstream
// honors no Range header — the caller slices locally; the caller closes
// resp.Body.
func (a *artifactStore) download(ctx context.Context, id string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.baseURL+"/v1/artifacts/"+id, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-Tenant-Id", artifactTenant)
	if key := coworkAPIKey(); key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	resp, err := a.client().Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusNotFound {
		resp.Body.Close()
		return nil, fmt.Errorf("artifact %s: not found in store", id)
	}
	if resp.StatusCode/100 != 2 {
		defer resp.Body.Close()
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("artifact store download: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	return resp, nil
}

// validArtifactID confines ids to a safe charset — ids flow into URLs and
// store paths, so anything outside [A-Za-z0-9._-] is rejected.
func validArtifactID(id string) bool {
	if id == "" || len(id) > 128 {
		return false
	}
	for _, r := range id {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
		default:
			return false
		}
	}
	return true
}

// storeArtifact uploads one streamed blob (name + reader) and logs the
// reference. Shared by the attachment handler and future artifact producers.
func (s *Server) storeArtifact(ctx context.Context, name string, r io.Reader) (string, int64, error) {
	store := newArtifactStore(coworkWebURL(s.cfg))
	id, size, err := store.upload(ctx, name, r)
	if err != nil {
		return "", 0, err
	}
	log.Printf("server: artifact stored name=%s artifact_id=%s bytes=%d", name, id, size)
	return id, size, nil
}
