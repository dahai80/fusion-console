package server

// Pipeline one-click setup. The browser cannot install or spawn anything, so
// the console runs the whole bring-up as one background job the Pipeline
// page polls:
//
//  1. engine  — find a domain-factory binary (config / managed install / PATH);
//     otherwise download the pinned release tarball for this platform,
//     verify its sha256 and unpack it under <console dir>/engines. If GitHub
//     is unreachable, fall back to the PyPI wheel inside a managed venv.
//  2. daemon  — enable the integration in config.json and start the daemon
//     detached (pid/log under <domain-factory dir>/logs, same layout as the
//     upstream start.sh), then wait for the socket to answer.
//  3. studio  — agent-studio runs the role workers. Start it when present;
//     otherwise create a private venv (Python >= 3.11) and pip-install
//     fusion-agent-studio there — never into the system interpreter, which
//     Homebrew marks externally-managed.
//  4. team    — team.sync registers the role team on agent-studio so the
//     first dispatch does not pay for it.
//
// Every step is idempotent: re-running the job skips what is already done,
// so "retry" is always safe. Failures carry a short human-readable message
// plus the raw tail for the details pane. After setup, a supervisor loop
// keeps the daemon and agent-studio up (unless the user stopped them).

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/dahai80/fusion-console/internal/config"
)

// domainFactoryPinnedVersion is the daemon release this console is built and
// tested against (per-worker model pin landed in v0.1.4; v0.1.5 maps
// acceptEdits/bypassPermissions to agent-studio's approved/bypass; v0.1.6
// gives members read-only file tools and absolute input paths; v0.1.7
// counts only review verdicts on the current artifact version, which the
// real review leg relies on to let a redone stage pass; v0.1.8 adds build
// stages — stages[].kind: build writes the runnable product into
// <project>/product/ and fails the run when nothing was written; v0.1.9
// moves the product dir off "app", which agent-studio's framing calls
// read-only, so members write where the drawer previews; v0.1.10 has the
// member write inside agent-studio's writable workspace and copies an ok
// run's tree into <project>/product/).
const domainFactoryPinnedVersion = "v0.1.10"

// domainFactoryPermMapVersion is the first daemon release that translates the
// Claude permission names to agent-studio's names at teams.register.
const domainFactoryPermMapVersion = "v0.1.5"

// domainFactoryReleaseBase is the release download root; a var so tests can
// point it at an httptest server.
var domainFactoryReleaseBase = "https://github.com/dahai80/domain-factory/releases/download"

type pipelineSetupStep struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	Status string `json:"status"` // pending | running | done | error
	Detail string `json:"detail,omitempty"`
}

type pipelineSetupState struct {
	mu                   sync.Mutex
	cfgMu                sync.Mutex // serializes config.json writes from setup + invite
	running              bool
	steps                []pipelineSetupStep
	errMsg               string   // human-readable failure
	errRaw               string   // raw tail for the details pane
	logs                 []string // bounded progress log
	finished             time.Time
	userStopped          bool // the user stopped the daemon: the supervisor leaves it down
	superOnce            sync.Once
	procMu               sync.Mutex // one start attempt at a time (setup job vs supervisor)
	studioModelCheckedAt time.Time
	studioModelSupported bool
	autoReinstallAt      time.Time // last supervisor-initiated setup after a pin bump
}

func newSetupSteps() []pipelineSetupStep {
	return []pipelineSetupStep{
		{ID: "engine", Label: "准备 Pipeline 引擎", Status: "pending"},
		{ID: "daemon", Label: "启动控制面", Status: "pending"},
		{ID: "studio", Label: "启动执行团队服务", Status: "pending"},
		{ID: "team", Label: "注册角色团队", Status: "pending"},
	}
}

func (st *pipelineSetupState) logf(format string, args ...any) {
	line := fmt.Sprintf(format, args...)
	st.mu.Lock()
	st.logs = append(st.logs, time.Now().Format("15:04:05")+" "+line)
	if len(st.logs) > 200 {
		st.logs = st.logs[len(st.logs)-200:]
	}
	st.mu.Unlock()
	log.Printf("server: pipeline setup: %s", line)
}

func (st *pipelineSetupState) setStep(id, status, detail string) {
	st.mu.Lock()
	defer st.mu.Unlock()
	for i := range st.steps {
		if st.steps[i].ID == id {
			st.steps[i].Status = status
			st.steps[i].Detail = detail
		}
	}
}

// ---------- paths ----------

// domainFactoryHome is the daemon data dir: FUSION_DOMAIN_FACTORY_DIR, then the
// legacy FUSION_BUSINESS_DIR, then the directory holding the socket
// (the daemon's default socket lives at <dir>/domain-factory.sock).
func domainFactoryHome() string {
	for _, k := range []string{"FUSION_DOMAIN_FACTORY_DIR", "FUSION_BUSINESS_DIR"} {
		if p := strings.TrimSpace(os.Getenv(k)); p != "" {
			return expandSocketPath(p)
		}
	}
	sock := expandSocketPath(DefaultDomainFactorySocket())
	if p := strings.TrimSpace(os.Getenv("FUSION_DOMAIN_FACTORY_SOCKET")); p != "" {
		sock = expandSocketPath(p)
	}
	return filepath.Dir(sock)
}

// DefaultDomainFactorySocket mirrors config.DefaultDomainFactorySocketPath without
// importing it into every caller.
func DefaultDomainFactorySocket() string { return "~/.fusion/domain-factory/domain-factory.sock" }

func (s *Server) enginesDir() string { return filepath.Join(s.cfgDir, "engines") }

func (s *Server) managedDomainFactoryDir() string {
	return filepath.Join(s.enginesDir(), "domain-factory", domainFactoryPinnedVersion)
}

func (s *Server) managedVenvDir() string { return filepath.Join(s.enginesDir(), "pyenv") }

func venvBin(venv, name string) string {
	if runtime.GOOS == "windows" {
		return filepath.Join(venv, "Scripts", name+".exe")
	}
	return filepath.Join(venv, "bin", name)
}

