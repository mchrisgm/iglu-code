package main

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/mock"
	"github.com/mchrisgm/iglu-code/internal/scim"
)

type scimOff struct{}

func (scimOff) Decode(_ string, into any) error { return json.Unmarshal([]byte("null"), into) }

// Extension spec §36.6: invited people are looked up where the company sign-in
// has them, and never anywhere else.
func TestInvitedPeopleAreLookedUpAtTheCompanySignIn(t *testing.T) {
	company := identity.Microsoft
	d := companyDirectory{company: func(context.Context) (identity.Provider, error) { return company, nil }, microsoft: mock.Directory{}, scim: scim.New(nil, nil, scimOff{})}
	if found, ok, err := d.Find(t.Context(), "", "sam@firm.example"); err != nil || !ok || found.Name != "Sam Singh" {
		t.Errorf("with Microsoft = %+v, %v, %v", found, ok, err)
	}
	company = identity.OIDC
	if found, ok, err := d.Find(t.Context(), "", "sam@firm.example"); err != nil || ok {
		t.Errorf("with another provider and SCIM off = %+v, %v, %v; want nobody", found, ok, err)
	}
	company, d.microsoft = identity.Microsoft, nil
	if _, _, err := d.Find(t.Context(), "", "sam@firm.example"); err == nil {
		t.Error("with Microsoft not set up, the lookup must fail")
	}
}
