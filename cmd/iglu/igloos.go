package main

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// quiet drops what the HTTP packages log: the person gets the same in words.
var quiet = log.New(io.Discard, "", 0)

// streamConn is a stream where a net.Conn is asked for.
type streamConn struct{ agentapi.Stream }

func (streamConn) LocalAddr() net.Addr              { return &net.UnixAddr{Name: "iglu"} }
func (streamConn) RemoteAddr() net.Addr             { return &net.UnixAddr{Name: "iglu"} }
func (streamConn) SetDeadline(time.Time) error      { return nil }
func (streamConn) SetReadDeadline(time.Time) error  { return nil }
func (streamConn) SetWriteDeadline(time.Time) error { return nil }

func (a *app) table(header []string, rows [][]string) error {
	w := tabwriter.NewWriter(a.out, 0, 0, 2, ' ', 0)
	if header != nil {
		_, _ = fmt.Fprintln(w, strings.Join(header, "\t"))
	}
	for _, r := range rows {
		_, _ = fmt.Fprintln(w, strings.Join(r, "\t"))
	}
	return w.Flush()
}

func (a *app) account(ctx context.Context) (account, *client, error) {
	c, err := a.client()
	if err != nil {
		return account{}, nil, err
	}
	acc, err := c.account(ctx)
	return acc, c, err
}

func (a *app) list(ctx context.Context, args []string) error {
	if len(args) > 0 {
		return errUsage("ls")
	}
	acc, _, err := a.account(ctx)
	if err != nil {
		return err
	}
	if len(acc.Igloos) == 0 {
		return a.say("You have no igloos.")
	}
	rows := make([][]string, 0, len(acc.Igloos))
	for _, ig := range acc.Igloos {
		names := make([]string, 0, len(ig.Sites))
		for _, s := range ig.Sites {
			names = append(names, s.Name)
		}
		rows = append(rows, []string{ig.Name, ig.Status, strings.Join(names, ", ")})
	}
	return a.table([]string{"NAME", "STATUS", "SITES"}, rows)
}

func (a *app) status(ctx context.Context, args []string) error {
	if len(args) != 1 {
		return errUsage("status IGLOO")
	}
	acc, _, err := a.account(ctx)
	if err != nil {
		return err
	}
	ig, err := acc.igloo(args[0])
	if err != nil {
		return err
	}
	state := ig.Status
	if ig.StatusDetail != "" {
		state += " (" + ig.StatusDetail + ")"
	}
	tunnels := "ports " + strings.Join(ig.Forward.Ports, ", ")
	if !ig.Forward.Allowed {
		tunnels = "not allowed. " + ig.Forward.Reason
	}
	rows := [][]string{{"Name:", ig.Name}, {"Status:", state}, {"Tunnels:", tunnels}}
	for _, s := range ig.Sites {
		rows = append(rows, []string{"Site:", s.Name + ", " + s.State + ", " + s.Address})
	}
	return a.table(nil, rows)
}

func (a *app) sites(ctx context.Context, args []string) error {
	if len(args) > 0 {
		return errUsage("sites")
	}
	acc, _, err := a.account(ctx)
	if err != nil {
		return err
	}
	var rows [][]string
	for _, ig := range acc.Igloos {
		for _, s := range ig.Sites {
			rows = append(rows, []string{s.Name, s.State, ig.Name, s.Address, "http://" + localHost(s.Name, acc.LocalPort)})
		}
	}
	if len(rows) == 0 {
		return a.say("You host no sites. Add one in an igloo's Hosting tab.")
	}
	return a.table([]string{"NAME", "STATE", "IGLOO", "ADDRESS", "WITH IGLU UP"}, rows)
}

func (a *app) hosts(ctx context.Context, args []string) error {
	if len(args) > 0 {
		return errUsage("hosts")
	}
	acc, _, err := a.account(ctx)
	if err != nil {
		return err
	}
	if err := a.say("# For tools that do not know .localhost names; browsers do. iglu only prints these:\n# add them to your hosts file yourself."); err != nil {
		return err
	}
	for _, ig := range acc.Igloos {
		for _, s := range ig.Sites {
			if err := a.say("127.0.0.1 %s.localhost", s.Name); err != nil {
				return err
			}
		}
	}
	return nil
}

func (a *app) open(ctx context.Context, args []string) error {
	if len(args) != 1 {
		return errUsage("open SITE")
	}
	acc, _, err := a.account(ctx)
	if err != nil {
		return err
	}
	for _, ig := range acc.Igloos {
		for _, s := range ig.Sites {
			if !strings.EqualFold(s.Name, args[0]) {
				continue
			}
			if !strings.HasPrefix(s.Address, "https://") && !strings.HasPrefix(s.Address, "http://") {
				return fmt.Errorf("%s has no web address", s.Name)
			}
			if a.browse(s.Address) != nil {
				return a.say("Open %s in your browser.", s.Address)
			}
			return a.say("Opening %s", s.Address)
		}
	}
	return fmt.Errorf("you have no site called %s. iglu sites lists yours", args[0])
}

// startWait is how long start waits for an igloo, and startEvery how often
// it looks.
var startWait, startEvery = 15 * time.Minute, 2 * time.Second

func (a *app) start(ctx context.Context, args []string) error {
	if len(args) != 1 {
		return errUsage("start IGLOO")
	}
	acc, c, err := a.account(ctx)
	if err != nil {
		return err
	}
	ig, err := acc.igloo(args[0])
	if err != nil {
		return err
	}
	if ig.Status == "running" {
		return a.say("%s is running.", ig.Name)
	}
	var now igloo
	if err := c.call(ctx, http.MethodPost, "/api/igloos/"+ig.ID+"/start", http.Header{"Idempotency-Key": {rand.Text()}}, nil, &now); err != nil {
		return err
	}
	said := ""
	for deadline := time.Now().Add(startWait); time.Now().Before(deadline); {
		switch now.Status {
		case "running":
			return a.say("%s is running.", ig.Name)
		case "error", "stopped", "saved", "archived", "quarantined", "deleting":
			return fmt.Errorf("%s did not start: it is %s. %s", ig.Name, now.Status, now.StatusDetail)
		}
		if text := strings.TrimSpace(now.Status + " " + now.StatusDetail); text != said {
			said = text
			if err := a.say("%s is %s…", ig.Name, text); err != nil {
				return err
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(startEvery):
		}
		if acc, err = c.account(ctx); err != nil {
			return err
		}
		if now, err = acc.igloo(ig.ID); err != nil {
			return err
		}
	}
	return errors.New(ig.Name + " is still not running. It goes on starting; iglu status shows when it runs")
}
