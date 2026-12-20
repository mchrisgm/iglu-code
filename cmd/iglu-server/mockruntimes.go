package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ProtonMail/go-crypto/openpgp"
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
	return nil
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

// mockRuntimeImports lets the mock import runtimes with nothing external
// (spec §30): every download answers "iglu mock runtime <its URL>", so the
// checksum to give is that text's SHA-256; an address ending .asc or .sig
// answers a signature of the address without it, by a key made at start
// that stands in for every upstream that signs. Scans find nothing. The store is a folder under
// the system's temporary folder unless runtimes.store_dir names one.
func mockRuntimeImports(ctx context.Context, config *settings.Service, svc *runtimes.Service) error {
	key, err := openpgp.NewEntity("Iglu mock upstream", "", "", &packet.Config{Algorithm: packet.PubKeyAlgoEdDSA})
	if err != nil {
		return err
	}
	svc.Client = &http.Client{Transport: mockUpstream{key}}
	svc.Scanner = func(context.Context, string) (json.RawMessage, error) { return mockRuntimeScan("", ""), nil }
	for lang := range svc.Signers {
		svc.Signers[lang] = runtimes.Signer{Keys: openpgp.EntityList{key}}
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

type mockUpstream struct{ key *openpgp.Entity }

func (m mockUpstream) RoundTrip(req *http.Request) (*http.Response, error) {
	link := req.URL.String()
	body := "iglu mock runtime " + link
	if signed, ok := strings.CutSuffix(link, ".asc"); ok || strings.HasSuffix(link, ".sig") {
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
