// Package agentapi is the contract between Iglu and the agent in every igloo
// (spec §12.3, §12.4): the enrolment call the agent makes, the fixed actions
// it serves, how Iglu authenticates to it, and the client Iglu calls it with.
// Both sides import it, so the two cannot drift apart.
package agentapi

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Port is where the agent serves HTTPS (spec §12.15: 8081 inside the igloo).
const Port = 8081

// MaxSkew is how old (or how far ahead) a request's timestamp may be before
// the agent refuses it (spec §12.4).
const MaxSkew = 60 * time.Second

// TimeHeader carries the request's Unix time in seconds.
const TimeHeader = "X-Iglu-Time"

// EnrolRequest is what the agent sends to POST /internal/enrol on first boot
// (spec §12.3; api/openapi.yaml EnrolRequest).
type EnrolRequest struct {
	MAC             string `json:"mac"`
	EnrolKey        string `json:"enrol_key"`
	TemplateBuildID string `json:"template_build_id"`
	CertSHA256      string `json:"cert_sha256"`
	// Again is set by an agent that has credentials, and asks whether Iglu
	// expects it to take new ones: its disk may have gone back to a save point.
	Again bool `json:"again,omitempty"`
}

// Credentials are what enrolment returns. The agent keeps Token for its own
// calls to Iglu and only the hash of Control, which Iglu presents on every
// call to the agent. Iglu keeps the reverse: Token's hash and Control sealed.
type Credentials struct {
	Token   string `json:"token"`
	Control string `json:"control_token"`
}

// Status is GET /status (spec §12.4).
// shortcut: no running jobs yet; they arrive with jobs (§23).
type Status struct {
	Version       string `json:"version"`
	Protocol      int    `json:"protocol,omitempty"`
	UptimeSeconds int64  `json:"uptime_s"`
	DiskTotal     uint64 `json:"disk_total_bytes"`
	DiskUsed      uint64 `json:"disk_used_bytes"`
	// Repos are the git repositories under the work folder.
	Repos []RepoStatus `json:"repos"`
	// ReposUnread counts those that Repos leaves out, as git could not read
	// them or there are too many. Nobody knows what work they hold.
	ReposUnread int `json:"repos_unread,omitempty"`
	// PackageDrift are the locked user-level package files ("~/.npmrc") the
	// agent found changed and put back since Iglu last asked (spec §9.3).
	PackageDrift []string `json:"package_drift,omitempty"`
	// Apps are the workspace apps Iglu last asked for, with their health
	// (spec §12.15).
	Apps []AppState `json:"apps,omitempty"`
	// KeptWorkingAt is when an editor extension last pressed Keep working
	// on the agent's socket (spec §12.20); it counts as activity.
	KeptWorkingAt *time.Time `json:"kept_working_at,omitempty"`
	// EditorHash is the EditorHash of the editor information the agent
	// holds; empty before Iglu first sends it, as after the agent restarts.
	EditorHash string `json:"editor_hash,omitempty"`
	// CollabHash is the CollabHash of what the agent last took (spec §12.19).
	CollabHash string `json:"collab_hash,omitempty"`
	// HooksHash is the HooksHash of the code-quality checks the agent last
	// wrote (spec §12.21); empty before any.
	HooksHash string `json:"hooks_hash,omitempty"`
	// HookBlocks counts the commits the firm's checks stopped in enforce
	// mode, by UTC day (YYYY-MM-DD), for the last HookBlockDays days.
	HookBlocks map[string]int `json:"hook_blocks,omitempty"`
	// SecretEvents are the secret-scanning findings the hooks noted in the
	// last HookBlockDays days, newest last, at most MaxSecretEvents.
	SecretEvents []SecretEvent `json:"secret_events,omitempty"`
	// Jobs are the runs of jobs that go on (spec §23.3).
	Jobs []RunningJob `json:"jobs,omitempty"`
	// Desktop is set in a Windows igloo only (spec §12.18).
	Desktop *DesktopState `json:"desktop,omitempty"`
	// Drives is what went wrong with network drives that the agent of a Linux
	// virtual machine mounts, by source.
	Drives map[string]string `json:"drives,omitempty"`
}

