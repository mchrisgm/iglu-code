package api

import (
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
)

// barrier_check is part of authorising an action on another person (spec
// §5.9): a function that asks whose part of the organisation they are in,
// which every such permission check does, also asks about barriers.
func TestEveryCheckOnAnotherPersonAlsoChecksBarriers(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	set := token.NewFileSet()
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(set, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range f.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok {
				continue
			}
			calls := map[string]bool{}
			ast.Inspect(fn, func(n ast.Node) bool {
				if sel, ok := n.(*ast.SelectorExpr); ok {
					calls[sel.Sel.Name] = true
				}
				return true
			})
			if calls["ResourceOf"] && !calls["barrierStop"] && !calls["barrierBetween"] && !calls["barred"] {
				t.Errorf("%s: %s authorises an action on another person without a barrier check", name, fn.Name.Name)
			}
		}
	}
}

// An admin across a barrier may not read what is another person's, but may
// still take access away.
func TestAdminRoutesOnAPersonStopAtABarrier(t *testing.T) {
	s, pool := authServer(t)
	ctx := t.Context()
	carol := signIn(t, s, "microsoft", "carol") // admin
	signIn(t, s, "microsoft", "pete")
	research, trading := twoGroups(t, pool)
	carolID, peteID := userID(t, pool, "Carol Clark"), userID(t, pool, "Pete Park")
	s.igloos = igloos.New(pool, proxmox.NewFake(9000), s.audit, nil, 20000, 29999)
	if _, err := pool.Exec(ctx, `INSERT INTO group_members (group_id, user_id) VALUES ($1, $2), ($3, $4)`, research, carolID, trading, peteID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `WITH b AS (INSERT INTO barriers (name, mode, enabled) VALUES ('Wall', 'block', true) RETURNING id)
		INSERT INTO barrier_sides (barrier_id, group_id, side) SELECT id, $1::uuid, 'a' FROM b UNION ALL SELECT id, $2::uuid, 'b' FROM b`, research, trading); err != nil {
		t.Fatal(err)
	}
	if rec := send(s, http.MethodGet, "/api/admin/overrides/"+peteID, "", carol); rec.Code != http.StatusNotFound {
		t.Errorf("reading across a barrier = %d %s", rec.Code, rec.Body)
	}
	var stops int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM barrier_events WHERE actor_id = $1 AND other_id = $2`, carolID, peteID).Scan(&stops); err != nil || stops != 1 {
		t.Errorf("stopped attempts = %d, %v", stops, err)
	}
	if rec := send(s, http.MethodPost, "/api/admin/users/"+peteID+"/signout", "", carol); rec.Code/100 != 2 {
		t.Errorf("signing out across a barrier = %d %s", rec.Code, rec.Body)
	}
}
