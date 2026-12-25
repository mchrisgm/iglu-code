package igloos

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/runtimes"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// runtimeGraceEnd is when igloos must give up a language version blocked
// at blocked (runtimes.block_grace_days, spec §12.22).
func (s *Service) runtimeGraceEnd(blocked time.Time) time.Time {
	return blocked.AddDate(0, 0, s.days("runtimes.block_grace_days"))
}

// dueBlocked lists the blocked versions in an igloo whose grace period is
// over: the next start switches them.
func (s *Service) dueBlocked(ctx context.Context, ig Igloo) ([]store.IglooBlockedRuntimesRow, error) {
	rows, err := store.New(s.pool).IglooBlockedRuntimes(ctx, ig.ID)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(rows, func(r store.IglooBlockedRuntimesRow) bool {
		return s.Now().Before(s.runtimeGraceEnd(r.BlockedAt.Time))
	}), nil
}

// saveBeforeSwitch takes the autosave of the stopped disk that a forced
// switch away from blocked versions starts with, so the owner can go back.
func (s *Service) saveBeforeSwitch(ctx context.Context, ig Igloo, due []store.IglooBlockedRuntimesRow) error {
	name := autoPrefix + s.Now().UTC().Format("20060102-150405")
	if err := s.task(ctx, func() (string, error) {
		return s.pve.Snapshot(ctx, ig.Node, int(ig.Vmid.Int32), name, "Saved by Iglu before switching from "+blockedNames(due))
	}); err != nil {
		return fmt.Errorf("the save point before the switch was not taken: %w", err)
	}
	return s.pruneAutosaves(ctx, ig)
}

func blockedNames(rows []store.IglooBlockedRuntimesRow) string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = r.Lang + " " + r.Version
	}
	return strings.Join(out, ", ")
}

