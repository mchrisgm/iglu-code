package datasources

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/mchrisgm/iglu-code/internal/entitlements"
)

// Fields gives a person's merged policy fields.
type Fields interface {
	For(ctx context.Context, userID string) (map[string]entitlements.Field, error)
}

// Checker works out, now, what a person's rules and grants let them attach,
// for the API and for the reconcile loop alike.
type Checker struct {
	Catalog *Catalog
	Access  *Access
	Fields  Fields
	Decode  func(key string, into any) error
	Now     func() time.Time // time.Now when nil
	// Passed lists the tutorials whose pass still counts for a person, for
	// require_tutorials (spec §29.3); none pass when it is nil.
	Passed func(ctx context.Context, userID string) ([]string, error)
	// NoMicrosoft says that Microsoft sign-in is not set up here, so no
	// source can be used with an Entra token (extension spec §38.2).
	NoMicrosoft bool
}

// View is what a person's rules give them over the catalogue (§8.3).
type View struct {
	Sources []Source
	Options map[string][]Option
	Grants  map[string][]Grant // in force and still usable, by slug, oldest first
	// Barred are the sources an information barrier keeps the person from,
	// whatever Options say.
	Barred map[string]bool
	// NeedsMicrosoft are the sources the person's rules or grants open only
	// with an Entra token, which nobody can get here.
	NeedsMicrosoft map[string]bool
}

// NeedsMicrosoft is what a person reads about such a source.
const NeedsMicrosoft = "Needs a Microsoft account, and Microsoft sign-in is not set up in Iglu"

// Check is a View with one igloo's settings as conditions.
type Check struct {
	View
	Igloo   Igloo
	Owner   string
	IglooID string // empty for an igloo still being made
}

// ViewOf is the options these rule fields give someone with no grants: what
// an invited person will be offered (spec §4.2). Barriers are not applied,
// there being no person yet to stand on a side.
func (c *Checker) ViewOf(ctx context.Context, fields map[string]entitlements.Field) (View, error) {
	var v View
	rules, err := RulesOf(fields["data.data_access"])
	if err != nil {
		return v, err
	}
	limits, err := LimitsOf(fields["data.data_access_restrict"])
	if err != nil {
		return v, err
	}
	if v.Sources, err = c.Catalog.List(ctx); err != nil {
		return v, err
	}
	v.Options = Options(v.Sources, rules, limits, GuardrailsFrom(c.Decode))
	if c.NoMicrosoft {
		all := v.Options
		for i, s := range v.Sources {
			v.Sources[i].AuthModes = slices.DeleteFunc(slices.Clone(s.AuthModes), isEntra)
		}
		v.Options, v.NeedsMicrosoft = Options(v.Sources, rules, limits, GuardrailsFrom(c.Decode)), map[string]bool{}
		for slug, had := range all {
			if len(had) > 0 && len(v.Options[slug]) == 0 {
				v.NeedsMicrosoft[slug] = true
			}
		}
	}
	return v, nil
}

func isEntra(authMode string) bool { return authMode == "entra_token" }

// View works out userID's data options and grants now.
func (c *Checker) View(ctx context.Context, userID string) (View, error) {
	fields, err := c.Fields.For(ctx, userID)
	if err != nil {
		return View{}, err
	}
	v, err := c.ViewOf(ctx, fields)
	if err != nil {
		return v, err
	}
	if v.Barred, err = c.Access.Barred(ctx, userID, v.Sources...); err != nil {
		return v, err
	}
	grants, err := c.Access.Grants(ctx, userID)
	if err != nil {
		return v, err
	}
	v.Grants = map[string][]Grant{}
	// A grant a request for a discoverable source gave stands on its own: it
	// stays when a policy later covers the source or it stops being listed.
	limits, err := LimitsOf(fields["data.data_access_restrict"])
	if err != nil {
		return v, err
	}
	for _, src := range v.Sources {
		if slices.ContainsFunc(grants, func(g Grant) bool { return g.Source == src.Slug && g.Rule != nil && *g.Rule == openRequest }) &&
			!slices.ContainsFunc(v.Options[src.Slug], func(o Option) bool { return o.From == openRequest }) {
			v.Options[src.Slug] = append(v.Options[src.Slug], openOptions(src, limits, GuardrailsFrom(c.Decode))...)
		}
	}
	for _, src := range v.Sources {
		for _, g := range grants {
			switch {
			case g.Source != src.Slug || !src.Enabled || v.Barred[src.Slug]:
			case c.NoMicrosoft && isEntra(g.AuthMode):
				v.NeedsMicrosoft[src.Slug] = true
			case Usable(g, src, v.Options[src.Slug]):
				v.Grants[src.Slug] = append(v.Grants[src.Slug], g)
			}
		}
		if len(v.Options[src.Slug])+len(v.Grants[src.Slug]) > 0 { // there is another way
			delete(v.NeedsMicrosoft, src.Slug)
		}
	}
	return v, nil
}

