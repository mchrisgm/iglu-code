package agent

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

func secretFiles(t *testing.T) (Files, string) {
	t.Helper()
	f, _ := testFiles(t)
	f.Home = t.TempDir()
	f.Tmpfs = func(string) error { return nil }
	return f, filepath.Join(f.Root, agentapi.SecretsFile)
}

func TestSecretsAreWrittenForTheDevUserAndReadBackByTheShell(t *testing.T) {
	f, path := secretFiles(t)
	tricky := "it's\n$HOME `id` \"q\" \\"
	if err := f.secrets([]agentapi.Secret{{Name: "MARKET_DATA_KEY", Value: tricky}, {Name: "EMPTY", Value: ""}}, nil); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	home, _ := os.Stat(f.Home)
	if info.Mode().Perm() != 0o600 || info.Sys().(*syscall.Stat_t).Uid != home.Sys().(*syscall.Stat_t).Uid {
		t.Errorf("mode %v, owner %d", info.Mode(), info.Sys().(*syscall.Stat_t).Uid)
	}
	out, err := exec.Command("sh", "-c", `. "$1"; printf '%s|%s' "$MARKET_DATA_KEY" "$EMPTY"`, "sh", path).Output() //nolint:gosec // the test's own file
	if err != nil || string(out) != tricky+"|" {
		t.Errorf("the shell read %q, %v", out, err)
	}

	if err := f.secrets(nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("no secrets left the file: %v", err)
	}
}

func TestFileSecretsAreWrittenOneEachAndRemovedWhenNotSent(t *testing.T) {
	f, path := secretFiles(t)
	dir := filepath.Join(f.Root, agentapi.PersonalDir)
	if err := f.secrets([]agentapi.Secret{{Name: "PEM_KEY", Value: "-----BEGIN-----\nx\n", File: true}, {Name: "OLD", Value: "o", File: true}, {Name: "TOKEN", Value: "t"}}, nil); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(dir, "PEM_KEY")) //nolint:gosec // the test's own file
	info, _ := os.Stat(filepath.Join(dir, "PEM_KEY"))
	if err != nil || string(got) != "-----BEGIN-----\nx\n" || info.Mode().Perm() != 0o600 {
		t.Fatalf("file %q %v %v", got, info.Mode(), err)
	}
	if d, _ := os.Stat(dir); d.Mode().Perm() != 0o700 {
		t.Errorf("folder mode %v", d.Mode())
	}
	if env, _ := os.ReadFile(path); strings.Contains(string(env), "PEM_KEY") || !strings.Contains(string(env), "TOKEN") { //nolint:gosec // the test's own file
		t.Errorf("secrets file %q", env)
	}
	// OLD and the variable are no longer sent: both go.
	if err := f.secrets([]agentapi.Secret{{Name: "PEM_KEY", Value: "new", File: true}}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "OLD")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("OLD stayed: %v", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the secrets file stayed: %v", err)
	}
	if err := f.secrets(nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the personal folder stayed: %v", err)
	}
}

func TestSecretsNeverReachADisk(t *testing.T) {
	f, path := secretFiles(t)
	f.Tmpfs = func(dir string) error { return errors.New(dir + " is not on tmpfs") }
	if err := f.secrets([]agentapi.Secret{{Name: "KEY", Value: "v"}}, nil); err == nil {
		t.Error("written outside tmpfs")
	}
	f.Tmpfs = nil
	if err := f.secrets([]agentapi.Secret{{Name: "KEY", Value: "v"}}, nil); err == nil {
		t.Error("written without the tmpfs check")
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the file is there: %v", err)
	}
	if err := onTmpfs("/proc"); err == nil {
		t.Error("/proc passed for tmpfs")
	}
	if _, err := os.Stat("/dev/shm"); err == nil {
		if err := onTmpfs("/dev/shm"); err != nil {
			t.Errorf("/dev/shm: %v", err)
		}
	}
}

func TestApplySecretsRefusesWhatAShellCannotHoldWithoutTheValue(t *testing.T) {
	for _, bad := range [][]agentapi.Secret{
		{{Name: "lower", Value: "v"}},
		{{Name: "X; rm -rf /", Value: "v"}},
		{{Name: "KEY", Value: "a"}, {Name: "KEY", Value: "b"}},
		{{Name: "KEY", Value: "hidden\x00value"}},
	} {
		err := checkSecrets(bad)
		if err == nil || strings.Contains(err.Error(), "hidden") || strings.Contains(err.Error(), "value\x00") {
			t.Errorf("%q: %v", bad[0].Name, err)
		}
	}
}

func TestApplySecretsOverTheWire(t *testing.T) {
	addr, pin, _ := serve(t, mustLoopback())
	c := agentapi.NewClient(addr, pin, control)
	if err := c.ApplySecrets(context.Background(), agentapi.Secrets{Secrets: []agentapi.Secret{}}); err != nil {
		t.Errorf("no secrets: %v", err)
	}
	var refused *agentapi.Refused
	if err := c.ApplySecrets(context.Background(), agentapi.Secrets{Secrets: []agentapi.Secret{{Name: "bad name", Value: "v"}}}); !errors.As(err, &refused) {
		t.Errorf("a bad name: %v", err)
	}
}

