package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/home"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/roles"
)

// maxBreakGlassMinutes caps how long one enable lasts: an admin session lasts
// at most 4 hours (spec §4.1), and so does this.
const maxBreakGlassMinutes = 240

// breakGlass runs "breakglass setup|enable|disable" (spec §4). Only this
// host-side tool can switch the account on; each step is audited, and
// switching it on alerts every admin.
func breakGlass(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	say := func(w io.Writer, format string, a ...any) { _, _ = fmt.Fprintf(w, format+"\n", a...) }
	if len(args) == 0 {
		say(stderr, "breakglass needs setup, enable --minutes N or disable")
		return 2
	}
	flags := flag.NewFlagSet("breakglass "+args[0], flag.ContinueOnError)
	flags.SetOutput(stderr)
	minutes := 0
	if args[0] == "enable" {
		flags.IntVar(&minutes, "minutes", 60, fmt.Sprintf("how long the account stays on, at most %d", maxBreakGlassMinutes))
	}
	if err := flags.Parse(args[1:]); err != nil || flags.NArg() > 0 {
		return 2
	}
	if args[0] == "enable" && (minutes < 1 || minutes > maxBreakGlassMinutes) {
		say(stderr, "--minutes must be from 1 to %d", maxBreakGlassMinutes)
		return 2
	}
	if args[0] != "setup" && args[0] != "enable" && args[0] != "disable" {
		say(stderr, "breakglass needs setup, enable --minutes N or disable")
		return 2
	}

	pool, keys, code := connect(ctx, getenv, stderr, true)
	if code != 0 {
		return code
	}
	defer pool.Close()
	// This tool makes no sessions, so it never reads the timeouts.
	people := identity.New(pool, keys, func() (time.Duration, time.Duration) { return 0, 0 })
	if args[0] != "disable" {
		found, err := home.New(pool, keys).Installation(ctx)
		if err != nil {
			say(stderr, "%v", err)
			return 1
		}
		if found != nil && found.Home {
			say(stderr, "This Iglu is for one person at home, and nobody else signs in. iglu-admin home passcode sets a new passcode.")
			return 1
		}
	}
	host, _ := os.Hostname()
	event := audit.Event{Action: "break_glass." + args[0], TargetType: "user", Outcome: audit.Success, Details: map[string]any{"host": host}}

	switch args[0] {
	case "setup":
		secret, err := people.SetUpBreakGlass(ctx)
		if err != nil {
			say(stderr, "%v", err)
			return 1
		}
		now, _ := identity.TOTPCode(secret, time.Now())
		say(stdout, "The break-glass account is set up and switched off. Add it to an authenticator app now;\n"+
			"this secret is not shown again (run setup again to replace it):\n\n  otpauth://totp/Iglu:break-glass?secret=%s&issuer=Iglu\n\n"+
			"or type the key %s. The app should now show %s.", secret, secret, now)
	case "enable":
		password, until, err := people.EnableBreakGlass(ctx, time.Duration(minutes)*time.Minute)
		if errors.Is(err, identity.ErrNoBreakGlass) {
			say(stderr, "Run iglu-admin breakglass setup first.")
			return 1
		}
		if err != nil {
			say(stderr, "%v", err)
			return 1
		}
		event.Details["until"] = until.UTC().Format(time.RFC3339)
		say(stdout, "The break-glass account is on until %s.\nOne-time password: %s\n"+
			"Sign in at %s/break-glass with it and a code from the authenticator app. Every admin is being told.",
			until.Local().Format("15:04 MST"), password, getenv("IGLU_BASE_URL"))
	case "disable":
		if err := people.DisableBreakGlass(ctx); err != nil && !errors.Is(err, identity.ErrNoBreakGlass) {
			say(stderr, "%v", err)
			return 1
		}
		say(stdout, "The break-glass account is off, and its sessions have ended.")
	}
	// Before the audit write: a failed write must not leave the account on
	// with nobody told.
	if args[0] == "enable" {
		alertAdmins(ctx, pool, event.Details["until"].(string))
	}
	if id, err := people.BreakGlassUser(ctx); err == nil {
		event.TargetID = id
	}
	if err := audit.New(pool, keys).Write(ctx, event); err != nil {
		say(stderr, "Done, but the audit event was not written: %v", err)
		return 1
	}
	return 0
}

// alertAdmins tells everyone who holds roles.manage, which the built-in roles
// give to admin alone, that the account is on.
func alertAdmins(ctx context.Context, pool *pgxpool.Pool, until string) {
	to, err := roles.New(pool).Holders(ctx, "roles.manage")
	if err == nil {
		_, err = notify.New(pool).Send(ctx, to, notify.Notice{
			Kind:  notify.BreakGlassUsed,
			Title: "The break-glass account was switched on",
			Body:  "Someone ran iglu-admin breakglass enable on the Iglu host. It stays on until " + until + " (UTC) unless disabled.",
			Link:  "/admin/audit?action=break_glass.enable",
		})
	}
	if err != nil {
		slog.Error("admins not alerted", "error", err.Error())
	}
}
