// Package keyring encrypts single fields before they are stored (spec §3):
// AES-256-GCM, each ciphertext prefixed with the ID of the key that sealed it,
// so keys can be rotated without downtime.
package keyring

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

var (
	// ErrOpen means a ciphertext is damaged, was altered, or belongs to
	// another context. It deliberately says no more than that.
	ErrOpen = errors.New("keyring: cannot open ciphertext")
	// ErrUnknownKey means the key that sealed a ciphertext is not in the keyring.
	ErrUnknownKey = errors.New("keyring: ciphertext was sealed with a key that is not configured")
)

var keyID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,32}$`)

// Keyring seals with its newest key and opens with any key it holds.
type Keyring struct {
	newest string
	keys   map[string]cipher.AEAD
}

// Parse reads the IGLU_ENC_KEYS format: comma-separated "id:key" entries,
// newest first, where key is 32 bytes in standard base64. Errors name the
// entry by position and ID only, never by its key.
func Parse(spec string) (*Keyring, error) {
	k := &Keyring{keys: map[string]cipher.AEAD{}}
	for i, entry := range strings.Split(spec, ",") {
		id, encoded, found := strings.Cut(strings.TrimSpace(entry), ":")
		if !found || !keyID.MatchString(id) {
			return nil, fmt.Errorf("entry %d: want id:key, where id is 1 to 32 letters, digits, '-' or '_'", i+1)
		}
		raw, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil || len(raw) != 32 {
			return nil, fmt.Errorf("entry %d (%s): the key must be 32 bytes in base64, as printed by `openssl rand -base64 32`", i+1, id)
		}
		if allZero(raw) {
			return nil, fmt.Errorf("entry %d (%s): the key is all zeros; generate a random one", i+1, id)
		}
		if _, dup := k.keys[id]; dup {
			return nil, fmt.Errorf("entry %d: the ID %s is used twice", i+1, id)
		}
		block, err := aes.NewCipher(raw)
		if err != nil {
			return nil, err
		}
		aead, err := cipher.NewGCM(block)
		if err != nil {
			return nil, err
		}
		k.keys[id] = aead
		if i == 0 {
			k.newest = id
		}
	}
	return k, nil
}

func allZero(b []byte) bool {
	for _, v := range b {
		if v != 0 {
			return false
		}
	}
	return true
}

// Seal encrypts plaintext with the newest key. context names where the value
// lives (for example "identities.refresh_token"); Open must be given the same
// one, so a ciphertext copied into another column or table does not open.
//
// The result is: 1 byte ID length, the key ID, a 12-byte random nonce, then
// the GCM output. Random nonces are safe for about 2^32 values per key;
// rotate keys long before that.
func (k *Keyring) Seal(plaintext, context []byte) ([]byte, error) {
	aead := k.keys[k.newest]
	out := make([]byte, 0, 1+len(k.newest)+aead.NonceSize()+len(plaintext)+aead.Overhead())
	out = append(out, byte(len(k.newest))) //nolint:gosec // G115: Parse limits IDs to 32 bytes
	out = append(out, k.newest...)
	header := len(out)
	out = out[:header+aead.NonceSize()]
	if _, err := rand.Read(out[header:]); err != nil {
		return nil, err
	}
	return aead.Seal(out, out[header:], plaintext, additional(out[:header], context)), nil
}

// Open decrypts a value produced by Seal with the same context.
func (k *Keyring) Open(ciphertext, context []byte) ([]byte, error) {
	id, rest, ok := split(ciphertext)
	if !ok {
		return nil, ErrOpen
	}
	aead, known := k.keys[id]
	if !known {
		return nil, ErrUnknownKey
	}
	if len(rest) < aead.NonceSize()+aead.Overhead() {
		return nil, ErrOpen
	}
	header := ciphertext[:len(ciphertext)-len(rest)]
	plaintext, err := aead.Open(nil, rest[:aead.NonceSize()], rest[aead.NonceSize():], additional(header, context))
	if err != nil {
		return nil, ErrOpen
	}
	return plaintext, nil
}

// Stale reports whether ciphertext was sealed with a key other than the
// newest, and so should be sealed again during key rotation.
func (k *Keyring) Stale(ciphertext []byte) bool {
	id, _, ok := split(ciphertext)
	return !ok || id != k.newest
}

func split(ciphertext []byte) (id string, rest []byte, ok bool) {
	if len(ciphertext) == 0 {
		return "", nil, false
	}
	n := int(ciphertext[0])
	if n == 0 || len(ciphertext) < 1+n {
		return "", nil, false
	}
	return string(ciphertext[1 : 1+n]), ciphertext[1+n:], true
}

// additional binds the key ID header and the caller's context to the
// ciphertext, so neither can be swapped.
func additional(header, context []byte) []byte {
	return append(append(make([]byte, 0, len(header)+len(context)), header...), context...)
}
