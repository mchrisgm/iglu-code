package igloos

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/store"
)

const (
	// SettingsVersions is how many versions of a person's editor settings
	// Iglu keeps (spec §26.1).
	SettingsVersions = 5
	// settingsEvery is how often a running igloo's settings are saved.
	settingsEvery = 30 * time.Minute
	// personalHold is longer than any one call to the agent takes.
	personalHold  = agentapi.CloneTimeout + agentapi.DotfilesTimeout + 5*time.Minute
	personalTries = 5
	// saveWait is how long stopping an igloo waits for its settings.
	saveWait = 20 * time.Second
)

// EditorSettings is a version of a person's editor settings.
type EditorSettings struct {
	ID        string
	UpdatedAt time.Time
	// Igloo is the name of the igloo it came from, empty once that is gone.
	Igloo string
	agentapi.EditorSettings
}

func settingsContext(id pgtype.UUID) []byte {
	return []byte("user_settings_sync.files_enc:" + id.String())
}

// settingsHash tells whether an igloo changed the settings it was given.
func settingsHash(s agentapi.EditorSettings) string {
	files := s.Files
	if files == nil {
		files = map[string]string{}
	}
	raw, _ := json.Marshal([]any{files, slices.Concat([]string{}, s.Extensions)}) // map keys are sorted
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func (s *Service) openSettings(v store.UserSettingsSync) (agentapi.EditorSettings, error) {
	var out agentapi.EditorSettings
	raw, err := s.keys.Open(v.FilesEnc, settingsContext(v.ID))
	if err == nil {
		err = json.Unmarshal(raw, &out.Files)
	}
	if err == nil {
		err = json.Unmarshal(v.ExtensionsJson, &out.Extensions)
	}
	return out, err
}

// SettingsVersions are a person's editor settings, newest first: new igloos
// start with the first.
func (s *Service) SettingsVersions(ctx context.Context, user string) ([]EditorSettings, error) {
	rows, err := store.New(s.pool).SettingsSyncVersions(ctx, toUUID(user))
	if err != nil {
		return nil, err
	}
	out := make([]EditorSettings, 0, len(rows))
	for _, r := range rows {
		v := EditorSettings{ID: r.ID.String(), UpdatedAt: r.UpdatedAt.Time, Igloo: r.IglooName}
		if v.EditorSettings, err = s.openSettings(store.UserSettingsSync{ID: r.ID, FilesEnc: r.FilesEnc, ExtensionsJson: r.ExtensionsJson}); err != nil {
			return nil, fmt.Errorf("editor settings %s: %w", v.ID, err)
		}
		out = append(out, v)
	}
	return out, nil
}

// UseSettings makes an earlier version the one new igloos start with, and
// reports whether the person has it.
func (s *Service) UseSettings(ctx context.Context, user, version string) (bool, error) {
	n, err := store.New(store.Route(s.pool)).UseSettingsSync(ctx, store.UseSettingsSyncParams{ID: toUUID(version), UserID: toUUID(user), Now: s.stamp()})
	return n > 0, err
}

// ClearSettings deletes every version of a person's editor settings and
// says how many there were.
func (s *Service) ClearSettings(ctx context.Context, user string) (int, error) {
	n, err := store.New(store.Route(s.pool)).ClearSettingsSync(ctx, toUUID(user))
	return int(n), err
}

// toUUID reads an id Iglu made; anything else matches no row.
func toUUID(id string) pgtype.UUID {
	var u pgtype.UUID
	_ = u.Scan(id)
	return u
}

func (s *Service) stamp() pgtype.Timestamptz {
	return pgtype.Timestamptz{Time: s.Now(), Valid: true}
}

// entitledTo says whether the owner's policies turn on key, a yes or no.
func (s *Service) entitledTo(ctx context.Context, owner pgtype.UUID, key string) (on bool, err error) {
	if s.Entitlements == nil {
		return false, nil
	}
	ents, err := s.Entitlements.For(ctx, owner.String())
	if err != nil {
		return false, err
	}
	if f, ok := ents[key]; ok {
		err = json.Unmarshal(f.Value, &on)
	}
	return on, err
}

// tooOld says whether the agent answered that it has no such route.
func tooOld(err error) bool {
	refused, ok := errors.AsType[*agentapi.Refused](err)
	return ok && refused.Status == http.StatusNotFound
}

var errTooOld = errors.New("the igloo's template is older than this feature; move the igloo to the template's current version")

// bringSettings gives a new igloo its owner's newest editor settings (spec
// §26.1) and notes what follows once it runs: their extensions and dotfiles.
// Only a database failure is returned: an igloo works without them.
func (s *Service) bringSettings(ctx context.Context, row store.ClaimEnrolledIglooRow, agent Agent) error {
	q := store.New(s.pool)
	start := store.StartIglooPersonalParams{IglooID: row.ID, MissingExtensions: []string{}, Now: s.stamp()}
	if row.RestoreFrom.Valid || row.DuplicateFrom != nil {
		// The disk has the settings and the dotfiles of its time.
		start.SavedHash = pgtype.Text{Valid: true}
		err := q.StartIglooPersonal(ctx, start)
		if err == nil && row.ImportNode.Valid { // those are of whoever had the igloo
			err = q.IglooPersonalTransferred(ctx, store.IglooPersonalTransferredParams{IglooID: row.ID, UserID: row.OwnerID})
		}
		return err
	}
	if row.MovedFrom.Valid {
		if old, err := q.IglooByID(ctx, row.MovedFrom); err == nil && old.Status == "running" {
			s.saveSettings(ctx, old)
		}
	}
	var err error
	if start.SavedHash, start.MissingExtensions, err = s.importSettings(ctx, row.ID, row.OwnerID, agent); err != nil {
		return err
	}
	start.ExtensionsDue = len(start.MissingExtensions) > 0
	_, err = q.UserDotfiles(ctx, row.OwnerID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	start.DotfilesDue = err == nil
	return q.StartIglooPersonal(ctx, start)
}

// importSettings writes the owner's newest settings into an igloo. It
// returns the igloo's new saved_hash and the extensions still to install.
func (s *Service) importSettings(ctx context.Context, id, owner pgtype.UUID, agent Agent) (hash pgtype.Text, missing []string, err error) {
	missing = []string{}
	if on, err := s.entitledTo(ctx, owner, "sync.settings_sync"); err != nil || !on {
		return pgtype.Text{}, missing, err
	}
	q := store.New(s.pool)
	v, err := q.LatestSettingsSync(ctx, owner)
	if errors.Is(err, pgx.ErrNoRows) {
		return pgtype.Text{String: settingsHash(agentapi.EditorSettings{}), Valid: true}, missing, nil
	}
	if err != nil {
		return pgtype.Text{}, missing, err
	}
	settings, err := s.openSettings(v)
	if err == nil {
		err = agent.ImportSettings(ctx, settings.Files)
	}
	if err != nil {
		if ctx.Err() != nil {
			return pgtype.Text{}, missing, err
		}
		if tooOld(err) {
			err = errTooOld
		}
		// An empty hash: what this igloo has must not replace the settings it did not get.
		return pgtype.Text{Valid: true}, missing, event(ctx, q, id, "settings.failed", map[string]any{"error": err.Error()})
	}
	return pgtype.Text{String: v.Hash, Valid: true}, append(missing, settings.Extensions...),
		event(ctx, q, id, "settings.imported", map[string]any{"files": len(settings.Files), "extensions": len(settings.Extensions)})
}

// saveSettings saves an igloo's editor settings before it stops, as far as
// it can: the stop goes ahead without them.
func (s *Service) saveSettings(ctx context.Context, ig Igloo) {
	ctx, cancel := context.WithTimeout(ctx, saveWait)
	defer cancel()
	agent, err := s.agent(ig.ID, ig.Ip, ig.AgentCertFingerprint, ig.AgentControlSealed)
	if err == nil {
		err = s.exportSettings(ctx, ig, agent)
	}
	if err != nil {
		slog.Warn("the igloo's editor settings were not saved", "event", "igloo.settings_not_saved", "igloo_id", ig.ID.String(), "error", err.Error())
	}
}

// exportSettings keeps the igloo's editor settings as its owner's newest, if
// the igloo changed them since the two last agreed. An igloo that only has
// older ones never replaces what another saved since, and one that was cut off
// may be compromised, so its settings stay where they are.
func (s *Service) exportSettings(ctx context.Context, ig Igloo, agent Agent) error {
	if ig.NetworkCutAt.Valid {
		return nil
	}
	q := store.New(s.pool)
	checked := func() error {
		return q.IglooSettingsChecked(ctx, store.IglooSettingsCheckedParams{IglooID: ig.ID, Now: s.stamp()})
	}
	if on, err := s.entitledTo(ctx, ig.OwnerID, "sync.settings_sync"); err != nil || !on {
		return errors.Join(err, checked())
	}
	p, err := q.IglooPersonal(ctx, ig.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil // stopped before its first look
	}
	if err != nil {
		return err
	}
	got, err := agent.ExportSettings(ctx)
	if tooOld(err) {
		return checked()
	}
	if err != nil {
		if _, said := errors.AsType[*agentapi.Refused](err); said {
			n, serr := q.IglooSettingsNotExported(ctx, store.IglooSettingsNotExportedParams{IglooID: ig.ID, Problem: err.Error()})
			if serr == nil && n > 0 {
				serr = event(ctx, q, ig.ID, "settings.not_saved", map[string]any{"error": err.Error()})
			}
			return errors.Join(serr, checked())
		}
		return errors.Join(err, checked())
	}
	if got.Extensions, err = s.withoutRepos(ctx, ig, got.Extensions); err != nil {
		return err
	}
	// What the igloo could not have stays on the person's list.
	got.Extensions = slices.Concat(got.Extensions, p.MissingExtensions)
	slices.Sort(got.Extensions)
	got.Extensions = slices.Compact(got.Extensions)
	hash := settingsHash(got)
	if p.SavedHash.Valid && p.SavedHash.String == hash {
		return checked()
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		n, err := q.IglooSettingsExported(ctx, store.IglooSettingsExportedParams{IglooID: ig.ID, SavedHash: pgtype.Text{String: hash, Valid: true}, Was: p.SavedHash, Now: s.stamp()})
		if err != nil || n == 0 {
			return err
		}
		last, err := q.LatestSettingsSync(ctx, ig.OwnerID)
		none := errors.Is(err, pgx.ErrNoRows)
		switch {
		case err != nil && !none:
			return err
		case len(got.Files)+len(got.Extensions) == 0, last.Hash == hash,
			p.SavedHash.Valid && p.SavedHash.String == "", !p.SavedHash.Valid && !none:
			return nil
		}
		return s.keepSettings(ctx, q, ig, got, hash)
	})
}

// withoutRepos leaves out the extensions that are in the igloo for its
// repository, unless the person has them on their own list too.
func (s *Service) withoutRepos(ctx context.Context, ig Igloo, ids []string) ([]string, error) {
	setup, err := s.SetupOf(ctx, ig.ID)
	if err != nil || setup == nil || len(setup.Config.Extensions) == 0 {
		return ids, err
	}
	var own agentapi.EditorSettings
	v, err := store.New(s.pool).LatestSettingsSync(ctx, ig.OwnerID)
	if err == nil {
		own, err = s.openSettings(v)
	}
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return ids, err
	}
	return slices.DeleteFunc(slices.Clone(ids), func(id string) bool {
		return slices.Contains(setup.Config.Extensions, strings.ToLower(id)) && !slices.Contains(own.Extensions, id)
	}), nil
}

