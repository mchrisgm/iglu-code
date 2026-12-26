package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/home"
)

// homePasscode runs "home passcode", for whoever forgot the passcode of an
// Iglu at home (extension spec §44.2). It reads the new one from stdin, so that
// it is in no list of processes and no shell history.
func homePasscode(ctx context.Context, getenv func(string) string, stdin io.Reader, stdout, stderr io.Writer) int {
	say := func(w io.Writer, format string, a ...any) { _, _ = fmt.Fprintf(w, format+"\n", a...) }
	pool, keys, code := connect(ctx, getenv, stderr, true)
	if code != 0 {
		return code
	}
	defer pool.Close()
	service := home.New(pool, keys)
	owner, err := service.Owner(ctx)
	if err == nil {
		say(stdout, "The new passcode for %s, at least 6 characters, then Enter:", owner.Name)
		var passcode string
		if passcode, err = readLine(stdin); err == nil {
			err = service.SetPasscode(ctx, passcode)
		}
	}
	if err != nil {
		say(stderr, "%v", err)
		return 1
	}
	host, _ := os.Hostname()
	if err := audit.New(pool, keys).Write(ctx, audit.Event{Action: "home.passcode", TargetType: "home", TargetID: owner.ID, Outcome: audit.Success,
		Details: map[string]any{"host": host, "passcode": true}}); err != nil {
		say(stderr, "The passcode is changed, but the audit log could not say so: %v", err)
		return 1
	}
	say(stdout, "The passcode is changed. Devices that are signed in stay signed in; Home settings can sign them out.")
	return 0
}

// readLine reads the first line of stdin, with or without Enter behind it.
func readLine(stdin io.Reader) (string, error) {
	line, err := bufio.NewReader(io.LimitReader(stdin, 1024)).ReadString('\n')
	if err != nil && line == "" {
		return "", err
	}
	return strings.TrimRight(line, "\r\n"), nil
}
