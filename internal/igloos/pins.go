package igloos

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/runtimes"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// pinnable are the languages whose repository pins Iglu honours: those mise
// switches between per folder (D-421), and R, .NET and Rust, which the agent's
// own wrappers switch (wrappedPins, D-430). Tool pins are read but not
// honoured: the firm's tool versions are the policy's.
var pinnable = []string{"python", "node", "java", "go", "rust", "r", "dotnet"}

// wrappedPins are the pinnable languages mise cannot switch: the agent's
// wrappers run the version selected for the folder.
var wrappedPins = []string{"r", "dotnet", "rust"}

// honourPins installs the versions a freshly cloned repository in dir pins
// (spec §12.22). A pin the igloo's runtimes.allowed matches is installed;
// one it does not falls back to the nearest allowed version, which the
// repository is pointed at, and the owner is told, with where to ask for
// more. A language not allowed at all is only told.
func (s *Service) honourPins(ctx context.Context, id, owner pgtype.UUID, agent Agent, dir string, pins map[string]string) error {
	q := store.New(s.pool)
	ig, err := q.IglooByID(ctx, id)
	if err != nil {
		return err
	}
	var settings struct {
		Allowed map[string][]string `json:"runtimes.allowed"`
	}
	var chosen map[string]runtimes.Choice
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
	installed, err := q.IglooRuntimeArtifacts(ctx, id)
	if err != nil {
		return err
	}
	req := agentapi.RuntimesRequest{Runtimes: []agentapi.Runtime{}, Defaults: map[string]string{}}
	have := map[string]bool{}
	for _, r := range installed {
		req.Runtimes = append(req.Runtimes, agentapi.Runtime{Lang: r.Lang, Version: r.Version, SHA256: r.Sha256})
		have[r.Lang+"@"+r.Version] = true
	}
	for lang, c := range chosen {
		if have[lang+"@"+c.Version] {
			req.Defaults[lang] = c.Version
		}
	}
	var added []agentapi.Runtime
	var told []string
	langs := make([]string, 0, len(pins))
	for lang := range pins {
		langs = append(langs, lang)
	}
	slices.Sort(langs)
	for _, lang := range langs {
		pin := pins[lang]
		if !slices.Contains(pinnable, lang) {
			continue
		}
		var offered []runtimes.Installable
		if i := slices.IndexFunc(offers, func(o runtimes.Offer) bool { return o.Lang == lang }); i >= 0 {
			offered = offers[i].Versions
		}
		got := runtimes.ResolvePin(pin, offered)
		if got.Version == "" {
			told = append(told, fmt.Sprintf("%s %s is pinned, and no version of it is allowed.", lang, pin))
			continue
		}
		if slices.Contains(wrappedPins, lang) {
			sel := agentapi.Override{Dir: dir, Lang: lang, Version: got.Version}
			if got.Fallback {
				sel.Pinned = pin
				told = append(told, fmt.Sprintf("%s %s is pinned but not allowed; %s is used instead.", lang, pin, got.Version))
			}
			req.Selected = append(req.Selected, sel)
		} else if got.Fallback {
			req.Overrides = append(req.Overrides, agentapi.Override{Dir: dir, Lang: lang, Version: got.Version, Pinned: pin})
			told = append(told, fmt.Sprintf("%s %s is pinned but not allowed; %s is used instead.", lang, pin, got.Version))
		}
		if !have[lang+"@"+got.Version] {
			i := slices.IndexFunc(all, func(r store.InstallableRuntimesRow) bool { return r.Lang == lang && r.Version == got.Version })
			v := agentapi.Runtime{Lang: lang, Version: got.Version, SHA256: all[i].Sha256}
			req.Runtimes, added = append(req.Runtimes, v), append(added, v)
			have[lang+"@"+got.Version] = true
		}
	}
	// shortcut: an R, .NET or Rust pin taken out of a repository keeps its selection
	// until the repository pins again; nothing is sent when nothing is pinned.
	if len(added) > 0 || len(req.Overrides) > 0 || len(req.Selected) > 0 {
		if _, err := installLanguages(ctx, agent, req); errors.Is(err, errNoLanguages) {
			slog.WarnContext(ctx, "a repository's pins were not honoured", "event", "runtime.pins_skipped", "igloo_id", id.String(), "error", err.Error())
			return nil // the clone works without them, as it did when the template was built
		} else if err != nil {
			return fmt.Errorf("the repository's language versions could not be installed: %w", err)
		}
		for _, v := range added {
			if err := q.RecordIglooRuntime(ctx, store.RecordIglooRuntimeParams{IglooID: id, Lang: v.Lang, Version: v.Version, Source: "repo"}); err != nil {
				return err
			}
		}
	}
	if len(told) == 0 {
		return nil
	}
	// Told once for each set of fallbacks, though pins are read at every start.
	// The terminal says it too (the agent's profile); the Iglu extension (§12.20, row 22) will.
	sent := true
	if s.Notices != nil {
		said := sha256.Sum256([]byte(strings.Join(told, " ")))
		sent, err = s.Notices.SendOnce(ctx, "igloo:"+id.String()+"/pins:"+dir+":"+hex.EncodeToString(said[:8]), []string{owner.String()}, notify.Notice{
			Kind: notify.IglooRuntimeFallback, Severity: "warning", Link: "/?igloo=" + id.String(),
			Title: dir + " pins a language version that is not allowed",
			Body:  strings.Join(told, " ") + " To ask for it, request access to Language versions in the igloo's Edit settings.",
		})
		if err != nil {
			return err
		}
	}
	if !sent {
		return nil
	}
	return event(ctx, q, id, "runtime.pin_fallback", map[string]any{"dir": dir, "pins": pins, "notes": told})
}