// DiskUsage is GET /disk-usage (spec §19.3): how much of the disk the work
// folder's largest folders take.
type DiskUsage struct {
	// Path is the folder measured, such as /home/dev/work.
	Path string `json:"path"`
	// Folders are its largest folders, largest first, at most TopFolders.
	Folders []FolderUsage `json:"folders"`
	// Rest is what everything else in it takes: files directly inside it
	// and the smaller folders.
	Rest uint64 `json:"rest_bytes"`
	// Complete is false when the walk ran out of time, so the numbers are
	// lower than the truth.
	Complete bool `json:"complete"`
}

// FolderUsage is one folder directly inside the work folder.
type FolderUsage struct {
	Name  string `json:"name"`
	Bytes uint64 `json:"bytes"`
}

// TopFolders is how many folders DiskUsage names.
const TopFolders = 10

// Config is POST /apply-config (spec §12.4): what the igloo's settings say
// about code-server and the dev user. The agent decides which files that
// means; Iglu never names a path or a command.
// shortcut: the command-audit hook joins it with its feature (§12.13, P2).
type Config struct {
	FileDownloads bool `json:"file_downloads"`
	FileUploads   bool `json:"file_uploads"`
	Sudo          bool `json:"sudo"`
	// Proxy is the egress proxy's URL, such as http://10.77.0.2:3128, and
	// NoProxy the hosts reached directly, comma-separated (spec §7.5).
	Proxy   string `json:"proxy"`
	NoProxy string `json:"no_proxy"`
	// Packages are the package managers' files from the igloo's registry
	// profiles (spec §9.3), each at one of PackagePaths; a path not sent
	// is removed. AptDefaultsOff turns Debian's own apt sources off, when
	// public registries are blocked and a profile gives apt a registry.
	// A PackageFile may also be a CA certificate at a CAPath.
	Packages       []PackageFile `json:"packages"`
	AptDefaultsOff bool          `json:"apt_defaults_off"`
	// PackagesLocked keeps the dev user's own package manager files empty
	// and root-owned, rechecked every five minutes (spec §9.3,
	// packages.package_config_locked).
	PackagesLocked bool `json:"packages_locked"`
	// ExtensionsAllowed is VS Code's extensions.allowed (spec §12.11): the
	// editor extensions that may be installed, by lower-case id, with "*"
	// for the rest. nil allows any. The agent adds the template's own.
	ExtensionsAllowed map[string]bool `json:"extensions_allowed"`
	// CommandAudit records the commands typed in the igloo's terminals (spec
	// §12.13), and CommandRedaction is what to mask in them (NewRedactor);
	// nil keeps DefaultRedaction.
	CommandAudit     bool     `json:"command_audit,omitzero"`
	CommandRedaction []string `json:"command_redaction,omitzero"`
	// SSH runs the igloo's SSH server for Iglu's gateway (spec §26.3).
	SSH bool `json:"ssh,omitempty"`
	// Env are the variables the igloo's repository gives dev's shells (spec
	// §11.1), as CheckEnv allows. None is a secret.
	Env map[string]string `json:"env,omitempty"`
}

// TemplateExtensions lists the extensions a template came with, one id a
// line, written when it was built.
const TemplateExtensions = "/opt/iglu/extensions"

// PackageFile is one file the agent writes, root-owned, mode 0644.
type PackageFile struct {
	Path    string `json:"path"`
	Content string `json:"content"`
	// Link makes Path a symbolic link instead, only as PackageLinks allows.
	Link string `json:"link,omitempty"`
}