func isExecutable(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir() && st.Mode()&0o111 != 0
}

// domainFactoryVersionOf runs `<bin> -version`; "" when it fails.
func domainFactoryVersionOf(bin string) string {
	// 20s: this probes a freshly installed engine binary. Under a fully
	// loaded host (parallel test suite) fork+exec can exceed 5s, which
	// flaked TestDownloadDomainFactoryChecksum and
	// TestPipelineTeamUpdatePermModesFollowEngineVersion; install latency
	// is not a hot path.
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, bin, "-version").Output()
	if err != nil {
		return ""
	}
	return strings.TrimPrefix(strings.TrimSpace(string(out)), "v")
}

// versionAtLeast compares dotted numeric versions ("0.1.10" >= "0.1.2").
func versionAtLeast(have, want string) bool {
	h := strings.Split(strings.TrimPrefix(have, "v"), ".")
	w := strings.Split(strings.TrimPrefix(want, "v"), ".")
	for i := 0; i < len(w); i++ {
		var hv, wv int
		if i < len(h) {
			hv, _ = strconv.Atoi(strings.TrimFunc(h[i], func(r rune) bool { return r < '0' || r > '9' }))
		}
		wv, _ = strconv.Atoi(w[i])
		if hv != wv {
			return hv > wv
		}
	}
	return true
}

// resolveDomainFactoryBinary returns a usable daemon binary at or above the
// pinned version: config override, managed install, managed venv, PATH.
func (s *Server) resolveDomainFactoryBinary() (string, string) {
	cands := []string{}
	if s.cfg != nil && strings.TrimSpace(s.cfg.DomainFactory.Binary) != "" {
		cands = append(cands, expandSocketPath(strings.TrimSpace(s.cfg.DomainFactory.Binary)))
	}
	cands = append(cands, filepath.Join(s.managedDomainFactoryDir(), "bin", "domain-factory"),
		venvBin(s.managedVenvDir(), "domain-factory"))
	if p, err := exec.LookPath("domain-factory"); err == nil {
		cands = append(cands, p)
	}
	for _, c := range cands {
		if !isExecutable(c) {
			continue
		}
		v := domainFactoryVersionOf(c)
		if v != "" && versionAtLeast(v, domainFactoryPinnedVersion) {
			return c, v
		}
	}
	return "", ""
}

// ---------- step 1: engine ----------

func (s *Server) ensureDomainFactoryEngine(ctx context.Context, st *pipelineSetupState) (string, error) {
	if bin, v := s.resolveDomainFactoryBinary(); bin != "" {
		st.logf("engine found: %s (v%s)", bin, v)
		return bin, nil
	}
	if runtime.GOOS == "windows" {
		return "", humanErr("Pipeline 引擎暂不支持 Windows，请在 macOS 或 Linux 上使用", nil)
	}
	st.setStep("engine", "running", "下载引擎 "+domainFactoryPinnedVersion)
	bin, dlErr := s.downloadDomainFactory(ctx, st)
	if dlErr == nil {
		return bin, nil
	}
	st.logf("release download failed: %v — trying PyPI", dlErr)
	st.setStep("engine", "running", "GitHub 下载失败，改从 PyPI 安装")
	py, err := s.ensureManagedVenv(ctx, st)
	if err != nil {
		return "", humanErr("下载引擎失败，请检查网络后重试", fmt.Errorf("github: %v; pypi: %v", dlErr, err))
	}
	want := strings.TrimPrefix(domainFactoryPinnedVersion, "v")
	if err := pipInstall(ctx, st, py, "fusion-domain-factory=="+want); err != nil {
		return "", humanErr("下载引擎失败，请检查网络后重试", fmt.Errorf("github: %v; pypi: %v", dlErr, err))
	}
	if bin, _ := s.resolveDomainFactoryBinary(); bin != "" {
		return bin, nil
	}
	return "", humanErr("引擎安装后无法运行", errors.New("domain-factory -version failed after pip install"))
}

func (s *Server) downloadDomainFactory(ctx context.Context, st *pipelineSetupState) (string, error) {
	name := fmt.Sprintf("domain-factory-%s-%s-%s", domainFactoryPinnedVersion, runtime.GOOS, runtime.GOARCH)
	base := strings.TrimRight(domainFactoryReleaseBase, "/") + "/" + domainFactoryPinnedVersion + "/"
	sumBody, err := httpGetRetry(ctx, base+name+".tar.gz.sha256", 1<<16)
	if err != nil {
		return "", err
	}
	fields := strings.Fields(string(sumBody))
	if len(fields) == 0 || len(fields[0]) != 64 {
		return "", fmt.Errorf("malformed checksum file")
	}
	wantSum := strings.ToLower(fields[0])
	st.logf("downloading %s.tar.gz", name)
	blob, err := httpGetRetry(ctx, base+name+".tar.gz", 200<<20)
	if err != nil {
		return "", err
	}
	got := sha256.Sum256(blob)
	if hex.EncodeToString(got[:]) != wantSum {
		return "", fmt.Errorf("checksum mismatch for %s.tar.gz", name)
	}
	st.logf("checksum ok (%d bytes)", len(blob))
	dest := s.managedDomainFactoryDir()
	tmp := dest + ".tmp"
	_ = os.RemoveAll(tmp)
	if err := extractEngine(blob, name, tmp); err != nil {
		_ = os.RemoveAll(tmp)
		return "", err
	}
	_ = os.RemoveAll(dest)
	if err := os.Rename(tmp, dest); err != nil {
		return "", err
	}
	bin := filepath.Join(dest, "bin", "domain-factory")
	if v := domainFactoryVersionOf(bin); v == "" {
		return "", fmt.Errorf("downloaded binary does not run")
	}
	st.logf("engine installed at %s", dest)
	return bin, nil
}

