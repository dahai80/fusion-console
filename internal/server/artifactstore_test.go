package server

// v1.6 spec (Core Artifact Blob Store, issue #833): attachment bytes live in
// the shared store served by cowork on the web plane (POST /v1/artifacts
// stream upload, GET /v1/artifacts/{id} full-body stream, X-Tenant-Id
// required). Upstream honors no Range header — segment reads slice locally.
// The console keeps only artifact_id references — no bytes under the data dir.

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/dahai80/fusion-console/internal/config"
)

// startFakeArtifactStore serves the upstream artifact API over TCP on the web
// plane. uploads records received bodies; sawRange records any Range header
// (upstream ignores it — the console must never rely on one).
func startFakeArtifactStore(t *testing.T, blobs map[string][]byte) (uploads *[]string, sawRange *bool, stop func()) {
	t.Helper()
	var mu sync.Mutex
	received := &[]string{}
	sawRangePtr := new(bool)
	if blobs == nil {
		blobs = map[string][]byte{"a-1": []byte("hello artifact store blob content")}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/artifacts", func(w http.ResponseWriter, r *http.Request) {
		if !validArtifactTenant(r.Header.Get("X-Tenant-Id")) {
			http.Error(w, `{"detail":{"code":"bad_request","message":"X-Tenant-Id header is required"}}`, http.StatusBadRequest)
			return
		}
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		*received = append(*received, string(body))
		mu.Unlock()
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"artifact_id": "a-1", "size": len(body),
			"sha256": "deadbeef", "content_type": r.Header.Get("Content-Type"), "created_at": "2026-12-17T00:00:00Z",
		})
	})
	mux.HandleFunc("GET /v1/artifacts/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !validArtifactTenant(r.Header.Get("X-Tenant-Id")) {
			http.Error(w, `{"detail":{"code":"bad_request","message":"X-Tenant-Id header is required"}}`, http.StatusBadRequest)
			return
		}
		if r.Header.Get("Range") != "" {
			mu.Lock()
			*sawRangePtr = true
			mu.Unlock()
		}
		id := r.PathValue("id")
		blob, ok := blobs[id]
		if !ok {
			http.Error(w, `{"detail":{"code":"not_found","message":"artifact not found"}}`, http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(blob)))
		_, _ = w.Write(blob)
	})
	srv := httptest.NewServer(mux)
	t.Setenv("FUSION_COWORK_WEB_URL", srv.URL)
	return received, sawRangePtr, func() { srv.Close() }
}

func validArtifactTenant(tenant string) bool { return tenant == "console" }

func artifactStoreServer(t *testing.T) *Server {
	t.Helper()
	cfg := &config.Config{}
	cfg.Cowork = config.CoworkConfig{}
	s := &Server{cfg: cfg, cfgDir: t.TempDir()}
	return s
}

func uploadReq(t *testing.T, content string) *http.Request {
	t.Helper()
	body := "--B\r\nContent-Disposition: form-data; name=\"file\"; filename=\"notes.txt\"\r\n" +
		"Content-Type: text/plain\r\n\r\n" + content + "\r\n--B--\r\n"
	req := httptest.NewRequest("POST", "/api/attachments", strings.NewReader(body))
	req.Header.Set("Content-Type", "multipart/form-data; boundary=B")
	return req
}

