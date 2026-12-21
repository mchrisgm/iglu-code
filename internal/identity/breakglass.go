package identity

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1" //nolint:gosec // G505: TOTP (RFC 6238) is defined over HMAC-SHA-1, which authenticator apps use
	"crypto/subtle"
	"encoding/base32"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"net/netip"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// BreakGlass is the provider of a session signed in with the break-glass
// account (spec §4). It is not an identity anyone can link.
const BreakGlass Provider = "breakglass"

// Admin says whether roles count in a session signed in this way: Microsoft
// and the break-glass account only, never GitHub (spec §4).
func (p Provider) Admin() bool { return p == Microsoft || p == BreakGlass }

// Admin says whether roles count in this session.
func (s Session) Admin() bool { return s.AuthProvider.Admin() }

// BreakGlassName is the display name of the break-glass user.
const BreakGlassName = "Break-glass admin"

var (
	// ErrNoBreakGlass means iglu-admin breakglass setup has not been run.
	ErrNoBreakGlass = errors.New("identity: the break-glass account is not set up")
	// ErrBreakGlassRefused is every failed break-glass sign-in: switched off,
	// its time over, or a wrong password or code. One error, so an answer
	// tells nothing about which part was wrong.
	ErrBreakGlassRefused = errors.New("identity: break-glass sign-in refused")
)

// totpBytes is the size of a new TOTP secret: 160 bits, RFC 4226's advice.
const totpBytes = 20

var base32NoPad = base32.StdEncoding.WithPadding(base32.NoPadding)

var glassContext = []byte("break-glass totp")

// SetUpBreakGlass makes the break-glass user the first time, gives the
// account a new TOTP secret, switches it off, and returns the secret in
// base32 to be printed once for an authenticator app.
func (s *Service) SetUpBreakGlass(ctx context.Context) (string, error) {
	secret := make([]byte, totpBytes)
	if _, err := rand.Read(secret); err != nil {
		return "", fmt.Errorf("identity: break-glass secret: %w", err)
	}
	sealed, err := s.keys.Seal(secret, glassContext)
	if err != nil {
		return "", fmt.Errorf("identity: break-glass secret: %w", err)
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		row, err := q.BreakGlassForUpdate(ctx)
		if errors.Is(err, pgx.ErrNoRows) {
			id, err := q.CreateUser(ctx, store.CreateUserParams{DisplayName: BreakGlassName})
			if err != nil {
				return err
			}
			return q.InsertBreakGlass(ctx, store.InsertBreakGlassParams{UserID: id, TotpSecretEnc: sealed})
		}
		if err != nil {
			return err
		}
		if err := q.SetBreakGlassSecret(ctx, sealed); err != nil {
			return err
		}
		_, err = q.DeleteUserSessions(ctx, row.UserID)
		return err
	})
	if err != nil {
		return "", fmt.Errorf("identity: set up break-glass: %w", err)
	}
	return base32NoPad.EncodeToString(secret), nil
}

// EnableBreakGlass switches the account on for d and returns its new
// one-time password, which replaces any earlier one.
func (s *Service) EnableBreakGlass(ctx context.Context, d time.Duration) (password string, until time.Time, err error) {
	raw := make([]byte, 15)
	if _, err := rand.Read(raw); err != nil {
		return "", time.Time{}, fmt.Errorf("identity: break-glass password: %w", err)
	}
	password = base32NoPad.EncodeToString(raw) // 24 letters and digits, easy to type
	until = s.now().Add(d)
	q := store.New(s.pool)
	row, err := q.BreakGlass(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", time.Time{}, ErrNoBreakGlass
	}
	if err != nil {
		return "", time.Time{}, fmt.Errorf("identity: enable break-glass: %w", err)
	}
	// An account suspended before suspending it was refused would take the
	// password and then have no session.
	if err := q.ReinstateUser(ctx, row.UserID); err != nil {
		return "", time.Time{}, fmt.Errorf("identity: enable break-glass: %w", err)
	}
	if err := q.EnableBreakGlass(ctx, store.EnableBreakGlassParams{PasswordHash: hash(password), EnabledUntil: timestamp(until)}); err != nil {
		return "", time.Time{}, fmt.Errorf("identity: enable break-glass: %w", err)
	}
	return password, until, nil
}

