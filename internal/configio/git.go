package configio

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// GitRepo is the repository Iglu's configuration goes to (spec §13.4,
// configuration as code).
type GitRepo struct{ URL, Branch, Token string }

// GitHost opens repositories: Git for real, MockGit in mock mode. An error a
// person can act on is a *Problem.
type GitHost interface {
	Open(ctx context.Context, repo GitRepo) (GitBranch, error)
}

// GitBranch is a branch as it was when it was opened, with Iglu's commits.
type GitBranch interface {
	// Head is the newest commit, empty in a repository without any.
	Head() string
	// Files are the YAML files in the folders of a bundle, by path.
	Files() map[string][]byte
	// Commit writes files, or deletes those without a body, in one commit on
	// top of Head, which it then is. ErrGitMoved when the branch has a newer
	// commit by now.
	Commit(ctx context.Context, message string, files map[string][]byte) (string, error)
}

// ErrGitMoved is a commit made on a branch that has moved on.
var ErrGitMoved = errors.New("configio: the branch has a newer commit")

// gitKinds are what goes to the repository: what admins configure. A git
// history keeps what it is given for ever, so people's own igloos, projects,
// invitations and group memberships stay out of it.
var gitKinds = slices.DeleteFunc(slices.Clone(Kinds), func(k string) bool { return k == "pending_users" || k == "igloos" || k == "projects" })

// gitCheckEvery is how often the repository is read when nothing changed in
// Iglu, to see edits made there.
const gitCheckEvery = 10 * time.Minute

// GitDrift is a file edited in the repository since Iglu and it last agreed:
// "edited", "added" or "removed".
type GitDrift struct {
	Path   string `json:"path"`
	Change string `json:"change"`
}

// GitStatus is where configuration as code stands.
type GitStatus struct {
	Repo, Branch string // Repo is empty when it is off
	Commit       string // the last one Iglu made there
	CommittedAt  time.Time
	CheckedAt    time.Time
	Problem      string
	Drift        []GitDrift
}

// GitSync keeps the repository with Iglu's configuration.
type GitSync struct {
	Exporter *Exporter
	Host     GitHost
	// Repo reads the settings; its URL is empty when they name none.
	Repo func(ctx context.Context) (GitRepo, error)
}

// Status is where it stands, as of the last check.
func (g *GitSync) Status(ctx context.Context) (GitStatus, error) {
	repo, err := g.Repo(ctx)
	out := GitStatus{Repo: repo.URL, Branch: repo.Branch, Drift: []GitDrift{}}
	var p *Problem
	if errors.As(err, &p) {
		out.Problem = p.Message
	} else if err != nil {
		return out, err
	}
	row, err := store.New(g.Exporter.Pool).ConfigGit(ctx)
	if err != nil {
		return out, fmt.Errorf("configio: git: %w", err)
	}
	if row.Repo != repo.URL || row.Branch != repo.Branch {
		return out, nil // not looked at since the settings changed
	}
	if out.Problem == "" {
		out.Problem = row.Problem
	}
	out.Commit, out.CommittedAt, out.CheckedAt = row.CommitSha, row.CommittedAt.Time, row.CheckedAt.Time
	return out, json.Unmarshal(row.DriftJson, &out.Drift)
}

// Tick is the background pass: when a change was applied in Iglu, or the
// repository was not looked at for a while, it commits what Iglu changed and
// notes what was edited there. A problem with the repository is kept for the
// admins rather than returned.
func (g *GitSync) Tick(ctx context.Context) error {
	repo, err := g.Repo(ctx)
	var p *Problem
	if repo.URL == "" || err != nil && !errors.As(err, &p) {
		return err
	}
	return pgx.BeginFunc(ctx, g.Exporter.Pool, func(tx pgx.Tx) error {
		row, err := store.New(tx).ClaimConfigGit(ctx, store.ClaimConfigGitParams{Repo: repo.URL, Branch: repo.Branch, EverySeconds: int32(gitCheckEvery / time.Second)})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("configio: git: %w", err)
		}
		if p != nil {
			return g.fail(ctx, tx, afresh(row, repo), p)
		}
		_, err = g.sync(ctx, tx, afresh(row, repo), repo)
		return err
	})
}

