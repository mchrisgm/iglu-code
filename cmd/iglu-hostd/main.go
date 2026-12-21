// Command iglu-hostd is the helper on each Proxmox node (spec §8.5). It
// listens on the node's management address only, with mutual TLS, and
// serves Iglu a fixed set of actions. scripts/install-hostd.sh makes its
// certificates and systemd unit, which starts it as root, for example:
//
//	iglu-hostd -listen 10.0.10.11:8790
package main

import (
	"context"
	"errors"
	"flag"
	"io"
	"log/slog"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/mchrisgm/iglu-code/internal/hostd"
)

// version is set at build time (-ldflags "-X main.version=…").
var version = "dev"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stdout, nil))) // journald keeps stdout
	if err := run(ctx, os.Args[1:], os.Stderr); err != nil {
		slog.Error("iglu-hostd stopped", "error", err.Error())
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, stderr io.Writer) error {
	fs := flag.NewFlagSet("iglu-hostd", flag.ContinueOnError)
	fs.SetOutput(stderr)
	listen := fs.String("listen", "", "the node's management address and port, such as 10.0.10.11:8790")
	ca := fs.String("ca", "/etc/iglu-hostd/ca.crt", "the CA that signed Iglu's client certificate")
	cert := fs.String("cert", "/etc/iglu-hostd/hostd.crt", "this node's certificate")
	key := fs.String("key", "/etc/iglu-hostd/hostd.key", "this node's private key")
	creds := fs.String("creds", "/run/iglu-hostd/creds", "the tmpfs folder for mount credentials")
	if err := fs.Parse(args); err != nil {
		return err
	}
	addr, err := netip.ParseAddrPort(*listen)
	if err != nil || addr.Addr().IsUnspecified() {
		// A wildcard would also listen on the igloo bridge.
		return errors.New("-listen must be the node's management IP address and port, never a wildcard")
	}
	tlsConf, err := hostd.TLSConfig(*ca, *cert, *key)
	if err != nil {
		return err
	}
	srv := &hostd.Server{Creds: *creds, MountInfo: "/proc/self/mountinfo", Run: hostd.Exec, Output: hostd.Output, Probe: hostd.Statfs}
	hs := &http.Server{
		Addr: addr.String(), Handler: srv.Handler(), TLSConfig: tlsConf,
		ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second,
	}
	go func() {
		<-ctx.Done()
		shut, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_ = hs.Shutdown(shut)
	}()
	slog.Info("iglu-hostd is serving", "addr", hs.Addr, "version", version)
	if err := hs.ListenAndServeTLS("", ""); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