// DisableBreakGlass switches the account off and ends its sessions.
func (s *Service) DisableBreakGlass(ctx context.Context) error {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		row, err := q.BreakGlassForUpdate(ctx)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNoBreakGlass
		}
		if err != nil {
			return err
		}
		if err := q.DisableBreakGlass(ctx); err != nil {
			return err
		}
		_, err = q.DeleteUserSessions(ctx, row.UserID)
		return err
	})
	if err != nil && !errors.Is(err, ErrNoBreakGlass) {
		return fmt.Errorf("identity: disable break-glass: %w", err)
	}
	return err
}

// BreakGlassUser returns the break-glass user's id, or ErrNoBreakGlass.
func (s *Service) BreakGlassUser(ctx context.Context) (string, error) {
	row, err := store.New(s.pool).BreakGlass(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNoBreakGlass
	}
	if err != nil {
		return "", fmt.Errorf("identity: break-glass: %w", err)
	}
	return row.UserID.String(), nil
}

// SignInBreakGlass checks the one-time password and a TOTP code and returns
// a session token. The password works once, as does each code; the session
// ends when the account's time is over (spec §4).
func (s *Service) SignInBreakGlass(ctx context.Context, password, code string, c Client) (string, error) {
	raw := make([]byte, tokenBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("identity: random token: %w", err)
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	now := s.now()
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		row, err := q.BreakGlassForUpdate(ctx)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrBreakGlassRefused
		}
		if err != nil {
			return err
		}
		if !row.EnabledUntil.Valid || !now.Before(row.EnabledUntil.Time) || row.PasswordHash == nil ||
			subtle.ConstantTimeCompare(row.PasswordHash, hash(password)) != 1 {
			return ErrBreakGlassRefused
		}
		secret, err := s.keys.Open(row.TotpSecretEnc, glassContext)
		if err != nil {
			return err
		}
		step, ok := matchTOTP(secret, code, now, row.LastStep)
		if !ok {
			return ErrBreakGlassRefused
		}
		if err := q.UseBreakGlass(ctx, step); err != nil {
			return err
		}
		lifetime, _ := s.timeouts()
		ends := now.Add(lifetime)
		if row.EnabledUntil.Time.Before(ends) {
			ends = row.EnabledUntil.Time
		}
		var ip *netip.Addr
		if c.IP.IsValid() {
			ip = &c.IP
		}
		return q.CreateSession(ctx, store.CreateSessionParams{
			IDHash: hash(token), UserID: row.UserID, AuthProvider: string(BreakGlass), Ip: ip,
			UserAgent: c.UserAgent, CreatedAt: timestamp(now),
			ExpiresAt: timestamp(ends), AuthenticatedAt: timestamp(now),
		})
	})
	if errors.Is(err, ErrBreakGlassRefused) {
		return "", err
	}
	if err != nil {
		return "", fmt.Errorf("identity: break-glass sign-in: %w", err)
	}
	return token, nil
}

// matchTOTP accepts the code of the current 30-second step or the one either
// side, for clock drift, if that step comes after the last one used.
func matchTOTP(secret []byte, code string, now time.Time, lastStep int64) (int64, bool) {
	current := now.Unix() / 30
	for _, step := range []int64{current - 1, current, current + 1} {
		if step > lastStep && subtle.ConstantTimeCompare([]byte(totp(secret, step)), []byte(code)) == 1 {
			return step, true
		}
	}
	return 0, false
}

// TOTPCode is the code an authenticator app shows at a moment for a base32
// secret from SetUpBreakGlass, so the person setting it up can check theirs.
func TOTPCode(secret string, at time.Time) (string, error) {
	raw, err := base32NoPad.DecodeString(secret)
	if err != nil {
		return "", fmt.Errorf("identity: TOTP secret: %w", err)
	}
	return totp(raw, at.Unix()/30), nil
}

// totp is the six-digit RFC 6238 code for one 30-second step.
func totp(secret []byte, step int64) string {
	mac := hmac.New(sha1.New, secret)
	_ = binary.Write(mac, binary.BigEndian, uint64(step)) //nolint:gosec // G115: steps are positive
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 0x0f
	value := binary.BigEndian.Uint32(sum[offset:offset+4]) & 0x7fffffff
	return fmt.Sprintf("%06d", value%1_000_000)
}
