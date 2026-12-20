package packages

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// Profile is a registry profile (§9.2): the registries each package manager
// uses, primary first, and its options.
type Profile struct {
	ID, Name, Description string
	Entries               map[string][]string
	Options               map[string]map[string]any
	Version               int
	UpdatedAt             time.Time
}

// ProfileDraft is a profile as someone wants it to be.
type ProfileDraft struct {
	Name, Description string
	Entries           map[string][]string
	Options           map[string]map[string]any
}

type kind int

const (
	kindBool kind = iota
	kindInt
	kindText
	kindList  // of text
	kindScope // npm: {"@scope": registry id}
	kindURLs  // conda: {"name": https address}
	kindEnv   // text for an environment variable: no quotes or shell syntax
	kindKey   // apt: an ASCII-armored OpenPGP public key
)

// options are the settings a profile may give each package manager, beyond
// its registries (§9.2). Values end up in config files, so text is one line.
var options = map[string]map[string]kind{
	"pip":    {"timeout": kindInt, "retries": kindInt, "require_hashes": kindBool, "no_binary": kindText, "only_binary": kindText},
	"npm":    {"strict_ssl": kindBool, "always_auth": kindBool, "audit": kindBool, "fund": kindBool, "ignore_scripts": kindBool, "scopes": kindScope},
	"apt":    {"suite": kindText, "components": kindText, "signing_key": kindKey},
	"conda":  {"channel_alias": kindText, "default_channels": kindList, "custom_channels": kindURLs},
	"maven":  {"mirror_of": kindText},
	"gradle": {"mirror_of": kindText},
	"go":     {"gonosumdb": kindEnv, "goprivate": kindEnv, "goflags": kindEnv},
}

var (
	errProfileNotFound = &Problem{Code: "not_found", Message: "There is no registry profile with that id."}
	npmScope           = regexp.MustCompile(`^@[a-z0-9][a-z0-9._-]{0,213}$`)
	// oneLine is text safe to write into a config file: printable, no line breaks.
	oneLine = regexp.MustCompile(`^[^\x00-\x1f\x7f]{1,500}$`)
	// envText is what goes single-quoted into sh and systemd's EnvironmentFile.
	envText = regexp.MustCompile(`^[A-Za-z0-9 ._,/*=@:+~-]{1,500}$`)
)

// Profiles reads and changes registry profiles.
type Profiles struct{ pool *store.DB }

// NewProfiles returns Profiles on pool.
func NewProfiles(pool *pgxpool.Pool) *Profiles { return &Profiles{pool: store.Route(pool)} }

