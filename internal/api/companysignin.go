package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"

	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/openid"
	"github.com/mchrisgm/iglu-code/internal/roles"
	"github.com/mchrisgm/iglu-code/internal/settings"
)

const (
	companyKey = "identity.company_provider"
	sourceKey  = "identity.oidc_groups_source"
)

func (r refused) VisitGetCompanySignInResponse(w http.ResponseWriter) error { return r.write(w) }

// GetCompanySignIn shows what the guarded switch of the company sign-in would
// do, and what is still missing for it (extension spec §35.4).
func (s *Server) GetCompanySignIn(ctx context.Context, _ GetCompanySignInRequestObject) (GetCompanySignInResponseObject, error) {
	me, _ := currentSession(ctx)
	company, err := s.identity.Company(ctx)
	if err != nil {
		return nil, err
	}
	other := identity.OIDC
	if company == identity.OIDC {
		other = identity.Microsoft
	}
	value, err := json.Marshal(other)
	if err != nil {
		return nil, err
	}
	does, conditions, err := s.tryCompany(ctx, me, other, []settings.Change{{Key: companyKey, Value: value}})
	if err != nil {
		return nil, err
	}
	const shown = 200 // the limit in api/openapi.yaml
	out := CompanySignIn{
		Company: OfferedProvider{Id: ProviderID(company), Name: s.providerName(company)}, Other: OfferedProvider{Id: ProviderID(other), Name: s.providerName(other)},
		Ready:       !slices.ContainsFunc(conditions, func(c CompanyCondition) bool { return !c.Met }),
		Conditions:  conditions,
		Assignments: make([]RoleAssignment, len(does.Stops)), Links: make([]CompanyLink, len(does.Links)), People: make([]RoleLoss, len(does.Loses)),
		WithoutAccount: append([]string{}, does.Without[:min(len(does.Without), shown)]...), WithoutAccountTotal: len(does.Without),
		Admins: does.Admins, AdminsNeeded: does.Needed,
	}
	out.ManagerRules = []string{}
	if s.scim != nil {
		if out.ManagerRules, err = s.scim.WithoutManagers(ctx); err != nil {
			return nil, err
		}
	}
	for i, a := range does.Stops {
		if out.Assignments[i], err = assignment(a); err != nil {
			return nil, err
		}
	}
	for i, l := range does.Links {
		out.Links[i] = CompanyLink{Group: l.Group, Link: GroupLink{Provider: ProviderID(l.Provider), Ref: l.Ref, Name: l.Name}}
	}
	for i, p := range does.Loses {
		out.People[i] = RoleLoss{Name: p.Name, Login: p.Login, Roles: p.Roles}
	}
	return GetCompanySignIn200JSONResponse(out), nil
}

