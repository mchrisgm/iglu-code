package secrets

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/keyring"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// PersonalSecret is one of a person's own secrets, without its value
// (spec §12.10).
type PersonalSecret struct {
	ID, Name, Description string
	// Delivery is "env" or "file" (/run/iglu/personal/<name>).
	Delivery string
	// Igloos is nil for all the person's igloos.
	Igloos           []string
	Expires          *time.Time
	Created, Rotated time.Time
}

// PersonalDraft is a personal secret as its owner wants it. Value is
// required to create one; when changing one, a non-empty Value rotates it.
type PersonalDraft struct {
	Name, Value, Description, Delivery string
	Igloos                             []string
	Expires                            *time.Time
}

// MaxPersonalValue is the longest value a personal secret may hold.
const MaxPersonalValue = 32 << 10

var errNoPersonal = &Problem{Code: "not_found", Message: "You have no secret with that id."}

// Personal keeps people's own secrets, sealed with the keyring.
type Personal struct {
	db   *store.DB
	keys *keyring.Keyring
	now  func() time.Time
}

// NewPersonal returns a Personal on pool.
func NewPersonal(pool *pgxpool.Pool, keys *keyring.Keyring) *Personal {
	return &Personal{db: store.Route(pool), keys: keys, now: time.Now}
}

// sealContext binds a sealed value to its row, so it cannot be moved to
// another secret.
func sealContext(id string) []byte { return []byte("personal_secrets.value_enc:" + id) }

// List returns user's secrets by name.
func (p *Personal) List(ctx context.Context, user string) ([]PersonalSecret, error) {
	rows, err := store.New(p.db).PersonalSecrets(ctx, toUUID(user))
	if err != nil {
		return nil, fmt.Errorf("secrets: personal: %w", err)
	}
	out := make([]PersonalSecret, 0, len(rows))
	for _, r := range rows {
		out = append(out, personalOut(r))
	}
	return out, nil
}

// Create stores a new secret for user, who may keep at most max.
func (p *Personal) Create(ctx context.Context, user string, max int, d PersonalDraft) (PersonalSecret, error) {
	if err := checkDraft(&d, true); err != nil {
		return PersonalSecret{}, err
	}
	q := store.New(p.db)
	n, err := q.CountPersonalSecrets(ctx, toUUID(user))
	if err != nil {
		return PersonalSecret{}, fmt.Errorf("secrets: personal: %w", err)
	}
	if n >= int64(max) {
		return PersonalSecret{}, &Problem{Code: "too_many", Message: fmt.Sprintf("You may keep %d personal secrets. Delete one first.", max)}
	}
	id := uuid.NewString()
	sealed, err := p.keys.Seal([]byte(d.Value), sealContext(id))
	if err != nil {
		return PersonalSecret{}, err
	}
	igloos, err := uuids(d.Igloos)
	if err != nil {
		return PersonalSecret{}, err
	}
	row, err := q.InsertPersonalSecret(ctx, store.InsertPersonalSecretParams{ID: toUUID(id), UserID: toUUID(user), Name: d.Name, ValueEnc: sealed,
		Description: d.Description, Delivery: d.Delivery, IglooIds: igloos, ExpiresAt: timestamp(d.Expires)})
	if errors.Is(err, pgx.ErrNoRows) {
		return PersonalSecret{}, &Problem{Code: "name_taken", Message: fmt.Sprintf("You already have a secret named %s.", d.Name), Field: "name"}
	}
	if err != nil {
		return PersonalSecret{}, fmt.Errorf("secrets: personal: %w", err)
	}
	return personalOut(row), nil
}

// Change sets everything but the name, which is ignored; a non-empty
// Value rotates the secret. rotated says whether it did.
func (p *Personal) Change(ctx context.Context, user, id string, d PersonalDraft) (s PersonalSecret, rotated bool, err error) {
	if err := checkDraft(&d, false); err != nil {
		return s, false, err
	}
	igloos, err := uuids(d.Igloos)
	if err != nil {
		return s, false, err
	}
	key, ok := parseUUID(id)
	if !ok {
		return s, false, errNoPersonal
	}
	err = pgx.BeginFunc(ctx, p.db, func(tx pgx.Tx) error {
		q := store.New(tx)
		row, err := q.UpdatePersonalSecret(ctx, store.UpdatePersonalSecretParams{ID: key, UserID: toUUID(user), Description: d.Description,
			Delivery: d.Delivery, IglooIds: igloos, ExpiresAt: timestamp(d.Expires)})
		if errors.Is(err, pgx.ErrNoRows) {
			return errNoPersonal
		}
		if err != nil {
			return err
		}
		s = personalOut(row)
		if d.Value == "" {
			return nil
		}
		sealed, err := p.keys.Seal([]byte(d.Value), sealContext(id))
		if err != nil {
			return err
		}
		if _, err := q.RotatePersonalSecret(ctx, store.RotatePersonalSecretParams{ID: key, UserID: toUUID(user), ValueEnc: sealed}); err != nil {
			return err
		}
		rotated, s.Rotated = true, p.now()
		return nil
	})
	return s, rotated, err
}

