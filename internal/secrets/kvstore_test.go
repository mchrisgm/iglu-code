package secrets

import (
	"encoding/json"
	"encoding/pem"
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/metrics"
)

// fakeKV answers as OpenBao 2.7.4 did when asked the same (24 December 2026).
type fakeKV struct {
	asked    []string // "login", "renew" and the names read
	secretID string
	lease    int               // of a new token
	renewed  int               // of a renewed one
	tokens   []string          // that live
	values   map[string]string // the "data" of an answer, by name
	denied   string            // a name the policy leaves out
}

func (f *fakeKV) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	answer := func(status int, body string) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}
	if r.Header.Get("X-Vault-Namespace") != "desk/" {
		answer(http.StatusNotFound, `{"errors":["no handler for route"]}`)
		return
	}
	path, token := strings.TrimPrefix(r.URL.Path, "/v1/"), r.Header.Get("X-Vault-Token")
	name, inMount := strings.CutPrefix(path, "secret/data/iglu/")
	auth := func(token string, lease int) {
		raw, _ := json.Marshal(map[string]any{"auth": map[string]any{"client_token": token, "lease_duration": lease, "renewable": true}})
		answer(http.StatusOK, string(raw))
	}
	if path == "auth/approle/login" {
		f.asked = append(f.asked, "login")
		var in struct {
			RoleID   string `json:"role_id"`
			SecretID string `json:"secret_id"`
		}
		if json.NewDecoder(r.Body).Decode(&in) != nil || in.RoleID != "role" || in.SecretID != f.secretID {
			answer(http.StatusBadRequest, `{"errors":["invalid role or secret ID"]}`)
			return
		}
		f.tokens = append(f.tokens, "token-"+strconv.Itoa(len(f.asked)))
		auth(f.tokens[len(f.tokens)-1], f.lease)
		return
	}
	if !slices.Contains(f.tokens, token) || inMount && name == f.denied {
		f.asked = append(f.asked, "denied")
		answer(http.StatusForbidden, `{"errors":["1 error occurred:\n\t* permission denied\n\n"]}`)
		return
	}
	if path == "auth/token/renew-self" {
		f.asked = append(f.asked, "renew")
		auth(token, f.renewed)
		return
	}
	f.asked = append(f.asked, name)
	switch data, ok := f.values[name]; {
	case !inMount:
		answer(http.StatusNotFound, `{"errors":["no handler for route \"nomount/data/iglu/none\". route entry not found."]}`)
	case !ok:
		answer(http.StatusNotFound, `{"errors":[]}`)
	case data == "null": // its current version is deleted
		answer(http.StatusNotFound, `{"data":{"data":null,"metadata":{"deletion_time":"2026-12-24T20:22:07Z","version":1}}}`)
	default:
		answer(http.StatusOK, `{"data":{"data":`+data+`,"metadata":{"version":1}},"warnings":null,"auth":null}`)
	}
}

// newKV returns a store on f, its clock, and the file with the secret ID.
func newKV(t *testing.T, f *fakeKV, change func(*KVConfig)) (v *KVStore, clock *time.Time, secretID string) {
	t.Helper()
	f.secretID, f.lease, f.renewed = "secret-id", 3600, 3600
	srv := httptest.NewTLSServer(f)
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	ca := filepath.Join(dir, "ca.pem")
	secretID = filepath.Join(dir, "secret-id")
	write(t, ca, string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})))
	write(t, secretID, "secret-id\n")
	cfg := KVConfig{Address: srv.URL, Mount: "secret", Prefix: "iglu/", Namespace: "desk/", RoleID: "role", SecretIDFile: secretID, CAFile: ca}
	if change != nil {
		change(&cfg)
	}
	v, err := NewKVStore(cfg)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)
	v.now = func() time.Time { return now }
	return v, &now, secretID
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestAKVStoreReadsTheFieldValue(t *testing.T) {
	f := &fakeKV{values: map[string]string{
		"market-data": `{"value":"s3cret","note":"x"}`, "gone": "null",
		"other": `{"password":"hunter2"}`, "number": `{"value":4711}`,
	}}
	v, _, _ := newKV(t, f, nil)
	_, before := metrics.External()
	if got, err := v.Secret(t.Context(), "market-data"); got != "s3cret" || err != nil {
		t.Fatalf("Secret = %q, %v", got, err)
	}
	if _, after := metrics.External(); after[metrics.Vault] != before[metrics.Vault]+2 {
		t.Errorf("requests counted: %v, were %v", after[metrics.Vault], before[metrics.Vault])
	}
	for _, name := range []string{"none", "gone", "other", "number", "../sys", ""} {
		got, err := v.Secret(t.Context(), name)
		if got != "" || !errors.Is(err, ErrNoSecret) {
			t.Errorf("Secret(%q) = %q, %v", name, got, err)
		}
		if strings.Contains(err.Error(), "hunter2") || strings.Contains(err.Error(), "4711") {
			t.Errorf("the error holds a value: %v", err)
		}
	}
	if want := []string{"login", "market-data", "none", "gone", "other", "number"}; !slices.Equal(f.asked, want) {
		t.Errorf("asked %q", f.asked)
	}
	wrong, _, _ := newKV(t, &fakeKV{}, func(c *KVConfig) { c.Mount, c.Prefix = "/kv/", "/" })
	if _, err := wrong.Secret(t.Context(), "none"); err == nil || errors.Is(err, ErrNoSecret) || !strings.Contains(err.Error(), "kv/data/none") {
		t.Errorf("a mount that is not there = %v", err)
	}
}

