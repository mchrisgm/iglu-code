package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/status"
)

// statusPost runs "status post" (spec §19.6): it adds an incident or planned
// maintenance to the static copy of the status page, so people see it even
// while Iglu is down, and stores it in the database when that answers, so the
// copy Iglu writes each minute keeps it once Iglu is back.
func statusPost(ctx context.Context, args []string, getenv func(string) string, stdin io.Reader, stdout, stderr io.Writer) int {
	say := func(w io.Writer, format string, a ...any) { _, _ = fmt.Fprintf(w, format+"\n", a...) }
	flags := flag.NewFlagSet("status post", flag.ContinueOnError)
	flags.SetOutput(stderr)
	dir := flags.String("dir", "", "the folder set in status.static_export_path (required)")
	title := flags.String("title", "", "one line, at most 120 characters (required)")
	components := flags.String("components", "", "affected component ids, comma-separated, as status.json lists them")
	impact := flags.String("impact", "degraded", "an incident's impact: degraded or outage")
	maintenance := flags.Bool("maintenance", false, "post planned maintenance instead of an incident")
	starts := flags.String("starts", "", "start time, RFC 3339; an incident starts now if left out")
	ends := flags.String("ends", "", "end time, RFC 3339; maintenance needs one")
	flags.Usage = func() {
		say(stderr, "Usage: iglu-admin status post --dir DIR --title TITLE [flags] < text.md\n\nThe post's markdown text is read from stdin.\n")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil || flags.NArg() > 0 {
		return 2
	}
	if *dir == "" {
		say(stderr, "--dir is needed: the folder set in status.static_export_path")
		return 2
	}

	now := time.Now()
	inc := status.Incident{Kind: status.KindIncident, Title: *title, Impact: status.State(*impact), StartsAt: now, CreatedAt: now, UpdatedAt: now, Version: 1}
	if *maintenance {
		inc.Kind = status.KindMaintenance
	}
	if *components != "" {
		inc.Components = strings.Split(*components, ",")
	}
	if *starts != "" {
		t, err := time.Parse(time.RFC3339, *starts)
		if err != nil {
			say(stderr, "--starts: %v", err)
			return 2
		}
		inc.StartsAt = t
	} else if *maintenance {
		say(stderr, "Planned maintenance needs --starts.")
		return 2
	}
	if *ends != "" {
		t, err := time.Parse(time.RFC3339, *ends)
		if err != nil {
			say(stderr, "--ends: %v", err)
			return 2
		}
		inc.EndsAt = &t
	}
	body, err := io.ReadAll(io.LimitReader(stdin, 4*status.BodyMax+1))
	if err != nil {
		say(stderr, "reading the text: %v", err)
		return 1
	}
	inc.Body = string(body)

	st, err := status.ReadExport(*dir)
	if err != nil {
		say(stderr, "%v\nIglu writes this copy each minute once status.static_export_path is set.", err)
		return 1
	}
	if field, problem := inc.Check(st.Components); problem != "" {
		say(stderr, "%s: %s", field, problem)
		return 2
	}

	// The database first: if it answers, the post lasts beyond the next copy.
	stored := false
	dbctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if pool, keys, code := connect(dbctx, getenv, io.Discard, true); code == 0 {
		store := status.NewStore(pool)
		id, err := store.CreateIncident(dbctx, inc, "")
		if err == nil {
			inc.ID, stored = id, true
			host, _ := os.Hostname()
			if err := audit.New(pool, keys).Write(dbctx, audit.Event{Action: "status.incident_create", TargetType: "status_incident", TargetID: id, Outcome: audit.Success,
				Details: map[string]any{"kind": inc.Kind, "title": inc.Title, "components": inc.Components, "impact": inc.Impact, "host": host}}); err != nil {
				say(stderr, "The post is stored, but the audit event was not written: %v", err)
			}
		} else {
			say(stderr, "The database did not take the post: %v", err)
		}
		pool.Close()
	}
	if !stored {
		inc.ID = fmt.Sprintf("local-%d", now.UnixNano())
	}

	st.Post(inc, now)
	if err := status.Export(*dir, st, getenv("IGLU_BASE_URL")); err != nil {
		say(stderr, "%v", err)
		return 1
	}
	if stored {
		say(stdout, "Posted %q to the status page and its copy in %s.", inc.Title, *dir)
		return 0
	}
	say(stdout, "Posted %q to the copy in %s only: Iglu's database did not answer.\n"+
		"Once Iglu is back it writes the copy again without this post, so post it again in Admin → Status page then.", inc.Title, *dir)
	return 0
}