func TestAttachmentUploadStreamsToStore(t *testing.T) {
	uploads, _, stop := startFakeArtifactStore(t, nil)
	defer stop()
	s := artifactStoreServer(t)
	rec := httptest.NewRecorder()
	s.handleAttachmentUpload(rec, uploadReq(t, "artifact bytes here"))
	if rec.Code != 200 {
		t.Fatalf("code = %d body=%s", rec.Code, rec.Body.String())
	}
	if len(*uploads) != 1 || !strings.Contains((*uploads)[0], "artifact bytes here") {
		t.Fatalf("store did not receive the stream: %v", *uploads)
	}
	var body map[string]any
	_ = parseJSON(rec.Body, &body)
	if body["artifact_id"] != "a-1" {
		t.Fatalf("artifact_id = %v", body["artifact_id"])
	}
	if _, has := body["path"]; has {
		t.Fatalf("no local path may be returned: %v", body)
	}
	// No local attachment bytes anywhere under the data dir.
	err := filepath.Walk(s.cfgDir, func(p string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			t.Errorf("console persisted bytes locally: %s", p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestAttachmentUploadStoreDownFailsVisible(t *testing.T) {
	t.Setenv("FUSION_COWORK_WEB_URL", "http://127.0.0.1:1")
	s := artifactStoreServer(t)
	rec := httptest.NewRecorder()
	s.handleAttachmentUpload(rec, uploadReq(t, "x"))
	if rec.Code != 502 {
		t.Fatalf("code = %d, want 502 (mutations never degrade)", rec.Code)
	}
}

func TestAttachmentUploadTooLarge(t *testing.T) {
	uploads, _, stop := startFakeArtifactStore(t, nil)
	defer stop()
	s := artifactStoreServer(t)
	rec := httptest.NewRecorder()
	s.handleAttachmentUpload(rec, uploadReq(t, strings.Repeat("x", maxAttachmentSize+1024)))
	if rec.Code != 400 {
		t.Fatalf("code = %d, want 400", rec.Code)
	}
	_ = uploads
}

func TestAttachmentReadByArtifactID(t *testing.T) {
	_, _, stop := startFakeArtifactStore(t, nil)
	defer stop()
	s := artifactStoreServer(t)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/api/attachments/read?artifact_id=a-1&offset=0&max_bytes=64", nil)
	s.handleAttachmentRead(rec, req)
	if rec.Code != 200 {
		t.Fatalf("code = %d body=%s", rec.Code, rec.Body.String())
	}
	var seg attachmentSegment
	if err := json.NewDecoder(rec.Body).Decode(&seg); err != nil {
		t.Fatal(err)
	}
	if !seg.EOF || seg.BytesRead != len("hello artifact store blob content") {
		t.Fatalf("segment = %+v", seg)
	}
	if seg.Content != "hello artifact store blob content" {
		t.Fatalf("content = %q", seg.Content)
	}
}

// Upstream answers Range with a full 200 body — the console must slice
// locally, never depend on 206.
func TestAttachmentReadOffsetSlicesLocally(t *testing.T) {
	_, sawRange, stop := startFakeArtifactStore(t, nil)
	defer stop()
	s := artifactStoreServer(t)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/api/attachments/read?artifact_id=a-1&offset=6&max_bytes=5", nil)
	s.handleAttachmentRead(rec, req)
	if rec.Code != 200 {
		t.Fatalf("code = %d body=%s", rec.Code, rec.Body.String())
	}
	var seg attachmentSegment
	if err := json.NewDecoder(rec.Body).Decode(&seg); err != nil {
		t.Fatal(err)
	}
	if seg.Content != "artif" || seg.Offset != 6 || seg.NextOffset != 11 || seg.EOF {
		t.Fatalf("segment = %+v", seg)
	}
	if seg.Total != int64(len("hello artifact store blob content")) {
		t.Fatalf("total = %d", seg.Total)
	}
	if *sawRange {
		t.Fatal("Range header sent upstream; upstream ignores it")
	}
}

func TestAttachmentReadInvalidID(t *testing.T) {
	_, _, stop := startFakeArtifactStore(t, nil)
	defer stop()
	s := artifactStoreServer(t)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/api/attachments/read?artifact_id=..%2Fetc%2Fpasswd&offset=0&max_bytes=64", nil)
	s.handleAttachmentRead(rec, req)
	if rec.Code != 400 {
		t.Fatalf("code = %d, want 400", rec.Code)
	}
}

func TestAttachmentReadMissingArtifact(t *testing.T) {
	_, _, stop := startFakeArtifactStore(t, nil)
	defer stop()
	s := artifactStoreServer(t)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/api/attachments/read?artifact_id=ghost&offset=0&max_bytes=64", nil)
	s.handleAttachmentRead(rec, req)
	if rec.Code != 400 {
		t.Fatalf("code = %d, want 400", rec.Code)
	}
}

func parseJSON(r io.Reader, out any) error {
	return json.NewDecoder(r).Decode(out)
}
