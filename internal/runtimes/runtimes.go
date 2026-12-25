// Package runtimes keeps the runtime catalogue (spec §12.22): the language
// and tool versions igloos may install from Iglu's runtime store.
package runtimes

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// Languages are the languages of spec §12.22, in the order pages show them.
var Languages = []string{"python", "node", "java", "go", "r", "dotnet", "rust"}

// Tools use the same catalogue as languages (spec §12.22).
var Tools = []string{"ruff", "prettier", "pre-commit", "uv", "quarto", "psql", "sqlcmd", "mariadb"}

// Kind says whether lang is one of the Languages or a tool.
func Kind(lang string) string {
	if slices.Contains(Languages, lang) {
		return "language"
	}
	return "tool"
}

// Runtime is one version in the catalogue.
type Runtime = store.RuntimesRow

// Refusal is a request the catalogue turns down, with a code and words.
type Refusal struct{ Code, Message string }

func (r *Refusal) Error() string { return r.Message }

// Service reads and changes the catalogue.
type Service struct {
	pool *store.DB
	// Client downloads imports; nil means http.DefaultClient's settings.
	Client *http.Client
	// Signers are the upstreams whose signature an import must check, by
	// language; New sets UpstreamSigners.
	Signers map[string]Signer
	// Scanner scans an imported artifact in the store for vulnerabilities
	// and returns the summary to keep (spec §12.22); nil refuses imports.
	Scanner func(ctx context.Context, artifact string) (json.RawMessage, error)
}

// New returns a Service on pool.
func New(pool *pgxpool.Pool) *Service {
	return &Service{pool: store.Route(pool), Signers: UpstreamSigners()}
}

// AddMetadata records a version without its artifact, unpublished (spec
// §13.4); false when the catalogue already has it.
func (s *Service) AddMetadata(ctx context.Context, lang, version, sha256, notes string, eol *time.Time) (bool, error) {
	p := store.AddRuntimeMetadataParams{Lang: lang, Version: version, Sha256: sha256, Notes: notes}
	if eol != nil {
		p.EolDate = pgtype.Date{Time: *eol, Valid: true}
	}
	n, err := store.New(s.pool).AddRuntimeMetadata(ctx, p)
	if err != nil {
		return false, fmt.Errorf("runtimes: add metadata: %w", err)
	}
	return n > 0, nil
}

// List returns every version, by language in Kind order, newest version
// first within each.
func (s *Service) List(ctx context.Context) ([]Runtime, error) {
	all, err := store.New(s.pool).Runtimes(ctx)
	if err != nil {
		return nil, fmt.Errorf("runtimes: list: %w", err)
	}
	order := append(append([]string{}, Languages...), Tools...)
	slices.SortStableFunc(all, func(a, b Runtime) int {
		if a.Lang != b.Lang {
			return rank(order, a.Lang) - rank(order, b.Lang)
		}
		return Compare(b.Version, a.Version)
	})
	return all, nil
}

func rank(order []string, lang string) int {
	if i := slices.Index(order, lang); i >= 0 {
		return i
	}
	return len(order)
}

// Statuses are what a version may be marked.
var Statuses = []string{"current", "supported", "deprecated", "blocked"}

// Change is what SetStatus did: the status before, and whether it published
// the version, or a build that was added to it.
type Change struct {
	Was       string
	Published bool
	// Rollout says publishing started the staged rollout of a patch.
	Rollout bool
}

// SetStatus marks a version. Marking it current or supported publishes the
// builds of it that are not published yet, by by.
// Under a caller's transaction (change approval's trial) it writes to that.
func (s *Service) SetStatus(ctx context.Context, lang, version, status, by string) (Change, error) {
	if !slices.Contains(Statuses, status) {
		return Change{}, &Refusal{"invalid", "A runtime version is current, supported, deprecated or blocked."}
	}
	var who pgtype.UUID
	if by != "" {
		if err := who.Scan(by); err != nil {
			return Change{}, err
		}
	}
	row, err := store.New(s.pool).SetRuntimeStatus(ctx, store.SetRuntimeStatusParams{Lang: lang, Version: version, Status: status, By: who})
	if errors.Is(err, pgx.ErrNoRows) {
		return Change{}, &Refusal{"not_found", "There is no version " + version + " of " + lang + " in the catalogue."}
	}
	if err != nil {
		return Change{}, fmt.Errorf("runtimes: set status: %w", err)
	}
	change := Change{Was: row.Was, Published: row.Unpublished && (status == "current" || status == "supported")}
	if change.Published {
		change.Rollout, err = s.startRollout(ctx, lang, version)
	}
	return change, err
}

// startRollout starts the staged rollout of a newly published version when
// it is a newer patch of a release line that has a published older patch,
// which igloos may be using (spec §12.22). Older rollouts on the line end.
func (s *Service) startRollout(ctx context.Context, lang, version string) (bool, error) {
	all, err := s.List(ctx)
	if err != nil {
		return false, err
	}
	var older []string
	var any bool
	for _, r := range all {
		if r.Lang == lang && Line(r.Version) == Line(version) && Compare(r.Version, version) < 0 {
			older = append(older, r.Version)
			any = any || r.PublishedAt.Valid || r.WindowsPublishedAt.Valid
		}
	}
	if !any {
		return false, nil
	}
	err = store.New(s.pool).StartRuntimeRollout(ctx, store.StartRuntimeRolloutParams{Lang: lang, Version: version, Older: older})
	if err != nil {
		return false, fmt.Errorf("runtimes: start rollout: %w", err)
	}
	return true, nil
}

// Compare orders versions by their dot-separated parts, numbers as numbers
// ("3.12.8" < "3.12.10"), anything else as text; it returns -1, 0 or 1.
func Compare(a, b string) int {
	pa, pb := strings.FieldsFunc(a, dot), strings.FieldsFunc(b, dot)
	for i := range max(len(pa), len(pb)) {
		if i >= len(pa) {
			return -1
		}
		if i >= len(pb) {
			return 1
		}
		na, ea := strconv.Atoi(pa[i])
		nb, eb := strconv.Atoi(pb[i])
		var c int
		if ea == nil && eb == nil {
			c = cmp.Compare(na, nb)
		} else {
			c = strings.Compare(pa[i], pb[i])
		}
		if c != 0 {
			return c
		}
	}
	return 0
}

func dot(r rune) bool { return r == '.' || r == '-' || r == '+' || r == '_' }
