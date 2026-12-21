package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strings"
	"time"
)

// GitSocket is where the agent answers git-credential-iglu (spec §10). The
// template's provisioning makes /run/iglu; the agent makes the socket
// root:dev 0660, so only the igloo's own user can ask.
const GitSocket = "/run/iglu/git.sock"

// gitAsk is what git-credential-iglu sends: the repository git is about to
// fetch from or push to, as git names it with credential.useHttpPath.
type gitAsk struct {
	Protocol string `json:"protocol"`
	Host     string `json:"host"`
	Path     string `json:"path"`
}

// gitAnswer is the broker's answer, or its refusal.
type gitAnswer struct {
	Username  string    `json:"username"`
	Password  string    `json:"password"`
	ExpiresAt time.Time `json:"expires_at"`
	Message   string    `json:"message"`
}

// GitRelay answers git-credential-iglu on GitSocket. It adds the igloo's
// agent token, which only root can read, and asks Iglu's credential broker,
// so no long-lived secret is ever readable inside the igloo.
type GitRelay struct {
	// Iglu is the internal listener's URL.
	Iglu string
	// TokenFile holds the agent token; it is read on every ask, because Iglu
	// rotates the token on every resume.
	TokenFile string
	Client    *http.Client
}

func (g *GitRelay) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost || r.URL.Path != "/git-credential" {
		http.NotFound(w, r)
		return
	}
	var ask gitAsk
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&ask); err != nil {
		http.Error(w, "the request cannot be read", http.StatusBadRequest)
		return
	}
	token, err := os.ReadFile(g.TokenFile)
	if err != nil {
		slog.Error("the agent token cannot be read", "event", "agent.git_token_unreadable", "error", err.Error())
		http.Error(w, "the igloo has no token yet", http.StatusServiceUnavailable)
		return
	}
	body, err := json.Marshal(ask)
	if err != nil {
		http.Error(w, "the request cannot be sent", http.StatusInternalServerError)
		return
	}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, g.Iglu+"/internal/git-credential", bytes.NewReader(body))
	if err != nil {
		http.Error(w, "the request cannot be sent", http.StatusInternalServerError)
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
	res, err := g.Client.Do(req)
	if err != nil {
		slog.Warn("the credential broker cannot be reached", "event", "agent.git_broker_unreachable", "error", err.Error())
		http.Error(w, "Iglu cannot be reached", http.StatusBadGateway)
		return
	}
	defer func() { _ = res.Body.Close() }()
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(res.StatusCode)
	_, _ = io.Copy(w, io.LimitReader(res.Body, 64<<10))
}

// GitCredential is git-credential-iglu: git's credential helper protocol
// (git-credential(1)) on in and out, answered through the agent's socket.
// Only "get" does anything: Iglu's credentials are never stored or erased
// by git. A refusal is shown on errOut and ends git's search (quit=1), so
// git does not fall back to asking for a password nobody has.
func GitCredential(ctx context.Context, action string, in io.Reader, out, errOut io.Writer, socket string) error {
	attrs := map[string]string{}
	sc := bufio.NewScanner(in)
	for sc.Scan() {
		line := sc.Text()
		if line == "" {
			break
		}
		if k, v, ok := strings.Cut(line, "="); ok {
			attrs[k] = v
		}
	}
	if err := sc.Err(); err != nil {
		return err
	}
	if action != "get" || attrs["protocol"] != "https" {
		return nil
	}
	ask, err := json.Marshal(gitAsk{Protocol: attrs["protocol"], Host: attrs["host"], Path: attrs["path"]})
	if err != nil {
		return err
	}
	hc := &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", socket)
		},
	}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://agent/git-credential", bytes.NewReader(ask))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := hc.Do(req)
	if err != nil {
		return refuse(out, errOut, "the Iglu agent cannot be reached: "+err.Error())
	}
	defer func() { _ = res.Body.Close() }()
	var got gitAnswer
	decodeErr := json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&got)
	switch {
	case res.StatusCode != http.StatusOK && got.Message != "":
		return refuse(out, errOut, got.Message)
	case res.StatusCode != http.StatusOK:
		return refuse(out, errOut, "Iglu answered "+res.Status)
	case decodeErr != nil:
		return refuse(out, errOut, "Iglu's answer cannot be read")
	case strings.ContainsAny(got.Username+got.Password, "\n\x00") || got.Password == "":
		return errors.New("iglu: the answer cannot be passed to git")
	}
	_, err = fmt.Fprintf(out, "username=%s\npassword=%s\npassword_expiry_utc=%d\n", got.Username, got.Password, got.ExpiresAt.Unix())
	return err
}

// refuse tells git's user why, and stops git looking further.
func refuse(out, errOut io.Writer, why string) error {
	_, _ = fmt.Fprintln(errOut, "iglu: "+why)
	_, err := fmt.Fprintln(out, "quit=1")
	return err
}
