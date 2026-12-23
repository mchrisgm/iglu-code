package datasources

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/mchrisgm/iglu-code/internal/entitlements"
)

// Rule is one data access rule from a grant policy (spec §8.3).
type Rule struct {
	Source           string     `json:"source"`
	Mode             string     `json:"mode"`
	AuthMode         string     `json:"auth_mode"`
	RequiresApproval string     `json:"requires_approval"`
	MaxGrantDays     int        `json:"max_grant_days"`
	AutoAttach       bool       `json:"auto_attach"`
	Subpaths         []string   `json:"subpaths"`
	Conditions       Conditions `json:"conditions"`
	// From is the policy the rule came from, for the explanation.
	From Origin `json:"-"`
}

// Limit is one data access limit from a restrict policy (spec §8.3).
type Limit struct {
	Source        string     `json:"source"`
	MaxMode       string     `json:"max_mode"`
	ForceApproval string     `json:"force_approval"`
	Conditions    Conditions `json:"conditions"`
	From          Origin     `json:"-"`
}

// Conditions say which igloos may use a rule (spec §8.3).
type Conditions struct {
	Templates           []string `json:"templates,omitempty"`
	NetworkModes        []string `json:"network_modes,omitempty"`
	MaxFileDownload     string   `json:"max_file_download,omitempty"`
	RequireCommandAudit bool     `json:"require_command_audit,omitempty"`
	Hours               string   `json:"hours,omitempty"`
	MaxAttachedIgloos   int      `json:"max_attached_igloos,omitempty"`
	MaxSiteExposure     string   `json:"max_site_exposure,omitempty"`
	RequireTutorials    []string `json:"require_tutorials,omitempty"`
}

// Origin names a policy as it reached the person.
type Origin struct {
	Policy, PolicyID, Group string
	Version                 int
}

// RulesOf reads a person's data.data_access entitlement as separate rules,
// each with where it came from: rules are kept apart, not merged (§8.3).
func RulesOf(f entitlements.Field) ([]Rule, error) {
	var out []Rule
	err := each(f, entitlements.LayerGrant, func(raw json.RawMessage, from Origin) error {
		var rules []Rule
		if err := json.Unmarshal(raw, &rules); err != nil {
			return err
		}
		for _, r := range rules {
			r.From = from
			out = append(out, r)
		}
		return nil
	})
	return out, err
}

// LimitsOf reads a person's data.data_access_restrict entitlement the same way.
func LimitsOf(f entitlements.Field) ([]Limit, error) {
	var out []Limit
	err := each(f, entitlements.LayerRestrict, func(raw json.RawMessage, from Origin) error {
		var limits []Limit
		if err := json.Unmarshal(raw, &limits); err != nil {
			return err
		}
		for _, l := range limits {
			l.From = from
			out = append(out, l)
		}
		return nil
	})
	return out, err
}

// each calls fn with the value of every step that adds to the list: the
// global value, the policies of layer, the override and temporary grants.
// An override replaces what came before it, as the merge does (D-102).
func each(f entitlements.Field, layer entitlements.Layer, fn func(json.RawMessage, Origin) error) error {
	steps := f.Steps
	for i := len(steps) - 1; i >= 0; i-- {
		if steps[i].Layer == entitlements.LayerOverride {
			steps = steps[i:]
			break
		}
	}
	for _, s := range steps {
		from := Origin{Policy: s.Policy, PolicyID: s.PolicyID, Group: s.Group, Version: s.Version}
		switch s.Layer {
		case layer:
		case entitlements.LayerGlobal:
			from.Policy = "The firm's setting"
		case entitlements.LayerOverride:
			from.Policy = "Your override"
		case entitlements.LayerTemporary:
			from.Policy = "A temporary grant"
		default:
			continue
		}
		if err := fn(s.Value, from); err != nil {
			return fmt.Errorf("datasources: rules from %s: %w", from.Policy, err)
		}
	}
	return nil
}

// Guardrails are the firm-wide data settings (spec §8.3).
type Guardrails struct {
	ProdRequiresApproval bool // data.prod_requires_approval
	ProdDenyOpenNetwork  bool // data.prod_deny_open_network
	RWOnProdAllowed      bool // data.rw_on_prod_allowed
}

