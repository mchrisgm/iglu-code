package datasources

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/groups"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// Environments and Classifications are §8.1's.
var (
	Environments    = []string{"dev", "test", "uat", "prod"}
	Classifications = []string{"public", "internal", "confidential", "restricted"}
)

// SecretRefs names the secrets in the secrets store of a service account (§8.2): one
// for read and, optionally, a separate one for read-write.
type SecretRefs struct {
	Read      string `json:"read,omitempty"`
	ReadWrite string `json:"read_write,omitempty"`
}

// Source is one catalogue entry. Its JSON is the API's (spec §8.1).
type Source struct {
	ID             string     `json:"id"`
	Slug           string     `json:"slug"`
	Name           string     `json:"name"`
	Description    string     `json:"description"`
	Type           string     `json:"type"`
	Environment    string     `json:"environment"`
	Classification string     `json:"classification"`
	Owners         []string   `json:"owners"`            // user ids
	Steward        string     `json:"steward,omitempty"` // group id
	Config         Config     `json:"config"`
	Targets        []Target   `json:"targets"`
	AuthModes      []string   `json:"auth_modes"`
	Secrets        SecretRefs `json:"secrets"`
	Discoverable   bool       `json:"discoverable"`
	BarrierSide    string     `json:"barrier_side"`
	Tags           []string   `json:"tags"`
	DocsURL        string     `json:"docs_url"`
	ReviewDue      *time.Time `json:"review_due,omitempty"`
	OwnerCanGrant  bool       `json:"owner_can_grant"`
	Enabled        bool       `json:"enabled"`
	Version        int        `json:"version"`
	UpdatedAt      time.Time  `json:"updated_at"`
}

// Draft is a source as someone wants it to be, in the API's JSON.
// Discoverable nil means the default: discoverable unless restricted (§8.1).
type Draft struct {
	Name           string     `json:"name"`
	Description    string     `json:"description"`
	Type           string     `json:"type"`
	Environment    string     `json:"environment"`
	Classification string     `json:"classification"`
	Owners         []string   `json:"owners"`
	Steward        string     `json:"steward"`
	Config         Config     `json:"config"`
	AuthModes      []string   `json:"auth_modes"`
	Secrets        SecretRefs `json:"secrets"`
	Discoverable   *bool      `json:"discoverable"`
	BarrierSide    string     `json:"barrier_side"`
	Tags           []string   `json:"tags"`
	DocsURL        string     `json:"docs_url"`
	ReviewDue      *time.Time `json:"review_due"`
	OwnerCanGrant  bool       `json:"owner_can_grant"`
	Enabled        bool       `json:"enabled"`
}

// Problem is a refusal the caller can show, with the field it is about.
type Problem struct{ Code, Message, Field string }

func (p *Problem) Error() string { return "datasources: " + p.Code + ": " + p.Message }

func invalid(field, message string) *Problem {
	return &Problem{Code: "invalid", Message: message, Field: field}
}

var (
	errNotFound = &Problem{Code: "not_found", Message: "There is no data source with that slug."}
	slug        = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,46}[a-z0-9]$`)
	tag         = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,38}[a-z0-9]$`)
	secretName  = regexp.MustCompile(`^[0-9A-Za-z-]{1,127}$`)
)

// Catalog reads and changes the data source catalogue.
type Catalog struct {
	pool   *store.DB
	groups *groups.Service
	// Allowed returns DATA_ALLOWED_CIDRS as it is now.
	Allowed func() []netip.Prefix
	// Gateway, set in mock mode only, changes the Probers it makes.
	Gateway func(*Prober)
}

// NewCatalog returns a Catalog on pool.
func NewCatalog(pool *pgxpool.Pool, allowed func() []netip.Prefix) *Catalog {
	return &Catalog{pool: store.Route(pool), groups: groups.New(pool), Allowed: allowed}
}

