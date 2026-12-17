package identity

import (
	"context"
	"errors"
	"testing"
	"time"
)

const (
	adminLifetime = 4 * time.Hour
	adminIdle     = 15 * time.Minute
)

// strictMicrosoft gives Microsoft sessions the admin limits, as the server
// does for a person who holds roles, and records what it was asked.
func (f *fixture) strictMicrosoft(asked *[]string) {
	f.Limits = func(_ context.Context, userID string, p Provider) (time.Duration, time.Duration, error) {
		if asked != nil {
			*asked = append(*asked, userID+" "+string(p))
		}
		if p == Microsoft {
			return adminLifetime, adminIdle, nil
		}
		return lifetime, idle, nil
	}
}

func TestASessionWithTighterLimitsEndsAfterItsOwnIdleTimeout(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	var asked []string
	f.strictMicrosoft(&asked)
	token := f.signIn(t, alice)

	f.now = f.now.Add(adminIdle - time.Minute)
	got, err := f.Session(ctx, token)
	if err != nil {
		t.Fatalf("active session: %v", err)
	}
	if want := got.UserID + " microsoft"; len(asked) != 1 || asked[0] != want {
		t.Errorf("limits asked for %q, want %q", asked, want)
	}
	f.now = f.now.Add(adminIdle + time.Second) // well inside the general 30 minutes
	if _, err := f.Session(ctx, token); !errors.Is(err, ErrNoSession) {
		t.Errorf("idle session: err = %v, want ErrNoSession", err)
	}
	if n := f.count(t, "sessions"); n != 0 {
		t.Errorf("an ended session was left in the table")
	}
}

func TestASessionWithTighterLimitsEndsAtItsOwnLifetimeEvenWhenActive(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	token := f.signIn(t, alice) // stored to end after the general 8 hours
	f.strictMicrosoft(nil)      // the limits tighten after sign-in, as when a role is given
	for f.now.Sub(start) < adminLifetime-adminIdle {
		f.now = f.now.Add(adminIdle / 2)
		if _, err := f.Session(ctx, token); err != nil {
			t.Fatalf("active session at %v: %v", f.now.Sub(start), err)
		}
	}
	f.now = start.Add(adminLifetime - time.Minute)
	if _, err := f.Session(ctx, token); err != nil {
		t.Fatalf("a minute before its lifetime: %v", err)
	}
	f.now = start.Add(adminLifetime + time.Second) // not idle: used two minutes ago
	if _, err := f.Session(ctx, token); !errors.Is(err, ErrNoSession) {
		t.Errorf("session past its lifetime: err = %v, want ErrNoSession", err)
	}
}

func TestTighterLimitsForOneProviderLeaveTheOtherAlone(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.strictMicrosoft(nil)
	token := f.signIn(t, bob) // GitHub
	f.now = f.now.Add(adminIdle + time.Minute)
	if _, err := f.Session(ctx, token); err != nil {
		t.Errorf("GitHub session: %v", err)
	}
}

func TestASessionIsNotJudgedWhenItsLimitsCannotBeRead(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	token := f.signIn(t, alice)
	boom := errors.New("boom")
	f.Limits = func(context.Context, string, Provider) (time.Duration, time.Duration, error) { return 0, 0, boom }
	if _, err := f.Session(ctx, token); !errors.Is(err, boom) {
		t.Errorf("err = %v, want the limits error", err)
	}
	if _, err := f.Sessions(ctx, token); !errors.Is(err, boom) {
		t.Errorf("Sessions err = %v, want the limits error", err)
	}
	if n := f.count(t, "sessions"); n != 1 {
		t.Errorf("%d sessions, want the session kept", n)
	}
}

func TestSessionsListsEachSessionByItsOwnLimits(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.strictMicrosoft(nil)
	old := f.signIn(t, alice) // Microsoft, goes idle below
	user, err := f.Session(ctx, old)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Link(ctx, user.UserID, aliceGitHub); err != nil {
		t.Fatal(err)
	}
	gitHub := f.signIn(t, aliceGitHub)
	f.now = f.now.Add(adminIdle + time.Minute)
	current := f.signIn(t, alice)

	got, err := f.Sessions(ctx, current)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("sessions = %+v, want the current one and the GitHub one", got)
	}
	if !got[0].Current || !got[0].ExpiresAt.Equal(f.now.Add(adminLifetime)) {
		t.Errorf("current = %+v, want it to end %v after sign-in", got[0], adminLifetime)
	}
	if got[1].AuthProvider != GitHub || !got[1].ExpiresAt.Equal(start.Add(lifetime)) {
		t.Errorf("second = %+v, want the GitHub session with the general lifetime", got[1])
	}
	_ = gitHub
}