// extractEngine unpacks the release tarball: the top-level daemon binary
// goes to bin/ (the daemon finds its sidecar at ../sidecar relative to the
// binary), everything else keeps its relative path. Entries escaping the
// destination are rejected.
func extractEngine(blob []byte, top, dest string) error {
	gz, err := gzip.NewReader(bytes.NewReader(blob))
	if err != nil {
		return err
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		rel := strings.TrimPrefix(filepath.ToSlash(h.Name), top+"/")
		if rel == "" || rel == top || strings.HasSuffix(rel, "/") && h.Typeflag == tar.TypeDir {
			continue
		}
		if rel == "domain-factory" {
			rel = "bin/domain-factory"
		}
		target := filepath.Join(dest, filepath.FromSlash(rel))
		if !strings.HasPrefix(target, filepath.Clean(dest)+string(os.PathSeparator)) {
			return fmt.Errorf("unsafe path in archive: %s", h.Name)
		}
		switch h.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			mode := os.FileMode(0o644)
			if h.FileInfo().Mode()&0o111 != 0 || rel == "bin/domain-factory" {
				mode = 0o755
			}
			f, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
			if err != nil {
				return err
			}
			if _, err := io.Copy(f, io.LimitReader(tr, 300<<20)); err != nil {
				_ = f.Close()
				return err
			}
			if err := f.Close(); err != nil {
				return err
			}
		}
	}
	if !isExecutable(filepath.Join(dest, "bin", "domain-factory")) {
		return fmt.Errorf("archive has no domain-factory binary")
	}
	return nil
}

func httpGetRetry(ctx context.Context, url string, limit int64) ([]byte, error) {
	var last error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(time.Duration(attempt*2) * time.Second):
			}
		}
		rctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		req, _ := http.NewRequestWithContext(rctx, http.MethodGet, url, nil)
		resp, err := installHTTPClient().Do(req)
		if err != nil {
			cancel()
			last = err
			continue
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, limit))
		_ = resp.Body.Close()
		cancel()
		if resp.StatusCode != http.StatusOK {
			last = fmt.Errorf("GET %s: HTTP %d", url, resp.StatusCode)
			if resp.StatusCode == http.StatusNotFound {
				return nil, last
			}
			continue
		}
		if err != nil {
			last = err
			continue
		}
		return body, nil
	}
	return nil, last
}

// ---------- python venv (agent-studio, PyPI fallback) ----------

// findPython311 returns an interpreter >= 3.11, or "".
func findPython311() string {
	for _, c := range []string{"python3.13", "python3.12", "python3.11", "/opt/homebrew/bin/python3", "/usr/local/bin/python3", "python3"} {
		p := c
		if !strings.Contains(c, "/") {
			lp, err := exec.LookPath(c)
			if err != nil {
				continue
			}
			p = lp
		} else if !isExecutable(c) {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		out, err := exec.CommandContext(ctx, p, "-c", "import sys;print(int(sys.version_info>=(3,11)))").Output()
		cancel()
		if err == nil && strings.TrimSpace(string(out)) == "1" {
			return p
		}
	}
	return ""
}

// ensureManagedVenv creates <console dir>/engines/pyenv once and returns its
// interpreter. uv is used when present (it can also fetch a Python itself).
func (s *Server) ensureManagedVenv(ctx context.Context, st *pipelineSetupState) (string, error) {
	venv := s.managedVenvDir()
	py := venvBin(venv, "python")
	if isExecutable(py) {
		return py, nil
	}
	if err := os.MkdirAll(s.enginesDir(), 0o755); err != nil {
		return "", err
	}
	if base := findPython311(); base != "" {
		st.logf("creating venv with %s", base)
		if out, err := runCapture(ctx, 3*time.Minute, "", base, "-m", "venv", venv); err != nil {
			return "", fmt.Errorf("python -m venv: %v: %s", err, tail(out, 300))
		}
		return py, nil
	}
	if uv, err := exec.LookPath("uv"); err == nil {
		st.logf("no python>=3.11 found, creating venv with uv")
		if out, err := runCapture(ctx, 10*time.Minute, "", uv, "venv", "--seed", "--python", "3.12", venv); err != nil {
			return "", fmt.Errorf("uv venv: %v: %s", err, tail(out, 300))
		}
		return py, nil
	}
	if brew, err := exec.LookPath("brew"); err == nil {
		st.logf("no python>=3.11 found, installing python@3.12 via Homebrew")
		if out, err := runCapture(ctx, 15*time.Minute, "", brew, "install", "python@3.12"); err != nil {
			return "", fmt.Errorf("brew install python@3.12: %v: %s", err, tail(out, 300))
		}
		if base := findPython311(); base != "" {
			if out, err := runCapture(ctx, 3*time.Minute, "", base, "-m", "venv", venv); err != nil {
				return "", fmt.Errorf("python -m venv: %v: %s", err, tail(out, 300))
			}
			return py, nil
		}
	}
	return "", errNoPython
}

var errNoPython = errors.New("no python >= 3.11")

// pipMirror is the fallback index when pypi.org is unreachable or too slow.
const pipMirror = "https://pypi.tuna.tsinghua.edu.cn/simple"

// pipInstall installs into the given interpreter: pypi.org first, then the
// mirror. Each attempt is time-boxed so a stalled connection cannot hang
// the setup job.
func pipInstall(ctx context.Context, st *pipelineSetupState, py string, args ...string) error {
	base := append([]string{"-m", "pip", "install", "--disable-pip-version-check", "-q", "--timeout", "30"}, args...)
	st.logf("pip install %s", strings.Join(args, " "))
	out, err := runCapture(ctx, 8*time.Minute, "", py, base...)
	if err == nil {
		return nil
	}
	st.logf("pip via pypi.org failed (%v), retrying via mirror", err)
	out2, err2 := runCapture(ctx, 8*time.Minute, "", py, append(base, "-i", pipMirror)...)
	if err2 == nil {
		return nil
	}
	return fmt.Errorf("pypi.org: %v: %s; mirror: %v: %s", err, tail(out, 300), err2, tail(out2, 300))
}

var (
	sysProxyOnce sync.Once
	sysProxy     string
)

// systemProxyURL returns the macOS system HTTP(S) proxy as a URL when no
// proxy variable is set and the proxy actually listens. pip and Go's HTTP
// client only read proxy environment variables, so on a Mac whose traffic
// goes through a local proxy app the installs would otherwise stall.
func systemProxyURL() string {
	for _, k := range []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy", "ALL_PROXY", "all_proxy"} {
		if os.Getenv(k) != "" {
			return ""
		}
	}
	sysProxyOnce.Do(func() {
		if runtime.GOOS != "darwin" {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, "scutil", "--proxy").Output()
		if err != nil {
			return
		}
		sysProxy = parseScutilProxy(string(out))
		if sysProxy != "" {
			host := strings.TrimPrefix(sysProxy, "http://")
			if c, err := net.DialTimeout("tcp", host, 500*time.Millisecond); err == nil {
				_ = c.Close()
			} else {
				sysProxy = ""
			}
		}
	})
	return sysProxy
}

