package main

import (
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ProtonMail/go-crypto/openpgp"
	"github.com/ProtonMail/go-crypto/openpgp/clearsign"
	"github.com/ProtonMail/go-crypto/openpgp/packet"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/runtimes"
	"github.com/mchrisgm/iglu-code/internal/settings"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// mockRuntimes is the mock's runtime catalogue (spec §30): Python 3.11
// deprecated, 3.12 the default, 3.13, Node 20 and 22, a blocked Python and
// an imported version nobody has published yet. The checksums are made up.
var mockRuntimes = []struct {
	lang, version, status, notes string
	eol                          time.Time
}{
	{"python", "3.13.1", "supported", "", time.Date(2029, 10, 31, 0, 0, 0, 0, time.UTC)},
	{"python", "3.12.8", "current", "The firm default.", time.Date(2028, 10, 31, 0, 0, 0, 0, time.UTC)},
	{"python", "3.12.7", "blocked", "CVE-2026-49001 in the bundled OpenSSL; 3.12.8 fixes it.", time.Date(2028, 10, 31, 0, 0, 0, 0, time.UTC)},
	{"python", "3.11.11", "deprecated", "", time.Date(2027, 10, 31, 0, 0, 0, 0, time.UTC)},
	{"node", "22.12.0", "current", "", time.Date(2027, 4, 30, 0, 0, 0, 0, time.UTC)},
	{"node", "20.18.1", "supported", "", time.Date(2026, 4, 30, 0, 0, 0, 0, time.UTC)},
	{"ruff", "0.8.4", "current", "", time.Time{}},
	{"python", "3.14.0", "", "Imported, waiting to be published.", time.Date(2030, 10, 31, 0, 0, 0, 0, time.UTC)},
}

// seedMockRuntimes fills the runtime catalogue in mock mode. It runs at
// every start, so it puts the mock's statuses back.
func seedMockRuntimes(ctx context.Context, pool *pgxpool.Pool) error {
	q, svc := store.New(pool), runtimes.New(pool)
	for _, r := range mockRuntimes {
		sum := sha256.Sum256([]byte(r.lang + r.version))
		if err := q.UpsertRuntime(ctx, store.UpsertRuntimeParams{
			Lang: r.lang, Version: r.version, ArtifactRef: hex.EncodeToString(sum[:]), Sha256: hex.EncodeToString(sum[:]),
			SignatureOk: r.lang == "node", EolDate: pgtype.Date{Time: r.eol, Valid: !r.eol.IsZero()}, Notes: r.notes, ScanJson: mockRuntimeScan(r.lang, r.version),
		}); err != nil {
			return err
		}
		if r.status == "" {
			continue
		}
		statuses := []string{r.status}
		if r.status == "blocked" || r.status == "deprecated" {
			statuses = []string{"supported", r.status} // published first
		}
		for _, status := range statuses {
			if _, err := svc.SetStatus(ctx, r.lang, r.version, status, ""); err != nil {
				return err
			}
		}
	}
	// Blocked a few days ago, so its igloo is inside the grace period (§30).
	if _, err := pool.Exec(ctx, `UPDATE runtimes SET blocked_at = now() - interval '3 days' WHERE lang = 'python' AND version = '3.12.7'`); err != nil {
		return err
	}
	// Alice's igloo still on it. Added once: after that it is hers to delete.
	if _, err := pool.Exec(ctx, `WITH ig AS (
			INSERT INTO igloos (id, owner_id, name, template_id, template_version, settings_json, runtimes_json)
			SELECT '00000000-0000-4000-8000-000000003127', user_id, 'old-python', 'base', '2026.12.1',
				'{"igloos.cores":1,"igloos.memory_mb":1024,"igloos.disk_gb":8}', '{"python":{"version":"3.12.7","source":"user"}}'
			FROM identities WHERE provider = 'microsoft' AND subject = 'mock-oid-alice'
				AND NOT EXISTS (SELECT 1 FROM runtime_rollouts)
			RETURNING id)
		INSERT INTO igloo_runtimes (igloo_id, lang, version, source) SELECT id, 'python', '3.12.7', 'user' FROM ig`); err != nil {
		return err
	}
	// 3.12.8 replacing the blocked 3.12.7, a quarter of the way through its
	// patch rollout, so Admin → Runtimes shows one (spec §12.22). Seeded once.
	_, err := pool.Exec(ctx, `INSERT INTO runtime_rollouts (lang, version, stage, started_at, stage_at)
		VALUES ('python', '3.12.8', 25, now() - interval '30 hours', now() - interval '6 hours') ON CONFLICT DO NOTHING`)
	return err
}

// mockRuntimeScan is a made-up import scan: the blocked Python has the
// critical its notes name, the others a few low findings or none.
func mockRuntimeScan(lang, version string) json.RawMessage {
	sum := igloos.ScanSummary{Scanner: "trivy", Counts: map[string]int{}, Fixable: map[string]int{}, Top: []igloos.CVE{}}
	switch {
	case lang == "python" && version == "3.12.7":
		sum.Counts["critical"], sum.Fixable["critical"] = 1, 1
		sum.Top = append(sum.Top, igloos.CVE{ID: "CVE-2026-49001", Package: "openssl", Installed: "3.0.15", Fixed: "3.0.16", Severity: "critical"})
	case lang == "python" || lang == "node":
		sum.Counts["low"] = 2
		sum.Top = append(sum.Top, igloos.CVE{ID: "CVE-2025-31115", Package: "xz-utils", Installed: "5.4.1", Severity: "low"},
			igloos.CVE{ID: "CVE-2024-56433", Package: "shadow", Installed: "4.13", Severity: "low"})
	}
	raw, _ := json.Marshal(sum)
	return raw
}

// mockRuntimeImports lets the mock import runtimes and check for updates
// with nothing external (spec §30). Every download answers "iglu mock
// runtime <its URL>", so the checksum to give is that text's SHA-256. An
// address ending .asc or .sig answers a signature of the address without
// it, and a Node.js SHASUMS256.txt(.asc) lists, signed, the Linux x64 build
// in its folder, all by a key made at start that stands in for every
// upstream that signs. The release indexes offer one newer version of each
// language (mockIndexes). Scans find nothing. The store is a folder under
// the system's temporary folder unless runtimes.store_dir names one.
func mockRuntimeImports(ctx context.Context, config *settings.Service, svc *runtimes.Service) error {
	key, err := openpgp.NewEntity("Iglu mock upstream", "", "", &packet.Config{Algorithm: packet.PubKeyAlgoEdDSA})
	if err != nil {
		return err
	}
	svc.Client = &http.Client{Transport: mockUpstream{key}}
	svc.Scanner = func(context.Context, string) (json.RawMessage, error) { return mockRuntimeScan("", ""), nil }
	for lang, signer := range svc.Signers {
		svc.Signers[lang] = runtimes.Signer{Keys: openpgp.EntityList{key}, Sums: signer.Sums}
	}
	var dir string
	if err := config.Decode("runtimes.store_dir", &dir); err != nil || dir != "" {
		return err
	}
	dir = filepath.Join(os.TempDir(), "iglu-mock-runtimes")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	raw, _ := json.Marshal(dir)
	return config.Set(ctx, "runtimes.store_dir", raw)
}

// mockSum is the SHA-256 of what the mock upstream answers for link.
func mockSum(link string) string {
	sum := sha256.Sum256([]byte("iglu mock runtime " + link))
	return hex.EncodeToString(sum[:])
}

// mockSum512 is the SHA-512 of the same, for .NET, which publishes no SHA-256.
func mockSum512(link string) string {
	sum := sha512.Sum512([]byte("iglu mock runtime " + link))
	return hex.EncodeToString(sum[:])
}

// mockIndexes are the mock's upstream release indexes, shaped as the real
// ones (internal/runtimes/updates.go), each offering a version newer than
// the mock catalogue's.
func mockIndexes() map[string]string {
	const (
		pbs      = "https://github.com/astral-sh/python-build-standalone/releases/download/20261215"
		jdk      = "https://github.com/adoptium/temurin21-binaries/releases/download/jdk-21.0.13.1%2B2/OpenJDK21U-jdk_x64_linux_hotspot_21.0.13.1_2.tar.gz"
		rust     = "https://static.rust-lang.org/dist/2026-11-27/rust-1.100.1-x86_64-unknown-linux-gnu.tar.xz"
		dotnet   = "https://builds.dotnet.microsoft.com/dotnet/Sdk/10.0.405/dotnet-sdk-10.0.405-linux-x64.tar.gz"
		dotnet10 = "https://builds.dotnet.microsoft.com/dotnet/release-metadata/10.0/releases.json"
	)
	py := pbs + "/cpython-3.13.18%2B20261215-x86_64-unknown-linux-gnu-install_only.tar.gz"
	return map[string]string{
		"https://nodejs.org/dist/index.json":                                  `[{"version":"v24.24.0"},{"version":"v22.24.0"}]`,
		"https://raw.githubusercontent.com/nodejs/Release/main/schedule.json": `{"v22":{"end":"2027-04-30"},"v24":{"end":"2028-04-30"}}`,
		"https://raw.githubusercontent.com/astral-sh/python-build-standalone/latest-release/latest-release.json": `{"version":1,"tag":"20261215",` +
			`"release_url":"https://github.com/astral-sh/python-build-standalone/releases/tag/20261215","asset_url_prefix":"` + pbs + `"}`,
		"https://peps.python.org/api/release-cycle.json": `{"3.13":{"status":"bugfix","end_of_life":"2029-10"}}`,
		pbs + "/SHA256SUMS": mockSum(py) + "  cpython-3.13.18+20261215-x86_64-unknown-linux-gnu-install_only.tar.gz\n",
		"https://go.dev/dl/?mode=json": `[{"version":"go1.27.5","stable":true,"files":[{"filename":"go1.27.5.linux-amd64.tar.gz","os":"linux","arch":"amd64","kind":"archive","sha256":"` +
			mockSum("https://go.dev/dl/go1.27.5.linux-amd64.tar.gz") + `"}]}]`,
		"https://api.adoptium.net/v3/info/available_releases": `{"available_lts_releases":[21],"most_recent_feature_release":21}`,
		"https://api.adoptium.net/v3/assets/latest/21/hotspot?architecture=x64&image_type=jdk&os=linux&vendor=eclipse": `[{"release_name":"jdk-21.0.13.1+2",` +
			`"release_link":"https://github.com/adoptium/temurin21-binaries/releases/tag/jdk-21.0.13.1%2B2","binary":{"package":{"link":"` + jdk +
			`","checksum":"` + mockSum(jdk) + `","signature_link":"` + jdk + `.sig"}}}]`,
		"https://static.rust-lang.org/dist/channel-rust-stable.toml": "[pkg.rust]\nversion = \"1.100.1 (20ddd0171 2026-11-25)\"\n" +
			"[pkg.rust.target.x86_64-unknown-linux-gnu]\nxz_url = \"" + rust + "\"\nxz_hash = \"" + mockSum(rust) + "\"\n",
		"https://builds.dotnet.microsoft.com/dotnet/release-metadata/releases-index.json": `{"releases-index":[{"support-phase":"active",` +
			`"eol-date":"2028-11-14","releases.json":"` + dotnet10 + `"},{"support-phase":"eol","eol-date":"2026-11-10","releases.json":"x"}]}`,
		dotnet10: `{"releases":[{"release-notes":"https://github.com/dotnet/core/blob/main/release-notes/10.0/10.0.5/10.0.5.md",` +
			`"sdk":{"version":"10.0.405","files":[{"name":"dotnet-sdk-linux-x64.tar.gz","rid":"linux-x64","url":"` + dotnet +
			`","hash":"` + mockSum512(dotnet) + `"}]}}]}`,
		"https://cdn.posit.co/r/versions.json": `{"r_versions":["4.6.2","devel"]}`,
	}
}

type mockUpstream struct{ key *openpgp.Entity }

func (m mockUpstream) RoundTrip(req *http.Request) (*http.Response, error) {
	link := req.URL.String()
	body, indexed := mockIndexes()[link]
	if !indexed {
		body = "iglu mock runtime " + link
	}
	if dir, ok := strings.CutSuffix(link, "/SHASUMS256.txt"); ok {
		v := dir[strings.LastIndex(dir, "/")+1:]
		body = mockSum(dir+"/node-"+v+"-linux-x64.tar.xz") + "  node-" + v + "-linux-x64.tar.xz\n"
	} else if dir, ok := strings.CutSuffix(link, "/SHASUMS256.txt.asc"); ok {
		v := dir[strings.LastIndex(dir, "/")+1:]
		var out strings.Builder
		w, err := clearsign.Encode(&out, m.key.PrivateKey, nil)
		if err != nil {
			return nil, err
		}
		_, _ = io.WriteString(w, mockSum(dir+"/node-"+v+"-linux-x64.tar.xz")+"  node-"+v+"-linux-x64.tar.xz\n")
		if err := w.Close(); err != nil {
			return nil, err
		}
		body = out.String()
	} else if signed, ok := strings.CutSuffix(link, ".asc"); ok || strings.HasSuffix(link, ".sig") {
		if !ok {
			signed = strings.TrimSuffix(link, ".sig")
		}
		var sig strings.Builder
		if err := openpgp.ArmoredDetachSign(&sig, m.key, strings.NewReader("iglu mock runtime "+signed), nil); err != nil {
			return nil, err
		}
		body = sig.String()
	}
	return &http.Response{StatusCode: http.StatusOK, Status: "200 OK", Body: io.NopCloser(strings.NewReader(body)),
		ContentLength: int64(len(body)), Request: req}, nil
}
