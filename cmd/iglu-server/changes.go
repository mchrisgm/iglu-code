package main

import (
	"context"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/hosting"
	"github.com/mchrisgm/iglu-code/internal/live"
	"github.com/mchrisgm/iglu-code/internal/platformlog"
	"github.com/mchrisgm/iglu-code/internal/workers"
)

// onChange passes what changed in the database, whichever server did it
// (spec §15.3), to what acts on it at once. It rings access when somebody
// may have lost something they have open.
func onChange(monitor *workers.Monitor, relay *live.Relay, sites *hosting.Service, access *workers.Bell) func(what string) {
	return func(what string) {
		if name, ok := strings.CutPrefix(what, "worker:"); ok {
			monitor.Wake(name)
			return
		}
		if what == "live_relay" {
			relay.Heard()
			return
		}
		sites.Touch()
		monitor.Wake("reconciler")
		if what != "sites" && what != "site_names" {
			access.Ring()
		}
	}
}

// settle is how long changes may go on, as when the directory is synced,
// before everything open is checked once for all of them.
const settle = 250 * time.Millisecond

// onSettled calls each once bell has rung and settle has passed, until ctx
// ends.
func onSettled(ctx context.Context, bell *workers.Bell, each ...func()) {
	heard := bell.Heard()
	for {
		select {
		case <-ctx.Done():
			return
		case <-heard:
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(settle):
		}
		heard = bell.Heard() // before each looks, so a ring meanwhile is not missed
		for _, f := range each {
			f()
		}
	}
}

// siteRequests reads what a site was asked through every server, from the
// lines they share while more than one runs.
func siteRequests(edge *platformlog.Ring, many func() bool) func(context.Context, pgtype.UUID, int) ([]hosting.Request, bool, error) {
	return func(ctx context.Context, site pgtype.UUID, n int) ([]hosting.Request, bool, error) {
		if !many() {
			return nil, false, nil
		}
		var out []hosting.Request
		id := site.String()
		_, err := platformlog.Source{Ring: edge, Keep: func(l platformlog.Line) bool {
			r, ok := hosting.ParseRequest(l.Raw, id)
			if ok {
				out = append(out, r)
			}
			return ok
		}}.Before(ctx, 0, n)
		return out, true, err
	}
}

// shareConsole lets every server's live console show what any of them
// sampled and logged (spec §15.3): the leader samples the cluster for all,
// and each puts its own lines where the others read them.
func shareConsole(ctx context.Context, monitor *workers.Monitor, sampler *live.Sampler, rings []*platformlog.Ring) {
	if sampler != nil {
		go monitor.OnLeader(ctx, "live-relay", live.Every, nil, sampler.Publish)
	}
	each := func(do func(*platformlog.Ring, context.Context) error) func(context.Context) error {
		return func(ctx context.Context) (err error) {
			for _, r := range rings {
				err = do(r, ctx)
				if err != nil {
					break
				}
			}
			return err
		}
	}
	go monitor.Every(ctx, "console-lines", 2*time.Second, nil, each((*platformlog.Ring).ShareLines))
	go monitor.OnLeader(ctx, "console-trim", time.Minute, nil, each((*platformlog.Ring).TrimShared))
}