// zone is IGLU_DISPLAY_TZ, which hours windows are read in; UTC when it is
// unset or unknown.
func (c *Checker) zone() *time.Location {
	var name string
	if c.Decode("system.display_tz", &name) != nil {
		return time.UTC
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		return time.UTC
	}
	return loc
}

// For is owner's View with the igloo's template and settings as conditions.
func (c *Checker) For(ctx context.Context, owner, iglooID, template string, settings map[string]json.RawMessage) (Check, error) {
	v, err := c.View(ctx, owner)
	if err != nil {
		return Check{}, err
	}
	now := time.Now
	if c.Now != nil {
		now = c.Now
	}
	ig := Igloo{Template: template, Now: now().In(c.zone())}
	if c.Access != nil {
		if ig.Kind, err = c.Access.kind(ctx, template); err != nil {
			return Check{}, err
		}
	}
	_ = json.Unmarshal(settings["network.network_mode"], &ig.NetworkMode)
	_ = json.Unmarshal(settings["features.file_download"], &ig.FileDownload)
	var cmdAudit, recording string
	_ = json.Unmarshal(settings["audit.command_audit"], &cmdAudit)
	_ = json.Unmarshal(settings["audit.session_recording"], &recording)
	ig.CommandAudit = cmdAudit == "commands" || recording == "on" && ig.Kind == entitlements.KindWindowsVM // its equivalent there (§12.18)
	_ = json.Unmarshal(settings["features.sudo"], &ig.Sudo)
	if c.Passed != nil {
		if ig.Tutorials, err = c.Passed(ctx, owner); err != nil {
			return Check{}, err
		}
	}
	practice := false
	if iglooID != "" && c.Access != nil {
		if ig.SiteExposure, err = c.Access.siteExposure(ctx, iglooID); err != nil {
			return Check{}, err
		}
		if practice, err = c.Access.Practice(ctx, iglooID); err != nil {
			return Check{}, err
		}
		if entitlements.IsVM(ig.Kind) {
			if ig.HadAdmin, err = c.Access.hadAdmin(ctx, iglooID); err != nil {
				return Check{}, err
			}
		}
	}
	practiceView(&v, practice, GuardrailsFrom(c.Decode))
	return Check{View: v, Igloo: ig, Owner: owner, IglooID: iglooID}, nil
}

// SiteCap is the widest the igloo's sites may be shared under the
// max_site_exposure of the sources attached to it, and the source that says
// so (spec §8.3); "" is no cap.
func (c *Checker) SiteCap(ctx context.Context, owner, iglooID, template string, settings map[string]json.RawMessage) (string, string, error) {
	attached, err := c.Access.Attachments(ctx, iglooID)
	if err != nil || len(attached) == 0 {
		return "", "", err
	}
	ch, err := c.For(ctx, owner, iglooID, template, settings)
	if err != nil {
		return "", "", err
	}
	limit, by := "firm", ""
	for _, at := range attached {
		narrowest := "firm"
		for _, o := range ch.Options[at.Source] {
			for _, x := range o.All {
				if x.MaxSiteExposure != "" && exposureRank[x.MaxSiteExposure] < exposureRank[narrowest] {
					narrowest = x.MaxSiteExposure
				}
			}
		}
		if narrowest == "firm" {
			continue
		}
		// The widest exposure at which the source may still be used. When it
		// may not be for another reason (its hours, say), the igloo may still
		// hold its data, so the narrowest cap of any rule stands.
		widest := narrowest
		for _, level := range []string{"firm", "iglu_users", "private"} {
			ch.Igloo.SiteExposure = level
			_, _, no, err := c.Choose(ctx, ch, at.Source, at.Mode)
			if err != nil {
				return "", "", err
			}
			if no == nil {
				widest = level
				break
			}
		}
		if exposureRank[widest] < exposureRank[limit] {
			limit, by = widest, at.Source
		}
	}
	if by == "" {
		return "", "", nil
	}
	return limit, by, nil
}

// DemoSource is the demo market-data database (spec §29.3).
const DemoSource = "demo-market-data"

