package aiproviders

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
)

func providersDB(t *testing.T) *Providers {
	t.Helper()
	ctx := context.Background()
	pool, err := store.Open(ctx, storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := store.Prepare(ctx, pool); err != nil {
		t.Fatal(err)
	}
	return New(pool)
}

func problem(t *testing.T, err error, code, field string) {
	t.Helper()
	var p *Problem
	if !errors.As(err, &p) || p.Code != code || p.Field != field {
		t.Errorf("got %v, want %s on %q", err, code, field)
	}
}

func TestProvidersAreKeptAndChecked(t *testing.T) {
	p := providersDB(t)
	ctx := context.Background()
	d := Draft{Name: " Firm AI gateway ", EgressDomains: []string{"AI.firm.example", "ai.firm.example", "*.gw.firm.example:8443"},
		ExtensionIDs: []string{"Continue.continue"}, ViaGateway: true, Enabled: true, DataTermsURL: "https://intranet.example/ai-terms"}
	got, err := p.Create(ctx, "firm-gateway", d)
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "Firm AI gateway" || !slices.Equal(got.EgressDomains, []string{"ai.firm.example", "*.gw.firm.example:8443"}) ||
		!slices.Equal(got.ExtensionIDs, []string{"continue.continue"}) || !got.ViaGateway || !got.Enabled || got.Version != 1 {
		t.Errorf("stored %+v", got)
	}
	_, err = p.Create(ctx, "other", d)
	problem(t, err, "name_taken", "name")
	_, err = p.Create(ctx, "firm-gateway", Draft{Name: "x", EgressDomains: []string{"x.example"}})
	problem(t, err, "id_taken", "id")
	for _, c := range []struct {
		id    string
		d     Draft
		field string
	}{
		{"usage", Draft{Name: "x", EgressDomains: []string{"x.example"}}, "id"},
		{"Bad_ID", Draft{Name: "x", EgressDomains: []string{"x.example"}}, "id"},
		{"a1", Draft{Name: "", EgressDomains: []string{"x.example"}}, "name"},
		{"a2", Draft{Name: "x"}, "egress_domains"},
		{"a3", Draft{Name: "x", EgressDomains: []string{"https://x.example"}}, "egress_domains"},
		{"a4", Draft{Name: "x", EgressDomains: []string{"x.example"}, ExtensionIDs: []string{"no-dot"}}, "extension_ids"},
		{"a5", Draft{Name: "x", EgressDomains: []string{"x.example"}, DataTermsURL: "http://x.example/terms"}, "data_terms_url"},
	} {
		_, err := p.Create(ctx, c.id, c.d)
		problem(t, err, "invalid", c.field)
	}

	d.Enabled = false
	changed, err := p.Change(ctx, "firm-gateway", 1, d)
	if err != nil || changed.Enabled || changed.Version != 2 {
		t.Fatalf("change: %+v %v", changed, err)
	}
	_, err = p.Change(ctx, "firm-gateway", 1, d)
	problem(t, err, "conflict", "")
	_, err = p.Get(ctx, "nope")
	problem(t, err, "not_found", "")
	list, err := p.List(ctx)
	if err != nil || len(list) != 1 {
		t.Errorf("list %v %v", list, err)
	}
}
