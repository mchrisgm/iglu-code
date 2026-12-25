// Package home is Iglu for one person on a home server (extension spec §44 to
// §46): what the first start saved, the owner's passcode, who is near enough
// to enter it, and the switches for the features.
package home

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"

	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/keyring"
	"github.com/mchrisgm/iglu-code/internal/policies"
	"github.com/mchrisgm/iglu-code/internal/store"
)

var (
	// ErrSetUp means that this Iglu was set up already.
	ErrSetUp = errors.New("home: Iglu is set up already")
	// ErrNotHome means that this Iglu is a company's, or not set up.
	ErrNotHome = errors.New("home: this Iglu is not in home mode")
	// ErrWrongPasscode is Enter's answer to a passcode that is not the owner's.
	ErrWrongPasscode = errors.New("home: wrong passcode")
	// ErrTooManyPasscodes is Enter's answer once an hour had too many of them.
	ErrTooManyPasscodes = errors.New("home: too many wrong passcodes in the last hour")
)

// wrongPerHour is how many wrong passcodes an hour takes, from all addresses
// together. Six digits then take about two years to guess (§44.2).
const wrongPerHour = 30

// valuesContext binds the sealed values to their column.
var valuesContext = []byte("installation.values_enc")

// Service reads and changes the installation that the first start saved.
type Service struct {
	pool *pgxpool.Pool
	db   *store.DB
	keys *keyring.Keyring
	now  func() time.Time
	cost int // bcrypt's

	policies  *policies.Service
	https     atomic.Pointer[HTTPS]
	backingUp sync.Mutex

	// Getenv reads the environment of the server, without what the first start
	// saved. It is os.Getenv outside tests.
	Getenv func(string) string
}

// New returns a Service on pool. keys seals the saved values.
func New(pool *pgxpool.Pool, keys *keyring.Keyring) *Service {
	return &Service{pool: pool, db: store.Route(pool), keys: keys, now: time.Now, cost: 12, policies: policies.New(pool), Getenv: os.Getenv}
}

// Installation is what the first start saved.
type Installation struct {
	// Home is true for one person at home, false for a company.
	Home bool
	// Values are what a company would put in the environment, by name.
	Values map[string]string
	// PasscodeAnywhere is true when passcodes are taken from the internet too.
	PasscodeAnywhere bool
	// FeaturesOff are the features that the owner switched off.
	FeaturesOff []string
	SetUpAt     time.Time
}

// InUse says that somebody has used the database already. Iglu is then never
// set up from the browser.
func (s *Service) InUse(ctx context.Context) (bool, error) {
	used, err := store.New(s.db).DatabaseInUse(ctx)
	if err != nil {
		return false, fmt.Errorf("home: %w", err)
	}
	return used.Bool, nil
}

// Installation returns what the first start saved, or nil when the
// environment configures this Iglu.
func (s *Service) Installation(ctx context.Context) (*Installation, error) {
	row, err := store.New(s.db).Installation(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("home: %w", err)
	}
	raw, err := s.keys.Open(row.ValuesEnc, valuesContext)
	if err != nil {
		return nil, fmt.Errorf("home: the configuration that the first start saved: %w", err)
	}
	out := &Installation{Home: row.Kind == "home", PasscodeAnywhere: row.PasscodeAnywhere, FeaturesOff: row.FeaturesOff, SetUpAt: row.SetUpAt.Time}
	if err := json.Unmarshal(raw, &out.Values); err != nil {
		return nil, fmt.Errorf("home: the configuration that the first start saved: %w", err)
	}
	return out, nil
}

// Setup is what the first start saves.
type Setup struct {
	Home   bool
	Values map[string]string
	// The rest is for a home.
	OwnerID     string
	Passcode    string
	FeaturesOff []string
}

// Save stores what the first start collected, once.
func (s *Service) Save(ctx context.Context, setup Setup) error {
	values, err := s.seal(setup.Values)
	if err != nil {
		return err
	}
	row := store.SaveInstallationParams{Kind: "company", ValuesEnc: values, FeaturesOff: []string{}}
	if setup.Home {
		row.Kind = "home"
		if row.PasscodeHash, err = s.hash(setup.Passcode); err != nil {
			return err
		}
		if err := row.OwnerID.Scan(setup.OwnerID); err != nil {
			return fmt.Errorf("home: owner: %w", err)
		}
		row.FeaturesOff = append(row.FeaturesOff, setup.FeaturesOff...)
	}
	n, err := store.New(s.db).SaveInstallation(ctx, row)
	if err != nil {
		return fmt.Errorf("home: %w", err)
	}
	if n == 0 {
		return ErrSetUp
	}
	return nil
}