// Propose is "propose from git" (spec §13.4): the repository's files now, as
// a bundle checked for import. It is unsigned, since anyone who may push
// there could have written it. by is the proposer's id.
func (g *GitSync) Propose(ctx context.Context, by string) (Validation, string, error) {
	repo, err := g.Repo(ctx)
	if err != nil {
		return Validation{}, "", err
	}
	if repo.URL == "" {
		return Validation{}, "", &Problem{"Name the repository first, in the setting “Configuration repository”."}
	}
	var branch GitBranch
	var refused *Problem
	err = pgx.BeginFunc(ctx, g.Exporter.Pool, func(tx pgx.Tx) error {
		row, err := store.New(tx).LockConfigGit(ctx)
		if err != nil {
			return fmt.Errorf("configio: git: %w", err)
		}
		// What Iglu has not committed yet goes first, or the proposal would
		// put it back.
		row = afresh(row, repo)
		if branch, err = g.sync(ctx, tx, row, repo); err == nil && branch == nil {
			saved, err := store.New(tx).ConfigGit(ctx)
			refused = &Problem{saved.Problem}
			return err
		}
		return err
	})
	if err != nil {
		return Validation{}, "", err
	}
	if refused != nil {
		return Validation{}, "", refused
	}
	files := owned(branch.Files())
	m := Manifest{IgluVersion: g.Exporter.Version, SchemaVersion: SchemaVersion, ExportedAt: g.Exporter.Now().UTC().Truncate(time.Second),
		Exporter: Person{Name: fmt.Sprintf("git commit %.12s on %s", branch.Head(), repo.Branch)}, Selection: gitSelection(), Format: "yaml", Counts: map[string]int{}}
	paths := slices.Sorted(maps.Keys(files))
	bodies := make([][]byte, len(paths))
	for i, path := range paths {
		bodies[i] = files[path]
		m.Files = append(m.Files, FileHash{Path: path, SHA256: digest(files[path])})
		m.Counts[kindOf(path)]++
	}
	bundle, err := pack(m, bodies, nil)
	if err != nil {
		return Validation{}, "", err
	}
	v, err := g.Exporter.Validate(ctx, bundle, by)
	return v, branch.Head(), err
}

func gitSelection() Selection {
	return Selection{Settings: []string{"all"}, Kinds: gitKinds, PolicyVersions: "current"}
}

// afresh is the row, or an empty one when it is about another repository.
func afresh(row store.ConfigGit, repo GitRepo) store.ConfigGit {
	if row.Repo == repo.URL && row.Branch == repo.Branch {
		return row
	}
	return store.ConfigGit{Repo: repo.URL, Branch: repo.Branch, AgreedJson: []byte(`{}`), DriftJson: []byte(`[]`)}
}

// sync commits what changed in Iglu and saves what was edited in the
// repository. It returns the branch as it is after that, or nil when the
// repository has a problem, which it saves.
func (g *GitSync) sync(ctx context.Context, tx pgx.Tx, row store.ConfigGit, repo GitRepo) (GitBranch, error) {
	branch, err := g.reconcile(ctx, tx, &row, repo)
	if errors.Is(err, ErrGitMoved) {
		branch, err = g.reconcile(ctx, tx, &row, repo)
	}
	var p *Problem
	if errors.As(err, &p) {
		return nil, g.fail(ctx, tx, row, p)
	}
	if errors.Is(err, ErrGitMoved) {
		return nil, g.fail(ctx, tx, row, &Problem{"The branch kept changing while Iglu wrote to it. Iglu tries again by itself."})
	}
	return branch, err
}

func (g *GitSync) fail(ctx context.Context, tx pgx.Tx, row store.ConfigGit, p *Problem) error {
	if row.Problem != p.Message {
		slog.WarnContext(ctx, "the configuration repository has a problem", "event", "config.git_failed", "problem", p.Message)
	}
	row.Problem = p.Message
	return save(ctx, tx, row)
}

func save(ctx context.Context, tx pgx.Tx, row store.ConfigGit) error {
	if err := store.New(tx).SaveConfigGit(ctx, store.SaveConfigGitParams{Repo: row.Repo, Branch: row.Branch, CommitSha: row.CommitSha, CommittedAt: row.CommittedAt,
		AgreedJson: row.AgreedJson, DriftJson: row.DriftJson, Problem: row.Problem}); err != nil {
		return fmt.Errorf("configio: git: %w", err)
	}
	return nil
}

