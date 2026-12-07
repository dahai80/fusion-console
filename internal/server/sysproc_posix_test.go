//go:build !windows

package server

import (
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A detached launcher whose child keeps running after the launcher itself is
// gone must still be reachable through its process group.
func TestSignalProcessGroupReachesChild(t *testing.T) {
	cmd := exec.Command("sh", "-c", "sleep 30 & echo $!; wait")
	detachProcess(cmd)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 32)
	n, _ := out.Read(buf)
	child, err := strconv.Atoi(strings.TrimSpace(string(buf[:n])))
	if err != nil {
		t.Fatalf("child pid: %v (%q)", err, buf[:n])
	}
	// Kill only the launcher, as the old stop path effectively did.
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	if syscall.Kill(child, 0) != nil {
		t.Skip("child exited with its launcher on this platform")
	}

	signalProcessGroup(cmd.Process.Pid, syscall.SIGTERM)
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if syscall.Kill(child, 0) != nil {
			return
		}
	}
	_ = syscall.Kill(child, syscall.SIGKILL)
	t.Fatalf("child %d still alive after group SIGTERM", child)
}
