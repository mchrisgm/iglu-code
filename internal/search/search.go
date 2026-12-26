// Package search is the global search of spec §29.2: one index of every
// searchable object, kept current by database triggers, queried with each
// caller's access applied in SQL before ranking.
package search

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/learning"
	"github.com/mchrisgm/iglu-code/internal/metrics"
	"github.com/mchrisgm/iglu-code/internal/registry"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// Types of object in the index.
const (
	Igloo           = "igloo"
	Project         = "project"
	Repo            = "repo"
	Site            = "site"
	SiteName        = "site_name"
	DataSource      = "data_source"
	Person          = "person"
	Help            = "help"
	Setting         = "setting"
	SettingCategory = "setting_category"
	Group           = "group"
	Policy          = "policy"
	Role            = "role"
	Template        = "template"
	ChangeRequest   = "change_request"
	Job             = "job"
	Alert           = "alert"
)

// static are the types the server writes itself, from what ships inside it.
var static = []string{Help, Setting, SettingCategory}

// MaxPins is how many results a person may pin.
const MaxPins = 20

// Reach is where an admin permission reaches for one type of object: the
// whole organisation, some groups, or some cost centres (spec §4.1).
type Reach struct {
	All     bool     `json:"all,omitempty"`
	Groups  []string `json:"groups,omitempty"`
	Centres []string `json:"centres,omitempty"`
}

// Access is what the caller may see: their own objects, their groups'
// reserved names, the data sources they may use or ask for, everyone but
// the people a barrier keeps from them, and their admin reach by type.
type Access struct {
	UserID  string
	Groups  []string
	Barred  []string
	DataIDs []string
	// SharedSites are others' sites whose audience reaches them.
	SharedSites []string
	Reach       map[string]Reach
}

// Hit is one object found.
type Hit struct {
	Type, ID, Title, Subtitle string
	// Admin says the caller's admin reach covers the object, so it links to
	// the admin pages.
	Admin  bool
	Pinned bool
	// Total is how many of this type matched.
	Total int
}

// Service searches the index. It is safe for concurrent use.
type Service struct {
	pool   *store.DB
	mu     sync.Mutex
	synced bool
	// Home finds the help for one person at home in place of a company's.
	Home bool
}

// New searches the index in pool.
func New(pool *pgxpool.Pool) *Service { return &Service{pool: store.Route(pool)} }

