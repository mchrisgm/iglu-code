package igloos

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/runtimes"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// NameRule is what an igloo name must look like (the igloos.name check in
// migration 00026).
var NameRule = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,62}[a-z0-9]$`)

// NewIgloo is an igloo to make, its settings already checked against the
// owner's entitlements.
type NewIgloo struct {
	Owner       string
	Name        string
	Description string
	Template    string
	Repos       []RepoRef
	Settings    map[string]json.RawMessage
	// MovedFrom is the igloo whose work folder the new one copies once it is
	// configured ("Move to new template", spec §12.7); empty for none.
	MovedFrom string
	// Runtimes are the language versions chosen in the dialog, which the
	// first configure installs (spec §12.22).
	Runtimes map[string]runtimes.Choice
	// BillingGroup is the group the igloo counts against for pooled quotas
	// (spec §5.8, §14.2); empty for none.
	BillingGroup string
	// MaxIgloos, MaxPRs and MaxRunning are the owner's count limits.
	MaxIgloos, MaxPRs, MaxRunning int
	// PR is the pull request the igloo is for, and the first of Repos checks
	// it out (spec §11.2); nil for a normal igloo.
	PR *PR
	// Providers are the source-control providers of repositories already on
	// the disk the igloo gets (a move or a restore), besides those of Repos.
	Providers []string
	// Project is the project the igloo is made for (spec §10.1); empty for
	// none. The caller checks the owner may use it.
	Project string
	// RestoreFrom is the backup the igloo is restored from instead of its
	// template being cloned ("Restore as new igloo", spec §15.3), and
	// TemplateVersion the version that backup was built from; empty for none.
	RestoreFrom, TemplateVersion string
	// Practice is the tutorial a practice igloo is for (spec §29.3); empty
	// for a normal igloo. A practice igloo skips the count limits and
	// takes from the practice pool.
	Practice string
	// Setup, if set, is what the first of Repos declares for its igloos (spec
	// §11.1), read and checked by the caller. SetupFrom is the igloo whose
	// setup the new one keeps, as its work folder comes along; empty for none.
	Setup     *RepoSetup
	SetupFrom string
	// Copy, if set, is the igloo whose disk the new one copies instead of its
	// template's (Duplicate, spec §25.1), and CopyJobs brings its jobs along,
	// turned off. ApprovedFor is the person whose approval to duplicate it is
	// used up; empty when their policies ask for none.
	Copy        *CopyOf
	CopyJobs    bool
	ApprovedFor string
	// Import, if set, is the full export that RestoreFrom names (spec §25.3).
	Import *ImportOf
	// HadAdmin says that an administrator may have changed the disk it starts
	// from, which matters in Windows (spec §12.18).
	HadAdmin bool
	// Reason is why an admin makes the copy or the import, for the audit log.
	Reason string
}

// LatestTemplate is the version of a template that new igloos get.
type LatestTemplate = store.LatestTemplatesRow

// Templates lists the version of every template that new igloos get:
// the newest that is not blocked (spec §12.7).
func (s *Service) Templates(ctx context.Context) ([]LatestTemplate, error) {
	return store.New(s.pool).LatestTemplates(ctx)
}

// Count is how many igloos a person has, and how many run.
func (s *Service) Count(ctx context.Context, owner string) (store.CountIgloosOfRow, error) {
	var id pgtype.UUID
	if err := id.Scan(owner); err != nil {
		return store.CountIgloosOfRow{}, err
	}
	return store.New(s.pool).CountIgloosOf(ctx, id)
}

// Create queues a new igloo for its owner (spec §6, §12.2) and records who
// asked. The provisioner picks it up; Queued, if set, tells it at once.
func (s *Service) Create(ctx context.Context, by audit.Event, n NewIgloo) (Igloo, error) {
	var owner pgtype.UUID
	if err := owner.Scan(n.Owner); err != nil {
		return Igloo{}, err
	}
	if !NameRule.MatchString(n.Name) {
		return Igloo{}, &Refusal{Code: "bad_name", Message: "Use 3 to 64 lower-case letters, digits and hyphens, starting and ending with a letter or digit."}
	}
	if len(n.Description) > 500 {
		return Igloo{}, &Refusal{Code: "bad_description", Message: "Keep the description to 500 characters."}
	}
	template, err := s.template(ctx, n.Template)
	if err != nil {
		return Igloo{}, err
	}
	if err := s.frozen(ctx, owner, n.Template); err != nil {
		return Igloo{}, err
	}
	if n.RestoreFrom != "" || n.Copy != nil {
		if template.Version, err = s.restorableVersion(ctx, n.Template, n.TemplateVersion); err != nil {
			return Igloo{}, err
		}
	}
	if template.Kind == KindWindowsVM { // its template names its only app (D-925), and has its languages
		n.Runtimes = nil
		n.Settings = maps.Clone(n.Settings)
		delete(n.Settings, "workspace.apps")
		delete(n.Settings, "workspace.default_app")
	}
	var apps []string
	if raw, ok := n.Settings["workspace.apps"]; ok && json.Unmarshal(raw, &apps) == nil {
		for _, a := range apps {
			if !slices.Contains(template.Apps, a) {
				return Igloo{}, &Refusal{Code: "app_not_shipped", Message: template.Name + " does not ship " + a + ". Choose another template or leave the app out."}
			}
		}
	}
	for _, ref := range n.Repos {
		if n.MovedFrom != "" || n.Copy != nil || n.Import != nil {
			break // the repositories come with the work folder or the disk, not by cloning
		}
		if _, err := s.cloneRequest(ctx, owner, ref); err != nil {
			return Igloo{}, err
		}
	}
	var movedFrom pgtype.UUID
	if n.MovedFrom != "" {
		if err := movedFrom.Scan(n.MovedFrom); err != nil {
			return Igloo{}, err
		}
	}
	if err := s.checkGPU(ctx, template.ID, template.Version, n.Settings); err != nil {
		if n.RestoreFrom == "" && n.Copy == nil && n.Import == nil {
			return Igloo{}, err
		}
		// What comes back or is copied matters more than the GPU it had.
		n.Settings = maps.Clone(n.Settings)
		n.Settings["gpu.mode"] = json.RawMessage(`"none"`)
	}
	settings, err := json.Marshal(n.Settings)
	if err != nil {
		return Igloo{}, err
	}
	refs, err := json.Marshal(append([]RepoRef{}, n.Repos...))
	if err != nil {
		return Igloo{}, err
	}
	if n.Runtimes == nil {
		n.Runtimes = map[string]runtimes.Choice{}
	}
	chosen, err := json.Marshal(n.Runtimes)
	if err != nil {
		return Igloo{}, err
	}
	var pr []byte
	if n.PR != nil {
		if pr, err = json.Marshal(n.PR); err != nil {
			return Igloo{}, err
		}
	}
	providers := slices.Clone(n.Providers)
	for _, ref := range n.Repos {
		providers = append(providers, ref.Provider)
	}
	slices.Sort(providers)
	var billing pgtype.UUID
	if n.BillingGroup != "" {
		if err := billing.Scan(n.BillingGroup); err != nil {
			return Igloo{}, err
		}
	}
	if n.Practice == "" {
		if err := s.withinBudget(ctx, owner, billing); err != nil {
			return Igloo{}, err
		}
	}
	var project pgtype.UUID
	if n.Project != "" {
		if err := project.Scan(n.Project); err != nil {
			return Igloo{}, err
		}
	}
	var src Igloo
	var copyOf []byte
	if n.Copy != nil {
		if src, err = s.copiedFrom(ctx, n); err != nil {
			return Igloo{}, err
		}
		if copyOf, err = json.Marshal(n.Copy); err != nil {
			return Igloo{}, err
		}
	}
	if n.Copy == nil && n.Import == nil && n.RestoreFrom == "" { // else it has a disk already
		var gb int
		if raw, ok := n.Settings["igloos.disk_gb"]; ok && json.Unmarshal(raw, &gb) == nil && gb < int(template.DiskGb) {
			return Igloo{}, &Refusal{"disk_too_small", fmt.Sprintf("An igloo made from %s needs a disk of at least %d GB.", template.Name, template.DiskGb)}
		}
	}
	var importNode pgtype.Text
	if n.Import != nil {
		if status, err := store.New(s.pool).UserStatus(ctx, owner); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return Igloo{}, err
		} else if status != "active" {
			return Igloo{}, &Refusal{Code: "not_active", Message: "That person has no active account."}
		}
		var gb int
		if err := json.Unmarshal(n.Settings["igloos.disk_gb"], &gb); err != nil || gb < n.Import.DiskGB {
			return Igloo{}, diskTooSmall(n.Import.Igloo, n.Import.DiskGB)
		}
		importNode = pgtype.Text{String: n.Import.Node, Valid: true}
	}
	var ig Igloo
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		if err := q.LockOwnerIgloos(ctx, n.Owner); err != nil {
			return err
		}
		if n.ApprovedFor != "" {
			used, err := q.UseDuplicateApproval(ctx, store.UseDuplicateApprovalParams{IglooID: src.ID, RequesterID: toUUID(n.ApprovedFor), Now: s.stamp()})
			if err != nil {
				return err
			}
			if used == 0 {
				return &Refusal{Code: "approval_used", Message: "Your policy asks for an approval each time you duplicate an igloo, and this one has none left. Ask for one first."}
			}
		}
		if n.Practice != "" { // one practice igloo a person (spec §29.3)
			if _, err := q.PracticeIglooOf(ctx, owner); err == nil {
				return &Refusal{Code: "practice_exists", Message: "You already have a practice igloo."}
			} else if !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
		}
		count, err := q.CountIgloosOf(ctx, owner)
		switch {
		case err != nil:
			return err
		case n.Practice != "": // counts against no personal quota
		case n.PR != nil && count.Prs >= int64(n.MaxPRs):
			return &Refusal{Code: "pr_igloo_limit", Message: "You have as many pull request igloos as you may. Delete one first, or ask for more."}
		case n.PR == nil && count.Total >= int64(n.MaxIgloos):
			return &Refusal{Code: "igloo_limit", Message: "You have as many igloos as you may. Delete one first, or ask for more."}
		case count.Running >= int64(n.MaxRunning):
			return &Refusal{Code: "running_limit", Message: "You have as many running igloos as you may. Stop one first, or ask for more."}
		}
		size := needOf(settings, true)
		size.practice = n.Practice != ""
		if size.spot, err = spotOf(ctx, q, pgtype.UUID{}, template.ID, template.Version, ""); err != nil {
			return err
		}
		size.near = src.Node
		size.from(importNode, n.RestoreFrom)
		wt, at, err := s.admit(ctx, q, pgtype.UUID{}, owner, billing, size)
		if err != nil {
			return err
		}
		id, err := q.InsertIgloo(ctx, store.InsertIglooParams{
			OwnerID: owner, Name: n.Name, Description: n.Description, TemplateID: template.ID,
			TemplateVersion: template.Version, SettingsJson: settings, RepoRefsJson: refs, MovedFrom: movedFrom, RuntimesJson: chosen, BillingGroupID: billing,
			ProjectID:        project,
			PrRefJson:        pr,
			ScmProviders:     slices.Compact(providers),
			RestoreFrom:      pgtype.Text{String: n.RestoreFrom, Valid: n.RestoreFrom != ""},
			DuplicateFrom:    copyOf,
			ImportNode:       importNode,
			HadAdmin:         n.HadAdmin || n.Copy != nil && hadAdmin(src),
			PracticeTutorial: pgtype.Text{String: n.Practice, Valid: n.Practice != ""},
		})
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" { // igloos_owner_name
			return &Refusal{Code: "name_taken", Message: "You already have an igloo called " + n.Name + ". Choose another name."}
		}
		if err != nil {
			return err
		}
		if n.Practice == "" { // a tutorial's igloo holds nothing of anyone's work
			if err := s.holdNew(ctx, tx, q, id, owner); err != nil {
				return err
			}
		}
		if movedFrom.Valid {
			if err := q.ScopePersonalSecretsToMoved(ctx, store.ScopePersonalSecretsToMovedParams{UserID: owner, MovedFrom: movedFrom, MovedTo: id}); err != nil {
				return err
			}
		}
		switch {
		case n.Setup != nil:
			err = addSetup(ctx, q, id, *n.Setup, s.stamp())
		case n.SetupFrom != "":
			err = q.CopyIglooSetup(ctx, store.CopyIglooSetupParams{ToIgloo: id, FromIgloo: toUUID(n.SetupFrom), Now: s.stamp()})
		}
		if err != nil {
			return err
		}
		if n.CopyJobs {
			if err := q.CopyJobs(ctx, store.CopyJobsParams{ToIgloo: id, FromIgloo: src.ID}); err != nil {
				return err
			}
		}
		if wt != nil { // it waits for its team's capacity (spec §5.8)
			ig, _, err = s.enqueue(ctx, q, id, "create", "", wt)
		} else {
			if err = s.placed(ctx, q, id, at, true); err != nil {
				return err
			}
			ig, err = q.IglooByID(ctx, id)
		}
		if err != nil {
			return err
		}
		if n.Copy != nil { // the source's record names its copy too (spec §25.1)
			on := by
			on.Action, on.TargetType, on.TargetID, on.Outcome = "igloo.duplicate", "igloo", src.ID.String(), audit.Success
			on.Details = map[string]any{"owner": n.Owner, "duplicate": id.String(), "name": n.Name, "save_point": n.Copy.SavePoint, "stopped": n.Copy.Stop, "jobs": n.CopyJobs}
			if n.Reason != "" {
				on.Details["reason"] = n.Reason
			}
			if err := s.audit.Record(ctx, tx, on); err != nil {
				return err
			}
		}
		by.Action, by.TargetType, by.TargetID, by.Outcome = "igloo.create", "igloo", id.String(), audit.Success
		by.Details = map[string]any{"name": n.Name, "owner": n.Owner, "template": template.ID, "version": template.Version, "repos": len(n.Repos), "runtimes": n.Runtimes}
		if template.Scope == "team" {
			by.Details["based_on"] = template.BasedOnTemplateID
		}
		if n.MovedFrom != "" {
			by.Details["moved_from"] = n.MovedFrom
		}
		if n.RestoreFrom != "" {
			by.Details["restored_from"] = n.RestoreFrom
		}
		if n.Import != nil {
			by.Details["imported"], by.Details["reason"] = n.Import, n.Reason
		}
		if n.Copy != nil {
			by.Details["duplicated_from"], by.Details["save_point"] = n.Copy.Igloo, n.Copy.SavePoint
		}
		if n.Setup != nil {
			by.Details["repo_setup"] = map[string]any{"repo": n.Setup.Repo, "file": n.Setup.File, "sha256": n.Setup.SHA256, "steps": len(n.Setup.Config.Setup)}
		}
		if n.Practice != "" {
			by.Details["practice_for"] = n.Practice
		}
		if n.PR != nil {
			by.Details["pr"] = n.PR.named()
		}
		if wt != nil {
			by.Details["waiting"] = wt.reason
		}
		return s.audit.Record(ctx, tx, by)
	})
	if err != nil {
		return Igloo{}, err
	}
	if s.Queued != nil && ig.Status == "queued" {
		s.Queued()
	}
	return ig, nil
}

// holdNew puts a new igloo on legal hold when its owner is in one of
// saving.legal_hold_groups (spec §12.8). The record is Iglu's own, apart from
// the owner's igloo.create, as the badge is for admins only.
func (s *Service) holdNew(ctx context.Context, tx pgx.Tx, q *store.Queries, id, owner pgtype.UUID) error {
	held, err := s.inGroupsOf(ctx, q, "saving.legal_hold_groups", owner)
	if err != nil || !held {
		return err
	}
	if _, err := q.SetLegalHold(ctx, store.SetLegalHoldParams{ID: id, LegalHold: true}); err != nil {
		return err
	}
	return s.audit.Record(ctx, tx, audit.Event{
		Action: "igloo.legal_hold", TargetType: "igloo", TargetID: id.String(), Outcome: audit.Success,
		Details: map[string]any{"owner": owner.String(), "on": true, "reason": "its owner is in a group on legal hold"},
	})
}

// template is the newest version of the template, if igloos may be made
// from it.
func (s *Service) template(ctx context.Context, id string) (LatestTemplate, error) {
	all, err := s.Templates(ctx)
	if err != nil {
		return LatestTemplate{}, err
	}
	for _, t := range all {
		switch {
		case t.ID != id:
		case t.Status == "blocked":
			return t, &Refusal{Code: "template_blocked", Message: t.Name + " is blocked: igloos cannot be made from it."}
		default:
			return t, nil
		}
	}
	return LatestTemplate{}, &Refusal{Code: "no_template", Message: "There is no template " + id + "."}
}