// Delete removes one of user's secrets and returns its name.
func (p *Personal) Delete(ctx context.Context, user, id string) (string, error) {
	key, ok := parseUUID(id)
	if !ok {
		return "", errNoPersonal
	}
	name, err := store.New(p.db).DeletePersonalSecret(ctx, store.DeletePersonalSecretParams{ID: key, UserID: toUUID(user)})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", errNoPersonal
	}
	return name, err
}

// For returns the secrets of user that igloo should hold now: in scope and
// not expired.
func (p *Personal) For(ctx context.Context, user, igloo pgtype.UUID) ([]PersonalSecret, error) {
	rows, err := store.New(p.db).PersonalSecrets(ctx, user)
	if err != nil {
		return nil, fmt.Errorf("secrets: personal: %w", err)
	}
	var out []PersonalSecret
	now := p.now()
	for _, r := range rows {
		if (r.IglooIds == nil || slices.Contains(r.IglooIds, igloo)) && (!r.ExpiresAt.Valid || r.ExpiresAt.Time.After(now)) {
			out = append(out, personalOut(r))
		}
	}
	return out, nil
}

// Value opens one secret's value for delivery.
func (p *Personal) Value(ctx context.Context, user pgtype.UUID, id string) (string, error) {
	rows, err := store.New(p.db).PersonalSecrets(ctx, user)
	if err != nil {
		return "", err
	}
	for _, r := range rows {
		if r.ID.String() == id {
			plain, err := p.keys.Open(r.ValueEnc, sealContext(id))
			return string(plain), err
		}
	}
	return "", errNoPersonal
}

func checkDraft(d *PersonalDraft, creating bool) error {
	d.Name, d.Description = strings.TrimSpace(d.Name), strings.TrimSpace(d.Description)
	if d.Delivery == "" {
		d.Delivery = "env"
	}
	switch {
	case creating && !agentapi.SecretName.MatchString(d.Name):
		return invalid("name", "The name is 2 to 64 capital letters, digits and underscores, starting with a letter, such as MY_API_KEY.")
	case creating && reservedName(d.Name):
		return invalid("name", fmt.Sprintf("%s is set by the igloo itself. Choose another name.", d.Name))
	case creating && d.Value == "":
		return invalid("value", "Enter the secret's value.")
	case len(d.Value) > MaxPersonalValue || !utf8.ValidString(d.Value) || strings.ContainsRune(d.Value, 0):
		return invalid("value", "The value is text of up to 32 KB.")
	case len(d.Description) > 500:
		return invalid("description", "Keep the description to 500 characters.")
	case d.Delivery != "env" && d.Delivery != "file":
		return invalid("delivery", "Deliver it as an environment variable (env) or a file (file).")
	case d.Igloos != nil && len(d.Igloos) == 0:
		return invalid("igloos", "Choose at least one igloo, or all your igloos.")
	case len(d.Igloos) > 100:
		return invalid("igloos", "Choose at most 100 igloos.")
	}
	return nil
}

func personalOut(r store.PersonalSecret) PersonalSecret {
	out := PersonalSecret{ID: r.ID.String(), Name: r.Name, Description: r.Description, Delivery: r.Delivery,
		Created: r.CreatedAt.Time, Rotated: r.RotatedAt.Time}
	if r.IglooIds != nil {
		out.Igloos = make([]string, 0, len(r.IglooIds))
		for _, id := range r.IglooIds {
			out.Igloos = append(out.Igloos, id.String())
		}
	}
	if r.ExpiresAt.Valid {
		t := r.ExpiresAt.Time
		out.Expires = &t
	}
	return out
}

func uuids(ids []string) ([]pgtype.UUID, error) {
	if ids == nil {
		return nil, nil
	}
	out := make([]pgtype.UUID, 0, len(ids))
	for _, s := range ids {
		u, ok := parseUUID(s)
		if !ok {
			return nil, invalid("igloos", "An igloo id is not valid.")
		}
		out = append(out, u)
	}
	return out, nil
}

func parseUUID(s string) (pgtype.UUID, bool) {
	var u pgtype.UUID
	return u, u.Scan(s) == nil
}

func toUUID(s string) pgtype.UUID {
	u, _ := parseUUID(s)
	return u
}

func timestamp(t *time.Time) pgtype.Timestamptz {
	if t == nil {
		return pgtype.Timestamptz{}
	}
	return pgtype.Timestamptz{Time: *t, Valid: true}
}
