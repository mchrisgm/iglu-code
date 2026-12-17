package roles

import (
	"context"
	"testing"
	"time"
)

func TestASessionThatHoldsRolesGetsTheAdminLimits(t *testing.T) {
	const adminLifetime = 4 * time.Hour
	type limits struct{ lifetime, idle time.Duration }
	general := limits{8 * time.Hour, 30 * time.Minute}
	for name, tc := range map[string]struct {
		setup     func(f *authFixture, user string)
		microsoft bool
		general   limits
		want      limits
	}{
		"an admin": {
			setup:     func(f *authFixture, user string) { f.assign(t, "admin", PrincipalUser, user, `{"type":"global"}`) },
			microsoft: true, general: general, want: limits{adminLifetime, AdminIdle},
		},
		"any role, even a scoped one": {
			setup: func(f *authFixture, user string) {
				f.assign(t, "helpdesk", PrincipalUser, user, `{"type":"cost_centres","values":["CC-100"]}`)
			},
			microsoft: true, general: general, want: limits{adminLifetime, AdminIdle},
		},
		"general limits that are already tighter stay": {
			setup:     func(f *authFixture, user string) { f.assign(t, "admin", PrincipalUser, user, `{"type":"global"}`) },
			microsoft: true, general: limits{2 * time.Hour, 5 * time.Minute}, want: limits{2 * time.Hour, 5 * time.Minute},
		},
		"the same admin signed in with GitHub": {
			setup:     func(f *authFixture, user string) { f.assign(t, "admin", PrincipalUser, user, `{"type":"global"}`) },
			microsoft: false, general: general, want: general,
		},
		"someone with no roles": {
			setup:     func(*authFixture, string) {},
			microsoft: true, general: general, want: general,
		},
		"roles the admin account rule switched off": {
			setup: func(f *authFixture, user string) {
				f.assign(t, "admin", PrincipalUser, user, `{"type":"global"}`)
				f.AccountRule = rule(`^oid-adm-`)
			},
			microsoft: true, general: general, want: general,
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newAuthFixture(t)
			carol := f.user(t, "carol")
			tc.setup(f, carol)
			lifetime, idle, err := f.SessionLimits(context.Background(), carol, tc.microsoft, tc.general.lifetime, tc.general.idle, adminLifetime)
			if err != nil {
				t.Fatal(err)
			}
			if got := (limits{lifetime, idle}); got != tc.want {
				t.Errorf("limits = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestSessionLimitsFailWhenRolesCannotBeRead(t *testing.T) {
	f := newAuthFixture(t)
	if _, _, err := f.SessionLimits(context.Background(), "not-a-user-id", true, time.Hour, time.Minute, time.Hour); err == nil {
		t.Error("no error for a user id that cannot be read")
	}
}
