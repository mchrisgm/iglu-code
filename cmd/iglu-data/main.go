// Command iglu-data hands tools in an igloo the credential of an attached
// data source (spec §8.6). It asks Iglu's data broker through the agent's
// local socket, keeps the answer in tmpfs until it expires, and never
// writes it anywhere else:
//
//	iglu-data env <source> -- <command> [args]   run a command with the credential in its environment only
//	iglu-data get <source>                       print the credential's variables as JSON (for iglu_data)
//	iglu-data aws-credentials <source>           an AWS credential_process answer (the AWS profiles use it)
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	osexec "os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// helper is iglu-data with its surroundings, so tests can replace them.
type helper struct {
	socket, cache string
	now           func() time.Time
	stdout        io.Writer
	// become replaces this process with the command, its argument list and
	// environment (no shell); tests record it instead.
	become func(name string, argv, env []string) error
}

// margin is how long before expiry a cached credential is fetched again, so
// a token never runs out mid-query.
const margin = 5 * time.Minute

const usage = `usage:
  iglu-data env <source> -- <command> [args]
  iglu-data get <source>
  iglu-data aws-credentials <source>`

func main() {
	h := helper{socket: agentapi.SocketPath, cache: "/run/iglu/data", now: time.Now, stdout: os.Stdout, become: become}
	if err := h.run(context.Background(), os.Args[1:], os.Environ()); err != nil {
		fmt.Fprintln(os.Stderr, "iglu-data:", err)
		os.Exit(1)
	}
}

// become finds name on PATH and runs it in place of iglu-data, as the
// person, with the argument list as given.
func become(name string, argv, env []string) error {
	path, err := osexec.LookPath(name)
	if err != nil {
		return err
	}
	return syscall.Exec(path, argv, env) //nolint:gosec // G204: the command the person typed, as them, without a shell
}

func (h helper) run(ctx context.Context, args, environ []string) error {
	if len(args) < 2 {
		return errors.New(usage)
	}
	cmd, slug := args[0], args[1]
	switch {
	case cmd == "env" && len(args) >= 4 && args[2] == "--":
		vars, err := h.credential(ctx, slug, "env")
		if err != nil {
			return err
		}
		env := slices.DeleteFunc(slices.Clone(environ), func(kv string) bool {
			_, set := vars[strings.SplitN(kv, "=", 2)[0]]
			return set
		})
		for _, k := range sortedKeys(vars) {
			env = append(env, k+"="+vars[k])
		}
		return h.become(args[3], args[3:], env)
	case cmd == "get" && len(args) == 2:
		vars, err := h.credential(ctx, slug, "connect")
		if err != nil {
			return err
		}
		return json.NewEncoder(h.stdout).Encode(vars)
	case cmd == "aws-credentials" && len(args) == 2:
		vars, err := h.credential(ctx, slug, "aws")
		if err != nil {
			return err
		}
		if vars["AWS_ACCESS_KEY_ID"] == "" {
			return fmt.Errorf("%s gives no AWS credentials", slug)
		}
		// The AWS CLI and SDKs' credential_process format, version 1.
		return json.NewEncoder(h.stdout).Encode(map[string]any{"Version": 1, "AccessKeyId": vars["AWS_ACCESS_KEY_ID"],
			"SecretAccessKey": vars["AWS_SECRET_ACCESS_KEY"], "SessionToken": vars["AWS_SESSION_TOKEN"], "Expiration": vars[prefix(slug)+"EXPIRES"]})
	}
	return errors.New(usage)
}

func prefix(slug string) string {
	return "IGLU_DATA_" + strings.ToUpper(strings.ReplaceAll(slug, "-", "_")) + "_"
}