// GuardrailsFrom reads the guardrails with decode, such as the settings'
// Decode. A setting it cannot read keeps its safe default.
func GuardrailsFrom(decode func(key string, into any) error) Guardrails {
	g := Guardrails{ProdRequiresApproval: true, ProdDenyOpenNetwork: true}
	for key, into := range map[string]*bool{"data.prod_requires_approval": &g.ProdRequiresApproval,
		"data.prod_deny_open_network": &g.ProdDenyOpenNetwork, "data.rw_on_prod_allowed": &g.RWOnProdAllowed} {
		v := *into
		if decode(key, &v) == nil {
			*into = v
		}
	}
	return g
}

// Usable reports whether g still gives access to s: while a rule lets the
// person ask for its mode, or, for a standalone owner grant, while the source
// lets owners grant directly (§8.3).
func Usable(g Grant, s Source, opts []Option) bool {
	if g.Rule == nil {
		return s.OwnerCanGrant
	}
	// The way open to anyone never keeps a grant made under a rule that has gone.
	return slices.ContainsFunc(opts, func(o Option) bool {
		return o.RequiresApproval != "none" && modeRank[o.Mode] >= modeRank[g.Mode] && (o.From != openRequest || *g.Rule == openRequest)
	})
}

// Matches reports whether selector, terms joined by &, names s. A restricted
// source is matched only by a selector with its slug, so a broad rule never
// reaches new sensitive data (spec §8.3).
func Matches(selector string, s Source) bool {
	ok, bySlug := selects(selector, s)
	return ok && (bySlug || s.Classification != "restricted")
}

// selects reports whether every term of selector names s, and whether a slug
// term was among them. Limits use it alone: a ceiling must reach restricted
// sources too.
func selects(selector string, s Source) (matched, bySlug bool) {
	for term := range strings.SplitSeq(selector, "&") {
		key, value, _ := strings.Cut(term, ":")
		var ok bool
		switch key {
		case "slug":
			ok, bySlug = value == s.Slug, true
		case "tag":
			ok = slices.Contains(s.Tags, value)
		case "env":
			ok = value == s.Environment
		case "class":
			ok = value == s.Classification
		case "type":
			ok = value == s.Type
		}
		if !ok {
			return false, bySlug
		}
	}
	return true, bySlug
}

// Option is one way a person may use a source: a rule with every matching
// limit and guardrail applied.
type Option struct {
	Rule
	// Applied says, in words, each limit or guardrail that changed the rule.
	Applied []string
	// All are the conditions an igloo must meet: the rule's, each limit's
	// and the guardrails'.
	All []Conditions
}

// Options returns, per source slug, the ways rules let a person use each
// enabled source, most permissive first. Limits apply to every rule whose
// source they match as ceilings (spec §8.3).
func Options(sources []Source, rules []Rule, limits []Limit, g Guardrails) map[string][]Option {
	out := map[string][]Option{}
	for _, s := range sources {
		if !s.Enabled {
			continue
		}
		for _, r := range rules {
			if !Matches(r.Source, s) {
				continue
			}
			if o, ok := option(s, r, limits, g); ok {
				out[s.Slug] = append(out[s.Slug], o)
			}
		}
		if len(out[s.Slug]) == 0 && s.Discoverable && s.Slug != DemoSource {
			out[s.Slug] = openOptions(s, limits, g)
		}
		slices.SortStableFunc(out[s.Slug], func(a, b Option) int { return wider(b, a) })
	}
	return out
}

var (
	modeRank     = map[string]int{"read": 1, "read_write": 2}
	approvalRank = map[string]int{"none": 0, "owner": 1, "owner_and_manager": 2}
)

// openRequest stands for the rule of a request for a discoverable source that
// no policy gives the person (spec §8.1, §8.4). No policy has this id.
var openRequest = Origin{Policy: "A request to the owners", PolicyID: "discoverable"}

