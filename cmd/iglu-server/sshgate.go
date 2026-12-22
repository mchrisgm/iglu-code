package main

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"net/url"
	"strconv"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/sshgate"
	"github.com/mchrisgm/iglu-code/internal/tunnel"
	"github.com/mchrisgm/iglu-code/internal/workers"
)

// defaultSSHPort is where the SSH gateway listens (spec §2, §26.3).
const defaultSSHPort = 2222

// sshPort reads SSH_GATEWAY_PORT; 0 is no gateway.
func sshPort(raw string) (int, error) {
	switch raw {
	case "":
		return defaultSSHPort, nil
	case "off":
		return 0, nil
	}
	port, err := strconv.ParseUint(raw, 10, 16)
	if err != nil || port == 0 {
		return 0, fmt.Errorf("SSH_GATEWAY_PORT is %q: use a port number such as %d, or off to run without the SSH gateway", raw, defaultSSHPort)
	}
	return int(port), nil
}

// startSSHGateway lets people's own editors into their igloos until ctx ends
// (spec §26.3). It returns where they find it, nil when it does not run, and
// what waits for the connections to be written down once ctx has ended. A
// port that is taken leaves the rest of Iglu running.
func startSSHGateway(ctx context.Context, cfg config, pool *pgxpool.Pool, tunnels *tunnel.Service, records *igloos.Service, log *audit.Log, monitor *workers.Monitor) (*sshgate.Address, func(), error) {
	none := func() {}
	if cfg.sshPort == 0 || tunnels == nil {
		return nil, none, nil
	}
	seed, err := log.ServerKey(ctx, "ssh_gateway.host_key")
	if err != nil {
		return nil, none, fmt.Errorf("the SSH gateway's host key: %w", err)
	}
	host, err := sshgate.HostKey(seed)
	if err != nil {
		return nil, none, err
	}
	base, err := url.Parse(cfg.baseURL)
	if err != nil {
		return nil, none, err
	}
	addr := ":" + strconv.Itoa(cfg.sshPort)
	if cfg.mock { // made-up people, so nobody else's computer
		addr = "127.0.0.1" + addr
	}
	ln, err := net.Listen("tcp", addr) //nolint:gosec,noctx // G102: spec §2 puts the gateway on the LAN; Serve closes it
	if err != nil {
		slog.Error("the SSH gateway did not start", "event", "ssh.listen_failed", "addr", addr, "error", err.Error())
		return nil, none, nil
	}
	slog.Info("listening for SSH", "event", "ssh.listening", "addr", ln.Addr().String())
	var dialer net.Dialer
	gate := &sshgate.Gateway{Keys: sshgate.NewKeys(pool), Host: host, Tunnels: tunnels, Agent: records.SSHSession,
		Dial: func(ctx context.Context, addr netip.AddrPort) (net.Conn, error) {
			return dialer.DialContext(ctx, "tcp", addr.String())
		},
		Record: func(ctx context.Context, e audit.Event) {
			if err := log.Write(ctx, e); err != nil {
				slog.ErrorContext(ctx, "an SSH connection was not audited", "event", "audit.write_failed", "action", e.Action, "error", err.Error())
			}
		}}
	if cfg.mock {
		mock := &sshgate.Mock{}
		gate.Agent, gate.Dial = mock.Session, mock.Dial
	}
	monitor.Up("ssh-gateway", true)
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := gate.Serve(ctx, ln); err != nil {
			monitor.Up("ssh-gateway", false)
			slog.Error("the SSH gateway stopped", "event", "ssh.stopped", "error", err.Error())
		}
	}()
	return &sshgate.Address{Host: base.Hostname(), Port: cfg.sshPort, Key: host.PublicKey()}, func() { <-done }, nil
}
