package igloos

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/hostapi"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// Using and looking after team templates (spec §12.16).

// rescanEvery is how long after its last scan a team template is scanned again.
const rescanEvery = 24 * time.Hour

// TemplateRights are the templates in a person's entitlements: Windows has a
// list of its own, workspace.windows_templates, and igloos.allowed_templates is
// for every other (spec §12.18).
type TemplateRights struct{ Allowed, Windows []string }

func (r TemplateRights) has(t LatestTemplate) bool {
	list := r.Allowed
	if t.Kind == KindWindowsVM {
		list = r.Windows
	}
	return slices.Contains(list, cmp.Or(t.BasedOnTemplateID, t.ID))
}

// TemplatesFor are the templates that a person may make igloos from, blocked
// ones included: the official ones that they have a right to, and the team
// templates that came from one of those and are shared with a group
// they are in. A team template never crosses an information barrier, whatever
// crossing is approved (spec §5.9).
func (s *Service) TemplatesFor(ctx context.Context, person string, rights TemplateRights) ([]LatestTemplate, error) {
	all, err := s.Templates(ctx)
	if err != nil {
		return nil, err
	}
	var shared map[string]bool
	out := all[:0]
	for _, t := range all {
		if !rights.has(t) {
			continue
		}
		if t.Scope != "team" {
			out = append(out, t)
			continue
		}
		if shared == nil {
			if shared, _, err = s.TeamTemplateReach(ctx, person); err != nil {
				return nil, err
			}
		}
		if shared[t.ID] {
			out = append(out, t)
		}
	}
	return out, nil
}

// MayUseTemplate reports whether TemplatesFor has the template. One that Iglu
// does not know may be used if rights name it: there is nothing to make an
// igloo from.
func (s *Service) MayUseTemplate(ctx context.Context, person string, rights TemplateRights, id string) (bool, error) {
	if !strings.HasPrefix(id, teamPrefix) {
		all, err := s.Templates(ctx)
		if i := slices.IndexFunc(all, func(t LatestTemplate) bool { return t.ID == id }); i >= 0 {
			return rights.has(all[i]), err
		}
		return slices.Contains(rights.Allowed, id), err
	}
	mine, err := s.TemplatesFor(ctx, person, rights)
	return slices.ContainsFunc(mine, func(t LatestTemplate) bool { return t.ID == id }), err
}

// TeamTemplateReach says which team templates, by id, a person sees because they
// are shared with a group they are in, and which an information barrier keeps
// from them, shared or not.
func (s *Service) TeamTemplateReach(ctx context.Context, person string) (shared, across map[string]bool, err error) {
	shared, across = map[string]bool{}, map[string]bool{}
	if s.Groups == nil {
		return shared, across, nil
	}
	rows, err := store.New(store.Route(s.pool)).TeamTemplateAccess(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("igloos: team templates: %w", err)
	}
	mine, err := s.groupsOf(ctx, person)
	if err != nil {
		return nil, nil, err
	}
	other := map[string]bool{}
	if s.Barriers != nil {
		var from []string
		for _, r := range rows {
			for _, g := range r.MadeIn {
				from = append(from, g.String())
			}
		}
		slices.Sort(from)
		if other, err = s.Barriers.OtherSide(ctx, person, slices.Compact(from)); err != nil {
			return nil, nil, err
		}
	}
	for _, r := range rows {
		across[r.ID] = slices.ContainsFunc(r.MadeIn, func(g pgtype.UUID) bool { return other[g.String()] })
		shared[r.ID] = !across[r.ID] && slices.ContainsFunc(r.SharedWith, func(g pgtype.UUID) bool { return slices.Contains(mine, g) })
	}
	return shared, across, nil
}

// TemplateManager is someone who looks after team templates: an owner of the
// group one belongs to or, with All, a manager of every template.
type TemplateManager struct {
	Person string
	All    bool
}