// openOptions are the ways anyone may ask a discoverable source's owners for
// it: always their approval, under every ceiling and guardrail.
func openOptions(s Source, limits []Limit, g Guardrails) []Option {
	var out []Option
	for _, mode := range []string{"read_write", "read"} {
		o, ok := option(s, Rule{Source: "slug:" + s.Slug, Mode: mode, RequiresApproval: "owner", Subpaths: s.Config.SubpathsAllowed, From: openRequest}, limits, g)
		if ok && !slices.ContainsFunc(out, func(x Option) bool { return x.Mode == o.Mode }) {
			out = append(out, o)
		}
	}
	return out
}

// option fills in r's defaults for s and applies the ceilings. A rule whose
// sign-in the source does not allow gives no option.
func option(s Source, r Rule, limits []Limit, g Guardrails) (Option, bool) {
	r.Mode = cmpOr(r.Mode, "read")
	r.RequiresApproval = cmpOr(r.RequiresApproval, "none")
	if r.MaxGrantDays == 0 {
		r.MaxGrantDays = 90
	}
	if r.AuthMode == "" {
		r.AuthMode = s.AuthModes[0]
		if slices.Contains(s.AuthModes, "service") {
			r.AuthMode = "service"
		}
	}
	if !slices.Contains(s.AuthModes, r.AuthMode) {
		return Option{}, false
	}
	if s.Type != "smb" && s.Type != "nfs" {
		r.Subpaths = nil
	}
	o := Option{Rule: r, All: []Conditions{r.Conditions}}
	for _, l := range limits {
		if ok, _ := selects(l.Source, s); !ok {
			continue
		}
		if l.MaxMode != "" && modeRank[l.MaxMode] < modeRank[o.Mode] {
			o.Mode = l.MaxMode
			o.Applied = append(o.Applied, fmt.Sprintf("%s limits the mode to %s", l.From.Policy, l.MaxMode))
		}
		if approvalRank[l.ForceApproval] > approvalRank[o.RequiresApproval] {
			o.RequiresApproval = l.ForceApproval
			o.Applied = append(o.Applied, fmt.Sprintf("%s requires approval by %s", l.From.Policy, approvalWords[l.ForceApproval]))
		}
		if !l.Conditions.empty() {
			o.All = append(o.All, l.Conditions)
			o.Applied = append(o.Applied, l.From.Policy+" adds conditions")
		}
	}
	if s.Environment == "prod" {
		if !g.RWOnProdAllowed && o.Mode == "read_write" {
			o.Mode = "read"
			o.Applied = append(o.Applied, "The firm allows only read access to production data")
		}
		if g.ProdRequiresApproval && o.RequiresApproval == "none" {
			o.RequiresApproval = "owner"
			o.Applied = append(o.Applied, "The firm requires the owner's approval for production data")
		}
		if g.ProdDenyOpenNetwork {
			o.All = append(o.All, Conditions{NetworkModes: []string{"none", "allowlist"}})
			o.Applied = append(o.Applied, "The firm keeps production data out of igloos with open internet")
		}
	}
	return o, true
}

var approvalWords = map[string]string{"owner": "the owner", "owner_and_manager": "the owner and the manager"}

