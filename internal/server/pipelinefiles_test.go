package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func pipelineFilesFixture(t *testing.T) (*Server, string) {
	t.Helper()
	root := t.TempDir()
	t.Setenv("FUSION_DOMAIN_FACTORY_CONFIG_ROOT", root)
	write := func(rel, body string) {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("ai-1001/docs/delivery-plan.md", "# plan")
	write("ai-1001/app/index.html", "<canvas></canvas>")
	write("ai-1001/app/game.js", "let x=1")
	write("ai-1001/.git/config", "secret")
	write("sources/mail.yaml", "password: x")
	write("outside.txt", "nope")
	if err := os.Symlink(filepath.Join(root, "outside.txt"), filepath.Join(root, "ai-1001", "link.txt")); err != nil {
		t.Fatal(err)
	}
	fb := startFakeDomainFactory(t, func(method string) string {
		if method == "project.list" {
			return rpcResult(`[{"id":"proj-1","lead_id":"lead-1","code":"ai-1001","repo_url":"","status":"active","created_at":"t1"}]`)
		}
		return rpcErr(-32601, "method not found: "+method)
	})
	return newPipelineTestServer(t, fb.url), root
}

func TestPipelineTaskFilesList(t *testing.T) {
	s, root := pipelineFilesFixture(t)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/api/pipeline/task/ai-1001/files", nil)
	req.SetPathValue("id", "ai-1001")
	s.handlePipelineTaskFiles(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
	}
	var out pipelineFilesOut
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Dir != filepath.Join(root, "ai-1001") {
		t.Fatalf("dir = %q", out.Dir)
	}
	got := map[string]string{}
	for _, f := range out.Files {
		got[f.Path] = f.Kind
	}
	want := map[string]string{"docs/delivery-plan.md": "doc", "app/index.html": "html", "app/game.js": "code"}
	for p, k := range want {
		if got[p] != k {
			t.Fatalf("files = %v, want %s as %s", got, p, k)
		}
	}
	if _, ok := got[".git/config"]; ok {
		t.Fatalf("hidden files listed: %v", got)
	}
	if _, ok := got["link.txt"]; ok {
		t.Fatalf("symlink listed: %v", got)
	}
	if out.Preview != "app/index.html" {
		t.Fatalf("preview = %q", out.Preview)
	}
}

func TestPipelineTaskFileServe(t *testing.T) {
	s, _ := pipelineFilesFixture(t)
	get := func(code, path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("GET", "/api/pipeline/task/"+code+"/file?path="+url.QueryEscape(path), nil)
		req.SetPathValue("id", code)
		s.handlePipelineTaskFile(rec, req)
		return rec
	}
	rec := get("ai-1001", "app/index.html")
	if rec.Code != http.StatusOK || rec.Body.String() != "<canvas></canvas>" {
		t.Fatalf("html: %d %q", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Fatalf("content-type = %q", ct)
	}
	if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "sandbox") || strings.Contains(csp, "allow-same-origin") {
		t.Fatalf("csp = %q, want opaque-origin sandbox", csp)
	}
	if rec := get("ai-1001", "app/game.js"); rec.Code != 200 || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/plain") {
		t.Fatalf("js served as %q (%d), want text/plain", rec.Header().Get("Content-Type"), rec.Code)
	}
	for _, bad := range []string{"../sources/mail.yaml", "../outside.txt", "/etc/passwd", ".git/config", "link.txt", ""} {
		if rec := get("ai-1001", bad); rec.Code == http.StatusOK {
			t.Fatalf("path %q served: %q", bad, rec.Body.String())
		}
	}
	for _, code := range []string{"sources", "..", "ai-9999"} {
		if rec := get(code, "mail.yaml"); rec.Code == http.StatusOK {
			t.Fatalf("code %q served", code)
		}
	}
	if rec := get("ai-1001", "docs/missing.md"); rec.Code != http.StatusNotFound {
		t.Fatalf("missing file status = %d", rec.Code)
	}
}

func TestPipelineTaskFileDownload(t *testing.T) {
	s, root := pipelineFilesFixture(t)
	pdfPath := filepath.Join(root, "ai-1001", "docs", "洞察报告.pdf")
	if err := os.WriteFile(pdfPath, []byte("%PDF-1.4"), 0o644); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/api/pipeline/task/ai-1001/file?path="+url.QueryEscape("docs/洞察报告.pdf")+"&download=1", nil)
	req.SetPathValue("id", "ai-1001")
	s.handlePipelineTaskFile(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("pdf download status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if cd := rec.Header().Get("Content-Disposition"); !strings.HasPrefix(cd, "attachment") {
		t.Fatalf("download=1 disposition = %q, want attachment", cd)
	}
	if ct := rec.Header().Get("Content-Type"); strings.HasPrefix(ct, "text/plain") {
		t.Fatalf("pdf content-type should not be text/plain, got %q", ct)
	}
}
