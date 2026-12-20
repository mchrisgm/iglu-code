package runtimes

import (
	"context"
	"crypto/sha256"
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
	sumPattern     = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// Import is one artifact to bring into the runtime store.
type Import struct {
	Lang, Version string
	URL           string
	SHA256        string // upstream's published checksum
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
}

// Import downloads an artifact over HTTPS from an allowed host, checks it
// against its published SHA-256 and keeps it in the store under that
// checksum, then adds the version to the catalogue unpublished. It returns
// the artifact's name in the store. A published version is never replaced.
func (s *Service) Import(ctx context.Context, in Import, src Source) (string, error) {
	in.SHA256 = strings.ToLower(strings.TrimSpace(in.SHA256))
	switch {
	case !slices.Contains(Languages, in.Lang) && !slices.Contains(Tools, in.Lang):
		return "", &Refusal{"invalid", in.Lang + " is not a language or tool Iglu manages."}
	case !versionPattern.MatchString(in.Version):
		return "", &Refusal{"invalid", "A version is up to 64 letters, digits, dots, dashes, pluses and underscores."}
	case !sumPattern.MatchString(in.SHA256):
		return "", &Refusal{"invalid", "The checksum is a SHA-256: 64 hexadecimal characters."}
	case src.Dir == "":
		return "", &Refusal{"no_store", "Set the runtime store folder (runtimes.store_dir) before importing."}
	case s.Scanner == nil:
		return "", &Refusal{"no_scanner", "Iglu has no vulnerability scanner for imports."}
	}
	link, err := url.Parse(in.URL)
	if err != nil {
		return "", &Refusal{"invalid", "The download address is not a URL."}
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
		if err := allowed(sigLink, src.Hosts); err != nil {
			return "", err
		}
	}
	if err := s.refuseIfPublished(ctx, in.Lang, in.Version); err != nil {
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
			if err := checkSums(signer, signature, link, in.SHA256); err != nil {
				return "", err
			}
		} else {
			verify = func(f *os.File) error { return checkDetached(signer, signature, f) }
		}
	}

	path := filepath.Join(src.Dir, in.SHA256)
	if kept, err := os.Open(path); err == nil { //nolint:gosec // path is the store folder and a checked hex checksum
		err = verify(kept)
		_ = kept.Close()
		if err != nil {
			return "", err
		}
	} else if errors.Is(err, os.ErrNotExist) {
		if err := s.download(ctx, link, src, path, in.SHA256, verify); err != nil {
			return "", err
		}
	} else {
		return "", fmt.Errorf("runtimes: store: %w", err)
	}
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
	n, err := store.New(s.pool).ImportRuntime(ctx, store.ImportRuntimeParams{Lang: in.Lang, Version: in.Version,
		ArtifactRef: in.SHA256, Sha256: in.SHA256, SignatureOk: signs, EolDate: eol, Notes: in.Notes, ScanJson: scan})
	if err != nil {
		return "", fmt.Errorf("runtimes: import: %w", err)
	}
	if n == 0 {
		return "", published(in.Lang, in.Version)
	}
	return in.SHA256, nil
}

func (s *Service) refuseIfPublished(ctx context.Context, lang, version string) error {
	all, err := store.New(s.pool).Runtimes(ctx)
	if err != nil {
		return fmt.Errorf("runtimes: import: %w", err)
	}
	for _, r := range all {
		if r.Lang == lang && r.Version == version && r.PublishedAt.Valid {
			return published(lang, version)
		}
	}
	return nil
}

func published(lang, version string) error {
	return &Refusal{"published", lang + " " + version + " is published, so its artifact stays as it is. Import a new version instead."}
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

// download fetches link into the store as path, through a temporary file
// in the same folder, and keeps it only if its SHA-256 is sum and verify
// accepts it.
func (s *Service) download(ctx context.Context, link *url.URL, src Source, path, sum string, verify func(*os.File) error) error {
	ctx, cancel := context.WithTimeout(ctx, ImportTimeout)
	defer cancel()
	resp, err := s.get(ctx, link, src)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	tmp, err := os.CreateTemp(src.Dir, ".import-*")
	if err != nil {
		return fmt.Errorf("runtimes: store: %w", err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }() // a no-op once renamed
	defer func() { _ = tmp.Close() }()
	hash := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, hash), io.LimitReader(resp.Body, MaxArtifact+1))
	if err != nil {
		return &Refusal{"download_failed", "The download failed: " + err.Error()}
	}
	if n > MaxArtifact {
		return &Refusal{"too_large", fmt.Sprintf("The artifact is larger than %d GB.", MaxArtifact>>30)}
	}
	if got := hex.EncodeToString(hash.Sum(nil)); got != sum {
		return &Refusal{"checksum_mismatch", "The download's SHA-256 is " + got + ", not the published " + sum + ", so it was thrown away."}
	}
	if err := verify(tmp); err != nil {
		return err
	}
	if err := tmp.Chmod(0o640); err != nil {
		return fmt.Errorf("runtimes: store: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		return fmt.Errorf("runtimes: store: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("runtimes: store: %w", err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("runtimes: store: %w", err)
	}
	return nil
}
