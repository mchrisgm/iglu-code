package learning

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// Custom is a tutorial written in Iglu (spec §29.3 authoring).
type Custom struct {
	Tutorial  Tutorial
	Revision  int
	CreatedAt time.Time
	UpdatedAt time.Time
}

// Problem is a refusal the API can show: Code is its error code.
type Problem struct{ Code, Message string }

func (p *Problem) Error() string { return "learning: " + p.Code + ": " + p.Message }

// ErrNotFound means there is no custom tutorial with that id.
var ErrNotFound = &Problem{Code: "not_found", Message: "There is no tutorial with that id."}

// Catalogue is the library people take tutorials from: the built-ins and
// the custom ones. A custom tutorial that no longer parses is left out
// rather than taking the library down.
func (p *Progress) Catalogue(ctx context.Context) (Catalogue, error) {
	cat, err := Builtins()
	if err != nil || p == nil {
		return maps.Clone(cat), err // no store: the built-ins alone
	}
	rows, err := store.New(p.pool).CustomTutorials(ctx)
	if err != nil {
		return nil, fmt.Errorf("learning: catalogue: %w", err)
	}
	out := maps.Clone(cat) // callers may add to it; the built-ins are shared
	for _, r := range rows {
		if t, err := Parse(r.Document); err == nil {
			out[t.ID] = t
		}
	}
	return out, nil
}

// Customs lists the custom tutorials, by id.
func (p *Progress) Customs(ctx context.Context) ([]Custom, error) {
	rows, err := store.New(p.pool).CustomTutorials(ctx)
	if err != nil {
		return nil, fmt.Errorf("learning: customs: %w", err)
	}
	out := make([]Custom, 0, len(rows))
	for _, r := range rows {
		c, err := custom(r)
		if err != nil {
			continue // stored before a rule tightened: it can still be read one by one
		}
		out = append(out, c)
	}
	return out, nil
}

// CustomOf is one custom tutorial.
func (p *Progress) CustomOf(ctx context.Context, id string) (Custom, error) {
	r, err := store.New(p.pool).CustomTutorial(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Custom{}, ErrNotFound
	}
	if err != nil {
		return Custom{}, fmt.Errorf("learning: custom: %w", err)
	}
	return custom(r)
}

func custom(r store.CustomTutorial) (Custom, error) {
	t, err := Parse(r.Document)
	if err != nil {
		return Custom{}, err
	}
	return Custom{Tutorial: t, Revision: int(r.Revision), CreatedAt: r.CreatedAt.Time, UpdatedAt: r.UpdatedAt.Time}, nil
}

// check parses a document and checks it against the library it joins.
func (p *Progress) check(ctx context.Context, doc []byte) (Tutorial, []byte, error) {
	t, err := Parse(doc)
	if err != nil {
		return Tutorial{}, nil, &Problem{Code: "invalid", Message: strings.TrimPrefix(err.Error(), "tutorial: ")}
	}
	cat, err := p.Catalogue(ctx)
	if err != nil {
		return Tutorial{}, nil, err
	}
	cat[t.ID] = t
	if err := cat.Check(); err != nil {
		return Tutorial{}, nil, &Problem{Code: "invalid", Message: err.Error()}
	}
	if images := t.Images(); len(images) > 0 {
		missing, err := store.New(p.pool).TutorialImagesMissing(ctx, images)
		if err != nil {
			return Tutorial{}, nil, fmt.Errorf("learning: images: %w", err)
		}
		if len(missing) > 0 {
			return Tutorial{}, nil, &Problem{Code: "invalid", Message: "Upload image " + missing[0] + " before publishing a step that shows it."}
		}
	}
	clean, err := t.Document()
	return t, clean, err
}

// Create adds a custom tutorial. Its id may not be a built-in's or another's.
func (p *Progress) Create(ctx context.Context, doc []byte) (Custom, error) {
	t, clean, err := p.check(ctx, doc)
	if err != nil {
		return Custom{}, err
	}
	if b, _ := Builtins(); b[t.ID].ID != "" {
		return Custom{}, &Problem{Code: "id_taken", Message: "A built-in tutorial has that id. Duplicate it under a new id to change it."}
	}
	r, err := store.New(p.pool).InsertCustomTutorial(ctx, store.InsertCustomTutorialParams{ID: t.ID, Document: clean})
	if errors.Is(err, pgx.ErrNoRows) {
		return Custom{}, &Problem{Code: "id_taken", Message: "Another tutorial has that id."}
	}
	if err != nil {
		return Custom{}, fmt.Errorf("learning: create: %w", err)
	}
	return custom(r)
}

// Change replaces a custom tutorial read at revision. The id stays.
func (p *Progress) Change(ctx context.Context, id string, revision int, doc []byte) (Custom, error) {
	if b, _ := Builtins(); b[id].ID != "" {
		return Custom{}, &Problem{Code: "builtin", Message: "Built-in tutorials cannot be edited, so upgrades can update them. Duplicate it under a new id."}
	}
	t, clean, err := p.check(ctx, doc)
	if err != nil {
		return Custom{}, err
	}
	if t.ID != id {
		return Custom{}, &Problem{Code: "invalid", Message: "A tutorial's id cannot change. Duplicate it under the new id."}
	}
	q := store.New(p.pool)
	r, err := q.UpdateCustomTutorial(ctx, store.UpdateCustomTutorialParams{ID: id, Revision: int32(min(revision, 1<<30)), Document: clean}) //nolint:gosec // G115: clamped below 2^31
	if errors.Is(err, pgx.ErrNoRows) {
		if _, err := p.CustomOf(ctx, id); err != nil {
			return Custom{}, err
		}
		return Custom{}, &Problem{Code: "stale", Message: "Someone saved this tutorial since you opened it. Open it again to see their change."}
	}
	if err != nil {
		return Custom{}, fmt.Errorf("learning: change: %w", err)
	}
	return custom(r)
}

// Delete removes a custom tutorial no policy or tutorial relies on.
// Progress in it stays, so putting it back finds people where they were.
func (p *Progress) Delete(ctx context.Context, id string) error {
	if b, _ := Builtins(); b[id].ID != "" {
		return &Problem{Code: "builtin", Message: "Built-in tutorials cannot be deleted."}
	}
	q := store.New(p.pool)
	if _, err := p.CustomOf(ctx, id); errors.Is(err, ErrNotFound) {
		return err // one that no longer parses can still go
	}
	names, err := q.PoliciesNamingTutorial(ctx, id)
	if err != nil {
		return fmt.Errorf("learning: delete: %w", err)
	}
	if len(names) > 0 {
		return &Problem{Code: "in_use", Message: "Policies require it: " + strings.Join(names, ", ") + ". Take it out of them first."}
	}
	cat, err := p.Catalogue(ctx)
	if err != nil {
		return err
	}
	for _, other := range cat.IDs() {
		for _, pre := range cat[other].Prerequisites {
			if pre == id && other != id {
				return &Problem{Code: "in_use", Message: "Tutorial " + other + " lists it as a prerequisite."}
			}
		}
	}
	if _, err := q.DeleteCustomTutorial(ctx, id); err != nil {
		return fmt.Errorf("learning: delete: %w", err)
	}
	return nil
}
