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
	"github.com/mchrisgm/iglu-code/internal/secrets"
	"github.com/mchrisgm/iglu-code/internal/settings"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// buildSecretEnv holds the secret of the API token Packer builds with, when
// templates.build_token_ref names none in Key Vault (spec §12.7).
const buildSecretEnv = "IGLU_PVE_BUILD_TOKEN_SECRET" //nolint:gosec // G101: the name of an environment variable

// packerFlavours are the flavours Packer builds, the folder of deploy/packer
// each is in, its kind and its name when no earlier version has one.
var packerFlavours = map[string]struct{ dir, kind, name string }{
	"linux-vm": {"linux", igloos.KindLinuxVM, "Linux virtual machine"},
	"gpu-vm":   {"linux", igloos.KindLinuxVM, "Linux virtual machine for a GPU"},
}

// The names scripts/build-template.sh allows.
var (
	templateID      = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)
	templateVersion = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z.+-]*$`)
)

// packerBuild is one build: what the flags and the settings say.
type packerBuild struct {
	id, version, flavour, buildID string
	name, description, labels     string
	repo, runtimes, out           string
	api, caFile, tokenID, secret  string
	verifyTLS                     bool
	internalIP                    string
	vars                          map[string]any // Packer's, from the settings
}

// buildTemplate builds a virtual machine template with Packer, then registers
// it and stores its vulnerability scan (spec §12.7).
func buildTemplate(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	b := packerBuild{vars: map[string]any{}}
	var node string
	flags := flag.NewFlagSet("template build", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.StringVar(&b.flavour, "flavour", "", "what to build: linux-vm or gpu-vm (required)")
	flags.StringVar(&b.id, "id", "", "template ID (default: the flavour)")
	flags.StringVar(&b.version, "version", "", "build version (default: the month and a number, such as 2026.12.1)")
	flags.StringVar(&b.name, "name", "", "name shown to people (default: the previous version's)")
	flags.StringVar(&b.description, "description", "", "one line shown in the setup dialog (default: the previous version's)")
	flags.StringVar(&b.labels, "node-labels", "", "labels a node needs to run its igloos, comma-separated, such as gpu,fast-disk")
	flags.StringVar(&b.repo, "repo", ".", "a copy of the Iglu repository, after make build clients")
	flags.StringVar(&b.runtimes, "runtimes", "", `a folder written by "iglu-admin runtimes export", to bake its language versions in`)
	flags.StringVar(&b.out, "out", "", "the folder for the build's log, manifest, SBOM and scan (default: iglu-templates/ID-VERSION in your home folder)")
	flags.StringVar(&node, "node", "", "the Proxmox node to build on (default: the setting templates.build_node)")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	kind, known := packerFlavours[b.flavour]
	if b.id == "" {
		b.id = b.flavour
	}
	if !known || !templateID.MatchString(b.id) || (b.version != "" && !templateVersion.MatchString(b.version)) || flags.NArg() > 0 {
		_, _ = fmt.Fprintln(stderr, "template build needs --flavour linux-vm or gpu-vm; an ID has lower-case letters, digits and hyphens, and a version letters, digits, dots, plus and hyphens. Containers are built with scripts/build-template.sh.")
		return 2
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
// secret from Key Vault or the environment (spec §12.7).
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
		cred, err := secrets.Credential(getenv)
		if err != nil {
			return fmt.Errorf("the Key Vault identity: %w", err)
		}
		vault, err := secrets.NewKeyVault(getenv("AZURE_KEYVAULT_URL"), cred, secrets.Timed(nil))
		if err != nil {
			return err
		}
		if b.secret, err = vault.Secret(ctx, ref); err != nil {
			return fmt.Errorf("the build token's secret %s in Key Vault: %w", ref, err)
		}
		b.secret = strings.TrimSpace(b.secret)
	}
	if b.secret == "" {
		return fmt.Errorf("%s is not set, and templates.build_token_ref names no Key Vault secret (the secret of the API token %s)", buildSecretEnv, b.tokenID)
	}
	b.vars = map[string]any{
		"proxmox_url": strings.TrimSuffix(b.api, "/") + "/api2/json", "skip_tls_verify": !b.verifyTLS,
		"node": buildNode, "pool": pool, "storage": storage, "bridge": bridge, "iso_storage": isoStorage, "iso_mirror": strings.TrimSuffix(isoMirror, "/"),
		"uefi": b.flavour == "gpu-vm",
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

	files := filepath.Join(work, "files")
	if err := os.Mkdir(files, 0o700); err != nil {
		return "", err
	}
	clients := filepath.Join(b.repo, "bin", "clients")
	wheels, _ := filepath.Glob(filepath.Join(clients, "jupyterlab_iglu-*-py3-none-any.whl")) // the pattern is fixed
	if len(wheels) == 0 {
		return "", fmt.Errorf("no editor integrations in %s; run make clients first", clients)
	}
	sources := []string{
		filepath.Join(b.repo, "deploy", "template", "provision.sh"),
		filepath.Join(b.repo, "deploy", "template", "iglu-hooks", "pre-commit"),
		filepath.Join(b.repo, "clients", "iglu_data", "iglu_data.py"),
		filepath.Join(b.repo, "bin", "iglu-agent"),
		filepath.Join(b.repo, "bin", "iglu-data"),
		filepath.Join(clients, "iglu.vsix"),
		filepath.Join(clients, "igluaddin.tar.gz"),
		slices.MaxFunc(wheels, func(x, y string) int { return modified(x).Compare(modified(y)) }),
	}
	for _, from := range sources {
		if _, err := os.Stat(from); err != nil {
			return "", fmt.Errorf("%w; run make build clients in %s first", err, b.repo)
		}
		if err := os.Symlink(from, filepath.Join(files, filepath.Base(from))); err != nil {
			return "", err
		}
	}
	if b.runtimes != "" {
		from, err := filepath.Abs(b.runtimes)
		if err == nil {
			_, err = os.Stat(filepath.Join(from, agentapi.RuntimesList))
		}
		if err == nil {
			err = os.Symlink(from, filepath.Join(files, "runtimes"))
		}
		if err != nil {
			return "", fmt.Errorf(`%w; write the folder with "iglu-admin runtimes export"`, err)
		}
	}

	random := make([]byte, 36)
	_, _ = rand.Read(random) // never fails
	key := base64.URLEncoding.EncodeToString(random)
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", err
	}
	block, err := ssh.MarshalPrivateKey(private, "")
	if err != nil {
		return "", err
	}
	login, err := ssh.NewPublicKey(public)
	if err != nil {
		return "", err
	}
	b.vars["name"] = "iglu-" + b.id
	b.vars["description"] = fmt.Sprintf("Iglu template %s %s (%s), build %s", b.id, b.version, b.flavour, b.buildID)
	b.vars["files"], b.vars["out"] = files, b.out
	b.vars["ssh_public_key"] = strings.TrimSpace(string(ssh.MarshalAuthorizedKey(login)))
	b.vars["ssh_private_key_file"] = filepath.Join(work, "ssh.key")
	vars, err := json.Marshal(b.vars)
	if err != nil {
		return "", err
	}
	env := fmt.Sprintf("FLAVOUR=%s\nIGLU_URL=https://%s\nBUILD_ID=%s\n", b.flavour, net.JoinHostPort(b.internalIP, "8788"), b.buildID)
	for name, content := range map[string][]byte{
		"files/build.env": []byte(env), "files/enrol.key": []byte(key + "\n"), "files/iglu-internal-ca.pem": ca,
		"ssh.key": pem.EncodeToMemory(block), "vars.pkrvars.json": vars,
	} {
		if err := os.WriteFile(filepath.Join(work, name), content, 0o600); err != nil {
			return "", err
		}
	}
	return key, nil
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
	run := func(args ...string) error {
		cmd := exec.CommandContext(ctx, "packer", args...) //nolint:gosec // G204: fixed verbs, and paths this program made
		cmd.Dir = work
		cmd.Stdout, cmd.Stderr = io.MultiWriter(stdout, log), io.MultiWriter(stdout, log)
		// Interrupted, Packer deletes the half-built VM; it gets the time to.
		cmd.Cancel, cmd.WaitDelay = func() error { return cmd.Process.Signal(os.Interrupt) }, 5*time.Minute
		// Iglu's own secrets are none of Packer's business.
		cmd.Env = slices.DeleteFunc(os.Environ(), func(v string) bool { return strings.HasPrefix(v, "IGLU_") || strings.HasPrefix(v, "AZURE_") })
		cmd.Env = append(cmd.Env, "CHECKPOINT_DISABLE=1", "PROXMOX_USERNAME="+b.tokenID, "PROXMOX_TOKEN="+b.secret)
		if b.caFile != "" && args[0] == "build" { // beside the system's roots, which Go reads from their folder as well
			cmd.Env = append(cmd.Env, "SSL_CERT_FILE="+b.caFile)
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
