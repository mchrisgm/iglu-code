package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"os"
	"path/filepath"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/atrest"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/desktop"
	"github.com/mchrisgm/iglu-code/internal/downloads"
	"github.com/mchrisgm/iglu-code/internal/guac"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/tunnel"
	"github.com/mchrisgm/iglu-code/internal/workers"
	"github.com/mchrisgm/iglu-code/internal/workspace"
)

// newDesktops opens Windows igloos' desktops through guacd (spec §12.18), or
// in mock mode through a practice one that shows a test pattern.
func newDesktops(ctx context.Context, cfg config, pool *pgxpool.Pool, decode atrest.Decode, records *igloos.Service, tunnels *tunnel.Service,
	workspaces *workspace.Service, sessions *identity.Service, files *downloads.Service, log *audit.Log, monitor *workers.Monitor,
) (*desktop.Service, error) {
	if records == nil || tunnels == nil {
		return nil, nil // no igloos to reach
	}
	d := desktop.New(pool)
	d.Igloos, d.Tunnels, d.Log = records, tunnels, log.Write
	d.May = func(ctx context.Context, session identity.Session, ig store.Igloo) (workspace.Visitor, bool, error) {
		return workspaces.Visits(ctx, session, ig, desktop.App)
	}
	d.Session, d.Used, d.CheckFile = sessions.SessionByKey, sessions.Used, files.CheckDirect
	practice := ""
	if cfg.mock {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return nil, err
		}
		practice = ln.Addr().String()
		go func() {
			if err := (&guac.Fake{}).Serve(ctx, ln); err != nil {
				slog.ErrorContext(ctx, "the practice desktop gateway stopped", "event", "mock.gateway_failed", "error", err.Error())
			}
		}()
	}
	d.Settings = func() (address, folder string, err error) {
		folder, err = desktopDir(cfg.mock, decode)
		if practice != "" {
			return practice, folder, err
		}
		return address, folder, errors.Join(err, decode("desktop.guacd_address", &address))
	}
	go monitor.OnLeader(ctx, "desktops", desktop.TendEvery, nil, d.Tend)
	return d, nil
}

// desktopDir is the folder shared with guacd: desktop.shared_path, or in mock
// mode one in the temporary directory. Without it no desktop is recorded.
func desktopDir(mock bool, decode atrest.Decode) (dir string, err error) {
	if err = decode("desktop.shared_path", &dir); err != nil || dir != "" || !mock {
		return dir, err
	}
	return filepath.Join(os.TempDir(), "iglu-desktops"), nil
}