// tryCompany works out what changes, which make to the company sign-in, would
// do, and which conditions of extension spec §35.4 hold for the person making
// them. It keeps nothing.
func (s *Server) tryCompany(ctx context.Context, me identity.Session, to identity.Provider, changes []settings.Change) (roles.CompanySwitch, []CompanyCondition, error) {
	var mine roles.Permissions
	does, err := s.roles.TryCompanySwitch(ctx, func(in context.Context) (err error) {
		if err = s.settings.Apply(in, me.UserID, changes); err == nil {
			mine, err = s.roles.Effective(in, me.UserID, true)
		}
		return err
	})
	if err != nil {
		return does, nil, err
	}
	var conditions []CompanyCondition
	check := func(id CompanyConditionId, met bool, yes, no string) {
		text := no
		if met {
			text = yes
		}
		conditions = append(conditions, CompanyCondition{Id: id, Met: met, Text: text})
	}

	name := s.providerName(to)
	after := s.decodeAfter(valuesAfter(changes))
	var page []identity.Provider
	if err := after("identity.login_providers", &page); err != nil {
		return does, nil, err
	}
	_, configured := s.configured(to)
	check(CompanyConditionIdOnSignInPage, configured && slices.Contains(page, to), "People can sign in with "+name+".",
		"People cannot sign in with "+name+" yet. Set it up and add it to the sign-in providers.")

	accounts, err := s.identity.Identities(ctx, me.UserID)
	if err != nil {
		return does, nil, err
	}
	var account identity.Identity
	for _, a := range accounts {
		if a.Provider == to && a.Active {
			account = a
		}
	}
	check(CompanyConditionIdOwnAccount, account.Subject != "", "Your own account there, "+account.Login+", is linked.",
		"You have no account there. Link it on your Profile, so that you can sign in as an admin afterwards.")
	if to == identity.OIDC {
		found, err := s.lastTest(ctx, after)
		if err != nil {
			return does, nil, err
		}
		if _, sub := identity.SplitOIDCSubject(account.Subject); found != nil && (sub == "" || sub != deref(found.Subject)) {
			found = nil
		}
		check(CompanyConditionIdTested, found != nil, "Test sign-in passed with your own account.",
			"Run Test sign-in with your own account there. A test with settings that have changed since does not count.")
		check(CompanyConditionIdSaysWhen, found != nil && found.SignedInAgain, "It says when people signed in.",
			"The test has to show that it says when people signed in (auth_time). Without that, nobody could confirm an admin change.")
		notices, how := found != nil && found.Refreshed, "Its refresh token works, so Iglu notices when someone leaves."
		if !notices && s.scim != nil { // extension spec §34.3
			if notices, err = s.scim.Watches(ctx); err == nil && notices {
				notices, err = s.scim.Has(ctx, me.UserID)
			}
			if err != nil {
				return does, nil, err
			}
			how = "It tells Iglu by SCIM when someone leaves, and has you as active."
		}
		check(CompanyConditionIdRefreshes, notices, how, "The test has to show a refresh token that works, or the provider has to send its people by SCIM, you among them. Without either, Iglu would not notice when someone leaves the firm.")
	}
	check(CompanyConditionIdAdmins, does.Admins >= does.Needed, fmt.Sprintf("%d %s hold the admin role, and at least %d must.", does.Admins, plural(does.Admins, "person would", "people would"), does.Needed),
		fmt.Sprintf("Only %d %s hold the admin role, and at least %d must (MIN_ADMINS). Give it to a group of %s, or have more admins link their account there.", does.Admins, plural(does.Admins, "person would", "people would"), does.Needed, name))
	check(CompanyConditionIdOwnRights, mine.Authorize("settings.manage", roles.Resource{}).Allowed, "You would still be able to change the settings.",
		"You would no longer be able to change the settings. Have a role given to your own account or to a group of "+name+" first.")
	return does, conditions, nil
}

// lastTest returns what the last test sign-in found, when it passed with the
// settings that decode reads; nil otherwise.
func (s *Server) lastTest(ctx context.Context, decode func(string, any) error) (*SignInFindings, error) {
	now, err := openid.Read(decode)
	if err != nil {
		return nil, err
	}
	last, ran, err := s.identity.LastSignInTest(ctx)
	if err != nil || !ran || !last.Passed || last.SettingsHash != now.Hash() {
		return nil, err
	}
	var found SignInFindings
	if err := json.Unmarshal(last.Report, &found); err != nil {
		return nil, fmt.Errorf("sign-in test: %w", err)
	}
	return &found, nil
}

// companyRefused explains why changes may not move the company sign-in, or
// the provider behind it.
func (s *Server) companyRefused(ctx context.Context, me identity.Session, changes []settings.Change) (string, error) {
	changed := valuesAfter(changes)
	company, err := s.identity.Company(ctx)
	if err != nil {
		return "", err
	}
	if raw, ok := changed["identity.oidc_issuer"]; ok && company == identity.OIDC && me.AuthProvider != identity.BreakGlass {
		var now, next string
		if err := errors.Join(s.settings.Decode("identity.oidc_issuer", &now), json.Unmarshal(raw, &next)); err != nil {
			return "", err
		}
		if now != next {
			return "Another issuer would end every admin's account, yours included, because OpenID Connect is the company sign-in. " +
				"Make Microsoft the company sign-in first, or change it signed in with the break-glass account.", nil
		}
	}
	raw, ok := changed[companyKey]
	if !ok {
		return "", nil
	}
	var to identity.Provider
	if err := json.Unmarshal(raw, &to); err != nil || to == company {
		return "", err
	}
	if _, ok := changed["admins.admin_upn_pattern"]; ok {
		return "Change the admin account rule and the company sign-in one after the other, so that each can be checked.", nil
	}
	if _, ok := changed[sourceKey]; ok {
		return "Change where groups come from and the company sign-in one after the other, so that each can be checked.", nil
	}
	_, conditions, err := s.tryCompany(ctx, me, to, changes)
	if _, invalid := errors.AsType[*settings.Invalid](err); invalid {
		return "", nil // applying them says what is wrong
	}
	if err != nil {
		return "", err
	}
	for _, c := range conditions {
		if !c.Met {
			return c.Text, nil
		}
	}
	return "", nil
}