func cmpOr(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

// wider compares two options: a wider mode, then less approval, then a
// longer grant is more permissive.
func wider(a, b Option) int {
	if d := modeRank[a.Mode] - modeRank[b.Mode]; d != 0 {
		return d
	}
	if d := approvalRank[b.RequiresApproval] - approvalRank[a.RequiresApproval]; d != 0 {
		return d
	}
	return a.MaxGrantDays - b.MaxGrantDays
}

func (c Conditions) empty() bool {
	return len(c.Templates) == 0 && len(c.NetworkModes) == 0 && c.MaxFileDownload == "" && !c.RequireCommandAudit &&
		c.Hours == "" && c.MaxAttachedIgloos == 0 && c.MaxSiteExposure == "" && len(c.RequireTutorials) == 0
}

// Igloo is what conditions are checked against.
type Igloo struct {
	Template     string
	NetworkMode  string // none, allowlist or open
	FileDownload string // off, approval or on
	CommandAudit bool
	SiteExposure string // private, iglu_users or firm; empty for no site
	// Attached counts the person's other igloos that have the source.
	Attached int
	// Tutorials are the tutorials the person has passed.
	Tutorials []string
	// Now is the time in IGLU_DISPLAY_TZ.
	Now time.Time
	// AnyHours passes every hours window: a drive outside its window is
	// still bound at a start, closed (spec §8.4).
	AnyHours bool
	// Kind is what the igloo is: a container unless it is KindLinuxVM or
	// KindWindowsVM. Sudo is whether its user is an administrator.
	Kind string
	Sudo bool
}

// The kinds of virtual machine, as the templates name them (spec §12.18).
const (
	KindLinuxVM   = "vm_linux"
	KindWindowsVM = "vm_windows"
)

var (
	downloadRank = map[string]int{"off": 0, "approval": 1, "on": 2}
	exposureRank = map[string]int{"": 0, "private": 1, "iglu_users": 2, "firm": 3}
)

// Unmet lists, in words, each condition ig does not meet; empty means the
// option may be used.
func (o Option) Unmet(ig Igloo) []string {
	var out []string
	add := func(s string) {
		if !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	for _, c := range o.All {
		if len(c.Templates) > 0 && !slices.Contains(c.Templates, ig.Template) {
			add("Only in igloos from " + strings.Join(c.Templates, ", "))
		}
		if len(c.NetworkModes) > 0 && !slices.Contains(c.NetworkModes, ig.NetworkMode) {
			add("Not available with " + networkWords[ig.NetworkMode] + " network access")
		}
		if c.MaxFileDownload != "" && downloadRank[ig.FileDownload] > downloadRank[c.MaxFileDownload] {
			add("Only when file download is at most " + c.MaxFileDownload)
		}
		if c.RequireCommandAudit && !ig.CommandAudit {
			add("Only with command audit on")
		}
		if c.Hours != "" && !ig.AnyHours && !InHours(c.Hours, ig.Now) {
			add("Only during " + c.Hours)
		}
		if c.MaxAttachedIgloos > 0 && ig.Attached >= c.MaxAttachedIgloos {
			add(fmt.Sprintf("Already attached to %d of your igloos, the most allowed", ig.Attached))
		}
		if c.MaxSiteExposure != "" && exposureRank[ig.SiteExposure] > exposureRank[c.MaxSiteExposure] {
			add("Not available while a site is shared wider than " + c.MaxSiteExposure)
		}
		for _, t := range c.RequireTutorials {
			if !slices.Contains(ig.Tutorials, t) {
				add("Only after the tutorial " + t)
			}
		}
	}
	return out
}

var networkWords = map[string]string{"none": "no", "allowlist": "allowlist", "open": "open internet"}

var days = []string{"Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"}

// InHours reports whether t falls in a window such as "Mon-Fri 07:00-20:00"
// (spec §8.3); the registry checks the form. A window whose end is before
// its start runs past midnight.
func InHours(window string, t time.Time) bool {
	dayPart, clockPart, ok := strings.Cut(window, " ")
	if !ok {
		return false
	}
	first, last, _ := strings.Cut(dayPart, "-")
	from, to := slices.Index(days, first), slices.Index(days, cmpOr(last, first))
	start, end, _ := strings.Cut(clockPart, "-")
	s, e := minutes(start), minutes(end)
	if from < 0 || to < 0 || s < 0 || e < 0 {
		return false
	}
	now := t.Hour()*60 + t.Minute()
	day := int(t.Weekday())
	if e <= s && now < e { // after midnight: the window opened yesterday
		day, now = (day+6)%7, now+24*60
		e += 24 * 60
	} else if e <= s {
		e += 24 * 60
	}
	inDays := from <= to && day >= from && day <= to || from > to && (day >= from || day <= to)
	return inDays && now >= s && now < e
}

func minutes(clock string) int {
	var h, m int
	if _, err := fmt.Sscanf(clock, "%d:%d", &h, &m); err != nil || h > 24 || m > 59 {
		return -1
	}
	return h*60 + m
}