// Manages reports whether m looks after t.
func (m TemplateManager) Manages(t TeamTemplate) bool {
	return m.All || slices.Contains(t.Owners, toUUID(m.Person))
}

// managed is one version of a team template, or its newest for an empty one,
// that m looks after.
func (s *Service) managed(ctx context.Context, id, version string, m TemplateManager) (TeamTemplate, error) {
	all, err := s.TeamTemplates(ctx)
	if err != nil {
		return TeamTemplate{}, err
	}
	var across map[string]bool
	if !m.All {
		if _, across, err = s.TeamTemplateReach(ctx, m.Person); err != nil {
			return TeamTemplate{}, err
		}
	}
	i := slices.IndexFunc(all, func(t TeamTemplate) bool { return t.ID == id && (version == "" || t.Version == version) })
	switch {
	case i < 0 || across[id]:
		return TeamTemplate{}, &Refusal{"not_found", "There is no such team template."}
	case !m.Manages(all[i]):
		return all[i], &Refusal{"not_yours", "The owners of " + all[i].OwnerGroupName + " look after this template."}
	}
	return all[i], nil
}

// ChangeTeamTemplate marks a version current, deprecated or blocked. Only
// SetTemplateStatus, which is a manager's of every template, lifts a block, as it
// may be theirs.
func (s *Service) ChangeTeamTemplate(ctx context.Context, id, version, status string, m TemplateManager, by audit.Event) (TeamTemplate, error) {
	t, err := s.managed(ctx, id, version, m)
	if err != nil {
		return t, err
	}
	if t.Status == "blocked" && status != "blocked" {
		return t, &Refusal{"blocked", "Only an admin can lift a block."}
	}
	was, err := s.SetTemplateStatus(ctx, id, version, status)
	if err != nil {
		return t, err
	}
	if err := s.recordTeamTemplate(ctx, by, "status", t, map[string]any{"version": version, "from": was, "status": status}); err != nil {
		return t, err
	}
	return s.managed(ctx, id, version, m)
}

// TemplateDetails are what can be changed of a team template, for all of its
// versions alike.
type TemplateDetails struct {
	Name, Description string
	// Groups are those it stays shared with; nil leaves them as they are. More
	// need a new version, which their owners approve.
	Groups []string
}

// EditTeamTemplate changes a team template's details and returns its newest
// version.
func (s *Service) EditTeamTemplate(ctx context.Context, id string, d TemplateDetails, m TemplateManager, by audit.Event) (TeamTemplate, error) {
	t, err := s.managed(ctx, id, "", m)
	if err != nil {
		return t, err
	}
	switch {
	case !TemplateNameRule.MatchString(d.Name):
		return t, badTemplateName
	case utf8.RuneCountInString(d.Description) > 500:
		return t, &Refusal{"too_long", "Keep the description under 500 characters."}
	}
	details := map[string]any{"name": d.Name, "was": t.Name}
	keep := make([]pgtype.UUID, len(d.Groups))
	for i, g := range d.Groups {
		if keep[i] = toUUID(g); !slices.ContainsFunc(t.Groups, func(x store.ShareableGroupsRow) bool { return x.ID == keep[i] }) {
			return t, &Refusal{"group", "To share it with another group, publish a new team template, which the owners of that group approve."}
		}
	}
	if d.Groups != nil {
		if t.OwnerGroupID.Valid && !slices.Contains(keep, t.OwnerGroupID) {
			return t, &Refusal{"group", "It stays shared with " + t.OwnerGroupName + ", which it belongs to."}
		}
		details["groups"] = d.Groups
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		if err := q.LockTeamTemplates(ctx); err != nil {
			return err
		}
		if d.Name != t.Name {
			taken, err := q.TeamTemplateNameTaken(ctx, store.TeamTemplateNameTakenParams{GroupID: t.OwnerGroupID, Name: d.Name, Other: id})
			if err != nil {
				return err
			}
			if taken.Bool {
				return nameTaken(d.Name)
			}
		}
		if _, err := q.SetTeamTemplateDetails(ctx, store.SetTeamTemplateDetailsParams{ID: id, Name: d.Name, Description: d.Description}); err != nil {
			return err
		}
		if d.Groups != nil {
			if err := q.UnshareTeamTemplate(ctx, store.UnshareTeamTemplateParams{TemplateID: id, GroupIds: keep}); err != nil {
				return err
			}
		}
		return s.audit.Record(ctx, tx, teamTemplateEvent(by, "edit", t, details))
	})
	if err != nil {
		return t, err
	}
	return s.managed(ctx, id, "", m)
}