// keepSettings adds a version and drops the oldest past SettingsVersions.
func (s *Service) keepSettings(ctx context.Context, q *store.Queries, ig Igloo, got agentapi.EditorSettings, hash string) error {
	id := pgtype.UUID{Bytes: uuid.New(), Valid: true}
	files, err := json.Marshal(got.Files)
	if err != nil {
		return err
	}
	sealed, err := s.keys.Seal(files, settingsContext(id))
	if err != nil {
		return err
	}
	extensions, err := json.Marshal(append([]string{}, got.Extensions...))
	if err != nil {
		return err
	}
	if err := q.InsertSettingsSync(ctx, store.InsertSettingsSyncParams{ID: id, UserID: ig.OwnerID, FilesEnc: sealed, ExtensionsJson: extensions, Hash: hash, UpdatedAt: s.stamp(), SourceIglooID: ig.ID}); err != nil {
		return err
	}
	return q.PruneSettingsSync(ctx, store.PruneSettingsSyncParams{UserID: ig.OwnerID, Keep: SettingsVersions})
}

// TendPersonal installs the extensions and applies the dotfiles running
// igloos still lack, and saves their editor settings every half hour. Each
// igloo is worked on beside the loop, as many at once as slots holds.
func (s *Service) TendPersonal(slots chan struct{}) func(context.Context) error {
	return func(ctx context.Context) error {
		free := cap(slots) - len(slots)
		if free == 0 {
			return nil
		}
		q := store.New(s.pool)
		if err := q.EnsureIglooPersonal(ctx, s.stamp()); err != nil {
			return err
		}
		at := func(d time.Duration) pgtype.Timestamptz {
			return pgtype.Timestamptz{Time: s.Now().Add(d), Valid: true}
		}
		rows, err := q.ClaimIglooPersonal(ctx, store.ClaimIglooPersonalParams{Now: at(0), Until: at(personalHold), ExportBefore: at(-settingsEvery), Most: int32(free)}) //nolint:gosec // G115: a handful
		if err != nil {
			return err
		}
		for _, row := range rows {
			slots <- struct{}{} // only this loop fills them, so it does not wait
			go func() {
				defer func() { <-slots }()
				s.tendOne(ctx, row.Igloo, row.IglooPersonal)
			}()
		}
		return nil
	}
}