func TestAKVStoresTokenIsRenewedBeforeItExpires(t *testing.T) {
	f := &fakeKV{values: map[string]string{"a": `{"value":"1"}`}}
	v, now, _ := newKV(t, f, nil)
	read := func(after time.Duration, want ...string) {
		t.Helper()
		*now, f.asked = now.Add(after), nil
		if _, err := v.Secret(t.Context(), "a"); err != nil {
			t.Fatal(err)
		}
		if want = append(want, "a"); !slices.Equal(f.asked, want) {
			t.Errorf("after %s asked %q, want %q", after, f.asked, want)
		}
	}
	read(0, "login")
	read(39 * time.Minute)
	read(2*time.Minute, "renew")
	read(39 * time.Minute)
	f.renewed = 600 // its longest life is near
	read(2*time.Minute, "renew", "login")
	read(39 * time.Minute)
	read(2*time.Hour, "login") // it expired unused
	*now = now.Add(2 * time.Minute)
	f.tokens = nil // revoked
	read(0, "denied", "login")
}

func TestAKVStoreIsNotAskedAgainAndAgain(t *testing.T) {
	f := &fakeKV{values: map[string]string{"a": `{"value":"1"}`}, denied: "b"}
	v, now, secretID := newKV(t, f, nil)
	// A read its policy refuses is no reason to sign in again at once.
	for range 3 {
		if _, err := v.Secret(t.Context(), "b"); err == nil || !strings.HasSuffix(err.Error(), "answered 403: 1 error occurred: * permission denied") {
			t.Fatalf("a refused read = %v", err)
		}
	}
	if want := []string{"login", "denied", "denied", "denied"}; !slices.Equal(f.asked, want) {
		t.Errorf("asked %q", f.asked)
	}
	// Nor is a refused secret ID tried again before its file changes, as the
	// store locks the role after a few.
	*now, f.secretID, f.asked = now.Add(2*time.Hour), "newer", nil
	for range 3 {
		if _, err := v.Secret(t.Context(), "a"); err == nil || errors.Is(err, ErrNoSecret) || strings.Contains(err.Error(), "secret-id") {
			t.Fatalf("a refused secret ID = %v", err)
		}
	}
	if !slices.Equal(f.asked, []string{"login"}) {
		t.Errorf("asked %q", f.asked)
	}
	write(t, secretID, "newer")
	if got, err := v.Secret(t.Context(), "a"); got != "1" || err != nil {
		t.Errorf("with the new secret ID = %q, %v", got, err)
	}
}

func TestAKVStoreThatIsDownIsNotAMissingSecret(t *testing.T) {
	v, now, _ := newKV(t, &fakeKV{}, func(c *KVConfig) { c.Address = "https://127.0.0.1:1" })
	_, err := v.Secret(t.Context(), "a")
	if err == nil || errors.Is(err, ErrNoSecret) {
		t.Fatalf("a store that is down = %v", err)
	}
	if _, again := v.Secret(t.Context(), "a"); again != err { //nolint:errorlint // the very same error, remembered
		t.Errorf("asked again at once: %v", again)
	}
	*now = now.Add(unreachableFor)
	if _, again := v.Secret(t.Context(), "a"); again == err { //nolint:errorlint // as above
		t.Error("never asked again")
	}
	if missing, down := Explain("a", ErrNoSecret), Explain("a", err); missing == down || strings.Contains(down, "127.0.0.1") {
		t.Errorf("people read %q and %q", missing, down)
	}
}

// Many igloos start at once and wait for one answer: the first waits the whole
// time for a store that hangs, and the others must not each do so after it.
func TestAKVStoreThatHangsIsNotAskedByEveryoneInTurn(t *testing.T) {
	var asked int
	var now *time.Time
	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		asked++
		*now = now.Add(kvTimeout)
		panic(http.ErrAbortHandler)
	}))
	defer srv.Close()
	v, now, _ := newKV(t, &fakeKV{}, func(c *KVConfig) {
		c.Address = srv.URL
		write(t, c.CAFile, string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})))
	})
	for range 3 {
		if _, err := v.Secret(t.Context(), "a"); err == nil || errors.Is(err, ErrNoSecret) {
			t.Fatalf("a store that hangs = %v", err)
		}
	}
	if asked != 1 {
		t.Errorf("asked %d times", asked)
	}
}