// Query builds the prefix tsquery and the lower-case query from what was
// typed: each word, letters and digits only, matched as a prefix, all words
// required. It is "" when nothing searchable was typed.
func Query(typed string) (tsq, q string) {
	words := strings.FieldsFunc(strings.ToLower(typed), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	if len(words) > 8 {
		words = words[:8]
	}
	parts := make([]string, 0, len(words))
	for _, w := range words {
		parts = append(parts, w+":*")
	}
	return strings.Join(parts, " & "), strings.Join(words, " ")
}

// Find searches for what was typed: at most perType results of each type,
// or of only that type when it is set.
func (s *Service) Find(ctx context.Context, a Access, typed, only string, perType int) ([]Hit, error) {
	tsq, words := Query(typed)
	if tsq == "" {
		return []Hit{}, nil
	}
	defer func(start time.Time) { metrics.SearchLatency.Observe(time.Since(start).Seconds()) }(time.Now())
	if err := s.sync(ctx); err != nil {
		return nil, err
	}
	p, err := params(a)
	if err != nil {
		return nil, err
	}
	onlyType := pgtype.Text{String: only, Valid: only != ""}
	n := int32(min(max(perType, 1), 50)) //nolint:gosec // 1 to 50
	q := store.New(s.pool)
	rows, err := q.SearchIndex(ctx, store.SearchIndexParams{AdminAll: p.all, AdminScoped: p.scoped, Reach: p.reach, Tsq: tsq,
		Prefix:   words + "%", // words are letters, digits and spaces only
		OnlyType: onlyType, Barred: nonNil(a.Barred), Me: p.me, MyGroups: p.groups, DataIds: nonNil(a.DataIDs), SharedIds: nonNil(a.SharedSites), PerType: n})
	if err != nil {
		return nil, fmt.Errorf("search: %w", err)
	}
	out := make([]Hit, 0, len(rows))
	for _, r := range rows {
		out = append(out, Hit{Type: r.ObjectType, ID: r.ObjectID, Title: r.Title, Subtitle: r.Subtitle, Admin: r.Admin, Pinned: r.Pinned, Total: int(r.Total)})
	}
	if len(out) > 0 {
		return peopleAdmin(out, a), nil
	}
	// Nothing has those words: look for close spellings of a title instead.
	fuzzy, err := q.SearchIndexFuzzy(ctx, store.SearchIndexFuzzyParams{AdminAll: p.all, AdminScoped: p.scoped, Reach: p.reach, Q: words,
		OnlyType: onlyType, Barred: nonNil(a.Barred), Me: p.me, MyGroups: p.groups, DataIds: nonNil(a.DataIDs), SharedIds: nonNil(a.SharedSites), PerType: n})
	if err != nil {
		return nil, fmt.Errorf("search: %w", err)
	}
	for _, r := range fuzzy {
		out = append(out, Hit{Type: r.ObjectType, ID: r.ObjectID, Title: r.Title, Subtitle: r.Subtitle, Admin: r.Admin, Pinned: r.Pinned, Total: int(r.Total)})
	}
	return peopleAdmin(out, a), nil
}

// Starting is what the palette shows before anything is typed: pinned
// results, then recent ones, each still checked against a.
func (s *Service) Starting(ctx context.Context, a Access) ([]Hit, error) {
	if err := s.sync(ctx); err != nil {
		return nil, err
	}
	p, err := params(a)
	if err != nil {
		return nil, err
	}
	rows, err := store.New(s.pool).SearchStarting(ctx, store.SearchStartingParams{AdminAll: p.all, AdminScoped: p.scoped, Reach: p.reach, Me: p.me, MyGroups: p.groups,
		Barred: nonNil(a.Barred), DataIds: nonNil(a.DataIDs), SharedIds: nonNil(a.SharedSites)})
	if err != nil {
		return nil, fmt.Errorf("search: %w", err)
	}
	out := make([]Hit, 0, len(rows))
	for _, r := range rows {
		out = append(out, Hit{Type: r.ObjectType, ID: r.ObjectID, Title: r.Title, Subtitle: r.Subtitle, Admin: r.Admin, Pinned: r.Pinned})
	}
	return peopleAdmin(out, a), nil
}

// IglooStatuses is the status of each of owner's igloos among ids, for the
// palette's Start, Open and Finish.
func (s *Service) IglooStatuses(ctx context.Context, owner string, ids []string) (map[string]string, error) {
	out := map[string]string{}
	if len(ids) == 0 {
		return out, nil
	}
	var o pgtype.UUID
	if err := o.Scan(owner); err != nil {
		return nil, fmt.Errorf("search: %w", err)
	}
	rows, err := store.New(s.pool).SearchIglooStatuses(ctx, store.SearchIglooStatusesParams{OwnerID: o, Ids: uuids(ids)})
	if err != nil {
		return nil, fmt.Errorf("search: igloo statuses: %w", err)
	}
	for _, r := range rows {
		out[r.ID.String()] = r.Status
	}
	return out, nil
}

// JobIgloos is the igloo of each of the jobs ids, whose page a job's result
// opens.
func (s *Service) JobIgloos(ctx context.Context, ids []string) (map[string]string, error) {
	out := map[string]string{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := store.New(s.pool).SearchJobIgloos(ctx, uuids(ids))
	if err != nil {
		return nil, fmt.Errorf("search: jobs' igloos: %w", err)
	}
	for _, r := range rows {
		out[r.ID.String()] = r.IglooID.String()
	}
	return out, nil
}

// uuids are the ids that are UUIDs.
func uuids(ids []string) []pgtype.UUID {
	keys := make([]pgtype.UUID, 0, len(ids))
	for _, id := range ids {
		var k pgtype.UUID
		if k.Scan(id) == nil {
			keys = append(keys, k)
		}
	}
	return keys
}

// ErrNotFound is a result that is not in the index.
var ErrNotFound = errors.New("search: no such result")

// ErrTooManyPins is a pin over MaxPins.
var ErrTooManyPins = errors.New("search: too many pins")

// Use remembers that a person chose a result, keeping their 20 latest.
func (s *Service) Use(ctx context.Context, userID, typ, id string) error {
	return s.mine(ctx, userID, typ, id, func(q *store.Queries, user pgtype.UUID) error {
		if err := q.UseSearchResult(ctx, store.UseSearchResultParams{UserID: user, ObjectType: typ, ObjectID: id}); err != nil {
			return err
		}
		return q.TrimSearchRecent(ctx, user)
	})
}

// Pin keeps a result at the top of a person's palette.
func (s *Service) Pin(ctx context.Context, userID, typ, id string) error {
	return s.mine(ctx, userID, typ, id, func(q *store.Queries, user pgtype.UUID) error {
		if n, err := q.CountSearchPins(ctx, user); err != nil {
			return err
		} else if n >= MaxPins {
			return ErrTooManyPins
		}
		return q.PinSearchResult(ctx, store.PinSearchResultParams{UserID: user, ObjectType: typ, ObjectID: id})
	})
}

// Unpin takes a pin away; one that is not there is fine.
func (s *Service) Unpin(ctx context.Context, userID, typ, id string) error {
	var user pgtype.UUID
	if err := user.Scan(userID); err != nil {
		return fmt.Errorf("search: %w", err)
	}
	return store.New(s.pool).UnpinSearchResult(ctx, store.UnpinSearchResultParams{UserID: user, ObjectType: typ, ObjectID: id})
}

// mine runs a change to a person's own recent or pinned results, for an
// object that is in the index. Seeing it is checked again on every read, so
// remembering an object reveals nothing.
func (s *Service) mine(ctx context.Context, userID, typ, id string, change func(*store.Queries, pgtype.UUID) error) error {
	var user pgtype.UUID
	if err := user.Scan(userID); err != nil {
		return fmt.Errorf("search: %w", err)
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		ok, err := q.SearchObjectExists(ctx, store.SearchObjectExistsParams{ObjectType: typ, ObjectID: id})
		if err != nil {
			return fmt.Errorf("search: %w", err)
		}
		if !ok {
			return ErrNotFound
		}
		return change(q, user)
	})
}

// sync writes the help sections and settings that ship inside the server
// into the index once a process, and removes those a newer version dropped.
func (s *Service) sync(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.synced {
		return nil
	}
	var keep []string
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		put := func(typ, id, title, subtitle, keywords string) error {
			keep = append(keep, typ+":"+id)
			return q.PutStaticSearchObject(ctx, store.PutStaticSearchObjectParams{ObjectType: typ, ObjectID: id, Title: title, Subtitle: subtitle, Keywords: keywords})
		}
		for _, h := range learning.HelpOf(s.Home) {
			if err := put(Help, h.ID, h.Title, "Help", h.Body); err != nil {
				return err
			}
		}
		for _, c := range registry.Categories() {
			if err := put(SettingCategory, c.ID, c.Name, "Settings", c.ID); err != nil {
				return err
			}
		}
		for _, d := range registry.All() {
			cat, _ := registry.CategoryByID(d.Category)
			if err := put(Setting, d.Key, d.Label, "Settings → "+cat.Name, d.Key+" "+d.Help); err != nil {
				return err
			}
		}
		return q.DropStaleStaticSearchObjects(ctx, store.DropStaleStaticSearchObjectsParams{Types: static, Keep: keep})
	})
	if err != nil {
		return fmt.Errorf("search: index help and settings: %w", err)
	}
	s.synced = true
	return nil
}

