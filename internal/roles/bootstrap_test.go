package roles

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
	"time"
)

// logged captures what the code under test logs.
func logged(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	before := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(before) })
	return &buf
}

func TestTheBootstrapListMakesAnAdminAndSaysSoEveryTime(t *testing.T) {
	f := newAuthFixture(t)
	f.Service = New(f.pool, "someone@firm.example", " OID-Carol ")
	f.now = func() time.Time { return noon }
	carol := f.user(t, "carol") // her Microsoft sign-in name is oid-carol
	log := logged(t)

	got := f.effective(t, carol, true)
	d := got.Authorize("settings.manage", Resource{})
	if want := `Allowed: settings.manage via role "admin", through the emergency admin list (IGLU_BOOTSTRAP_ADMIN_UPNS), scope global.`; d.Why != want {
		t.Errorf("Authorize = %q\nwant %q", d.Why, want)
	}
	if d := got.Authorize("users.suspend", Resource{CostCentre: "CC-100"}); !d.Allowed {
		t.Errorf("an inherited permission: %q", d.Why)
	}
	if d := got.Authorize("command_audit.read", Resource{}); d.Allowed {
		t.Errorf("the list gives more than the admin role: %q", d.Why)
	}
	f.effective(t, carol, true)
	if n := strings.Count(log.String(), "IGLU_BOOTSTRAP_ADMIN_UPNS"); n != 2 {
		t.Errorf("%d warnings for 2 uses, want one each:\n%s", n, log)
	}
	if !strings.Contains(log.String(), `"level":"WARN"`) || !strings.Contains(log.String(), carol) {
		t.Errorf("the warning does not name the user: %s", log)
	}
}

func TestTheBootstrapListReachesNobodyElse(t *testing.T) {
	for name, tc := range map[string]struct {
		list      []string
		change    string // SQL run after carol exists
		microsoft bool
	}{
		"someone not on the list":       {[]string{"dave@firm.example"}, "", true},
		"an empty list":                 {nil, "", true},
		"an empty entry":                {[]string{"", " "}, "UPDATE identities SET login = ''", true},
		"a GitHub session":              {[]string{"oid-carol"}, "", false},
		"a disabled Microsoft account":  {[]string{"oid-carol"}, "UPDATE identities SET status = 'disabled'", true},
		"a suspended user":              {[]string{"oid-carol"}, "UPDATE users SET status = 'suspended', suspended_reason = 'manual'", true},
		"a GitHub login that is listed": {[]string{"carol-gh"}, "UPDATE identities SET provider = 'github', login = 'carol-gh'", true},
	} {
		t.Run(name, func(t *testing.T) {
			f := newAuthFixture(t)
			f.Service = New(f.pool, tc.list...)
			carol := f.user(t, "carol")
			if tc.change != "" {
				exec(t, f.pool, tc.change)
			}
			log := logged(t)
			if got := f.effective(t, carol, tc.microsoft); len(got.Grants) != 0 || log.Len() != 0 {
				t.Errorf("holds %d permissions; logged %q", len(got.Grants), log)
			}
		})
	}
}

func TestTheBootstrapListAddsToARealAssignment(t *testing.T) {
	f := newAuthFixture(t)
	f.Service = New(f.pool, "oid-erin")
	erin := f.user(t, "erin")
	f.assign(t, "auditor", "user", erin, everywhere)
	logged(t)
	got := f.effective(t, erin, true)
	for _, p := range []Permission{"audit.read", "settings.manage"} {
		if d := got.Authorize(p, Resource{}); !d.Allowed {
			t.Errorf("%s: %q", p, d.Why)
		}
	}
}

func TestTheBreakGlassUserHoldsTheAdminRole(t *testing.T) {
	f := newAuthFixture(t)
	f.now = func() time.Time { return noon }
	carol := f.user(t, "carol")
	if _, err := f.pool.Exec(t.Context(), "INSERT INTO break_glass (user_id, totp_secret_enc) VALUES ($1, 'x')", carol); err != nil {
		t.Fatal(err)
	}
	d := f.effective(t, carol, true).Authorize("settings.manage", Resource{})
	if want := `Allowed: settings.manage via role "admin", as the break-glass account, scope global.`; d.Why != want {
		t.Errorf("Authorize = %q\nwant %q", d.Why, want)
	}
	if got := f.effective(t, carol, false).Names(); len(got) != 0 {
		t.Errorf("outside an admin session: %v, want nothing", got)
	}
}