// tendOne does what one igloo still needs and lets go of it. Something that
// may pass, such as an agent that does not answer, is tried again.
func (s *Service) tendOne(ctx context.Context, ig Igloo, p store.IglooPersonal) {
	err := s.tend(ctx, ig, p)
	// Iglu may be stopping: the next one then carries on at once.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	q := store.New(s.pool)
	hold := store.HoldIglooPersonalParams{IglooID: ig.ID, Until: s.stamp()}
	if err != nil {
		slog.WarnContext(ctx, "an igloo's personal settings are not done", "event", "igloo.personal_failed", "igloo_id", ig.ID.String(), "try", p.Tries+1, "error", err.Error())
		hold.Tries = p.Tries + 1
		hold.Until.Time = hold.Until.Time.Add(time.Duration(hold.Tries) * time.Minute)
		if hold.Tries >= personalTries {
			hold.Tries = 0
			err = s.giveUp(ctx, ig, p, err)
		} else {
			err = nil
		}
	}
	if err = errors.Join(err, q.HoldIglooPersonal(ctx, hold)); err != nil {
		slog.ErrorContext(ctx, "an igloo's personal settings were not recorded", "event", "igloo.personal_not_recorded", "igloo_id", ig.ID.String(), "error", err.Error())
	}
}

// giveUp drops what is left to do and tells the person why.
func (s *Service) giveUp(ctx context.Context, ig Igloo, was store.IglooPersonal, reason error) error {
	q := store.New(s.pool)
	left, err := q.IglooPersonal(ctx, ig.ID)
	if err != nil {
		return err
	}
	if left.FilesDue || left.ExtensionsDue || left.RepoExtensionsDue {
		err = event(ctx, q, ig.ID, "settings.failed", map[string]any{"error": reason.Error()})
	}
	if was.DotfilesDue && left.DotfilesDue {
		err = errors.Join(err, event(ctx, q, ig.ID, "dotfiles.failed", map[string]any{"error": reason.Error()}))
	}
	return errors.Join(err, q.IglooPersonalDone(ctx, store.IglooPersonalDoneParams{IglooID: ig.ID}))
}