func parseScutilProxy(out string) string {
	kv := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		k, v, ok := strings.Cut(line, ":")
		if ok {
			kv[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	for _, p := range []string{"HTTPS", "HTTP"} {
		if kv[p+"Enable"] == "1" && kv[p+"Proxy"] != "" && kv[p+"Port"] != "" {
			return "http://" + net.JoinHostPort(kv[p+"Proxy"], kv[p+"Port"])
		}
	}
	return ""
}

// installEnv is the environment for network installs (pip, venv, brew).
func installEnv() []string {
	env := append(os.Environ(), "PIP_DISABLE_PIP_VERSION_CHECK=1")
	if p := systemProxyURL(); p != "" {
		env = append(env, "HTTPS_PROXY="+p, "HTTP_PROXY="+p, "https_proxy="+p, "http_proxy="+p, "NO_PROXY=127.0.0.1,localhost,::1")
	}
	return env
}

// systemProxyFn is an indirection over systemProxyURL so tests can inject a
// proxy without copying the sync.Once cache.
var systemProxyFn = systemProxyURL

// installHTTPClient follows the proxy environment, else the system proxy.
// Loopback targets always go direct: unlike ProxyFromEnvironment, a fixed
// ProxyURL has no loopback exemption, so without this a desktop proxy app
// would intercept local test servers and daemons (HTTP 502).
func installHTTPClient() *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	if p := systemProxyFn(); p != "" {
		if u, err := url.Parse(p); err == nil {
			tr.Proxy = func(req *http.Request) (*url.URL, error) {
				switch req.URL.Hostname() {
				case "127.0.0.1", "::1", "localhost":
					return nil, nil
				}
				return u, nil
			}
		}
	}
	return &http.Client{Transport: tr}
}

// ---------- step 2: daemon ----------

func (s *Server) setDomainFactoryConfig(enabled bool, bin string) error {
	s.pipeSetup.cfgMu.Lock()
	defer s.pipeSetup.cfgMu.Unlock()
	if s.cfg.DomainFactory.Enabled == enabled && (bin == "" || s.cfg.DomainFactory.Binary == bin) {
		return nil
	}
	s.cfg.DomainFactory.Enabled = enabled
	if bin != "" {
		s.cfg.DomainFactory.Binary = bin
	}
	if strings.TrimSpace(s.cfg.DomainFactory.SocketPath) == "" {
		s.cfg.DomainFactory.SocketPath = DefaultDomainFactorySocket()
	}
	return s.cfg.Save(s.cfgDir)
}

func domainFactoryPidFile() string {
	return filepath.Join(domainFactoryHome(), "logs", "domain-factory.pid")
}
func domainFactoryLogFile() string {
	return filepath.Join(domainFactoryHome(), "logs", "domain-factory.log")
}

// spawnDomainFactory starts the daemon detached and waits for its socket.
func (s *Server) spawnDomainFactory(bin string) error {
	if s.domainFactoryDaemonRunning() {
		return nil
	}
	home := domainFactoryHome()
	if err := os.MkdirAll(filepath.Join(home, "logs"), 0o755); err != nil {
		return err
	}
	sock := domainFactorySocketPath(s.cfg)
	// A stale socket file from a crashed daemon blocks the new listener.
	if _, err := os.Stat(sock); err == nil {
		if c, err := net.DialTimeout("unix", sock, 300*time.Millisecond); err == nil {
			_ = c.Close()
			return nil
		}
		_ = os.Remove(sock)
	}
	lf, err := os.OpenFile(domainFactoryLogFile(), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	defer lf.Close()
	start, _ := lf.Seek(0, io.SeekEnd)
	cmd := exec.Command(bin, "-dir", home, "-socket", sock, "-studio-sock", studioSocketPath())
	env := append(os.Environ(), "no_proxy=127.0.0.1,localhost,::1", "NO_PROXY=127.0.0.1,localhost,::1")
	if sc := filepath.Join(filepath.Dir(filepath.Dir(bin)), "sidecar", "channel-bridge", "main.py"); fileExists(sc) {
		env = append(env, "FUSION_DOMAIN_FACTORY_SIDECAR_SCRIPT="+sc)
	}
	if py := venvBin(s.managedVenvDir(), "python"); isExecutable(py) && os.Getenv("FUSION_DOMAIN_FACTORY_SIDECAR_PYTHON") == "" {
		env = append(env, "FUSION_DOMAIN_FACTORY_SIDECAR_PYTHON="+py)
	}
	cmd.Env = env
	cmd.Stdout, cmd.Stderr = lf, lf
	detachProcess(cmd)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start %s: %w", bin, err)
	}
	_ = os.WriteFile(domainFactoryPidFile(), []byte(strconv.Itoa(cmd.Process.Pid)+"\n"), 0o644)
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	deadline := time.After(20 * time.Second)
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case err := <-exited:
			_ = os.Remove(domainFactoryPidFile())
			return fmt.Errorf("daemon exited during start (%v): %s", err, logTailFrom(domainFactoryLogFile(), start))
		case <-deadline:
			return fmt.Errorf("daemon socket did not answer within 20s: %s", logTailFrom(domainFactoryLogFile(), start))
		case <-tick.C:
			if s.domainFactoryDaemonRunning() {
				return nil
			}
		}
	}
}

