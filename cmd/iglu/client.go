package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/mchrisgm/iglu-code/internal/cliapi"
)

const (
	// requestWait is how long the server may take to answer.
	requestWait = 30 * time.Second
	// spare is how much life an access token must have left to be used.
	spare = 5 * time.Minute
)

// client talks to the server with this computer's sign-in.
type client struct {
	app    *app
	server string
	mu     sync.Mutex
	held   signIn
}

func (a *app) client() (*client, error) {
	s, err := a.load()
	if err == nil && s.Refresh == "" {
		err = errSignedOut
	}
	return &client{app: a, server: s.Server, held: s}, err
}

// token is an access token with more than left to live that is not stale,
// which is one the server refused; it renews the sign-in if it has to.
func (c *client) token(ctx context.Context, left time.Duration, stale string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	good := func(s signIn) bool { return s.Access != stale && time.Until(s.Expires) > left }
	if good(c.held) {
		return c.held.Access, nil
	}
	err := c.app.locked(func(now signIn, save func(signIn) error) error {
		if now.Refresh == "" || now.Server != c.server {
			return errEnded // signed out, or signed in elsewhere, meanwhile
		}
		if c.held = now; good(now) {
			return nil // another iglu command has renewed it
		}
		fresh, err := c.renew(ctx, now)
		if err != nil {
			return err
		}
		c.held = fresh
		return save(fresh)
	})
	return c.held.Access, err
}

func (c *client) renew(ctx context.Context, old signIn) (signIn, error) {
	asked := time.Now()
	resp, err := c.app.form(ctx, c.server+"/api/device/token", url.Values{"grant_type": {cliapi.RefreshGrant}, "refresh_token": {old.Refresh}, "client_id": {cliapi.ClientID}})
	if err != nil {
		return old, unreachable(c.server, err)
	}
	defer func() { _ = resp.Body.Close() }()
	var t struct {
		Access      string `json:"access_token"`
		Refresh     string `json:"refresh_token"`
		ExpiresIn   int    `json:"expires_in"`
		Server      string `json:"server_version"`
		Error       string `json:"error"`
		Description string `json:"error_description"`
	}
	err = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&t)
	switch {
	case t.Error == "invalid_grant":
		return old, errEnded
	case t.Description != "":
		return old, errors.New(t.Description)
	case err != nil || resp.StatusCode != http.StatusOK || t.Access == "" || t.Refresh == "":
		return old, fmt.Errorf("%s did not renew this computer's sign-in (%s). Try again in a moment", c.server, resp.Status)
	}
	return signIn{Server: old.Server, Access: t.Access, Refresh: t.Refresh, Expires: asked.Add(time.Duration(t.ExpiresIn) * time.Second), ServerVersion: t.Server}, nil
}

// call sends a request, with in as its JSON unless that is nil, and reads the
// answer into out.
func (c *client) call(ctx context.Context, method, path string, header http.Header, in, out any) error {
	token, err := c.token(ctx, spare, "")
	if err != nil {
		return err
	}
	var body io.Reader = http.NoBody
	if in != nil {
		raw, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.server+path, body)
	if err != nil {
		return err
	}
	for k, v := range header {
		req.Header[k] = v
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := c.app.http().Do(req)
	if err != nil {
		return unreachable(c.server, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 300 {
		return refusal(c.server, resp)
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("%s did not answer as Iglu does: %w", c.server, err)
	}
	return nil
}

// refused is an answer that is no success.
type refused struct {
	cliapi.Refusal
	status int
}

// refusal reads why the server refused.
func refusal(server string, resp *http.Response) error {
	r := &refused{status: resp.StatusCode}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&r.Refusal); err != nil || r.Message == "" {
		r.Message = fmt.Sprintf("%s answered %s", server, resp.Status)
	}
	return r
}

func unreachable(server string, err error) error {
	if u, ok := errors.AsType[*url.Error](err); ok {
		err = u.Err // without the address again
	}
	return fmt.Errorf("unable to reach %s: %w", server, err)
}

type igloo struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Status       string `json:"status"`
	StatusDetail string `json:"status_detail"`
	Forward      struct {
		Allowed bool     `json:"allowed"`
		Reason  string   `json:"reason"`
		Ports   []string `json:"ports"`
	} `json:"forward"`
	Sites []site `json:"sites"`
}

type site struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Address  string `json:"address"`
	Type     string `json:"type"`
	Port     int    `json:"port"`
	Exposure string `json:"exposure"`
	State    string `json:"state"`
}

type account struct {
	Igloos    []igloo `json:"igloos"`
	LocalPort int     `json:"local_port"`
}

func (c *client) account(ctx context.Context) (account, error) {
	var out account
	err := c.call(ctx, http.MethodGet, "/api/cli/igloos", nil, nil, &out)
	return out, err
}

// igloo finds one of the person's igloos by name or id.
func (acc account) igloo(name string) (igloo, error) {
	names := make([]string, 0, len(acc.Igloos))
	for _, ig := range acc.Igloos {
		if strings.EqualFold(ig.Name, name) || ig.ID == name {
			return ig, nil
		}
		names = append(names, ig.Name)
	}
	if len(names) == 0 {
		return igloo{}, fmt.Errorf("you have no igloo called %s, nor any other", name)
	}
	return igloo{}, fmt.Errorf("you have no igloo called %s. Yours are %s", name, strings.Join(names, ", "))
}
