package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/pki"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/secrets"
	"github.com/mchrisgm/iglu-code/internal/settings"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// buildSecretEnv holds the secret of the API token Packer builds with, when
// templates.build_token_ref names none in the secrets store (spec §12.7).
const buildSecretEnv = "IGLU_PVE_BUILD_TOKEN_SECRET" //nolint:gosec // G101: the name of an environment variable

// packerFlavours are the flavours Packer builds, the folder of deploy/packer
// each is in, its kind and its name when no earlier version has one.
var packerFlavours = map[string]struct{ dir, kind, name string }{
	"linux-vm": {"linux", igloos.KindLinuxVM, "Linux virtual machine"},
	"gpu-vm":   {"linux", igloos.KindLinuxVM, "Linux virtual machine for a GPU"},
	"windows":  {"windows", igloos.KindWindowsVM, "Windows desktop"},
}

// windowsImages are the editions a build takes from the installer image unless
// it is told, by release. They are the names inside Microsoft's images.
var windowsImages = map[string]string{
	"11":   "Windows 11 Enterprise",
	"2025": "Windows Server 2025 SERVERSTANDARD",
	"2022": "Windows Server 2022 SERVERSTANDARD",
}

// The names scripts/build-template.sh allows.
var (
	templateID      = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)
	templateVersion = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z.+-]*$`)
	// An ISO image as Proxmox names it.
	isoVolume = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9._-]*:iso/[^/\s]+\.(?i:iso)$`)
	// The answer files' names of accounts and groups are English in every language: Setup translates them.
	windowsLanguage = regexp.MustCompile(`^[a-z]{2,3}(-[A-Z][a-z]{3})?-[A-Z]{2}$`)
)

// packerBuild is one build: what the flags and the settings say.
type packerBuild struct {
	id, version, flavour, buildID string
	name, description, labels     string
	repo, runtimes, out           string
	windows                       windowsBuild
	api, caFile, tokenID, secret  string
	ca                            string // the same as caFile, as text
	verifyTLS                     bool
	internalIP                    string
	vars                          map[string]any // Packer's, from the settings
}

// windowsBuild is what only a Windows template needs (spec §12.18).
type windowsBuild struct {
	iso, release, image, language, languages, programs string
}

// check completes the flags, and says what is wrong with them.
func (w *windowsBuild) check() error {
	if w.image == "" {
		w.image = windowsImages[w.release]
	}
	switch {
	case !isoVolume.MatchString(w.iso):
		return errors.New("a Windows template needs --windows-iso, the installer image on Proxmox, such as local:iso/windows-11-enterprise.iso")
	case windowsImages[w.release] == "":
		return errors.New("--windows is 11, 2025 or 2022")
	case !windowsLanguage.MatchString(w.language):
		return errors.New("--windows-language is that of the installer image, such as en-US or de-DE")
	}
	for _, l := range w.with() {
		if !slices.Contains([]string{"python", "r", "oracle", "nvidia"}, l) {
			return errors.New("--with takes python, r, oracle and nvidia, comma-separated")
		}
	}
	if w.programs == "" {
		return nil
	}
	folder, err := filepath.EvalSymlinks(w.programs)
	if err == nil {
		folder, err = filepath.Abs(folder)
	}
	if err == nil {
		_, err = os.Stat(filepath.Join(folder, "install.ps1"))
	}
	w.programs = folder
	if err != nil {
		return fmt.Errorf("--programs is a folder with an install.ps1: %w", err)
	}
	return nil
}

// with are the optional parts.
func (w *windowsBuild) with() []string {
	return slices.DeleteFunc(strings.Split(w.languages, ","), func(l string) bool { return l == "" })
}