// DeleteTeamTemplate deletes a version, or all of them for an empty one. Igloos made from it stay as they are; its
// container goes once none is being made.
func (s *Service) DeleteTeamTemplate(ctx context.Context, id, version string, m TemplateManager, by audit.Event) error {
	t, err := s.managed(ctx, id, version, m)
	if err != nil {
		return err
	}
	err = pgx.BeginFunc(ctx, store.Route(s.pool), func(tx pgx.Tx) error {
		q := store.New(tx)
		if err := q.LockTeamTemplates(ctx); err != nil {
			return err
		}
		n, err := q.DeleteTeamTemplate(ctx, store.DeleteTeamTemplateParams{ID: id, Version: version})
		if err != nil {
			return err
		}
		if n == 0 {
			return &Refusal{"not_found", "It was deleted a moment ago."}
		}
		details := map[string]any{"version": version, "igloos": t.Igloos}
		if version == "" {
			details = map[string]any{"versions": n}
		}
		return s.audit.Record(ctx, tx, teamTemplateEvent(by, "delete", t, details))
	})
	if err != nil {
		return err
	}
	s.wakePublishes()
	return nil
}

func teamTemplateEvent(by audit.Event, action string, t TeamTemplate, details map[string]any) audit.Event {
	by.Action, by.TargetType, by.TargetID, by.Outcome = "team_template."+action, "team_template", t.ID, audit.Success
	by.Details = map[string]any{"name": t.Name, "group": t.OwnerGroupName}
	for k, v := range details {
		by.Details[k] = v
	}
	return by
}

func (s *Service) recordTeamTemplate(ctx context.Context, by audit.Event, action string, t TeamTemplate, details map[string]any) error {
	return pgx.BeginFunc(ctx, store.Route(s.pool), func(tx pgx.Tx) error {
		return s.audit.Record(ctx, tx, teamTemplateEvent(by, action, t, details))
	})
}

// deprecateDerived deprecates the team templates that came from an official
// version which is blocked now, and tells who looks after them and who made them.
func (s *Service) deprecateDerived(ctx context.Context, id, version string) error {
	note := "The template it came from, " + id + " " + version + ", was blocked. Make a new igloo from a current version, set it up, and publish it as the next version."
	rows, err := store.New(store.Route(s.pool)).DeprecateDerived(ctx, store.DeprecateDerivedParams{Note: note, TemplateID: id, Version: version})
	if err != nil || len(rows) == 0 {
		return err
	}
	all, err := s.TeamTemplates(ctx)
	if err != nil {
		return err
	}
	for _, r := range rows {
		i := slices.IndexFunc(all, func(t TeamTemplate) bool { return t.ID == r.ID && t.Version == r.Version })
		if i < 0 {
			continue
		}
		if err := s.recordTeamTemplate(ctx, audit.Event{}, "status", all[i], map[string]any{"version": r.Version, "from": "current", "status": "deprecated", "why": note}); err != nil {
			return err
		}
		s.tellDeprecated(ctx, all[i])
	}
	return nil
}

