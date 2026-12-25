// Package sshgate lets people use their own editor and terminal with their
// igloos over SSH (spec §26.3): the public keys they register on Profile, and
// the gateway that takes those keys and connects on to the igloo.
package sshgate

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/ssh"

	"github.com/mchrisgm/iglu-code/internal/store"
)

const (
	// MaxKeys is how many keys one person may register (spec §26.3).
	MaxKeys = 5
	// MaxDays is how long one may last (spec §26.3).
	MaxDays   = 365
	mostLabel = 100
	mostKey   = 4096
)

// Allowed is the value of sync.local_ide that opens the gateway.
const Allowed = "ssh_gateway"

// keyTypes are the key types Iglu takes: ed25519 and ECDSA (spec §26.3), in a
// file or on a security key.
var keyTypes = []string{ssh.KeyAlgoED25519, ssh.KeyAlgoECDSA256, ssh.KeyAlgoECDSA384, ssh.KeyAlgoECDSA521, ssh.KeyAlgoSKED25519, ssh.KeyAlgoSKECDSA256}

// Problem is why a key was refused, in words for its person. Field is the
// part of the form it is about, when it is about one.
type Problem struct{ Code, Message, Field string }

func (p *Problem) Error() string { return p.Message }

// Key is a registered public key.
type Key struct {
	ID, UserID, Label, Type, Fingerprint string
	CreatedAt, ExpiresAt                 time.Time
	// LastUsedAt is zero for a key that never connected.
	LastUsedAt time.Time
}

// Keys keeps people's public keys.
type Keys struct {
	pool *store.DB
	now  func() time.Time
}

// NewKeys returns the keys in pool.
func NewKeys(pool *pgxpool.Pool) *Keys { return &Keys{pool: store.Route(pool), now: time.Now} }

// Of lists a person's keys, the oldest first, expired ones too.
func (k *Keys) Of(ctx context.Context, user string) ([]Key, error) {
	var id pgtype.UUID
	if err := id.Scan(user); err != nil {
		return nil, fmt.Errorf("sshgate: %w", err)
	}
	rows, err := store.New(k.pool).SSHKeysOf(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("sshgate: %w", err)
	}
	out := make([]Key, len(rows))
	for i, r := range rows {
		out[i] = fromRow(r)
	}
	return out, nil
}

func fromRow(r store.SshKey) Key {
	kind, _, _ := strings.Cut(r.PublicKey, " ")
	return Key{ID: r.ID.String(), UserID: r.UserID.String(), Label: r.Label, Type: kind, Fingerprint: r.Fingerprint,
		CreatedAt: r.CreatedAt.Time, ExpiresAt: r.ExpiresAt.Time, LastUsedAt: r.LastUsedAt.Time}
}

// Add registers a public key for a person, for days. An empty label takes the
// key's comment.
func (k *Keys) Add(ctx context.Context, user, label, publicKey string, days int) (Key, error) {
	pub, comment, err := parse(publicKey)
	if err != nil {
		return Key{}, err
	}
	if label = strings.TrimSpace(label); label == "" {
		label = strings.TrimSpace(comment)
	}
	switch {
	case label == "":
		return Key{}, &Problem{"invalid", "Name the key, for example after the computer it is on.", "label"}
	case len(label) > mostLabel || strings.ContainsFunc(label, func(r rune) bool { return r < ' ' || r == 0x7f }):
		return Key{}, &Problem{"invalid", fmt.Sprintf("Use at most %d plain characters.", mostLabel), "label"}
	case days < 1 || days > MaxDays:
		return Key{}, &Problem{"invalid", fmt.Sprintf("A key lasts 1 to %d days.", MaxDays), "expires_in_days"}
	}
	var id pgtype.UUID
	if err := id.Scan(user); err != nil {
		return Key{}, fmt.Errorf("sshgate: %w", err)
	}
	var out Key
	err = pgx.BeginFunc(ctx, k.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		if _, err := q.LockUser(ctx, id); err != nil { // two adds at once count one after the other
			return err
		}
		have, err := q.SSHKeysOf(ctx, id)
		if err != nil {
			return err
		}
		if len(have) >= MaxKeys {
			return &Problem{"too_many", fmt.Sprintf("You may have %d keys. Remove one first.", MaxKeys), ""}
		}
		now := k.now()
		row, err := q.InsertSSHKey(ctx, store.InsertSSHKeyParams{UserID: id, Label: label, PublicKey: strings.TrimSpace(string(ssh.MarshalAuthorizedKey(pub))),
			Fingerprint: ssh.FingerprintSHA256(pub), CreatedAt: at(now), ExpiresAt: at(now.AddDate(0, 0, days))})
		if errors.Is(err, pgx.ErrNoRows) {
			return &Problem{"key_taken", "This key is registered already. Make a new one for this computer.", "public_key"}
		}
		out = fromRow(row)
		return err
	})
	return out, err
}

func at(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }

// parse reads one public key as ssh-keygen writes it to a .pub file.
func parse(s string) (ssh.PublicKey, string, error) {
	refuse := func(why string) (ssh.PublicKey, string, error) {
		return nil, "", &Problem{"invalid", why, "public_key"}
	}
	if strings.Contains(s, "PRIVATE KEY") {
		return refuse("This is a private key. Iglu did not keep it. Paste the file that ends in .pub, and make a new key if anyone else could have seen this one.")
	}
	const paste = "Paste the one line of the .pub file, which starts with ssh-ed25519 or ecdsa-sha2."
	if len(s) > mostKey {
		return refuse(paste)
	}
	pub, comment, options, rest, err := ssh.ParseAuthorizedKey([]byte(s))
	if err != nil || len(options) > 0 || strings.TrimSpace(string(rest)) != "" {
		return refuse(paste)
	}
	if !slices.Contains(keyTypes, pub.Type()) {
		return refuse("Iglu takes ed25519 and ECDSA keys only. Make one with ssh-keygen -t ed25519.")
	}
	return pub, comment, nil
}

// Remove deletes a person's key, and says what it was. Its open sessions end
// within seconds.
func (k *Keys) Remove(ctx context.Context, user, id string) (Key, bool, error) {
	var owner, key pgtype.UUID
	if err := owner.Scan(user); err != nil {
		return Key{}, false, fmt.Errorf("sshgate: %w", err)
	}
	if key.Scan(id) != nil {
		return Key{}, false, nil
	}
	row, err := store.New(k.pool).DeleteSSHKey(ctx, store.DeleteSSHKeyParams{ID: key, UserID: owner})
	if errors.Is(err, pgx.ErrNoRows) {
		return Key{}, false, nil
	}
	if err != nil {
		return Key{}, false, fmt.Errorf("sshgate: %w", err)
	}
	return fromRow(row), true, nil
}
