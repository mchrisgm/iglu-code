package hosting

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/entitlements"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// levels are the exposures from least to most open (spec §24.3).
var levels = []string{"private", "iglu_users", "firm"}

// narrower is the less open of two exposures.
func narrower(a, b string) string {
	if slices.Index(levels, a) <= slices.Index(levels, b) {
		return a
	}
	return b
}

// exposureNames are the levels in words, for summaries and reasons.
var exposureNames = map[string]string{"private": "only you", "iglu_users": "Iglu users", "firm": "the whole firm"}

// Limits are what the owner's entitlements and the igloo's settings allow
// its sites (spec §24.3, §24.5). A site never goes beyond them.
type Limits struct {
	Enabled          bool           `json:"enabled"`
	Types            []string       `json:"types"`
	ManagedProcesses bool           `json:"managed_processes"`
	MaxExposure      string         `json:"max_exposure"`
	ExposureWhy      string         `json:"exposure_why,omitempty"`
	Audience         string         `json:"audience"`
	AudienceGroups   []string       `json:"audience_groups"`
	Ports            []string       `json:"ports"`
	MaxSites         int            `json:"max_sites"`
	Sites            int            `json:"sites"`
	MaxDays          map[string]int `json:"max_days"`
	KeepAwake        string         `json:"keep_awake"`
	WakeOnRequest    bool           `json:"wake_on_request"`
	DefaultExposure  string         `json:"default_exposure"`
	CSPSources       []string       `json:"csp_sources"`
	Zone             string         `json:"zone"`
	// ForwardWhy says why the iglu command may not open tunnels to the
	// igloo (spec §24.7); empty when it may.
	ForwardWhy string `json:"forward_why,omitempty"`
	// InProject says the igloo is in a project, so it has collaborators.
	InProject bool `json:"in_project"`
	// stopped says an emergency stop that is not yet lifted covers the igloo.
	stopped bool
	// Locked are the tutorials still to pass before sharing with the firm.
	Locked []string `json:"locked_tutorials,omitempty"`
}

// limits reads what owner may do with ig's sites now.
func (s *Service) limits(ctx context.Context, q *store.Queries, ig store.Igloo) (Limits, error) {
	ents, err := s.Entitlements(ctx, ig.OwnerID.String())
	if err != nil {
		return Limits{}, err
	}
	l := Limits{MaxDays: map[string]int{}, Zone: s.zone(), InProject: ig.ProjectID.Valid}
	read := func(key string, into any) {
		if raw, ok := ents[key]; ok {
			_ = json.Unmarshal(raw, into) // validated by the registry when stored
		}
	}
	read("hosting.enabled", &l.Enabled)
	l.Enabled = l.Enabled && ig.WorkspaceKind != entitlements.KindWindowsVM
	read("hosting.site_types", &l.Types)
	read("hosting.managed_processes", &l.ManagedProcesses)
	read("hosting.max_exposure", &l.MaxExposure)
	read("hosting.audience", &l.Audience)
	read("hosting.audience_groups", &l.AudienceGroups)
	read("hosting.ports", &l.Ports)
	read("hosting.max_sites", &l.MaxSites)
	read("hosting.max_days", &l.MaxDays)
	read("hosting.keep_awake", &l.KeepAwake)
	read("hosting.wake_on_request", &l.WakeOnRequest)
	if !slices.Contains(levels, l.MaxExposure) {
		l.MaxExposure = "private"
	}
	var forward bool
	read("hosting.local_forward", &forward)
	// The igloo's own settings narrow its owner's (spec §24.3).
	var mine struct {
		// A tunnel carries any data, so it needs what a download does. The
		// entitlement is held to the person's own download level already.
		Download string  `json:"features.file_download"`
		Exposure *string `json:"hosting.max_exposure"`
		Audience *string `json:"hosting.audience"`
		Awake    *string `json:"hosting.keep_awake"`
		Wake     *bool   `json:"hosting.wake_on_request"`
	}
	_ = json.Unmarshal(ig.SettingsJson, &mine) // an igloo without them keeps the defaults below
	if ig.WorkspaceKind == entitlements.KindWindowsVM {
		l.ForwardWhy = "Tunnels to your own computer are for Linux igloos only."
	} else if !forward {
		l.ForwardWhy = "Your policies do not allow tunnels to your own computer."
	} else if mine.Download != "on" {
		l.ForwardWhy = "Downloads from this igloo are off or need approval, and a tunnel would get round that."
	}
	igloo := "private"
	if mine.Exposure != nil && slices.Contains(levels, *mine.Exposure) {
		igloo = *mine.Exposure
	}
	if narrower(igloo, l.MaxExposure) == igloo && igloo != l.MaxExposure {
		l.MaxExposure, l.ExposureWhy = igloo, "Capped at "+exposureNames[igloo]+" by this igloo's hosting settings."
	} else if l.MaxExposure != "firm" {
		l.ExposureWhy = "Capped at " + exposureNames[l.MaxExposure] + " by your policies."
	}
	// The data attached to the igloo narrows it too (spec §8.3).
	if s.DataCap != nil {
		capped, source, err := s.DataCap(ctx, ig)
		if err != nil {
			return Limits{}, err
		}
		if capped != "" && narrower(capped, l.MaxExposure) != l.MaxExposure {
			l.MaxExposure, l.ExposureWhy = capped, "Capped at "+exposureNames[capped]+" because "+source+" is attached."
		}
	}
	// Firm-wide sharing may wait for training (spec §29.3).
	var required []string
	read("hosting.require_tutorials", &required)
	if len(required) > 0 {
		var passed []string
		if s.Passed != nil {
			if passed, err = s.Passed(ctx, ig.OwnerID.String()); err != nil {
				return Limits{}, err
			}
		}
		for _, id := range required {
			if !slices.Contains(passed, id) {
				l.Locked = append(l.Locked, id)
			}
		}
		if len(l.Locked) > 0 && l.MaxExposure == "firm" {
			l.MaxExposure, l.ExposureWhy = "iglu_users", "Capped at Iglu users until the required tutorials are passed."
		}
	}
	l.Audience = narrowerAudience(l.Audience, deref(mine.Audience, "same_group"))
	l.KeepAwake = narrowerAwake(l.KeepAwake, deref(mine.Awake, "off"))
	if l.KeepAwake == "always_on" {
		paid := false
		if s.Budgeted != nil {
			if paid, err = s.Budgeted(ctx, ig.BillingGroupID); err != nil {
				return Limits{}, err
			}
		}
		if !paid {
			l.KeepAwake = "while_shared"
		}
	}
	l.WakeOnRequest = l.WakeOnRequest && deref(mine.Wake, false)
	if err := s.Settings.Decode("hosting.default_exposure", &l.DefaultExposure); err != nil {
		return Limits{}, err
	}
	l.DefaultExposure = narrower(l.DefaultExposure, l.MaxExposure)
	if err := s.Settings.Decode("hosting.static_csp_sources", &l.CSPSources); err != nil {
		return Limits{}, err
	}
	if l.stopped, err = q.IglooUnderStop(ctx, ig.ID); err != nil {
		return Limits{}, err
	}
	n, err := q.CountSitesOf(ctx, ig.OwnerID)
	l.Sites = int(n)
	return l, err
}

