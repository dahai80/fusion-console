//go:build !windows

package server

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// tcpListenerProcess returns the pid and command line of the process listening
// on 127.0.0.1:<port>, or pid 0 when nothing listens.
func tcpListenerProcess(port int) (int, string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "lsof", "-nP", "-t", "-iTCP:"+strconv.Itoa(port), "-sTCP:LISTEN").Output()
	first := strings.TrimSpace(strings.SplitN(strings.TrimSpace(string(out)), "\n", 2)[0])
	if first == "" {
		// lsof exits 1 when nothing matches; that is "no listener", not an
		// error. A missing lsof or a timeout is.
		var exitErr *exec.ExitError
		if err != nil && (ctx.Err() != nil || !errors.As(err, &exitErr)) {
			return 0, "", err
		}
		return 0, "", nil
	}
	pid, err := strconv.Atoi(first)
	if err != nil {
		return 0, "", err
	}
	cmd, _ := exec.CommandContext(ctx, "ps", "-o", "command=", "-p", first).Output()
	return pid, strings.TrimSpace(string(cmd)), nil
}

// terminateProcess sends SIGTERM and waits up to grace for the process to
// exit, then SIGKILL.
func terminateProcess(pid int, grace time.Duration) error {
	p, err := os.FindProcess(pid)
	if err != nil {
		return err
	}
	if err := p.Signal(syscall.SIGTERM); err != nil {
		return err
	}
	for deadline := time.Now().Add(grace); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
		if p.Signal(syscall.Signal(0)) != nil {
			return nil
		}
	}
	return p.Signal(syscall.SIGKILL)
}
