package runtimes

import (
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/metrics"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// MaxArtifact caps one downloaded artifact; the largest upstream builds
// (a Rust toolchain, a JDK) are a few hundred MB.
const MaxArtifact = 2 << 30

// ImportTimeout bounds one download.
const ImportTimeout = 30 * time.Minute

// ScanTimeout bounds one vulnerability scan.
const ScanTimeout = 15 * time.Minute

var (
	versionPattern = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z.+_-]{0,63}$`)
	langPattern    = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)
	sumPattern     = regexp.MustCompile(`^[0-9a-f]{64}$`)
	sum512Pattern  = regexp.MustCompile(`^[0-9a-f]{128}$`)
)

// Import is one artifact to bring into the runtime store.
type Import struct {
	Lang, Version string
	Windows       bool // the build for Windows igloos, not the one for Linux igloos
	URL           string
	SHA256        string // upstream's published checksum
	SHA512        string // instead of SHA256, where upstream publishes only SHA-512 (.NET)
	// SignatureURL is upstream's signature: of the artifact, or of the
	// SHASUMS256.txt listing it. Needed where upstream signs.
	SignatureURL string
	EOL          *time.Time
	Notes        string
}

// Source is where imports may come from and go to: the runtime store
// folder (runtimes.store_dir) and the hosts downloads may use
// (runtimes.download_hosts).
type Source struct {
	Dir   string
	Hosts []string
	// Mirrors send an upstream host's requests to the firm's Artifactory
	// (runtimes.index_mirrors), for update checks and imports alike.
	Mirrors []Mirror
}

// Mirror is an Artifactory remote repository standing in for an upstream
// host: upstream's path is appended to URL.
type Mirror struct {
	Upstream string `json:"upstream"`
	URL      string `json:"url"`
}

// route is link with its host's mirror, if one is set, in its place.
func (src Source) route(link *url.URL) (*url.URL, error) {
	for _, m := range src.Mirrors {
		if !strings.EqualFold(m.Upstream, link.Hostname()) {
			continue
		}
		base, err := url.Parse(strings.TrimSuffix(m.URL, "/"))
		if err != nil || base.Scheme != "https" || base.Host == "" {
			return nil, &Refusal{"invalid", "The mirror of " + m.Upstream + " is not an HTTPS address."}
		}
		out := *base
		out.Path = base.Path + link.Path
		out.RawPath = ""
		if link.RawPath != "" {
			out.RawPath = base.EscapedPath() + link.RawPath
		}
		out.RawQuery = link.RawQuery
		return &out, nil
	}
	return link, nil
}

// Import downloads an artifact over HTTPS from an allowed host, checks it
// against its published SHA-256 (or SHA-512) and keeps it in the store
// under its SHA-256, then adds the version to the catalogue unpublished. It returns
// the artifact's name in the store. A published version is never replaced.
func (s *Service) Import(ctx context.Context, in Import, src Source) (string, error) {
	in.SHA256 = strings.ToLower(strings.TrimSpace(in.SHA256))
	in.SHA512 = strings.ToLower(strings.TrimSpace(in.SHA512))
	switch {
	case !slices.Contains(Languages, in.Lang) && !slices.Contains(Tools, in.Lang):
		return "", &Refusal{"invalid", in.Lang + " is not a language or tool Iglu manages."}
	case !versionPattern.MatchString(in.Version):
		return "", &Refusal{"invalid", "A version is up to 64 letters, digits, dots, dashes, pluses and underscores."}
	case (in.SHA256 == "") == (in.SHA512 == ""):
		return "", &Refusal{"invalid", "Give upstream's published checksum: a SHA-256, or a SHA-512 where upstream publishes only that."}
	case in.SHA256 != "" && !sumPattern.MatchString(in.SHA256):
		return "", &Refusal{"invalid", "The checksum is a SHA-256: 64 hexadecimal characters."}
	case in.SHA512 != "" && !sum512Pattern.MatchString(in.SHA512):
		return "", &Refusal{"invalid", "The checksum is a SHA-512: 128 hexadecimal characters."}
	case src.Dir == "":
		return "", &Refusal{"no_store", "Set the runtime store folder (runtimes.store_dir) before importing."}
	case s.Scanner == nil:
		return "", &Refusal{"no_scanner", "Iglu has no vulnerability scanner for imports."}
	}
	link, err := url.Parse(in.URL)
	if err != nil {
		return "", &Refusal{"invalid", "The download address is not a URL."}
	}
	if link, err = src.route(link); err != nil {
		return "", err
	}
	if err := allowed(link, src.Hosts); err != nil {
		return "", err
	}
	signer, signs := s.Signers[in.Lang]
	var sigLink *url.URL
	if signs {
		if in.SignatureURL == "" {
			return "", &Refusal{"signature_missing", in.Lang + " releases are signed upstream: give the signature's address too."}
		}
		if sigLink, err = url.Parse(in.SignatureURL); err != nil {
			return "", &Refusal{"invalid", "The signature address is not a URL."}
		}
		if sigLink, err = src.route(sigLink); err != nil {
			return "", err
		}
		if err := allowed(sigLink, src.Hosts); err != nil {
			return "", err
		}
	}
	if err := s.refuseIfPublished(ctx, in); err != nil {
		return "", err
	}

	// verify checks the artifact (already matching its checksum) against
	// upstream's signature, where upstream signs.
	verify := func(*os.File) error { return nil }
	if signs {
		signature, err := s.fetch(ctx, sigLink, src)
		if err != nil {
			return "", err
		}
		if signer.Sums {
			if in.SHA256 == "" {
				return "", &Refusal{"invalid", in.Lang + "'s signed checksum list gives SHA-256 checksums: give the SHA-256."}
			}
			if err := checkSums(signer, signature, link, in.SHA256); err != nil {
				return "", err
			}
		} else {
			verify = func(f *os.File) error { return checkDetached(signer, signature, f) }
		}
	}

	// An artifact already in the store under its published SHA-256 is not
	// fetched again; a SHA-512 names no file, so that always downloads.
	kept, err := os.Open(filepath.Join(src.Dir, in.SHA256)) //nolint:gosec // the store folder and a checked hex checksum
	switch {
	case in.SHA256 != "" && err == nil:
		err = verify(kept)
		_ = kept.Close()
		if err != nil {
			return "", err
		}
	case in.SHA256 == "" || errors.Is(err, os.ErrNotExist):
		if in.SHA256, err = s.download(ctx, link, src, in.SHA256, in.SHA512, verify); err != nil {
			return "", err
		}
	default:
		return "", fmt.Errorf("runtimes: store: %w", err)
	}
	path := filepath.Join(src.Dir, in.SHA256)
	// shortcut: a replaced unpublished artifact stays in the store; a sweep
	// of unreferenced files would free the space.

	ctx, cancel := context.WithTimeout(ctx, ScanTimeout)
	defer cancel()
	scan, err := s.Scanner(ctx, path)
	if err != nil {
		return "", &Refusal{"scan_failed", "The vulnerability scan failed, so the version was not added: " + err.Error() + ". The artifact stays in the store; importing again scans it again."}
	}

	var eol pgtype.Date
	if in.EOL != nil {
		eol = pgtype.Date{Time: *in.EOL, Valid: true}
	}
	q, n := store.New(s.pool), int64(0)
	if in.Windows {
		n, err = q.ImportWindowsRuntime(ctx, store.ImportWindowsRuntimeParams{Lang: in.Lang, Version: in.Version,
			Sha256: in.SHA256, SignatureOk: signs, EolDate: eol, Notes: in.Notes, ScanJson: scan})
	} else {
		n, err = q.ImportRuntime(ctx, store.ImportRuntimeParams{Lang: in.Lang, Version: in.Version,
			ArtifactRef: in.SHA256, Sha256: in.SHA256, SignatureOk: signs, EolDate: eol, Notes: in.Notes, ScanJson: scan})
	}
	if err != nil {
		return "", fmt.Errorf("runtimes: import: %w", err)
	}
	if n == 0 {
		return "", published(in)
	}
	return in.SHA256, nil
}

func (s *Service) refuseIfPublished(ctx context.Context, in Import) error {
	all, err := store.New(s.pool).Runtimes(ctx)
	if err != nil {
		return fmt.Errorf("runtimes: import: %w", err)
	}
	for _, r := range all {
		if r.Lang == in.Lang && r.Version == in.Version && (!in.Windows && r.PublishedAt.Valid || in.Windows && r.WindowsPublishedAt.Valid) {
			return published(in)
		}
	}
	return nil
}

func published(in Import) error {
	return &Refusal{"published", in.Lang + " " + in.Version + " is published, so its artifact stays as it is. Import a new version instead."}
}

// allowed refuses anything but HTTPS on the default port to a host in hosts.
func allowed(u *url.URL, hosts []string) error {
	if u.Scheme != "https" || u.User != nil || (u.Port() != "" && u.Port() != "443") {
		return &Refusal{"invalid", "Runtimes are downloaded over HTTPS on port 443, with no user name or password in the address."}
	}
	if !slices.Contains(hosts, strings.ToLower(u.Hostname())) {
		return &Refusal{"host_not_allowed", u.Hostname() + " is not in the runtime download hosts (runtimes.download_hosts)."}
	}
	return nil
}

// get starts a download from link, following only allowed redirects.
// The caller closes the body.
func (s *Service) get(ctx context.Context, link *url.URL, src Source) (*http.Response, error) {
	client := http.Client{}
	if s.Client != nil {
		client = *s.Client
	}
	client.Transport = metrics.Transport{Next: client.Transport, System: metrics.To(metrics.Runtimes)}
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return errors.New("too many redirects")
		}
		return allowed(req.URL, src.Hosts)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link.String(), nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		var no *Refusal
		if errors.As(err, &no) {
			return nil, no
		}
		return nil, &Refusal{"download_failed", "The download failed: " + err.Error()}
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		return nil, &Refusal{"download_failed", "The download failed: " + link.Hostname() + " answered " + resp.Status + "."}
	}
	return resp, nil
}

// fetch downloads a small file, such as a signature, into memory.
func (s *Service) fetch(ctx context.Context, link *url.URL, src Source) ([]byte, error) {
	resp, err := s.get(ctx, link, src)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxSignature+1))
	if err != nil {
		return nil, &Refusal{"download_failed", "The download failed: " + err.Error()}
	}
	if len(body) > maxSignature {
		return nil, &Refusal{"too_large", "The signature file is larger than 1 MB."}
	}
	return body, nil
}

// download fetches link into the store, through a temporary file in the
// same folder, and keeps it under its SHA-256 only if that is want256 (or
// its SHA-512 is want512) and verify accepts it. It returns the SHA-256.
func (s *Service) download(ctx context.Context, link *url.URL, src Source, want256, want512 string, verify func(*os.File) error) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, ImportTimeout)
	defer cancel()
	resp, err := s.get(ctx, link, src)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()

	tmp, err := os.CreateTemp(src.Dir, ".import-*")
	if err != nil {
		return "", fmt.Errorf("runtimes: store: %w", err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }() // a no-op once renamed
	defer func() { _ = tmp.Close() }()
	hash, hash512 := sha256.New(), sha512.New()
	n, err := io.Copy(io.MultiWriter(tmp, hash, hash512), io.LimitReader(resp.Body, MaxArtifact+1))
	if err != nil {
		return "", &Refusal{"download_failed", "The download failed: " + err.Error()}
	}
	if n > MaxArtifact {
		return "", &Refusal{"too_large", fmt.Sprintf("The artifact is larger than %d GB.", MaxArtifact>>30)}
	}
	got := hex.EncodeToString(hash.Sum(nil))
	if want256 != "" && got != want256 {
		return "", &Refusal{"checksum_mismatch", "The download's SHA-256 is " + got + ", not the published " + want256 + ", so it was thrown away."}
	}
	if got512 := hex.EncodeToString(hash512.Sum(nil)); want512 != "" && got512 != want512 {
		return "", &Refusal{"checksum_mismatch", "The download's SHA-512 is " + got512 + ", not the published " + want512 + ", so it was thrown away."}
	}
	if err := verify(tmp); err != nil {
		return "", err
	}
	if err := tmp.Chmod(0o640); err != nil {
		return "", fmt.Errorf("runtimes: store: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		return "", fmt.Errorf("runtimes: store: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return "", fmt.Errorf("runtimes: store: %w", err)
	}
	if err := os.Rename(tmp.Name(), filepath.Join(src.Dir, got)); err != nil {
		return "", fmt.Errorf("runtimes: store: %w", err)
	}
	return got, nil
}

// ValidName says whether lang and version are in the form the catalogue keeps.
func ValidName(lang, version string) bool {
	return langPattern.MatchString(lang) && versionPattern.MatchString(version)
}
