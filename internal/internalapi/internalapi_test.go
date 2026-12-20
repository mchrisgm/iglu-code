package internalapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/keyring"
	"github.com/mchrisgm/iglu-code/internal/network"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
)

// TestRoutesMatchOpenAPI is the spec §3 route check for the internal
// listener: exactly the routes tagged internal.
func TestRoutesMatchOpenAPI(t *testing.T) {
	raw, err := os.ReadFile("../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Paths map[string]map[string]struct {
			Tags []string `yaml:"tags"`
		} `yaml:"paths"`
	}
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	var inSpec []string
	for path, item := range doc.Paths {
		for method, op := range item {
			if slices.Contains(op.Tags, "internal") {
				inSpec = append(inSpec, strings.ToUpper(method)+" "+path)
			}
		}
	}
	s, _ := New(nil)
	inCode := slices.Clone(s.routes)
	slices.Sort(inSpec)
	slices.Sort(inCode)
	if len(inSpec) == 0 || !slices.Equal(inSpec, inCode) {
		t.Errorf("routes differ\n in api/openapi.yaml: %q\n in code:             %q", inSpec, inCode)
	}
}

var testNetwork = network.Config{
	Subnet: netip.MustParsePrefix("10.77.0.0/24"), Bridge: "vmbr1", Gateway: netip.MustParseAddr("10.77.0.1"),
	Internal: netip.MustParseAddr("10.77.0.2"), DNS: netip.MustParseAddr("10.77.0.1"),
}

const enrolKey = "a-template-build-enrolment-key-of-enough-length"

// startingIgloo builds one igloo on the mock Proxmox up to starting, from a
// template registered with enrolKey, and returns the service and its MAC.
func startingIgloo(t *testing.T) (*igloos.Service, string) {
	t.Helper()
	ctx := context.Background()
	pool, err := store.Open(ctx, storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := store.Prepare(ctx, pool); err != nil {
		t.Fatal(err)
	}
	keys, err := keyring.Parse("k1:" + base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	svc := igloos.New(pool, proxmox.NewFake(9000), audit.New(pool, keys), keys, 20000, 20099)
	if err := igloos.RegisterTemplate(ctx, pool, igloos.Template{ID: "base", Version: "1", Name: "Base", Flavour: "base", VMID: 9000, BuildID: "b1"}, enrolKey); err != nil {
		t.Fatal(err)
	}
	var owner string
	if err := pool.QueryRow(ctx, "INSERT INTO users (display_name) VALUES ('Olga') RETURNING id::text").Scan(&owner); err != nil {
		t.Fatal(err)
	}
	var id string
	err = pool.QueryRow(ctx, `INSERT INTO igloos (owner_id, name, template_id, template_version, settings_json)
		VALUES ($1, 'enrol-me', 'base', '1', '{"igloos.cores":1,"igloos.memory_mb":1024,"igloos.disk_gb":8}') RETURNING id::text`, owner).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := igloos.NewProvisioner(svc, testNetwork, "", "").Next(ctx); err != nil {
		t.Fatal(err)
	}
	var mac string
	if err := pool.QueryRow(ctx, "SELECT mac::text FROM igloos WHERE id = $1", id).Scan(&mac); err != nil {
		t.Fatal(err)
	}
	return svc, mac
}

func enrol(h http.Handler, from, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/internal/enrol", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = from + ":40000"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestAnIglooEnrolsOverTheInternalListener(t *testing.T) {
	svc, mac := startingIgloo(t)
	_, h := New(svc)
	// The agent's own request type, so the two sides cannot drift apart.
	raw, _ := json.Marshal(agentapi.EnrolRequest{MAC: mac, EnrolKey: enrolKey, TemplateBuildID: "b1", CertSHA256: strings.Repeat("ab", 32)})
	body := string(raw)

	if rec := enrol(h, "10.77.0.4", body); rec.Code != http.StatusForbidden || strings.Contains(rec.Body.String(), "address") {
		t.Errorf("from another address: %d %s", rec.Code, rec.Body)
	}
	rec := enrol(h, "10.77.0.3", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	var out agentapi.Credentials
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || len(out.Token) != 43 || len(out.Control) != 43 || out.Token == out.Control {
		t.Errorf("credentials %+v, %v", out, err)
	}
	if rec.Header().Get("X-Request-ID") == "" {
		t.Error("no request id: the standard chain is missing")
	}
	if rec := enrol(h, "10.77.0.3", `{"mac":`); rec.Code != http.StatusBadRequest {
		t.Errorf("a broken body gave %d", rec.Code)
	}
}

func TestEachIglooAddressIsRateLimited(t *testing.T) {
	_, h := New(nil)
	var last int
	for range RatePerMinute + 1 {
		last = enrol(h, "10.77.0.5", `{}`).Code
	}
	if last != http.StatusTooManyRequests {
		t.Errorf("call %d gave %d", RatePerMinute+1, last)
	}
	if code := enrol(h, "10.77.0.6", `{}`).Code; code == http.StatusTooManyRequests {
		t.Error("another igloo was limited too")
	}
}

func TestAnEnrolledAgentDownloadsPublishedRuntimes(t *testing.T) {
	svc, mac := startingIgloo(t)
	s, h := New(svc)
	raw, _ := json.Marshal(agentapi.EnrolRequest{MAC: mac, EnrolKey: enrolKey, TemplateBuildID: "b1", CertSHA256: strings.Repeat("ab", 32)})
	var creds agentapi.Credentials
	if err := json.Unmarshal(enrol(h, "10.77.0.3", string(raw)).Body.Bytes(), &creds); err != nil {
		t.Fatal(err)
	}
	published := strings.Repeat("1", 64)
	file := t.TempDir() + "/" + published
	if err := os.WriteFile(file, []byte("python build"), 0o600); err != nil {
		t.Fatal(err)
	}
	s.Artifact = func(_ context.Context, sha string) (string, error) {
		if sha == published {
			return file, nil
		}
		return "", nil
	}
	get := func(from, token, sha string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/internal/runtimes/"+sha, nil)
		req.RemoteAddr = from + ":40000"
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	if rec := get("10.77.0.3", creds.Token, published); rec.Code != http.StatusOK || rec.Body.String() != "python build" ||
		rec.Header().Get("Content-Type") != "application/octet-stream" {
		t.Errorf("download: %d %q", rec.Code, rec.Body)
	}
	for _, c := range []struct {
		what, from, token, sha string
		want                   int
	}{
		{"no token", "10.77.0.3", "", published, http.StatusForbidden},
		{"the control token", "10.77.0.3", creds.Control, published, http.StatusForbidden},
		{"another address", "10.77.0.4", creds.Token, published, http.StatusForbidden},
		{"not published", "10.77.0.3", creds.Token, strings.Repeat("2", 64), http.StatusNotFound},
		{"not a checksum", "10.77.0.3", creds.Token, "..%2fetc", http.StatusNotFound},
	} {
		if rec := get(c.from, c.token, c.sha); rec.Code != c.want {
			t.Errorf("%s: %d %s, want %d", c.what, rec.Code, rec.Body, c.want)
		}
	}
}
