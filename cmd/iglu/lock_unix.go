//go:build unix

package main

import (
	"os"

	"golang.org/x/sys/unix"
)

// lock waits until this process alone holds f. Closing f lets go of it.
func lock(f *os.File) error { return unix.Flock(int(f.Fd()), unix.LOCK_EX) } //nolint:gosec // G115: a file descriptor is a small number
