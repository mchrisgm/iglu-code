package secrets

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/mchrisgm/iglu-code/internal/metrics"
)

const (
	// kvTimeout bounds one call to the store.
	kvTimeout = 10 * time.Second
	// An unreachable store is asked again after unreachableFor. A refused
	// secret ID waits for refusedFor, or until the file holds another one: both
	// products lock a role for 15 minutes after five refusals close together.
	unreachableFor = 5 * time.Second
	refusedFor     = 5 * time.Minute
	// A refused read signs in again when the token is older than this, as it
	// may have been revoked. A newer one is refused by the store's policy.
	freshFor = time.Minute
	// maxKVAnswer is above the 1 MiB both products take for a secret.
	maxKVAnswer = 2 << 20
)

// KVStore reads HashiCorp Vault or OpenBao, whose key/value engine (version
// 2) and AppRole sign-in are the same (spec §37). It only reads.
type KVStore struct {
	base, data, namespace string // data is the path before a secret's name
	roleID, secretIDFile  string
	http                  *http.Client
	now                   func() time.Time

	mu    sync.Mutex
	token string
	// The token was issued at since for full, and is renewed from renewAt on.
	since, renewAt, until time.Time
	full                  time.Duration
	// The last sign-in failed with failure, using the secret ID tried.
	failure error
	tried   string
	retryAt time.Time
}

// KVConfig is where the store is and who Iglu is there.
type KVConfig struct {
	Address, Mount, Prefix, Namespace string
	RoleID, SecretIDFile              string
	CAFile                            string // empty trusts the system's authorities
}