func deref[T any](p *T, def T) T {
	if p == nil {
		return def
	}
	return *p
}

var audiences = []string{"same_group", "groups", "any_user"}

func narrowerAudience(a, b string) string {
	if slices.Index(audiences, a) < slices.Index(audiences, b) {
		return a
	}
	return b
}

var awake = []string{"off", "while_shared", "always_on"}

func narrowerAwake(a, b string) string {
	if slices.Index(awake, a) < slices.Index(awake, b) {
		return a
	}
	return b
}

// Hostable says whether any site may ever use port p.
func Hostable(p int) bool { return agentapi.Hostable(p) }

// PortAllowed says whether a live site or a tunnel may use port p
// (hosting.ports).
func (l Limits) PortAllowed(p int) bool {
	if !Hostable(p) {
		return false
	}
	for _, r := range l.Ports {
		lo, hi, two := strings.Cut(r, "-")
		a, err1 := strconv.Atoi(lo)
		b := a
		var err2 error
		if two {
			b, err2 = strconv.Atoi(hi)
		}
		if err1 == nil && err2 == nil && p >= a && p <= b {
			return true
		}
	}
	return false
}

// latestEnd is the latest expiry an exposure allows from now, or zero for none.
func (l Limits) latestEnd(exposure string, now time.Time) time.Time {
	if days := l.MaxDays[exposure]; days > 0 {
		return now.AddDate(0, 0, days)
	}
	return time.Time{}
}

// Summary is who can open a site, in plain words (spec §24.6).
func Summary(exposure string, groups []string, users int, until time.Time) string {
	var who string
	switch exposure {
	case "private":
		who = "only you"
	case "firm":
		who = "anyone at the firm who signs in"
	default:
		var parts []string
		if len(groups) > 0 {
			parts = append(parts, "members of "+strings.Join(groups, ", "))
		}
		if users > 0 {
			parts = append(parts, fmt.Sprintf("%d named %s", users, plural(users, "person", "people")))
		}
		if len(parts) == 0 {
			who = "only you, until you add people or groups"
		} else {
			who = strings.Join(parts, " and ")
		}
	}
	out := "Who can open this: " + who + ", on the firm network."
	if !until.IsZero() {
		out += " Until " + until.Format("2 Jan") + "."
	}
	return out + " Same rules as this igloo."
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
