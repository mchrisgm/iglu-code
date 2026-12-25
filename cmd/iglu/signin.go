package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"golang.org/x/oauth2"

	"github.com/mchrisgm/iglu-code/internal/cliapi"
)

// signIn is what the computer keeps between commands: one sign-in, in a file
// that only its person can read. Signing out leaves the address.
//
// shortcut: the tokens are in a file, as git's and ssh's are, and not in the
// system's keychain; use that when people keep disks unencrypted.
type signIn struct {
	Server        string    `json:"server"`
	Access        string    `json:"access_token,omitempty"`
	Refresh       string    `json:"refresh_token,omitempty"`
	Expires       time.Time `json:"expires_at,omitzero"`
	ServerVersion string    `json:"server_version,omitempty"`
}

var (
	errSignedOut = errors.New("this computer is not signed in. Run iglu login")
	errEnded     = errors.New("this computer's sign-in has ended. Run iglu login")
)

func (a *app) file() string { return filepath.Join(a.dir, "sign-in.json") }

// load reads the sign-in; without one it is empty.
func (a *app) load() (signIn, error) {
	var s signIn
	b, err := os.ReadFile(a.file())
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err == nil {
		err = json.Unmarshal(b, &s)
	}
	if err != nil {
		return signIn{}, fmt.Errorf("the sign-in in %s cannot be read: %w", a.file(), err)
	}
	return s, nil
}