// List returns every profile by name.
func (p *Profiles) List(ctx context.Context) ([]Profile, error) {
	rows, err := store.New(p.pool).PackageProfiles(ctx)
	if err != nil {
		return nil, fmt.Errorf("packages: profiles: %w", err)
	}
	out := make([]Profile, len(rows))
	for i, row := range rows {
		if out[i], err = profileOf(row); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// Get returns one profile.
func (p *Profiles) Get(ctx context.Context, id string) (Profile, error) {
	row, err := store.New(p.pool).PackageProfile(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Profile{}, errProfileNotFound
	}
	if err != nil {
		return Profile{}, fmt.Errorf("packages: profile: %w", err)
	}
	return profileOf(row)
}

// Create stores a new profile under id.
func (p *Profiles) Create(ctx context.Context, id string, d ProfileDraft) (Profile, error) {
	if !slug.MatchString(id) {
		return Profile{}, invalid("id", "The id must be 2 to 64 lower-case letters, digits and dashes, such as data-science.")
	}
	params, err := p.check(ctx, d)
	if err != nil {
		return Profile{}, err
	}
	params.ID = id
	if _, err := store.New(p.pool).InsertPackageProfile(ctx, params); err != nil {
		return Profile{}, profileWriteError(err, id, params.Name)
	}
	return p.Get(ctx, id)
}

// Change replaces a profile with d, at the version the caller read.
func (p *Profiles) Change(ctx context.Context, id string, version int, d ProfileDraft) (Profile, error) {
	if _, err := p.Get(ctx, id); err != nil {
		return Profile{}, err
	}
	params, err := p.check(ctx, d)
	if err != nil {
		return Profile{}, err
	}
	_, err = store.New(p.pool).UpdatePackageProfile(ctx, store.UpdatePackageProfileParams{ID: id, Name: params.Name,
		Description: params.Description, EntriesJson: params.EntriesJson, ExtraConfigJson: params.ExtraConfigJson,
		Version: int32(version)}) //nolint:gosec // G115: a version the caller read back, far below 2^31
	if errors.Is(err, pgx.ErrNoRows) {
		return Profile{}, &Problem{Code: "conflict", Message: "Someone else changed this profile. Reload it and make your change again."}
	}
	if err != nil {
		return Profile{}, profileWriteError(err, id, params.Name)
	}
	return p.Get(ctx, id)
}

// Delete removes a profile no policy and no igloo names.
func (p *Profiles) Delete(ctx context.Context, id string) error {
	prof, err := p.Get(ctx, id)
	if err != nil {
		return err
	}
	n, err := store.New(p.pool).DeletePackageProfile(ctx, id)
	if err != nil {
		return fmt.Errorf("packages: delete profile: %w", err)
	}
	if n == 0 {
		return &Problem{Code: "in_use", Message: fmt.Sprintf("%s is named by policies or igloos. Take it out of them first.", prof.Name)}
	}
	return nil
}

// check trims d and checks it against the registries that exist.
func (p *Profiles) check(ctx context.Context, d ProfileDraft) (store.InsertPackageProfileParams, error) {
	params := store.InsertPackageProfileParams{Name: strings.TrimSpace(d.Name), Description: strings.TrimSpace(d.Description)}
	if params.Name == "" || len(params.Name) > 100 {
		return params, invalid("name", "Give the profile a name of up to 100 characters.")
	}
	if len(params.Description) > 500 {
		return params, invalid("description", "Keep the description to 500 characters.")
	}
	regs, err := (&Registries{pool: p.pool}).List(ctx)
	if err != nil {
		return params, err
	}
	ecosystemOf := map[string]string{}
	for _, r := range regs {
		ecosystemOf[r.ID] = r.Ecosystem
	}
	if len(d.Entries) == 0 {
		return params, invalid("entries", "Choose at least one registry.")
	}
	for eco, ids := range d.Entries {
		if !slices.Contains(Ecosystems, eco) || len(ids) == 0 {
			return params, invalid("entries", fmt.Sprintf("%q is not a package manager Iglu configures, or has no registries.", eco))
		}
		for i, id := range ids {
			if ecosystemOf[id] != eco || slices.Contains(ids[:i], id) {
				return params, invalid("entries", fmt.Sprintf("%q is not a %s registry, or is listed twice.", id, eco))
			}
		}
	}
	for eco, opts := range d.Options {
		if _, used := d.Entries[eco]; !used || options[eco] == nil {
			return params, invalid("options", fmt.Sprintf("There are options for %s, but the profile gives it no registry, or it has none.", eco))
		}
		for key, v := range opts {
			k, ok := options[eco][key]
			if !ok {
				return params, invalid("options", fmt.Sprintf("%s has no option %q.", eco, key))
			}
			if !fits(k, v, ecosystemOf) {
				return params, invalid("options", fmt.Sprintf("The %s option %q has a value it cannot take.", eco, key))
			}
		}
	}
	if params.EntriesJson, err = json.Marshal(d.Entries); err != nil {
		return params, err
	}
	if d.Options == nil {
		d.Options = map[string]map[string]any{}
	}
	params.ExtraConfigJson, err = json.Marshal(d.Options)
	return params, err
}

// fits says whether v, as decoded from JSON, is a value of kind k.
func fits(k kind, v any, ecosystemOf map[string]string) bool {
	switch k {
	case kindBool:
		_, ok := v.(bool)
		return ok
	case kindInt:
		n, ok := v.(float64)
		return ok && n == math.Trunc(n) && n >= 0 && n <= 3600
	case kindText:
		s, ok := v.(string)
		return ok && oneLine.MatchString(s)
	case kindEnv:
		s, ok := v.(string)
		return ok && envText.MatchString(s)
	case kindKey:
		s, ok := v.(string)
		return ok && agentapi.AptKey(s)
	case kindList:
		l, ok := v.([]any)
		for _, e := range l {
			if s, isText := e.(string); !isText || !oneLine.MatchString(s) {
				return false
			}
		}
		return ok
	case kindScope, kindURLs:
		m, ok := v.(map[string]any)
		for key, e := range m {
			s, isText := e.(string)
			switch {
			case !isText:
				return false
			case k == kindScope && (!npmScope.MatchString(key) || ecosystemOf[s] != "npm"):
				return false
			case k == kindURLs && (!oneLine.MatchString(key) || checkURL(s, false) != ""):
				return false
			}
		}
		return ok
	}
	return false
}

func profileWriteError(err error, id, name string) error {
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23505" {
		if pg.ConstraintName == "package_profiles_pkey" {
			return &Problem{Code: "id_taken", Message: fmt.Sprintf("There is already a profile with the id %q.", id), Field: "id"}
		}
		return &Problem{Code: "name_taken", Message: fmt.Sprintf("There is already a profile named %q.", name), Field: "name"}
	}
	return fmt.Errorf("packages: write profile: %w", err)
}

func profileOf(row store.PackageProfile) (Profile, error) {
	out := Profile{ID: row.ID, Name: row.Name, Description: row.Description, Version: int(row.Version), UpdatedAt: row.UpdatedAt.Time}
	if err := json.Unmarshal(row.EntriesJson, &out.Entries); err != nil {
		return out, fmt.Errorf("packages: profile %s entries: %w", row.ID, err)
	}
	if err := json.Unmarshal(row.ExtraConfigJson, &out.Options); err != nil {
		return out, fmt.Errorf("packages: profile %s options: %w", row.ID, err)
	}
	return out, nil
}