// credential returns the source's variables from the cache while they last,
// else from the broker, caching them 0600 in tmpfs.
func (h helper) credential(ctx context.Context, slug, purpose string) (map[string]string, error) {
	req := agentapi.DataCredentialRequest{Source: slug, Purpose: purpose}
	if !req.Valid() {
		return nil, fmt.Errorf("%q is not a data source's name; see ~/data/README.md", slug)
	}
	file := filepath.Join(h.cache, slug+".env")
	if vars, err := readCache(file); err == nil {
		if until, err := time.Parse(time.RFC3339, vars[prefix(slug)+"EXPIRES"]); err == nil && h.now().Add(margin).Before(until) {
			return vars, nil
		}
	}
	vars, err := h.ask(ctx, req)
	if err != nil {
		return nil, err
	}
	// The cache is a convenience: without it every call asks Iglu again.
	_ = writeCache(file, vars)
	return vars, nil
}

// issue is the broker's answer (POST /internal/data-credential).
type issue struct {
	Type            string    `json:"type"`
	Username        string    `json:"username"`
	Password        string    `json:"password"`
	Token           string    `json:"token"`
	AccessKeyID     string    `json:"access_key_id"`
	SecretAccessKey string    `json:"secret_access_key"`
	SessionToken    string    `json:"session_token"`
	ExpiresAt       time.Time `json:"expires_at"`
	Message         string    `json:"message"`
}

func (h helper) ask(ctx context.Context, req agentapi.DataCredentialRequest) (map[string]string, error) {
	raw, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	hc := &http.Client{Timeout: 45 * time.Second, Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", h.socket)
	}}}
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://iglu/v1/data-credential", bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	r.Header.Set("Content-Type", "application/json")
	resp, err := hc.Do(r)
	if err != nil {
		return nil, errors.New("the Iglu agent cannot be reached; is this an igloo?")
	}
	defer func() { _ = resp.Body.Close() }()
	var got issue
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&got); err != nil {
		return nil, fmt.Errorf("iglu answered %s", resp.Status)
	}
	if resp.StatusCode != http.StatusOK {
		if got.Message == "" {
			got.Message = "Iglu answered " + resp.Status
		}
		return nil, errors.New(got.Message)
	}
	p := prefix(req.Source)
	vars := map[string]string{p + "EXPIRES": got.ExpiresAt.UTC().Format(time.RFC3339)}
	set := func(k, v string) {
		if v != "" {
			vars[k] = v
		}
	}
	set(p+"USER", got.Username)
	set(p+"PASSWORD", got.Password)
	set(p+"TOKEN", got.Token)
	set("AWS_ACCESS_KEY_ID", got.AccessKeyID)
	set("AWS_SECRET_ACCESS_KEY", got.SecretAccessKey)
	set("AWS_SESSION_TOKEN", got.SessionToken)
	// The variables each type's own command-line client reads.
	switch got.Type {
	case "postgres":
		set("PGUSER", got.Username)
		set("PGPASSWORD", got.Password)
	case "mysql":
		set("MYSQL_PWD", got.Password)
	case "mssql":
		set("SQLCMDUSER", got.Username)
		set("SQLCMDPASSWORD", got.Password)
	}
	return vars, nil
}

// The cache holds one KEY="value" line per variable, values Go-quoted.
func readCache(file string) (map[string]string, error) {
	f, err := os.Open(file) //nolint:gosec // the helper's own cache file for a checked slug
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	vars := map[string]string{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		k, v, ok := strings.Cut(sc.Text(), "=")
		if !ok {
			return nil, errors.New("a damaged cache")
		}
		if vars[k], err = strconv.Unquote(v); err != nil {
			return nil, err
		}
	}
	return vars, sc.Err()
}

// writeCache writes the file whole, 0600, so no reader sees half of it.
func writeCache(file string, vars map[string]string) error {
	var b strings.Builder
	for _, k := range sortedKeys(vars) {
		b.WriteString(k + "=" + strconv.Quote(vars[k]) + "\n")
	}
	tmp, err := os.CreateTemp(filepath.Dir(file), ".iglu-data-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }() //nolint:gosec // G703: CreateTemp's own name in the cache folder
	if _, err := tmp.WriteString(b.String()); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), file) //nolint:gosec // G703: the cache folder and a slug agentapi checked
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