// startDomainFactoryDaemon starts the daemon by whatever means this machine has:
// a resolved binary first, the legacy checkout lifecycle script second.
func (s *Server) startDomainFactoryDaemon() error {
	if s.domainFactoryDaemonRunning() {
		return nil
	}
	if bin, _ := s.resolveDomainFactoryBinary(); bin != "" {
		return s.spawnDomainFactory(bin)
	}
	script := s.domainFactoryStartScript()
	if _, err := os.Stat(script); err != nil {
		return errEngineMissing
	}
	out, err := domainFactoryRunLifecycle(script, "start")
	if err != nil {
		return errors.New(lifecycleFailure("start", err, out))
	}
	for i := 0; i < 40; i++ {
		if s.domainFactoryDaemonRunning() {
			return nil
		}
		time.Sleep(250 * time.Millisecond)
	}
	return errors.New("start script exited 0 but the daemon socket never answered")
}

var errEngineMissing = errors.New("domain-factory engine is not installed")

// stopDomainFactoryDaemon signals the pid recorded by either start path.
func (s *Server) stopDomainFactoryDaemon() error {
	if !s.domainFactoryDaemonRunning() {
		return nil
	}
	raw, err := os.ReadFile(domainFactoryPidFile())
	if err != nil {
		script := s.domainFactoryStartScript()
		if _, serr := os.Stat(script); serr == nil {
			if out, err := domainFactoryRunLifecycle(script, "stop"); err != nil {
				return errors.New(lifecycleFailure("stop", err, out))
			}
			return nil
		}
		return fmt.Errorf("daemon pid file not found (%s)", domainFactoryPidFile())
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(string(raw)))
	if pid <= 1 {
		return fmt.Errorf("bad pid file")
	}
	p, err := os.FindProcess(pid)
	if err != nil {
		return err
	}
	// The pid file may hold a launcher wrapper (the pip-installed engine is a
	// python shim that runs the Go daemon as a child) rather than the daemon
	// itself. Signalling only that pid left the daemon orphaned and still
	// serving, so an engine upgrade never took effect. Signal the whole
	// process group the daemon was started in (detachProcess -> setsid).
	_ = p.Signal(syscall.SIGTERM)
	signalProcessGroup(pid, syscall.SIGTERM)
	for i := 0; i < 40; i++ {
		if !s.domainFactoryDaemonRunning() {
			_ = os.Remove(domainFactoryPidFile())
			return nil
		}
		time.Sleep(250 * time.Millisecond)
	}
	_ = p.Kill()
	signalProcessGroup(pid, syscall.SIGKILL)
	time.Sleep(300 * time.Millisecond)
	if s.domainFactoryDaemonRunning() {
		return errors.New("daemon still answers after kill")
	}
	_ = os.Remove(domainFactoryPidFile())
	return nil
}

// ---------- step 3: agent-studio ----------

