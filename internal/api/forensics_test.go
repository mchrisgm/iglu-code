package api

import (
	"archive/tar"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/forensics"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
)

func TestSecurityWritesASignedForensicBundleOfAQuarantinedIgloo(t *testing.T) {
	ctx := context.Background()
	s, pool := changeServer(t)
	fake := proxmox.NewFake(9000)
	upid, err := fake.Clone(ctx, proxmox.CloneRequest{Node: proxmox.FakeNode, Template: 9000, NewID: 20001, Hostname: "iglu-x"})
	if err == nil {
		err = fake.Wait(ctx, upid)
	}
	if err != nil {
		t.Fatal(err)
	}
	s.igloos = igloos.New(pool, fake, s.audit, nil, 20000, 29999)
	dir := t.TempDir()
	s.forensics = &forensics.Exporter{Pool: pool, Audit: s.audit, Keys: s.export.Keys, Igloos: s.igloos, Now: time.Now}
	jane := signIn(t, s, "microsoft", "jane")   // helpdesk: may quarantine, may not export
	harry := signIn(t, s, "microsoft", "harry") // security: forensics.export
	signIn(t, s, "microsoft", "alice")
	var id string
	if err := pool.QueryRow(ctx, `INSERT INTO igloos (owner_id, name, status, vmid, node)
		SELECT id, 'alpha', 'stopped', 20001, $1 FROM users WHERE display_name = 'Alice Adams' RETURNING id::text`, proxmox.FakeNode).Scan(&id); err != nil {
		t.Fatal(err)
	}
	base := "/api/admin/igloos/" + id

	if rec := send(s, http.MethodPost, base+"/forensic-export", `{"reason":"Case 41"}`, harry); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "not_quarantined") {
		t.Errorf("before quarantine = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, base+"/quarantine", `{"reason":"Odd traffic"}`, jane); rec.Code != http.StatusOK {
		t.Fatalf("quarantine = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, base+"/forensic-export", `{"reason":"Case 41"}`, jane); rec.Code != http.StatusForbidden {
		t.Errorf("helpdesk export = %d", rec.Code)
	}
	if rec := send(s, http.MethodPost, base+"/forensic-export", `{"reason":"Case 41"}`, harry); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "exports_off") {
		t.Errorf("without a path = %d %s", rec.Code, rec.Body)
	}
	s.forensics.Dir = dir
	// The connection log is in the database, so a restart or a second server loses nothing.
	if _, err := pool.Exec(ctx, `INSERT INTO egress_decisions (igloo_id, user_id, host, port, reason, minute, count)
		SELECT id, owner_id, 'evil.example', 443, 'not_allowed', '2026-12-21T10:00:00Z', 3 FROM igloos WHERE id::text = $1`, id); err != nil {
		t.Fatal(err)
	}
	rec := send(s, http.MethodPost, base+"/forensic-export", `{"reason":"Case 41"}`, harry)
	if rec.Code != http.StatusCreated {
		t.Fatalf("export = %d %s", rec.Code, rec.Body)
	}
	got := decode[ForensicBundle](t, rec)
	if !strings.HasPrefix(got.File, dir) || len(got.NotIncluded) == 0 {
		t.Errorf("bundle %+v", got)
	}
	if info, err := os.Stat(got.File); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("file %v %v", info, err)
	}

	files := readTar(t, got.File)
	var m forensics.Manifest
	if err := json.Unmarshal(files["manifest.json"], &m); err != nil {
		t.Fatal(err)
	}
	public, _ := base64.StdEncoding.DecodeString(m.PublicKey)
	sig, _ := base64.StdEncoding.DecodeString(strings.TrimSpace(string(files["manifest.sig"])))
	if !ed25519.Verify(public, files["manifest.json"], sig) {
		t.Error("the manifest's signature does not verify")
	}
	if m.IglooID != id || m.Reason != "Case 41" || len(m.Files) != len(files)-2 {
		t.Errorf("manifest %+v, %d files in the tar", m, len(files))
	}
	if slices.ContainsFunc(m.NotIncluded, func(n forensics.Missing) bool { return n.What == "connection log" }) {
		t.Errorf("not_included %+v", m.NotIncluded)
	}
	if c := string(files["connections.json"]); !strings.Contains(c, "evil.example") || !strings.Contains(c, "not_allowed") {
		t.Errorf("connections.json %s", c)
	}
	for _, f := range m.Files {
		sum := sha256.Sum256(files[f.Path])
		if hex.EncodeToString(sum[:]) != f.SHA256 {
			t.Errorf("%s does not match its hash", f.Path)
		}
	}
	for _, want := range []string{"igloo.json", "save-points.json", "events.json", "audit.json", "egress.json", "connections.json"} {
		if _, ok := files[want]; !ok {
			t.Errorf("no %s", want)
		}
	}
	if !strings.Contains(string(files["audit.json"]), "igloo.quarantine") || !strings.Contains(string(files["save-points.json"]), "forensic-") {
		t.Error("the quarantine's audit event or forensic save point is missing")
	}
	var n int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM audit_events WHERE action = 'igloo.forensic_export' AND target_id = $1", id).Scan(&n); err != nil || n != 1 {
		t.Errorf("%d igloo.forensic_export records, %v", n, err)
	}
}

func readTar(t *testing.T, path string) map[string][]byte {
	t.Helper()
	f, err := os.Open(path) //nolint:gosec // the test's own temporary directory
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	out := map[string][]byte{}
	tr := tar.NewReader(f)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		if out[h.Name], err = io.ReadAll(tr); err != nil {
			t.Fatal(err)
		}
	}
}
