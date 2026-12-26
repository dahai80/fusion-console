//go:build !windows

package server

import (
	"os"

	"golang.org/x/sys/unix"
)

func lockBusinessOwnershipPlatformFile(file *os.File) error {
	return unix.Flock(int(file.Fd()), unix.LOCK_EX)
}

func unlockBusinessOwnershipPlatformFile(file *os.File) error {
	return unix.Flock(int(file.Fd()), unix.LOCK_UN)
}