func TestAKVStoresTokenGoesToNoOtherAddress(t *testing.T) {
	var asked int
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { asked++ }))
	defer other.Close()
	srv := httptest.NewTLSServer(http.RedirectHandler(other.URL, http.StatusTemporaryRedirect))
	defer srv.Close()
	v, _, _ := newKV(t, &fakeKV{}, func(c *KVConfig) {
		c.Address = srv.URL
		write(t, c.CAFile, string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})))
	})
	if _, err := v.Secret(t.Context(), "a"); err == nil || !strings.Contains(err.Error(), "307") || asked != 0 {
		t.Errorf("a redirect = %v, followed %d times", err, asked)
	}
}

func TestTheEnvironmentNamesOneStore(t *testing.T) {
	dir := t.TempDir()
	secretID, empty, gone := filepath.Join(dir, "secret-id"), filepath.Join(dir, "empty"), filepath.Join(dir, "gone")
	write(t, secretID, "id")
	write(t, empty, "\n")
	kv := map[string]string{"IGLU_VAULT_ADDR": "https://vault.firm.example:8200/", "IGLU_VAULT_ROLE_ID": "role", "IGLU_VAULT_SECRET_ID_FILE": secretID}
	for name, c := range map[string]struct {
		env      map[string]string
		problems []string // what each names
		data     string
	}{
		"none":             {},
		"Key Vault":        {env: map[string]string{"AZURE_KEYVAULT_URL": "https://firm.vault.azure.net"}, data: "azure"},
		"Key Vault, http":  {env: map[string]string{"AZURE_KEYVAULT_URL": "http://firm.vault.azure.net"}, problems: []string{"AZURE_KEYVAULT_URL"}},
		"Vault":            {env: kv, data: "secret/data/iglu/"},
		"elsewhere":        {env: with(kv, map[string]string{"IGLU_VAULT_MOUNT": "kv/desk/", "IGLU_VAULT_PREFIX": "/"}), data: "kv/desk/data/"},
		"both":             {env: with(kv, map[string]string{"AZURE_KEYVAULT_URL": "https://firm.vault.azure.net"}), problems: []string{"AZURE_KEYVAULT_URL and IGLU_VAULT_ADDR"}},
		"http":             {env: with(kv, map[string]string{"IGLU_VAULT_ADDR": "http://vault.firm.example:8200"}), problems: []string{"IGLU_VAULT_ADDR"}},
		"paths":            {env: with(kv, map[string]string{"IGLU_VAULT_MOUNT": "../sys", "IGLU_VAULT_PREFIX": "a b"}), problems: []string{"IGLU_VAULT_MOUNT", "IGLU_VAULT_PREFIX"}},
		"nobody":           {env: map[string]string{"IGLU_VAULT_ADDR": "https://vault.firm.example"}, problems: []string{"IGLU_VAULT_ROLE_ID", "IGLU_VAULT_SECRET_ID_FILE"}},
		"empty secret ID":  {env: with(kv, map[string]string{"IGLU_VAULT_SECRET_ID_FILE": empty}), problems: []string{"IGLU_VAULT_SECRET_ID_FILE"}},
		"no authority":     {env: with(kv, map[string]string{"IGLU_VAULT_CA_FILE": secretID}), problems: []string{"IGLU_VAULT_CA_FILE"}},
		"no such ca file":  {env: with(kv, map[string]string{"IGLU_VAULT_CA_FILE": gone}), problems: []string{"IGLU_VAULT_CA_FILE"}},
		"only a namespace": {env: map[string]string{"IGLU_VAULT_NAMESPACE": "desk"}},
	} {
		vault, problems := FromEnv(func(k string) string { return c.env[k] })
		if len(problems) != len(c.problems) {
			t.Errorf("%s: problems %q", name, problems)
			continue
		}
		for i, p := range problems {
			if !strings.HasPrefix(p, c.problems[i]) {
				t.Errorf("%s: problem %q", name, p)
			}
		}
		var data string
		switch v := vault.(type) {
		case *KeyVault:
			data = "azure"
		case *KVStore:
			data = v.data
		}
		if data != c.data {
			t.Errorf("%s: reads %q, want %q", name, data, c.data)
		}
	}
}

// with returns env with more.
func with(env, more map[string]string) map[string]string {
	out := maps.Clone(env)
	maps.Copy(out, more)
	return out
}
