package ticketing

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/mchrisgm/iglu-code/internal/secrets"
)

const (
	callWait    = 15 * time.Second
	answerLimit = 4 << 20
	// Where Atlassian gives tokens to service accounts, and where their calls go:
	// https://support.atlassian.com/user-management/docs/create-oauth-2-0-credential-for-service-accounts/
	atlassianTokens = "https://auth.atlassian.com/oauth/token" //nolint:gosec // G101: an address
	atlassianAPI    = "https://api.atlassian.com/ex/jira/"
)

// Fault is what went wrong with a ticketing tool, in words for an admin.
type Fault struct {
	Message string
	// Status is what the tool answered, 0 when it did not.
	Status int
	// Down: the tool or Iglu's sign-in there, so other tickets fail as well.
	Down bool
}

func (f *Fault) Error() string { return "ticketing: " + f.Message }

// isDown says whether err concerns the whole connection.
func isDown(err error) bool {
	var f *Fault
	return errors.As(err, &f) && f.Down
}

func missing(err error) bool {
	var f *Fault
	return errors.As(err, &f) && f.Status == http.StatusNotFound
}

// bearer is an access token in use.
type bearer struct {
	token string
	until time.Time
}

// api is where c's API is.
func (c Connection) api() string {
	switch {
	case c.Provider == ServiceNow:
		return c.BaseURL + "/api/now"
	case c.Provider == JiraDC:
		return c.BaseURL + "/rest/api/2"
	case c.Auth == OAuth:
		return atlassianAPI + c.CloudID + "/rest/api/3"
	}
	return c.BaseURL + "/rest/api/3"
}

// request is one call of a tool's API.
type request struct {
	method, path string
	query        url.Values
	body         []byte
	contentType  string
	header       http.Header
}

// call sends body as JSON and reads the answer into out; either may be nil.
func (s *Service) call(ctx context.Context, c Connection, method, path string, query url.Values, body, out any) error {
	r := request{method: method, path: path, query: query}
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("ticketing: %w", err)
		}
		r.body, r.contentType = raw, "application/json"
	}
	return s.send(ctx, c, r, out)
}

// send makes one call, signed in as the connection says. An access token that
// the tool no longer takes is asked for again once.
func (s *Service) send(ctx context.Context, c Connection, r request, out any) error {
	secret, err := s.secret(ctx, c.SecretRef)
	if err != nil {
		return err
	}
	for again := false; ; again = true {
		sign, err := s.authorization(ctx, c, secret, again)
		if err != nil {
			return err
		}
		err = s.once(ctx, c, r, sign, out)
		var f *Fault
		if c.Auth != OAuth || again || !errors.As(err, &f) || f.Status != http.StatusUnauthorized {
			return err
		}
	}
}

func (s *Service) secret(ctx context.Context, name string) (string, error) {
	if s.Secrets == nil {
		return "", &Fault{Message: secrets.Explain(name, secrets.ErrNoVault), Down: true}
	}
	secret, err := s.Secrets(ctx, name)
	if err != nil {
		slog.WarnContext(ctx, "a ticketing connection's secret was not read", "event", "ticketing.secret_failed", "secret", name, "error", err.Error())
		return "", &Fault{Message: secrets.Explain(name, err), Down: true}
	}
	if secret = strings.TrimSpace(secret); secret == "" {
		return "", &Fault{Message: secrets.Explain(name, secrets.ErrNoSecret), Down: true}
	}
	return secret, nil
}

func (s *Service) authorization(ctx context.Context, c Connection, secret string, fresh bool) (string, error) {
	switch c.Auth {
	case Basic:
		return "Basic " + base64.StdEncoding.EncodeToString([]byte(c.Username+":"+secret)), nil
	case Token:
		return "Bearer " + secret, nil
	}
	key := fmt.Sprintf("%s@%d", c.ID, c.Version)
	s.mu.Lock()
	b, ok := s.bearers[key]
	s.mu.Unlock()
	if ok && !fresh && s.Now().Before(b.until) {
		return "Bearer " + b.token, nil
	}
	b, err := s.signIn(ctx, c, secret)
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	s.bearers[key] = b // shortcut: one entry for each version of a connection since the start; drop old ones if they ever count
	s.mu.Unlock()
	return "Bearer " + b.token, nil
}

