// Package clitoken signs the iglu command in (spec §24.7): the OAuth 2.0
// device authorization flow (RFC 8628) and the tokens it ends in. Its wire
// format is the RFC's, so any OAuth client library can speak it. The tokens
// of AI assistants, which connect in the browser, are kept beside them
// (extension spec §51).
package clitoken

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"math/big"
	"net/netip"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/cliapi"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// AccessPrefix starts every access token.
const AccessPrefix = "iglu_at_"

const (
	codeLife    = 10 * time.Minute
	accessLife  = 12 * time.Hour
	refreshLife = 30 * 24 * time.Hour
	// pollJitter forgives a poll that the network delivered a little early.
	pollJitter = time.Second
	// touchEvery is how often a token's last use is written.
	touchEvery = time.Minute
	// codeAlphabet has no vowels, so a code spells no word, and no digits, so
	// none looks like a letter (RFC 8628 §6.1). Eight give about 34 bits, and
	// one lives ten minutes behind a sign-in and a rate limit.
	codeAlphabet = "BCDFGHJKLMNPQRSTVWXZ"
	codeLength   = 8
)

var (
	// ErrNoRequest means no sign-in waits under a user code: it was mistyped,
	// expired or decided already.
	ErrNoRequest = errors.New("clitoken: no such sign-in request")
	// ErrNoToken means a token is unknown, expired or revoked, or its person
	// is suspended.
	ErrNoToken = errors.New("clitoken: no such token")
)

// OAuthError is a refusal in the words of RFC 6749 §5.2 and RFC 8628 §3.5.
type OAuthError struct {
	Code, Description string
	// Reused is the sign-in that ended because its spent refresh token came
	// back.
	Reused *Revoked
}

func (e *OAuthError) Error() string { return "clitoken: " + e.Code + ": " + e.Description }

// Revoked is a sign-in that ended.
type Revoked struct{ ID, UserID, DisplayName string }

// Machine is the computer a sign-in comes from. All but IP is what the
// computer says about itself.
type Machine struct {
	Name, OS, Version string
	IP                netip.Addr
}

// Request is a sign-in that waits for a person's decision.
type Request struct {
	Machine
	Scopes               []string
	CreatedAt, ExpiresAt time.Time
}

// Device is the answer to a machine that wants to sign in.
type Device struct {
	DeviceCode, UserCode string
	ExpiresIn, Interval  time.Duration
}

// Tokens are what a machine holds once it is signed in.
type Tokens struct {
	ID, UserID, DisplayName string
	Access, Refresh         string
	Scopes                  []string
	ExpiresIn               time.Duration
}

// Token is an access token that holds, and whose it is.
type Token struct {
	ID, UserID, DisplayName, Email string
	Scopes                         []string
	SignedInAt                     time.Time
	// Confirmed is how the person of an assistant showed who they are.
	Confirmed Confirmed
}

// SignedIn is a signed-in machine as its person sees it.
type SignedIn struct {
	Machine
	ID string
	// Kind is Command, App or Key.
	Kind                             string
	Confirmed                        Confirmed
	Scopes                           []string
	CreatedAt, LastUsedAt, ExpiresAt time.Time
}

// Service keeps device sign-ins and CLI tokens.
type Service struct {
	pool *store.DB
	now  func() time.Time
}

// New returns a Service on pool.
func New(pool *pgxpool.Pool) *Service { return &Service{pool: store.Route(pool), now: time.Now} }

// Begin starts a sign-in for a machine that asks for scopes, or for
// cliapi.Scopes if it names none.
func (s *Service) Begin(ctx context.Context, m Machine, scopes []string) (Device, error) {
	scopes, err := checked(scopes)
	if err != nil {
		return Device{}, err
	}
	now := s.now()
	d := Device{DeviceCode: secret("iglu_dc_"), ExpiresIn: codeLife, Interval: 5 * time.Second}
	d.UserCode, err = userCode()
	if err != nil {
		return Device{}, fmt.Errorf("clitoken: begin: %w", err)
	}
	if err := store.New(s.pool).InsertDeviceCode(ctx, store.InsertDeviceCodeParams{
		DeviceHash: hash(d.DeviceCode), UserCode: d.UserCode, Scopes: scopes, Machine: Shown(m.Name), Os: Shown(m.OS), ClientVersion: Shown(m.Version),
		Ip: addr(m.IP), CreatedAt: at(now), ExpiresAt: at(now.Add(codeLife)),
	}); err != nil {
		return Device{}, fmt.Errorf("clitoken: begin: %w", err)
	}
	return d, nil
}

