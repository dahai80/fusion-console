// Optional fusion-rag knowledge base integration. Nothing here runs unless
// the user installs fusion-rag from the Knowledge Base menu: the installer
// downloads a GitHub release tarball, builds a venv and pip-installs it,
// start/stop manage the RAG server process, and the console proxies its UI
// at /shell/fusion-rag/ (path-preserving, RAG serves the same prefix).
// v1.6: the KB is no longer wired into chat as LLM tools — the planner and
// RAG chat loops are deleted; KB access returns through UI manual RPC.
package server

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// ragBaseURL is the local fusion-rag server address.
func (s *Server) ragBaseURL() string {
	return fmt.Sprintf("http://127.0.0.1:%d", s.cfg.Rag.Port)
}

// ragEnabled reports whether chat should expose the KB tools: installed,
// enabled in config, and the server actually answering.
func (s *Server) ragEnabled() bool {
	if !s.cfg.Rag.Installed || !s.cfg.Rag.Enabled {
		return false
	}
	return s.ragHealthy(1500 * time.Millisecond)
}

// ragHealthy probes the RAG server health endpoint with a short timeout.
func (s *Server) ragHealthy(timeout time.Duration) bool {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.ragBaseURL()+"/shell/fusion-rag/health", nil)
	if err != nil {
		return false
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode == http.StatusOK
}

// --- Reverse proxy ----------------------------------------------------------

// ragProxy forwards /shell/fusion-rag/* to the local RAG server verbatim —
// RAG serves its console UI and REST API under the same prefix, so the map
// is 1:1 with zero rewrite (same convention fusion-gateway uses).
func (s *Server) ragProxy() http.Handler {
	target, _ := url.Parse(s.ragBaseURL())
	proxy := httputil.NewSingleHostReverseProxy(target)
	proxy.ErrorHandler = func(w http.ResponseWriter, r *http.Request, err error) {
		log.Printf("server: rag proxy %s %s: %v", r.Method, r.URL.Path, err)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "fusion-rag is not running — start it from the Knowledge Base menu"})
	}
	return proxy
}

// --- Lifecycle: install / start / stop --------------------------------------

// ragInstallState tracks the one background install job. Simple and honest:
// a phase, an append-only log, and an error. Restarting the console during
// an install loses the job (the partial tree is reused/resumed by rerunning).
type ragInstallState struct {
	mu     sync.Mutex
	phase  string // idle | downloading | extracting | installing | done | error
	logs   []string
	err    string
	cancel context.CancelFunc
}

func (st *ragInstallState) snapshot() (string, []string, string) {
	st.mu.Lock()
	defer st.mu.Unlock()
	logs := append([]string(nil), st.logs...)
	return st.phase, logs, st.err
}

func (st *ragInstallState) setPhase(p string) {
	st.mu.Lock()
	st.phase = p
	st.mu.Unlock()
	log.Printf("server: rag install phase=%s", p)
}

func (st *ragInstallState) logf(format string, args ...any) {
	line := time.Now().Format("15:04:05") + " " + fmt.Sprintf(format, args...)
	st.mu.Lock()
	st.logs = append(st.logs, line)
	st.mu.Unlock()
	log.Printf("server: rag install: %s", line)
}

// Tsinghua mirrors PyPI quickly and carries fresh uploads (aliyun lagged
// fusion-rag by days); official PyPI stays as a secondary index for
// anything the mirror has not synced — pip merges results across both.
const ragPipMirror = "https://pypi.tuna.tsinghua.edu.cn/simple/"

const ragPipFallback = "https://pypi.org/simple/"

// installRAG runs the full install pipeline in the background. Phases fail
// loudly: any error lands in st.err and stops the job.
func (s *Server) installRAG(ctx context.Context, st *ragInstallState) {
	dir := s.cfg.Rag.InstallDir

	st.setPhase("downloading")
	// fusion-rag installs from PyPI; the download phase now only prepares the
	// install root (kept as a phase so the UI log narrative stays honest).
	if err := os.MkdirAll(dir, 0o755); err != nil {
		s.ragInstallFail(st, err)
		return
	}
	st.logf("install root ready at %s", dir)

	st.setPhase("installing")
	venv := filepath.Join(dir, ".venv")
	python := "python3"
	if runtime.GOOS == "windows" {
		python = "python"
	}
	if err := runStream(ctx, st, dir, python, "-m", "venv", venv); err != nil {
		s.ragInstallFail(st, fmt.Errorf("venv: %v", err))
		return
	}
	pip := filepath.Join(venv, "bin", "pip")
	if runtime.GOOS == "windows" {
		pip = filepath.Join(venv, "Scripts", "pip.exe")
	}
	// fusion-rag is on PyPI now (its fusion-core dependency resolves with it),
	// so a plain pip install replaces the old release-tarball + editable path.
	if err := runStream(ctx, st, dir, pip, "install", "fusion-rag", "-i", ragPipMirror, "--extra-index-url", ragPipFallback); err != nil {
		s.ragInstallFail(st, fmt.Errorf("pip install fusion-rag: %v", err))
		return
	}

	// Persist the decision and enable by default — install success flips the
	// menu into the configured state without a manual step.
	s.cfg.Rag.Installed = true
	s.cfg.Rag.Enabled = true
	if err := s.cfg.Save(s.cfgDir); err != nil {
		s.ragInstallFail(st, fmt.Errorf("save config: %v", err))
		return
	}
	st.logf("installed and enabled — ready to start")
	st.setPhase("done")
}