// PackageLinks are the package files that may instead link to a credential
// file on tmpfs, for settings that hold credentials inline (spec §9.3).
var PackageLinks = map[string]string{
	"/etc/maven/settings.xml":            CredsDir + "/maven",
	"/etc/opt/NuGet/Config/NuGet.Config": CredsDir + "/nuget",
	AptAuth:                              CredsDir + "/apt",
}

// AptAuth is apt's credentials file. apt opens auth.conf.d as root before
// dropping to _apt, so a root-only file on tmpfs is enough (spec §9.3).
const AptAuth = "/etc/apt/auth.conf.d/iglu.conf"

// GradleInit is the Gradle init script. Gradle reads init scripts only from
// the Gradle user home and an installed distribution, never a wrapper's,
// so it goes in dev's (spec §9.3).
const GradleInit = "/home/dev/.gradle/init.d/iglu.init.gradle"

// PackagePaths are the only paths a PackageFile may name (spec §9.3). cargo
// reads /.cargo/config.toml for any project, walking up from it, and NuGet
// its computer-level file in /etc/opt/NuGet/Config.
var PackagePaths = []string{
	"/etc/pip.conf", "/etc/uv/uv.toml", "/etc/npmrc", "/etc/apt/sources.list.d/iglu.sources", AptAuth,
	"/etc/conda/.condarc", "/etc/maven/settings.xml", GradleInit,
	"/etc/opt/NuGet/Config/NuGet.Config", "/etc/profile.d/iglu-go.sh", "/.cargo/config.toml",
	"/usr/lib/R/etc/Rprofile.site", "/etc/iglu/packages.env",
	// Where earlier agents wrote, though no tool reads there: never sent,
	// so the agent removes them.
	"/etc/gradle/init.d/iglu.gradle", "/etc/nuget/NuGet.Config", "/etc/cargo/config.toml",
}

// CADir is where CA bundles' certificates go, one per file, for
// update-ca-certificates to add to the system trust store (spec §9.1). Iglu
// owns the directory: a certificate there that was not sent is removed.
const CADir = "/usr/local/share/ca-certificates/iglu/"

// CAPath is what a PackageFile in CADir must look like: a bundle's id and
// the certificate's place in it.
var CAPath = regexp.MustCompile(`^/usr/local/share/ca-certificates/iglu/[a-z0-9][a-z0-9-]{0,62}[a-z0-9]-[0-9]{1,4}\.crt$`)

// SecretsFile is where the agent keeps the igloo's secrets, as shell
// assignments, owned by the dev user with mode 0600 (spec §12.10). /run is
// tmpfs, so the file is in no snapshot, backup, duplicate or export, and the
// agent refuses to write it anywhere else.
const SecretsFile = "/run/iglu/secrets.env" //nolint:gosec // G101: a path, not a credential

// PersonalDir holds the personal secrets delivered as files, one per
// secret named after it, on the same tmpfs as SecretsFile (spec §12.10).
const PersonalDir = "/run/iglu/personal"

// ScanDir holds the gitleaks config the dev user's commits are scanned
// with when they have personal secrets: the firm's config plus one rule
// per value, so it is on tmpfs and only dev can read it (spec §12.10).
const ScanDir = "/run/iglu/scan"

// CredsDir holds registry credential files (spec §9.3), on the same tmpfs
// as SecretsFile, readable only by dev. The tools find them through
// variables in /etc/iglu/packages.env.
const CredsDir = "/run/iglu/creds" //nolint:gosec // G101: a path, not a credential

// CredNames are the credential files the agent writes in CredsDir: netrc
// for pip, uv, conda and go, npmrc as npm's user config, gradle read by the
// Gradle init script, cargo printed by cargo's credential provider, and
// maven, nuget and apt, the whole files PackageLinks point at.
var CredNames = []string{"netrc", "npmrc", "gradle", "cargo", "maven", "nuget", "apt"}

// SecretName is what a secret's variable may be called (spec §12.10).
var SecretName = regexp.MustCompile(`^[A-Z][A-Z0-9_]{1,63}$`)

