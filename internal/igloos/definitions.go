package igloos

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// Definition is an igloo configuration kept in the "saved definition" state
// (spec §13.4): imported, never built. Its owner provisions it through the
// ordinary create route, which checks it against their entitlements then.
type Definition struct {
	ID, Owner, Name, Description, Template string
	Settings                               map[string]json.RawMessage
	// Data are the sources it attaches once provisioned, checked then.
	Data []DataChoice
	// Sites are hosted again once provisioned, checked then.
	Sites     []SiteChoice
	CreatedAt time.Time
}

var errNoDefinition = &Refusal{Code: "not_found", Message: "There is no such saved definition."}

func definition(r store.IglooDefinition) (Definition, error) {
	d := Definition{ID: r.ID.String(), Owner: r.OwnerID.String(), Name: r.Name, Description: r.Description, Template: r.TemplateID,
		CreatedAt: r.CreatedAt.Time}
	if err := json.Unmarshal(r.SettingsJson, &d.Settings); err != nil {
		return d, err
	}
	if err := json.Unmarshal(r.DataJson, &d.Data); err != nil {
		return d, err
	}
	return d, json.Unmarshal(r.SitesJson, &d.Sites)
}

// DataChoice is a data source to attach, by slug (spec §8.4).
type DataChoice struct {
	Source string `json:"source"`
	Mode   string `json:"mode"`
}

// SiteChoice is a site to host (spec §24). Folder is for the static types,
// Port for a live one.
type SiteChoice struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Port     int    `json:"port,omitempty"`
	Folder   string `json:"folder,omitempty"`
	Exposure string `json:"exposure"`
}

// SaveDefinition keeps d for its owner, replacing one of the same name; by
// is who saved it.
func (s *Service) SaveDefinition(ctx context.Context, by string, d Definition) (Definition, error) {
	var owner, creator pgtype.UUID
	if err := owner.Scan(d.Owner); err != nil {
		return Definition{}, err
	}
	_ = creator.Scan(by) // none when by is empty
	switch {
	case !NameRule.MatchString(d.Name):
		return Definition{}, &Refusal{Code: "bad_name", Message: "Use 3 to 64 lower-case letters, digits and hyphens, starting and ending with a letter or digit."}
	case len(d.Description) > 500:
		return Definition{}, &Refusal{Code: "bad_description", Message: "Keep the description to 500 characters."}
	case len(d.Template) > 63 || len(d.Settings) > 200 || len(d.Data) > 50:
		return Definition{}, &Refusal{Code: "invalid", Message: "A definition names a template of up to 63 characters, at most 200 settings and at most 50 data sources."}
	}
	for _, c := range d.Data {
		if len(c.Source) > 48 || (c.Mode != "read" && c.Mode != "read_write") {
			return Definition{}, &Refusal{Code: "invalid", Message: "Each data source needs its slug and a mode of read or read_write."}
		}
	}
	if len(d.Sites) > 50 {
		return Definition{}, &Refusal{Code: "invalid", Message: "A definition names at most 50 sites."}
	}
	for _, site := range d.Sites {
		if len(site.Name) > 64 || len(site.Type) > 32 || len(site.Folder) > 1024 || len(site.Exposure) > 16 {
			return Definition{}, &Refusal{Code: "invalid", Message: "A site in this definition has a value that is too long."}
		}
	}
	sites, err := json.Marshal(d.Sites)
	if err != nil {
		return Definition{}, err
	}
	if d.Sites == nil {
		sites = []byte("[]")
	}
	data, err := json.Marshal(d.Data)
	if err != nil {
		return Definition{}, err
	}
	if d.Data == nil {
		data = []byte("[]")
	}
	settings, err := json.Marshal(d.Settings)
	if err != nil {
		return Definition{}, err
	}
	if d.Settings == nil {
		settings = []byte("{}")
	}
	row, err := store.New(store.Route(s.pool)).SaveIglooDefinition(ctx, store.SaveIglooDefinitionParams{OwnerID: owner, Name: d.Name,
		Description: d.Description, TemplateID: d.Template, SettingsJson: settings, DataJson: data, SitesJson: sites, CreatedBy: creator})
	if err != nil {
		return Definition{}, err
	}
	return definition(row)
}

// Definitions are the owner's saved definitions, by name.
func (s *Service) Definitions(ctx context.Context, owner string) ([]Definition, error) {
	var id pgtype.UUID
	if err := id.Scan(owner); err != nil {
		return nil, err
	}
	rows, err := store.New(store.Route(s.pool)).IglooDefinitionsOf(ctx, id)
	if err != nil {
		return nil, err
	}
	out := make([]Definition, 0, len(rows))
	for _, r := range rows {
		d, err := definition(r)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, nil
}

// Definition is one of the owner's saved definitions.
func (s *Service) Definition(ctx context.Context, owner, id string) (Definition, error) {
	var o, i pgtype.UUID
	if o.Scan(owner) != nil || i.Scan(id) != nil {
		return Definition{}, errNoDefinition
	}
	row, err := store.New(store.Route(s.pool)).IglooDefinition(ctx, store.IglooDefinitionParams{ID: i, OwnerID: o})
	if errors.Is(err, pgx.ErrNoRows) {
		return Definition{}, errNoDefinition
	}
	if err != nil {
		return Definition{}, err
	}
	return definition(row)
}

// DeleteDefinition deletes one of the owner's saved definitions.
func (s *Service) DeleteDefinition(ctx context.Context, owner, id string) error {
	var o, i pgtype.UUID
	if o.Scan(owner) != nil || i.Scan(id) != nil {
		return errNoDefinition
	}
	n, err := store.New(store.Route(s.pool)).DeleteIglooDefinition(ctx, store.DeleteIglooDefinitionParams{ID: i, OwnerID: o})
	if err == nil && n == 0 {
		return errNoDefinition
	}
	return err
}