func (s *Server) ragInstallFail(st *ragInstallState, err error) {
	st.mu.Lock()
	st.err = err.Error()
	st.phase = "error"
	st.mu.Unlock()
	log.Printf("server: rag install failed: %v", err)
}

// flattenSingleDir collapses a GitHub-archive layout (one versioned top
// directory) so dest itself is the project root.
func flattenSingleDir(dest string) error {
	entries, err := os.ReadDir(dest)
	if err != nil {
		return err
	}
	if len(entries) != 1 || !entries[0].IsDir() {
		return fmt.Errorf("unexpected archive layout under %s", dest)
	}
	flat := filepath.Join(dest, entries[0].Name())
	if err := os.Rename(flat, dest+".flat"); err != nil {
		return err
	}
	if err := os.RemoveAll(dest); err != nil {
		return err
	}
	return os.Rename(dest+".flat", dest)
}

// latestRelease fetches the latest release tag from a GitHub repo API URL.
func latestRelease(ctx context.Context, apiURL string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("release lookup returned %d", resp.StatusCode)
	}
	var rel struct {
		TagName string `json:"tag_name"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&rel); err != nil {
		return "", err
	}
	if rel.TagName == "" {
		return "", fmt.Errorf("no tag_name in release response")
	}
	return rel.TagName, nil
}

// downloadFile streams one HTTP resource to disk, retrying up to three
// times — GitHub codeload connections from CN networks time out often
// enough that a single attempt makes installs flaky.
func downloadFile(ctx context.Context, urlStr, dest string) error {
	var err error
	for attempt := 1; attempt <= 3; attempt++ {
		err = downloadOnce(ctx, urlStr, dest)
		if err == nil {
			return nil
		}
		log.Printf("server: rag download attempt %d failed: %v", attempt, err)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Duration(attempt) * 2 * time.Second):
		}
	}
	return err
}

// downloadOnce performs one streaming download.
func downloadOnce(ctx context.Context, urlStr, dest string) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, urlStr, nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s returned %d", urlStr, resp.StatusCode)
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	f, err := os.Create(dest)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = io.Copy(f, resp.Body)
	return err
}

// extractTreeTarGz unpacks a .tar.gz under dest, rejecting path escapes.
func extractTreeTarGz(archive, dest string) error {
	f, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	cleanDest := filepath.Clean(dest)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		target := filepath.Clean(filepath.Join(dest, hdr.Name))
		if !strings.HasPrefix(target, cleanDest+string(filepath.Separator)) && target != cleanDest {
			return fmt.Errorf("archive entry escapes destination: %s", hdr.Name)
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			out, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, os.FileMode(hdr.Mode&0o777))
			if err != nil {
				return err
			}
			if _, err := io.Copy(out, tr); err != nil {
				out.Close()
				return err
			}
			out.Close()
		case tar.TypeSymlink:
			_ = os.Remove(target)
			if err := os.Symlink(hdr.Linkname, target); err != nil {
				return err
			}
		}
	}
}

// runStream runs one command, streaming combined output into the install log.
func runStream(ctx context.Context, st *ragInstallState, dir, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	cmd.Stderr = cmd.Stdout
	st.logf("$ %s %s", name, strings.Join(args, " "))
	if err := cmd.Start(); err != nil {
		return err
	}
	buf := make([]byte, 0, 4096)
	tmp := make([]byte, 1024)
	for {
		n, err := pipe.Read(tmp)
		if n > 0 {
			buf = append(buf, tmp[:n]...)
			for {
				idx := strings.IndexByte(string(buf), '\n')
				if idx < 0 {
					break
				}
				st.logf("%s", string(buf[:idx]))
				buf = buf[idx+1:]
			}
		}
		if err != nil {
			break
		}
	}
	return cmd.Wait()
}

// startRAG launches the RAG server via its start.sh (or start.cmd on
// Windows) and waits briefly for the health endpoint.
// ragPythonCandidates lists interpreters that may carry the fusion_rag
// package outside the console-managed install: the console venv, the
// monorepo shared venv, and system python3 (plain pip installs).
func ragPythonCandidates(installDir string) []string {
	out := []string{}
	if installDir != "" {
		if p := filepath.Join(installDir, ".venv", "bin", "python3"); fileExists(p) {
			out = append(out, p)
		}
	}
	if home, err := os.UserHomeDir(); err == nil {
		if p := filepath.Join(home, "fusion", ".venv", "bin", "python3"); fileExists(p) {
			out = append(out, p)
		}
	}
	return append(out, "python3")
}

// ragImportable reports whether some candidate interpreter can import
// fusion_rag — an install the console did not perform itself still counts.
func (s *Server) ragImportable() bool {
	for _, py := range ragPythonCandidates(s.cfg.Rag.InstallDir) {
		if exec.Command(py, "-c", "import fusion_rag").Run() == nil {
			return true
		}
	}
	return false
}

// waitRAGHealthy polls the health endpoint for the given budget.
func (s *Server) waitRAGHealthy(budget time.Duration) error {
	deadline := time.Now().Add(budget)
	for time.Now().Before(deadline) {
		if s.ragHealthy(time.Second) {
			return nil
		}
		time.Sleep(time.Second)
	}
	return fmt.Errorf("fusion-rag did not become healthy within %s", budget)
}

func (s *Server) startRAG() error {
	if s.ragHealthy(time.Second) {
		return nil
	}
	script := filepath.Join(s.cfg.Rag.InstallDir, "src", "start.sh")
	if fileExists(script) {
		return s.startRAGScript(script)
	}
	// Externally installed (PyPI pip install): serve straight from PATH.
	bin, err := exec.LookPath("fusion-rag")
	if err != nil {
		return fmt.Errorf("fusion-rag is not installed")
	}
	logDir := filepath.Join(os.Getenv("HOME"), ".fusion", "fusion-console", "log")
	_ = os.MkdirAll(logDir, 0o755)
	logPath := filepath.Join(logDir, "rag-stdout.log")
	launch := fmt.Sprintf("nohup %s serve :%d >> %q 2>> %q &", bin, s.cfg.Rag.Port, logPath, logPath)
	if err := exec.Command("bash", "-c", launch).Run(); err != nil {
		return fmt.Errorf("serve launch failed: %v", err)
	}
	log.Printf("server: rag started via PATH binary on :%d", s.cfg.Rag.Port)
	return s.waitRAGHealthy(20 * time.Second)
}

// startRAGScript runs the console-managed install's lifecycle script and
// waits for the health endpoint.
func (s *Server) startRAGScript(script string) error {
	cmd := exec.Command("bash", script, "start")
	if runtime.GOOS == "windows" {
		cmd = exec.Command("cmd", "/C", filepath.Join(s.cfg.Rag.InstallDir, "src", "start.cmd"), "start")
	}
	cmd.Dir = filepath.Join(s.cfg.Rag.InstallDir, "src")
	out, err := cmd.CombinedOutput()
	if len(out) > 0 {
		log.Printf("server: rag start output: %s", strings.TrimSpace(string(out)))
	}
	if err != nil {
		return fmt.Errorf("start script failed: %v", err)
	}
	return s.waitRAGHealthy(20 * time.Second)
}

// stopRAG stops the RAG server via its start script, falling back to a
// process kill for externally installed (PATH binary) services.
func (s *Server) stopRAG() error {
	script := filepath.Join(s.cfg.Rag.InstallDir, "src", "start.sh")
	if !fileExists(script) {
		kill := fmt.Sprintf("pkill -f %q || true", fmt.Sprintf("fusion-rag serve :%d", s.cfg.Rag.Port))
		return exec.Command("bash", "-c", kill).Run()
	}
	cmd := exec.Command("bash", script, "stop")
	if runtime.GOOS == "windows" {
		cmd = exec.Command("cmd", "/C", filepath.Join(s.cfg.Rag.InstallDir, "src", "start.cmd"), "stop")
	}
	cmd.Dir = filepath.Join(s.cfg.Rag.InstallDir, "src")
	out, err := cmd.CombinedOutput()
	if len(out) > 0 {
		log.Printf("server: rag stop output: %s", strings.TrimSpace(string(out)))
	}
	return err
}
