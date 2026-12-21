package igloos

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/runtimes"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// Language is one language an igloo uses by default: its version, how it
// got it, the version's catalogue status and end of life, and the minor and
// major upgrades the igloo's runtimes.allowed offers (spec §12.22).
type Language struct {
	Lang, Version, Source, Status string
	EOL                           pgtype.Date
	Upgrades                      []string
}

// languageState is what the languages of an igloo are worked out from.
type languageState struct {
	chosen    map[string]runtimes.Choice
	all       []store.InstallableRuntimesRow
	offers    []runtimes.Offer
	installed []store.IglooRuntimeVersionsRow
}

func (s *Service) languageState(ctx context.Context, ig Igloo) (languageState, error) {
	q := store.New(s.pool)
	var st languageState
	var settings struct {
		Allowed map[string][]string `json:"runtimes.allowed"`
	}
	if err := json.Unmarshal(ig.SettingsJson, &settings); err != nil {
		return st, fmt.Errorf("the igloo's settings cannot be read: %w", err)
	}
	if err := json.Unmarshal(ig.RuntimesJson, &st.chosen); err != nil {
		return st, fmt.Errorf("the igloo's language versions cannot be read: %w", err)
	}
	var err error
	if st.all, err = q.InstallableRuntimes(ctx); err != nil {
		return st, err
	}
	st.offers = runtimes.Offers(st.all, settings.Allowed, nil)
	st.installed, err = q.IglooRuntimeVersions(ctx, ig.ID)
	return st, err
}

func (st languageState) languages() []Language {
	out := []Language{}
	for lang, c := range st.chosen {
		i := slices.IndexFunc(st.installed, func(r store.IglooRuntimeVersionsRow) bool { return r.Lang == lang && r.Version == c.Version })
		if i < 0 {
			continue // not installed yet, or taken out
		}
		l := Language{Lang: lang, Version: c.Version, Source: st.installed[i].Source, Status: st.installed[i].Status, EOL: st.installed[i].EolDate, Upgrades: []string{}}
		if j := slices.IndexFunc(st.offers, func(o runtimes.Offer) bool { return o.Lang == lang }); j >= 0 {
			l.Upgrades = append(l.Upgrades, runtimes.Upgrades(c.Version, st.offers[j].Versions)...)
		}
		out = append(out, l)
	}
	slices.SortFunc(out, func(a, b Language) int { return strings.Compare(a.Lang, b.Lang) })
	return out
}

// Languages lists the languages an igloo uses by default, with the upgrades
// it may take.
func (s *Service) Languages(ctx context.Context, ig Igloo) ([]Language, error) {
	st, err := s.languageState(ctx, ig)
	if err != nil {
		return nil, err
	}
	return st.languages(), nil
}

// UpgradeRuntime moves a running igloo's default version of lang to
// version, a minor or major upgrade its policy offers (spec §12.22). It
// refuses while repositories hold unpushed work, unless anyway; then takes
// an autosave of the live disk for an easy way back, installs the version
// beside the old one, which stays installed, and makes it the default.
func (s *Service) UpgradeRuntime(ctx context.Context, id, lang, version string, anyway bool, by audit.Event) (Igloo, error) {
	name := autoPrefix + s.Now().UTC().Format("20060102-150405")
	details := map[string]any{"lang": lang, "to_version": version, "save_point": name}
	var from string
	return s.act(ctx, id, by, &action{
		name: "runtime.upgrade", from: []string{"running"}, to: "saving", detail: "Upgrading " + lang,
		details: details,
		check: func(ctx context.Context, ig Igloo) error {
			langs, err := s.Languages(ctx, ig)
			if err != nil {
				return err
			}
			i := slices.IndexFunc(langs, func(l Language) bool { return l.Lang == lang })
			if i < 0 {
				return &Refusal{"no_language", "This igloo has no " + lang + " version to upgrade."}
			}
			if !slices.Contains(langs[i].Upgrades, version) {
				return &Refusal{"not_offered", lang + " " + version + " is not an upgrade this igloo's policy offers."}
			}
			from = langs[i].Version
			details["from_version"] = from
			if anyway {
				return nil
			}
			if repos, _ := s.UnsavedWork(ctx, ig); len(repos) > 0 {
				return &UnsavedWork{Repos: repos}
			}
			return nil
		},
		work: func(ctx context.Context, ig Igloo, _ string) error {
			s.flush(ctx, ig)
			if err := s.task(ctx, func() (string, error) {
				return s.pve.Snapshot(ctx, ig.Node, int(ig.Vmid.Int32), name, fmt.Sprintf("Saved by Iglu before upgrading %s %s to %s", lang, from, version))
			}); err != nil {
				return intact("running", fmt.Errorf("the save point before the upgrade was not taken: %w", err))
			}
			if err := s.pruneAutosaves(ctx, ig); err != nil {
				return intact("running", err)
			}
			// The old version stays installed, so a failure here harms nothing.
			return intact("running", s.installDefault(ctx, ig, lang, version, "user"))
		},
	})
}

// installDefault installs version of lang in a running igloo beside the
// versions it has, and makes it the default; source says why it has it.
func (s *Service) installDefault(ctx context.Context, ig Igloo, lang, version, source string) error {
	st, err := s.languageState(ctx, ig)
	if err != nil {
		return err
	}
	q := store.New(s.pool)
	artifacts, err := q.IglooRuntimeArtifacts(ctx, ig.ID)
	if err != nil {
		return err
	}
	req := agentapi.RuntimesRequest{Runtimes: []agentapi.Runtime{}, Defaults: map[string]string{}}
	for _, r := range artifacts {
		req.Runtimes = append(req.Runtimes, agentapi.Runtime{Lang: r.Lang, Version: r.Version, SHA256: r.Sha256})
	}
	i := slices.IndexFunc(st.all, func(r store.InstallableRuntimesRow) bool { return r.Lang == lang && r.Version == version })
	if i < 0 {
		return fmt.Errorf("%s %s can no longer be installed", lang, version)
	}
	if !slices.ContainsFunc(req.Runtimes, func(r agentapi.Runtime) bool { return r.Lang == lang && r.Version == version }) {
		req.Runtimes = append(req.Runtimes, agentapi.Runtime{Lang: lang, Version: version, SHA256: st.all[i].Sha256})
	}
	st.chosen[lang] = runtimes.Choice{Version: version, Source: source}
	for l, c := range st.chosen {
		if slices.ContainsFunc(req.Runtimes, func(r agentapi.Runtime) bool { return r.Lang == l && r.Version == c.Version }) {
			req.Defaults[l] = c.Version
		}
	}
	agent, err := s.agent(ig.ID, ig.Ip, ig.AgentCertFingerprint, ig.AgentControlSealed)
	if err != nil {
		return err
	}
	if _, err := agent.ApplyRuntimes(ctx, req); err != nil {
		return fmt.Errorf("%s %s could not be installed: %w", lang, version, err)
	}
	raw, err := json.Marshal(st.chosen)
	if err != nil {
		return err
	}
	if err := q.SetIglooRuntimes(ctx, store.SetIglooRuntimesParams{ID: ig.ID, RuntimesJson: raw}); err != nil {
		return err
	}
	return q.RecordIglooRuntime(ctx, store.RecordIglooRuntimeParams{IglooID: ig.ID, Lang: lang, Version: version, Source: source})
}