// buildTemplate builds a virtual machine template with Packer, then registers
// it and stores its vulnerability scan (spec §12.7).
func buildTemplate(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	b := packerBuild{vars: map[string]any{}}
	var node string
	flags := flag.NewFlagSet("template build", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.StringVar(&b.flavour, "flavour", "", "what to build: linux-vm, gpu-vm or windows (required)")
	flags.StringVar(&b.id, "id", "", "template ID (default: the flavour)")
	flags.StringVar(&b.version, "version", "", "build version (default: the month and a number, such as 2026.12.1)")
	flags.StringVar(&b.name, "name", "", "name shown to people (default: the previous version's)")
	flags.StringVar(&b.description, "description", "", "one line shown in the setup dialog (default: the previous version's)")
	flags.StringVar(&b.labels, "node-labels", "", "labels a node needs to run its igloos, comma-separated, such as gpu,fast-disk")
	flags.StringVar(&b.repo, "repo", ".", "a copy of the Iglu repository, after make build clients")
	flags.StringVar(&b.runtimes, "runtimes", "", `a folder written by "iglu-admin runtimes export" (for windows, with --windows), to bake its language versions in`)
	flags.StringVar(&b.out, "out", "", "the folder for the build's log, manifest, SBOM and scan (default: iglu-templates/ID-VERSION in your home folder)")
	flags.StringVar(&node, "node", "", "the Proxmox node to build on (default: the setting templates.build_node)")
	flags.StringVar(&b.windows.iso, "windows-iso", "", "windows: Microsoft's installer image on Proxmox, such as local:iso/windows-11-enterprise.iso (required)")
	flags.StringVar(&b.windows.release, "windows", "11", "windows: 11, 2025 or 2022")
	flags.StringVar(&b.windows.image, "windows-image", "", `windows: the edition's name inside the installer image (default: "Windows 11 Enterprise", or the Standard edition of a server with its desktop)`)
	flags.StringVar(&b.windows.language, "windows-language", "en-US", "windows: the language of the installer image")
	flags.StringVar(&b.windows.languages, "with", "", "windows: python, r, oracle (its ODBC driver) and nvidia (the driver for a graphics card), comma-separated")
	flags.StringVar(&b.windows.programs, "programs", "", "windows: a folder whose install.ps1 installs your own programs, such as Office")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	kind, known := packerFlavours[b.flavour]
	if b.id == "" {
		b.id = b.flavour
	}
	if !known || !templateID.MatchString(b.id) || (b.version != "" && !templateVersion.MatchString(b.version)) || flags.NArg() > 0 {
		_, _ = fmt.Fprintln(stderr, "template build needs --flavour linux-vm, gpu-vm or windows; an ID has lower-case letters, digits and hyphens, and a version letters, digits, dots, plus and hyphens. Containers are built with scripts/build-template.sh.")
		return 2
	}
	if kind.kind == igloos.KindWindowsVM {
		if err := b.windows.check(); err != nil {
			_, _ = fmt.Fprintln(stderr, err)
			return 2
		}
	}
	fail := func(err error) int {
		_, _ = fmt.Fprintf(stderr, "%v\n", err)
		return 1
	}

	pool, keys, code := connect(ctx, getenv, stderr, true)
	if code != 0 {
		return code
	}
	defer pool.Close()
	versions, err := store.New(pool).TemplateVersions(ctx)
	if err != nil {
		return fail(err)
	}
	if err := b.number(versions, kind.kind, kind.name, time.Now()); err != nil {
		return fail(err)
	}
	config := settings.New(pool)
	if err := config.Load(ctx); err != nil {
		return fail(err)
	}
	if err := b.read(ctx, config.Decode, getenv, node); err != nil {
		return fail(err)
	}
	ca, err := pki.Load(ctx, pool, keys)
	if err != nil {
		return fail(err)
	}

	work, err := os.MkdirTemp("", "iglu-template-")
	if err != nil {
		return fail(err)
	}
	defer func() { _ = os.RemoveAll(work) }() // it holds the enrolment key and the build's SSH key
	key, err := b.prepare(work, ca.PEM())
	if err != nil {
		return fail(err)
	}
	_, _ = fmt.Fprintf(stdout, "Building template %s %s (%s) on %s. The log is %s.\n", b.id, b.version, b.flavour, b.vars["node"], filepath.Join(b.out, "build.log"))
	vmid, err := b.packer(ctx, work, filepath.Join(b.repo, "deploy", "packer", kind.dir), stdout)
	if err == nil {
		err = b.unplug(ctx, vmid)
	}
	if err != nil {
		return fail(err)
	}

	in := func(name string) string { return filepath.Join(b.out, name) }
	if code := registerTemplate(ctx, []string{"--id", b.id, "--version", b.version, "--vmid", strconv.Itoa(vmid), "--build-id", b.buildID,
		"--name", b.name, "--description", b.description, "--flavour", b.flavour, "--kind", kind.kind, "--node-labels", b.labels,
		"--manifest", in("manifest.json"), "--sbom", in("sbom.cdx.json")}, getenv, strings.NewReader(key+"\n"), stdout, stderr); code != 0 {
		_, _ = fmt.Fprintf(stderr, "The template is number %d on Proxmox, but Iglu cannot use it: its enrolment key is gone. Delete it there and build again.\n", vmid)
		return code
	}
	scan, err := os.Open(in("scan.json"))
	if err != nil {
		return fail(err)
	}
	defer func() { _ = scan.Close() }()
	return importScan(ctx, []string{"--id", b.id, "--version", b.version}, getenv, scan, stdout, stderr)
}

// number gives the build its version, and the name and description of the
// version before it, unless the flags did.
func (b *packerBuild) number(versions []store.TemplateVersionsRow, kind, name string, now time.Time) error {
	month, last := now.UTC().Format("2006.1."), 0
	earlier := false
	for _, v := range versions { // newest first
		if v.ID != b.id {
			continue
		}
		if v.Kind != kind {
			return fmt.Errorf("template %s is of another kind (%s); give this one another --id", b.id, v.Kind)
		}
		if v.Version == b.version {
			return fmt.Errorf("template %s has a version %s already", b.id, b.version)
		}
		if n, err := strconv.Atoi(strings.TrimPrefix(v.Version, month)); err == nil && strings.HasPrefix(v.Version, month) {
			last = max(last, n)
		}
		if !earlier {
			earlier = true
			name = v.Name
			if b.description == "" {
				b.description = v.Description
			}
		}
	}
	if b.version == "" {
		b.version = month + strconv.Itoa(last+1)
	}
	if b.name == "" {
		b.name = name
	}
	random := make([]byte, 6)
	_, _ = rand.Read(random) // never fails
	b.buildID = b.id + "-" + b.version + "-" + hex.EncodeToString(random)
	return nil
}

// read takes the build's variables from the settings, and the API token's
// secret from the secrets store or the environment (spec §12.7).
func (b *packerBuild) read(ctx context.Context, decode func(string, any) error, getenv func(string) string, node string) error {
	var storage, pool, buildNode, bridge, isoStorage, isoMirror, ref string
	for key, into := range map[string]any{
		"cluster.pve_url": &b.api, "cluster.pve_verify_tls": &b.verifyTLS, "cluster.pve_ca_file": &b.caFile,
		"cluster.pve_storage": &storage, "cluster.pve_pool": &pool, "network.iglu_internal_ip": &b.internalIP,
		"templates.build_node": &buildNode, "templates.build_bridge": &bridge,
		"templates.iso_storage": &isoStorage, "templates.iso_mirror": &isoMirror,
		"templates.build_token_id": &b.tokenID, "templates.build_token_ref": &ref,
	} {
		if err := decode(key, into); err != nil {
			return err
		}
	}
	b.ca = getenv("IGLU_PVE_CA")
	if node != "" {
		buildNode = node
	}
	switch {
	case b.api == "" || storage == "":
		return errors.New("the settings cluster.pve_url and cluster.pve_storage are empty: set up Proxmox first")
	case buildNode == "":
		return errors.New("name the node to build on, with --node or the setting templates.build_node")
	case b.tokenID == "":
		return errors.New("the setting templates.build_token_id is empty: make the token with TEMPLATE_BUILDER=1 scripts/create-proxmox-role.sh")
	}
	if ref == "" {
		b.secret = getenv(buildSecretEnv)
	} else {
		vault, problems := secrets.FromEnv(getenv)
		if len(problems) > 0 {
			return errors.New(strings.Join(problems, "\n"))
		}
		if vault == nil {
			return fmt.Errorf("the setting templates.build_token_ref names %s, and no secrets store is set up: set AZURE_KEYVAULT_URL or IGLU_VAULT_ADDR as on the Iglu server", ref)
		}
		var err error
		if b.secret, err = vault.Secret(ctx, ref); err != nil {
			return fmt.Errorf("the build token's secret %s: %w", ref, err)
		}
		b.secret = strings.TrimSpace(b.secret)
	}
	if b.secret == "" {
		return fmt.Errorf("%s is not set, and templates.build_token_ref names no secret in the secrets store (the secret of the API token %s)", buildSecretEnv, b.tokenID)
	}
	b.vars = map[string]any{
		"proxmox_url": strings.TrimSuffix(b.api, "/") + "/api2/json", "skip_tls_verify": !b.verifyTLS,
		"node": buildNode, "pool": pool, "storage": storage, "bridge": bridge, "iso_storage": isoStorage,
	}
	if b.flavour != "windows" {
		b.vars["iso_mirror"], b.vars["uefi"] = strings.TrimSuffix(isoMirror, "/"), b.flavour == "gpu-vm"
	}
	return nil
}

// prepare gathers what the build VM is given and what Packer is told, in the
// folder work, and returns the new enrolment key (spec §12.3).
func (b *packerBuild) prepare(work string, ca []byte) (string, error) {
	var err error
	if b.repo, err = filepath.Abs(b.repo); err != nil {
		return "", err
	}
	if b.out == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		b.out = filepath.Join(home, "iglu-templates", b.id+"-"+b.version)
	}
	if b.out, err = filepath.Abs(b.out); err != nil {
		return "", err
	}
	if err := os.MkdirAll(b.out, 0o700); err != nil {
		return "", err
	}

	random := make([]byte, 36)
	_, _ = rand.Read(random) // never fails
	key := base64.URLEncoding.EncodeToString(random)
	b.vars["name"] = "iglu-" + b.id
	b.vars["description"] = fmt.Sprintf("Iglu template %s %s (%s), build %s", b.id, b.version, b.flavour, b.buildID)
	b.vars["out"] = b.out
	gather := b.gatherLinux
	if b.flavour == "windows" {
		gather = b.gatherWindows
	}
	files, err := gather(work, "https://"+net.JoinHostPort(b.internalIP, "8788"))
	if err != nil {
		return "", err
	}
	files["files/enrol.key"], files["files/iglu-internal-ca.pem"] = []byte(key+"\n"), ca
	if files["vars.pkrvars.json"], err = json.Marshal(b.vars); err != nil {
		return "", err
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(work, name), content, 0o600); err != nil {
			return "", err
		}
	}
	return key, nil
}

