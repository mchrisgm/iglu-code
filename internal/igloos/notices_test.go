package igloos

import (
	"context"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/notify"
)

// told returns the owner's notices of one kind, as "title|body|link".
func (f *fixture) told(t *testing.T, kind string) []string {
	t.Helper()
	rows, err := f.pool.Query(context.Background(),
		"SELECT title || '|' || body || '|' || link FROM notifications WHERE kind = $1 AND user_id = $2 ORDER BY created_at",
		kind, f.owner)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		got = append(got, s)
	}
	return got
}

func TestTheOwnerIsToldWhenANewIglooIsReady(t *testing.T) {
	f := newFixture(t, 20000, 20099)
	f.Notices = notify.New(f.pool)
	id := f.built(t, &dialled{})
	got := f.told(t, notify.IglooReady)
	if len(got) != 1 || !strings.HasSuffix(got[0], "|/?igloo="+id.String()) || !strings.Contains(got[0], "is ready") {
		t.Errorf("ready notices %q", got)
	}
}

func TestTheOwnerIsToldWhenAnIglooStopsWithAnError(t *testing.T) {
	ctx := context.Background()
	for name, c := range map[string]struct {
		broken func(f *fixture) pgtype.UUID
		reason string
	}{
		"build": {func(f *fixture) pgtype.UUID {
			id, _, p := f.enrolled(t, &dialled{down: true})
			if _, err := p.Next(ctx); err != nil {
				t.Fatal(err)
			}
			return id
		}, "connection refused"},
		"action": {func(f *fixture) pgtype.UUID {
			d := &dialled{}
			id := f.built(t, d)
			if _, err := f.Stop(ctx, id.String(), audit.Event{}); err != nil {
				t.Fatal(err)
			}
			f.actions.Wait()
			d.down = true
			if _, err := f.Start(ctx, id.String(), audit.Event{}); err != nil {
				t.Fatal(err)
			}
			f.actions.Wait()
			return id
		}, "the agent did not answer"},
		"recovery": {func(f *fixture) pgtype.UUID {
			id := f.igloo(t, "missing", "stopped", 20050, 0)
			if _, err := f.Recover(ctx); err != nil {
				t.Fatal(err)
			}
			return id
		}, "container missing"},
	} {
		f := newFixture(t, 20000, 20099)
		f.Notices = notify.New(f.pool)
		id := c.broken(f)
		got := f.told(t, notify.IglooError)
		if len(got) != 1 || !strings.Contains(got[0], c.reason) || !strings.HasSuffix(got[0], "|/?igloo="+id.String()) {
			t.Errorf("%s: error notices %q", name, got)
		}
	}
}