func (s *Service) tend(ctx context.Context, ig Igloo, p store.IglooPersonal) error {
	agent, err := s.agent(ig.ID, ig.Ip, ig.AgentCertFingerprint, ig.AgentControlSealed)
	if err != nil {
		return err
	}
	q := store.New(s.pool)
	if p.FilesDue { // the igloo was reset
		var hash pgtype.Text
		if hash, p.MissingExtensions, err = s.importSettings(ctx, ig.ID, ig.OwnerID, agent); err != nil {
			return err
		}
		if err := q.IglooSettingsImported(ctx, store.IglooSettingsImportedParams{IglooID: ig.ID, SavedHash: hash, MissingExtensions: p.MissingExtensions, Now: s.stamp()}); err != nil {
			return err
		}
	}
	if p.ExtensionsDue {
		if err := s.installExtensions(ctx, ig, agent, p.MissingExtensions, "settings.extensions"); err != nil {
			return err
		}
		if err := q.IglooPersonalDone(ctx, store.IglooPersonalDoneParams{IglooID: ig.ID, RepoExtensions: true, Dotfiles: true}); err != nil {
			return err
		}
	}
	if p.RepoExtensionsDue {
		setup, err := s.SetupOf(ctx, ig.ID)
		if err != nil {
			return err
		}
		if setup != nil {
			if err := s.installExtensions(ctx, ig, agent, setup.Config.Extensions, "setup.extensions"); err != nil {
				return err
			}
		}
		if err := q.IglooPersonalDone(ctx, store.IglooPersonalDoneParams{IglooID: ig.ID, Dotfiles: true}); err != nil {
			return err
		}
	}
	if p.DotfilesDue {
		if err := s.applyDotfiles(ctx, ig, agent); err != nil {
			return err
		}
		if err := q.IglooPersonalDone(ctx, store.IglooPersonalDoneParams{IglooID: ig.ID}); err != nil {
			return err
		}
	}
	if !p.ExportedAt.Time.After(s.Now().Add(-settingsEvery)) {
		return s.exportSettings(ctx, ig, agent)
	}
	return nil
}

