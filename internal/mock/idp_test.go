package mock

import (
	"context"
	"maps"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/roles"
)

func TestIdPSendsTheBrowserToThePickerWithTheState(t *testing.T) {
	u, err := url.Parse(IdP(identity.GitHub).AuthURL("st&ate", ""))
	if err != nil {
		t.Fatal(err)
	}
	if u.Path != "/mock/sign-in" || u.Query().Get("provider") != "github" || u.Query().Get("state") != "st&ate" {
		t.Errorf("AuthURL = %s", u)
	}
}

func TestIdPExchangesAPersonsCodeForTheirProfile(t *testing.T) {
	got, err := IdP(identity.Microsoft).Exchange(context.Background(), "alice", "")
	if err != nil {
		t.Fatal(err)
	}
	if got.Provider != identity.Microsoft || got.Subject == "" || got.DisplayName == "" || got.RefreshToken == "" || !strings.Contains(got.Login, "@") {
		t.Errorf("profile = %+v", got)
	}
}

func TestIdPKnowsEachPersonOnlyOnTheirProviders(t *testing.T) {
	// hugo is the GitHub-only contractor of spec §30.
	if _, err := IdP(identity.Microsoft).Exchange(context.Background(), "hugo", ""); err == nil {
		t.Error("hugo signed in with Microsoft")
	}
	if _, err := IdP(identity.GitHub).Exchange(context.Background(), "hugo", ""); err != nil {
		t.Errorf("hugo could not sign in with GitHub: %v", err)
	}
	if _, err := IdP(identity.GitHub).Exchange(context.Background(), "nobody", ""); err == nil {
		t.Error("an unknown code signed in")
	}
}

func TestPeopleCoversTheSeedUsersOfTheSpec(t *testing.T) {
	// Spec §30 names these people. tess is absent on purpose: she is pending
	// and not yet in the mock directory.
	want := strings.Fields("alice bob carol lucy dave erin frank fiona gina harry ivan jane maya nina pete sam quinn rita kim")
	have := map[string]bool{}
	for _, p := range People(identity.Microsoft) {
		have[p.Code] = true
	}
	for _, code := range want {
		if !have[code] {
			t.Errorf("%s is missing from the Microsoft directory", code)
		}
	}
	if have["tess"] || have["hugo"] {
		t.Error("tess or hugo is in the Microsoft directory")
	}
	subjects := map[string]string{}
	for _, provider := range []identity.Provider{identity.Microsoft, identity.GitHub} {
		for _, p := range People(provider) {
			profile, _ := IdP(provider).Exchange(context.Background(), p.Code, "")
			key := string(provider) + "/" + profile.Subject
			if other, dup := subjects[key]; dup {
				t.Errorf("%s and %s share the subject %s", other, p.Code, key)
			}
			subjects[key] = p.Code
		}
	}
}

func TestIdPRefreshKeepsEveryoneSignedIn(t *testing.T) {
	got, err := IdP(identity.GitHub).Refresh(context.Background(), "mock-refresh-hugo")
	if err != nil || got.RefreshToken != "mock-refresh-hugo" || len(got.Groups) == 0 {
		t.Errorf("Refresh = %+v, %v; want the same token and the provider's groups", got, err)
	}
	signedIn, _ := IdP(identity.GitHub).Exchange(context.Background(), "hugo", "")
	if !reflect.DeepEqual(signedIn.Groups, got.Groups) {
		t.Errorf("groups at sign-in %+v, at refresh %+v", signedIn.Groups, got.Groups)
	}
}

func TestIdPGivesMicrosoftAccountsAPlaceInTheFirm(t *testing.T) {
	subjects := map[string]bool{}
	for _, p := range People(identity.Microsoft) {
		profile, _ := IdP(identity.Microsoft).Exchange(context.Background(), p.Code, "")
		subjects[profile.Subject] = true
	}
	for _, p := range People(identity.Microsoft) {
		profile, _ := IdP(identity.Microsoft).Exchange(context.Background(), p.Code, "")
		d := profile.Directory
		if d == nil || d.Department == "" || d.JobTitle == "" {
			t.Errorf("%s: directory = %+v, want a department and a job title", p.Code, d)
			continue
		}
		if d.ManagerSubject != "" && (!subjects[d.ManagerSubject] || d.ManagerSubject == profile.Subject) {
			t.Errorf("%s: manager %q is not another Microsoft account", p.Code, d.ManagerSubject)
		}
		again, _ := IdP(identity.Microsoft).Refresh(context.Background(), profile.RefreshToken)
		if !reflect.DeepEqual(again.Directory, d) {
			t.Errorf("%s: directory at refresh %+v, at sign-in %+v", p.Code, again.Directory, d)
		}
	}
	bob, _ := IdP(identity.Microsoft).Exchange(context.Background(), "bob", "")
	if want := (identity.Directory{Department: "Research", JobTitle: "Analyst", CostCentre: "CC-100", ManagerSubject: "mock-oid-maya",
		UserType: "Member", PrincipalName: "bob@firm.example", Mail: "bob@firm.example"}); *bob.Directory != want {
		t.Errorf("bob: directory = %+v, want %+v", *bob.Directory, want)
	}
	// Dave shows the fallback to the default cost centre (spec §14).
	if dave, _ := IdP(identity.Microsoft).Exchange(context.Background(), "dave", ""); dave.Directory.CostCentre != "" {
		t.Errorf("dave has the cost centre %q, want none", dave.Directory.CostCentre)
	}
	for _, p := range People(identity.GitHub) {
		if profile, _ := IdP(identity.GitHub).Exchange(context.Background(), p.Code, ""); profile.Directory != nil {
			t.Errorf("%s: GitHub gave a directory %+v", p.Code, profile.Directory)
		}
	}
}

