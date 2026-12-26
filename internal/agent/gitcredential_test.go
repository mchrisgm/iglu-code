package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// relayTo starts a GitRelay on a unix socket in front of broker, holding
// token, and returns the socket's path.
func relayTo(t *testing.T, broker *httptest.Server, token string) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "gitsock") // short: socket paths are limited to 108 bytes
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	tokenFile := filepath.Join(dir, "token")
	if err := os.WriteFile(tokenFile, []byte(token+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(dir, "git.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: &GitRelay{Iglu: broker.URL, TokenFile: tokenFile, Client: broker.Client()}, ReadHeaderTimeout: time.Second}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return sock
}

func TestGitCredentialIgluAsksTheBrokerWithTheIgloosTokenAndAnswersGit(t *testing.T) {
	expires := time.Date(2026, 12, 20, 19, 0, 0, 0, time.UTC)
	var got gitAsk
	broker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/internal/git-credential" || r.Header.Get("Authorization") != "Bearer agent-token" {
			http.Error(w, `{"error":"unauthorized","message":"no"}`, http.StatusUnauthorized)
			return
		}
		_ = json.NewDecoder(r.Body).Decode(&got)
		_ = json.NewEncoder(w).Encode(map[string]any{"username": "x-access-token", "password": "ghs-short", "expires_at": expires})
	}))
	defer broker.Close()
	sock := relayTo(t, broker, "agent-token")

	var out, errOut bytes.Buffer
	in := strings.NewReader("capability[]=authtype\nprotocol=https\nhost=github.com\npath=firm/app.git\n\n")
	if err := GitCredential(context.Background(), "get", in, &out, &errOut, sock); err != nil {
		t.Fatal(err)
	}
	if got != (gitAsk{Protocol: "https", Host: "github.com", Path: "firm/app.git"}) {
		t.Errorf("the broker was asked %+v", got)
	}
	want := "username=x-access-token\npassword=ghs-short\npassword_expiry_utc=" + "1797793200" + "\n"
	if out.String() != want || errOut.Len() != 0 {
		t.Errorf("git got %q, stderr %q; want %q", out.String(), errOut.String(), want)
	}
}

func TestGitCredentialIgluShowsARefusalAndStopsGitAsking(t *testing.T) {
	broker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":"no_repo","message":"firm/secret is not a repository you may use."}`))
	}))
	defer broker.Close()
	sock := relayTo(t, broker, "agent-token")

	var out, errOut bytes.Buffer
	in := strings.NewReader("protocol=https\nhost=github.com\npath=firm/secret\n")
	if err := GitCredential(context.Background(), "get", in, &out, &errOut, sock); err != nil {
		t.Fatal(err)
	}
	if out.String() != "quit=1\n" || errOut.String() != "iglu: firm/secret is not a repository you may use.\n" {
		t.Errorf("git got %q, stderr %q", out.String(), errOut.String())
	}
}

func TestGitCredentialIgluIgnoresStoreEraseAndPlainHTTP(t *testing.T) {
	for _, c := range []struct{ action, input string }{
		{"store", "protocol=https\nhost=github.com\nusername=x\npassword=y\n"},
		{"erase", "protocol=https\nhost=github.com\n"},
		{"get", "protocol=http\nhost=example.com\n"},
	} {
		var out, errOut bytes.Buffer
		// No socket: anything that tried to ask would fail.
		if err := GitCredential(context.Background(), c.action, strings.NewReader(c.input), &out, &errOut, "/nonexistent/git.sock"); err != nil || out.Len() != 0 {
			t.Errorf("%s %q: out %q, err %v", c.action, c.input, out.String(), err)
		}
	}
}