func (s *Server) studioPythonWithRuntime() string {
	cands := append([]string{venvBin(s.managedVenvDir(), "python")}, studioPythonCandidates(studioDir())...)
	for _, py := range cands {
		if strings.Contains(py, string(os.PathSeparator)) && !isExecutable(py) {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		err := exec.CommandContext(ctx, py, "-c", "import agent_runtime").Run()
		cancel()
		if err == nil {
			return py
		}
	}
	return ""
}

func (s *Server) ensureStudio(ctx context.Context, st *pipelineSetupState) error {
	st.procMu.Lock()
	defer st.procMu.Unlock()
	if studioDaemonRunning() {
		st.logf("agent-studio already answering on %s", studioSocketPath())
		return nil
	}
	py := s.studioPythonWithRuntime()
	if py == "" {
		st.setStep("studio", "running", "安装执行团队服务（首次约 1～3 分钟）")
		vpy, err := s.ensureManagedVenv(ctx, st)
		if err != nil {
			if errors.Is(err, errNoPython) {
				return humanErr("需要 Python 3.11 或更高版本：请先安装 Python 3.12（python.org 或 Homebrew），再点重试", err)
			}
			return humanErr("创建 Python 环境失败", err)
		}
		if err := pipInstall(ctx, st, vpy, "-U", "fusion-agent-studio"); err != nil {
			return humanErr("安装执行团队服务失败，请检查网络后重试", err)
		}
		py = vpy
	}
	modelEnv, err := s.studioModelEnv()
	if err != nil {
		return humanErr("执行团队还没有可用的模型：先在 Setup 页接入 fusion-gateway 并添加模型，再点重试", err)
	}
	st.setStep("studio", "running", "启动执行团队服务")
	if err := spawnStudio(py, modelEnv); err != nil {
		return humanErr("执行团队服务启动失败", err)
	}
	return nil
}

var errNoLocalGateway = errors.New("no enabled loopback model provider with a key")

// studioGatewayProvider returns the first enabled loopback provider (with a
// configured key id or gateway type) that agent-studio uses for model calls.
func (s *Server) studioGatewayProvider() *config.Provider {
	if s.cfg == nil {
		return nil
	}
	for i := range s.cfg.Provider {
		p := &s.cfg.Provider[i]
		if !p.Enabled {
			continue
		}
		if p.Type != config.ProviderGateway && strings.TrimSpace(p.APIKeyID) == "" {
			continue
		}
		u, err := url.Parse(strings.TrimSpace(modelBaseURL(p)))
		if err != nil || u.Host == "" {
			continue
		}
		if ip := net.ParseIP(u.Hostname()); strings.EqualFold(u.Hostname(), "localhost") || (ip != nil && ip.IsLoopback()) {
			return p
		}
	}
	return nil
}

// probeStudioMemberModel checks whether the installed agent-studio runtime
// supports per-member model pins (dahai80/fusion-agent-studio#849). Overridden
// in tests to avoid spawning python.
var probeStudioMemberModel = func(py string) bool {
	if py == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := exec.CommandContext(ctx, py, "-c",
		"import agent_runtime.dispatchers.teams as t; raise SystemExit(0 if hasattr(t, 'member_model') else 1)").Run()
	return err == nil
}

// studioSupportsMemberModel caches probeStudioMemberModel for 30s so repeated
// TeamEditor loads do not fork python on every request.
func (s *Server) studioSupportsMemberModel() bool {
	st := &s.pipeSetup
	st.mu.Lock()
	if !st.studioModelCheckedAt.IsZero() && time.Since(st.studioModelCheckedAt) < 30*time.Second {
		v := st.studioModelSupported
		st.mu.Unlock()
		return v
	}
	st.mu.Unlock()

	ok := probeStudioMemberModel(s.studioPythonWithRuntime())

	st.mu.Lock()
	st.studioModelCheckedAt = time.Now()
	st.studioModelSupported = ok
	st.mu.Unlock()
	return ok
}

// studioModelEnv is what agent-studio needs to reach a model: it calls the
// fusion-gateway at FUSION_GATEWAY_URL with FUSION_GATEWAY_API_KEY and
// discovers the served model from /v1/models. The console already has that
// gateway as a provider (the first-run onboarding sets it up), so hand over
// the first enabled loopback provider and its keychain key — via the child
// environment only, never written to disk. A loopback endpoint also satisfies
// agent-studio's local-only privacy check.
func (s *Server) studioModelEnv() ([]string, error) {
	if os.Getenv("FUSION_GATEWAY_API_KEY") != "" {
		return nil, nil // the operator configured agent-studio explicitly
	}
	if s.cfg == nil {
		return nil, errNoLocalGateway
	}
	for _, p := range s.cfg.Provider {
		if !p.Enabled || strings.TrimSpace(p.APIKeyID) == "" {
			continue
		}
		u, err := url.Parse(strings.TrimSpace(p.BaseURL))
		if err != nil || u.Host == "" {
			continue
		}
		if ip := net.ParseIP(u.Hostname()); !(strings.EqualFold(u.Hostname(), "localhost") || (ip != nil && ip.IsLoopback())) {
			continue
		}
		key, err := config.GetAPIKey(p.APIKeyID)
		if err != nil || strings.TrimSpace(key) == "" {
			continue
		}
		base := strings.TrimRight(strings.TrimSpace(p.BaseURL), "/")
		if !strings.HasSuffix(base, "/v1") {
			base += "/v1"
		}
		return []string{"FUSION_GATEWAY_URL=" + base, "FUSION_GATEWAY_API_KEY=" + key, "FUSION_CLIENT_KEY=" + key}, nil
	}
	return nil, errNoLocalGateway
}

func studioLogFile() string {
	return filepath.Join(os.Getenv("HOME"), ".fusion-agent-studio", "daemon-stdout.log")
}

func spawnStudio(py string, extraEnv []string) error {
	if err := os.MkdirAll(filepath.Dir(studioLogFile()), 0o755); err != nil {
		return err
	}
	lf, err := os.OpenFile(studioLogFile(), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	defer lf.Close()
	start, _ := lf.Seek(0, io.SeekEnd)
	// A daemon whose socket was replaced by an earlier doomed start still
	// holds the TCP ports; stop it (agent-studio only) so this start can bind.
	if pid, err := reclaimStrandedStudio(); err != nil {
		log.Printf("server: agent-studio reclaim skipped: %v", err)
	} else if pid != 0 {
		log.Printf("server: stopped stranded agent-studio pid=%d (socket gone, HTTP port still held)", pid)
	}
	cmd := exec.Command(py, "-m", "agent_runtime.daemon_server")
	cmd.Env = append(append(os.Environ(), "no_proxy=127.0.0.1,localhost,::1", "NO_PROXY=127.0.0.1,localhost,::1"), extraEnv...)
	// agent-studio picks its socket as $FUSION_SOCKET_DIR/fusion-studio.sock
	// (default /tmp); keep it on the path the console and domain-factory dial.
	if sp := studioSocketPath(); sp != "/tmp/fusion-studio.sock" && filepath.Base(sp) == "fusion-studio.sock" {
		cmd.Env = append(cmd.Env, "FUSION_SOCKET_DIR="+filepath.Dir(sp))
	}
	cmd.Stdout, cmd.Stderr = lf, lf
	detachProcess(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	deadline := time.After(45 * time.Second)
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case err := <-exited:
			return studioStartError(fmt.Errorf("agent-studio exited during start (%v): %s", err, logTailFrom(studioLogFile(), start)))
		case <-deadline:
			return studioStartError(fmt.Errorf("agent-studio socket %s did not answer within 45s: %s", studioSocketPath(), logTailFrom(studioLogFile(), start)))
		case <-tick.C:
			if studioDaemonRunning() {
				// The socket comes up before the HTTP listeners bind; a port
				// clash kills the process a moment later. Hold briefly so a
				// doomed start is reported here, not as a later sync error.
				select {
				case err := <-exited:
					return studioStartError(fmt.Errorf("agent-studio exited right after start (%v): %s", err, logTailFrom(studioLogFile(), start)))
				case <-time.After(3 * time.Second):
					return nil
				}
			}
		}
	}
}

// studioStartError maps the known start failures to an actionable message.
func studioStartError(err error) error {
	if strings.Contains(err.Error(), "address already in use") {
		if holder := studioPortHolder(); holder != "" {
			return humanErr("执行团队服务的端口（11433/11442/11457）被占用："+holder+"，关掉它后点重试", err)
		}
		return humanErr("执行团队服务的端口（11433/11442/11457）被占用，可能已有另一个 agent-studio 在运行：关掉它后点重试", err)
	}
	return err
}

// ---------- the job ----------

type humanError struct {
	msg string
	raw error
}

func (e *humanError) Error() string {
	if e.raw == nil {
		return e.msg
	}
	return e.msg + ": " + e.raw.Error()
}

func humanErr(msg string, raw error) error { return &humanError{msg: msg, raw: raw} }

func (s *Server) runPipelineSetup() {
	st := &s.pipeSetup
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	fail := func(step string, def string, err error) {
		msg, raw := def, err.Error()
		var he *humanError
		if errors.As(err, &he) {
			msg = he.msg
			if he.raw != nil {
				raw = he.raw.Error()
			} else {
				raw = ""
			}
		}
		st.setStep(step, "error", msg)
		st.mu.Lock()
		st.errMsg, st.errRaw, st.running, st.finished = msg, tail(raw, 1500), false, time.Now()
		st.mu.Unlock()
		st.logf("step %s failed: %v", step, err)
	}

	st.setStep("engine", "running", "")
	oldBin := ""
	if s.cfg != nil {
		oldBin = expandSocketPath(strings.TrimSpace(s.cfg.DomainFactory.Binary))
	}
	bin, err := s.ensureDomainFactoryEngine(ctx, st)
	if err != nil {
		fail("engine", "准备引擎失败", err)
		return
	}
	st.setStep("engine", "done", "v"+domainFactoryVersionOf(bin))

	st.setStep("daemon", "running", "")
	if err := s.setDomainFactoryConfig(true, bin); err != nil {
		fail("daemon", "写入 console 配置失败", err)
		return
	}
	st.mu.Lock()
	st.userStopped = false
	st.mu.Unlock()
	st.procMu.Lock()
	// When ensureDomainFactoryEngine installed a newer binary than the running
	// daemon was started from, restart the daemon so the upgrade takes effect.
	if oldBin != "" && oldBin != bin && s.domainFactoryDaemonRunning() {
		st.logf("upgrading daemon binary: %s -> %s", oldBin, bin)
		if serr := s.stopDomainFactoryDaemon(); serr != nil {
			st.logf("stop old daemon before upgrade: %v", serr)
		}
	}
	err = s.startDomainFactoryDaemon()
	st.procMu.Unlock()
	if err != nil {
		fail("daemon", "控制面启动失败", err)
		return
	}
	st.setStep("daemon", "done", "")

	st.setStep("studio", "running", "")
	if err := s.ensureStudio(ctx, st); err != nil {
		fail("studio", "执行团队服务启动失败", err)
		return
	}
	st.setStep("studio", "done", "")

	st.setStep("team", "running", "")
	var sync map[string]any
	var syncErr error
	for attempt := 0; attempt < 3; attempt++ {
		if syncErr = s.domainFactory.call("team.sync", nil, &sync); syncErr == nil {
			break
		}
		time.Sleep(time.Duration(attempt+1) * time.Second)
	}
	if syncErr != nil {
		fail("team", "角色团队注册失败", syncErr)
		return
	}
	detail := ""
	if p, _ := sync["pending"].(string); p != "" {
		detail = "有任务在运行，空闲后自动生效"
	}
	st.setStep("team", "done", detail)
	st.mu.Lock()
	st.running, st.errMsg, st.errRaw, st.finished = false, "", "", time.Now()
	st.mu.Unlock()
	st.logf("setup complete")
	s.startPipelineSupervisor()
}

type pipelineBootstrapOut struct {
	Access        pipelineAccessOut   `json:"access"`
	Running       bool                `json:"running"`
	Steps         []pipelineSetupStep `json:"steps"`
	Error         string              `json:"error,omitempty"`
	ErrorDetail   string              `json:"error_detail,omitempty"`
	Logs          []string            `json:"logs,omitempty"`
	Enabled       bool                `json:"enabled"`
	EngineVersion string              `json:"engine_version,omitempty"`
	DaemonRunning bool                `json:"daemon_running"`
	StudioRunning bool                `json:"studio_running"`
	Ready         bool                `json:"ready"`
}

func (s *Server) pipelineSetupSnapshot() pipelineBootstrapOut {
	st := &s.pipeSetup
	out := pipelineBootstrapOut{
		Access:        s.pipelineAccess(),
		Enabled:       s.domainFactoryEnabled(),
		DaemonRunning: s.domainFactoryDaemonRunning(),
		StudioRunning: studioDaemonRunning(),
	}
	st.mu.Lock()
	out.Running = st.running
	out.Steps = append([]pipelineSetupStep(nil), st.steps...)
	out.Error, out.ErrorDetail = st.errMsg, st.errRaw
	if n := len(st.logs); n > 0 {
		out.Logs = append([]string(nil), st.logs[max(0, n-40):]...)
	}
	st.mu.Unlock()
	if len(out.Steps) == 0 {
		out.Steps = newSetupSteps()
		if out.DaemonRunning {
			out.Steps[0].Status, out.Steps[1].Status = "done", "done"
		}
		if out.StudioRunning {
			out.Steps[2].Status = "done"
		}
	}
	if bin, v := s.resolveDomainFactoryBinary(); bin != "" {
		out.EngineVersion = v
	}
	out.Ready = out.Enabled && out.DaemonRunning && out.StudioRunning && !out.Running && out.Error == ""
	return out
}

func (s *Server) handlePipelineSetupGet(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.pipelineSetupSnapshot())
}