// practiceView keeps the demo source to practice igloos, and a practice
// igloo to the demo source: every person may read it there, and nothing
// else (spec §29.3).
func practiceView(v *View, practice bool, g Guardrails) {
	if !practice {
		delete(v.Options, DemoSource)
		delete(v.Grants, DemoSource)
		return
	}
	opts := map[string][]Option{}
	for _, s := range v.Sources {
		if s.Slug != DemoSource || !s.Enabled {
			continue
		}
		if o, ok := option(s, Rule{Source: DemoSource, Mode: "read", From: Origin{Policy: "Practice igloos"}}, nil, g); ok {
			opts[DemoSource] = []Option{o}
		}
	}
	v.Options, v.Grants = opts, map[string][]Grant{}
}

// Choose checks one source for the igloo, counting the owner's other igloos
// that have it for max_attached_igloos.
func (c *Checker) Choose(ctx context.Context, ch Check, slug, mode string) (Source, Use, *Refusal, error) {
	i := slices.IndexFunc(ch.Sources, func(x Source) bool { return x.Slug == slug && x.Enabled })
	if i < 0 {
		return Source{}, Use{}, &Refusal{Code: "not_found"}, nil
	}
	src := ch.Sources[i]
	if ch.Barred[slug] {
		return src, Use{}, &Refusal{Code: "barred"}, nil
	}
	if ch.NeedsMicrosoft[slug] {
		return src, Use{}, &Refusal{Code: "blocked", Unmet: []string{NeedsMicrosoft}}, nil
	}
	ig := ch.Igloo
	igloo := ch.IglooID
	if igloo == "" {
		igloo = "00000000-0000-0000-0000-000000000000"
	}
	var err error
	if ig.Attached, err = c.Access.AttachedElsewhere(ctx, src, ch.Owner, igloo); err != nil {
		return src, Use{}, nil, err
	}
	use, no := Choose(src, mode, ch.Options[slug], ch.Grants[slug], GuardrailsFrom(c.Decode), ig)
	return src, use, no, nil
}

// Why a virtual machine cannot have a source. iglu-hostd mounts drives on the
// node and binds them into containers; a virtual machine's agent connects them
// itself. An NFS server believes the machine about who is asking, so its export
// would be open to whatever runs there. An administrator can read any password
// that is kept in the machine, and can leave a program behind that goes on doing
// so. A shared account's never goes to one in Windows (spec §12.18), nor to root
// in Linux for a drive, whose password no igloo is otherwise given. Windows signs
// the whole session in to a file server, which is then open as far as the
// account's rights go.
const (
	NoMachineNFS    = "NFS drives cannot be used in a virtual machine, only in a container"
	NoMachineAdmin  = "Not in a Linux virtual machine with administrator rights, as it signs in with a shared account"
	NoMachineAfter  = "Not in a Linux virtual machine that had administrator rights before, as it signs in with a shared account: make a new igloo for it"
	NoWindowsAdmin  = "Not in a Windows igloo with administrator rights, as it signs in with a shared account"
	NoWindowsAfter  = "Not in a Windows igloo that had administrator rights before, as it signs in with a shared account: make a new igloo for it"
	NoWindowsFolder = "Not in Windows, as only some of its folders are allowed and its shared account opens the others there too"
)

func notInMachine(ig Igloo, src Source, authMode string, subpaths []string) []string {
	shared := ig.Kind == entitlements.KindWindowsVM && authMode == "service"
	mounted := ig.Kind == entitlements.KindLinuxVM && authMode == "service" && src.Type == "smb"
	switch {
	case entitlements.IsVM(ig.Kind) && src.Type == "nfs":
		return []string{NoMachineNFS}
	case mounted && ig.Sudo:
		return []string{NoMachineAdmin}
	case mounted && ig.HadAdmin:
		return []string{NoMachineAfter}
	case shared && ig.Sudo:
		return []string{NoWindowsAdmin}
	case shared && ig.HadAdmin:
		return []string{NoWindowsAfter}
	case shared && src.Type == "smb" && len(subpaths)+len(src.Config.SubpathsAllowed) > 0:
		return []string{NoWindowsFolder}
	}
	return nil
}

// StatusOf is an attachment's status as Choose last answered: attached, or
// blocked, outside its hours, or expired, with the reason shown.
func StatusOf(no *Refusal) (status, reason string) {
	switch {
	case no == nil:
		return "attached", ""
	case no.Code == "blocked" && !slices.ContainsFunc(no.Unmet, func(r string) bool { return !strings.HasPrefix(r, "Only during ") }):
		return "outside_hours", strings.Join(no.Unmet, ". ") + "."
	case no.Code == "blocked":
		return "blocked", strings.Join(no.Unmet, ". ") + "."
	case no.Code == "barred":
		return "expired", BarredReason
	case no.Code == "not_found":
		return "expired", "This source is disabled or no longer in the catalogue."
	}
	return "expired", "Your access to this source has ended. Ask for it again."
}
