package scim

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/store"
)

const (
	// TokensMax is how many tokens can be good at one time: the one in use,
	// and the one that takes its place.
	TokensMax = 2
	// TokenDaysMax is the longest a token lasts.
	TokenDaysMax = 365
)

// Problem is why a token cannot be made or revoked, for the person asking.
type Problem struct{ Code, Message string }

func (p *Problem) Error() string { return "scim: " + p.Code + ": " + p.Message }

var errNoToken = &Refusal{Status: http.StatusUnauthorized}

// authenticate finds the token a request came with. The provider learns only
// that it was no good; the log says why.
func (s *Service) authenticate(ctx context.Context, r *http.Request) (token, error) {
	scheme, secret, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	from := s.ClientIP(ctx).Unmap()
	refuse := func(why string) (token, error) {
		slog.WarnContext(ctx, "SCIM request refused", "event", "scim.refused", "reason", why, "ip", from.String())
		return token{}, errNoToken
	}
	if !strings.EqualFold(scheme, "Bearer") || secret == "" {
		return refuse("no bearer token")
	}
	now := s.Now()
	rows, err := store.New(s.pool).SCIMTokensInForce(ctx, store.SCIMTokensInForceParams{Now: at(now), Issuer: s.Issuer()})
	if err != nil {
		return token{}, err
	}
	sum := sha256.Sum256([]byte(strings.TrimSpace(secret)))
	var found *store.SCIMTokensInForceRow
	for i, row := range rows {
		if subtle.ConstantTimeCompare(row.Hash, sum[:]) == 1 {
			found = &rows[i]
		}
	}
	if found == nil {
		return refuse("unknown, expired or revoked token")
	}
	if len(found.Addresses) > 0 && !slices.ContainsFunc(found.Addresses, func(text string) bool {
		network, err := netip.ParsePrefix(text)
		return err == nil && network.Contains(from)
	}) {
		return refuse("the token is not for this address")
	}
	if err := store.New(s.pool).UseSCIMToken(ctx, store.UseSCIMTokenParams{ID: found.ID, Now: at(now), UnlessSince: at(now.Add(-time.Minute))}); err != nil {
		return token{}, err
	}
	return token{id: found.ID, label: found.Label, from: from.String()}, nil
}

// Token is a token as the admins see it: never the token itself.
type Token struct {
	ID, Label, CreatedBy string
	Addresses            []string
	CreatedAt, ExpiresAt time.Time
	LastUsedAt           *time.Time
}

// NewToken is a token to make. The browser of the admin makes it up and shows
// it to them, so that neither Iglu nor whoever approves it ever holds it.
type NewToken struct {
	Label     string
	SHA256    string // in hexadecimal
	Days      int
	Addresses []string
}

// Tokens lists the tokens that were not revoked, newest first.
func (s *Service) Tokens(ctx context.Context) ([]Token, error) {
	rows, err := store.New(s.pool).ListSCIMTokens(ctx, s.Issuer())
	if err != nil {
		return nil, err
	}
	out := make([]Token, 0, len(rows))
	for _, r := range rows {
		t := Token{ID: r.ID.String(), Label: r.Label, CreatedBy: r.CreatedBy, Addresses: r.Addresses, CreatedAt: r.CreatedAt.Time, ExpiresAt: r.ExpiresAt.Time}
		if r.LastUsedAt.Valid {
			t.LastUsedAt = &r.LastUsedAt.Time
		}
		out = append(out, t)
	}
	return out, nil
}

// AddToken stores a token for the provider that is set now.
func (s *Service) AddToken(ctx context.Context, by string, n NewToken) (Token, error) {
	hash, err := hex.DecodeString(n.SHA256)
	if err != nil || len(hash) != sha256.Size {
		return Token{}, &Problem{"invalid", "The token was not made correctly. Try again."}
	}
	n.Label = strings.TrimSpace(n.Label)
	if size := utf8.RuneCountInString(n.Label); size == 0 || size > 100 || strings.ContainsFunc(n.Label, unicode.IsControl) {
		return Token{}, &Problem{"invalid", "Give the token a name of at most 100 characters."}
	}
	if n.Days < 1 || n.Days > TokenDaysMax {
		return Token{}, &Problem{"invalid", "A token lasts 1 to 365 days."}
	}
	addresses, err := networks(n.Addresses)
	if err != nil {
		return Token{}, err
	}
	issuer := s.Issuer()
	if issuer == "" {
		return Token{}, &Problem{"conflict", "Set the issuer of the OpenID Connect provider first: a token belongs to the directory of that provider."}
	}
	now := s.Now()
	t := Token{Label: n.Label, Addresses: addresses, CreatedAt: now, ExpiresAt: now.AddDate(0, 0, n.Days)}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		if err := q.LockSCIM(ctx, lockKey); err != nil {
			return err
		}
		good, err := q.SCIMTokensInForce(ctx, store.SCIMTokensInForceParams{Now: at(now), Issuer: issuer})
		if err != nil {
			return err
		}
		if len(good) >= TokensMax {
			return &Problem{"conflict", "Two tokens are good already. Revoke the one that is not used any more."}
		}
		add := store.AddSCIMTokenParams{Hash: hash, Issuer: issuer, Label: t.Label, Addresses: addresses, CreatedAt: at(t.CreatedAt), ExpiresAt: at(t.ExpiresAt)}
		_ = add.CreatedBy.Scan(by) // left NULL when it is no person
		id, err := q.AddSCIMToken(ctx, add)
		t.ID = id.String()
		return err
	})
	return t, err
}

// networks reads the addresses a token is good from, each one address or a
// network.
func networks(texts []string) ([]string, error) {
	const most = 50
	out := []string{}
	for _, text := range texts {
		text = strings.TrimSpace(text)
		network, err := netip.ParsePrefix(text)
		if one, alone := netip.ParseAddr(text); alone == nil && one.Zone() == "" {
			network, err = netip.PrefixFrom(one.Unmap(), one.Unmap().BitLen()), nil
		}
		if err != nil {
			return nil, &Problem{"invalid", "An address looks like 203.0.113.7 or 203.0.113.0/24."}
		}
		if text = network.Masked().String(); !slices.Contains(out, text) {
			out = append(out, text)
		}
	}
	if len(out) > most {
		return nil, &Problem{"invalid", "A token takes at most 50 addresses."}
	}
	return out, nil
}

// RevokeToken ends a token at once.
func (s *Service) RevokeToken(ctx context.Context, id string) (label string, err error) {
	var key pgtype.UUID
	_ = key.Scan(id) // an ID that is none matches no token
	label, err = store.New(s.pool).RevokeSCIMToken(ctx, store.RevokeSCIMTokenParams{ID: key, Now: at(s.Now())})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", &Problem{"not_found", "There is no such token."}
	}
	return label, err
}
