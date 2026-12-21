package learning

import (
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/mchrisgm/iglu-code/tutorials"
)

// Catalogue is a set of tutorials by id, the latest version of each.
type Catalogue map[string]Tutorial

var (
	builtinOnce sync.Once
	builtin     Catalogue
	builtinErr  error
)

// Builtins is the library embedded in the server (spec §29.3), parsed and
// checked once.
func Builtins() (Catalogue, error) {
	builtinOnce.Do(func() { builtin, builtinErr = load(tutorials.Files) })
	return builtin, builtinErr
}

func load(files fs.FS) (Catalogue, error) {
	names, err := fs.Glob(files, "*.yaml")
	if err != nil {
		return nil, err
	}
	c := Catalogue{}
	var errs []error
	for _, name := range names {
		src, err := fs.ReadFile(files, name)
		if err != nil {
			return nil, err
		}
		t, err := Parse(src)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", name, err))
			continue
		}
		if t.ID+".yaml" != name {
			errs = append(errs, fmt.Errorf("%s: id %q must match the file name", name, t.ID))
		}
		c[t.ID] = t
	}
	errs = append(errs, c.Check())
	return c, errors.Join(errs...)
}

// Check validates the catalogue as a whole: every prerequisite exists and
// none leads back to the tutorial itself.
func (c Catalogue) Check() error {
	var errs []error
	for _, id := range c.IDs() {
		for _, p := range c[id].Prerequisites {
			if _, ok := c[p]; !ok {
				errs = append(errs, fmt.Errorf("%s: prerequisite %q is not a tutorial", id, p))
			}
		}
		if c.leadsTo(id, id, map[string]bool{}) {
			errs = append(errs, fmt.Errorf("%s: its prerequisites lead back to it", id))
		}
	}
	return errors.Join(errs...)
}

func (c Catalogue) leadsTo(from, to string, seen map[string]bool) bool {
	for _, p := range c[from].Prerequisites {
		if p == to {
			return true
		}
		if !seen[p] {
			seen[p] = true
			if c.leadsTo(p, to, seen) {
				return true
			}
		}
	}
	return false
}

// IDs lists the tutorials in a stable order.
func (c Catalogue) IDs() []string {
	ids := make([]string, 0, len(c))
	for id := range c {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// Ordered lists the ids as a learning path: the welcome tour, tutorials for everyone,
// then each tutorial after its prerequisites, then by id.
func (c Catalogue) Ordered() []string {
	depth := map[string]int{}
	var deep func(id string) int
	deep = func(id string) int {
		if d, ok := depth[id]; ok {
			return d
		}
		depth[id] = 0 // Check refuses cycles; this only stops a loop
		d := 0
		for _, p := range c[id].Prerequisites {
			d = max(d, deep(p)+1)
		}
		depth[id] = d
		return d
	}
	ids := c.IDs()
	rank := func(id string) int {
		if id == "welcome" {
			return -1 // the tour starts every path
		}
		if slices.Contains(c[id].Audience, "everyone") {
			return deep(id)
		}
		return 1000 + deep(id)
	}
	sort.SliceStable(ids, func(i, j int) bool { return rank(ids[i]) < rank(ids[j]) })
	return ids
}

// Offered is whether a person is offered the tutorial: its requires holds
// for their facts (spec §29.3).
func (t Tutorial) Offered(f Facts) bool { return Holds(t.Requires, f) }

// For is the tutorial as one person takes it: steps whose when does not
// hold are left out (spec §29.3 "Steps that don't apply are skipped"). Each
// step keeps its index in the full tutorial, which progress refers to.
func (t Tutorial) For(f Facts) []IndexedStep {
	var out []IndexedStep
	for i, s := range t.Steps {
		if Holds(s.When, f) {
			out = append(out, IndexedStep{Index: i, Step: s})
		}
	}
	return out
}

// IndexedStep is a step and its index in the full tutorial.
type IndexedStep struct {
	Index int
	Step
}

// Score marks quiz answers (step index to option index) against the steps a
// person was given; it returns the percent right and whether that passes.
// A tutorial with no quiz for them scores 100.
func (t Tutorial) Score(steps []IndexedStep, answers map[int]int) (int, bool) {
	total, right := 0, 0
	for _, s := range steps {
		if s.Quiz == nil {
			continue
		}
		total++
		if a, ok := answers[s.Index]; ok && a == s.Quiz.Answer {
			right++
		}
	}
	if total == 0 {
		return 100, true
	}
	pct := right * 100 / total
	return pct, pct >= t.Mark()
}

// ForAudience reports whether the tutorial is written for any of the given
// audiences; everyone matches all.
func (t Tutorial) ForAudience(audiences []string) bool {
	return slices.Contains(t.Audience, "everyone") || slices.ContainsFunc(t.Audience, func(a string) bool { return slices.Contains(audiences, a) })
}

// String names the tutorial for messages.
func (t Tutorial) String() string { return strings.TrimSpace(t.Title) + " (" + t.ID + ")" }
