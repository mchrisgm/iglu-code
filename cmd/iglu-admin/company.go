package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"slices"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/openid"
	"github.com/mchrisgm/iglu-code/internal/roles"
	"github.com/mchrisgm/iglu-code/internal/settings"
)

// companyProvider runs "company-provider microsoft|oidc", the way back when
// nobody can sign in as an admin (extension spec §35.4). It asks for none of
// the conditions Settings asks for, so it is audited and every admin is told.
func companyProvider(ctx context.Context, to string, getenv func(string) string, stdout, stderr io.Writer) int {
	say := func(w io.Writer, format string, a ...any) { _, _ = fmt.Fprintf(w, format+"\n", a...) }
	next := identity.Provider(to)
	if next != identity.Microsoft && next != identity.OIDC {
		say(stderr, "company-provider needs microsoft or oidc")
		return 2
	}
	pool, keys, code := connect(ctx, getenv, stderr, true)
	if code != 0 {
		return code
	}
	defer pool.Close()
	fail := func(err error) int {
		say(stderr, "%v", err)
		return 1
	}

	config := settings.New(pool)
	var company identity.Provider
	var page, linkOnly []identity.Provider
	oidc := openid.Settings{}
	err := config.Load(ctx)
	if err == nil {
		oidc, err = openid.Read(config.Decode)
	}
	if err := errors.Join(err, config.Decode("identity.company_provider", &company), config.Decode("identity.login_providers", &page),
		config.Decode("identity.link_only_providers", &linkOnly)); err != nil {
		return fail(err)
	}
	if company == identity.Home {
		say(stderr, "This Iglu is for one person at home, who has a passcode and no company sign-in. iglu-admin home passcode sets a new one.")
		return 1
	}
	if company == next {
		say(stdout, "%s is the company sign-in already. Nothing changed.", next)
		return 0
	}
	if next == identity.OIDC && (oidc.Issuer == "" || oidc.ClientID == "") {
		say(stderr, "No OpenID Connect provider is set up, so nobody could sign in with it. See docs/admin/sign-in-oidc.md.")
		return 1
	}
	if !slices.Contains(page, next) {
		page = append(page, next)
	}
	linkOnly = append([]identity.Provider{}, slices.DeleteFunc(linkOnly, func(p identity.Provider) bool { return p == next })...)
	var changes []settings.Change
	for key, value := range map[string]any{"identity.company_provider": next, "identity.login_providers": page, "identity.link_only_providers": linkOnly} {
		raw, err := json.Marshal(value)
		if err != nil {
			return fail(err)
		}
		changes = append(changes, settings.Change{Key: key, Value: raw})
	}

	access := roles.New(pool)
	access.AccountRule = func() (pattern string, err error) {
		return pattern, config.Decode("admins.admin_upn_pattern", &pattern)
	}
	done, err := access.SwitchCompany(ctx, true, func(in context.Context) error { return config.Apply(in, "", changes) })
	if err != nil {
		return fail(err)
	}
	host, _ := os.Hostname()
	// Before the audit write, as for the break-glass account.
	if _, err := notify.New(pool).Send(ctx, done.Tell, notify.Notice{
		Kind:  notify.CompanySignInChanged,
		Title: "The company sign-in was changed on the Iglu host",
		Body:  fmt.Sprintf("Someone ran iglu-admin company-provider %s. Every admin was signed out, and roles count only when you sign in with that provider.", next),
		Link:  "/admin/audit?action=identity.company_change",
	}); err != nil {
		slog.Error("admins not alerted", "error", err.Error())
	}
	say(stdout, "%s is now the company sign-in. Admin sessions ended: %d. People who hold the admin role with it: %d.", next, done.SessionsEnded, done.Admins)
	if done.Admins == 0 {
		say(stdout, "Nobody can administer Iglu with it yet. Sign in with the break-glass account (iglu-admin breakglass enable) and give somebody the admin role.")
	}
	if err := audit.New(pool, keys).Write(ctx, audit.Event{Action: "identity.company_change", TargetType: "sign_in_provider", TargetID: string(next), Outcome: audit.Success,
		Details: map[string]any{"from": string(company), "sessions_ended": done.SessionsEnded, "assignments_stopped": len(done.Stops), "people_lost_roles": len(done.Loses), "host": host}}); err != nil {
		say(stderr, "Done, but the audit event was not written: %v", err)
		return 1
	}
	return 0
}