// installExtensions installs the extensions of a person or a repository that
// the igloo's policy allows (spec §26.1, §11.1) and lists the others in its
// events, as kind.
func (s *Service) installExtensions(ctx context.Context, ig Igloo, agent Agent, ids []string, kind string) error {
	if len(ids) == 0 {
		return nil
	}
	cfg, err := s.agentConfig(ctx, ig.ID, ig.OwnerID, ig.WorkspaceKind, ig.SettingsJson)
	if err != nil {
		return err
	}
	q := store.New(s.pool)
	installed, skipped, failed := []string{}, []string{}, []map[string]string{}
	for _, id := range ids {
		if !extensionAllowed(cfg.ExtensionsAllowed, id) {
			skipped = append(skipped, id)
			continue
		}
		if err := q.HoldIglooPersonal(ctx, store.HoldIglooPersonalParams{IglooID: ig.ID, Until: pgtype.Timestamptz{Time: s.Now().Add(personalHold), Valid: true}}); err != nil {
			return err
		}
		got, err := agent.InstallExtension(ctx, id)
		refused, said := errors.AsType[*agentapi.Refused](err)
		switch {
		case tooOld(err):
			return event(ctx, q, ig.ID, "settings.failed", map[string]any{"error": errTooOld.Error()})
		case said:
			failed = append(failed, map[string]string{"id": id, "error": refused.Message})
			continue
		case err != nil:
			return err
		}
		installed = append(installed, id)
		if got.Shipped {
			continue // this igloo's exports do not list it, so it stays noted
		}
		if err := q.IglooExtensionInstalled(ctx, store.IglooExtensionInstalledParams{IglooID: ig.ID, Extension: id}); err != nil {
			return err
		}
	}
	return event(ctx, q, ig.ID, kind, map[string]any{"installed": installed, "skipped": skipped, "failed": failed})
}

// extensionAllowed reads the editor's own rule (extensionsAllowed), for the
// installs that Iglu asks for.
func extensionAllowed(rule map[string]bool, id string) bool {
	if on, named := rule[id]; named {
		return on
	}
	return rule == nil || rule["*"]
}

