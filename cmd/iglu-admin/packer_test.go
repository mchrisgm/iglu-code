package main

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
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
cp vars.pkrvars.json "$SEEN/"
app=vscode
! grep -q windows_iso vars.pkrvars.json || app=desktop
[ "$app" = desktop ] || [ -s ssh.key ]
cp -RLT files "$SEEN/files"
[ ! -e "$SEEN/fail" ] || { echo "Error creating VM"; exit 1; }
out=$(sed -n 's/.*"out":"\([^"]*\)".*/\1/p' vars.pkrvars.json)
echo '{"agent": "1.2.3", "apps": ["'$app'"], "dpkg": [{"name": "bash", "version": "5.2"}]}' >"$out/manifest.json"
echo '{"bomFormat": "CycloneDX", "specVersion": "1.6", "components": []}' >"$out/sbom.cdx.json"
echo '{"SchemaVersion": 2, "Results": []}' >"$out/scan.json"
echo '{"builds": [{"artifact_id": "101"}, {"artifact_id": "9100"}]}' >"$out/packer.json"
echo "a template was created: 9100"
`

// builds is a settled Iglu, a copy of the repository as far as a build of the
// flavour needs it, and the fake Packer.
type builds struct {
	pool *pgxpool.Pool
	set  func(key, value string)
	run  func(extra ...string) (code int, stdout, stderr string)
	seen string // what the fake Packer was given
	pve  string // the fake Proxmox
}

// fakePVE stands in for a Proxmox on which Packer made VM 9100: it keeps the
// changes to that VM's configuration.
func fakePVE(t *testing.T, seen string) *httptest.Server {
	t.Helper()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /api2/json/cluster/resources":
			_, _ = io.WriteString(w, `{"data": [{"type": "qemu", "vmid": 9100, "node": "pve2"}]}`)
		case "PUT /api2/json/nodes/pve2/qemu/9100/config":
			body, _ := io.ReadAll(r.Body)
			if err := os.WriteFile(filepath.Join(seen, "config"), append(body, " "+r.Header.Get("Authorization")...), 0o600); err != nil { //nolint:gosec // G703: the test made the folder
				t.Error(err)
			}
			_, _ = io.WriteString(w, `{"data": null}`)
		default:
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = io.WriteString(w, `{"data": null, "message": "Configuration file 'nodes/pve2/lxc/9100.conf' does not exist"}`)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func newBuilds(t *testing.T, flavour string, files ...string) builds {
	t.Helper()
	ctx := context.Background()
	url := storetest.NewDatabase(t)
	pool, err := store.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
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
	set("cluster.pve_storage", `"local-zfs"`)
	set("network.iglu_internal_ip", `"10.77.0.2"`)
	set("templates.build_node", `"pve2"`)

	repo, bin, seen := t.TempDir(), t.TempDir(), t.TempDir()
	pve, ca := fakePVE(t, seen), filepath.Join(seen, "pve.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: pve.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	set("cluster.pve_url", `"`+pve.URL+`"`)
	env := map[string]string{"IGLU_DATABASE_URL": url, "IGLU_ENC_KEYS": oldKey, "IGLU_PVE_BUILD_TOKEN_SECRET": "the-build-secret"}
	if flavour == "windows" { // as after the first start in a browser, which has the certificate as text
		env["IGLU_PVE_CA"] = string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: pve.Certificate().Raw}))
	} else {
		set("cluster.pve_ca_file", `"`+ca+`"`)
	}
	for _, name := range files {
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
	return builds{pool: pool, set: set, seen: seen, pve: pve.URL, run: func(extra ...string) (int, string, string) {
		return admin(env, append([]string{"template", "build", "--flavour", flavour, "--repo", repo, "--out", filepath.Join(seen, "out")}, extra...)...)
	}}
}

// read gives a file that the fake Packer kept.
func (b builds) read(t *testing.T, name string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(b.seen, name)) //nolint:gosec // the test made the folder
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestATemplateIsBuiltWithPackerRegisteredAndScanned(t *testing.T) {
	ctx := context.Background()
	files := []string{"deploy/template/provision.sh", "deploy/template/iglu-hooks/pre-commit",
		"deploy/template/collab/patch.mjs", "deploy/template/collab/guard.js", "deploy/template/collab/room.js", "clients/iglu_data/iglu_data.py", "bin/iglu-agent",
		"bin/iglu-data", "bin/clients/iglu.vsix", "bin/clients/igluaddin.tar.gz", "bin/clients/jupyterlab_iglu-1.0-py3-none-any.whl"}
	b := newBuilds(t, "linux-vm", files...)
	pool, set, build, seen := b.pool, b.set, b.run, b.seen
	read := func(name string) string { return b.read(t, name) }

	if code, _, errs := build(); code != 1 || !strings.Contains(errs, "templates.build_token_id") {
		t.Fatalf("without a token: exit %d, %s", code, errs)
	}
	set("templates.build_token_id", `"iglu-build@pve!packer"`)
	set("templates.build_token_ref", `"proxmox-build"`)
	if code, _, errs := build(); code != 1 || !strings.Contains(errs, "no secrets store is set up") {
		t.Fatalf("a secret named without a store: exit %d, %s", code, errs)
	}
	set("templates.build_token_ref", `""`)

	code, out, errs := build()
	if code != 0 || !strings.Contains(out, "a template was created: 9100") || !strings.Contains(out, "Registered template linux-vm "+time.Now().UTC().Format("2006.1.")+"1 (number 9100") || !strings.Contains(out, "no findings") {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out, errs)
	}
	if got := read("config"); got != "delete=net0 PVEAPIToken=iglu-build@pve!packer=the-build-secret" {
		t.Errorf("the template keeps its network card, which Iglu's token may not copy: %s", got)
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
	for _, file := range files {
		if read("files/"+filepath.Base(file)) != file {
			t.Errorf("the build VM is not given %s", file)
		}
	}
	if !strings.Contains(read("files/iglu-internal-ca.pem"), "BEGIN CERTIFICATE") {
		t.Error("the build VM is given the wrong files")
	}
	var vars map[string]any
	if err := json.Unmarshal([]byte(read("vars.pkrvars.json")), &vars); err != nil {
		t.Fatal(err)
	}
	for k, want := range map[string]any{"proxmox_url": b.pve + "/api2/json", "skip_tls_verify": false, "node": "pve2", "pool": "iglu",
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

func TestAWindowsTemplateIsBuiltWithPacker(t *testing.T) {
	const scripts = "deploy/packer/windows/"
	b := newBuilds(t, "windows", "bin/iglu-agent.exe", "bin/iglu-data.exe", "bin/clients/iglu.vsix", "clients/iglu_data/iglu_data.py", "internal/agent/windows/updates.ps1",
		scripts+"bootstrap.ps1", scripts+"setup.ps1", scripts+"scan.ps1", scripts+"seal.ps1", scripts+"start-here.html", scripts+"pins.ps1", scripts+"inventory.ps1", scripts+"sysprep.ps1", "deploy/template/iglu-hooks/pre-commit")
	b.set("templates.build_token_id", `"iglu-build@pve!packer"`)
	programs := filepath.Join(t.TempDir(), "office")
	if err := os.Mkdir(programs, 0o700); err != nil {
		t.Fatal(err)
	}
	iso := []string{"--windows-iso", "local:iso/Win11_Ent.iso"}
	for name, args := range map[string][]string{"no installer image": nil, "a path as the image": {"--windows-iso", "/tmp/w.iso"}, "an unknown Windows": append(iso, "--windows", "10"),
		"a language that is none": append(iso, "--windows-language", "German"), "an unknown language": append(iso, "--with", "python,perl"),
		"a folder without install.ps1": append(iso, "--programs", programs)} {
		if code, _, errs := b.run(args...); code != 2 || !strings.Contains(errs, "--w") && !strings.Contains(errs, "--programs") {
			t.Errorf("%s: exit %d, %s", name, code, errs)
		}
	}
	if err := os.WriteFile(filepath.Join(programs, "install.ps1"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	languages := t.TempDir()
	if code, _, errs := b.run(append(iso, "--runtimes", languages)...); code != 1 || !strings.Contains(errs, "runtimes export") {
		t.Errorf("a folder without language versions: exit %d, %s", code, errs)
	}
	if err := os.WriteFile(filepath.Join(languages, agentapi.RuntimesList), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errs := b.run(append(iso, "--with", "python,r,oracle", "--windows-language", "fr-FR", "--programs", programs, "--node-labels", "windows", "--runtimes", languages)...)
	if code != 0 || !strings.Contains(out, "Registered template windows "+time.Now().UTC().Format("2006.1.")+"1 (number 9100") || !strings.Contains(out, "no findings") {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out, errs)
	}
	key := strings.TrimSpace(b.read(t, "files/enrol.key"))
	var kind, name string
	var known bool
	if err := b.pool.QueryRow(t.Context(), `SELECT kind, name, enrol_key_hash = sha256($1::bytea) FROM templates WHERE id = 'windows' AND node_labels = '{windows}' AND apps = '{desktop}'`, []byte(key)).
		Scan(&kind, &name, &known); err != nil || kind != "vm_windows" || name != "Windows desktop" || !known {
		t.Errorf("registered as %s %q, key known %v, %v", kind, name, known, err)
	}
	var vars struct {
		CD                          []string `json:"cd_files"`
		Languages                   []string
		Password, Programs, Windows string
		Image                       string `json:"windows_image"`
		Language                    string `json:"windows_language"`
		ISO                         string `json:"windows_iso"`
		URL                         string `json:"iglu_url"`
		KeyFile                     string `json:"enrol_key_file"`
	}
	raw := b.read(t, "vars.pkrvars.json")
	if err := json.Unmarshal([]byte(raw), &vars); err != nil {
		t.Fatal(err)
	}
	if vars.Windows != "11" || vars.Image != "Windows 11 Enterprise" || vars.ISO != "local:iso/Win11_Ent.iso" || vars.URL != "https://10.77.0.2:8788" ||
		strings.Join(vars.Languages, " ") != "python r oracle" || vars.Language != "fr-FR" || vars.Programs != "office" || len(vars.Password) != 35 {
		t.Errorf("the variables are %+v", vars)
	}
	// The key goes over Packer's own connection: the CD lies on a storage that others may read.
	if len(vars.CD) != 17 || slices.Contains(vars.CD, vars.KeyFile) || !slices.Contains(vars.CD, programs) || !slices.Contains(vars.CD, languages) || strings.Contains(raw, key) || strings.Contains(out+errs+b.read(t, "args"), vars.Password) {
		t.Errorf("the CD has %v", vars.CD)
	}
	if given := b.read(t, "env"); !strings.Contains(given, "SSL_CERT_FILE=/") {
		t.Errorf("Packer does not trust the certificate of the first start: %s", given)
	}
}

func exists(name string) bool {
	_, err := os.Stat(name)
	return err == nil
}