type sqlParams struct {
	// all and scoped are the types the caller's admin reach covers everywhere
	// or in part. A person is never among them: barriers alone decide who
	// finds whom, and admin reach only decides where a person links.
	all, scoped []string
	reach       []byte
	me          pgtype.UUID
	groups      []pgtype.UUID
}

func params(a Access) (sqlParams, error) {
	var p sqlParams
	if err := p.me.Scan(a.UserID); err != nil {
		return p, fmt.Errorf("search: %w", err)
	}
	for _, g := range a.Groups {
		var id pgtype.UUID
		if id.Scan(g) == nil {
			p.groups = append(p.groups, id)
		}
	}
	if p.groups == nil {
		p.groups = []pgtype.UUID{}
	}
	reach := map[string]Reach{}
	p.all, p.scoped = []string{}, []string{}
	for typ, r := range a.Reach {
		reach[typ] = r
		switch {
		case r.All && typ != Person:
			p.all = append(p.all, typ)
		case len(r.Groups)+len(r.Centres) > 0 && typ != Person:
			p.scoped = append(p.scoped, typ)
		}
	}
	var err error
	p.reach, err = json.Marshal(reach)
	return p, err
}

// peopleAdmin marks people as admin results for a caller with any users.read
// reach: they link to Admin → Users, which itself holds the caller to their
// scope.
func peopleAdmin(hits []Hit, a Access) []Hit {
	r := a.Reach[Person]
	if r.All || len(r.Groups)+len(r.Centres) > 0 {
		for i := range hits {
			if hits[i].Type == Person {
				hits[i].Admin = true
			}
		}
	}
	return hits
}

func nonNil(l []string) []string {
	if l == nil {
		return []string{}
	}
	return l
}