// handlePipelineSetupStart kicks the job; a second click while it runs is a
// no-op that returns the live snapshot.
func (s *Server) handlePipelineSetupStart(w http.ResponseWriter, r *http.Request) {
	st := &s.pipeSetup
	st.mu.Lock()
	if !st.running {
		st.running = true
		st.steps = newSetupSteps()
		st.errMsg, st.errRaw = "", ""
		st.logs = nil
		go s.runPipelineSetup()
	}
	st.mu.Unlock()
	writeJSON(w, http.StatusAccepted, s.pipelineSetupSnapshot())
}

// ---------- supervisor ----------

// StartPipelineSupervisor is called by the serving entrypoint (not by tests
// or the MCP sidecar): it brings an already set-up pipeline back after a
// reboot or crash and keeps it up.
func (s *Server) StartPipelineSupervisor() { s.startPipelineSupervisor() }

func (s *Server) startPipelineSupervisor() {
	s.pipeSetup.superOnce.Do(func() {
		go func() {
			time.Sleep(3 * time.Second)
			for {
				s.pipelineSelfHeal()
				time.Sleep(90 * time.Second)
			}
		}()
	})
}

func (s *Server) pipelineSelfHeal() {
	if !s.domainFactoryEnabled() || !s.pipelineAllowed() {
		return
	}
	st := &s.pipeSetup
	st.mu.Lock()
	skip := st.running || st.userStopped
	st.mu.Unlock()
	if skip {
		return
	}
	st.procMu.Lock()
	defer st.procMu.Unlock()
	if !studioDaemonRunning() {
		// Without a model the studio would start but every run would fail:
		// leave it down so the status shows the real problem.
		if modelEnv, merr := s.studioModelEnv(); merr != nil {
			log.Printf("server: pipeline supervisor: agent-studio not restarted: %v", merr)
		} else if py := s.studioPythonWithRuntime(); py != "" {
			if err := spawnStudio(py, modelEnv); err != nil {
				log.Printf("server: pipeline supervisor: agent-studio restart failed: %v", err)
			} else {
				log.Printf("server: pipeline supervisor: agent-studio restarted")
			}
		}
	}
	if !s.domainFactoryDaemonRunning() {
		err := s.startDomainFactoryDaemon()
		switch {
		case err == nil:
			log.Printf("server: pipeline supervisor: daemon restarted")
		case errors.Is(err, errEngineMissing):
			// A console update can raise domainFactoryPinnedVersion while the old
			// daemon keeps running; after the next reboot nothing satisfies the
			// pin and the pipeline stays down silently. If the pipeline was set
			// up before, rerun setup (same as the user's retry) to install it.
			prev := ""
			if s.cfg != nil {
				prev = strings.TrimSpace(s.cfg.DomainFactory.Binary)
			}
			st.mu.Lock()
			due := engineReinstallDue(prev, st.autoReinstallAt, time.Now())
			if due && !st.running {
				st.autoReinstallAt = time.Now()
				st.running = true
				st.steps = newSetupSteps()
				st.errMsg, st.errRaw = "", ""
				st.logs = nil
				go s.runPipelineSetup()
			} else {
				due = false
			}
			st.mu.Unlock()
			if due {
				log.Printf("server: pipeline supervisor: engine %s not installed (was %s), rerunning setup", domainFactoryPinnedVersion, prev)
			}
		default:
			log.Printf("server: pipeline supervisor: daemon restart failed: %v", err)
		}
	} else if prev, running := s.staleEngineVersion(); running != "" && s.pipelineRunsIdle() {
		// A console update raised domainFactoryPinnedVersion but the old daemon is
		// still answering, so nothing above fires and the new engine never
		// takes over until a reboot. Rerun setup while no stage is running: it
		// downloads the pinned engine first, then swaps the daemon in seconds.
		st.mu.Lock()
		due := engineReinstallDue(prev, st.autoReinstallAt, time.Now())
		if due && !st.running {
			st.autoReinstallAt = time.Now()
			st.running = true
			st.steps = newSetupSteps()
			st.errMsg, st.errRaw = "", ""
			st.logs = nil
			go s.runPipelineSetup()
		} else {
			due = false
		}
		st.mu.Unlock()
		if due {
			log.Printf("server: pipeline supervisor: running engine v%s is older than pinned %s, upgrading", running, domainFactoryPinnedVersion)
		}
	}
}

