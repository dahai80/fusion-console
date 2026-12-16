package server

// v1.6 spec (Core Artifact Blob Store): attachment bytes live in the shared
// store behind the cowork UDS HTTP API (POST /v1/artifacts stream upload,
// GET /v1/artifacts/{id} stream download, X-Tenant-Id). The console keeps
// only artifact_id references — no bytes under the data dir.

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dahai80/fusion-console/internal/config"
)

// startFakeArtifactStore serves the provisional artifact API on a unix
// socket HTTP server. uploads records received bodies; blobs maps ids to
// bytes served on download (Range honored).
func startFakeArtifactStore(t *testing.T) (sock string, uploads *[]string, blobs map[string][]byte, stop func()) {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "artstore")
	if err != nil {
		t.Fatal(err)
	}
	sock = filepath.Join(dir, "cowork.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	received := &[]string{}
	blobs = map[string][]byte{"a-1": []byte("hello artifact store blob content")}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/artifacts", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Tenant-Id") == "" {
			http.Error(w, "missing tenant", http.StatusUnauthorized)
			return
		}
		body, _ := io.ReadAll(r.Body)
		*received = append(*received, string(body))
		w.WriteHeader(http.StatusCreated)
		fmt.Fprintf(w, `{"artifact_id":"a-1","size":%d}`, len(body))
	})
	mux.HandleFunc("GET /v1/artifacts/{id}", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Tenant-Id") == "" {
			http.Error(w, "missing tenant", http.StatusUnauthorized)
			return
		}
		id := r.PathValue("id")
		blob, ok := blobs[id]
		if !ok {
			http.Error(w, "no such artifact", http.StatusNotFound)
			return
		}
		if rng := r.Header.Get("Range"); strings.HasPrefix(rng, "bytes=") {
			var start, end int
			if _, err := fmt.Sscanf(rng, "bytes=%d-%d", &start, &end); err == nil && start < len(blob) {
				if end >= len(blob) {
					end = len(blob) - 1
				}
				w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(blob)))
				w.WriteHeader(http.StatusPartialContent)
				_, _ = w.Write(blob[start : end+1])
				return
			}
		}
		_, _ = w.Write(blob)
	})
	srv := &http.Server{Handler: mux}
	go srv.Serve(ln)
	return sock, received, blobs, func() { srv.Close(); ln.Close() }
}

func artifactStoreServer(t *testing.T, sock string) *Server {
	t.Helper()
	cfg := &config.Config{}
	cfg.Cowork = config.CoworkConfig{SocketPath: sock}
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
	sock, uploads, _, stop := startFakeArtifactStore(t)
	defer stop()
	s := artifactStoreServer(t, sock)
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
	s := artifactStoreServer(t, filepath.Join(t.TempDir(), "absent.sock"))
	rec := httptest.NewRecorder()
	s.handleAttachmentUpload(rec, uploadReq(t, "x"))
	if rec.Code != 502 {
		t.Fatalf("code = %d, want 502 (mutations never degrade)", rec.Code)
	}
}

func TestAttachmentUploadTooLarge(t *testing.T) {
	sock, _, _, stop := startFakeArtifactStore(t)
	defer stop()
	s := artifactStoreServer(t, sock)
	rec := httptest.NewRecorder()
	s.handleAttachmentUpload(rec, uploadReq(t, strings.Repeat("x", maxAttachmentSize+1024)))
	if rec.Code != 400 {
		t.Fatalf("code = %d, want 400", rec.Code)
	}
}

func TestAttachmentReadByArtifactID(t *testing.T) {
	sock, _, _, stop := startFakeArtifactStore(t)
	defer stop()
	s := artifactStoreServer(t, sock)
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

func TestAttachmentReadInvalidID(t *testing.T) {
	sock, _, _, stop := startFakeArtifactStore(t)
	defer stop()
	s := artifactStoreServer(t, sock)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/api/attachments/read?artifact_id=..%2Fetc%2Fpasswd&offset=0&max_bytes=64", nil)
	s.handleAttachmentRead(rec, req)
	if rec.Code != 400 {
		t.Fatalf("code = %d, want 400", rec.Code)
	}
}

func TestAttachmentReadMissingArtifact(t *testing.T) {
	sock, _, _, stop := startFakeArtifactStore(t)
	defer stop()
	s := artifactStoreServer(t, sock)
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
