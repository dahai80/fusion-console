package agent

// Spec 5.3: a managed run's subprocess tree must die with the console —
// the child is its own process group leader (Setpgid) and kill() signals
// the whole group, so shells the agent spawns cannot survive as orphans.

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestLaunchChildIsProcessGroupLeader(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh not available")
	}
	h, _, err := launch(context.Background(), RunOpts{Task: "t"},
		"sh", []string{"-c", "sleep 30"}, false, func(map[string]any, *parseState) []Event { return nil })
	if err != nil {
		t.Fatal(err)
	}
	pid := h.cmd.Process.Pid
	deadline := time.Now().Add(5 * time.Second)
	for {
		if pgid, err := syscall.Getpgid(pid); err == nil {
			if pgid == pid {
				break // group leader: killing the group reaches spawned shells
			}
			t.Fatalf("child pgid = %d, want its own pid %d", pgid, pid)
		}
		if time.Now().After(deadline) {
			t.Fatal("child process never appeared")
		}
		time.Sleep(20 * time.Millisecond)
	}
	h.kill() // signals the whole group and reaps the child
	deadline = time.Now().Add(3 * time.Second)
	for {
		if err := syscall.Kill(pid, 0); errors.Is(err, syscall.ESRCH) {
			break // group leader is gone
		}
		if time.Now().After(deadline) {
			t.Fatal("kill did not terminate the process group promptly")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// The timeout/cancel path goes through exec.CommandContext's built-in Cancel
// (SIGKILL of the direct child only), not h.kill(). Spec 5.3 requires the
// whole group to die there too: shells the agent spawned must not survive
// as orphans when the run times out or the caller cancels.
func TestCancelTerminatesWholeProcessGroup(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh not available")
	}
	gcFile := filepath.Join(t.TempDir(), "gc.pid")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h, _, err := launch(ctx, RunOpts{Task: "t", Env: map[string]string{"GCFILE": gcFile}},
		"sh", []string{"-c", `sleep 30 & echo $! > "$GCFILE"; wait`}, false,
		func(map[string]any, *parseState) []Event { return nil })
	if err != nil {
		t.Fatal(err)
	}
	var gcPID int
	deadline := time.Now().Add(5 * time.Second)
	for {
		b, err := os.ReadFile(gcFile)
		if err == nil && strings.TrimSpace(string(b)) != "" {
			gcPID, err = strconv.Atoi(strings.TrimSpace(string(b)))
			if err != nil {
				t.Fatalf("bad gc pid file: %v", err)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("grandchild never started")
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel() // the timeout/cancel path under test
	deadline = time.Now().Add(3 * time.Second)
	for {
		if err := syscall.Kill(gcPID, 0); errors.Is(err, syscall.ESRCH) {
			break // the spawned shell died with the run
		}
		if time.Now().After(deadline) {
			t.Fatalf("grandchild %d survived run cancellation", gcPID)
		}
		time.Sleep(20 * time.Millisecond)
	}
	h.kill()
}