// locked runs f while no other iglu command of this person changes the
// sign-in. Two that renewed it at once would look like a stolen token to the
// server. f gets the sign-in as it is now, and save, which has shown that it
// can write before f spends anything.
func (a *app) locked(f func(now signIn, save func(signIn) error) error) error {
	if err := os.MkdirAll(a.dir, 0o700); err != nil {
		return err
	}
	l, err := os.OpenFile(filepath.Join(a.dir, "lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = l.Close() }() // which unlocks it
	if err := lock(l); err != nil {
		return fmt.Errorf("lock %s: %w", l.Name(), err)
	}
	now, err := a.load()
	if err != nil {
		now = signIn{} // signing in again repairs the file
	}
	tmp, err := os.CreateTemp(a.dir, "sign-in-*") // 0600
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	defer func() { _ = tmp.Close() }()
	return f(now, func(s signIn) error {
		if err := json.NewEncoder(tmp).Encode(s); err != nil { //nolint:gosec // G117: the file is there to keep it, for its owner alone
			return err
		}
		if err := tmp.Close(); err != nil {
			return err
		}
		err := os.Rename(tmp.Name(), a.file())
		for range 20 { // Windows refuses while another iglu command reads the file
			if err == nil {
				break
			}
			time.Sleep(50 * time.Millisecond)
			err = os.Rename(tmp.Name(), a.file())
		}
		return err
	})
}

// serverAddress reads the address a person gives. Tokens go there, so it is
// https unless it is this computer.
func serverAddress(given string) (string, error) {
	if !strings.Contains(given, "://") {
		given = "https://" + given
	}
	u, err := url.Parse(given)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return "", fmt.Errorf("%q is not an address. Give the one you open in the browser, such as https://iglu.example.com", given)
	}
	host := u.Hostname()
	if ip := net.ParseIP(host); u.Scheme == "http" && host != "localhost" && !strings.HasSuffix(host, ".localhost") && !ip.IsLoopback() {
		return "", fmt.Errorf("%s would send your sign-in unencrypted. Use https://%s", given, u.Host)
	}
	return u.Scheme + "://" + u.Host, nil
}

func (a *app) login(ctx context.Context, args []string) error {
	flags := a.flags("login")
	quiet := flags.Bool("no-browser", false, "do not open the browser")
	assistant := flags.Bool("mcp", false, "let AI assistants on this computer use Iglu, with iglu mcp")
	if err := flags.Parse(args); err != nil {
		return err
	}
	old, _ := a.load()
	server := old.Server
	switch {
	case flags.NArg() == 1:
		var err error
		if server, err = serverAddress(flags.Arg(0)); err != nil {
			return err
		}
	case flags.NArg() > 1 || server == "":
		return errUsage("login [--no-browser] [--mcp] ADDRESS\nADDRESS is the one you open Iglu with in the browser, such as https://iglu.example.com")
	}
	scopes := cliapi.Scopes
	if *assistant {
		scopes = append(slices.Clone(scopes), cliapi.ScopeMCP, cliapi.ScopeMCPWork)
	}
	config := oauth2.Config{ClientID: cliapi.ClientID, Scopes: scopes, Endpoint: oauth2.Endpoint{
		DeviceAuthURL: server + "/api/device/code", TokenURL: server + "/api/device/token", AuthStyle: oauth2.AuthStyleInParams}}
	ctx = context.WithValue(ctx, oauth2.HTTPClient, a.http())
	machine, _ := os.Hostname() // the page then shows only the address and system
	about := []oauth2.AuthCodeOption{oauth2.SetAuthURLParam("machine", machine), oauth2.SetAuthURLParam("os", runtime.GOOS), oauth2.SetAuthURLParam("client_version", a.version)}
	d, err := config.DeviceAuth(ctx, about...)
	if no, ok := errors.AsType[*oauth2.RetrieveError](err); ok && no.ErrorCode == "invalid_scope" && *assistant {
		config.Scopes = append(slices.Clone(cliapi.Scopes), cliapi.ScopeMCP) // a server that is older than the other
		d, err = config.DeviceAuth(ctx, about...)
	}
	if err != nil {
		return oauthFailure(server, err)
	}
	if err := a.say("Open %s and check that it shows this code:\n\n    %s\n\nWaiting for you to approve it…", d.VerificationURI, d.UserCode); err != nil {
		return err
	}
	if !*quiet && strings.HasPrefix(d.VerificationURIComplete, server+"/") {
		_ = a.browse(d.VerificationURIComplete) // the address is on the screen too
	}
	t, err := config.DeviceAccessToken(ctx, d)
	if err != nil {
		return oauthFailure(server, err)
	}
	fresh := signIn{Server: server, Access: t.AccessToken, Refresh: t.RefreshToken, Expires: t.Expiry}
	fresh.ServerVersion, _ = t.Extra("server_version").(string)
	if err := a.locked(func(now signIn, save func(signIn) error) error {
		if err := save(fresh); err != nil {
			return err
		}
		a.revoke(ctx, now) // the one this replaces
		return nil
	}); err != nil {
		return err
	}
	a.oldVersion()
	if err := a.say("This computer is signed in to %s. Run iglu ls to see your igloos.", server); err != nil || !*assistant {
		return err
	}
	return a.setUp(ctx)
}

// oauthFailure puts a refusal of the sign-in into words.
func oauthFailure(server string, err error) error {
	r, ok := errors.AsType[*oauth2.RetrieveError](err)
	switch {
	case !ok && errors.Is(err, context.DeadlineExceeded):
		return errors.New("the code has expired. Run iglu login again")
	case !ok:
		return unreachable(server, err)
	case r.ErrorCode == "access_denied":
		return errors.New("the sign-in was refused in the browser")
	case r.ErrorCode == "expired_token":
		return errors.New("the code has expired. Run iglu login again")
	case r.ErrorDescription != "":
		return errors.New(r.ErrorDescription)
	}
	return fmt.Errorf("%s did not answer as Iglu does (%s). Check the address", server, r.Response.Status)
}

func (a *app) logout(ctx context.Context, args []string) error {
	if len(args) > 0 {
		return errUsage("logout")
	}
	var told bool
	err := a.locked(func(now signIn, save func(signIn) error) error {
		if now.Refresh == "" {
			return errSignedOut
		}
		told = a.revoke(ctx, now)
		return save(signIn{Server: now.Server})
	})
	if err != nil {
		return err
	}
	if !told {
		return errors.New("signed out here, but Iglu could not be told. Sign this computer out on your Profile page too")
	}
	return a.say("This computer is signed out.")
}

// revoke ends a sign-in on the server, and says whether it is ended there.
func (a *app) revoke(ctx context.Context, s signIn) bool {
	if s.Refresh == "" {
		return true
	}
	resp, err := a.form(ctx, s.Server+"/api/device/revoke", url.Values{"token": {s.Refresh}})
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	return resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusNoContent
}

func (a *app) form(ctx context.Context, to string, fields url.Values) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, to, strings.NewReader(fields.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return a.http().Do(req)
}

func (a *app) http() *http.Client {
	return &http.Client{Timeout: requestWait, Transport: named("iglu/" + a.version)}
}

// named says in every request which command and version sends it.
type named string

func (n named) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.Header.Set("User-Agent", string(n))
	return http.DefaultTransport.RoundTrip(req)
}

func (a *app) flags(name string) *flag.FlagSet {
	f := flag.NewFlagSet("iglu "+name, flag.ContinueOnError)
	f.SetOutput(a.err)
	return f
}
