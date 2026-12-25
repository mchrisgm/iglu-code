package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/netip"
	"strings"

	"github.com/mchrisgm/iglu-code/deploy"
	"github.com/mchrisgm/iglu-code/internal/settings"
)

// The SNAT rule of deploy/igloo-gateway.nft, as it is written there.
const snatRule = `ip saddr 10.77.0.0/22 oifname != { "vmbr1", "fwbr*" } snat ip to 10.0.5.30` + "\n"

// gatewayConfig prints the gateway's nftables rules with source address
// translation as the settings have it (spec §8.7). Iglu pushes nothing to the
// gateway: an admin installs the file there.
func gatewayConfig(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	say := func(format string, a ...any) { _, _ = fmt.Fprintf(stderr, format+"\n", a...) }
	flags := flag.NewFlagSet("iglu-admin gateway-config", flag.ContinueOnError)
	flags.SetOutput(stderr)
	if err := flags.Parse(args); err != nil {
		return 2
	}
	pool, _, code := connect(ctx, getenv, stderr, false)
	if code != 0 {
		return code
	}
	defer pool.Close()
	config := settings.New(pool)
	translate, address := true, ""
	err := config.Load(ctx)
	if err == nil {
		err = errors.Join(config.Decode("network.snat_per_igloo", &translate), config.Decode("network.egress_snat_ip", &address))
	}
	if err != nil {
		say("%v", err)
		return 1
	}
	out, err := gatewayRules(deploy.GatewayNFT, translate, address)
	if err != nil {
		say("%v", err)
		return 2
	}
	_, _ = io.WriteString(stdout, out)
	return 0
}

// gatewayRules is the nft file with the SNAT rule to address, or without it
// when the igloo subnet is routed.
func gatewayRules(nft string, translate bool, address string) (string, error) {
	if !strings.Contains(nft, snatRule) {
		return "", errors.New("igloo-gateway.nft has no SNAT rule to set")
	}
	if !translate {
		return strings.Replace(nft, snatRule, "# Not translated (network.snat_per_igloo is off): route 10.77.0.0/22 to this\n\t\t# gateway in your network, and services see each igloo's address.\n", 1), nil
	}
	// Parsed again here: the address goes into a configuration file.
	ip, err := netip.ParseAddr(address)
	if err != nil || !ip.Is4() {
		return "", errors.New("set the Gateway's address towards your services (network.egress_snat_ip, IGLU_EGRESS_SNAT_IP) first")
	}
	return strings.Replace(nft, snatRule, strings.Replace(snatRule, "10.0.5.30", ip.String(), 1), 1), nil
}
