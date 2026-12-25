package hosting

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"regexp"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/mchrisgm/iglu-code/internal/naming"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// nameShape is a site name (spec §24.4): lowercase letters, digits and
// hyphens, 3–40 characters, not starting or ending with a hyphen.
var nameShape = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,38}[a-z0-9]$`)

// builtinReserved can never be taken and cannot be removed (spec §24.4).
var builtinReserved = []string{"www", "api", "admin", "iglu", "ws", "login", "auth", "mail", "static", "status", "docs"}

// Name is the answer to "may this person name a site this?".
type Name struct {
	Name      string `json:"name"`
	Available bool   `json:"available"`
	Address   string `json:"address"`
	// Problem says why not, in words for the person.
	Problem string `json:"problem,omitempty"`
}

// CheckName says whether owner may give one of their sites the name: site
// is the site being renamed, or empty for a new one.
func (s *Service) CheckName(ctx context.Context, owner, site, name string) (Name, error) {
	out := Name{Name: name, Address: s.Address(ctx, name)}
	why, err := s.nameProblem(ctx, store.New(s.pool), owner, site, name)
	out.Problem, out.Available = why, why == "" && err == nil
	return out, err
}

// nameProblem is why the name cannot be taken, or empty.
func (s *Service) nameProblem(ctx context.Context, q *store.Queries, owner, site, name string) (string, error) {
	if !nameShape.MatchString(name) {
		return "Use 3 to 40 lowercase letters, digits and hyphens, starting and ending with a letter or digit.", nil
	}
	var extra []string
	if err := s.Settings.Decode("hosting.reserved_names", &extra); err != nil {
		return "", err
	}
	if slices.Contains(builtinReserved, name) || slices.Contains(extra, name) {
		return name + " is reserved. Choose another name.", nil
	}
	if err := q.DeleteEndedSiteNames(ctx, at(s.Now())); err != nil {
		return "", err
	}
	held, err := q.SiteName(ctx, name)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		return "", err
	case held.Kind == "reserved" && held.OwnerGroup.Valid:
		in, err := s.inGroup(ctx, owner, held.OwnerGroup.String())
		if err != nil {
			return "", err
		}
		if !in {
			return name + " is kept for another team. Choose another name.", nil
		}
	case held.Kind == "reserved":
		return name + " is reserved. Choose another name.", nil
	case held.Kind == "redirect" && held.SiteID.String() == site && site != "":
		// Renaming a site back to the name it had: the redirect gives way.
	case held.Kind == "redirect":
		return name + " was renamed recently and still points at its new name. Choose another name.", nil
	case held.Kind == "cooldown":
		return name + " belonged to a site that ended recently, so it is held until " + held.Until.Time.Format("2 Jan") +
			" to keep old bookmarks from reaching someone else's site.", nil
	}
	taken, err := q.SiteByName(ctx, name)
	if errors.Is(err, pgx.ErrNoRows) {
		return s.ruleProblem(ctx, owner, name)
	}
	if err != nil {
		return "", err
	}
	if taken.ID.String() == site {
		return "", nil
	}
	return name + " is taken. Choose another name.", nil
}

// ruleProblem is why the name follows none of the owner's site naming rules
// (hosting.naming_rule, spec §24.4), or empty. A person with several may follow
// any one. Practice sites are named by the practice rules instead.
func (s *Service) ruleProblem(ctx context.Context, owner, name string) (string, error) {
	if strings.HasPrefix(name, practiceName) {
		return "", nil
	}
	ents, err := s.Entitlements(ctx, owner)
	if err != nil {
		return "", err
	}
	var ids []string
	if raw, ok := ents["hosting.naming_rule"]; ok {
		_ = json.Unmarshal(raw, &ids) // validated by the registry when stored
	}
	return naming.NewRules(s.pool).Problem(ctx, ids, "site", owner, name, s.Now())
}

// inGroup says whether the person counts as a member of the group.
func (s *Service) inGroup(ctx context.Context, user, group string) (bool, error) {
	held, err := s.Groups(ctx, user)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(held, func(g GroupRef) bool { return g.ID == group }), nil
}

// Address is a name's LAN address, or empty while no web zone is set. At home
// it is the port of the site with that name, if there is one.
func (s *Service) Address(ctx context.Context, name string) string {
	if s.Ports != nil {
		site, err := store.New(s.pool).SiteByName(ctx, name)
		if err != nil {
			return ""
		}
		return s.addressOf(ctx, site)
	}
	zone := s.zone()
	if zone == "" || name == "" {
		return ""
	}
	return s.origin(name, zone) + "/"
}

// addressOf is Address for a site. At home one that has ended has none.
func (s *Service) addressOf(ctx context.Context, site store.Site) string {
	if s.Ports == nil {
		return s.Address(ctx, site.Name)
	}
	if site.EndedAt.Valid {
		return ""
	}
	origin, err := s.Ports.Site(ctx, site.ID)
	if err != nil {
		slog.ErrorContext(ctx, "a site has no port", "event", "hosting.port_failed", "site_id", site.ID.String(), "error", err.Error())
		return ""
	}
	return origin + "/"
}

// origin is a site's scheme and host: https on the firm's LAN, and in mock
// mode plain http on the edge's own port (spec §30).
func (s *Service) origin(name, zone string) string {
	scheme := "https"
	if s.Plain {
		scheme = "http"
	}
	host := name + "." + zone
	if s.Port != "" {
		host += ":" + s.Port
	}
	return scheme + "://" + host
}

// At is the site hosted at a host name, or ErrNotFound.
func (s *Service) At(ctx context.Context, host string) (store.Site, error) {
	name, ok := strings.CutSuffix(strings.ToLower(host), "."+s.zone())
	if !ok {
		return store.Site{}, ErrNotFound
	}
	site, err := store.New(s.pool).SiteByName(ctx, name)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrNotFound
	}
	return site, err
}

// under is what the addresses of sites end in: the web zone, or a home's own
// host. It is empty while there is nothing to host sites under.
func (s *Service) under(ctx context.Context) string {
	if s.Ports != nil {
		return s.Ports.Host(ctx)
	}
	return s.zone()
}

func (s *Service) zone() string {
	var zone string
	_ = s.Settings.Decode("hosting.web_zone", &zone) // empty when unreadable: nothing is hosted
	return zone
}