// RefreshPins reads the pins of every repository in a running igloo again
// and honours them (spec §12.22), for a pin changed or a repository cloned by
// hand since the start. by says who asked.
func (s *Service) RefreshPins(ctx context.Context, id string, by audit.Event) (Igloo, error) {
	ig, err := s.Get(ctx, id)
	if err != nil {
		return ig, err
	}
	if ig.Status != "running" {
		return Igloo{}, &Busy{Status: ig.Status}
	}
	agent, err := s.agent(ig.ID, ig.Ip, ig.AgentCertFingerprint, ig.AgentControlSealed)
	if err != nil {
		return Igloo{}, err
	}
	by.Action, by.TargetType, by.TargetID, by.Outcome = "igloo.refresh_languages", "igloo", ig.ID.String(), audit.Success
	by.Details = map[string]any{"owner": ig.OwnerID.String()}
	if err := s.honourAll(ctx, ig, agent); err != nil {
		slog.WarnContext(ctx, "repository pins could not be checked", "event", "igloo.pins_failed", "igloo_id", ig.ID.String(), "error", err.Error())
		by.Outcome, by.Details["reason"] = audit.Failure, err.Error()
		if auditErr := s.audit.Write(ctx, by); auditErr != nil {
			return Igloo{}, auditErr
		}
		// An agent from an older template may not know the call.
		return Igloo{}, &Refusal{Code: "pins_not_checked", Message: "The repositories' pins could not be checked. Stop and start the igloo, or move it to the newest template."}
	}
	return ig, s.audit.Write(ctx, by)
}

// honourAll honours the pins of every repository in the igloo.
func (s *Service) honourAll(ctx context.Context, ig Igloo, agent Agent) error {
	got, err := agent.Pins(ctx)
	if err != nil {
		return err
	}
	dirs := make([]string, 0, len(got.Repos))
	for dir := range got.Repos {
		dirs = append(dirs, dir)
	}
	slices.Sort(dirs)
	for _, dir := range dirs {
		if err := s.honourPins(ctx, ig.ID, ig.OwnerID, agent, dir, got.Repos[dir]); err != nil {
			return err
		}
	}
	return nil
}

// rereadPins honours the pins of every repository in a started igloo
// again, so a pin changed since the clone is installed or falls back
// (spec §12.22, "installed on demand"). A failure is logged, not fatal:
// the igloo works on its defaults.
// shortcut: an override Iglu wrote for a pin that is allowed now stays until
// the person deletes .mise.local.toml; drop it here if that turns out common.
func (s *Service) rereadPins(ctx context.Context, ig Igloo, agent Agent) {
	if err := s.honourAll(ctx, ig, agent); err != nil {
		slog.WarnContext(ctx, "repository pins could not be honoured at the start", "event", "igloo.pins_failed", "igloo_id", ig.ID.String(), "error", err.Error())
	}
}
