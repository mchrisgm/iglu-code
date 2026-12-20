package runtimes

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
)

func TestReportCoversOnlyTheOwnersARoleReaches(t *testing.T) {
	ctx := context.Background()
	pool, err := store.Open(ctx, storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := store.Prepare(ctx, pool); err != nil {
		t.Fatal(err)
	}
	var quant, data string
	if _, err := pool.Exec(ctx, `
		INSERT INTO runtimes (lang, version, status, artifact_ref, sha256, eol_date) VALUES
			('python', '3.12.8', 'current', 'a', repeat('a', 64), NULL), ('python', '3.12.7', 'blocked', 'b', repeat('b', 64), NULL),
			('node', '20.18.1', 'deprecated', 'c', repeat('c', 64), '2026-04-30');
		UPDATE runtimes SET blocked_at = now() WHERE status = 'blocked'`); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO groups (name) VALUES ('Quant') RETURNING id::text`).Scan(&quant); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO groups (name) VALUES ('Data') RETURNING id::text`).Scan(&data); err != nil {
		t.Fatal(err)
	}
	// Ann (cost centre CC1, Quant) has two igloos; Bob (CC2, Data) one; Cy is in no group.
	person := func(name, cc string, groups ...string) {
		var id string
		if err := pool.QueryRow(ctx, `INSERT INTO users (display_name, cost_centre) VALUES ($1, $2) RETURNING id::text`, name, cc).Scan(&id); err != nil {
			t.Fatal(err)
		}
		for _, g := range groups {
			if _, err := pool.Exec(ctx, `INSERT INTO group_members (group_id, user_id) VALUES ($1, $2)`, g, id); err != nil {
				t.Fatal(err)
			}
		}
	}
	person("Ann", "CC1", quant)
	person("Bob", "CC2", data)
	person("Cy", "CC3")
	igloo := func(owner, name string, versions ...string) {
		var id string
		if err := pool.QueryRow(ctx, `INSERT INTO igloos (owner_id, name, template_id, template_version, settings_json)
			SELECT id, $2, 'base', '1', '{}' FROM users WHERE display_name = $1 RETURNING id::text`, owner, name).Scan(&id); err != nil {
			t.Fatal(err)
		}
		for _, v := range versions {
			lang, version, _ := strings.Cut(v, " ")
			if _, err := pool.Exec(ctx, `INSERT INTO igloo_runtimes (igloo_id, lang, version, source) VALUES ($1, $2, $3, 'policy')`, id, lang, version); err != nil {
				t.Fatal(err)
			}
		}
	}
	igloo("Ann", "ann-1", "python 3.12.8", "node 20.18.1")
	igloo("Ann", "ann-2", "python 3.12.7")
	igloo("Bob", "bob-1", "python 3.12.8")
	igloo("Cy", "cy-1", "python 3.12.7")

	s := New(pool)
	describe := func(r Report) (string, string) {
		var by, risk []string
		for _, g := range r.ByGroup {
			by = append(by, fmt.Sprintf("%s %s %s %d", g.GroupName, g.Lang, g.Version, g.Igloos))
		}
		for _, a := range r.AtRisk {
			risk = append(risk, fmt.Sprintf("%s/%s %s %s %s", a.OwnerName, a.IglooName, a.Lang, a.Version, a.Status))
		}
		return strings.Join(by, "; "), strings.Join(risk, "; ")
	}

	all, err := s.Report(ctx, Reach{Everywhere: true})
	if err != nil {
		t.Fatal(err)
	}
	by, risk := describe(all)
	if by != "Data python 3.12.8 1; Quant node 20.18.1 1; Quant python 3.12.7 1; Quant python 3.12.8 1" {
		t.Errorf("by group: %s", by)
	}
	if risk != "Ann/ann-2 python 3.12.7 blocked; Cy/cy-1 python 3.12.7 blocked; Ann/ann-1 node 20.18.1 deprecated" {
		t.Errorf("at risk: %s", risk)
	}

	cc, err := s.Report(ctx, Reach{CostCentres: []string{"CC2"}})
	if err != nil {
		t.Fatal(err)
	}
	if by, risk := describe(cc); by != "Data python 3.12.8 1" || risk != "" {
		t.Errorf("CC2: %s | %s", by, risk)
	}
	grp, err := s.Report(ctx, Reach{Groups: []string{quant}})
	if err != nil {
		t.Fatal(err)
	}
	if _, risk := describe(grp); risk != "Ann/ann-2 python 3.12.7 blocked; Ann/ann-1 node 20.18.1 deprecated" {
		t.Errorf("Quant: %s", risk)
	}
	if none, err := s.Report(ctx, Reach{}); err != nil || len(none.ByGroup)+len(none.AtRisk) != 0 {
		t.Errorf("no reach: %+v, %v", none, err)
	}
}
