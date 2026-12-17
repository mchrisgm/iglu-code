package identity

import (
	"context"
	"errors"
	"strings"
	"testing"
)

var maya = Profile{Provider: Microsoft, Subject: "oid-maya", Login: "maya@firm.example", DisplayName: "Maya Moore"}

func withDirectory(p Profile, d Directory) Profile {
	p.Directory = &d
	return p
}

// stored is what the users table holds about a person's place in the firm.
type stored struct {
	Department, JobTitle, CostCentre, Manager string // Manager is a user id; all empty when NULL
}

func (f *fixture) directoryOf(t *testing.T, p Profile) stored {
	t.Helper()
	var s stored
	err := f.pool.QueryRow(context.Background(), `
		SELECT coalesce(u.department, ''), coalesce(u.job_title, ''), coalesce(u.cost_centre, ''), coalesce(u.manager_user_id::text, '')
		FROM users u JOIN identities i ON i.user_id = u.id WHERE i.provider = $1 AND i.subject = $2`,
		string(p.Provider), p.Subject).Scan(&s.Department, &s.JobTitle, &s.CostCentre, &s.Manager)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

var research = Directory{Department: "Research", JobTitle: "Developer", CostCentre: "CC-100", ManagerSubject: "oid-maya"}

func TestSignInStoresWhatTheDirectorySays(t *testing.T) {
	f := newFixture(t)
	mayasUser := f.userOf(t, f.signIn(t, maya))
	f.signIn(t, withDirectory(alice, research))
	want := stored{Department: "Research", JobTitle: "Developer", CostCentre: "CC-100", Manager: mayasUser}
	if got := f.directoryOf(t, alice); got != want {
		t.Fatalf("stored %+v, want %+v", got, want)
	}

	// Moved teams; the directory no longer names a cost centre or a manager.
	f.signIn(t, withDirectory(alice, Directory{Department: " Trading ", JobTitle: strings.Repeat("é", 300)}))
	got := f.directoryOf(t, alice)
	if got.Department != "Trading" || got.CostCentre != "" || got.Manager != "" {
		t.Fatalf("stored %+v, want Trading with no cost centre or manager", got)
	}
	if n := len([]rune(got.JobTitle)); n != directoryValueMax {
		t.Fatalf("job title is %d characters, want it cut to %d", n, directoryValueMax)
	}
}

func TestAManagerIsLinkedOnceTheyHaveSignedIn(t *testing.T) {
	f := newFixture(t)
	f.signIn(t, withDirectory(withToken(alice, "rt-1"), research))
	if got := f.directoryOf(t, alice); got.Manager != "" || got.Department != "Research" {
		t.Fatalf("stored %+v, want no manager while Maya has no Iglu user", got)
	}
	mayasUser := f.userOf(t, f.signIn(t, maya))
	f.now = start.Add(interval)
	f.refresh(t, map[Provider]Refresher{Microsoft: &fakeProvider{next: "rt-2", directory: &research}})
	if got := f.directoryOf(t, alice); got.Manager != mayasUser {
		t.Fatalf("manager = %q after a refresh, want Maya %q", got.Manager, mayasUser)
	}
}

func TestNobodyIsTheirOwnManager(t *testing.T) {
	f := newFixture(t)
	f.signIn(t, withDirectory(alice, Directory{Department: "Research", ManagerSubject: alice.Subject}))
	if got := f.directoryOf(t, alice); got.Manager != "" || got.Department != "Research" {
		t.Fatalf("stored %+v, want the department and no manager", got)
	}
}

func TestAProviderWithoutADirectoryLeavesTheAttributesAlone(t *testing.T) {
	f := newFixture(t)
	session, err := f.Session(context.Background(), f.signIn(t, withDirectory(alice, research)))
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Link(context.Background(), session.UserID, withToken(octo, "ghr-1")); err != nil {
		t.Fatal(err)
	}
	f.signIn(t, octo)
	f.now = start.Add(interval)
	f.refresh(t, map[Provider]Refresher{GitHub: &fakeProvider{next: "ghr-2"}})
	if got := f.directoryOf(t, alice); got.Department != "Research" || got.CostCentre != "CC-100" {
		t.Fatalf("stored %+v after GitHub sign-in and refresh, want the Microsoft attributes kept", got)
	}
}

func TestRefreshUpdatesTheAttributesAndAnOutageKeepsThem(t *testing.T) {
	f := newFixture(t)
	f.signIn(t, withDirectory(withToken(alice, "rt-1"), research))
	microsoft := &fakeProvider{next: "rt-2", directory: &Directory{Department: "Trading"}}
	f.now = start.Add(interval)
	f.refresh(t, map[Provider]Refresher{Microsoft: microsoft})
	if got := f.directoryOf(t, alice); got != (stored{Department: "Trading"}) {
		t.Fatalf("after a refresh: %+v, want only Trading", got)
	}
	microsoft.err, microsoft.directory = errors.New("entra: profile: status 503"), nil
	f.now = f.now.Add(interval)
	f.refresh(t, map[Provider]Refresher{Microsoft: microsoft})
	if got := f.directoryOf(t, alice); got.Department != "Trading" {
		t.Fatalf("after an outage: %+v, want Trading kept", got)
	}
}
