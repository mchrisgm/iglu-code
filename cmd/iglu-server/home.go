package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/home"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/settings"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// sameKind refuses to start when the settings are those of a home and the
// installation is a company's, or the other way round: everybody would then be
// locked out, or anybody let in (home spec §44.1).
func sameKind(cfg config, decode func(key string, into any) error) error {
	var company identity.Provider
	if err := decode("identity.company_provider", &company); err != nil {
		return err
	}
	switch atHome := company == identity.Home; {
	case atHome && !cfg.home:
		return errors.New("identity.company_provider is home, which only the first start in the browser sets: use microsoft or oidc")
	case cfg.home && !atHome:
		return errors.New("this Iglu was set up for one person at home, but identity.company_provider is " + string(company) + ": set it back to home")
	}
	return nil
}

// mostHomePorts keeps a slip in IGLU_HOME_PORTS from opening the whole server.
const mostHomePorts = 1000

// homePorts reads the ports that apps and sites get at home (extension spec
// §47): a range without those that Iglu itself listens on.
func homePorts(raw string, ssh int) ([2]int, error) {
	if raw == "" {
		raw = "8800-8899"
	}
	from, to, _ := strings.Cut(raw, "-")
	first, err1 := strconv.ParseUint(from, 10, 16)
	last, err2 := strconv.ParseUint(to, 10, 16)
	_, own, _ := strings.Cut(mainAddr, ":")
	has := func(port int) bool { return int(first) <= port && port <= int(last) } //nolint:gosec // G115: 16 bits
	if main, _ := strconv.Atoi(own); err1 != nil || err2 != nil || first == 0 || first > last || last-first >= mostHomePorts || has(main) || has(ssh) {
		return [2]int{}, fmt.Errorf("IGLU_HOME_PORTS is %q: use a range of at most %d ports such as 8800-8899, without %s and the SSH gateway's", raw, mostHomePorts, own)
	}
	return [2]int{int(first), int(last)}, nil //nolint:gosec // G115: 16 bits
}

// homePolicy keeps the policy of a home equal to the switches and the
// catalogues (home spec §46.2).
func homePolicy(svc *home.Service, log *audit.Log) func(context.Context) error {
	return func(ctx context.Context) error {
		return log.InTx(ctx, func(ctx context.Context) error {
			changed, err := svc.SyncPolicy(ctx)
			if err != nil || !changed {
				return err
			}
			return log.Write(ctx, audit.Event{Actor: audit.Actor{Display: "Iglu (home)"}, Action: "home.policy", TargetType: "policy", TargetID: home.PolicyName, Outcome: audit.Success})
		})
	}
}

// homeBackup fills the owner's folder for backups, and tells them when that
// begins to fail (home spec §49.2).
func homeBackup(svc *home.Service, log *audit.Log, notices *notify.Service) func(context.Context) error {
	return func(ctx context.Context) error {
		made, err := svc.BackUpDaily(ctx)
		if made == nil {
			return err
		}
		if err == nil {
			return log.Write(ctx, audit.Event{Actor: audit.Actor{Display: "Iglu (home)"}, Action: "home.backup", TargetType: "home", Outcome: audit.Success, Details: map[string]any{"to": made.Folder}})
		}
		if !made.News {
			return err
		}
		owner, unknown := svc.Owner(ctx)
		if unknown != nil {
			return errors.Join(err, unknown)
		}
		_, unsent := notices.Send(ctx, []string{owner.ID}, notify.Notice{
			Kind:     notify.HomeBackupFailed,
			Severity: "warning",
			Title:    "The daily backup of Iglu failed",
			Body:     "Iglu tries again every 15 minutes. Home settings, Backups, says what is wrong.",
			Link:     "/home-settings/backups",
		})
		return errors.Join(err, unsent)
	}
}

// personalGitHub is GitHub as a home uses it: with a personal access token.
type personalGitHub interface {
	identity.Refresher
	Profile(ctx context.Context, token string) (identity.Profile, error)
}

// homeProxmox tries the server that the owner chose in Home settings and saves
// it in the transaction of ctx. Iglu uses it from its next start.
func homeProxmox(pool *pgxpool.Pool, svc *home.Service, mock bool, decode func(key string, into any) error) func(ctx context.Context, server home.Server, trusted string) error {
	look := lookAtProxmox
	if mock {
		look = mockLook
	}
	return func(ctx context.Context, server home.Server, trusted string) error {
		server, err := connect(ctx, look, server, trusted)
		if err != nil {
			return err
		}
		if !mock {
			if err := iglooNetwork(decode); err != nil {
				return err
			}
		}
		config := settings.New(pool) // not the one in use: its values change at the next start
		for key, value := range map[string]string{"cluster.pve_url": server.Address, "cluster.pve_token_id": server.TokenID, "cluster.pve_storage": server.Storage} {
			raw, err := json.Marshal(value)
			if err != nil {
				return err
			}
			if err := config.Set(ctx, key, raw); err != nil {
				return err
			}
		}
		return svc.SetServer(ctx, server)
	}
}

// seedDemoHome gives the owner of make demo-home a few igloos, once.
func seedDemoHome(ctx context.Context, pool *pgxpool.Pool, svc *home.Service, records *igloos.Service) error {
	first, err := store.New(pool).MarkImported(ctx, "demo_home")
	if err != nil || first == 0 {
		return err
	}
	owner, err := svc.Owner(ctx)
	if err != nil {
		return err
	}
	for _, ig := range []struct{ name, description, app string }{
		{"home-dashboard", "The page on the kitchen tablet.", "vscode"},
		{"photo-sorter", "Finds doubles among the holiday photos.", "vscode"},
		{"energy-notebook", "What the solar panels made, month by month.", "jupyterlab"},
	} {
		_, err := records.Create(ctx, audit.Event{Actor: audit.Actor{UserID: owner.ID, Display: owner.Name}}, igloos.NewIgloo{
			Owner: owner.ID, Name: ig.name, Template: "base", Description: ig.description, MaxIgloos: 10, MaxRunning: 10, Settings: map[string]json.RawMessage{
				"igloos.cores": json.RawMessage(`2`), "igloos.memory_mb": json.RawMessage(`4096`), "igloos.disk_gb": json.RawMessage(`20`),
				"workspace.apps": json.RawMessage(`["` + ig.app + `","terminal"]`), "workspace.default_app": json.RawMessage(`"` + ig.app + `"`),
			}})
		if err != nil {
			return err
		}
	}
	return nil
}