// Secrets is POST /apply-secrets: every secret the igloo should have now.
// A secret not sent is gone, and none at all removes the file.
type Secrets struct {
	Secrets []Secret `json:"secrets"`
	// Creds are the registry credential files, each named in CredNames.
	Creds []Cred `json:"creds,omitempty"`
}

// Cred is one credential file's name in CredsDir and its content.
type Cred struct {
	Name    string `json:"name"`
	Content string `json:"content"`
}

// Secret is one variable and its value.
type Secret struct {
	Name  string `json:"name"`
	Value string `json:"value"`
	// File delivers it as PersonalDir/<name> instead of a variable.
	File bool `json:"file,omitempty"`
	// Personal marks the owner's own secret, whose value the secret scan
	// flags if it is ever committed (spec §12.10).
	Personal bool `json:"personal,omitempty"`
}

// Applied is the answer to POST /apply-config: the services the agent
// restarted because their configuration changed.
type Applied struct {
	Restarted []string `json:"restarted"`
}

// Fingerprint is how a certificate is pinned: lower-case hex SHA-256 of its
// DER bytes.
func Fingerprint(der []byte) string {
	sum := sha256.Sum256(der)
	return hex.EncodeToString(sum[:])
}

// Hash is how either side stores the other's secret. Both are 32 random
// bytes, so a plain SHA-256 cannot be reversed by guessing.
func Hash(secret string) []byte {
	sum := sha256.Sum256([]byte(secret))
	return sum[:]
}

// WrongToken is why Authorize refuses a call with a token the agent does not
// know.
const WrongToken = "the bearer token is missing or wrong" //nolint:gosec // not a credential

// Authorize checks a call to the agent: from an address of Iglu's, with the
// control token whose hash the agent keeps, stamped within MaxSkew of now.
// It returns why the call is refused, or "" to allow it. The reason never
// contains the token.
func Authorize(r *http.Request, isIglu func(netip.Addr) bool, controlHash []byte, now time.Time) string {
	src, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil || !isIglu(src.Addr()) {
		return "the call did not come from Iglu"
	}
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || subtle.ConstantTimeCompare(Hash(token), controlHash) != 1 {
		return WrongToken
	}
	sec, err := strconv.ParseInt(r.Header.Get(TimeHeader), 10, 64)
	if err != nil {
		return "the request has no timestamp"
	}
	if skew := now.Sub(time.Unix(sec, 0)); skew > MaxSkew || skew < -MaxSkew {
		return "the request's timestamp is more than 60 seconds out"
	}
	return ""
}

// Client calls one igloo's agent, trusting only the certificate pinned at
// enrolment.
type Client struct {
	base    string
	control string
	hc      *http.Client
	Now     func() time.Time
}

// NewClient returns a client for the agent at addr (the igloo's address and
// Port) whose certificate has the fingerprint pin.
func NewClient(addr netip.AddrPort, pin, control string) *Client {
	tr := &http.Transport{
		TLSClientConfig: &tls.Config{
			MinVersion: tls.VersionTLS13,
			// The agent's certificate is self-signed, so no CA vouches for it;
			// VerifyConnection checks it against the pin instead.
			InsecureSkipVerify: true, //nolint:gosec // pinned below
			VerifyConnection: func(cs tls.ConnectionState) error {
				if len(cs.PeerCertificates) == 0 || subtle.ConstantTimeCompare([]byte(Fingerprint(cs.PeerCertificates[0].Raw)), []byte(pin)) != 1 {
					return errors.New("the agent's certificate is not the one pinned at enrolment")
				}
				return nil
			},
		},
		ForceAttemptHTTP2: true,
		// Each operation makes its own client, so an idle connection is one
		// nobody will use again.
		IdleConnTimeout: 2 * time.Second,
	}
	return &Client{
		base: "https://" + addr.String(), control: control,
		hc: &http.Client{Transport: tr, Timeout: 30 * time.Second}, Now: time.Now,
	}
}

