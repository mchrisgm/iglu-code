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
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/mchrisgm/iglu-code/internal/hostd"
	"github.com/mchrisgm/iglu-code/internal/release"
)

// version is this program's, as an update compares it (spec §15.4).
var version = release.Version()

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stdout, nil))) // journald keeps stdout
	if asked, err := release.RestoreIfAsked(ctx, os.Args); asked {
		if err != nil {
			slog.Error("the iglu-hostd from before the update could not be put back", "error", err.Error())
			os.Exit(1)
		}
		return
	}
	if err := run(ctx, os.Args[1:], os.Stdout, os.Stderr); err != nil {
		slog.Error("iglu-hostd stopped", "error", err.Error())
		os.Exit(1)
	}
}

// errUpdated ends an iglu-hostd that has replaced itself. It is an error
// because its systemd unit starts it again only after one.
var errUpdated = errors.New("a new iglu-hostd is in place; it starts now")

func run(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("iglu-hostd", flag.ContinueOnError)
	fs.SetOutput(stderr)
	listen := fs.String("listen", "", "the node's management address and port, such as 10.0.10.11:8790")
	ca := fs.String("ca", "/etc/iglu-hostd/ca.crt", "the CA that signed Iglu's client certificate")
	cert := fs.String("cert", "/etc/iglu-hostd/hostd.crt", "this node's certificate")
	key := fs.String("key", "/etc/iglu-hostd/hostd.key", "this node's private key")
	creds := fs.String("creds", "/run/iglu-hostd/creds", "the tmpfs folder for mount credentials")
	printVersion := fs.Bool("version", false, "print the version and stop")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *printVersion {
		_, err := fmt.Fprintln(stdout, version)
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
	program, err := os.Executable()
	if err != nil {
		return err
	}
	ctx, leave := context.WithCancelCause(ctx)
	defer leave(nil)
	srv := &hostd.Server{Creds: *creds, MountInfo: "/proc/self/mountinfo", Run: hostd.Exec, Output: hostd.Output, Look: hostd.Look, Probe: hostd.Statfs,
		Addr: addr.String(), Leave: func() { leave(errUpdated) },
		Update: release.Program{Name: release.Hostd, Version: version, Path: program, Key: release.Key, Units: release.SystemdUnits, Run: release.Exec}}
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
	if errors.Is(context.Cause(ctx), errUpdated) {
		return errUpdated
	}
	return nil
}
