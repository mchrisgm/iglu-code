// Package mock holds the simulations that replace every external system when
// Iglu runs with IGLU_MOCK=1 (spec §30). Each feature adds the fake it needs.
package mock

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/pending"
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
	// role is the built-in role the person holds, through the Entra group
	// RoleMap gives it to.
	role string
}

// directory is the seed users of spec §30, in the order the picker shows
// them. Groups, roles and policies attach to them as those features land.
// tess is pending and not yet in the directory, so she cannot sign in.
var directory = []person{
	{code: "alice", name: "Alice Adams", note: "Developer", microsoft: "alice@firm.example", github: "alice-adams", department: "Technology", title: "Developer", costCentre: "CC-300", manager: "carol"},
	{code: "bob", name: "Bob Brown", note: "Analyst", microsoft: "bob@firm.example", department: "Research", title: "Analyst", costCentre: "CC-100", manager: "maya"},
	{code: "kim", name: "Kim Khan", note: "In both Developers and Analysts", microsoft: "kim@firm.example", github: "kim-khan", department: "Research", title: "Quantitative developer", costCentre: "CC-100", manager: "maya"},
	{code: "carol", name: "Carol Clark", note: "Admin", microsoft: "carol@firm.example", department: "Technology", title: "Head of platform", costCentre: "CC-300", role: "admin"},
	{code: "lucy", name: "Lucy Lopez", note: "Admin, signing in with her privileged account", microsoft: "adm-lucy@firm.example", department: "Technology", title: "Platform engineer", costCentre: "CC-300", manager: "carol", role: "admin"},
	{code: "dave", name: "Dave Diaz", note: "No groups", microsoft: "dave@firm.example", department: "Operations", title: "Operations associate"},
	{code: "erin", name: "Erin Evans", note: "Auditor", microsoft: "erin@firm.example", department: "Internal Audit", title: "Auditor", costCentre: "CC-500", role: "auditor"},
	{code: "frank", name: "Frank Foster", note: "Policy admin", microsoft: "frank@firm.example", department: "Technology", title: "Platform engineer", costCentre: "CC-300", manager: "carol", role: "policy_admin"},
	{code: "fiona", name: "Fiona Fox", note: "Approver", microsoft: "fiona@firm.example", department: "Research", title: "Head of research", costCentre: "CC-100", role: "approver"},
	{code: "gina", name: "Gina Gray", note: "Command auditor", microsoft: "gina@firm.example", department: "Security", title: "Security analyst", costCentre: "CC-310", manager: "harry", role: "command_auditor"},
	{code: "harry", name: "Harry Hill", note: "Security", microsoft: "harry@firm.example", department: "Security", title: "Head of security", costCentre: "CC-310", role: "security"},
	{code: "ivan", name: "Ivan Iyer", note: "Finance", microsoft: "ivan@firm.example", department: "Finance", title: "Finance analyst", costCentre: "CC-600", role: "finance"},
	{code: "jane", name: "Jane Jones", note: "Helpdesk, owner of Analysts", microsoft: "jane@firm.example", department: "Technology", title: "Helpdesk engineer", costCentre: "CC-300", manager: "carol", role: "helpdesk"},
	{code: "maya", name: "Maya Moore", note: "Team lead for Analysts, on call for security", microsoft: "maya@firm.example", department: "Research", title: "Team lead", costCentre: "CC-100", manager: "fiona"},
	{code: "nina", name: "Nina Nash", note: "Firm viewer with no Iglu entitlements", microsoft: "nina@firm.example", department: "Sales", title: "Account manager", costCentre: "CC-700"},
	{code: "pete", name: "Pete Park", note: "Trading, across the barrier from Research", microsoft: "pete@firm.example", department: "Trading", title: "Trader", costCentre: "CC-110"},
	{code: "quinn", name: "Quinn Quist", note: "Compliance", microsoft: "quinn@firm.example", department: "Compliance", title: "Compliance officer", costCentre: "CC-510", role: "compliance"},
	{code: "rita", name: "Rita Rossi", note: "Privacy officer", microsoft: "rita@firm.example", department: "Compliance", title: "Privacy officer", costCentre: "CC-510", manager: "quinn", role: "privacy_officer"},
	{code: "sam", name: "Sam Singh", note: "First sign-in", microsoft: "sam@firm.example", department: "Technology", title: "Developer", costCentre: "CC-300", manager: "carol"},
	{code: "hugo", name: "Hugo Hale", note: "Contractor, GitHub only", github: "hugo-hale"},
	{code: "uma", name: "Uma Usher", note: "Analyst who asks for files out", microsoft: "uma@firm.example", department: "Research", title: "Analyst", costCentre: "CC-100", manager: "maya"},
	{code: "vic", name: "Vic Vance", note: "Analyst who asks for files out", microsoft: "vic@firm.example", department: "Research", title: "Analyst", costCentre: "CC-100", manager: "maya"},
	{code: "wes", name: "Wes Wong", note: "Developer who hosts sites", microsoft: "wes@firm.example", department: "Technology", title: "Developer", costCentre: "CC-300", manager: "carol"},
	{code: "theo", name: "Theo Tran", note: "Developer who runs jobs", microsoft: "theo@firm.example", department: "Technology", title: "Developer", costCentre: "CC-300", manager: "carol"},
	{code: "sara", name: "Sara Stone", note: "Developer whose repositories set their igloos up", microsoft: "sara@firm.example", github: "sara-stone", department: "Technology", title: "Developer", costCentre: "CC-300", manager: "carol"},
	{code: "yara", name: "Yara Young", note: "Developer who shares igloos", microsoft: "yara@firm.example", department: "Technology", title: "Developer", costCentre: "CC-300", manager: "carol"},
	{code: "ravi", name: "Ravi Rao", note: "Developer who reviews pull requests", microsoft: "ravi@firm.example", github: "ravi-rao", department: "Technology", title: "Developer", costCentre: "CC-300", manager: "carol"},
	{code: "noor", name: "Noor Nasser", note: "Developer whose old igloos are archived", microsoft: "noor@firm.example", department: "Technology", title: "Developer", costCentre: "CC-300", manager: "carol"},
	{code: "omar", name: "Omar Osman", note: "Systems developer with virtual machines", microsoft: "omar@firm.example", department: "Technology", title: "Systems developer", costCentre: "CC-300", manager: "carol"},
	{code: "mila", name: "Mila Marin", note: "Developer who trains models on graphics cards", microsoft: "mila@firm.example", department: "Technology", title: "Developer", costCentre: "CC-300", manager: "carol"},
	{code: "ines", name: "Ines Ito", note: "Developer who works in an igloo with colleagues", microsoft: "ines@firm.example", department: "Technology", title: "Developer", costCentre: "CC-300", manager: "carol"},
	{code: "karl", name: "Karl Kaya", note: "Developer invited into colleagues' igloos", microsoft: "karl@firm.example", department: "Technology", title: "Developer", costCentre: "CC-300", manager: "carol"},
	{code: "lola", name: "Lola Lee", note: "Developer invited into colleagues' igloos", microsoft: "lola@firm.example", department: "Technology", title: "Developer", costCentre: "CC-300", manager: "carol"},
	{code: "zoe", name: "Zoe Zhang", note: "Developer who copies igloos and passes them on", microsoft: "zoe@firm.example", department: "Technology", title: "Developer", costCentre: "CC-300", manager: "carol"},
	{code: "xander", name: "Xander Xu", note: "Developer who copies igloos and passes them on", microsoft: "xander@firm.example", department: "Technology", title: "Developer", costCentre: "CC-300", manager: "carol"},
	{code: "wanda", name: "Wanda Wood", note: "Analyst who takes over igloos", microsoft: "wanda@firm.example", department: "Research", title: "Analyst", costCentre: "CC-100", manager: "maya"},
	{code: "yusuf", name: "Yusuf Yilmaz", note: "Analyst who takes over igloos", microsoft: "yusuf@firm.example", department: "Research", title: "Analyst", costCentre: "CC-100", manager: "maya"},
	{code: "lena", name: "Lena Lind", note: "Analyst who makes team templates", microsoft: "lena@firm.example", department: "Research", title: "Analyst", costCentre: "CC-100", manager: "maya"},
	{code: "otto", name: "Otto Olsen", note: "Analyst who makes team templates", microsoft: "otto@firm.example", department: "Research", title: "Analyst", costCentre: "CC-100", manager: "maya"},
	{code: "emil", name: "Emil Ek", note: "Analyst with a Windows desktop", microsoft: "emil@firm.example", department: "Research", title: "Analyst", costCentre: "CC-100", manager: "maya"},
	// Two pairs of the same person signed up twice, for merging users (one per screen size).
	{code: "olga", name: "Olga Ortiz", note: "Signed up twice: this is her Microsoft account", microsoft: "olga@firm.example", department: "Research", title: "Analyst", costCentre: "CC-100"},
	{code: "olga-gh", name: "O. Ortiz", note: "Signed up twice: this is Olga's GitHub account", github: "olga-ortiz"},
	{code: "tara", name: "Tara Tate", note: "Signed up twice: this is her Microsoft account", microsoft: "tara@firm.example", department: "Research", title: "Analyst", costCentre: "CC-100"},
	{code: "tara-gh", name: "T. Tate", note: "Signed up twice: this is Tara's GitHub account", github: "tara-tate"},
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
			Groups:       idp.groups(p),
			Directory:    idp.directory(p),
			// Choosing someone in the picker is the mock's credential check.
			AuthenticatedAt: time.Now(),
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

// AccessPrefix starts every mock access token; the person's code follows,
// which is how the mock source provider knows who is asking.
const AccessPrefix = "mock-access-"

// Refresh implements identity.Refresher. Nobody in the mock directory ever
// leaves or moves, so every account stays good and keeps its token, groups
// and place in the firm.
func (idp IdP) Refresh(_ context.Context, refreshToken string) (identity.Refreshed, error) {
	now := identity.Refreshed{RefreshToken: refreshToken}
	for _, p := range directory {
		if refreshToken == "mock-refresh-"+p.code {
			now.Groups, now.Directory = idp.groups(p), idp.directory(p)
			now.AccessToken, now.AccessExpiry = AccessPrefix+p.code, time.Now().Add(time.Hour)
		}
	}
	return now, nil
}

// ResourceToken implements identity.ResourceRedeemer for Microsoft
// accounts: a token naming the person and the scope, valid for an hour, so
// mock entra_token sources work end to end (spec §30).
func (idp IdP) ResourceToken(_ context.Context, refreshToken, scope string) (identity.Refreshed, error) {
	for _, p := range directory {
		if identity.Provider(idp) == identity.Microsoft && refreshToken == "mock-refresh-"+p.code {
			return identity.Refreshed{AccessToken: "mock-entra-" + p.code + "-for-" + scope, AccessExpiry: time.Now().Add(time.Hour)}, nil
		}
	}
	return identity.Refreshed{}, fmt.Errorf("mock: no Microsoft account holds that refresh token")
}

// directory is what the firm's directory says about p. GitHub has none.
func (idp IdP) directory(p person) *identity.Directory {
	if identity.Provider(idp) != identity.Microsoft {
		return nil
	}
	d := &identity.Directory{Department: p.department, JobTitle: p.title, CostCentre: p.costCentre,
		UserType: "Member", PrincipalName: p.microsoft, Mail: p.microsoft}
	if p.manager != "" {
		d.ManagerSubject = "mock-oid-" + p.manager
	}
	return d
}

// OnCallGroup is the object ID of the mock Entra group for the on-call rota.
// Mock mode gives it the security role as an eligible assignment, so its
// members show activation (spec §30).
const OnCallGroup = "00000000-0000-4000-8000-0000000000c1"

// roleGroups are the mock tenant's Entra groups for Iglu's roles, in the
// order of the built-in roles.
var roleGroups = []string{"viewer", "auditor", "command_auditor", "helpdesk", "security", "finance",
	"policy_admin", "approver", "compliance", "privacy_officer", "admin"}

// roleGroup is the object ID of the mock Entra group for a role.
func roleGroup(role string) string {
	return fmt.Sprintf("00000000-0000-4000-8000-0000000001%02d", slices.Index(roleGroups, role))
}

// RoleMap is the ROLE_MAP mock mode starts with (spec §4.1): each built-in
// role goes to its own Entra group, the setup the spec recommends.
func RoleMap() string {
	pairs := make([]string, len(roleGroups))
	for i, role := range roleGroups {
		pairs[i] = role + "=" + roleGroup(role)
	}
	return strings.Join(pairs, ",")
}

// OIDCRoleMap is RoleMap for a firm whose company sign-in is the mock OpenID
// Connect provider, which sends groups by name.
func OIDCRoleMap() string {
	pairs := make([]string, len(roleGroups))
	for i, role := range roleGroups {
		pairs[i] = role + "=oidc:iglu-" + role
	}
	return strings.Join(pairs, ",")
}

// groups is what p's account holds at the provider: every Microsoft account
// one staff group, plus the group of the person's role; every GitHub
// account one team. More arrive with the group links that use them.
func (idp IdP) groups(p person) []identity.ExternalGroup {
	if identity.Provider(idp) == identity.GitHub {
		groups := []identity.ExternalGroup{{ID: "9001", Name: "firm/everyone"}}
		for _, t := range Teams {
			if slices.Contains(t.Members, p.code) && t.GitHub != "" {
				groups = append(groups, identity.ExternalGroup{ID: t.GitHub, Name: "firm/" + strings.ToLower(t.Name)})
			}
		}
		return groups
	}
	groups := []identity.ExternalGroup{{ID: "00000000-0000-4000-8000-00000000a115", Name: ""}}
	if p.role != "" {
		groups = append(groups, identity.ExternalGroup{ID: roleGroup(p.role)})
	}
	if p.code == "maya" {
		groups = append(groups, identity.ExternalGroup{ID: OnCallGroup})
	}
	for _, t := range Teams {
		if slices.Contains(t.Members, p.code) && t.Entra != "" {
			groups = append(groups, identity.ExternalGroup{ID: t.Entra})
		}
	}
	return groups
}

// Team is one of the seed groups of spec §30 that people belong to, and
// the Entra group or GitHub team that brings its members.
type Team struct {
	Name    string
	Entra   string // object ID; empty for a GitHub team
	GitHub  string // numeric team ID; empty for an Entra group
	Members []string
}

// Teams are the seed groups with members. Their parents and policies are
// seeded by the server in mock mode.
var Teams = []Team{
	{Name: "Developers", Entra: "00000000-0000-4000-8000-000000000201", Members: []string{"alice", "ines", "karl", "kim", "lola", "mila", "noor", "omar", "ravi", "sara", "theo", "wes", "xander", "yara", "zoe"}},
	{Name: "Systems", Entra: "00000000-0000-4000-8000-000000000204", Members: []string{"omar"}},
	{Name: "Machine Learning", Entra: "00000000-0000-4000-8000-000000000205", Members: []string{"mila"}},
	{Name: "Analysts", Entra: "00000000-0000-4000-8000-000000000202", Members: []string{"bob", "emil", "kim", "lena", "maya", "otto", "sam", "uma", "vic", "wanda", "yusuf"}},
	{Name: "Excel Modelling", Entra: "00000000-0000-4000-8000-000000000206", Members: []string{"emil"}},
	{Name: "Trading", Entra: "00000000-0000-4000-8000-000000000203", Members: []string{"pete"}},
	{Name: "Contractors", GitHub: "9002", Members: []string{"hugo"}},
}

// Directory is the mock firm directory for looking up people invited
// before their first sign-in (spec §4.2): everyone with a Microsoft account
// is in it, by sign-in name.
type Directory struct{}

// Find implements pending.Directory.
func (Directory) Find(_ context.Context, _, email string) (pending.Found, bool, error) {
	for _, p := range directory {
		if p.microsoft != "" && strings.EqualFold(p.microsoft, email) {
			return pending.Found{OID: "mock-oid-" + p.code, Name: p.name, Department: p.department}, true, nil
		}
	}
	return pending.Found{}, false, nil
}

// PushApp is the mock Azure DevOps push app (D-169, 5c). The Microsoft
// picker stands in for Microsoft's consent page, and the person picked is
// the account that consents.
type PushApp struct{}

// AuthURL is the picker, told to come back to the push app's callback.
func (PushApp) AuthURL(state, _ string, _ bool) string {
	return "/mock/sign-in?" + url.Values{"provider": {string(identity.Microsoft)}, "state": {state}, "consent": {"ado-push"}}.Encode()
}

// Exchange answers with the picked person's Microsoft account.
func (PushApp) Exchange(_ context.Context, code, _ string) (subject, refreshToken string, err error) {
	for _, p := range directory {
		if p.code == code && p.microsoft != "" {
			return "mock-oid-" + p.code, "mock-push-refresh-" + p.code, nil
		}
	}
	return "", "", fmt.Errorf("mock: nobody called %q has a Microsoft account", code)
}

// Token gives the person's mock access token, which the mock repositories
// read as theirs.
func (PushApp) Token(_ context.Context, refreshToken string) (identity.Refreshed, error) {
	code, ok := strings.CutPrefix(refreshToken, "mock-push-refresh-")
	if !ok {
		return identity.Refreshed{}, identity.ErrRevoked
	}
	return identity.Refreshed{AccessToken: AccessPrefix + code, AccessExpiry: time.Now().Add(time.Hour)}, nil
}