// signIn gets an access token with client credentials.
func (s *Service) signIn(ctx context.Context, c Connection, secret string) (bearer, error) {
	at := atlassianTokens
	if c.Provider == ServiceNow {
		at = c.BaseURL + "/oauth_token.do"
	}
	form := url.Values{"grant_type": {"client_credentials"}, "client_id": {c.Username}, "client_secret": {secret}}
	var got struct {
		Token   string `json:"access_token"`
		Seconds int    `json:"expires_in"`
	}
	err := s.exchange(ctx, http.MethodPost, at, request{body: []byte(form.Encode()), contentType: "application/x-www-form-urlencoded"}, "", &got)
	var f *Fault
	if errors.As(err, &f) && f.Status != 0 && f.Status < 500 {
		return bearer{}, &Fault{Message: "The tool gave Iglu no access token for its client id: " + f.Message, Status: f.Status, Down: true}
	}
	if err != nil {
		return bearer{}, err
	}
	if got.Token == "" {
		return bearer{}, &Fault{Message: "The tool's sign-in answered without an access token.", Down: true}
	}
	// A minute early, so that no call starts with a token about to end.
	return bearer{token: got.Token, until: s.Now().Add(time.Duration(got.Seconds)*time.Second - time.Minute)}, nil
}

func (s *Service) once(ctx context.Context, c Connection, r request, sign string, out any) error {
	at := c.api() + r.path
	if len(r.query) > 0 {
		at += "?" + r.query.Encode()
	}
	return s.exchange(ctx, r.method, at, r, sign, out)
}

func (s *Service) exchange(ctx context.Context, method, at string, r request, sign string, out any) error {
	ctx, cancel := context.WithTimeout(ctx, callWait)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, at, bytes.NewReader(r.body))
	if err != nil {
		return &Fault{Message: "The connection's address is not valid.", Down: true}
	}
	for k, v := range r.header {
		req.Header[k] = v
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "Iglu")
	if r.contentType != "" {
		req.Header.Set("Content-Type", r.contentType)
	}
	if sign != "" {
		req.Header.Set("Authorization", sign)
	}
	res, err := s.Client.Do(req) //nolint:gosec // G107: an address an admin set, under change approval
	if err != nil {
		if inner := errors.Unwrap(err); inner != nil { // without the address, which the connection shows
			err = inner
		}
		return &Fault{Message: "The tool did not answer: " + err.Error(), Down: true}
	}
	defer res.Body.Close() //nolint:errcheck // nothing was written
	raw, err := io.ReadAll(io.LimitReader(res.Body, answerLimit))
	if err != nil {
		return &Fault{Message: "The tool's answer broke off: " + err.Error(), Down: true}
	}
	if f := refusal(res.StatusCode, raw); f != nil {
		return f
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return &Fault{Message: "The tool's answer is not what its API describes. Check the connection's address.", Down: true}
	}
	return nil
}

// refusal is a Fault for an answer that is no success, or nil.
func refusal(status int, raw []byte) *Fault {
	said := ""
	if words := complaint(raw); words != "" {
		said = " It said: " + words
	}
	switch {
	case status/100 == 2:
		return nil
	case status/100 == 3:
		return &Fault{Message: "The tool sent Iglu on to another address. Give the connection the address it ends at.", Status: status, Down: true}
	case status == http.StatusUnauthorized:
		return &Fault{Message: "The tool refused Iglu's sign-in." + said, Status: status, Down: true}
	case status == http.StatusForbidden:
		return &Fault{Message: "Iglu's account in the tool may not do this." + said, Status: status}
	case status == http.StatusNotFound:
		return &Fault{Message: "The tool has nothing there, or Iglu's account may not see it." + said, Status: status}
	case status == http.StatusTooManyRequests, status >= 500:
		return &Fault{Message: fmt.Sprintf("The tool answered %d.%s", status, said), Status: status, Down: true}
	}
	return &Fault{Message: fmt.Sprintf("The tool refused it (%d).%s", status, said), Status: status}
}

// complaint is what a tool says is wrong: ServiceNow's error.message and
// error.detail, Jira's errorMessages and errors, an OAuth error.
func complaint(raw []byte) string {
	var said struct {
		Error       json.RawMessage   `json:"error"`
		Description string            `json:"error_description"`
		Messages    []string          `json:"errorMessages"`
		Fields      map[string]string `json:"errors"`
	}
	_ = json.Unmarshal(raw, &said) // what is no JSON says nothing
	words := said.Messages
	for _, field := range sortedKeys(said.Fields) {
		words = append(words, field+": "+said.Fields[field])
	}
	var now struct {
		Message string `json:"message"`
		Detail  string `json:"detail"`
	}
	if json.Unmarshal(said.Error, &now) == nil {
		words = append(words, now.Message, now.Detail)
	}
	words = append(words, said.Description)
	return clip(strings.Join(strings.Fields(strings.Join(words, " ")), " "), 300)
}

// clip cuts text to at most n characters.
func clip(text string, n int) string {
	if r := []rune(text); len(r) > n {
		return strings.TrimSpace(string(r[:n-1])) + "…"
	}
	return text
}