// switchBlocked takes the due blocked versions out of a started igloo and
// puts in the nearest version its runtimes.allowed still offers, as the
// default where the blocked one was (spec §12.22). A language with no
// allowed version left loses the blocked one only. The switch is audited
// and the owner told.
// shortcut: a repository's .mise.local.toml that names the blocked version
// (a pin fallback) keeps naming it, and mise falls back to the default with
// a warning; rewrite those once pins are re-read (20f2).
func (s *Service) switchBlocked(ctx context.Context, ig Igloo, agent Agent, due []store.IglooBlockedRuntimesRow) error {
	q := store.New(s.pool)
	var settings struct {
		Allowed map[string][]string `json:"runtimes.allowed"`
	}
	chosen := map[string]runtimes.Choice{}
	if err := json.Unmarshal(ig.SettingsJson, &settings); err != nil {
		return fmt.Errorf("the igloo's settings cannot be read: %w", err)
	}
	if err := json.Unmarshal(ig.RuntimesJson, &chosen); err != nil {
		return fmt.Errorf("the igloo's language versions cannot be read: %w", err)
	}
	all, err := q.InstallableRuntimes(ctx, ig.WorkspaceKind == KindWindowsVM)
	if err != nil {
		return err
	}
	offers := runtimes.Offers(all, settings.Allowed, nil)
	installed, err := q.IglooRuntimeArtifacts(ctx, ig.ID)
	if err != nil {
		return err
	}
	gone := map[string]bool{}
	req := agentapi.RuntimesRequest{Runtimes: []agentapi.Runtime{}, Defaults: map[string]string{}}
	for _, d := range due {
		gone[d.Lang+"@"+d.Version] = true
		req.Remove = append(req.Remove, agentapi.Runtime{Lang: d.Lang, Version: d.Version})
	}
	have := map[string]bool{}
	for _, r := range installed {
		if !gone[r.Lang+"@"+r.Version] {
			req.Runtimes = append(req.Runtimes, agentapi.Runtime{Lang: r.Lang, Version: r.Version, SHA256: r.Sha256})
			have[r.Lang+"@"+r.Version] = true
		}
	}
	type swap struct{ from, to store.IglooBlockedRuntimesRow }
	var swaps []swap
	var told []string
	for _, d := range due {
		var offered []runtimes.Installable
		if i := slices.IndexFunc(offers, func(o runtimes.Offer) bool { return o.Lang == d.Lang }); i >= 0 {
			offered = offers[i].Versions
		}
		to := runtimes.ResolvePin(d.Version, offered).Version
		if to == "" {
			told = append(told, fmt.Sprintf("%s %s was taken out, and no other version of it is allowed.", d.Lang, d.Version))
			continue
		}
		told = append(told, fmt.Sprintf("%s %s was replaced by %s.", d.Lang, d.Version, to))
		swaps = append(swaps, swap{d, store.IglooBlockedRuntimesRow{Lang: d.Lang, Version: to, Source: d.Source}})
		if !have[d.Lang+"@"+to] {
			i := slices.IndexFunc(all, func(r store.InstallableRuntimesRow) bool { return r.Lang == d.Lang && r.Version == to })
			req.Runtimes = append(req.Runtimes, agentapi.Runtime{Lang: d.Lang, Version: to, SHA256: all[i].Sha256})
			have[d.Lang+"@"+to] = true
		}
		if c, ok := chosen[d.Lang]; ok && c.Version == d.Version {
			chosen[d.Lang] = runtimes.Choice{Version: to, Source: c.Source}
		}
	}
	for lang, c := range chosen {
		if have[lang+"@"+c.Version] {
			req.Defaults[lang] = c.Version
		} else if gone[lang+"@"+c.Version] {
			delete(chosen, lang)
		}
	}
	if _, err := installLanguages(ctx, agent, req); err != nil {
		return fmt.Errorf("the blocked language versions could not be switched: %w", err)
	}
	raw, err := json.Marshal(chosen)
	if err != nil {
		return err
	}
	if err := q.SetIglooRuntimes(ctx, store.SetIglooRuntimesParams{ID: ig.ID, RuntimesJson: raw}); err != nil {
		return err
	}
	for _, d := range due {
		if err := q.ForgetIglooRuntime(ctx, store.ForgetIglooRuntimeParams{IglooID: ig.ID, Lang: d.Lang, Version: d.Version}); err != nil {
			return err
		}
	}
	switched := map[string]string{}
	for _, sw := range swaps {
		switched[sw.from.Lang+"@"+sw.from.Version] = sw.to.Version
		if err := q.RecordIglooRuntime(ctx, store.RecordIglooRuntimeParams{IglooID: ig.ID, Lang: sw.to.Lang, Version: sw.to.Version, Source: sw.to.Source}); err != nil {
			return err
		}
	}
	if err := s.audit.Write(ctx, audit.Event{
		Action: "igloo.runtime.forced_switch", TargetType: "igloo", TargetID: ig.ID.String(), Outcome: audit.Success,
		Details: map[string]any{"owner": ig.OwnerID.String(), "blocked": blockedNames(due), "switched": switched},
	}); err != nil {
		return err
	}
	if s.Notices == nil {
		return nil
	}
	_, err = s.Notices.Send(ctx, []string{ig.OwnerID.String()}, notify.Notice{
		Kind: notify.IglooRuntimeBlocked, Severity: "warning", Link: "/?igloo=" + ig.ID.String(),
		Title: "Blocked language versions were switched in " + ig.Name,
		Body:  strings.Join(told, " ") + " A save point from just before the switch is kept, should you need to go back.",
	})
	return err
}

// blockedRuntimeNotices tells each owner, once per blocked version in each
// igloo, when its grace period ends (spec §12.22). Failures are logged; the
// next pass tries again.
func (s *Service) blockedRuntimeNotices(ctx context.Context, notices *notify.Service) error {
	rows, err := store.New(s.pool).IgloosOnBlockedRuntimes(ctx)
	if err != nil {
		return err
	}
	for _, r := range rows {
		end := s.runtimeGraceEnd(r.BlockedAt.Time)
		if _, err := notices.SendOnce(ctx, "igloo:"+r.ID.String()+"/runtime-blocked:"+r.Lang+"@"+r.Version+":"+r.BlockedAt.Time.UTC().Format(time.RFC3339),
			[]string{r.OwnerID.String()}, notify.Notice{
				Kind: notify.IglooRuntimeBlocked, Severity: "warning", Link: "/?igloo=" + r.ID.String(),
				Title: r.Lang + " " + r.Version + " in " + r.Name + " is blocked",
				Body: "An admin blocked this version, for example for a security issue. From " + end.UTC().Format(noticeTime) +
					", the igloo's next start switches it to the nearest allowed version, after a save point.",
			}); err != nil {
			return err
		}
	}
	return nil
}
