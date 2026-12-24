package scim

import (
	"errors"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/pending"
)

// Extension spec §36.6: an invitation finds its person in the directory, and
// is claimed by them and nobody else.
func TestInvitationsGoByTheDirectory(t *testing.T) {
	f := newFixture(t)
	f.set["identity.allowed_email_domains"] = []string{"firm.example"}
	f.set["identity.match_github_by_email"] = false
	invites := pending.New(f.pool)
	invites.Settings, invites.RecordOf = f.set, f.Claims
	f.people.Claim = invites.ClaimHook(nil)
	invite := func(email string) string {
		t.Helper()
		found, result, err := invites.Look(t.Context(), f, "", f.admin, email)
		if err != nil {
			t.Fatal(err)
		}
		p, err := invites.Create(t.Context(), f.admin, pending.Draft{Email: email})
		if err != nil {
			t.Fatal(err)
		}
		if err := invites.Record(t.Context(), p.ID, found, result); err != nil {
			t.Fatal(err)
		}
		return p.ID
	}
	claimed := func(id, by, how string) {
		t.Helper()
		p, err := invites.Get(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		if p.ClaimedUserID != by || p.MatchMethod != how {
			t.Errorf("the invitation of %s is claimed by %q (%s), want %q (%s)", p.Email, p.ClaimedUserID, p.MatchMethod, by, how)
		}
	}
	token := func(sub, verified string) identity.Profile {
		p := profile(sub, sub)
		p.Email = verified
		return p
	}
	signIn := func(p identity.Profile) string {
		t.Helper()
		if !f.tries(p) {
			t.Fatalf("%s cannot sign in", p.Login)
		}
		var id string
		if err := f.pool.QueryRow(t.Context(), `SELECT user_id FROM identities WHERE subject = $1`, p.Subject).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}

	// The directory has Ann: only her own account claims it, whatever another's token says.
	record := f.person("sub-ann", "ann", `,"displayName":"Ann Ash","emails":[{"value":"Ann@firm.example","primary":true}]`)
	ann := invite("ann@firm.example")
	if p, err := invites.Get(t.Context(), ann); err != nil || p.DisplayName != "Ann Ash" || p.OID != pending.SCIMRecord(record) {
		t.Fatalf("the invitation found %+v (%v)", p, err)
	}
	signIn(token("sub-eve", "ann@firm.example"))
	claimed(ann, "", "")
	claimed(ann, signIn(token("sub-ann", "")), pending.MatchOID)
	if _, _, err := invites.Look(t.Context(), f, "", f.admin, "ann@firm.example"); !errors.Is(err, pending.ErrSignedIn) {
		t.Errorf("inviting somebody who uses Iglu = %v", err)
	}

	// Ben's record comes after his invitation, and he signs in before Iglu looks again.
	ben := invite("ben@firm.example")
	f.person("sub-ben", "ben@firm.example")
	claimed(ben, signIn(token("sub-ben", "")), pending.MatchEmail)

	// Without a record, the token has to say that the address is verified.
	cat := invite("cat@firm.example")
	p := token("sub-other", "")
	p.Login = "cat@firm.example"
	signIn(p)
	claimed(cat, "", "")
	claimed(cat, signIn(token("sub-cat", "cat@firm.example")), pending.MatchEmail)

	// An address outside the firm's domains is not looked for, and matches nobody.
	f.person("sub-dan", "dan@else.example")
	dan := invite("dan@else.example")
	if p, err := invites.Get(t.Context(), dan); err != nil || p.LookupResult != pending.LookupNotFound {
		t.Errorf("an address elsewhere was looked up: %+v (%v)", p, err)
	}
	signIn(token("sub-dan", "dan@else.example"))
	claimed(dan, "", "")

	// Found in Entra before the firm moved to another provider: that account is
	// not the one they sign in with now.
	fay := invite("fay@firm.example")
	f.exec(`UPDATE pending_users SET resolved_oid = 'oid-fay', lookup_result = 'found' WHERE id = $1`, fay)
	f.setting("identity.company_provider", "microsoft")
	signIn(token("sub-fay-1", "fay@firm.example"))
	claimed(fay, "", "")
	f.setting("identity.company_provider", "oidc")
	claimed(fay, signIn(token("sub-fay-2", "fay@firm.example")), pending.MatchEmail)

	// With SCIM off, what it sent before finds nobody.
	f.person("sub-gus", "gus@firm.example")
	f.setting("identity.scim_enabled", false)
	if p, err := invites.Get(t.Context(), invite("gus@firm.example")); err != nil || p.LookupResult != pending.LookupNotFound {
		t.Errorf("with SCIM off the lookup found %+v (%v)", p, err)
	}
}