// baked is the folder of the language versions to bake in, with no link in its path.
func (b *packerBuild) baked() (string, error) {
	from, err := filepath.EvalSymlinks(b.runtimes)
	if err == nil {
		from, err = filepath.Abs(from)
	}
	if err == nil {
		_, err = os.Stat(filepath.Join(from, agentapi.RuntimesList))
	}
	if err != nil {
		return "", fmt.Errorf(`%w; write the folder with "iglu-admin runtimes export"`, err)
	}
	return from, nil
}

// gatherWindows names what the Windows build has on its CD (spec §12.18), and
// makes the password of its Administrator.
func (b *packerBuild) gatherWindows(work, iglu string) (map[string][]byte, error) {
	if err := os.Mkdir(filepath.Join(work, "files"), 0o700); err != nil {
		return nil, err
	}
	scripts := filepath.Join(b.repo, "deploy", "packer", "windows")
	cd := []string{
		filepath.Join(scripts, "bootstrap.ps1"), filepath.Join(scripts, "setup.ps1"), filepath.Join(scripts, "scan.ps1"), filepath.Join(scripts, "seal.ps1"), filepath.Join(scripts, "start-here.html"), filepath.Join(scripts, "pins.ps1"), filepath.Join(scripts, "inventory.ps1"), filepath.Join(scripts, "sysprep.ps1"),
		filepath.Join(b.repo, "internal", "agent", "windows", "updates.ps1"), filepath.Join(b.repo, "deploy", "template", "iglu-hooks", "pre-commit"),
		filepath.Join(b.repo, "clients", "iglu_data", "iglu_data.py"),
		filepath.Join(b.repo, "bin", "iglu-agent.exe"), filepath.Join(b.repo, "bin", "iglu-data.exe"), filepath.Join(b.repo, "bin", "clients", "iglu.vsix"),
	}
	for _, from := range cd {
		if _, err := os.Stat(from); err != nil {
			return nil, fmt.Errorf("%w; run make build clients in %s first", err, b.repo)
		}
	}
	cd = append(cd, filepath.Join(work, "files", "iglu-internal-ca.pem"))
	b.vars["programs"] = ""
	if b.windows.programs != "" {
		b.vars["programs"] = filepath.Base(b.windows.programs)
		cd = append(cd, b.windows.programs)
	}
	if b.runtimes != "" { // setup.ps1 knows the folder by its list
		from, err := b.baked()
		if err != nil {
			return nil, err
		}
		cd = append(cd, from)
	}
	random := make([]byte, 24)
	_, _ = rand.Read(random) // never fails
	for name, value := range map[string]any{
		"windows": b.windows.release, "windows_iso": b.windows.iso, "windows_image": b.windows.image, "windows_language": b.windows.language,
		"password": "aA1" + base64.RawURLEncoding.EncodeToString(random), // Windows asks for three kinds of characters
		"iglu_url": iglu, "build_id": b.buildID, "languages": b.windows.with(), "cd_files": cd,
		"enrol_key_file": filepath.Join(work, "files", "enrol.key"),
	} {
		b.vars[name] = value
	}
	return map[string][]byte{}, nil
}