func TestRegistryCredentialsGoToTheirOwnFolderAndOnlyByName(t *testing.T) {
	f, _ := secretFiles(t)
	dir := filepath.Join(f.Root, agentapi.CredsDir)
	if err := f.secrets(nil, []agentapi.Cred{{Name: "netrc", Content: "machine a login u password p\n"}, {Name: "npmrc", Content: "//a/:_authToken=t\n"}}); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(dir, "netrc")) //nolint:gosec // the test's own file
	if info, _ := os.Stat(filepath.Join(dir, "netrc")); err != nil || string(got) != "machine a login u password p\n" || info.Mode().Perm() != 0o600 {
		t.Fatalf("netrc %q %v", got, err)
	}
	if err := f.secrets(nil, []agentapi.Cred{{Name: "npmrc", Content: "x"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "netrc")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("netrc stayed: %v", err)
	}
	if err := f.secrets(nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the credentials folder stayed: %v", err)
	}
	for _, bad := range [][]agentapi.Cred{{{Name: "../etc/passwd"}}, {{Name: "netrc"}, {Name: "netrc"}}, {{Name: "pip.conf"}}} {
		if checkCreds(bad) == nil {
			t.Errorf("%q passed", bad[0].Name)
		}
	}
}

// Personal secrets' values become rules in a config only dev can read, on
// tmpfs beside the secrets; catalogue secrets and short values do not.
func TestPersonalSecretsAreFlaggedIfCommitted(t *testing.T) {
	f, _ := secretFiles(t)
	path := filepath.Join(f.Root, agentapi.ScanDir, "gitleaks.toml")
	pem := "-----BEGIN KEY-----\nMIIEvQIBADANBgkqhkiG9w0BAQEFAASC\nshort\n-----END KEY-----\n"
	if err := f.secrets([]agentapi.Secret{{Name: "MY_TOKEN", Value: "tok.en+1234", Personal: true}, {Name: "SHORT", Value: "abc", Personal: true},
		{Name: "MY_PEM", Value: pem, File: true, Personal: true}, {Name: "MARKET_KEY", Value: "catalogue-value-1"}}, nil); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path) //nolint:gosec // the test's own file
	info, _ := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("config %v %v", info, err)
	}
	text := string(got)
	for _, want := range []string{`path = "/etc/iglu/code-quality/gitleaks.toml"`, `id = "personal-secret-my-token"`, `regex = "tok\\.en\\+1234"`,
		`id = "personal-secret-my-pem"`, `regex = "MIIEvQIBADANBgkqhkiG9w0BAQEFAASC"`} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %s in\n%s", want, text)
		}
	}
	for _, not := range []string{"abc", "catalogue-value-1", "BEGIN KEY", "short"} {
		if strings.Contains(text, not) {
			t.Errorf("%q should not be a rule:\n%s", not, text)
		}
	}
	if err := f.secrets([]agentapi.Secret{{Name: "MARKET_KEY", Value: "catalogue-value-1"}}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Dir(path)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the scan folder stayed without personal secrets: %v", err)
	}
}

// The template must load the secrets file in login shells and in
// code-server's interactive shells (spec §12.10).
func TestTemplateLoadsTheSecretsFile(t *testing.T) {
	raw, err := os.ReadFile("../../deploy/template/provision.sh")
	if err != nil {
		t.Fatal(err)
	}
	line := "[ -O /run/iglu/secrets.env ] && . /run/iglu/secrets.env"
	for _, want := range []string{
		"echo '" + line + "' >/etc/profile.d/iglu-secrets.sh",
		"cat /etc/profile.d/iglu-secrets.sh >>/etc/bash.bashrc",
	} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("provision.sh lacks %q", want)
		}
	}
}

// A short value is matched as a whole word, so it is flagged without
// flagging every longer word that holds it (spec §12.10).
func TestShortPersonalSecretsAreFlaggedAsWholeWords(t *testing.T) {
	out := personalScan([]agentapi.Secret{
		{Name: "PIN", Value: "s3cr.t", Personal: true},
		{Name: "PAIR", Value: "user-one\npass-two", Personal: true},
		{Name: "TINY", Value: "ab", Personal: true},
	})
	var rules []*regexp.Regexp
	for _, line := range strings.Split(out, "\n") {
		if quoted, ok := strings.CutPrefix(line, "regex = "); ok {
			var re string
			if err := json.Unmarshal([]byte(quoted), &re); err != nil {
				t.Fatal(err)
			}
			rules = append(rules, regexp.MustCompile(re))
		}
	}
	if len(rules) != 3 {
		t.Fatalf("want rules for PIN and both lines of PAIR:\n%s", out)
	}
	for text, want := range map[string]bool{
		`pin = "s3cr.t"`: true, "s3cr.t": true, "xs3cr.tx": false, "s3crxt": false, "PASSWORD=pass-two": true, "my_pass-twofold": false,
	} {
		got := false
		for _, re := range rules {
			got = got || re.MatchString(text)
		}
		if got != want {
			t.Errorf("%q flagged = %v", text, got)
		}
	}
}