// List returns every source by name.
func (c *Catalog) List(ctx context.Context) ([]Source, error) {
	rows, err := store.New(c.pool).DataSources(ctx)
	if err != nil {
		return nil, fmt.Errorf("datasources: list: %w", err)
	}
	out := make([]Source, 0, len(rows))
	for _, r := range rows {
		s, err := sourceOf(r)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, nil
}

// Get returns one source by its slug.
func (c *Catalog) Get(ctx context.Context, slugName string) (Source, error) {
	r, err := store.New(c.pool).DataSource(ctx, slugName)
	if errors.Is(err, pgx.ErrNoRows) {
		return Source{}, errNotFound
	}
	if err != nil {
		return Source{}, fmt.Errorf("datasources: get: %w", err)
	}
	return sourceOf(r)
}

// Affected are the people to tell when src stops being available: its owners
// and everyone with an igloo it is attached to (spec §8.1).
func (c *Catalog) Affected(ctx context.Context, src Source) ([]string, error) {
	ids, err := store.New(c.pool).DataAttachedPeople(ctx, src.Slug)
	if err != nil {
		return nil, fmt.Errorf("datasources: who has it attached: %w", err)
	}
	out := slices.Clone(src.Owners)
	for _, id := range ids {
		out = append(out, id.String())
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}

// Create stores a new source under slugName.
func (c *Catalog) Create(ctx context.Context, slugName string, d Draft) (Source, error) {
	if !slug.MatchString(slugName) {
		return Source{}, invalid("slug", "The slug must be 2 to 48 lower-case letters, digits and dashes, such as trades-uat.")
	}
	p, err := c.check(ctx, d)
	if err != nil {
		return Source{}, err
	}
	p.Slug = slugName
	if _, err := store.New(c.pool).InsertDataSource(ctx, p); err != nil {
		return Source{}, writeError(err, slugName, p.Name)
	}
	return c.Get(ctx, slugName)
}

// Change replaces a source with d, at the version the caller read. Its type
// cannot change: the config, the rules and the igloos' files depend on it.
func (c *Catalog) Change(ctx context.Context, slugName string, version int, d Draft) (Source, error) {
	old, err := c.Get(ctx, slugName)
	if err != nil {
		return Source{}, err
	}
	if d.Type != old.Type {
		return Source{}, invalid("type", "A source's type cannot change. Make a new source instead.")
	}
	p, err := c.check(ctx, d)
	if err != nil {
		return Source{}, err
	}
	_, err = store.New(c.pool).UpdateDataSource(ctx, store.UpdateDataSourceParams{Slug: slugName, Name: p.Name, Description: p.Description,
		OwnerUserIds: p.OwnerUserIds, StewardGroupID: p.StewardGroupID, Environment: p.Environment, Classification: p.Classification,
		ConfigJson: p.ConfigJson, AuthModesAllowed: p.AuthModesAllowed, SecretRefsJson: p.SecretRefsJson, Discoverable: p.Discoverable,
		BarrierSide: p.BarrierSide, Tags: p.Tags, DocsUrl: p.DocsUrl, ReviewDueAt: p.ReviewDueAt, OwnerCanGrantDirectly: p.OwnerCanGrantDirectly,
		Enabled: p.Enabled, Version: int32(version)}) //nolint:gosec // G115: a version the caller read back, far below 2^31
	if errors.Is(err, pgx.ErrNoRows) {
		return Source{}, &Problem{Code: "conflict", Message: "Someone else changed this data source. Reload it and make your change again."}
	}
	if err != nil {
		return Source{}, writeError(err, slugName, p.Name)
	}
	return c.Get(ctx, slugName)
}

// Delete removes a source nobody can reach any more. One with an attachment,
// a live grant or an open request is disabled instead: deleting it would take
// those records with it.
func (c *Catalog) Delete(ctx context.Context, slugName string) error {
	used, err := store.New(c.pool).DataSourceInUse(ctx, slugName)
	if err != nil {
		return fmt.Errorf("datasources: delete: %w", err)
	}
	if used {
		return &Problem{Code: "in_use", Message: "This data source is attached to igloos, or has access that is live or asked for. Disable it instead."}
	}
	n, err := store.New(c.pool).DeleteDataSource(ctx, slugName)
	if err != nil {
		return fmt.Errorf("datasources: delete: %w", err)
	}
	if n == 0 {
		return errNotFound
	}
	return nil
}

// check trims d and checks every field, in the order a form shows them.
func (c *Catalog) check(ctx context.Context, d Draft) (store.InsertDataSourceParams, error) {
	p := store.InsertDataSourceParams{Name: strings.TrimSpace(d.Name), Description: strings.TrimSpace(d.Description), Type: d.Type,
		Environment: d.Environment, Classification: d.Classification, BarrierSide: strings.TrimSpace(d.BarrierSide),
		DocsUrl: strings.TrimSpace(d.DocsURL), OwnerCanGrantDirectly: d.OwnerCanGrant, Enabled: d.Enabled}
	switch {
	case p.Name == "" || len(p.Name) > 100:
		return p, invalid("name", "Give the source a name of up to 100 characters.")
	case len(p.Description) > 2000:
		return p, invalid("description", "Keep the description to 2,000 characters.")
	case !slices.Contains(Types, p.Type):
		return p, invalid("type", "Choose the kind of source.")
	case !slices.Contains(Environments, p.Environment):
		return p, invalid("environment", "Choose dev, test, uat or prod.")
	case !slices.Contains(Classifications, p.Classification):
		return p, invalid("classification", "Choose public, internal, confidential or restricted.")
	}
	// Owners must be active people: they approve requests and review access.
	if len(d.Owners) == 0 {
		return p, invalid("owners", "Name at least one owner: owners approve access requests.")
	}
	for _, o := range d.Owners {
		var id pgtype.UUID
		if id.Scan(o) != nil {
			return p, invalid("owners", "Choose owners from the people in Iglu.")
		}
		if !slices.Contains(p.OwnerUserIds, id) {
			p.OwnerUserIds = append(p.OwnerUserIds, id)
		}
	}
	active, err := store.New(c.pool).ActiveUsersAmong(ctx, p.OwnerUserIds)
	if err != nil {
		return p, fmt.Errorf("datasources: owners: %w", err)
	}
	if len(active) != len(p.OwnerUserIds) {
		return p, invalid("owners", "Every owner must be an active person in Iglu.")
	}
	if d.Steward != "" && p.StewardGroupID.Scan(d.Steward) != nil {
		return p, invalid("steward", "Choose the steward group from Iglu's groups.")
	}
	cfg := d.Config
	targets, problem := check(p.Type, &cfg)
	if problem != nil {
		return p, problem
	}
	if out := Outside(targets, c.Allowed()); len(out) > 0 {
		return p, invalid("config", fmt.Sprintf("%s is outside the networks data sources may be in. Ask a platform admin to check the data networks setting.", strings.Join(out, ", ")))
	}
	for _, m := range d.AuthModes {
		if !slices.Contains(modesFor[p.Type], m) {
			return p, invalid("auth_modes", fmt.Sprintf("A %s source can use %s.", p.Type, strings.Join(modesFor[p.Type], ", ")))
		}
		if !slices.Contains(p.AuthModesAllowed, m) {
			p.AuthModesAllowed = append(p.AuthModesAllowed, m)
		}
	}
	// Snowflake and APIs have no scope Microsoft names for everyone.
	_, named := entraScopes[p.Type]
	switch {
	case !slices.Contains(p.AuthModesAllowed, "entra_token") || named:
		cfg.TokenScope = ""
	case !tokenScope.MatchString(cfg.TokenScope):
		return p, invalid("config.token_scope", "Give the Entra scope to ask for, such as api://1d2c.../session:scope:analyst or https://api.firm.example/.default.")
	}
	cfg = keep(p.Type, cfg)
	if cfg.CABundle != "" {
		if _, err := store.New(c.pool).CABundle(ctx, cfg.CABundle); errors.Is(err, pgx.ErrNoRows) {
			return p, invalid("config.ca_bundle", "There is no CA bundle with that id.")
		} else if err != nil {
			return p, fmt.Errorf("datasources: ca bundle: %w", err)
		}
	}
	if p.ConfigJson, err = json.Marshal(cfg); err != nil {
		return p, err
	}
	if len(p.AuthModesAllowed) == 0 {
		return p, invalid("auth_modes", "Allow at least one way to authenticate.")
	}
	// A service account needs its secret, except an NFS export, which the
	// host mounts without credentials (§8.5).
	refs := SecretRefs{Read: strings.TrimSpace(d.Secrets.Read), ReadWrite: strings.TrimSpace(d.Secrets.ReadWrite)}
	needsSecret := slices.Contains(p.AuthModesAllowed, "service") && p.Type != "nfs" && (p.Type != "s3" || cfg.RoleARN == "")
	switch {
	case refs.Read != "" && !secretName.MatchString(refs.Read), refs.ReadWrite != "" && !secretName.MatchString(refs.ReadWrite):
		return p, invalid("secrets", "Give the names of secrets in the secrets store: letters, digits and dashes.")
	case needsSecret && refs.Read == "":
		return p, invalid("secrets", "Name the secret in the secrets store that holds the service account, so Iglu can connect for people.")
	case !slices.Contains(p.AuthModesAllowed, "service"):
		refs = SecretRefs{}
	}
	if p.SecretRefsJson, err = json.Marshal(refs); err != nil {
		return p, err
	}
	p.Discoverable = p.Classification != "restricted"
	if d.Discoverable != nil {
		p.Discoverable = *d.Discoverable
	}
	// The barrier side names a group, which a barrier then holds it to (§5.9).
	if p.BarrierSide != "" {
		var id pgtype.UUID
		var found []string
		if id.Scan(p.BarrierSide) == nil {
			if found, err = c.groups.Above(ctx, id.String()); err != nil {
				return p, fmt.Errorf("datasources: barrier side: %w", err)
			}
		}
		if len(found) == 0 {
			return p, invalid("barrier_side", "Choose the barrier side from Iglu's groups.")
		}
		p.BarrierSide = id.String()
	}
	p.Tags = []string{}
	for _, t := range d.Tags {
		t = strings.ToLower(strings.TrimSpace(t))
		if !tag.MatchString(t) {
			return p, invalid("tags", "Use tags of lower-case letters, digits and dashes, such as market-data.")
		}
		if !slices.Contains(p.Tags, t) {
			p.Tags = append(p.Tags, t)
		}
	}
	if p.DocsUrl != "" {
		if u, err := url.Parse(p.DocsUrl); err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || len(p.DocsUrl) > 2000 {
			return p, invalid("docs_url", "Give the documentation's full address, such as https://wiki.firm.example/data/trades.")
		}
	}
	if d.ReviewDue != nil {
		p.ReviewDueAt = pgtype.Timestamptz{Time: *d.ReviewDue, Valid: true}
	}
	return p, nil
}

func writeError(err error, slugName, name string) error {
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23503" {
		return invalid("steward", "There is no group with that id. Choose one from the list.")
	}
	if errors.As(err, &pg) && pg.Code == "23505" {
		if pg.ConstraintName == "data_sources_name" {
			return &Problem{Code: "name_taken", Message: fmt.Sprintf("There is already a data source named %q.", name), Field: "name"}
		}
		return &Problem{Code: "slug_taken", Message: fmt.Sprintf("There is already a data source with the slug %q.", slugName), Field: "slug"}
	}
	return fmt.Errorf("datasources: write: %w", err)
}

func sourceOf(r store.DataSource) (Source, error) {
	s := Source{ID: r.ID.String(), Slug: r.Slug, Name: r.Name, Description: r.Description, Type: r.Type, Environment: r.Environment,
		Classification: r.Classification, AuthModes: r.AuthModesAllowed, Discoverable: r.Discoverable, BarrierSide: r.BarrierSide,
		Tags: r.Tags, DocsURL: r.DocsUrl, OwnerCanGrant: r.OwnerCanGrantDirectly, Enabled: r.Enabled, Version: int(r.Version),
		UpdatedAt: r.UpdatedAt.Time, Owners: []string{}}
	for _, o := range r.OwnerUserIds {
		s.Owners = append(s.Owners, o.String())
	}
	if r.StewardGroupID.Valid {
		s.Steward = r.StewardGroupID.String()
	}
	if r.ReviewDueAt.Valid {
		t := r.ReviewDueAt.Time
		s.ReviewDue = &t
	}
	if err := errors.Join(json.Unmarshal(r.ConfigJson, &s.Config), json.Unmarshal(r.SecretRefsJson, &s.Secrets)); err != nil {
		return s, fmt.Errorf("datasources: %s: %w", r.Slug, err)
	}
	s.Targets, _ = check(s.Type, &s.Config)
	if s.Targets == nil {
		s.Targets = []Target{}
	}
	return s, nil
}
