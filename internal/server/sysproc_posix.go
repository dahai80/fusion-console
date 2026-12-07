//go:build !windows

package server

import (
	"os/exec"
	"syscall"
)

// detachProcess puts the child in its own process group so it survives the
// console exiting (posix: setsid).
func detachProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}

// signalProcessGroup signals every process in the group led by pid. Daemons
// started with detachProcess lead their own group, so this also reaches
// children a launcher wrapper forked (the pid file records the wrapper, not
// the daemon it runs). ESRCH (no such group) is ignored.
func signalProcessGroup(pid int, sig syscall.Signal) {
	if pid > 1 {
		_ = syscall.Kill(-pid, sig)
	}
}
