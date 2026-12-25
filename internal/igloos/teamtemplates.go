package igloos

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/barriers"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// Team templates (spec §12.16): a person saves an igloo of theirs as a template
// for groups they are in. What they ask for is a publishing: the leader makes
// the template (publish.go), and the owners of the groups approve it, unless it
// may publish by itself.

// TemplateNameRule is what a team template's name must look like. It becomes
// part of the template's id and of host names.
var TemplateNameRule = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,38}[a-z0-9]$`)

var badTemplateName = &Refusal{"name", "Use 3 to 40 lowercase letters, digits and dashes for the name, starting and ending with a letter or digit."}

func nameTaken(name string) error {
	return &Refusal{"name_taken", "This group has a team template called " + name + ". Publish a new version of it, or choose another name."}
}

// teamPrefix begins the ids of team templates, and of no official one.
const teamPrefix = "team-"

// ErrNoPublishing means there is no publishing with the id.
var ErrNoPublishing = errors.New("no such publishing of a team template")

// TemplateDraft is the team template that someone makes of their igloo.
type TemplateDraft struct {
	// Template is the team template to make the next version of; empty makes a
	// new one.
	Template string
	// Name is a new template's.
	Name, Description string
	// Note says what is new in this version.
	Note string
	// OwnerGroup is the group a new template belongs to, one of Groups, which
	// it is shared with. A next version keeps the groups the template has.
	OwnerGroup string
	Groups     []string
	// KeepWork keeps the work folder, without the remotes of its clones.
	KeepWork bool
	// Mode and Most are the person's templates.publish_team and
	// templates.max_team_templates.
	Mode string
	Most int
}

// Publishing is the making of one version of a team template.
type Publishing struct {
	store.TemplatePublish
	By, OwnerGroup string
	// Groups are those it is to be shared with, their owners and answers.
	Groups []store.PublishGroupsRow
}

// TeamTemplate is one version of a team template.
type TeamTemplate struct {
	store.TeamTemplateVersionsRow
	Groups []store.ShareableGroupsRow
}

// TeamTemplates are the versions of every team template that is not deleted,
// newest first within one.
func (s *Service) TeamTemplates(ctx context.Context) ([]TeamTemplate, error) {
	q := store.New(store.Route(s.pool))
	rows, err := q.TeamTemplateVersions(ctx)
	if err != nil {
		return nil, fmt.Errorf("igloos: team templates: %w", err)
	}
	shared, err := q.TeamTemplateGroups(ctx)
	if err != nil {
		return nil, fmt.Errorf("igloos: team templates: %w", err)
	}
	with := map[string][]store.ShareableGroupsRow{}
	for _, g := range shared {
		with[g.TemplateID] = append(with[g.TemplateID], store.ShareableGroupsRow{ID: g.GroupID, Name: g.Name})
	}
	out := make([]TeamTemplate, len(rows))
	for i, r := range rows {
		out[i] = TeamTemplate{r, with[r.ID]}
	}
	return out, nil
}

// ShareableGroups are the groups a person can share a team template with: those
// they are a member of, also through another one, but the built-in ones.
func (s *Service) ShareableGroups(ctx context.Context, person string) ([]store.ShareableGroupsRow, error) {
	held, err := s.groupsOf(ctx, person)
	if err != nil {
		return nil, err
	}
	return store.New(s.pool).ShareableGroups(ctx, held)
}

// TemplatesPublished is how many team templates count towards a person's
// templates.max_team_templates.
func (s *Service) TemplatesPublished(ctx context.Context, person string) (int, error) {
	n, err := store.New(s.pool).TeamTemplateCounts(ctx, toUUID(person))
	return int(n), err
}

// PackageChange is a package that a team template has otherwise than the
// official one it came from. Was is empty for a new package and Now for one that
// went.
type PackageChange struct{ From, Name, Was, Now string }

// PackageChanges compares the packages of a publishing with those of the
// official template version. ok is false when the scan could not list them.
func (s *Service) PackageChanges(ctx context.Context, x Publishing) (out []PackageChange, ok bool, err error) {
	if x.ManifestJson == nil {
		return nil, false, nil
	}
	base, err := store.New(s.pool).TemplateBase(ctx, store.TemplateBaseParams{ID: x.BasedOnTemplateID, Version: x.BasedOnVersion})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, nil
	} else if err != nil {
		return nil, false, err
	}
	var was, now Manifest
	if err := errors.Join(json.Unmarshal(base.PackageManifestJson, &was), json.Unmarshal(x.ManifestJson, &now)); err != nil {
		return nil, false, err
	}
	return append(packageChanges("apt", was.Dpkg, now.Dpkg), packageChanges("python", was.Pip, now.Pip)...), true, nil
}

func packageChanges(from string, was, now []Package) []PackageChange {
	versions := func(list []Package) map[string]string {
		out := map[string]string{}
		for _, p := range list {
			out[p.Name] = p.Version
		}
		return out
	}
	old, have := versions(was), versions(now)
	var out []PackageChange
	for name, v := range have {
		if old[name] != v {
			out = append(out, PackageChange{from, name, old[name], v})
		}
	}
	for name, v := range old {
		if _, ok := have[name]; !ok {
			out = append(out, PackageChange{from, name, v, ""})
		}
	}
	slices.SortFunc(out, func(a, b PackageChange) int { return strings.Compare(a.Name, b.Name) })
	return out
}

func (s *Service) groupsOf(ctx context.Context, person string) ([]pgtype.UUID, error) {
	held, err := s.Groups.Of(ctx, person)
	out := make([]pgtype.UUID, len(held))
	for i, g := range held {
		out[i] = toUUID(g.ID)
	}
	return out, err
}

// SaveAsTemplate asks for a team template made of ig, as its owner, whose policy
// the caller has read.
func (s *Service) SaveAsTemplate(ctx context.Context, ig Igloo, d TemplateDraft, by audit.Event) (Publishing, error) {
	base, err := s.TemplateSource(ctx, ig)
	if err != nil {
		return Publishing{}, err
	}
	switch {
	case d.Mode != "owner_approval" && d.Mode != "auto":
		return Publishing{}, &Refusal{"off", "You may not publish team templates."}
	case utf8.RuneCountInString(d.Description) > 500 || utf8.RuneCountInString(d.Note) > 500:
		return Publishing{}, &Refusal{"too_long", "Keep the description and the version note under 500 characters."}
	}
	person := ig.OwnerID.String()
	mine, err := s.ShareableGroups(ctx, person)
	if err != nil {
		return Publishing{}, err
	}
	in := func(group string) bool {
		return slices.ContainsFunc(mine, func(g store.ShareableGroupsRow) bool { return g.ID.String() == group })
	}
	p := store.InsertPublishParams{
		RequestedBy: ig.OwnerID, IglooID: ig.ID, IglooName: ig.Name, TemplateID: d.Template, NextVersion: d.Template != "",
		Name: d.Name, Description: d.Description, VersionNote: d.Note, KeepWork: d.KeepWork, OwnerGroupID: toUUID(d.OwnerGroup),
		BasedOnTemplateID: base.ID, BasedOnVersion: base.Version, Mode: d.Mode,
	}
	groups := d.Groups
	if p.NextVersion {
		all, err := s.TeamTemplates(ctx)
		if err != nil {
			return Publishing{}, err
		}
		_, across, err := s.TeamTemplateReach(ctx, person)
		if err != nil {
			return Publishing{}, err
		}
		i := slices.IndexFunc(all, func(t TeamTemplate) bool { return t.ID == d.Template })
		if i < 0 || across[d.Template] || !in(all[i].OwnerGroupID.String()) {
			return Publishing{}, &Refusal{"not_found", "There is no such team template of a group you are in."}
		}
		p.Name, p.OwnerGroupID, groups = all[i].Name, all[i].OwnerGroupID, nil
		if p.Description == "" {
			p.Description = all[i].Description
		}
		for _, g := range all[i].Groups {
			groups = append(groups, g.ID.String())
		}
	} else {
		slices.Sort(groups)
		groups = slices.Compact(groups)
		switch {
		case !TemplateNameRule.MatchString(d.Name):
			return Publishing{}, badTemplateName
		case len(groups) == 0 || slices.ContainsFunc(groups, func(g string) bool { return !in(g) }):
			return Publishing{}, &Refusal{"group", "Choose groups you are a member of to share the template with."}
		case !slices.Contains(groups, d.OwnerGroup):
			return Publishing{}, &Refusal{"group", "The template must belong to one of the groups it is shared with."}
		}
	}
	if d.KeepWork {
		if err := s.withoutData(ctx, ig); err != nil {
			return Publishing{}, err
		}
	}
	if err := s.keptApart(ctx, person, groups); err != nil {
		return Publishing{}, err
	}

	var id pgtype.UUID
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		if err := q.LockTeamTemplates(ctx); err != nil {
			return err
		}
		if !p.NextVersion {
			if err := roomForTemplate(ctx, q, p, d.Most); err != nil {
				return err
			}
			if p.TemplateID, err = newTemplateID(ctx, q, p.Name); err != nil {
				return err
			}
		}
		made, err := q.InsertPublish(ctx, p)
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" { // template_publishes_igloo
			return &Refusal{"publishing", "This igloo is being saved as a team template already. Wait until that is done, or withdraw it."}
		} else if err != nil {
			return err
		}
		id = made.ID
		ids := make([]pgtype.UUID, len(groups))
		for i, g := range groups {
			ids[i] = toUUID(g)
		}
		if err := q.InsertPublishGroups(ctx, store.InsertPublishGroupsParams{PublishID: id, GroupIds: ids}); err != nil {
			return err
		}
		if err := event(ctx, q, ig.ID, "template.requested", map[string]any{"by": by.Actor.UserID, "what": p.Name}); err != nil {
			return err
		}
		return s.recordPublish(ctx, tx, by, "request", made, audit.Success, map[string]any{"groups": groups, "keep_work": d.KeepWork, "note": d.Note, "mode": d.Mode})
	})
	if err != nil {
		return Publishing{}, err
	}
	s.wakePublishes()
	return s.Publishing(ctx, id.String())
}

// newTemplateID is an id that no team template had, a deleted one neither.
func newTemplateID(ctx context.Context, q *store.Queries, name string) (string, error) {
	for {
		id := fmt.Sprintf("%s%s-%04x", teamPrefix, name, rand.N(1<<16)) //nolint:gosec // G404: a name, not a secret
		if used, err := q.TemplateIDUsed(ctx, id); err != nil || !used.Bool {
			return id, err
		}
	}
}

// publishable checks once more that a team template can be made of ig, as it is
// copied: its owner may have started it since they asked.
func (s *Service) publishable(ctx context.Context, ig Igloo, keepWork bool) error {
	if _, err := s.TemplateSource(ctx, ig); err != nil || !keepWork {
		return err
	}
	return s.withoutData(ctx, ig)
}

// withoutData refuses to keep the work folder of an igloo with data attached:
// the igloos of the template would hold what was copied out of the sources
// without the rules that go with them (spec §8.4).
func (s *Service) withoutData(ctx context.Context, ig Igloo) error {
	attached, err := store.New(s.pool).DataAttachmentsOf(ctx, ig.ID)
	if err == nil && len(attached) > 0 {
		err = &Refusal{"data_attached", "Firm data is attached to this igloo, so its work folder can't go into a team template. Publish it without the work folder."}
	}
	return err
}

// TemplateSource checks that a team template can be made of ig, and returns the
// official template version it came from.
func (s *Service) TemplateSource(ctx context.Context, ig Igloo) (store.TemplateBaseRow, error) {
	var none store.TemplateBaseRow
	switch err := Copyable(ig, "saved as a team template"); {
	case err != nil && ig.Status != "running":
		return none, err
	case ig.Practice:
		return none, err
	case ig.WorkspaceKind == KindLinuxVM:
		return none, &Refusal{"vm", "A Linux igloo can be saved as a team template only if it is a container. This one is a virtual machine."}
	case ig.Status == "running":
		return none, &Refusal{"not_saved", "Save this igloo first. A team template is made of a saved or stopped igloo."}
	}
	base, err := store.New(s.pool).TemplateBase(ctx, store.TemplateBaseParams{ID: ig.TemplateID, Version: ig.TemplateVersion})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return none, &Refusal{"template_gone", "The template this igloo was made from is no longer known, so no team template can be made of it."}
	case err == nil && base.Blocked:
		return none, blockedBase(base.Name, base.Version)
	}
	return base, err
}

func blockedBase(name, version string) error {
	return &Refusal{"template_blocked", "It comes from " + name + " " + version + ", which is blocked. Make a new igloo from a current version first."}
}

// keptApart refuses to share something of a person's with groups that an
// information barrier keeps from them or from each other (spec §5.9).
func (s *Service) keptApart(ctx context.Context, person string, groups []string) error {
	if s.Barriers == nil {
		return nil
	}
	split, err := s.Barriers.Splits(ctx, groups)
	if err != nil {
		return err
	}
	if len(split) > 0 {
		return &Refusal{"barrier", "An information barrier separates these groups, so they can't share a template."}
	}
	across, err := s.Barriers.OtherSide(ctx, person, groups)
	if err != nil || len(across) == 0 {
		return err
	}
	return &Refusal{"barrier", "An information barrier stands between the author and these groups."}
}

// roomForTemplate checks the name and the limits of a new team template, under
// the lock that serialises them (spec §5.8, §12.16).
func roomForTemplate(ctx context.Context, q *store.Queries, p store.InsertPublishParams, most int) error {
	taken, err := q.TeamTemplateNameTaken(ctx, store.TeamTemplateNameTakenParams{GroupID: p.OwnerGroupID, Name: p.Name, Other: p.TemplateID})
	if err != nil {
		return err
	}
	if taken.Bool {
		return nameTaken(p.Name)
	}
	n, err := q.TeamTemplateCounts(ctx, p.RequestedBy)
	if err != nil {
		return err
	}
	if int(n) >= most {
		return &Refusal{"template_limit", fmt.Sprintf("You have as many team templates as you may: %d.", n)}
	}
	chain, err := q.QuotaChain(ctx, p.OwnerGroupID)
	if err != nil {
		return err
	}
	for _, c := range chain {
		if !c.GroupQuota.TeamTemplates.Valid {
			continue
		}
		n, err := q.GroupTeamTemplates(ctx, c.GroupQuota.GroupID)
		if err != nil {
			return err
		}
		if n >= c.GroupQuota.TeamTemplates.Int32 {
			return &Refusal{"team_full", fmt.Sprintf("%s has as many team templates as it may: %d.", c.GroupName, n)}
		}
	}
	return nil
}

// Publishing is one publishing.
func (s *Service) Publishing(ctx context.Context, id string) (Publishing, error) {
	r, err := store.New(s.pool).Publish(ctx, toUUID(id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Publishing{}, ErrNoPublishing
	} else if err != nil {
		return Publishing{}, err
	}
	out, err := s.withGroups(ctx, []Publishing{{TemplatePublish: r.TemplatePublish, By: r.RequestedByName, OwnerGroup: r.OwnerGroupName}})
	if err != nil {
		return Publishing{}, err
	}
	return out[0], nil
}

// Publishes are the newest publishes that a person made or may answer, manager
// being as for AnswerFor.
func (s *Service) Publishes(ctx context.Context, person string, manager bool) ([]Publishing, error) {
	rows, err := store.New(s.pool).Publishes(ctx, store.PublishesParams{Person: toUUID(person), Waiting: manager})
	if err != nil {
		return nil, err
	}
	out := make([]Publishing, len(rows))
	for i, r := range rows {
		out[i] = Publishing{TemplatePublish: r.TemplatePublish, By: r.RequestedByName, OwnerGroup: r.OwnerGroupName}
	}
	out, err = s.withGroups(ctx, out)
	return slices.DeleteFunc(out, func(p Publishing) bool {
		return p.RequestedBy.String() != person && len(p.AnswerFor(person, manager)) == 0
	}), err
}

func (s *Service) withGroups(ctx context.Context, list []Publishing) ([]Publishing, error) {
	ids := make([]pgtype.UUID, len(list))
	for i, p := range list {
		ids[i] = p.ID
	}
	rows, err := store.New(s.pool).PublishGroups(ctx, ids)
	for _, r := range rows {
		i := slices.Index(ids, r.PublishID)
		list[i].Groups = append(list[i].Groups, r)
	}
	if err != nil || s.Barriers == nil {
		return list, err
	}
	return list, s.ownersAcross(ctx, list)
}

// ownersAcross takes the owners off the groups of publishes that a barrier
// keeps from them: they neither see nor answer them, as with a template that
// is published (spec §5.9).
func (s *Service) ownersAcross(ctx context.Context, list []Publishing) error {
	madeIn := map[pgtype.UUID][]string{} // by author
	owners, from := []pgtype.UUID{}, []string{}
	for _, p := range list {
		if _, ok := madeIn[p.RequestedBy]; !ok {
			held, err := s.groupsOf(ctx, p.RequestedBy.String())
			if err != nil {
				return err
			}
			groups := make([]string, len(held))
			for i, g := range held {
				groups[i] = g.String()
			}
			madeIn[p.RequestedBy] = groups
			from = append(from, groups...)
		}
		if p.OwnerGroupID.Valid {
			from = append(from, p.OwnerGroupID.String())
		}
		for _, g := range p.Groups {
			for _, o := range g.Owners {
				if !slices.Contains(owners, o) {
					owners = append(owners, o)
				}
			}
		}
	}
	slices.Sort(from)
	from = slices.Compact(from)
	for _, o := range owners {
		other, err := s.Barriers.OtherSide(ctx, o.String(), from)
		if err != nil {
			return err
		}
		if len(other) == 0 {
			continue
		}
		for _, p := range list {
			if !other[p.OwnerGroupID.String()] && !slices.ContainsFunc(madeIn[p.RequestedBy], func(g string) bool { return other[g] }) {
				continue
			}
			for i := range p.Groups {
				p.Groups[i].Owners = slices.DeleteFunc(p.Groups[i].Owners, func(x pgtype.UUID) bool { return x == o })
			}
		}
	}
	return nil
}

// AnswerFor are the groups that person can answer for: those without an answer
// that they own, and, as a manager of templates, those that nobody else but the
// author owns. Nobody answers for a template of their own.
func (p Publishing) AnswerFor(person string, manager bool) []pgtype.UUID {
	who := toUUID(person)
	var out []pgtype.UUID
	for _, g := range p.Groups {
		others := slices.DeleteFunc(slices.Clone(g.Owners), func(o pgtype.UUID) bool { return o == p.RequestedBy })
		if p.Status == "waiting" && g.Decision == "" && who != p.RequestedBy && (slices.Contains(others, who) || manager && len(others) == 0) {
			out = append(out, g.GroupID)
		}
	}
	return out
}

// DecidePublishing answers for the groups that by may answer for. One denial
// ends it, and the last approval publishes the version.
func (s *Service) DecidePublishing(ctx context.Context, id string, approve bool, reason string, manager bool, by audit.Event) (Publishing, error) {
	x, err := s.Publishing(ctx, id)
	if err != nil {
		return x, err
	}
	return s.decidePublishing(ctx, x, x.AnswerFor(by.Actor.UserID, manager), approve, reason, by)
}

// DecidePublishingByTicket records the decision a ticket holds (spec §13.5),
// for every group that has not answered: the ticketing tool chooses who makes
// it.
func (s *Service) DecidePublishingByTicket(ctx context.Context, id string, approve bool, reason string, by audit.Event) (Publishing, error) {
	x, err := s.Publishing(ctx, id)
	if err != nil {
		return x, err
	}
	var open []pgtype.UUID
	for _, g := range x.Groups {
		if g.Decision == "" {
			open = append(open, g.GroupID)
		}
	}
	return s.decidePublishing(ctx, x, open, approve, reason, by)
}

func (s *Service) decidePublishing(ctx context.Context, x Publishing, mine []pgtype.UUID, approve bool, reason string, by audit.Event) (Publishing, error) {
	reason = strings.TrimSpace(reason)
	switch {
	case x.Status != "waiting":
		return x, &Refusal{"decided", "This is not waiting for an answer any more."}
	case len(mine) == 0:
		return x, &Refusal{"not_yours", "An owner of a group it is shared with answers this, and not its author."}
	case !approve && reason == "":
		return x, &Refusal{"reason_needed", "Say why you deny it."}
	case utf8.RuneCountInString(reason) > 500:
		return x, &Refusal{"too_long", "Keep the reason under 500 characters."}
	}
	if s.Barriers != nil && by.Actor.UserID != "" {
		stop, err := s.Barriers.Check(ctx, by.Actor.UserID, x.RequestedBy.String())
		if err != nil {
			return x, err
		}
		if stop != nil {
			return x, errors.Join(&Refusal{"barrier", "An information barrier stands between you and the author."},
				s.Barriers.Stopped(ctx, stop, by.Actor.UserID, x.RequestedBy.String(), barriers.Approve))
		}
	}
	ready, err := s.readyToPublish(ctx, x)
	if err != nil {
		return x, err
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		if err := q.LockTeamTemplates(ctx); err != nil {
			return err
		}
		if _, err := q.LockPublish(ctx, x.ID); err != nil {
			return err
		}
		decision, action := "approved", "approve"
		if !approve {
			decision, action = "denied", "deny"
		}
		n, err := q.DecidePublish(ctx, store.DecidePublishParams{Decision: decision, DecidedBy: toUUID(by.Actor.UserID), Reason: reason, PublishID: x.ID, GroupIds: mine})
		if err != nil {
			return err
		}
		if int(n) != len(mine) {
			return &Refusal{"decided", "Someone answered this a moment ago."}
		}
		var names []string
		for _, g := range x.Groups {
			if slices.Contains(mine, g.GroupID) {
				names = append(names, g.Name)
			}
		}
		if err := s.recordPublish(ctx, tx, by, action, x.TemplatePublish, audit.Success, map[string]any{"for_groups": names, "reason": reason}); err != nil {
			return err
		}
		if !approve {
			_, err := q.MovePublish(ctx, store.MovePublishParams{ID: x.ID, Status: "denied"})
			return err
		}
		all, err := q.PublishGroups(ctx, []pgtype.UUID{x.ID})
		if err != nil || slices.ContainsFunc(all, func(g store.PublishGroupsRow) bool { return g.Decision != "approved" }) {
			return err
		}
		return s.publishVersion(ctx, tx, x.TemplatePublish, ready, by)
	})
	if err != nil {
		return x, err
	}
	if x, err = s.Publishing(ctx, x.ID.String()); err != nil {
		return x, err
	}
	s.wakePublishes() // what did not become a template goes from the cluster
	s.tellOutcome(ctx, x)
	return x, nil
}

// WithdrawPublishing ends a publishing that its author does not want any more.
func (s *Service) WithdrawPublishing(ctx context.Context, id string, by audit.Event) (Publishing, error) {
	x, err := s.Publishing(ctx, id)
	if err != nil {
		return x, err
	}
	err = s.endPublish(ctx, x.TemplatePublish, "withdrawn", "", by)
	if errors.Is(err, errPublishEnded) {
		return x, &Refusal{"decided", "This is done already, so it can't be withdrawn."}
	} else if err != nil {
		return x, err
	}
	s.wakePublishes()
	return s.Publishing(ctx, id)
}

// errPublishEnded: it was withdrawn or ended otherwise meanwhile.
var errPublishEnded = errors.New("the publishing has ended")

// endPublish ends x as withdrawn or failed.
func (s *Service) endPublish(ctx context.Context, x store.TemplatePublish, status, detail string, by audit.Event) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error { return s.endPublishIn(ctx, tx, x, status, detail, by) })
}

func (s *Service) endPublishIn(ctx context.Context, tx pgx.Tx, x store.TemplatePublish, status, detail string, by audit.Event) error {
	n, err := store.New(tx).MovePublish(ctx, store.MovePublishParams{ID: x.ID, Status: status, Detail: detail})
	if err != nil {
		return err
	}
	if n == 0 {
		return errPublishEnded
	}
	if status == "failed" {
		return s.recordPublish(ctx, tx, by, "fail", x, audit.Failure, map[string]any{"error": detail})
	}
	return s.recordPublish(ctx, tx, by, "withdraw", x, audit.Success, nil)
}

// ready is what publishVersion needs and is read outside its transaction, as it
// takes connections of its own.
type ready struct {
	refusal      error // why it may not be published
	authorGroups []pgtype.UUID
}

func (s *Service) readyToPublish(ctx context.Context, x Publishing) (ready, error) {
	var r ready
	groups := make([]string, len(x.Groups))
	for i, g := range x.Groups {
		groups[i] = g.GroupID.String()
	}
	err := s.keptApart(ctx, x.RequestedBy.String(), groups)
	if no, ok := errors.AsType[*Refusal](err); ok {
		r.refusal, err = no, nil
	}
	if err != nil {
		return r, err
	}
	r.authorGroups, err = s.groupsOf(ctx, x.RequestedBy.String())
	return r, err
}

// publishVersion makes x the next version of its template, or fails it when
// something stands in the way by now. The caller holds LockTeamTemplates.
func (s *Service) publishVersion(ctx context.Context, tx pgx.Tx, x store.TemplatePublish, r ready, by audit.Event) error {
	q := store.New(tx)
	version, err := s.newVersion(ctx, q, x, r)
	if no, ok := errors.AsType[*Refusal](err); ok {
		if _, err := q.MovePublish(ctx, store.MovePublishParams{ID: x.ID, Status: "failed", Detail: no.Message}); err != nil {
			return err
		}
		return s.recordPublish(ctx, tx, by, "fail", x, audit.Failure, map[string]any{"error": no.Message})
	} else if err != nil {
		return err
	}
	if x.IglooID.Valid {
		if err := q.KeepIgloo(ctx, x.IglooID); err != nil {
			return err
		}
	}
	if n, err := q.MovePublish(ctx, store.MovePublishParams{ID: x.ID, Status: "published"}); err != nil || n == 0 {
		return errors.Join(err, errPublishEnded)
	}
	if x.IglooID.Valid {
		if err := event(ctx, q, x.IglooID, "template.published", map[string]any{"what": x.Name}); err != nil {
			return err
		}
	}
	slog.InfoContext(ctx, "a team template was published", "event", "team_template.published", "template", x.TemplateID, "version", version)
	return s.recordPublish(ctx, tx, by, "publish", x, audit.Success, map[string]any{"version": version, "based_on": x.BasedOnTemplateID + " " + x.BasedOnVersion, "mode": x.Mode})
}

func (s *Service) newVersion(ctx context.Context, q *store.Queries, x store.TemplatePublish, r ready) (string, error) {
	if r.refusal != nil {
		return "", r.refusal
	}
	base, err := q.TemplateBase(ctx, store.TemplateBaseParams{ID: x.BasedOnTemplateID, Version: x.BasedOnVersion})
	if err != nil {
		return "", err
	}
	if base.Blocked {
		return "", blockedBase(base.Name, base.Version)
	}
	if !x.OwnerGroupID.Valid {
		return "", &Refusal{"group", "The group it would belong to was deleted."}
	}
	if x.NextVersion {
		all, err := q.TeamTemplateVersions(ctx)
		if err != nil {
			return "", err
		}
		if !slices.ContainsFunc(all, func(t store.TeamTemplateVersionsRow) bool { return t.ID == x.TemplateID }) {
			return "", &Refusal{"not_found", "The team template it is a version of was deleted."}
		}
	}
	n, err := q.NextTeamTemplateVersion(ctx, x.TemplateID)
	if err != nil {
		return "", err
	}
	version := strconv.Itoa(int(n))
	sbom := x.SbomJson
	if sbom == nil && x.ManifestJson != nil {
		var m Manifest
		if err := json.Unmarshal(x.ManifestJson, &m); err != nil {
			return "", err
		}
		if sbom, err = SBOMFromManifest(x.TemplateID, version, m); err != nil {
			return "", err
		}
	}
	ref := ""
	if sbom != nil {
		sum := sha256.Sum256(sbom)
		ref = "sha256:" + hex.EncodeToString(sum[:])
	}
	if err := q.InsertTeamTemplate(ctx, store.InsertTeamTemplateParams{ID: x.ID, Version: version, SbomRef: ref, SbomJson: sbom, AuthorGroups: r.authorGroups}); err != nil {
		return "", err
	}
	if err := q.ShareTeamTemplate(ctx, x.ID); err != nil {
		return "", err
	}
	return version, q.SetPublishVersion(ctx, store.SetPublishVersionParams{ID: x.ID, Version: version})
}

func (s *Service) recordPublish(ctx context.Context, tx pgx.Tx, by audit.Event, action string, x store.TemplatePublish, outcome string, details map[string]any) error {
	by.Action, by.TargetType, by.TargetID, by.Outcome = "team_template."+action, "team_template", x.TemplateID, outcome
	by.Details = map[string]any{"publish": x.ID.String(), "name": x.Name, "igloo": x.IglooName, "author": x.RequestedBy.String()}
	for k, v := range details {
		by.Details[k] = v
	}
	return s.audit.Record(ctx, tx, by)
}

// tellOutcome tells the author how a publishing ended, and the owners of its
// groups that it waits for them.
func (s *Service) tellOutcome(ctx context.Context, x Publishing) {
	switch x.Status {
	case "waiting":
		s.tellApprovers(ctx, x)
	case "published":
		s.tellPublish(ctx, x, []string{x.RequestedBy.String()}, notify.TeamTemplateDecided, "success", x.Name+" is published", "Version "+x.Version+" is ready for new igloos of the groups you shared it with.")
	case "denied":
		reason := ""
		for _, g := range x.Groups {
			if g.Decision == "denied" {
				reason = cmp.Or(g.DecidedByName, "Someone in the ticket") + " denied it for " + g.Name + ": " + g.Reason
			}
		}
		s.tellPublish(ctx, x, []string{x.RequestedBy.String()}, notify.TeamTemplateDecided, "warning", x.Name+" was not approved", reason)
	case "failed":
		s.tellPublish(ctx, x, []string{x.RequestedBy.String()}, notify.TeamTemplateDecided, "warning", x.Name+" could not be published", x.Detail)
	}
}

func (s *Service) tellApprovers(ctx context.Context, x Publishing) {
	who, orphans := map[string]bool{}, false
	for _, g := range x.Groups {
		others := 0
		for _, o := range g.Owners {
			if o != x.RequestedBy {
				who[o.String()] = true
				others++
			}
		}
		orphans = orphans || others == 0
	}
	if orphans && s.Admins != nil { // nobody else owns the group, so an admin answers
		admins, err := s.Admins(ctx)
		if err != nil {
			slog.ErrorContext(ctx, "the admins could not be listed", "event", "team_template.notice_failed", "error", err.Error())
		}
		for _, a := range admins {
			who[a] = a != x.RequestedBy.String()
		}
	}
	var users []string
	for u, tell := range who {
		if tell {
			users = append(users, u)
		}
	}
	slices.Sort(users)
	s.tellPublish(ctx, x, users, notify.TeamTemplateApproval, "info", x.By+" wants to publish the team template "+x.Name, "Look at what it holds, then approve or deny it for your group.")
}

func (s *Service) tellPublish(ctx context.Context, x Publishing, users []string, kind, severity, title, body string) {
	if s.Notices == nil || len(users) == 0 {
		return
	}
	n := notify.Notice{Kind: kind, Severity: severity, Title: title, Body: body, Link: "/team-templates?publish=" + x.ID.String()}
	if kind == notify.TeamTemplateApproval {
		n.Asks = "template_publish"
	}
	if _, err := s.Notices.Send(ctx, users, n); err != nil {
		slog.ErrorContext(ctx, "a notice about a team template was not sent", "event", "team_template.notice_failed", "publish_id", x.ID.String(), "error", err.Error())
	}
}
