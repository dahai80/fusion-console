//go:build windows

package server

import (
	"errors"
	"time"
)

// tcpListenerProcess is unsupported on windows: stranded-daemon reclaim and
// the port-holder hint are posix-only.
func tcpListenerProcess(port int) (int, string, error) { return 0, "", nil }

func terminateProcess(pid int, grace time.Duration) error {
	return errors.New("terminating processes is not supported on windows")
}