// Pending is the sign-in that waits under a user code, for the person to
// check before they decide.
func (s *Service) Pending(ctx context.Context, code string) (Request, error) {
	r, err := store.New(s.pool).PendingDeviceCode(ctx, store.PendingDeviceCodeParams{UserCode: NormalCode(code), Now: at(s.now())})
	if errors.Is(err, pgx.ErrNoRows) {
		return Request{}, ErrNoRequest
	}
	if err != nil {
		return Request{}, fmt.Errorf("clitoken: pending: %w", err)
	}
	return Request{Machine: machine(r.Machine, r.Os, r.ClientVersion, r.Ip), Scopes: r.Scopes, CreatedAt: r.CreatedAt.Time, ExpiresAt: r.ExpiresAt.Time}, nil
}

// Decide signs the waiting machine in as userID, or turns it away. A request
// is decided once.
func (s *Service) Decide(ctx context.Context, code, userID string, approve bool) (Request, error) {
	var id pgtype.UUID
	if err := id.Scan(userID); err != nil {
		return Request{}, fmt.Errorf("clitoken: decide: %w", err)
	}
	r, err := store.New(s.pool).DecideDeviceCode(ctx, store.DecideDeviceCodeParams{UserCode: NormalCode(code), UserID: id, Approved: approve, Now: at(s.now())})
	if errors.Is(err, pgx.ErrNoRows) {
		return Request{}, ErrNoRequest
	}
	if err != nil {
		return Request{}, fmt.Errorf("clitoken: decide: %w", err)
	}
	return Request{Machine: machine(r.Machine, r.Os, r.ClientVersion, r.Ip), Scopes: r.Scopes, CreatedAt: r.CreatedAt.Time, ExpiresAt: r.ExpiresAt.Time}, nil
}

// Redeem answers a machine that polls with its device code: its tokens once
// the person approved, and an *OAuthError that says why not until then.
func (s *Service) Redeem(ctx context.Context, deviceCode string) (Tokens, error) {
	var out Tokens
	var refusal *OAuthError
	now := s.now()
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		d, err := q.LockDeviceCode(ctx, hash(deviceCode))
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			refusal = &OAuthError{Code: "invalid_grant", Description: "This device code is not known. Run iglu login again."}
			return nil
		case err != nil:
			return err
		case !now.Before(d.ExpiresAt.Time):
			refusal = &OAuthError{Code: "expired_token", Description: "The code expired before anyone approved it. Run iglu login again."}
			return q.DeleteDeviceCode(ctx, d.DeviceHash)
		case !d.Approved.Valid:
			poll := d.PollSeconds
			refusal = &OAuthError{Code: "authorization_pending", Description: "Nobody has approved this sign-in yet."}
			if d.LastPolledAt.Valid && now.Sub(d.LastPolledAt.Time) < time.Duration(poll)*time.Second-pollJitter {
				refusal = &OAuthError{Code: "slow_down", Description: "Ask less often."}
				poll += 5 // the step RFC 8628 §3.5 has the client take as well
			}
			return q.PolledDeviceCode(ctx, store.PolledDeviceCodeParams{DeviceHash: d.DeviceHash, Now: at(now), PollSeconds: poll})
		case !d.Approved.Bool || d.UserStatus != "active":
			refusal = &OAuthError{Code: "access_denied", Description: "The sign-in was turned down."}
			return q.DeleteDeviceCode(ctx, d.DeviceHash)
		}
		out = Tokens{UserID: d.UserID.String(), DisplayName: d.DisplayName, Access: secret(AccessPrefix), Refresh: secret("iglu_rt_"), Scopes: d.Scopes, ExpiresIn: accessLife}
		id, err := q.InsertCLIToken(ctx, store.InsertCLITokenParams{
			UserID: d.UserID, Scopes: d.Scopes, TokenHash: hash(out.Access), TokenExpiresAt: at(now.Add(accessLife)), RefreshHash: hash(out.Refresh),
			Machine: d.Machine, Os: d.Os, ClientVersion: d.ClientVersion, Ip: d.Ip, Now: at(now), ExpiresAt: at(now.Add(refreshLife)),
		})
		if err != nil {
			return err
		}
		out.ID = id.String()
		return q.DeleteDeviceCode(ctx, d.DeviceHash)
	})
	if err != nil {
		return Tokens{}, fmt.Errorf("clitoken: redeem: %w", err)
	}
	if refusal != nil {
		return Tokens{}, refusal
	}
	return out, nil
}

