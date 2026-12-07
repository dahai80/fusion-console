//go:build windows

package server

import (
	"os/exec"
	"syscall"
)

// detachProcess is a no-op on windows: the detached web server is started
// via its own service path there.
func detachProcess(cmd *exec.Cmd) {}

// signalProcessGroup is a no-op on windows (no posix process groups).
func signalProcessGroup(pid int, sig syscall.Signal) {}