// tellDeprecated tells the owners of its group and its author why Iglu
// deprecated a team template version.
func (s *Service) tellDeprecated(ctx context.Context, t TeamTemplate) {
	if s.Notices == nil {
		return
	}
	var who []string
	for _, u := range append(slices.Clone(t.Owners), t.AuthorID) {
		if id := u.String(); u.Valid && !slices.Contains(who, id) {
			who = append(who, id)
		}
	}
	if len(who) == 0 {
		return
	}
	if _, err := s.Notices.Send(ctx, who, notify.Notice{Kind: notify.TeamTemplateBlocked, Severity: "warning", Title: t.Name + " version " + t.Version + " is deprecated",
		Body: t.StatusNote, Link: "/team-templates"}); err != nil {
		slog.ErrorContext(ctx, "a notice about a team template was not sent", "event", "team_template.notice_failed", "template", t.ID, "error", err.Error())
	}
}

// removeDeleted removes the containers of deleted team template versions.
func (p *Provisioner) removeDeleted(ctx context.Context) error {
	q := store.New(p.svc.pool)
	gone, err := q.DeletedTemplateContainers(ctx)
	if err != nil {
		return err
	}
	var errs error
	for _, t := range gone {
		if err := p.removeCopy(ctx, int(t.Vmid)); err != nil {
			errs = errors.Join(errs, fmt.Errorf("team template %s %s: %w", t.ID, t.Version, err))
			continue
		}
		slog.InfoContext(ctx, "removed a deleted team template", "event", "team_template.removed", "template", t.ID, "version", t.Version, "vmid", t.Vmid)
		errs = errors.Join(errs, q.TemplateContainerGone(ctx, store.TemplateContainerGoneParams{ID: t.ID, Version: t.Version}))
	}
	return errs
}

// rescanTemplates scans the team template version whose last scan is longest ago,
// if that is a day (spec §12.7). One at a time, so publishing goes on between
// them.
func (p *Provisioner) rescanTemplates(ctx context.Context) error {
	svc, q := p.svc, store.New(p.svc.pool)
	due, err := q.TeamTemplateRescans(ctx, store.TeamTemplateRescansParams{Before: pgtype.Timestamptz{Time: svc.Now().Add(-rescanEvery), Valid: true}, Most: 1})
	if err != nil {
		return err
	}
	for _, t := range due {
		if err := q.TeamTemplateRescanned(ctx, store.TeamTemplateRescannedParams{ID: t.ID, Version: t.Version}); err != nil {
			return err
		}
		if err := p.rescan(ctx, t); err != nil {
			slog.WarnContext(ctx, "a team template was not scanned", "event", "team_template.scan_failed", "template", t.ID, "version", t.Version, "error", err.Error())
		}
	}
	return nil
}

func (p *Provisioner) rescan(ctx context.Context, t store.TeamTemplateRescansRow) error {
	svc := p.svc
	if t.Kind == KindWindowsVM && t.PartsJson == nil {
		return errNoParts
	}
	scan, err := p.scanOn(ctx, hostapi.ScanRequest{VMID: int(t.Vmid), SBOM: t.PartsJson})
	if err != nil {
		return err
	}
	if scan.Problem != "" {
		return errors.New(scan.Problem)
	}
	sum, err := SummariseScan(bytes.NewReader(scan.Report))
	if err != nil {
		return err
	}
	threshold := "critical"
	if svc.Settings != nil {
		if err := svc.Settings.Decode("templates.vuln_block_severity", &threshold); err != nil {
			return err
		}
	}
	deprecated, err := ImportScan(ctx, svc.pool, threshold, t.ID, t.Version, sum)
	if err != nil || !deprecated {
		return err
	}
	all, err := svc.TeamTemplates(ctx)
	if err != nil {
		return err
	}
	for _, x := range all {
		if x.ID == t.ID && x.Version == t.Version {
			svc.tellDeprecated(ctx, x)
			return svc.recordTeamTemplate(ctx, audit.Event{}, "status", x, map[string]any{"version": x.Version, "from": "current", "status": "deprecated", "why": x.StatusNote, "counts": sum.Counts})
		}
	}
	return nil
}