// gatherLinux gathers what the Linux build VM is given, and makes Packer's way
// in.
func (b *packerBuild) gatherLinux(work, iglu string) (map[string][]byte, error) {
	files := filepath.Join(work, "files")
	if err := os.Mkdir(files, 0o700); err != nil {
		return nil, err
	}
	clients := filepath.Join(b.repo, "bin", "clients")
	wheels, _ := filepath.Glob(filepath.Join(clients, "jupyterlab_iglu-*-py3-none-any.whl")) // the pattern is fixed
	if len(wheels) == 0 {
		return nil, fmt.Errorf("no editor integrations in %s; run make clients first", clients)
	}
	sources := []string{
		filepath.Join(b.repo, "deploy", "template", "provision.sh"),
		filepath.Join(b.repo, "deploy", "template", "iglu-hooks", "pre-commit"),
		filepath.Join(b.repo, "deploy", "template", "collab", "patch.mjs"),
		filepath.Join(b.repo, "deploy", "template", "collab", "guard.js"),
		filepath.Join(b.repo, "deploy", "template", "collab", "room.js"),
		filepath.Join(b.repo, "clients", "iglu_data", "iglu_data.py"),
		filepath.Join(b.repo, "bin", "iglu-agent"),
		filepath.Join(b.repo, "bin", "iglu-data"),
		filepath.Join(clients, "iglu.vsix"),
		filepath.Join(clients, "igluaddin.tar.gz"),
		slices.MaxFunc(wheels, func(x, y string) int { return modified(x).Compare(modified(y)) }),
	}
	for _, from := range sources {
		if _, err := os.Stat(from); err != nil {
			return nil, fmt.Errorf("%w; run make build clients in %s first", err, b.repo)
		}
		if err := os.Symlink(from, filepath.Join(files, filepath.Base(from))); err != nil {
			return nil, err
		}
	}
	if b.runtimes != "" {
		from, err := b.baked()
		if err == nil {
			err = os.Symlink(from, filepath.Join(files, "runtimes"))
		}
		if err != nil {
			return nil, err
		}
	}

	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	block, err := ssh.MarshalPrivateKey(private, "")
	if err != nil {
		return nil, err
	}
	login, err := ssh.NewPublicKey(public)
	if err != nil {
		return nil, err
	}
	b.vars["files"] = files
	b.vars["ssh_public_key"] = strings.TrimSpace(string(ssh.MarshalAuthorizedKey(login)))
	b.vars["ssh_private_key_file"] = filepath.Join(work, "ssh.key")
	env := fmt.Sprintf("FLAVOUR=%s\nIGLU_URL=%s\nBUILD_ID=%s\n", b.flavour, iglu, b.buildID)
	return map[string][]byte{"files/build.env": []byte(env), "ssh.key": pem.EncodeToMemory(block)}, nil
}

