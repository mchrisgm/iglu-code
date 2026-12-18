package main

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/keyring"
	"github.com/mchrisgm/iglu-code/internal/pki"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// rotateKeys seals every stored secret that an older key sealed with the
// newest key (spec §3, §4). It is safe to run while the server runs and to
// run again.
func rotateKeys(ctx context.Context, getenv func(string) string, stdout, stderr io.Writer) int {
	say := func(w io.Writer, format string, a ...any) { _, _ = fmt.Fprintf(w, format+"\n", a...) }

	databaseURL, spec := getenv("IGLU_DATABASE_URL"), getenv("IGLU_ENC_KEYS")
	var keys *keyring.Keyring
	configured := true
	if databaseURL == "" {
		say(stderr, "IGLU_DATABASE_URL is not set (the Postgres connection URL)")
		configured = false
	}
	if spec == "" {
		say(stderr, "IGLU_ENC_KEYS is not set (the encryption keys, newest first)")
		configured = false
	} else if parsed, err := keyring.Parse(spec); err != nil {
		say(stderr, "IGLU_ENC_KEYS: %v", err)
		configured = false
	} else {
		keys = parsed
	}
	if !configured {
		return 2
	}

	pool, err := store.Open(ctx, databaseURL)
	if err != nil {
		say(stderr, "%v", err)
		return 1
	}
	defer pool.Close()
	// Only the server changes the schema. An older schema may lack columns
	// this version seals, so refuse instead of rotating half of them.
	if err := store.CheckMigrations(ctx, pool); err != nil {
		say(stderr, "%v\nStart this version of iglu-server once, so it upgrades the database, then run rotate-keys again.", err)
		return 1
	}

	// Rotation never reads the session timeouts.
	people := identity.New(pool, keys, func() (time.Duration, time.Duration) { return 0, 0 })
	done, failed, err := people.Reseal(ctx)
	if err != nil {
		say(stderr, "%v\nNothing was changed.", err)
		return 1
	}
	// The internal CA's key (spec §12.3).
	resealed, err := pki.Reseal(ctx, pool, keys)
	if err != nil {
		say(stderr, "%v", err)
		failed++
	} else if resealed {
		done++
	}
	// The tokens Iglu presents to igloo agents (spec §12.4).
	agentsDone, agentsFailed, err := igloos.ResealAgentControls(ctx, pool, keys)
	done, failed = done+agentsDone, failed+agentsFailed
	if err != nil {
		say(stderr, "%v", err)
		failed++
	}
	if done == 0 && failed == 0 {
		say(stdout, "Nothing to do: every stored secret already uses the newest key.")
		return 0
	}
	if done > 0 {
		say(stdout, "Sealed %s again with the newest key.", count(done))
	}
	if failed > 0 {
		say(stderr, "Left %s unchanged, because no key in IGLU_ENC_KEYS opens what is stored: a key was removed, or the value is damaged.\n"+
			"If an old key was removed, put it back after the newest key and run rotate-keys again.", count(failed))
		return 1
	}
	return 0
}

func count(n int) string {
	if n == 1 {
		return "1 stored secret"
	}
	return fmt.Sprintf("%d stored secrets", n)
}
