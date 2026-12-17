package mock

import (
	"context"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/identity"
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
