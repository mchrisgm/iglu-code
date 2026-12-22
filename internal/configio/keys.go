// Package configio exports Iglu's configuration as a signed bundle (spec
// §13.4): a zip of one YAML (or JSON) file per object, with a manifest that
// lists every file's SHA-256 and is signed with Iglu's Ed25519 key.
package configio

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/keyring"
	"github.com/mchrisgm/iglu-code/internal/secrets"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// Key is a signing key: its id (from the public key) and both halves.
type Key struct {
	ID      string
	Public  ed25519.PublicKey
	private ed25519.PrivateKey
}

// Keys holds Iglu's config-signing keys. With `configio.signing_key_ref` set
// the key is read from Key Vault; otherwise Iglu makes one and keeps it in its
// database, sealed with the server's keyring.
type Keys struct {
	pool *pgxpool.Pool
	ring *keyring.Keyring
	// Ref returns the Key Vault secret holding the key, or "" for none.
	Ref func() string
	// Vault reads it; nil when Iglu has no Key Vault.
	Vault secrets.Vault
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
	if k.Ref != nil {
		if ref := k.Ref(); ref != "" {
			return k.fromVault(ctx, ref)
		}
	}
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

// Sign signs data with the key (Ed25519). Forensic bundles share the key
// that signs configuration bundles (D-328).
func (k Key) Sign(data []byte) []byte { return ed25519.Sign(k.private, data) }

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

// fromVault reads the key from Key Vault: the 32-byte seed in base64.
func (k *Keys) fromVault(ctx context.Context, ref string) (Key, error) {
	if k.Vault == nil {
		return Key{}, errors.New("configio: configio.signing_key_ref is set but Iglu has no Key Vault (AZURE_KEYVAULT_URL)")
	}
	value, err := k.Vault.Secret(ctx, ref)
	if err != nil {
		return Key{}, fmt.Errorf("configio: signing key %q: %w", ref, err)
	}
	seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(value))
	if err != nil || len(seed) != ed25519.SeedSize {
		return Key{}, fmt.Errorf("configio: signing key %q: want a 32-byte seed in base64", ref) // never echo the value
	}
	private := ed25519.NewKeyFromSeed(seed)
	public := private.Public().(ed25519.PublicKey)
	// Once the vault's key is rotated, what this one signed is still Iglu's own.
	err = store.New(k.pool).RememberSigningKey(ctx, store.RememberSigningKeyParams{ID: KeyID(public), PublicKey: public})
	if err != nil {
		return Key{}, fmt.Errorf("configio: remember signing key: %w", err)
	}
	return Key{ID: KeyID(public), Public: public, private: private}, nil
}
