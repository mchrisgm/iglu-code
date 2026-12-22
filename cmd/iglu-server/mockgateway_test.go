package main

import (
	"context"
	"net/netip"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/datasources"
)

func TestMockConnectionTestsPassForTheSeedSourcesAndFailElsewhere(t *testing.T) {
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	gateway, err := newMockGateway(ctx)
	if err != nil {
		t.Fatal(err)
	}
	catalog := datasources.NewCatalog(nil, func() []netip.Prefix { return []netip.Prefix{netip.MustParsePrefix("10.20.0.0/16")} })
	catalog.Gateway = gateway.use
	prober := catalog.Prober(nil)

	check := func(src datasources.Source, want bool) {
		t.Helper()
		results := prober.Test(ctx, src)
		if src.Type == "postgres" || src.Type == "http_api" || src.Type == "s3" {
			results = append(results, prober.SignIn(ctx, src, datasources.Issue{Username: "u", Password: "p", Token: "t"}))
		}
		for _, r := range results {
			if r.OK != want {
				t.Errorf("%s %s: ok = %v (%s), want %v", src.Slug, r.Check, r.OK, r.Detail, want)
			}
		}
	}
	for _, s := range mockSources {
		c := s.d.Config
		target := datasources.Target{Port: c.Port}
		switch s.d.Type {
		case "smb":
			target = datasources.Target{Host: "files.firm.example", Port: 445}
		case "nfs":
			target = datasources.Target{Host: c.Server, Port: 2049}
		case "s3":
			target = datasources.Target{Host: "minio.firm.example", Port: 9000}
		case "http_api":
			target = datasources.Target{Host: "api.marketdata.example", Port: 443, Proxied: true}
		default:
			target.Host = c.Host
		}
		src := datasources.Source{Slug: s.slug, Type: s.d.Type, Config: c, Targets: []datasources.Target{target}}
		check(src, true)
		src.Targets = []datasources.Target{{Host: "elsewhere.firm.example", Port: target.Port}}
		check(src, false)
	}
	// The gateway does not open the data networks' guard.
	catalog.Allowed = func() []netip.Prefix { return nil }
	prober = catalog.Prober(nil)
	check(datasources.Source{Slug: "outside", Type: "nfs", Targets: []datasources.Target{{Host: "nfs.firm.example", Port: 2049}}}, false)
}
