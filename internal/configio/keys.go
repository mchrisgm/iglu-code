// Package configio exports Iglu's configuration as a signed bundle (spec
// §13.4): a zip of one YAML (or JSON) file per object, with a manifest that
// lists every file's SHA-256 and is signed with Iglu's Ed25519 key.
package configio

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/keyring"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// Key is a signing key: its id (from the public key) and both halves.
type Key struct {
	ID      string
	Public  ed25519.PublicKey
	private ed25519.PrivateKey
}

// Keys holds Iglu's config-signing keys.
//
// shortcut: the private key is kept in the database, sealed with the server's
// keyring, because Iglu has no Key Vault client yet; once it does (P1 row 4b),
// read it from `configio.signing_key_ref` instead.
type Keys struct {
	pool *pgxpool.Pool
	ring *keyring.Keyring
}

// NewKeys returns the key store.
func NewKeys(pool *pgxpool.Pool, ring *keyring.Keyring) *Keys { return &Keys{pool: pool, ring: ring} }

var sealContext = []byte("config_signing_keys.private_key")

// KeyID names a public key: the first 16 hex digits of its SHA-256.
func KeyID(public ed25519.PublicKey) string {
	sum := sha256.Sum256(public)
	return hex.EncodeToString(sum[:8])
}

// Current returns the key in use, making one the first time.
func (k *Keys) Current(ctx context.Context) (Key, error) {
	q := store.New(k.pool)
	row, err := q.CurrentSigningKey(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		if err := k.create(ctx, q); err != nil {
			return Key{}, fmt.Errorf("configio: new key: %w", err)
		}
		row, err = q.CurrentSigningKey(ctx)
	}
	if err != nil {
		return Key{}, fmt.Errorf("configio: key: %w", err)
	}
	seed, err := k.ring.Open(row.PrivateKeySealed, sealContext)
	if err != nil {
		return Key{}, fmt.Errorf("configio: key: %w", err)
	}
	if len(seed) != ed25519.SeedSize {
		return Key{}, errors.New("configio: key: the stored key is damaged")
	}
	private := ed25519.NewKeyFromSeed(seed)
	return Key{ID: row.ID, Public: private.Public().(ed25519.PublicKey), private: private}, nil
}

func (k *Keys) create(ctx context.Context, q *store.Queries) error {
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	sealed, err := k.ring.Seal(private.Seed(), sealContext)
	if err != nil {
		return err
	}
	return q.InsertSigningKey(ctx, store.InsertSigningKeyParams{ID: KeyID(public), PublicKey: public, PrivateKeySealed: sealed})
}