// modified is when a file last changed.
func modified(name string) time.Time {
	info, err := os.Stat(name)
	if err != nil {
		return time.Time{}
	}
	return info.ModTime()
}

// packer runs the build in dir, keeping its log, and returns the template's
// number on Proxmox.
func (b *packerBuild) packer(ctx context.Context, work, dir string, stdout io.Writer) (int, error) {
	log, err := os.OpenFile(filepath.Join(b.out, "build.log"), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return 0, err
	}
	defer func() { _ = log.Close() }()
	caFile := b.caFile
	if caFile == "" && b.ca != "" {
		caFile = filepath.Join(work, "pve-ca.pem")
		if err := os.WriteFile(caFile, []byte(b.ca), 0o600); err != nil {
			return 0, err
		}
	}
	run := func(args ...string) error {
		cmd := exec.CommandContext(ctx, "packer", args...) //nolint:gosec // G204: fixed verbs, and paths this program made
		cmd.Dir = work
		cmd.Stdout, cmd.Stderr = io.MultiWriter(stdout, log), io.MultiWriter(stdout, log)
		// Interrupted, Packer deletes the half-built VM; it gets the time to.
		cmd.Cancel, cmd.WaitDelay = func() error { return cmd.Process.Signal(os.Interrupt) }, 5*time.Minute
		// Iglu's own secrets are none of Packer's business.
		cmd.Env = slices.DeleteFunc(os.Environ(), func(v string) bool { return strings.HasPrefix(v, "IGLU_") || strings.HasPrefix(v, "AZURE_") })
		cmd.Env = append(cmd.Env, "CHECKPOINT_DISABLE=1", "PROXMOX_USERNAME="+b.tokenID, "PROXMOX_TOKEN="+b.secret)
		if caFile != "" && args[0] == "build" { // beside the system's roots, which Go reads from their folder as well
			cmd.Env = append(cmd.Env, "SSL_CERT_FILE="+caFile)
		}
		if err := cmd.Run(); err != nil {
			if errors.Is(err, exec.ErrNotFound) {
				return errors.New("packer is not installed on this machine: https://developer.hashicorp.com/packer/install")
			}
			return fmt.Errorf("packer %s: %w; the log is %s", args[0], err, log.Name())
		}
		return nil
	}
	if err := run("init", dir); err != nil { // the plugin the build pins
		return 0, err
	}
	if err := run("build", "-color=false", "-timestamp-ui", "-var-file="+filepath.Join(work, "vars.pkrvars.json"), dir); err != nil {
		return 0, err
	}
	raw, err := readCapped(filepath.Join(b.out, "packer.json"), 1<<20)
	if err != nil {
		return 0, err
	}
	var made struct {
		Builds []struct {
			ArtifactID string `json:"artifact_id"`
		} `json:"builds"`
	}
	if err := json.Unmarshal(raw, &made); err != nil || len(made.Builds) == 0 {
		return 0, errors.New("packer wrote no template number in packer.json")
	}
	// The newest build is the last; an earlier one in the same folder stays listed.
	vmid, err := strconv.Atoi(made.Builds[len(made.Builds)-1].ArtifactID)
	if err != nil {
		return 0, fmt.Errorf("packer's template number: %w", err)
	}
	return vmid, nil
}

// unplug takes the network card off a new template: Iglu gives each igloo its
// own, and its token may not copy one on the build bridge.
func (b *packerBuild) unplug(ctx context.Context, vmid int) error {
	pve, err := proxmox.New(proxmox.Config{URL: b.api, TokenID: b.tokenID, Secret: b.secret, VerifyTLS: b.verifyTLS, CAFile: b.caFile, CA: b.ca})
	if err == nil {
		err = pve.Configure(ctx, fmt.Sprint(b.vars["node"]), vmid, url.Values{"delete": {"net0"}})
	}
	if err != nil {
		return fmt.Errorf("taking the network card off template %d: %w; delete it on Proxmox and build again", vmid, err)
	}
	return nil
}
