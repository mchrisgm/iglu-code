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

const companyKey = "identity.company_provider"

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
			mine, err = s.roles.Effective(in, me.UserID, me.AuthProvider != identity.BreakGlass)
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
		found, err := s.testedWith(ctx, after, account)
		if err != nil {
			return does, nil, err
		}
		check(CompanyConditionIdTested, found != nil, "Test sign-in passed with your own account.",
			"Run Test sign-in with your own account there. A test with settings that have changed since does not count.")
		check(CompanyConditionIdSaysWhen, found != nil && found.SignedInAgain, "It says when people signed in.",
			"The test has to show that it says when people signed in (auth_time). Without that, nobody could confirm an admin change.")
		check(CompanyConditionIdRefreshes, found != nil && found.Refreshed, "Its refresh token works, so Iglu notices when someone leaves.",
			"The test has to show a refresh token that works. Without one, Iglu would not notice when someone leaves the firm.")
	}
	check(CompanyConditionIdAdmins, does.Admins >= does.Needed, fmt.Sprintf("%d %s hold the admin role, and at least %d must.", does.Admins, plural(does.Admins, "person would", "people would"), does.Needed),
		fmt.Sprintf("Only %d %s hold the admin role, and at least %d must (MIN_ADMINS). Give it to a group of %s, or have more admins link their account there.", does.Admins, plural(does.Admins, "person would", "people would"), does.Needed, name))
	check(CompanyConditionIdOwnRights, mine.Authorize("settings.manage", roles.Resource{}).Allowed, "You would still be able to change the settings.",
		"You would no longer be able to change the settings. Have a role given to your own account or to a group of "+name+" first.")
	return does, conditions, nil
}

// testedWith returns what the last test sign-in found, when it passed with
// the settings that after reads and the account given; nil otherwise.
func (s *Server) testedWith(ctx context.Context, after func(string, any) error, account identity.Identity) (*SignInFindings, error) {
	now, err := openid.Read(after)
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
	if _, sub := identity.SplitOIDCSubject(account.Subject); sub == "" || sub != deref(found.Subject) {
		return nil, nil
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
