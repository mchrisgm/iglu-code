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
	Sites []SiteChoice
	// Jobs are made again once provisioned, switched off, checked then.
	Jobs      []JobChoice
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
	if err := json.Unmarshal(r.SitesJson, &d.Sites); err != nil {
		return d, err
	}
	return d, json.Unmarshal(r.JobsJson, &d.Jobs)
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

// JobChoice is a job to make (spec §23), as an igloo settings file holds it:
// name and run are the keys of `.iglu.yml`'s suggested jobs (§11.1).
type JobChoice struct {
	Name           string            `json:"name" yaml:"name"`
	Run            []string          `json:"run,omitempty" yaml:"run,omitempty"`
	Notebook       string            `json:"notebook,omitempty" yaml:"notebook,omitempty"`
	Params         map[string]any    `json:"params,omitempty" yaml:"params,omitempty"`
	Workdir        string            `json:"workdir,omitempty" yaml:"workdir,omitempty"`
	Env            map[string]string `json:"env,omitempty" yaml:"env,omitempty"`
	Cron           string            `json:"cron,omitempty" yaml:"cron,omitempty"`
	TZ             string            `json:"tz,omitempty" yaml:"tz,omitempty"`
	StartsOn       string            `json:"starts_on,omitempty" yaml:"starts_on,omitempty"`
	EndsOn         string            `json:"ends_on,omitempty" yaml:"ends_on,omitempty"`
	TimeoutMinutes int               `json:"timeout_minutes,omitempty" yaml:"timeout_minutes,omitempty"`
	Concurrency    string            `json:"concurrency,omitempty" yaml:"concurrency,omitempty"`
	AfterRun       string            `json:"after_run,omitempty" yaml:"after_run,omitempty"`
	// NotifyOn left out is a job's default; an empty list notifies of nothing.
	NotifyOn    []string `json:"notify_on" yaml:"notify_on"`
	OutputFiles []string `json:"output_files,omitempty" yaml:"output_files,omitempty"`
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
	jobs, err := json.Marshal(d.Jobs)
	if err != nil {
		return Definition{}, err
	}
	if d.Jobs == nil {
		jobs = []byte("[]")
	}
	if len(d.Jobs) > 50 || len(jobs) > 1<<20 {
		return Definition{}, &Refusal{Code: "invalid", Message: "A definition holds at most 50 jobs, of 1 MB together."}
	}
	for _, j := range d.Jobs {
		for _, day := range []string{j.StartsOn, j.EndsOn} {
			if _, err := time.Parse(time.DateOnly, day); day != "" && err != nil {
				return Definition{}, &Refusal{Code: "invalid", Message: "The job " + j.Name + " starts or ends on a day that is not written as 2026-12-31."}
			}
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
		Description: d.Description, TemplateID: d.Template, SettingsJson: settings, DataJson: data, SitesJson: sites, JobsJson: jobs, CreatedBy: creator})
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
