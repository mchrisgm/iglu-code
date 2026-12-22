package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"net/netip"
	"slices"
	"strings"

	"github.com/mchrisgm/iglu-code/internal/datasources"
)

// resolverConfig prints the unbound configuration of the data source
// catalogue's internal names, for the igloo resolver (spec §7.4).
func resolverConfig(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	say := func(format string, a ...any) { _, _ = fmt.Fprintf(stderr, format+"\n", a...) }
	flags := flag.NewFlagSet("iglu-admin resolver-config", flag.ContinueOnError)
	flags.SetOutput(stderr)
	forward := flags.String("forward", "", "the internal DNS servers that answer the names, by address, separated by commas")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	var forwards []netip.Addr
	for _, raw := range strings.Split(*forward, ",") {
		a, err := netip.ParseAddr(strings.TrimSpace(raw))
		if err != nil || a.Zone() != "" {
			say("-forward must be the addresses of your internal DNS servers, such as 10.0.0.53")
			return 2
		}
		forwards = append(forwards, a)
	}
	pool, _, code := connect(ctx, getenv, stderr, false)
	if code != 0 {
		return code
	}
	defer pool.Close()
	sources, err := datasources.NewCatalog(pool, nil).List(ctx)
	if err != nil {
		say("%v", err)
		return 1
	}
	_, _ = io.WriteString(stdout, unboundNames(sources, forwards))
	return 0
}

// unboundNames forwards each name an igloo resolves itself: the hosts of
// enabled sources reached directly. HTTPS sources go through the egress proxy
// and drives are mounted by the node, so neither needs a name in an igloo.
func unboundNames(sources []datasources.Source, forwards []netip.Addr) string {
	var names []string
	for _, s := range sources {
		if !s.Enabled || datasources.IsDrive(s.Type) {
			continue
		}
		for _, t := range s.Targets {
			// Checked again here: the name goes into a configuration file.
			if _, err := netip.ParseAddr(t.Host); err != nil && !t.Proxied && datasources.HostName(t.Host) {
				names = append(names, strings.ToLower(t.Host)+".")
			}
		}
	}
	slices.Sort(names)
	var b strings.Builder
	b.WriteString("# The data source catalogue's internal names, from iglu-admin resolver-config.\n# Make it again after the catalogue changes.\n")
	for _, n := range slices.Compact(names) {
		// private-domain lets the name answer with a private address.
		fmt.Fprintf(&b, "server:\n    private-domain: %q\n    domain-insecure: %q\nforward-zone:\n    name: %q\n", n, n, n)
		for _, f := range forwards {
			fmt.Fprintf(&b, "    forward-addr: %s\n", f)
		}
	}
	return b.String()
}