// Wrap puts wrap around the client's transport, as the server does to count
// failures (the agent shares this package, and has no use for that).
func (c *Client) Wrap(wrap func(http.RoundTripper) http.RoundTripper) *Client {
	c.hc.Transport = wrap(c.hc.Transport)
	return c
}

// Status implements GET /status.
func (c *Client) Status(ctx context.Context) (Status, error) {
	var s Status
	return s, c.do(ctx, http.MethodGet, "/status", nil, &s)
}

// DiskUsage implements GET /disk-usage.
func (c *Client) DiskUsage(ctx context.Context) (DiskUsage, error) {
	var d DiskUsage
	return d, c.do(ctx, http.MethodGet, "/disk-usage", nil, &d)
}

// FileEntry is one entry of a folder in GET /files.
type FileEntry struct {
	Name string `json:"name"`
	// Kind is dir, file, link (not followed) or other.
	Kind     string    `json:"kind"`
	Size     int64     `json:"size"`
	Modified time.Time `json:"modified"`
}

// Listing is GET /files (spec §15.2, the read-only viewer): one folder of
// the dev user's home, at most MaxEntries entries, sorted by name.
type Listing struct {
	Path      string      `json:"path"`
	Entries   []FileEntry `json:"entries"`
	Truncated bool        `json:"truncated"`
}

// FileContent is GET /file: the start of one file as text, or Binary with
// no content. The viewer shows files; it never hands them over whole.
type FileContent struct {
	Path      string    `json:"path"`
	Size      int64     `json:"size"`
	Modified  time.Time `json:"modified"`
	Binary    bool      `json:"binary"`
	Truncated bool      `json:"truncated"`
	Text      string    `json:"text"`
}

// MaxEntries and MaxFileBytes bound one listing and one file read.
const (
	MaxEntries = 2000
	// JSON escapes a byte to at most 6, which keeps a read within the
	// client's 1 MiB answer limit.
	MaxFileBytes = 128 << 10
)

// Files implements GET /files: a folder of the dev user's home, by its path
// relative to the home ("." for the home itself).
func (c *Client) Files(ctx context.Context, path string) (Listing, error) {
	var l Listing
	return l, c.do(ctx, http.MethodGet, "/files?path="+url.QueryEscape(path), nil, &l)
}

// WorkFiles implements GET /files?root=work: a folder of the work folder,
// by its path relative to it, for the Downloads panel (spec §16.2).
func (c *Client) WorkFiles(ctx context.Context, path string) (Listing, error) {
	var l Listing
	return l, c.do(ctx, http.MethodGet, "/files?root=work&path="+url.QueryEscape(path), nil, &l)
}

// File implements GET /file: the start of one file of the dev user's home.
func (c *Client) File(ctx context.Context, path string) (FileContent, error) {
	var f FileContent
	return f, c.do(ctx, http.MethodGet, "/file?path="+url.QueryEscape(path), nil, &f)
}

// Heartbeat implements POST /heartbeat: the agent is up and answering.
func (c *Client) Heartbeat(ctx context.Context) error {
	return c.do(ctx, http.MethodPost, "/heartbeat", nil, nil)
}

// ApplyConfig implements POST /apply-config.
func (c *Client) ApplyConfig(ctx context.Context, cfg Config) (Applied, error) {
	var a Applied
	return a, c.do(ctx, http.MethodPost, "/apply-config", cfg, &a)
}

// ApplySecrets implements POST /apply-secrets.
func (c *Client) ApplySecrets(ctx context.Context, s Secrets) error {
	return c.do(ctx, http.MethodPost, "/apply-secrets", s, nil)
}

// Rotate implements POST /rotate: the agent keeps the new agent token and,
// once it answers, accepts only the new control token. This client still
// presents the old one; dial again with the new one.
func (c *Client) Rotate(ctx context.Context, creds Credentials) error {
	return c.do(ctx, http.MethodPost, "/rotate", creds, nil)
}

