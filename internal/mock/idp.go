// Package mock holds the simulations that replace every external system when
// Iglu runs with IGLU_MOCK=1 (spec §30). Each feature adds the fake it needs.
package mock

import (
	"context"
	"fmt"
	"net/url"
	"strconv"

	"github.com/mchrisgm/iglu-code/internal/identity"
)

// Person is someone in the mock directory.
type Person struct {
	// Code identifies the person to the mock identity provider. The picker
	// passes it where a real provider would pass an authorisation code.
	Code  string
	Name  string
	Login string
	// Note says what this person demonstrates.
	Note string
}

// person is a directory entry: the logins a person has, by provider.
type person struct {
	code, name, note string
	microsoft        string // sign-in name; empty when they have no Microsoft account
	github           string // login; empty when they have no GitHub account
	// What the firm's directory says; only people with a Microsoft account
	// are in it. manager is another person's code.
	department, title, costCentre, manager string
}

// directory is the seed users of spec §30, in the order the picker shows
// them. Groups, roles and policies attach to them as those features land.
// tess is pending and not yet in the directory, so she cannot sign in.
var directory = []person{
	{code: "alice", name: "Alice Adams", note: "Developer", microsoft: "alice@firm.example", github: "alice-adams", department: "Technology", title: "Developer", costCentre: "CC-300", manager: "carol"},
	{code: "bob", name: "Bob Brown", note: "Analyst", microsoft: "bob@firm.example", department: "Research", title: "Analyst", costCentre: "CC-100", manager: "maya"},
	{code: "kim", name: "Kim Khan", note: "In both Developers and Analysts", microsoft: "kim@firm.example", github: "kim-khan", department: "Research", title: "Quantitative developer", costCentre: "CC-100", manager: "maya"},
	{code: "carol", name: "Carol Clark", note: "Admin", microsoft: "carol@firm.example", department: "Technology", title: "Head of platform", costCentre: "CC-300"},
	{code: "lucy", name: "Lucy Lopez", note: "Admin, signing in with her privileged account", microsoft: "adm-lucy@firm.example", department: "Technology", title: "Platform engineer", costCentre: "CC-300", manager: "carol"},
	{code: "dave", name: "Dave Diaz", note: "No groups", microsoft: "dave@firm.example", department: "Operations", title: "Operations associate"},
	{code: "erin", name: "Erin Evans", note: "Auditor", microsoft: "erin@firm.example", department: "Internal Audit", title: "Auditor", costCentre: "CC-500"},
	{code: "frank", name: "Frank Foster", note: "Policy admin", microsoft: "frank@firm.example", department: "Technology", title: "Platform engineer", costCentre: "CC-300", manager: "carol"},
	{code: "fiona", name: "Fiona Fox", note: "Approver", microsoft: "fiona@firm.example", department: "Research", title: "Head of research", costCentre: "CC-100"},
	{code: "gina", name: "Gina Gray", note: "Command auditor", microsoft: "gina@firm.example", department: "Security", title: "Security analyst", costCentre: "CC-310", manager: "harry"},
	{code: "harry", name: "Harry Hill", note: "Security", microsoft: "harry@firm.example", department: "Security", title: "Head of security", costCentre: "CC-310"},
	{code: "ivan", name: "Ivan Iyer", note: "Finance", microsoft: "ivan@firm.example", department: "Finance", title: "Finance analyst", costCentre: "CC-600"},
	{code: "jane", name: "Jane Jones", note: "Helpdesk, owner of Analysts", microsoft: "jane@firm.example", department: "Technology", title: "Helpdesk engineer", costCentre: "CC-300", manager: "carol"},
	{code: "maya", name: "Maya Moore", note: "Team lead for Analysts", microsoft: "maya@firm.example", department: "Research", title: "Team lead", costCentre: "CC-100", manager: "fiona"},
	{code: "nina", name: "Nina Nash", note: "Firm viewer with no Iglu entitlements", microsoft: "nina@firm.example", department: "Sales", title: "Account manager", costCentre: "CC-700"},
	{code: "pete", name: "Pete Park", note: "Trading, across the barrier from Research", microsoft: "pete@firm.example", department: "Trading", title: "Trader", costCentre: "CC-110"},
	{code: "quinn", name: "Quinn Quist", note: "Compliance", microsoft: "quinn@firm.example", department: "Compliance", title: "Compliance officer", costCentre: "CC-510"},
	{code: "rita", name: "Rita Rossi", note: "Privacy officer", microsoft: "rita@firm.example", department: "Compliance", title: "Privacy officer", costCentre: "CC-510", manager: "quinn"},
	{code: "sam", name: "Sam Singh", note: "First sign-in", microsoft: "sam@firm.example", department: "Technology", title: "Developer", costCentre: "CC-300", manager: "carol"},
	{code: "hugo", name: "Hugo Hale", note: "Contractor, GitHub only", github: "hugo-hale"},
}

