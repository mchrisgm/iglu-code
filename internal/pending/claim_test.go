package pending

import (
	"encoding/json"
	"errors"
	"strconv"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/mchrisgm/iglu-code/internal/identity"
)

type fakeSettings map[string]string

func (f fakeSettings) Decode(key string, into any) error {
	if v, ok := f[key]; ok {
		return json.Unmarshal([]byte(v), into)
	}
	return nil
}

func member(oid, upn, mail string) identity.Profile {
	return identity.Profile{Provider: identity.Microsoft, Subject: oid, Login: upn,
		Directory: &identity.Directory{UserType: "Member", PrincipalName: upn, Mail: mail}}
}

// Spec §4.2: who may claim an invitation, and who may not.
func TestAnInvitationIsClaimedOnlyByWhomItWasFor(t *testing.T) {
	guest := member("oid-guest", "jane_firm.example#EXT#@firm.onmicrosoft.com", "jane@firm.example")
	guest.Directory.UserType = "Guest"
	verified := identity.Profile{Provider: identity.GitHub, Subject: "7", Login: "jdoe", VerifiedEmails: []string{"jane@firm.example"}}
	domains := fakeSettings{"identity.allowed_email_domains": `["firm.example"]`}
	for name, c := range map[string]struct {
		oid, login string // what the invitation to jane@firm.example is tied to
		who        identity.Profile
		settings   fakeSettings
		want       string
	}{
		"the account the lookup found":                {oid: "oid-jane", who: member("oid-jane", "jane.d@firm.example", ""), want: MatchOID},
		"another account with the same address":       {oid: "oid-jane", who: member("oid-other", "jane@firm.example", "jane@firm.example"), settings: domains},
		"a member by their primary mail":              {who: member("oid-new", "jd12@firm.example", "Jane@firm.example"), settings: domains, want: MatchEmail},
		"a guest with the address":                    {who: guest, settings: domains},
		"a member, the firm's domains not set":        {who: member("oid-new", "jane@firm.example", ""), settings: fakeSettings{}},
		"the GitHub login entered, whatever its case": {login: "jane-dev", who: identity.Profile{Provider: identity.GitHub, Subject: "1", Login: "Jane-Dev"}, want: MatchGitHubLogin},
		"another GitHub login":                        {login: "jane-dev", who: identity.Profile{Provider: identity.GitHub, Subject: "2", Login: "jane-dev2"}},
		"a verified GitHub address, off by default":   {who: verified, settings: domains},
		"a verified GitHub address, once allowed": {who: verified, want: MatchGitHubEmail,
			settings: fakeSettings{"identity.allowed_email_domains": `["firm.example"]`, "identity.match_github_by_email": "true"}},
	} {
		t.Run(name, func(t *testing.T) {
			s, pool := pendingDB(t)
			ctx := t.Context()
			s.Settings = c.settings
			var carol, user, invitation string
			if err := pool.QueryRow(ctx, `INSERT INTO users (display_name) VALUES ('Carol') RETURNING id`).Scan(&carol); err != nil {
				t.Fatal(err)
			}
			if err := pool.QueryRow(ctx, `INSERT INTO users (display_name) VALUES ('New') RETURNING id`).Scan(&user); err != nil {
				t.Fatal(err)
			}
			p, err := s.Create(ctx, carol, Draft{Email: "jane@firm.example", GitHubLogin: c.login})
			if err != nil {
				t.Fatal(err)
			}
			invitation = p.ID
			if _, err := pool.Exec(ctx, `UPDATE pending_users SET resolved_oid = nullif($2, '') WHERE id = $1`, invitation, c.oid); err != nil {
				t.Fatal(err)
			}
			if err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error { return s.ClaimHook(nil)(ctx, tx, user, c.who) }); err != nil {
				t.Fatal(err)
			}
			var status, method string
			if err := pool.QueryRow(ctx, `SELECT status, coalesce(match_method, '') FROM pending_users WHERE id = $1`, invitation).Scan(&status, &method); err != nil {
				t.Fatal(err)
			}
			if method != c.want || (status == "claimed") != (c.want != "") {
				t.Errorf("%s by %q, want %q", status, method, c.want)
			}
		})
	}
}

// Two sign-ins that both match claim it once, and one whose transaction
// fails claims nothing.
func TestAnInvitationIsClaimedOnceAndOnlyWithTheSignIn(t *testing.T) {
	s, pool := pendingDB(t)
	ctx := t.Context()
	s.Settings = fakeSettings{"identity.allowed_email_domains": `["firm.example"]`}
	var carol, analysts string
	if err := pool.QueryRow(ctx, `INSERT INTO users (display_name) VALUES ('Carol') RETURNING id`).Scan(&carol); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO groups (name) VALUES ('Analysts') RETURNING id`).Scan(&analysts); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create(ctx, carol, Draft{Email: "jane@firm.example", Groups: []Membership{{GroupID: analysts}}}); err != nil {
		t.Fatal(err)
	}
	signIn := func(oid string, fail error) error {
		return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
			var id string
			if err := tx.QueryRow(ctx, `INSERT INTO users (display_name) VALUES ($1) RETURNING id`, oid).Scan(&id); err != nil {
				return err
			}
			if err := s.ClaimHook(nil)(ctx, tx, id, member(oid, "jane@firm.example", "")); err != nil {
				return err
			}
			return fail
		})
	}
	count := func() (claimed, members int) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM pending_users WHERE status = 'claimed'), (SELECT count(*) FROM group_members WHERE group_id = $1)`, analysts).Scan(&claimed, &members); err != nil {
			t.Fatal(err)
		}
		return claimed, members
	}
	failed := errors.New("the sign-in failed")
	if err := signIn("oid-0", failed); !errors.Is(err, failed) {
		t.Fatal(err)
	}
	if c, m := count(); c != 0 || m != 0 {
		t.Errorf("after a failed sign-in: %d claimed, %d members", c, m)
	}
	var wg sync.WaitGroup
	errs := make([]error, 6)
	for i := range errs {
		wg.Go(func() { errs[i] = signIn("oid-"+strconv.Itoa(i+1), nil) })
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		t.Errorf("a sign-in that lost the race failed: %v", err)
	}
	if c, m := count(); c != 1 || m != 1 {
		t.Errorf("after six sign-ins at once: %d claimed, %d members", c, m)
	}
}