func (g *GitSync) reconcile(ctx context.Context, tx pgx.Tx, row *store.ConfigGit, repo GitRepo) (GitBranch, error) {
	branch, err := g.Host.Open(ctx, repo)
	if err != nil {
		return nil, err
	}
	if branch.Head() == "" { // emptied, or new: everything goes in again
		row.AgreedJson, row.CommitSha, row.CommittedAt = []byte(`{}`), "", pgtype.Timestamptz{}
	}
	ours, applied, err := g.export(ctx)
	if err != nil {
		return nil, err
	}
	agreed := map[string]string{}
	if err := json.Unmarshal(row.AgreedJson, &agreed); err != nil {
		return nil, fmt.Errorf("configio: git: %w", err)
	}
	plan := compare(ours, owned(branch.Files()), agreed)
	if len(plan.files) > 0 {
		named := applied
		if row.CommitSha == "" { // the first commit carries every change ever made
			named = nil
		}
		// The signed manifest says what Iglu's whole export was at this commit.
		plan.files["manifest.yaml"], plan.files["manifest.sig"] = ours["manifest.yaml"], ours["manifest.sig"]
		commit, err := branch.Commit(ctx, gitMessage(row.CommitSha == "", named), plan.files)
		if err != nil {
			return nil, err
		}
		row.CommitSha, row.CommittedAt = commit, pgtype.Timestamptz{Time: g.Exporter.Now(), Valid: true}
		delete(plan.files, "manifest.yaml")
		delete(plan.files, "manifest.sig")
		if err := g.audit(ctx, "config.git_commit", map[string]any{"repo": repo.URL, "branch": repo.Branch, "commit": commit,
			"counts": perKind(maps.Keys(plan.files)), "change_requests": named, "selection": gitSelection()}); err != nil {
			return nil, err
		}
	}
	// Changes kept out by an edit there wait for the commit that can carry them.
	if len(applied) > 0 && (len(plan.files) > 0 || len(plan.drift) == 0) {
		ids := make([]pgtype.UUID, len(applied))
		for i, id := range applied {
			if err := ids[i].Scan(id); err != nil {
				return nil, fmt.Errorf("configio: git: %w", err)
			}
		}
		if err := store.New(tx).SetGitCommit(ctx, store.SetGitCommitParams{GitCommit: branch.Head(), Ids: ids}); err != nil {
			return nil, fmt.Errorf("configio: git: %w", err)
		}
	}
	drift, err := json.Marshal(plan.drift)
	if err != nil {
		return nil, err
	}
	var before []GitDrift
	if err := json.Unmarshal(row.DriftJson, &before); err != nil {
		return nil, fmt.Errorf("configio: git: %w", err)
	}
	if len(plan.drift) > 0 && !slices.Equal(before, plan.drift) {
		edited := make([]string, len(plan.drift))
		for i, d := range plan.drift {
			edited[i] = d.Path
		}
		if err := g.audit(ctx, "config.git_drift", map[string]any{"repo": repo.URL, "branch": repo.Branch, "commit": branch.Head(),
			"counts": perKind(slices.Values(edited))}); err != nil {
			return nil, err
		}
	}
	if row.AgreedJson, err = json.Marshal(plan.agreed); err != nil {
		return nil, err
	}
	row.DriftJson, row.Problem = drift, ""
	return branch, save(ctx, tx, *row)
}

// export is Iglu's configuration as the files of a signed bundle, and the
// applied change requests no commit carries yet, all of them in the files.
func (g *GitSync) export(ctx context.Context) (map[string][]byte, []string, error) {
	pending := func() ([]string, error) {
		rows, err := store.New(g.Exporter.Pool).ChangesForGit(ctx)
		out := make([]string, len(rows))
		for i, id := range rows {
			out[i] = id.String()
		}
		return out, err
	}
	for {
		before, err := pending()
		if err != nil {
			return nil, nil, fmt.Errorf("configio: git: %w", err)
		}
		bundle, _, err := g.Exporter.export(ctx, gitSelection(), "yaml", Person{Name: "Iglu (configuration as code)"}, nil, "")
		if err != nil {
			return nil, nil, err
		}
		after, err := pending()
		if err != nil {
			return nil, nil, fmt.Errorf("configio: git: %w", err)
		}
		if !slices.Equal(before, after) {
			continue // one applied meanwhile; the files may hold half of it
		}
		_, files, _, err := Read(bundle)
		return files, after, err
	}
}