// Refresh trades a refresh token for new tokens, until 30 days after the
// sign-in. Each works once: one that comes back was copied, so the whole
// sign-in ends (RFC 9700 §4.14.2).
func (s *Service) Refresh(ctx context.Context, refresh string) (Tokens, error) {
	return s.refresh(ctx, refresh, nil, AccessPrefix, "Run iglu login.")
}

// refresh is Refresh for the iglu command, or for the assistant with the
// client ID that client is the hash of. again says how to sign in anew.
func (s *Service) refresh(ctx context.Context, refresh string, client []byte, prefix, again string) (Tokens, error) {
	var out Tokens
	var refusal *OAuthError
	now := s.now()
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		t, err := q.LockCLIRefresh(ctx, store.LockCLIRefreshParams{RefreshHash: hash(refresh), ClientHash: client, Now: at(now)})
		if errors.Is(err, pgx.ErrNoRows) {
			refusal = &OAuthError{Code: "invalid_grant", Description: "This sign-in has ended. " + again}
			return nil
		}
		if err != nil {
			return err
		}
		if !t.Current {
			refusal = &OAuthError{Code: "invalid_grant", Description: "This sign-in was used from two places, so it has ended. " + again,
				Reused: &Revoked{ID: t.ID.String(), UserID: t.UserID.String(), DisplayName: t.DisplayName}}
			_, err := q.RevokeCLIToken(ctx, store.RevokeCLITokenParams{ID: t.ID, UserID: t.UserID, Now: at(now)})
			return err
		}
		life := min(accessLife, t.ExpiresAt.Time.Sub(now))
		out = Tokens{ID: t.ID.String(), UserID: t.UserID.String(), Access: secret(prefix), Refresh: secret("iglu_rt_"), Scopes: t.Scopes, ExpiresIn: life}
		return q.RotateCLIToken(ctx, store.RotateCLITokenParams{ID: t.ID, TokenHash: hash(out.Access), TokenExpiresAt: at(now.Add(life)), RefreshHash: hash(out.Refresh), Now: at(now)})
	})
	if err != nil {
		return Tokens{}, fmt.Errorf("clitoken: refresh: %w", err)
	}
	if refusal != nil {
		return Tokens{}, refusal
	}
	return out, nil
}

// Check returns whose access token this is and what it may do, or
// ErrNoToken.
func (s *Service) Check(ctx context.Context, access string) (Token, error) {
	return s.check(ctx, access, false)
}

func (s *Service) check(ctx context.Context, access string, assistant bool) (Token, error) {
	q, now := store.New(s.pool), s.now()
	t, err := q.CLIToken(ctx, store.CLITokenParams{TokenHash: hash(access), Assistant: assistant, Now: at(now)})
	if errors.Is(err, pgx.ErrNoRows) {
		return Token{}, ErrNoToken
	}
	if err != nil {
		return Token{}, fmt.Errorf("clitoken: check: %w", err)
	}
	if now.Sub(t.LastUsedAt.Time) >= touchEvery {
		if err := q.TouchCLIToken(ctx, store.TouchCLITokenParams{ID: t.ID, Now: at(now)}); err != nil {
			return Token{}, fmt.Errorf("clitoken: check: %w", err)
		}
	}
	return Token{ID: t.ID.String(), UserID: t.UserID.String(), DisplayName: t.DisplayName, Email: t.Email.String, Scopes: t.Scopes, SignedInAt: t.CreatedAt.Time,
		Confirmed: Confirmed{Provider: t.AuthProvider, At: t.AuthenticatedAt.Time}}, nil
}

// Of lists a person's signed-in machines and assistants, the last used first.
func (s *Service) Of(ctx context.Context, userID string) ([]SignedIn, error) {
	var id pgtype.UUID
	if err := id.Scan(userID); err != nil {
		return nil, fmt.Errorf("clitoken: list: %w", err)
	}
	rows, err := store.New(s.pool).CLITokensOf(ctx, store.CLITokensOfParams{UserID: id, Now: at(s.now())})
	if err != nil {
		return nil, fmt.Errorf("clitoken: list: %w", err)
	}
	out := make([]SignedIn, len(rows))
	for i, r := range rows {
		out[i] = SignedIn{ID: r.ID.String(), Kind: r.Kind, Confirmed: Confirmed{Provider: r.AuthProvider, At: r.AuthenticatedAt.Time}, Machine: machine(r.Machine, r.Os, r.ClientVersion, r.Ip), Scopes: r.Scopes,
			CreatedAt: r.CreatedAt.Time, LastUsedAt: r.LastUsedAt.Time, ExpiresAt: r.ExpiresAt.Time}
	}
	return out, nil
}

