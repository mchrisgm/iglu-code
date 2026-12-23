package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/settings"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
)

// fakePacker stands in for Packer: it keeps what it was run with, and writes
// what the real one leaves after a build.
const fakePacker = `#!/bin/sh
set -eu
echo "$*" >>"$SEEN/args"
[ "$1" = build ] || exit 0
env >"$SEEN/env"
cp vars.pkrvars.json ssh.key "$SEEN/"
cp -RLT files "$SEEN/files"
[ ! -e "$SEEN/fail" ] || { echo "Error creating VM"; exit 1; }
out=$(sed -n 's/.*"out":"\([^"]*\)".*/\1/p' vars.pkrvars.json)
echo '{"agent": "1.2.3", "apps": ["vscode"], "dpkg": [{"name": "bash", "version": "5.2"}]}' >"$out/manifest.json"
echo '{"bomFormat": "CycloneDX", "specVersion": "1.6", "components": []}' >"$out/sbom.cdx.json"
echo '{"SchemaVersion": 2, "Results": []}' >"$out/scan.json"
echo '{"builds": [{"artifact_id": "101"}, {"artifact_id": "9100"}]}' >"$out/packer.json"
echo "a template was created: 9100"
`

func TestATemplateIsBuiltWithPackerRegisteredAndScanned(t *testing.T) {
	ctx := context.Background()
	url := storetest.NewDatabase(t)
	pool, err := store.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := store.Prepare(ctx, pool); err != nil {
		t.Fatal(err)
	}
	config := settings.New(pool)
	set := func(key, value string) {
		t.Helper()
		if err := config.Set(ctx, key, json.RawMessage(value)); err != nil {
			t.Fatal(err)
		}
	}
	set("cluster.pve_url", `"https://pve1.firm.example:8006"`)
	set("cluster.pve_storage", `"local-zfs"`)
	set("network.iglu_internal_ip", `"10.77.0.2"`)
	set("templates.build_node", `"pve2"`)

	// A copy of the repository, as far as a build needs it.
	repo, bin, seen := t.TempDir(), t.TempDir(), t.TempDir()
	for _, name := range []string{"deploy/template/provision.sh", "deploy/template/iglu-hooks/pre-commit", "clients/iglu_data/iglu_data.py", "bin/iglu-agent",
		"bin/iglu-data", "bin/clients/iglu.vsix", "bin/clients/igluaddin.tar.gz", "bin/clients/jupyterlab_iglu-1.0-py3-none-any.whl"} {
		if err := os.MkdirAll(filepath.Join(repo, filepath.Dir(name)), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(repo, name), []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(bin, "packer"), []byte(fakePacker), 0o700); err != nil { //nolint:gosec // G306: a program for this test
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	t.Setenv("SEEN", seen)
	t.Setenv("IGLU_ENC_KEYS", oldKey)
	env := map[string]string{"IGLU_DATABASE_URL": url, "IGLU_ENC_KEYS": oldKey, "IGLU_PVE_BUILD_TOKEN_SECRET": "the-build-secret"}
	build := func(extra ...string) (int, string, string) {
		return admin(env, append([]string{"template", "build", "--flavour", "linux-vm", "--repo", repo, "--out", filepath.Join(seen, "out")}, extra...)...)
	}

	if code, _, errs := build(); code != 1 || !strings.Contains(errs, "templates.build_token_id") {
		t.Fatalf("without a token: exit %d, %s", code, errs)
	}
	set("templates.build_token_id", `"iglu-build@pve!packer"`)

	code, out, errs := build()
	if code != 0 || !strings.Contains(out, "a template was created: 9100") || !strings.Contains(out, "Registered template linux-vm "+time.Now().UTC().Format("2006.1.")+"1 (number 9100") || !strings.Contains(out, "no findings") {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out, errs)
	}
	read := func(name string) string {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join(seen, name)) //nolint:gosec // this test's folder
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	key := strings.TrimSpace(read("files/enrol.key"))
	var kind, name string
	var known, scanned bool
	if err := pool.QueryRow(ctx, `SELECT kind, name, enrol_key_hash = sha256($1::bytea), scanned_at IS NOT NULL FROM templates WHERE id = 'linux-vm' AND vmid = 9100`, []byte(key)).
		Scan(&kind, &name, &known, &scanned); err != nil || kind != "vm_linux" || name != "Linux virtual machine" || !known || !scanned {
		t.Errorf("registered as %s %q, key known %v, scanned %v, %v", kind, name, known, scanned, err)
	}
	if strings.Contains(out+errs+read("out/build.log")+read("vars.pkrvars.json")+read("args"), key) {
		t.Error("the enrolment key was shown")
	}
	if got := read("files/build.env"); !strings.Contains(got, "FLAVOUR=linux-vm\nIGLU_URL=https://10.77.0.2:8788\nBUILD_ID=linux-vm-") {
		t.Errorf("build.env: %s", got)
	}
	if !strings.Contains(read("files/iglu-internal-ca.pem"), "BEGIN CERTIFICATE") || read("files/iglu-agent") != "bin/iglu-agent" {
		t.Error("the build VM is given the wrong files")
	}
	var vars map[string]any
	if err := json.Unmarshal([]byte(read("vars.pkrvars.json")), &vars); err != nil {
		t.Fatal(err)
	}
	for k, want := range map[string]any{"proxmox_url": "https://pve1.firm.example:8006/api2/json", "skip_tls_verify": false, "node": "pve2", "pool": "iglu",
		"storage": "local-zfs", "bridge": "vmbr0", "iso_storage": "local", "iso_mirror": "https://cdimage.debian.org/cdimage/archive", "name": "iglu-linux-vm"} {
		if vars[k] != want {
			t.Errorf("%s = %v, want %v", k, vars[k], want)
		}
	}
	given := read("env")
	if !strings.Contains(given, "PROXMOX_USERNAME=iglu-build@pve!packer\n") || !strings.Contains(given, "PROXMOX_TOKEN=the-build-secret\n") || strings.Contains(given, "IGLU_") {
		t.Errorf("Packer's environment: %s", given)
	}
	if work, ok := vars["files"].(string); !ok || exists(work) {
		t.Errorf("the working folder %v is still there", vars["files"])
	}

	// The next build has the next number; one that fails registers nothing.
	if err := os.WriteFile(filepath.Join(seen, "fail"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, errs := build("--node", "pve3"); code != 1 || !strings.Contains(errs, "build.log") {
		t.Errorf("a failed build: exit %d, %s", code, errs)
	}
	if got := read("vars.pkrvars.json"); !strings.Contains(got, `"node":"pve3"`) || !strings.Contains(got, time.Now().UTC().Format("2006.1.")+"2 (linux-vm)") {
		t.Errorf("the second build's variables: %s", got)
	}
	if code, _, errs := build("--flavour", "gpu-vm", "--version", "1"); code != 1 || !strings.Contains(read("files/build.env"), "FLAVOUR=gpu-vm\n") || !strings.Contains(read("vars.pkrvars.json"), `"name":"iglu-gpu-vm"`) || !strings.Contains(read("vars.pkrvars.json"), `"uefi":true`) {
		t.Errorf("a virtual machine for a GPU: exit %d, %s", code, errs)
	}
	var n int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM templates").Scan(&n); err != nil || n != 1 {
		t.Errorf("%d templates, %v", n, err)
	}
	for name, args := range map[string][]string{"a container's flavour": {"--flavour", "base"}, "a bad id": {"--id", "../x"}, "a bad version": {"--version", "a b"}} {
		if code, _, _ := build(args...); code != 2 {
			t.Errorf("%s: exit %d", name, code)
		}
	}
}

func exists(name string) bool {
	_, err := os.Stat(name)
	return err == nil
}