func (g *GitSync) audit(ctx context.Context, action string, details map[string]any) error {
	if g.Exporter.Audit == nil {
		return nil
	}
	return g.Exporter.Audit.Write(ctx, audit.Event{Action: action, Outcome: audit.Success, Details: details})
}

// perKind counts files by kind. The audit log gets these and the commit, not
// the paths, which can hold a person's sign-in name.
func perKind(paths iter.Seq[string]) map[string]int {
	out := map[string]int{}
	for path := range paths {
		out[kindOf(path)]++
	}
	return out
}

// gitMessage names the change requests a commit carries, and nobody: a
// history cannot forget a person.
//
// shortcut: changes applied within one pass share a commit; give each its
// own once Iglu can export as of a change request.
func gitMessage(first bool, applied []string) string {
	switch {
	case first:
		return "Add Iglu's configuration\n"
	case len(applied) == 0:
		return "Update Iglu's configuration\n\nChanged outside a change request, such as by an upgrade of Iglu.\n"
	case len(applied) == 1:
		return "Apply change request " + applied[0] + "\n"
	}
	return fmt.Sprintf("Apply %d change requests\n\nChange requests:\n- %s\n", len(applied), strings.Join(applied, "\n- "))
}

// gitPlan is what a comparison asks for: the files to write, or to delete
// when they have no body, the files edited in the repository, and what both
// sides agree on after the commit.
type gitPlan struct {
	files  map[string][]byte
	drift  []GitDrift
	agreed map[string]string
}

// compare sets Iglu's files against the repository's, file by file. A file
// the repository still has as last agreed takes Iglu's change; one edited
// there is never written over.
func compare(ours, theirs map[string][]byte, agreed map[string]string) gitPlan {
	plan := gitPlan{files: map[string][]byte{}, drift: []GitDrift{}, agreed: map[string]string{}}
	mine, yours := byPath(ours), byPath(theirs)
	all := maps.Clone(ours)
	maps.Copy(all, theirs)
	for _, path := range slices.Sorted(maps.Keys(all)) {
		if kindOf(path) == "" {
			continue // the manifest
		}
		body, here := ours[path]
		there, exists := theirs[path]
		last, known := agreed[path]
		a, readable := mine[path], yours[path]
		switch {
		case here && exists && readable != nil && a != nil && same(a.kind, a.generic, readable.generic):
			plan.agreed[path] = digest(there)
		case exists && digest(there) == last || !exists && !known:
			plan.files[path] = body // nil when Iglu has it no more
			if here {
				plan.agreed[path] = digest(body)
			}
		default:
			change := "edited"
			if !exists {
				change = "removed"
			} else if !here && !known {
				change = "added"
			}
			plan.drift = append(plan.drift, GitDrift{Path: path, Change: change})
			if known {
				plan.agreed[path] = last
			}
		}
	}
	return plan
}

// byPath reads files into plain values; one that cannot be read is missing.
func byPath(files map[string][]byte) map[string]*object {
	m := Manifest{Selection: gitSelection(), Format: "yaml"}
	for path := range files {
		if kindOf(path) != "" {
			m.Files = append(m.Files, FileHash{Path: path})
		}
	}
	objects, _ := decode(m, files)
	out := make(map[string]*object, len(objects))
	for i := range objects {
		out[objects[i].path+".yaml"] = &objects[i]
	}
	return out
}

// owned are the repository's files Iglu keeps there. Anything else is not
// Iglu's to read or delete.
func owned(files map[string][]byte) map[string][]byte {
	out := map[string][]byte{}
	for path, body := range files {
		if kind := kindOf(path); kind != "" && selected(gitSelection(), kind) {
			out[path] = body
		}
	}
	return out
}

// kindOf is the kind of object a YAML file of a bundle holds, or empty.
func kindOf(path string) string {
	folder, _, ok := strings.Cut(path, "/")
	if !ok || !strings.HasSuffix(path, ".yaml") {
		return ""
	}
	return folders[folder]
}

func digest(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
