package server

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"syscall"
	"time"
)

// A failed agent-studio restart can strand the daemon that is still running:
// the new process binds the UDS path first (replacing the old daemon's socket
// file), then exits on the TCP ports the old daemon still holds. The old
// daemon keeps serving 11442/11457 but nothing can reach it over the socket,
// so every supervisor tick spawns another doomed copy and the Pipeline page
// reports the team service as down with a port clash (observed for four days
// on one host: ~7k "address already in use" exits).

// studioHTTPPort is agent-studio's FastAPI port; its /health answers even
// when the UDS socket file has been replaced.
const studioHTTPPort = 11442

// studioPorts are every TCP port agent-studio binds (WS, HTTP, cluster).
var studioPorts = []int{11433, 11442, 11457}

var studioHTTPHealthURL = fmt.Sprintf("http://127.0.0.1:%d/health", studioHTTPPort)

// studioSocketRefused reports whether the UDS has definitively no listener:
// the file is missing or the connection is refused. A dial that merely timed
// out (a busy daemon) is not refused and must never be treated as dead.
func studioSocketRefused(path string) bool {
	conn, err := net.DialTimeout("unix", path, time.Second)
	if err == nil {
		_ = conn.Close()
		return false
	}
	return errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ENOENT)
}

// isAgentStudioCommand matches the daemon's process title (setproctitle sets
// "fusion-agent-studio daemon") or its module entry point.
func isAgentStudioCommand(cmdline string) bool {
	return strings.Contains(cmdline, "fusion-agent-studio") || strings.Contains(cmdline, "agent_runtime.daemon_server")
}

func studioHTTPHealthy() bool {
	c := &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{Proxy: nil}}
	resp, err := c.Get(studioHTTPHealthURL)
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

// reclaimStrandedStudio stops an agent-studio daemon that still serves its
// HTTP port while its socket is refused, so the next spawn can bind. Only a
// process whose command line is agent-studio's is signalled; any other holder
// of the port is left alone. Returns the stopped pid, or 0 when nothing was
// stranded.
func reclaimStrandedStudio() (int, error) {
	if !studioSocketRefused(studioSocketPath()) || !studioHTTPHealthy() {
		return 0, nil
	}
	pid, cmdline, err := tcpListenerProcess(studioHTTPPort)
	if err != nil || pid == 0 {
		return 0, err
	}
	if !isAgentStudioCommand(cmdline) {
		return 0, fmt.Errorf("port %d is held by %q (pid %d), not agent-studio", studioHTTPPort, cmdline, pid)
	}
	if err := terminateProcess(pid, 10*time.Second); err != nil {
		return pid, fmt.Errorf("stop stranded agent-studio pid %d: %w", pid, err)
	}
	return pid, nil
}

// studioPortHolder names the first process listening on an agent-studio port,
// for the port-clash message ("" when none is found or lookup is unsupported).
func studioPortHolder() string {
	for _, port := range studioPorts {
		pid, cmdline, err := tcpListenerProcess(port)
		if err != nil || pid == 0 {
			continue
		}
		name := strings.TrimSpace(cmdline)
		if len(name) > 60 {
			name = name[:60] + "…"
		}
		return fmt.Sprintf("%d 端口当前由 %s（PID %d）占用", port, name, pid)
	}
	return ""
}
