package igloos

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/store"
)

func TestTemplateNotesNameTheUpdateAndTheBlockedGraceEnd(t *testing.T) {
	f := newFixture(t, 20000, 20099)
	at := func(days int) pgtype.Timestamptz {
		return pgtype.Timestamptz{Time: time.Now().AddDate(0, 0, days), Valid: true}
	}
	f.templates(t,
		store.UpsertTemplateParams{ID: "base", Version: "1", Name: "Base", Flavour: "base", Status: "blocked", Vmid: 9000, BuiltAt: at(-30)},
		store.UpsertTemplateParams{ID: "base", Version: "2", Name: "Base", Flavour: "base", Status: "current", Vmid: 9001, BuiltAt: at(-20)},
		store.UpsertTemplateParams{ID: "base", Version: "3", Name: "Base", Flavour: "base", Status: "current", Vmid: 9002, BuiltAt: at(-10)},
		store.UpsertTemplateParams{ID: "base", Version: "4", Name: "Base", Flavour: "base", Status: "deprecated", Vmid: 9003, BuiltAt: at(-1)},
	)
	blocked := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	if _, err := f.pool.Exec(t.Context(), "UPDATE templates SET blocked_at = $1 WHERE version = '1'", blocked); err != nil {
		t.Fatal(err)
	}
	note, err := f.TemplateNotes(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	// Version 4 is newer but deprecated: the update is the newest current one.
	if n := note("base", "1"); n.Update != "3" || !n.BlockedUntil.Equal(blocked.AddDate(0, 0, 14)) {
		t.Errorf("version 1 = %+v, want update 3 and stop 14 days after the block", n)
	}
	if n := note("base", "2"); n.Update != "3" || !n.BlockedUntil.IsZero() {
		t.Errorf("version 2 = %+v, want update 3", n)
	}
	if n := note("base", "4"); n != (TemplateNote{Deprecated: true}) {
		t.Errorf("version 4 = %+v, want deprecated", n)
	}
	for _, v := range []string{"3", "gone"} {
		if n := note("base", v); n != (TemplateNote{}) {
			t.Errorf("version %s = %+v, want nothing", v, n)
		}
	}
}
