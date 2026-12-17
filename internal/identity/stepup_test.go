package identity

import (
	"context"
	"testing"
	"time"
)

func TestASessionRemembersWhenThePersonLastAuthenticated(t *testing.T) {
	for name, tc := range map[string]struct{ said, want time.Time }{
		"two hours before sign-in, through single sign-on": {start.Add(-2 * time.Hour), start.Add(-2 * time.Hour)},
		"the provider did not say":                         {time.Time{}, time.Time{}},
		"a time in the future counts as now at most":       {start.Add(time.Hour), start},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			p := alice
			p.AuthenticatedAt = tc.said
			got, err := f.Session(context.Background(), f.signIn(t, p))
			if err != nil {
				t.Fatal(err)
			}
			if !got.AuthenticatedAt.Equal(tc.want) {
				t.Errorf("AuthenticatedAt = %v, want %v", got.AuthenticatedAt, tc.want)
			}
			// "Did not say" is stored as no value, not as a date long ago.
			if stored := f.count(t, "sessions WHERE authenticated_at IS NOT NULL"); (stored == 1) != !tc.want.IsZero() {
				t.Errorf("%d sessions store a time, want %v", stored, !tc.want.IsZero())
			}
		})
	}
}