// People lists who can sign in with provider, in display order.
func People(provider identity.Provider) []Person {
	var people []Person
	for _, p := range directory {
		if login := p.login(provider); login != "" {
			people = append(people, Person{Code: p.code, Name: p.name, Login: login, Note: p.note})
		}
	}
	return people
}

func (p person) login(provider identity.Provider) string {
	if provider == identity.GitHub {
		return p.github
	}
	return p.microsoft
}

// IdP is the mock identity provider for one of the two providers. In place of
// a real sign-in page it sends the browser to Iglu's own picker, and it
// accepts a person's code where a real provider issues an authorisation code.
type IdP identity.Provider

// AuthURL implements identity.Authenticator.
func (idp IdP) AuthURL(state, _ string) string {
	return "/mock/sign-in?" + url.Values{"provider": {string(idp)}, "state": {state}}.Encode()
}

// Exchange implements identity.Authenticator.
func (idp IdP) Exchange(_ context.Context, code, _ string) (identity.Profile, error) {
	provider := identity.Provider(idp)
	for i, p := range directory {
		login := p.login(provider)
		if p.code != code || login == "" {
			continue
		}
		profile := identity.Profile{
			Provider: provider, Login: login, DisplayName: p.name, Email: p.microsoft,
			// Not a credential for anything; it exercises sealed storage.
			RefreshToken: "mock-refresh-" + p.code,
			Groups:       idp.groups(),
			Directory:    idp.directory(p),
		}
		if provider == identity.GitHub {
			// GitHub's subject is the numeric user id (spec §4).
			profile.Subject = strconv.Itoa(1000 + i)
		} else {
			profile.Subject = "mock-oid-" + p.code
		}
		return profile, nil
	}
	return identity.Profile{}, fmt.Errorf("mock: nobody called %q can sign in with %s", code, provider)
}

// Refresh implements identity.Refresher. Nobody in the mock directory ever
// leaves or moves, so every account stays good and keeps its token, groups
// and place in the firm.
func (idp IdP) Refresh(_ context.Context, refreshToken string) (identity.Refreshed, error) {
	now := identity.Refreshed{RefreshToken: refreshToken, Groups: idp.groups()}
	for _, p := range directory {
		if refreshToken == "mock-refresh-"+p.code {
			now.Directory = idp.directory(p)
		}
	}
	return now, nil
}

// directory is what the firm's directory says about p. GitHub has none.
func (idp IdP) directory(p person) *identity.Directory {
	if identity.Provider(idp) != identity.Microsoft {
		return nil
	}
	d := &identity.Directory{Department: p.department, JobTitle: p.title, CostCentre: p.costCentre}
	if p.manager != "" {
		d.ManagerSubject = "mock-oid-" + p.manager
	}
	return d
}

// groups is what every mock account holds at its provider: one Entra
// security group, or one GitHub team. More arrive with the group links that
// use them.
func (idp IdP) groups() []identity.ExternalGroup {
	if identity.Provider(idp) == identity.GitHub {
		return []identity.ExternalGroup{{ID: "9001", Name: "firm/everyone"}}
	}
	return []identity.ExternalGroup{{ID: "00000000-0000-4000-8000-00000000a115", Name: ""}}
}
