package projects

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/keyring"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// ArchiveMaxBytes and ArchiveMaxFiles cap an uploaded starter (spec §10.1:
// tarballs of at most 20 MB); the agent checks the same unpacked.
const (
	ArchiveMaxBytes = 20 << 20
	ArchiveMaxFiles = 5000
)

var archiveRef = regexp.MustCompile(`^[0-9a-f]{64}$`)

// Archives keeps uploaded starters, sealed with the platform keyring.
type Archives struct {
	pool *store.DB
	keys *keyring.Keyring
}

// NewArchives returns Archives on pool, sealing with keys.
func NewArchives(pool *pgxpool.Pool, keys *keyring.Keyring) *Archives {
	return &Archives{pool: store.Route(pool), keys: keys}
}

// Uploaded is a stored archive: its ref (SHA-256), size and file count.
type Uploaded struct {
	Ref          string
	Bytes, Files int
}

// Save checks an uploaded starter and stores it sealed, by its SHA-256.
// The same archive twice is stored once.
func (a *Archives) Save(ctx context.Context, archive []byte, by string) (Uploaded, error) {
	files, err := CheckArchive(archive)
	if err != nil {
		return Uploaded{}, invalid("archive", err.Error())
	}
	sum := sha256.Sum256(archive)
	ref := hex.EncodeToString(sum[:])
	sealed, err := a.keys.Seal(archive, []byte("repo_template_archive:"+ref))
	if err != nil {
		return Uploaded{}, err
	}
	var user pgtype.UUID
	_ = user.Scan(by)
	err = store.New(a.pool).InsertRepoTemplateArchive(ctx, store.InsertRepoTemplateArchiveParams{
		Sha256: ref, Sealed: sealed, Bytes: int32(len(archive)), Files: int32(files), UploadedBy: user}) //nolint:gosec // G115: at most 20 MB and 5,000 files
	if err != nil {
		return Uploaded{}, fmt.Errorf("projects: save archive: %w", err)
	}
	return Uploaded{Ref: ref, Bytes: len(archive), Files: files}, nil
}

// Purge deletes the uploads nothing uses any more (#309) and returns their
// refs.
func (a *Archives) Purge(ctx context.Context) ([]string, error) {
	gone, err := store.New(a.pool).PurgeRepoTemplateArchives(ctx)
	if err != nil {
		return nil, fmt.Errorf("projects: purge archives: %w", err)
	}
	return gone, nil
}

// Open is the uploaded starter ref, unsealed.
func (a *Archives) Open(ctx context.Context, ref string) ([]byte, error) {
	sealed, err := store.New(a.pool).RepoTemplateArchive(ctx, ref)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("projects: no uploaded starter %s", ref)
	}
	if err != nil {
		return nil, fmt.Errorf("projects: open archive: %w", err)
	}
	return a.keys.Open(sealed, []byte("repo_template_archive:"+ref))
}

// Exists says whether an uploaded starter is stored under ref.
func (a *Archives) Exists(ctx context.Context, ref string) (bool, error) {
	if !archiveRef.MatchString(ref) {
		return false, nil
	}
	return store.New(a.pool).RepoTemplateArchiveExists(ctx, ref)
}

// CheckArchive says whether archive is a starter the agent will take: a
// gzipped tar of at most ArchiveMaxBytes, packed and unpacked, and
// ArchiveMaxFiles entries, holding only files and folders with names that
// stay inside the repository and out of .git. It returns how many files.
func CheckArchive(archive []byte) (int, error) {
	if len(archive) == 0 || len(archive) > ArchiveMaxBytes {
		return 0, errors.New("a starter is a gzipped tar of at most 20 MB")
	}
	zr, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return 0, errors.New("a starter is a gzipped tar (.tar.gz)")
	}
	tr := tar.NewReader(zr)
	var total int64
	files := 0
	for entries := 0; ; entries++ {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return 0, errors.New("the tar cannot be read")
		}
		if entries >= ArchiveMaxFiles {
			return 0, fmt.Errorf("a starter holds at most %d files and folders", ArchiveMaxFiles)
		}
		name := path.Clean(strings.TrimPrefix(h.Name, "./"))
		switch {
		case name == ".":
			continue
		case path.IsAbs(name) || name == ".." || strings.HasPrefix(name, "../") || name == ".git" || strings.HasPrefix(name, ".git/"):
			return 0, fmt.Errorf("%s is outside the repository or inside .git", h.Name)
		case h.Typeflag == tar.TypeXGlobalHeader: // git archive's commit id, not a file
			continue
		case h.Typeflag == tar.TypeDir:
			continue
		case h.Typeflag != tar.TypeReg:
			return 0, fmt.Errorf("%s is not a plain file or folder", h.Name)
		}
		total += h.Size
		if total > ArchiveMaxBytes {
			return 0, errors.New("a starter is at most 20 MB unpacked")
		}
		if _, err := io.CopyN(io.Discard, tr, h.Size); err != nil {
			return 0, errors.New("the tar cannot be read")
		}
		files++
	}
	if files == 0 {
		return 0, errors.New("the starter holds no files")
	}
	return files, nil
}
