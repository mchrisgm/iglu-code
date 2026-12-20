package packages

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// MaxCABundleBytes is the largest PEM a bundle takes (§9.1).
const MaxCABundleBytes = 64 << 10

// CABundle is the certificates of private CAs that igloos trust for internal
// registries (§9.1).
type CABundle struct {
	ID, Name, PEM, Notes string
	Certificates         []Certificate
	Version              int
	UpdatedAt            time.Time
}

// Certificate is what one certificate in a bundle says about itself.
type Certificate struct {
	Subject, Issuer, Fingerprint string
	NotBefore, NotAfter          time.Time
	CA                           bool
}

// CABundleDraft is a bundle as someone wants it to be.
type CABundleDraft struct{ Name, PEM, Notes string }

var errBundleNotFound = &Problem{Code: "not_found", Message: "There is no CA bundle with that id."}

// CABundles reads and changes the CA bundle catalogue, inside the
// request's transaction when there is one (a change request's replay).
type CABundles struct{ pool *store.DB }

// NewCABundles returns CABundles on pool.
func NewCABundles(pool *pgxpool.Pool) *CABundles { return &CABundles{pool: store.Route(pool)} }

// List returns every bundle by name.
func (b *CABundles) List(ctx context.Context) ([]CABundle, error) {
	rows, err := store.New(b.pool).CABundles(ctx)
	if err != nil {
		return nil, fmt.Errorf("packages: ca bundles: %w", err)
	}
	out := make([]CABundle, len(rows))
	for i, row := range rows {
		out[i] = bundleOf(row)
	}
	return out, nil
}

// Get returns one bundle.
func (b *CABundles) Get(ctx context.Context, id string) (CABundle, error) {
	row, err := store.New(b.pool).CABundle(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return CABundle{}, errBundleNotFound
	}
	if err != nil {
		return CABundle{}, fmt.Errorf("packages: ca bundle: %w", err)
	}
	return bundleOf(row), nil
}

// Create stores a new bundle under id.
func (b *CABundles) Create(ctx context.Context, id string, d CABundleDraft) (CABundle, error) {
	if !slug.MatchString(id) {
		return CABundle{}, invalid("id", "The id must be 2 to 64 lower-case letters, digits and dashes, such as firm-root.")
	}
	d, err := checkBundle(d)
	if err != nil {
		return CABundle{}, err
	}
	if _, err := store.New(b.pool).InsertCABundle(ctx, store.InsertCABundleParams{ID: id, Name: d.Name, Pem: d.PEM, Notes: d.Notes}); err != nil {
		return CABundle{}, bundleWriteError(err, id, d.Name)
	}
	return b.Get(ctx, id)
}

// Change replaces a bundle with d, at the version the caller read.
func (b *CABundles) Change(ctx context.Context, id string, version int, d CABundleDraft) (CABundle, error) {
	if _, err := b.Get(ctx, id); err != nil {
		return CABundle{}, err
	}
	d, err := checkBundle(d)
	if err != nil {
		return CABundle{}, err
	}
	_, err = store.New(b.pool).UpdateCABundle(ctx, store.UpdateCABundleParams{ID: id, Name: d.Name, Pem: d.PEM, Notes: d.Notes,
		Version: int32(version)}) //nolint:gosec // G115: a version the caller read back, far below 2^31
	if errors.Is(err, pgx.ErrNoRows) {
		return CABundle{}, &Problem{Code: "conflict", Message: "Someone else changed this CA bundle. Reload it and make your change again."}
	}
	if err != nil {
		return CABundle{}, bundleWriteError(err, id, d.Name)
	}
	return b.Get(ctx, id)
}

// Delete removes a bundle no registry points at.
func (b *CABundles) Delete(ctx context.Context, id string) error {
	bundle, err := b.Get(ctx, id)
	if err != nil {
		return err
	}
	_, err = store.New(b.pool).DeleteCABundle(ctx, id)
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23503" {
		return &Problem{Code: "in_use", Message: fmt.Sprintf("%s is used by package registries. Take it off them first.", bundle.Name)}
	}
	if err != nil {
		return fmt.Errorf("packages: delete ca bundle: %w", err)
	}
	return nil
}

// checkBundle trims d and keeps only its certificates, re-encoded, so what
// igloos install is exactly what was checked.
func checkBundle(d CABundleDraft) (CABundleDraft, error) {
	d.Name, d.Notes = strings.TrimSpace(d.Name), strings.TrimSpace(d.Notes)
	if d.Name == "" || len(d.Name) > 100 {
		return d, invalid("name", "Give the bundle a name of up to 100 characters.")
	}
	if len(d.PEM) > MaxCABundleBytes {
		return d, invalid("pem", "The bundle is larger than 64 KB. Keep only the CA certificates igloos need.")
	}
	var out bytes.Buffer
	rest := []byte(d.PEM)
	for {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			break
		}
		if block.Type != "CERTIFICATE" {
			return d, invalid("pem", fmt.Sprintf("The bundle holds a %s. Give certificates only, and never a key.", block.Type))
		}
		if _, err := x509.ParseCertificate(block.Bytes); err != nil {
			return d, invalid("pem", "One of the certificates cannot be read. Export the bundle again as PEM.")
		}
		_ = pem.Encode(&out, &pem.Block{Type: "CERTIFICATE", Bytes: block.Bytes}) // a buffer takes every write
	}
	if out.Len() == 0 {
		return d, invalid("pem", "Paste one or more certificates in PEM form, each starting with -----BEGIN CERTIFICATE-----.")
	}
	if len(bytes.TrimSpace(rest)) > 0 {
		return d, invalid("pem", "There is text after the last certificate that is not a certificate. Remove it.")
	}
	if len(d.Notes) > 2000 {
		return d, invalid("notes", "Keep the notes to 2,000 characters.")
	}
	d.PEM = out.String()
	return d, nil
}

func bundleWriteError(err error, id, name string) error {
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23505" {
		if pg.ConstraintName == "ca_bundles_pkey" {
			return &Problem{Code: "id_taken", Message: fmt.Sprintf("There is already a CA bundle with the id %q.", id), Field: "id"}
		}
		return &Problem{Code: "name_taken", Message: fmt.Sprintf("There is already a CA bundle named %q.", name), Field: "name"}
	}
	return fmt.Errorf("packages: write ca bundle: %w", err)
}

func bundleOf(row store.CaBundle) CABundle {
	out := CABundle{ID: row.ID, Name: row.Name, PEM: row.Pem, Notes: row.Notes, Version: int(row.Version), UpdatedAt: row.UpdatedAt.Time,
		Certificates: []Certificate{}}
	for rest := []byte(row.Pem); ; {
		var block *pem.Block
		if block, rest = pem.Decode(rest); block == nil {
			return out
		}
		c, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			continue // checked when stored
		}
		sum := sha256.Sum256(c.Raw)
		out.Certificates = append(out.Certificates, Certificate{Subject: c.Subject.String(), Issuer: c.Issuer.String(),
			Fingerprint: hex.EncodeToString(sum[:]), NotBefore: c.NotBefore, NotAfter: c.NotAfter, CA: c.IsCA})
	}
}