// Dotfiles is the repository a person's new igloos get their dotfiles from
// (spec §26.2).
type Dotfiles struct {
	Provider, Repo, Script string
	UpdatedAt              time.Time
}

// DefaultScript is the script a dotfiles repository is asked to have.
const DefaultScript = "install.sh"

// DotfilesOf is the person's choice, or nil.
func (s *Service) DotfilesOf(ctx context.Context, user string) (*Dotfiles, error) {
	d, err := store.New(s.pool).UserDotfiles(ctx, toUUID(user))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &Dotfiles{Provider: d.Provider, Repo: d.Repo, Script: d.Script, UpdatedAt: d.UpdatedAt.Time}, err
}

// SetDotfiles keeps the person's choice; a repository they may not clone is
// a Refusal.
func (s *Service) SetDotfiles(ctx context.Context, user string, d Dotfiles) error {
	uid := toUUID(user)
	if !agentapi.ValidScript(d.Script) {
		return &Refusal{Code: "bad_script", Message: "The script must be a path inside the repository, such as " + DefaultScript + "."}
	}
	if _, err := s.cloneRequest(ctx, uid, RepoRef{Provider: d.Provider, Repo: d.Repo}); err != nil {
		return err
	}
	return store.New(store.Route(s.pool)).SetUserDotfiles(ctx, store.SetUserDotfilesParams{UserID: uid, Provider: d.Provider, Repo: d.Repo, Script: d.Script, Now: s.stamp()})
}

// ClearDotfiles forgets the person's choice and says whether there was one.
func (s *Service) ClearDotfiles(ctx context.Context, user string) (bool, error) {
	n, err := store.New(store.Route(s.pool)).DeleteUserDotfiles(ctx, toUUID(user))
	return n > 0, err
}

// applyDotfiles has the igloo clone the owner's dotfiles and run their
// script, and records what it printed. A script that fails is the person's
// to fix, so it is reported and not run again.
func (s *Service) applyDotfiles(ctx context.Context, ig Igloo, agent Agent) error {
	q := store.New(s.pool)
	d, err := q.UserDotfiles(ctx, ig.OwnerID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if on, err := s.entitledTo(ctx, ig.OwnerID, "sync.dotfiles"); err != nil || !on {
		return err
	}
	var got agentapi.DotfilesResult
	clone, err := s.cloneRequest(ctx, ig.OwnerID, RepoRef{Provider: d.Provider, Repo: d.Repo})
	if err == nil {
		// Before git runs, as for a clone (cloneInto).
		if err := q.AddIglooProvider(ctx, store.AddIglooProviderParams{ID: ig.ID, Provider: d.Provider}); err != nil {
			return err
		}
		got, err = agent.ApplyDotfiles(ctx, agentapi.DotfilesRequest{URL: clone.URL, Authorization: clone.Authorization, Script: d.Script})
	}
	_, refusal := errors.AsType[*Refusal](err)
	_, refused := errors.AsType[*agentapi.Refused](err)
	switch {
	case tooOld(err):
		got.Problem = errTooOld.Error()
	case refusal || refused:
		got.Problem = err.Error()
	case err != nil:
		return err
	}
	details := map[string]any{"provider": d.Provider, "repo": d.Repo, "script": got.Script, "linked": append([]string{}, got.Linked...), "output": lastRunes(got.Output, 4000)}
	if got.Problem == "" {
		return event(ctx, q, ig.ID, "dotfiles.applied", details)
	}
	details["error"] = got.Problem
	if err := event(ctx, q, ig.ID, "dotfiles.failed", details); err != nil || s.Notices == nil {
		return err
	}
	_, err = s.Notices.Send(ctx, []string{ig.OwnerID.String()}, notify.Notice{
		Kind: notify.IglooCloneFailed, Severity: "warning", Link: "/?igloo=" + ig.ID.String(),
		Title: "Your dotfiles were not applied to " + ig.Name, Body: d.Repo + ": " + got.Problem,
	})
	return err
}

// lastRunes is the end of text, at most n characters of it.
func lastRunes(text string, n int) string {
	r := []rune(text)
	return string(r[max(0, len(r)-n):])
}