// NewKVStore returns a KVStore. It does not contact the store.
func NewKVStore(cfg KVConfig) (*KVStore, error) {
	tlsConfig := &tls.Config{MinVersion: tls.VersionTLS12}
	if cfg.CAFile != "" {
		pem, err := os.ReadFile(cfg.CAFile)
		if err != nil {
			return nil, fmt.Errorf("the certificate authority: %w", err)
		}
		tlsConfig.RootCAs = x509.NewCertPool()
		if !tlsConfig.RootCAs.AppendCertsFromPEM(pem) {
			return nil, errors.New("the certificate authority's file holds no PEM certificate")
		}
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSClientConfig = tlsConfig
	data := strings.Trim(cfg.Mount, "/") + "/data/"
	if prefix := strings.Trim(cfg.Prefix, "/"); prefix != "" {
		data += prefix + "/"
	}
	return &KVStore{base: cfg.Address + "/v1/", data: data, namespace: cfg.Namespace, roleID: cfg.RoleID, secretIDFile: cfg.SecretIDFile,
		now: time.Now,
		http: &http.Client{Timeout: kvTimeout, Transport: metrics.Transport{Next: transport, System: metrics.To(metrics.Vault)},
			// A redirect would take the token to another address.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}, nil
}

// Secret implements Vault: the field "value" of the secret's current version.
func (v *KVStore) Secret(ctx context.Context, name string) (string, error) {
	if !vaultName.MatchString(name) {
		return "", ErrNoSecret
	}
	token, err := v.signedIn(ctx, "")
	if err != nil {
		return "", err
	}
	a, err := v.call(ctx, http.MethodGet, v.data+name, token, nil)
	if err == nil && a.status == http.StatusForbidden {
		again, failed := v.signedIn(ctx, token)
		if failed != nil {
			return "", failed
		}
		if again != token {
			a, err = v.call(ctx, http.MethodGet, v.data+name, again, nil)
		}
	}
	switch {
	case err != nil:
		return "", err
	case a.status == http.StatusNotFound && len(a.Errors) == 0: // never written, or its current version is deleted
		return "", ErrNoSecret
	case a.status != http.StatusOK:
		return "", fmt.Errorf("secrets: reading %s%s: %w", v.data, name, a.refusal())
	}
	var value string
	if raw, ok := a.Data.Data["value"]; !ok || json.Unmarshal(raw, &value) != nil {
		return "", fmt.Errorf("%w: %s%s has no text in the field “value”", ErrNoSecret, v.data, name)
	}
	metrics.SecretsFetched.Inc()
	return value, nil
}

// signedIn returns a token that lives, renewing it in the last third of its
// life and signing in when there is none. refused is a token the store has
// just refused; the same one comes back when signing in again cannot help.
func (v *KVStore) signedIn(ctx context.Context, refused string) (string, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	now := v.now()
	if v.token != "" && now.Before(v.renewAt) && (v.token != refused || now.Sub(v.since) < freshFor) {
		return v.token, nil
	}
	// Not the caller's context: others wait for this answer too.
	ctx = context.WithoutCancel(ctx)
	if v.token != "" && v.token != refused && now.Before(v.until) {
		a, err := v.call(ctx, http.MethodPost, "auth/token/renew-self", v.token, struct{}{})
		// Near its longest life a token gets ever less; then a new one is due.
		if err == nil && a.status == http.StatusOK && 2*a.lease() > v.full {
			v.lives(now, a.lease())
			return v.token, nil
		}
	}
	raw, err := os.ReadFile(v.secretIDFile)
	if err != nil {
		return "", fmt.Errorf("secrets: the secret ID for the secrets store: %w", err)
	}
	secretID := strings.TrimSpace(string(raw))
	if v.failure != nil && secretID == v.tried && now.Before(v.retryAt) {
		return "", v.failure
	}
	a, err := v.call(ctx, http.MethodPost, "auth/approle/login", "", map[string]string{"role_id": v.roleID, "secret_id": secretID})
	wait := unreachableFor
	if err == nil && (a.status != http.StatusOK || a.Auth.ClientToken == "") {
		err = fmt.Errorf("secrets: signing in to the secrets store: %w", a.refusal())
		if a.status == http.StatusBadRequest || a.status == http.StatusForbidden {
			wait = refusedFor
		}
	}
	if err != nil {
		// From now, not from before the call: a store that hangs takes longer than wait to fail.
		v.failure, v.tried, v.retryAt = err, secretID, v.now().Add(wait)
		if !now.Before(v.renewAt) { // else the token still serves the secrets it may read
			v.token = ""
		}
		return "", err
	}
	v.token, v.since, v.full, v.failure = a.Auth.ClientToken, now, a.lease(), nil
	v.lives(now, v.full)
	return v.token, nil
}

func (v *KVStore) lives(now time.Time, lease time.Duration) {
	v.renewAt, v.until = now.Add(lease*2/3), now.Add(lease)
}

// kvAnswer is the part of the store's answers that Iglu reads.
type kvAnswer struct {
	status int
	Errors []string `json:"errors"`
	Auth   struct {
		ClientToken   string `json:"client_token"`
		LeaseDuration int64  `json:"lease_duration"`
	} `json:"auth"`
	Data struct {
		Data map[string]json.RawMessage `json:"data"`
	} `json:"data"`
}

func (a kvAnswer) lease() time.Duration { return time.Duration(a.Auth.LeaseDuration) * time.Second }

// refusal says what the store answered. Its errors name paths and reasons,
// never a value.
func (a kvAnswer) refusal() error {
	if len(a.Errors) == 0 {
		return fmt.Errorf("the secrets store answered %d", a.status)
	}
	return fmt.Errorf("the secrets store answered %d: %s", a.status, strings.Join(strings.Fields(strings.Join(a.Errors, "; ")), " "))
}

func (v *KVStore) call(ctx context.Context, method, path, token string, body any) (kvAnswer, error) {
	var a kvAnswer
	var in io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return a, err
		}
		in = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, v.base+path, in)
	if err != nil {
		return a, fmt.Errorf("secrets: %w", err)
	}
	if token != "" {
		req.Header.Set("X-Vault-Token", token)
	}
	if v.namespace != "" {
		req.Header.Set("X-Vault-Namespace", v.namespace)
	}
	resp, err := v.http.Do(req)
	if err != nil {
		return a, fmt.Errorf("secrets: the secrets store does not answer: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	a.status = resp.StatusCode
	// An answer that is no JSON, such as a proxy's, is told by its status. The
	// decoder's error could quote a value, so it is not passed on.
	if json.NewDecoder(io.LimitReader(resp.Body, maxKVAnswer)).Decode(&a) != nil && a.status == http.StatusOK {
		return a, errors.New("secrets: the secrets store's answer cannot be read")
	}
	return a, nil
}