// groupsRefused explains why changes may not move where the groups of the
// OpenID Connect provider come from (extension spec §36.5). The groups another
// source gives have other IDs, so the roles given to groups may stop. What the
// next tokens will say is not known, so by claim nobody is in a group yet.
func (s *Server) groupsRefused(ctx context.Context, me identity.Session, changes []settings.Change) (string, error) {
	changed := valuesAfter(changes)
	if changed[sourceKey] == nil && changed["identity.scim_enabled"] == nil {
		return "", nil
	}
	after := s.decodeAfter(changed)
	var now, next string
	var on bool
	if err := errors.Join(s.settings.Decode(sourceKey, &now), after(sourceKey, &next), after("identity.scim_enabled", &on)); err != nil {
		return "", err
	}
	if next == "scim" && !on {
		return "Groups come from SCIM only while SCIM is on. Turn it on, or choose another source of groups.", nil
	}
	company, err := s.identity.Company(ctx)
	if err != nil || now == next || company != identity.OIDC || s.scim == nil {
		return "", err
	}
	var mine roles.Permissions
	does, err := s.roles.TryCompanySwitch(ctx, func(in context.Context) (err error) {
		if err = s.scim.Lock(in); err == nil {
			err = s.settings.Apply(in, me.UserID, changes)
		}
		if err == nil {
			err = s.scim.Regroup(in, next)
		}
		if err == nil {
			mine, err = s.roles.Effective(in, me.UserID, true)
		}
		return err
	})
	if _, invalid := errors.AsType[*settings.Invalid](err); invalid {
		return "", nil // applying them says what is wrong
	}
	const first = " Give it to people, or to groups of the new source, first."
	switch {
	case err != nil:
		return "", err
	case does.Admins < does.Needed:
		return fmt.Sprintf("Only %d %s hold the admin role with groups from there, and at least %d must (MIN_ADMINS).", does.Admins, plural(does.Admins, "person would", "people would"), does.Needed) + first, nil
	case !mine.Authorize("settings.manage", roles.Resource{}).Allowed:
		return "With groups from there you could no longer change the settings, because your role comes from a group." + first, nil
	}
	return "", nil
}

const requiredKey = "identity.scim_required"

// directoryRefused explains why changed may not leave the SCIM directory
// deciding who signs in (extension spec §36.6): not without it, not when the
// person who makes the change would be kept out, and not together with another
// provider, whose directory is empty at first. Nor may SCIM go while nothing
// else would tell Iglu of a leaver.
func (s *Server) directoryRefused(ctx context.Context, me identity.Session, changed map[string]json.RawMessage) (string, error) {
	if s.scim == nil || changed[requiredKey] == nil && changed["identity.scim_enabled"] == nil && changed["identity.oidc_issuer"] == nil {
		return "", nil
	}
	after := s.decodeAfter(changed)
	var already, required, on, was bool
	var issuer, next string
	var company identity.Provider
	if err := errors.Join(s.settings.Decode(requiredKey, &already), after(requiredKey, &required), after("identity.scim_enabled", &on), s.settings.Decode("identity.scim_enabled", &was), after("identity.company_provider", &company),
		s.settings.Decode("identity.oidc_issuer", &issuer), after("identity.oidc_issuer", &next)); err != nil {
		return "", err
	}
	if !required {
		if company == identity.OIDC && was && !on { // §34.3
			if found, err := s.lastTest(ctx, after); err != nil || found == nil || !found.Refreshed {
				return "Without SCIM, Iglu notices leavers only by a refresh token, and Test sign-in has not found one that works with the settings as they are. Run it again first.", err
			}
		}
		return "", nil
	}
	const first = " Turn off Let in only people of the SCIM directory first."
	switch {
	case next != issuer:
		return "The SCIM directory is emptied for another issuer, and then nobody could sign in." + first, nil
	case !on:
		return "Only people of the SCIM directory can sign in, which needs SCIM turned on." + first, nil
	case already && was: // so this keeps nobody out who is in now
		return "", nil
	}
	has, err := s.scim.Has(ctx, me.UserID)
	if err != nil || has {
		return "", err
	}
	return "The SCIM directory has no active record of you, so you could not sign in again yourself. Turn SCIM on, have the identity provider send you, and sign in with it once more. Then turn this on.", nil
}
