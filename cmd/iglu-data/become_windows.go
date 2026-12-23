package main

import (
	"errors"
	"os"
	"os/exec"
	"os/signal"
)

const cacheDir = ""

// become finds name on PATH, runs it as the person with the argument list as
// given, and ends as it did: a program cannot take another's place on Windows.
func become(name string, argv, env []string) error {
	cmd := exec.Command(name, argv[1:]...) //nolint:gosec // G204: the command the person typed, as them, without a shell
	cmd.Env, cmd.Stdin, cmd.Stdout, cmd.Stderr = env, os.Stdin, os.Stdout, os.Stderr
	signal.Ignore(os.Interrupt) // Ctrl+C is for the command, which shares the console
	err := cmd.Run()
	var ended *exec.ExitError
	if errors.As(err, &ended) {
		os.Exit(ended.ExitCode())
	}
	return err
}