// Sync implements POST /sync: the agent flushes the igloo's disks.
func (c *Client) Sync(ctx context.Context) error {
	return c.do(ctx, http.MethodPost, "/sync", nil, nil)
}

func (c *Client) do(ctx context.Context, method, path string, in, out any) error {
	return c.call(ctx, c.hc, method, path, in, out)
}

func (c *Client) call(ctx context.Context, hc *http.Client, method, path string, in, out any) error {
	return c.callUpTo(ctx, hc, 1<<20, method, path, in, out)
}

// callUpTo is call for an answer of at most most bytes.
func (c *Client) callUpTo(ctx context.Context, hc *http.Client, most int64, method, path string, in, out any) error {
	var body io.Reader
	contentType := ""
	if in != nil {
		raw, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body, contentType = bytes.NewReader(raw), "application/json"
	}
	resp, err := c.send(ctx, hc, method, path, contentType, body)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if out == nil {
		return nil
	}
	return json.NewDecoder(io.LimitReader(resp.Body, most)).Decode(out)
}

// LogUnit is a unit whose journal GET /logs/stream reads (spec §19.5): the
// agent, code-server, the static server, managed site processes and jobs.
var LogUnit = regexp.MustCompile(`^(iglu-agent|code-server|iglu-static|iglu-site-[a-z0-9][a-z0-9-]{0,62}|iglu-job-[a-z0-9][a-z0-9-]{0,62})$`)

// LogBacklog is how many recent lines GET /logs/stream sends when no since
// is given.
const LogBacklog = 200

// LogLine is one line of GET /logs/stream, sent as JSON lines. Secret values
// the agent injected and common token patterns are masked before it leaves
// the igloo.
type LogLine struct {
	TS    time.Time `json:"ts"`
	Level string    `json:"level"` // DEBUG, INFO, WARN or ERROR
	Unit  string    `json:"unit"`
	Msg   string    `json:"msg"`
}

// LogStream implements GET /logs/stream?unit=&since=&follow=1, calling fn for
// each line until the stream ends, ctx ends or fn fails. A zero since means
// the last LogBacklog lines.
func (c *Client) LogStream(ctx context.Context, unit string, since time.Time, follow bool, fn func(LogLine) error) error {
	q := url.Values{"unit": {unit}}
	if !since.IsZero() {
		q.Set("since", since.UTC().Format(time.RFC3339))
	}
	if follow {
		q.Set("follow", "1")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/logs/stream?"+q.Encode(), nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.control)
	req.Header.Set(TimeHeader, strconv.FormatInt(c.Now().Unix(), 10))
	stream := *c.hc
	stream.Timeout = 0 // a followed stream lasts as long as ctx
	resp, err := stream.Do(req)
	if err != nil {
		return fmt.Errorf("the agent cannot be reached: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode/100 == 4 && resp.StatusCode != http.StatusUnauthorized {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return &Refused{Status: resp.StatusCode, Message: strings.TrimSpace(string(msg))}
	}
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("the agent answered %s to GET /logs/stream", resp.Status)
	}
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 0, 64<<10), MaxLogLine*2)
	for sc.Scan() {
		var l LogLine
		if err := json.Unmarshal(sc.Bytes(), &l); err != nil {
			return fmt.Errorf("the agent sent a log line that is not JSON: %w", err)
		}
		if err := fn(l); err != nil {
			return err
		}
	}
	if ctx.Err() != nil {
		return nil
	}
	return sc.Err()
}

// MaxLogLine is the longest message GET /logs/stream sends; longer ones are cut.
const MaxLogLine = 16 << 10

// send makes one authorized request and returns a 2xx answer for the caller
// to read and close; any other answer is an error.
func (c *Client) send(ctx context.Context, hc *http.Client, method, path, contentType string, body io.Reader) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.control)
	req.Header.Set(TimeHeader, strconv.FormatInt(c.Now().Unix(), 10))
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("the agent cannot be reached: %w", err)
	}
	if resp.StatusCode/100 == 2 {
		return resp, nil
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode/100 == 4 && resp.StatusCode != http.StatusUnauthorized {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, &Refused{Status: resp.StatusCode, Message: strings.TrimSpace(string(msg))}
	}
	return nil, fmt.Errorf("the agent answered %s to %s %s", resp.Status, method, path)
}

// StatsEvery is how often GET /stats/stream sends a sample (spec §19.5).
const StatsEvery = 5 * time.Second

// StatsSample is one line of GET /stats/stream: the igloo's use over the
// last StatsEvery, from its cgroup and network counters.
type StatsSample struct {
	TS time.Time `json:"ts"`
	// CPU is the share of Cores in use; Cores what the cgroup allows.
	CPU   float64 `json:"cpu"`
	Cores float64 `json:"cores"`
	// Memory and MemoryMax are bytes; MemoryMax is 0 without a limit.
	Memory    uint64 `json:"memory"`
	MemoryMax uint64 `json:"memory_max"`
	// The rates are bytes a second.
	NetIn     float64 `json:"net_in"`
	NetOut    float64 `json:"net_out"`
	DiskRead  float64 `json:"disk_read"`
	DiskWrite float64 `json:"disk_write"`
	// GPU is absent in an igloo without one.
	GPU *GPU `json:"gpu,omitempty"`
}

// TopProcesses is how many processes GET /ps lists, busiest first.
const TopProcesses = 15

// MaxCommand is the longest command line GET /ps sends, in characters.
const MaxCommand = 120

// Processes is GET /ps (spec §19.5): the busiest processes and the
// listening ports.
type Processes struct {
	Processes []Process  `json:"processes"`
	Ports     []Listener `json:"ports"`
}

// Process is one process, its command line redacted and cut to MaxCommand.
type Process struct {
	PID  int    `json:"pid"`
	User string `json:"user"`
	// CPU is the share of one core it used over the last second.
	CPU     float64 `json:"cpu"`
	Memory  uint64  `json:"memory"`
	Command string  `json:"command"`
}

// Listener is a listening TCP port and the process holding it.
type Listener struct {
	Port    int    `json:"port"`
	Address string `json:"address"`
	PID     int    `json:"pid,omitempty"`
	Process string `json:"process,omitempty"`
}

// Processes asks the agent for GET /ps.
func (c *Client) Processes(ctx context.Context) (Processes, error) {
	var p Processes
	err := c.do(ctx, http.MethodGet, "/ps", nil, &p)
	return p, err
}

// StatsStream follows GET /stats/stream, calling fn with each sample until
// ctx ends, the agent ends the stream or fn fails.
func (c *Client) StatsStream(ctx context.Context, fn func(StatsSample) error) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/stats/stream", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.control)
	req.Header.Set(TimeHeader, strconv.FormatInt(c.Now().Unix(), 10))
	stream := *c.hc
	stream.Timeout = 0 // a stream lasts as long as ctx
	resp, err := stream.Do(req)
	if err != nil {
		return fmt.Errorf("the agent cannot be reached: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("the agent answered %s to GET /stats/stream", resp.Status)
	}
	// One sample a line. A line is at most 64 KB (the Scanner's own limit):
	// whoever is root in the igloo can answer for its agent.
	sc := bufio.NewScanner(resp.Body)
	for sc.Scan() {
		var s StatsSample
		if err := json.Unmarshal(sc.Bytes(), &s); err != nil {
			return fmt.Errorf("the agent sent a sample that is not JSON: %w", err)
		}
		if err := fn(s); err != nil {
			return err
		}
	}
	if ctx.Err() != nil {
		return nil
	}
	return sc.Err()
}