// staleEngineVersion reports the binary the running daemon was set up from
// and its version when that version is below the pinned one ("" otherwise).
func (s *Server) staleEngineVersion() (string, string) {
	if s.cfg == nil {
		return "", ""
	}
	prev := strings.TrimSpace(s.cfg.DomainFactory.Binary)
	if prev == "" {
		return "", ""
	}
	v := domainFactoryVersionOf(expandSocketPath(prev))
	if !engineOlderThanPin(v) {
		return prev, ""
	}
	return prev, v
}

// engineOlderThanPin is true only for a known version below the pin; an
// unreadable version is left alone rather than triggering a reinstall loop.
func engineOlderThanPin(v string) bool {
	return v != "" && !versionAtLeast(v, domainFactoryPinnedVersion)
}

// pipelineRunsIdle reports whether the daemon has no stage run in flight, so
// restarting it cannot cut a member off mid-run. Errors count as busy.
func (s *Server) pipelineRunsIdle() bool {
	res, err := s.domainFactory.runList("")
	return err == nil && runsIdle(res.Runs)
}

func runsIdle(runs []runRow) bool {
	for _, r := range runs {
		if r.Status == "running" {
			return false
		}
	}
	return true
}

// engineAutoReinstallEvery throttles supervisor-initiated setup so a failing
// download is retried at most twice an hour, not every tick.
const engineAutoReinstallEvery = 30 * time.Minute

// engineReinstallDue reports whether the supervisor should rerun setup for a
// missing pinned engine: only when a previous setup recorded a binary (a fresh
// install stays a manual choice) and the last automatic attempt is old enough.
func engineReinstallDue(prevBin string, last, now time.Time) bool {
	return prevBin != "" && (last.IsZero() || now.Sub(last) >= engineAutoReinstallEvery)
}

// ---------- helpers ----------

func runCapture(ctx context.Context, timeout time.Duration, dir, name string, args ...string) (string, error) {
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(cctx, name, args...)
	cmd.Dir = dir
	cmd.Env = installEnv()
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func tail(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	return "…" + s[len(s)-n:]
}

// logTailFrom returns the last lines a process wrote after offset.
func logTailFrom(path string, offset int64) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return ""
	}
	var lines []string
	sc := bufio.NewScanner(io.LimitReader(f, 1<<20))
	for sc.Scan() {
		lines = append(lines, sc.Text())
		if len(lines) > 12 {
			lines = lines[1:]
		}
	}
	return tail(strings.Join(lines, "\n"), 1200)
}