func TestTheCastHoldsItsRolesThroughEntraGroups(t *testing.T) {
	entries, err := roles.ParseRoleMap(RoleMap())
	if err != nil {
		t.Fatalf("the mock ROLE_MAP does not parse: %v", err)
	}
	groupOf := map[string]string{}
	for _, e := range entries {
		groupOf[e.Role] = e.GroupID
	}
	holds := func(code, group string) bool {
		profile, err := IdP(identity.Microsoft).Exchange(context.Background(), code, "")
		if err != nil {
			t.Fatal(err)
		}
		again, _ := IdP(identity.Microsoft).Refresh(context.Background(), profile.RefreshToken)
		if !reflect.DeepEqual(profile.Groups, again.Groups) {
			t.Errorf("%s: groups at sign-in %+v, at refresh %+v", code, profile.Groups, again.Groups)
		}
		return slices.ContainsFunc(profile.Groups, func(g identity.ExternalGroup) bool { return g.ID == group })
	}
	// The cast of spec §30.
	for code, role := range map[string]string{
		"carol": "admin", "lucy": "admin", "erin": "auditor", "frank": "policy_admin", "fiona": "approver",
		"gina": "command_auditor", "harry": "security", "ivan": "finance", "jane": "helpdesk",
		"quinn": "compliance", "rita": "privacy_officer",
	} {
		if groupOf[role] == "" || !holds(code, groupOf[role]) {
			t.Errorf("%s is not in the Entra group mapped to %s (%q)", code, role, groupOf[role])
		}
	}
	for _, code := range []string{"alice", "bob", "dave", "nina"} {
		for role, group := range groupOf {
			if holds(code, group) {
				t.Errorf("%s is in the group mapped to %s", code, role)
			}
		}
	}
	// Maya is on the on-call rota, whose group is given the eligible security
	// role (spec §30); nobody else is.
	if !holds("maya", OnCallGroup) || holds("harry", OnCallGroup) || holds("carol", OnCallGroup) {
		t.Error("the on-call group should hold maya and nobody else checked here")
	}
	// GitHub accounts hold no Entra group.
	hugo, _ := IdP(identity.GitHub).Exchange(context.Background(), "hugo", "")
	for _, g := range hugo.Groups {
		if slices.Contains(slices.Collect(maps.Values(groupOf)), g.ID) {
			t.Errorf("hugo's GitHub account holds the mapped group %s", g.ID)
		}
	}
}

func TestTheMockPickerCountsAsAuthenticatingNow(t *testing.T) {
	before := time.Now()
	got, err := IdP(identity.Microsoft).Exchange(context.Background(), "carol", "")
	if err != nil {
		t.Fatal(err)
	}
	if got.AuthenticatedAt.Before(before) || got.AuthenticatedAt.After(time.Now()) {
		t.Errorf("AuthenticatedAt = %v, want now", got.AuthenticatedAt)
	}
}

func TestIdPRedeemsMicrosoftTokensForAResource(t *testing.T) {
	got, err := IdP(identity.Microsoft).ResourceToken(context.Background(), "mock-refresh-maya", "https://database.windows.net/.default")
	if err != nil || got.AccessToken != "mock-entra-maya-for-https://database.windows.net/.default" || time.Until(got.AccessExpiry) < 50*time.Minute {
		t.Errorf("ResourceToken = %+v, %v", got, err)
	}
	if _, err := IdP(identity.GitHub).ResourceToken(context.Background(), "mock-refresh-maya", "x"); err == nil {
		t.Error("GitHub redeemed a Microsoft resource token")
	}
}