// Revoke ends one of a person's sign-ins, and says whether there was one.
func (s *Service) Revoke(ctx context.Context, userID, tokenID string) (bool, error) {
	var user, id pgtype.UUID
	if user.Scan(userID) != nil || id.Scan(tokenID) != nil {
		return false, nil
	}
	n, err := store.New(s.pool).RevokeCLIToken(ctx, store.RevokeCLITokenParams{ID: id, UserID: user, Now: at(s.now())})
	if err != nil {
		return false, fmt.Errorf("clitoken: revoke: %w", err)
	}
	return n > 0, nil
}

// SignOut ends the sign-in that either of its tokens belongs to, and returns
// it, or ErrNoToken if it had ended.
func (s *Service) SignOut(ctx context.Context, token string) (Revoked, error) {
	r, err := store.New(s.pool).RevokeCLITokenBySecret(ctx, store.RevokeCLITokenBySecretParams{SecretHash: hash(token), Now: at(s.now())})
	if errors.Is(err, pgx.ErrNoRows) {
		return Revoked{}, ErrNoToken
	}
	if err != nil {
		return Revoked{}, fmt.Errorf("clitoken: sign out: %w", err)
	}
	return Revoked{ID: r.ID.String(), UserID: r.UserID.String(), DisplayName: r.DisplayName}, nil
}

// Sweep deletes what has ended. Every check refuses it already; this keeps
// the tables small.
func (s *Service) Sweep(ctx context.Context) error {
	q, now := store.New(s.pool), at(s.now())
	if err := q.SweepDeviceCodes(ctx, now); err != nil {
		return fmt.Errorf("clitoken: sweep: %w", err)
	}
	if err := q.SweepAssistantCodes(ctx, now); err != nil {
		return fmt.Errorf("clitoken: sweep: %w", err)
	}
	if err := q.SweepCLITokens(ctx, now); err != nil {
		return fmt.Errorf("clitoken: sweep: %w", err)
	}
	return nil
}

// NormalCode is a user code as it is stored, however a person typed it.
func NormalCode(code string) string {
	var out []rune
	for _, r := range strings.ToUpper(code) {
		if strings.ContainsRune(codeAlphabet, r) {
			out = append(out, r)
		} else if r != '-' && !unicode.IsSpace(r) {
			return "" // never a code, so it finds none
		}
	}
	if len(out) != codeLength {
		return ""
	}
	return string(out[:4]) + "-" + string(out[4:])
}

func userCode() (string, error) {
	out := make([]byte, codeLength)
	for i := range out {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(codeAlphabet))))
		if err != nil {
			return "", err
		}
		out[i] = codeAlphabet[n.Int64()]
	}
	return NormalCode(string(out)), nil
}

func checked(scopes []string) ([]string, error) {
	if len(scopes) == 0 {
		return cliapi.Scopes, nil
	}
	for _, scope := range scopes {
		if scope != cliapi.ScopeMCP && scope != cliapi.ScopeMCPWork && !slices.Contains(cliapi.Scopes, scope) {
			return nil, &OAuthError{Code: "invalid_scope", Description: "Iglu has no scope of that name for a CLI token."}
		}
	}
	return slices.Compact(slices.Sorted(slices.Values(scopes))), nil
}

// Shown is a machine's own word about itself, cut to what a page can show.
func Shown(text string) string {
	out := strings.TrimSpace(strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, strings.ToValidUTF8(text, "")))
	if r := []rune(out); len(r) > 100 {
		return string(r[:100])
	}
	return out
}

func machine(name, os, version string, ip *netip.Addr) Machine {
	m := Machine{Name: name, OS: os, Version: version}
	if ip != nil {
		m.IP = *ip
	}
	return m
}

// secret is 256 random bits. The prefix lets secret scanners know one that
// leaked.
func secret(prefix string) string {
	raw := make([]byte, 32)
	_, _ = rand.Read(raw) // never fails (crypto/rand)
	return prefix + base64.RawURLEncoding.EncodeToString(raw)
}

// hash is what the database keeps of a secret. There is nothing to guess in
// 256 random bits, so a plain SHA-256 is enough.
func hash(secret string) []byte {
	sum := sha256.Sum256([]byte(secret))
	return sum[:]
}

func addr(ip netip.Addr) *netip.Addr {
	if !ip.IsValid() {
		return nil
	}
	return &ip
}

func at(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }
