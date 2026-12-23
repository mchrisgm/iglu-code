//go:build !windows

package main

import (
	osexec "os/exec"
	"syscall"
)

const cacheDir = "/run/iglu/data" // in tmpfs

// become finds name on PATH and runs it in place of iglu-data, as the
// person, with the argument list as given.
func become(name string, argv, env []string) error {
	path, err := osexec.LookPath(name)
	if err != nil {
		return err
	}
	return syscall.Exec(path, argv, env) //nolint:gosec // G204: the command the person typed, as them, without a shell
}
