package datasources

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/barriers"
	"github.com/mchrisgm/iglu-code/internal/groups"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// RequestDraft is a request for data access as someone makes it (§8.4).
type RequestDraft struct {
	Source        string   `json:"source"`
	Mode          string   `json:"mode"`
	Subpaths      []string `json:"subpaths"`
	Justification string   `json:"justification"`
	Days          int      `json:"days"`
	Igloos        []string `json:"igloos"`
}

// Request is one request for data access.
type Request struct {
	ID, UserID                       string
	Source, SourceName               string
	Mode, AuthMode                   string
	Subpaths                         []string
	Justification                    string
	Days                             int
	Igloos                           []string
	Approval                         string // owner or owner_and_manager
	ManagerID                        string
	Rule                             Origin
	Status                           string // pending, approved, denied or withdrawn
	OwnerDecidedBy, ManagerDecidedBy string
	DecidedAt                        *time.Time
	Note                             string
	CreatedAt                        time.Time
}

// Grant is access an approval, or an owner, gave someone (§8.3).
type Grant struct {
	ID, UserID, Source string
	Mode, AuthMode     string
	Subpaths           []string
	ApprovedBy         []string
	ApprovedAt         time.Time
	ExpiresAt          time.Time
	RequestID          string
	Rule               *Origin // nil for a standalone owner grant
}

// Access keeps requests for data access and the grants they make.
type Access struct {
	pool     *store.DB
	barriers *barriers.Service
}

// NewAccess returns Access on pool.
func NewAccess(pool *pgxpool.Pool) *Access {
	return &Access{pool: store.Route(pool), barriers: barriers.New(pool, groups.New(pool))}
}

// BarredReason is what a person across a source's information barrier reads.
const BarredReason = "This data source is on the other side of an information barrier."

var errBarred = &Problem{Code: "barred", Message: BarredReason, Field: "source"}

// Barred returns, by slug, those of srcs that an information barrier keeps
// userID from: a source sits on the side of the group its barrier_side names,
// and no policy, grant or approval lifts that (spec §5.9).
func (a *Access) Barred(ctx context.Context, userID string, srcs ...Source) (map[string]bool, error) {
	var sided []string
	for _, s := range srcs {
		if s.BarrierSide != "" && !slices.Contains(sided, s.BarrierSide) {
			sided = append(sided, s.BarrierSide)
		}
	}
	other, err := a.barriers.OtherSide(ctx, userID, sided)
	if err != nil {
		return nil, fmt.Errorf("datasources: barriers: %w", err)
	}
	out := map[string]bool{}
	for _, s := range srcs {
		if other[s.BarrierSide] {
			out[s.Slug] = true
		}
	}
	return out, nil
}

// barred is errBarred when userID is across src's barrier.
func (a *Access) barred(ctx context.Context, userID string, src Source) error {
	no, err := a.Barred(ctx, userID, src)
	if err == nil && no[src.Slug] {
		return errBarred
	}
	return err
}