func (s *Service) seal(values map[string]string) ([]byte, error) {
	raw, err := json.Marshal(values)
	if err != nil {
		return nil, fmt.Errorf("home: %w", err)
	}
	out, err := s.keys.Seal(raw, valuesContext)
	if err != nil {
		return nil, fmt.Errorf("home: %w", err)
	}
	return out, nil
}

func (s *Service) hash(passcode string) (pgtype.Text, error) {
	if err := CheckPasscode(passcode); err != nil {
		return pgtype.Text{}, err
	}
	sum, err := bcrypt.GenerateFromPassword([]byte(passcode), s.cost)
	if err != nil {
		return pgtype.Text{}, fmt.Errorf("home: %w", err)
	}
	return pgtype.Text{String: string(sum), Valid: true}, nil
}

// Owner is the one person of this Iglu.
type Owner struct{ ID, Name string }

// OwnerProfile is the owner's account, as at a sign-in.
func OwnerProfile(name string) identity.Profile {
	return identity.Profile{Provider: identity.Home, Subject: "owner", Login: name, DisplayName: name}
}

// Owner returns the owner of this Iglu.
func (s *Service) Owner(ctx context.Context) (Owner, error) {
	row, err := store.New(s.db).HomeOwner(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return Owner{}, ErrNotHome
	}
	if err != nil {
		return Owner{}, fmt.Errorf("home: %w", err)
	}
	return Owner{ID: row.ID.String(), Name: row.DisplayName}, nil
}

// ownerRoles hold every permission between them, which no single role does
// (spec §4.1).
var ownerRoles = []string{"admin", "command_auditor", "compliance", "privacy_officer"}

// GiveRights gives the owner every permission (§44.1), once.
func (s *Service) GiveRights(ctx context.Context, ownerID string) error {
	n, err := store.New(s.db).AssignBuiltinRolesToOwner(ctx, store.AssignBuiltinRolesToOwnerParams{OwnerID: ownerID, Roles: ownerRoles})
	if err != nil {
		return fmt.Errorf("home: the owner's rights: %w", err)
	}
	if int(n) != len(ownerRoles) {
		return fmt.Errorf("home: the owner got %d of %d roles", n, len(ownerRoles))
	}
	return nil
}

// Enter checks a passcode and returns the owner. A wrong one, and any after 30
// wrong ones in an hour, gets nobody in.
func (s *Service) Enter(ctx context.Context, passcode string) (Owner, error) {
	q := store.New(s.db)
	now := s.now()
	try, err := q.CountPasscodeTry(ctx, store.CountPasscodeTryParams{Now: pgtype.Timestamptz{Time: now, Valid: true},
		HourAgo: pgtype.Timestamptz{Time: now.Add(-time.Hour), Valid: true}})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return Owner{}, ErrNotHome
	case err != nil:
		return Owner{}, fmt.Errorf("home: %w", err)
	case try.WrongPasscodes > wrongPerHour:
		return Owner{}, ErrTooManyPasscodes
	case bcrypt.CompareHashAndPassword([]byte(try.PasscodeHash.String), []byte(passcode)) != nil:
		return Owner{}, ErrWrongPasscode
	}
	if err := q.UncountPasscodeTry(ctx); err != nil {
		return Owner{}, fmt.Errorf("home: %w", err)
	}
	return s.Owner(ctx)
}

// SetPasscode replaces the passcode and forgets the wrong ones.
func (s *Service) SetPasscode(ctx context.Context, passcode string) error {
	sum, err := s.hash(passcode)
	if err != nil {
		return err
	}
	n, err := store.New(s.db).SetPasscode(ctx, sum)
	if err != nil {
		return fmt.Errorf("home: %w", err)
	}
	if n == 0 {
		return ErrNotHome
	}
	return nil
}

// AllowAnywhere says whether passcodes are taken from the internet too.
func (s *Service) AllowAnywhere(ctx context.Context, anywhere bool) error {
	if err := store.New(s.db).SetPasscodeAnywhere(ctx, anywhere); err != nil {
		return fmt.Errorf("home: %w", err)
	}
	return nil
}
