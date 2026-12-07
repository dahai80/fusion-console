//go:build !windows

package server

import (
	"net"
	"os"
	"path/filepath"
	"testing"
)

func TestIsAgentStudioCommand(t *testing.T) {
	cases := map[string]bool{
		"fusion-agent-studio daemon":                                     true,
		"/x/pyenv/bin/python -m agent_runtime.daemon_server":             true,
		"/Users/me/fusion/fusion-gateway/fusion-gateway --config c.yaml": false,
		"python3 -m http.server 11442":                                   false,
		"":                                                               false,
	}
	for cmd, want := range cases {
		if got := isAgentStudioCommand(cmd); got != want {
			t.Errorf("isAgentStudioCommand(%q) = %v, want %v", cmd, got, want)
		}
	}
}

func TestStudioSocketRefused(t *testing.T) {
	// macOS caps UDS paths at 104 bytes; t.TempDir() can exceed that.
	dir, err := os.MkdirTemp("/tmp", "fcsr")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	sock := filepath.Join(dir, "s.sock")

	if !studioSocketRefused(sock) {
		t.Fatal("missing socket file must count as refused")
	}

	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	if studioSocketRefused(sock) {
		t.Fatal("listening socket must not count as refused")
	}

	// A socket file left behind with no listener (what a doomed restart
	// leaves) is refused.
	ln.(*net.UnixListener).SetUnlinkOnClose(false)
	_ = ln.Close()
	if _, err := os.Stat(sock); err != nil {
		t.Fatalf("stale socket file should remain: %v", err)
	}
	if !studioSocketRefused(sock) {
		t.Fatal("stale socket file without a listener must count as refused")
	}
}

func TestTCPListenerProcessFindsSelf(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port
	pid, _, err := tcpListenerProcess(port)
	if err != nil || pid == 0 {
		t.Skipf("listener lookup unavailable here (pid=%d err=%v)", pid, err)
	}
	if pid != os.Getpid() {
		t.Fatalf("listener pid = %d, want %d", pid, os.Getpid())
	}
}