// Practice says whether an igloo is a practice igloo (spec §29.3); false
// for one that does not exist.
func (a *Access) Practice(ctx context.Context, iglooID string) (bool, error) {
	var id pgtype.UUID
	if err := id.Scan(iglooID); err != nil {
		return false, err
	}
	practice, err := store.New(a.pool).IglooIsPractice(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return practice, err
}

// kind is what the template's igloos are; "" when there is no such template.
func (a *Access) kind(ctx context.Context, template string) (string, error) {
	kinds, err := store.New(a.pool).TemplateKinds(ctx, template)
	if err != nil || len(kinds) == 0 {
		return "", err
	}
	return kinds[0], nil
}

// hadAdmin says whether the user of a virtual machine was an administrator of it before.
func (a *Access) hadAdmin(ctx context.Context, iglooID string) (bool, error) {
	var id pgtype.UUID
	if err := id.Scan(iglooID); err != nil {
		return false, err
	}
	had, err := store.New(a.pool).IglooHadAdmin(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return had, err
}

// siteExposure is the widest exposure of the igloo's sites that have not
// ended, for max_site_exposure; "" when it has none.
func (a *Access) siteExposure(ctx context.Context, iglooID string) (string, error) {
	var id pgtype.UUID
	if err := id.Scan(iglooID); err != nil {
		return "", err
	}
	sites, err := store.New(a.pool).SitesOfIgloo(ctx, id)
	widest := ""
	for _, s := range sites {
		if exposureRank[s.Exposure] > exposureRank[widest] {
			widest = s.Exposure
		}
	}
	return widest, err
}

var errNoRequest = &Problem{Code: "not_found", Message: "There is no such request."}

// Request stores userID's request for src. opts are the ways the person's
// rules let them use src; a request is for one that needs approval, and
// only when none lets them use the mode without it.
func (a *Access) Request(ctx context.Context, userID string, d RequestDraft, src Source, opts []Option) (Request, error) {
	d.Justification = strings.TrimSpace(d.Justification)
	if err := a.barred(ctx, userID, src); err != nil {
		return Request{}, err
	}
	if !slices.Contains([]string{"read", "read_write"}, d.Mode) {
		return Request{}, invalid("mode", "Choose read or read-write.")
	}
	var chosen *Option
	for i, o := range opts {
		if modeRank[o.Mode] < modeRank[d.Mode] {
			continue
		}
		if o.RequiresApproval == "none" {
			return Request{}, &Problem{Code: "not_needed", Message: "You may already use this source without approval: attach it to an igloo.", Field: "source"}
		}
		if chosen == nil || lighter(src, o, *chosen, d.Subpaths) {
			chosen = &opts[i]
		}
	}
	switch {
	case chosen == nil && len(opts) > 0:
		return Request{}, &Problem{Code: "not_entitled", Message: "No rule lets you ask for that mode. Ask for read access instead.", Field: "mode"}
	case chosen == nil:
		return Request{}, &Problem{Code: "not_entitled", Message: "No policy lets you ask for this source. Ask the source's owners or IT.", Field: "source"}
	case d.Justification == "" || len(d.Justification) > 1000:
		return Request{}, invalid("justification", "Say why you need it, in up to 1,000 characters.")
	}
	if d.Days == 0 {
		d.Days = chosen.MaxGrantDays
	}
	if d.Days < 1 || d.Days > chosen.MaxGrantDays {
		return Request{}, invalid("days", fmt.Sprintf("Ask for 1 to %d days.", chosen.MaxGrantDays))
	}
	if p := subpathsWithin(src, chosen.Subpaths, d.Subpaths); p != nil {
		return Request{}, p
	}
	if len(d.Subpaths) == 0 { // asking for none means the rule's folders, not the whole share
		d.Subpaths = chosen.Subpaths
	}
	p := store.InsertDataRequestParams{Mode: d.Mode, AuthMode: chosen.AuthMode, Subpaths: d.Subpaths, Justification: d.Justification,
		Days: int32(d.Days), Approval: chosen.RequiresApproval} //nolint:gosec // G115: checked against max_grant_days above
	if p.Subpaths == nil {
		p.Subpaths = []string{}
	}
	if err := errors.Join(p.UserID.Scan(userID), p.SourceID.Scan(src.ID)); err != nil {
		return Request{}, err
	}
	for _, id := range d.Igloos {
		var u pgtype.UUID
		if u.Scan(id) != nil {
			return Request{}, invalid("igloos", "Choose your igloos from the list.")
		}
		p.IglooIds = append(p.IglooIds, u)
	}
	if p.IglooIds == nil {
		p.IglooIds = []pgtype.UUID{}
	}
	if chosen.RequiresApproval == "owner_and_manager" {
		people, err := store.New(a.pool).PeopleNamed(ctx, []pgtype.UUID{p.UserID})
		if err != nil {
			return Request{}, fmt.Errorf("datasources: manager: %w", err)
		}
		if len(people) == 0 || !people[0].ManagerUserID.Valid {
			return Request{}, &Problem{Code: "no_manager", Message: "This source needs your manager's approval, and Iglu does not know your manager. Ask IT to check your directory entry.", Field: "source"}
		}
		p.ManagerID = people[0].ManagerUserID
	}
	var err error
	if p.RuleRef, err = json.Marshal(chosen.From); err != nil {
		return Request{}, err
	}
	row, err := store.New(a.pool).InsertDataRequest(ctx, p)
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.ConstraintName == "data_access_requests_open" {
		return Request{}, &Problem{Code: "pending", Message: "You already have a request for this source waiting.", Field: "source"}
	}
	if err != nil {
		return Request{}, fmt.Errorf("datasources: request: %w", err)
	}
	return requestOf(row, src)
}

// lighter reports whether a is an easier rule to ask through than b: it covers
// the folders asked for when b does not, else needs less approval, else
// allows a longer grant.
func lighter(src Source, a, b Option, asked []string) bool {
	if in := subpathsWithin(src, a.Subpaths, asked) == nil; in != (subpathsWithin(src, b.Subpaths, asked) == nil) {
		return in
	}
	if d := approvalRank[a.RequiresApproval] - approvalRank[b.RequiresApproval]; d != 0 {
		return d < 0
	}
	return a.MaxGrantDays > b.MaxGrantDays
}

// subpathsWithin checks asked subpaths of a drive: each inside one the rule
// names, when it names any.
func subpathsWithin(src Source, allowed, asked []string) *Problem {
	if len(asked) == 0 {
		return nil
	}
	sep := map[string]string{"smb": `\`, "nfs": "/"}[src.Type]
	if sep == "" {
		return invalid("subpaths", "Only drives have narrower paths.")
	}
	for _, p := range asked {
		if !strings.HasPrefix(p, sep) || slices.ContainsFunc(strings.Split(p[1:], sep), badSegment) {
			return invalid("subpaths", "Write each path from the share's root, such as "+sep+"Research.")
		}
		if len(allowed) > 0 && !slices.ContainsFunc(allowed, func(a string) bool {
			return strings.EqualFold(p, a) || strings.HasPrefix(strings.ToLower(p), strings.ToLower(strings.TrimSuffix(a, sep))+sep)
		}) {
			return invalid("subpaths", "Ask only for paths inside "+strings.Join(allowed, ", ")+".")
		}
	}
	return nil
}

// ToDecide lists the open requests person may decide, as an owner of the
// source or as the requester's manager.
func (a *Access) ToDecide(ctx context.Context, person string) ([]Request, error) {
	var id pgtype.UUID
	if id.Scan(person) != nil {
		return nil, nil
	}
	rows, err := store.New(a.pool).DataRequestsToDecide(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("datasources: queue: %w", err)
	}
	return a.requests(ctx, rows)
}

// Mine lists userID's requests, newest first.
func (a *Access) Mine(ctx context.Context, userID string) ([]Request, error) {
	var id pgtype.UUID
	if id.Scan(userID) != nil {
		return nil, nil
	}
	rows, err := store.New(a.pool).DataRequestsOf(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("datasources: requests: %w", err)
	}
	return a.requests(ctx, rows)
}

// Decide records decider's decision on request id. Either an owner's or the
// manager's denial ends it; it is approved, and a grant made, once every
// approval it needs is in. One person who is both owner and manager decides
// as both.
func (a *Access) Decide(ctx context.Context, id, decider string, approve bool, note string) (Request, *Grant, error) {
	return a.decide(ctx, id, decider, approve, note, false)
}

// DecideByTicket records the decision a ticket holds (spec §13.5). It is the
// whole decision, as the ticketing tool chooses who makes it. decider is "" for
// someone Iglu does not know.
func (a *Access) DecideByTicket(ctx context.Context, id, decider string, approve bool) (Request, *Grant, error) {
	return a.decide(ctx, id, decider, approve, "", true)
}

func (a *Access) decide(ctx context.Context, id, decider string, approve bool, note string, ticket bool) (Request, *Grant, error) {
	note = strings.TrimSpace(note)
	if len(note) > 500 {
		return Request{}, nil, invalid("note", "Keep the note to 500 characters.")
	}
	var out Request
	var grant *Grant
	err := pgx.BeginFunc(ctx, a.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		var key, who pgtype.UUID
		if key.Scan(id) != nil || who.Scan(decider) != nil && !ticket {
			return errNoRequest
		}
		r, err := q.LockDataRequest(ctx, key)
		if errors.Is(err, pgx.ErrNoRows) {
			return errNoRequest
		}
		if err != nil {
			return err
		}
		if r.Status != "pending" {
			return &Problem{Code: "decided", Message: "Someone has already decided this request."}
		}
		srcs, err := q.DataSourcesByID(ctx, []pgtype.UUID{r.SourceID})
		if err != nil || len(srcs) == 0 {
			return errors.Join(err, errNoRequest)
		}
		asOwner := ticket || slices.Contains(srcs[0].OwnerUserIds, who) && !r.OwnerDecidedBy.Valid
		asManager := r.ManagerID == who && !r.ManagerDecidedBy.Valid
		if r.UserID == who || (!asOwner && !asManager) {
			return &Problem{Code: "forbidden", Message: "Only the source's owners, and the requester's manager where the rule asks for both, decide this request."}
		}
		p := store.DecideDataRequestParams{ID: key, Status: "pending", OwnerDecidedBy: r.OwnerDecidedBy, ManagerDecidedBy: r.ManagerDecidedBy, Note: note}
		if asOwner {
			p.OwnerDecidedBy = who
		}
		if asManager {
			p.ManagerDecidedBy = who
		}
		done := ticket || p.OwnerDecidedBy.Valid && (r.Approval == "owner" || p.ManagerDecidedBy.Valid)
		switch {
		case !approve:
			p.Status = "denied"
		case done:
			p.Status = "approved"
		}
		src, err := sourceOf(srcs[0])
		if err != nil {
			return err
		}
		if approve { // the requester's side, not the approver's; a denial stays open
			if err := a.barred(ctx, r.UserID.String(), src); err != nil {
				return err
			}
		}
		if p.Status != "pending" {
			p.DecidedAt = pgtype.Timestamptz{Time: time.Now(), Valid: true}
		}
		row, err := q.DecideDataRequest(ctx, p)
		if err != nil {
			return err
		}
		if out, err = requestOf(row, src); err != nil {
			return err
		}
		if p.Status != "approved" {
			return nil
		}
		approvers := []pgtype.UUID{}
		if p.OwnerDecidedBy.Valid { // a ticket may name someone Iglu does not know
			approvers = append(approvers, p.OwnerDecidedBy)
		}
		if p.ManagerDecidedBy.Valid && p.ManagerDecidedBy != p.OwnerDecidedBy {
			approvers = append(approvers, p.ManagerDecidedBy)
		}
		g, err := q.InsertDataGrant(ctx, store.InsertDataGrantParams{UserID: r.UserID, SourceID: r.SourceID, Mode: r.Mode, AuthMode: r.AuthMode,
			Subpaths: r.Subpaths, ApprovedBy: approvers, ApprovedAt: p.DecidedAt, ExpiresAt: pgtype.Timestamptz{Time: p.DecidedAt.Time.AddDate(0, 0, int(r.Days)), Valid: true},
			RequestID: key, RuleRef: r.RuleRef})
		if err != nil {
			return err
		}
		made, err := grantOf(g, src.Slug)
		grant = &made
		return err
	})
	if err != nil {
		var p *Problem
		if errors.As(err, &p) {
			return Request{}, nil, p
		}
		return Request{}, nil, fmt.Errorf("datasources: decide: %w", err)
	}
	return out, grant, nil
}

// Withdraw closes userID's own open request.
func (a *Access) Withdraw(ctx context.Context, userID, id string) error {
	var key, who pgtype.UUID
	if key.Scan(id) != nil || who.Scan(userID) != nil {
		return errNoRequest
	}
	r, err := store.New(a.pool).DataRequest(ctx, key)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && r.UserID != who) {
		return errNoRequest
	}
	if err != nil {
		return fmt.Errorf("datasources: withdraw: %w", err)
	}
	if r.Status != "pending" {
		return &Problem{Code: "decided", Message: "This request is already decided."}
	}
	_, err = store.New(a.pool).DecideDataRequest(ctx, store.DecideDataRequestParams{ID: key, Status: "withdrawn", OwnerDecidedBy: r.OwnerDecidedBy,
		ManagerDecidedBy: r.ManagerDecidedBy, DecidedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}, Note: r.Note})
	return err
}

// Grants lists userID's grants in force.
func (a *Access) Grants(ctx context.Context, userID string) ([]Grant, error) {
	var id pgtype.UUID
	if id.Scan(userID) != nil {
		return nil, nil
	}
	rows, err := store.New(a.pool).DataGrantsOf(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("datasources: grants: %w", err)
	}
	slugs, err := a.slugs(ctx, func(yield func(pgtype.UUID) bool) {
		for _, r := range rows {
			if !yield(r.SourceID) {
				return
			}
		}
	})
	if err != nil {
		return nil, err
	}
	out := make([]Grant, 0, len(rows))
	for _, r := range rows {
		g, err := grantOf(r, slugs[r.SourceID].Slug)
		if err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, nil
}

// slugs reads the sources ids name.
func (a *Access) slugs(ctx context.Context, ids func(func(pgtype.UUID) bool)) (map[pgtype.UUID]Source, error) {
	list := slices.Collect(ids)
	rows, err := store.New(a.pool).DataSourcesByID(ctx, list)
	if err != nil {
		return nil, fmt.Errorf("datasources: sources: %w", err)
	}
	out := make(map[pgtype.UUID]Source, len(rows))
	for _, r := range rows {
		s, err := sourceOf(r)
		if err != nil {
			return nil, err
		}
		out[r.ID] = s
	}
	return out, nil
}

func (a *Access) requests(ctx context.Context, rows []store.DataAccessRequest) ([]Request, error) {
	srcs, err := a.slugs(ctx, func(yield func(pgtype.UUID) bool) {
		for _, r := range rows {
			if !yield(r.SourceID) {
				return
			}
		}
	})
	if err != nil {
		return nil, err
	}
	out := make([]Request, 0, len(rows))
	for _, r := range rows {
		req, err := requestOf(r, srcs[r.SourceID])
		if err != nil {
			return nil, err
		}
		out = append(out, req)
	}
	return out, nil
}

func uuidText(u pgtype.UUID) string {
	if !u.Valid {
		return ""
	}
	return u.String()
}

func requestOf(r store.DataAccessRequest, src Source) (Request, error) {
	out := Request{ID: r.ID.String(), UserID: r.UserID.String(), Source: src.Slug, SourceName: src.Name, Mode: r.Mode, AuthMode: r.AuthMode,
		Subpaths: r.Subpaths, Justification: r.Justification, Days: int(r.Days), Approval: r.Approval, ManagerID: uuidText(r.ManagerID),
		Status: r.Status, OwnerDecidedBy: uuidText(r.OwnerDecidedBy), ManagerDecidedBy: uuidText(r.ManagerDecidedBy), Note: r.Note,
		CreatedAt: r.CreatedAt.Time, Igloos: []string{}}
	for _, i := range r.IglooIds {
		out.Igloos = append(out.Igloos, i.String())
	}
	if r.DecidedAt.Valid {
		t := r.DecidedAt.Time
		out.DecidedAt = &t
	}
	return out, json.Unmarshal(r.RuleRef, &out.Rule)
}

func grantOf(g store.DataAccessGrant, slug string) (Grant, error) {
	out := Grant{ID: g.ID.String(), UserID: g.UserID.String(), Source: slug, Mode: g.Mode, AuthMode: g.AuthMode, Subpaths: g.Subpaths,
		ApprovedAt: g.ApprovedAt.Time, ExpiresAt: g.ExpiresAt.Time, RequestID: uuidText(g.RequestID)}
	for _, a := range g.ApprovedBy {
		out.ApprovedBy = append(out.ApprovedBy, a.String())
	}
	if g.RuleRef != nil {
		out.Rule = &Origin{}
		if err := json.Unmarshal(g.RuleRef, out.Rule); err != nil {
			return out, err
		}
	}
	return out, nil
}

// Groups are the names of the groups a person is in.
func (a *Access) Groups(ctx context.Context, userID string) ([]string, error) {
	var id pgtype.UUID
	if err := id.Scan(userID); err != nil {
		return nil, fmt.Errorf("datasources: groups: %w", err)
	}
	names, err := store.New(a.pool).MemberGroupNames(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("datasources: groups: %w", err)
	}
	return names, nil
}

// Names returns the display names of the people ids name.
func (a *Access) Names(ctx context.Context, ids []string) (map[string]string, error) {
	keys := make([]pgtype.UUID, 0, len(ids))
	for _, id := range ids {
		var k pgtype.UUID
		if k.Scan(id) == nil {
			keys = append(keys, k)
		}
	}
	rows, err := store.New(a.pool).PeopleNamed(ctx, keys)
	if err != nil {
		return nil, fmt.Errorf("datasources: names: %w", err)
	}
	out := make(map[string]string, len(rows))
	for _, r := range rows {
		out[r.ID.String()] = r.DisplayName
	}
	return out, nil
}

// OwnerGrantDraft is an owner's direct grant to a person (spec §8.3).
type OwnerGrantDraft struct {
	UserID   string   `json:"user_id"`
	Mode     string   `json:"mode"`
	AuthMode string   `json:"auth_mode"` // the source's service sign-in when it allows one, else its first
	Subpaths []string `json:"subpaths"`
	Days     int      `json:"days"`
	Reason   string   `json:"reason"`
}

// Grant makes owner's standalone grant on src: no policy rule stands behind
// it, so it is allowed only where the source lets owners grant directly.
func (a *Access) Grant(ctx context.Context, owner string, src Source, d OwnerGrantDraft, g Guardrails) (Grant, error) {
	d.Reason = strings.TrimSpace(d.Reason)
	switch {
	case !src.OwnerCanGrant:
		return Grant{}, &Problem{Code: "not_allowed", Message: "This source does not let its owners grant access directly. People ask through their policies."}
	case !slices.Contains(src.Owners, owner):
		return Grant{}, &Problem{Code: "forbidden", Message: "Only the source's owners grant access to it."}
	case d.UserID == owner:
		return Grant{}, &Problem{Code: "forbidden", Message: "Ask another owner to grant you access."}
	case !slices.Contains([]string{"read", "read_write"}, d.Mode):
		return Grant{}, invalid("mode", "Choose read or read-write.")
	case d.Mode == "read_write" && src.Environment == "prod" && !g.RWOnProdAllowed:
		return Grant{}, invalid("mode", "The firm allows only read access to production data.")
	case d.Days < 1 || d.Days > 365:
		return Grant{}, invalid("days", "Grant 1 to 365 days.")
	case d.Reason == "" || len(d.Reason) > 500:
		return Grant{}, invalid("reason", "Say why, in up to 500 characters. It is kept in the audit log.")
	}
	if d.AuthMode == "" {
		d.AuthMode = src.AuthModes[0]
		if slices.Contains(src.AuthModes, "service") {
			d.AuthMode = "service"
		}
	}
	if !slices.Contains(src.AuthModes, d.AuthMode) {
		return Grant{}, invalid("auth_mode", "Choose one of the sign-ins the source allows: "+strings.Join(src.AuthModes, ", ")+".")
	}
	if p := subpathsWithin(src, src.Config.SubpathsAllowed, d.Subpaths); p != nil {
		return Grant{}, p
	}
	p := store.InsertDataGrantParams{Mode: d.Mode, AuthMode: d.AuthMode, Subpaths: d.Subpaths, ApprovedBy: make([]pgtype.UUID, 1)}
	if p.Subpaths == nil {
		p.Subpaths = []string{}
	}
	if p.UserID.Scan(d.UserID) != nil {
		return Grant{}, invalid("user_id", "Choose the person from Iglu's people.")
	}
	if err := errors.Join(p.SourceID.Scan(src.ID), p.ApprovedBy[0].Scan(owner)); err != nil {
		return Grant{}, err
	}
	q := store.New(a.pool)
	if active, err := q.ActiveUsersAmong(ctx, []pgtype.UUID{p.UserID}); err != nil {
		return Grant{}, fmt.Errorf("datasources: grant: %w", err)
	} else if len(active) == 0 {
		return Grant{}, invalid("user_id", "Choose an active person from Iglu's people.")
	}
	if err := a.barred(ctx, d.UserID, src); err != nil {
		return Grant{}, err
	}
	now := time.Now()
	p.ApprovedAt = pgtype.Timestamptz{Time: now, Valid: true}
	p.ExpiresAt = pgtype.Timestamptz{Time: now.AddDate(0, 0, d.Days), Valid: true}
	row, err := q.InsertDataGrant(ctx, p)
	if err != nil {
		return Grant{}, fmt.Errorf("datasources: grant: %w", err)
	}
	return grantOf(row, src.Slug)
}

// Revoke ends a grant in force on src; who may is the caller's to check.
func (a *Access) Revoke(ctx context.Context, src Source, grantID, by string) (Grant, error) {
	var p store.RevokeDataGrantParams
	if p.ID.Scan(grantID) != nil {
		return Grant{}, errNoGrant
	}
	if err := errors.Join(p.SourceID.Scan(src.ID), p.RevokedBy.Scan(by)); err != nil {
		return Grant{}, err
	}
	row, err := store.New(a.pool).RevokeDataGrant(ctx, p)
	if errors.Is(err, pgx.ErrNoRows) {
		return Grant{}, errNoGrant
	}
	if err != nil {
		return Grant{}, fmt.Errorf("datasources: revoke: %w", err)
	}
	return grantOf(row, src.Slug)
}

var errNoGrant = &Problem{Code: "not_found", Message: "There is no such grant in force."}

// Holders returns the grants in force on src, whether or not a rule still
// stands behind them: the caller checks that with Usable.
func (a *Access) Holders(ctx context.Context, src Source) ([]Grant, error) {
	var id pgtype.UUID
	if err := id.Scan(src.ID); err != nil {
		return nil, err
	}
	rows, err := store.New(a.pool).DataGrantsOn(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("datasources: holders: %w", err)
	}
	out := make([]Grant, 0, len(rows))
	for _, r := range rows {
		g, err := grantOf(r, src.Slug)
		if err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, nil
}

// Steward reports whether person is in src's steward group.
func (a *Access) Steward(ctx context.Context, src Source, person string) (bool, error) {
	var p store.InGroupParams
	if src.Steward == "" || p.Person.Scan(person) != nil || p.GroupID.Scan(src.Steward) != nil {
		return false, nil
	}
	return store.New(a.pool).InGroup(ctx, p)
}

// Active returns the ids of every active person.
func (a *Access) Active(ctx context.Context) ([]string, error) {
	rows, err := store.New(a.pool).ImpactPeople(ctx)
	if err != nil {
		return nil, fmt.Errorf("datasources: people: %w", err)
	}
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = r.ID.String()
	}
	return out, nil
}

// HolderFacts is, for one person and source, what Who has access and the
// data access report show beside the way they hold it (spec §8.7).
type HolderFacts struct {
	Igloos     []string   // attached now, in the person's igloos
	LastIssued *time.Time // the last credential issued, if any
	Bytes      int64      // both ways since the time asked
}

// Facts returns HolderFacts by source id, then person id.
func (a *Access) Facts(ctx context.Context, srcs []Source, since time.Time) (map[string]map[string]HolderFacts, error) {
	ids := make([]pgtype.UUID, 0, len(srcs))
	for _, s := range srcs {
		var id pgtype.UUID
		if id.Scan(s.ID) == nil {
			ids = append(ids, id)
		}
	}
	rows, err := store.New(a.pool).DataHolderFacts(ctx, store.DataHolderFactsParams{SourceIds: ids, Since: pgtype.Timestamptz{Time: since, Valid: true}})
	if err != nil {
		return nil, fmt.Errorf("datasources: holder facts: %w", err)
	}
	out := map[string]map[string]HolderFacts{}
	for _, r := range rows {
		f := HolderFacts{Igloos: []string{}, Bytes: r.Bytes}
		for _, ig := range r.Igloos {
			f.Igloos = append(f.Igloos, ig.String())
		}
		if r.LastIssued.Valid {
			t := r.LastIssued.Time
			f.LastIssued = &t
		}
		src := r.SourceID.String()
		if out[src] == nil {
			out[src] = map[string]HolderFacts{}
		}
		out[src][r.UserID.String()] = f
	}
	return out, nil
}
