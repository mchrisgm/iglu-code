package roles

import (
	"fmt"
	"slices"
	"strings"
)

// MaxDepth is the longest chain of roles inheritance may form (spec §4.1).
const MaxDepth = 6

// Role is a named set of permissions that can inherit from other roles.
type Role struct {
	Name        string
	Description string
	// Permissions are the role's own; the ones it inherits are not repeated.
	Permissions []Permission
	// Parents are the keys, in the Set, of the roles it inherits from.
	Parents []string
	// Builtin roles ship with Iglu: their own permissions cannot be changed,
	// but custom roles may inherit from them.
	Builtin bool
	// Version goes up with every change to a stored role. Zero for a role
	// that was not read from the database.
	Version int
}

// Set is every role, by a key of the caller's choosing: the name for the
// built-in roles, the id for stored ones.
type Set map[string]Role

// Validate refuses a set that the spec refuses: a role without a name, an
// unknown permission or parent, a cycle (named in the error) or a chain
// deeper than MaxDepth.
func (s Set) Validate() error {
	keys := make([]string, 0, len(s))
	for key := range s {
		keys = append(keys, key)
	}
	slices.Sort(keys) // so the same mistake always gives the same message
	for _, key := range keys {
		r := s[key]
		if r.Name == "" {
			return fmt.Errorf("roles: the role %q has no name", key)
		}
		for _, p := range r.Permissions {
			if _, ok := Lookup(p); !ok {
				return fmt.Errorf("roles: %q has the unknown permission %q", r.Name, p)
			}
		}
		for _, parent := range r.Parents {
			if _, ok := s[parent]; !ok {
				return fmt.Errorf("roles: %q names a parent that does not exist", r.Name)
			}
		}
	}
	depth := map[string]int{} // levels in the longest chain from a role up
	for _, key := range keys {
		if _, err := s.depth(key, nil, depth); err != nil {
			return err
		}
	}
	return nil
}

// depth walks up from key. path is the chain walked so far, which is how a
// cycle is found and named.
func (s Set) depth(key string, path []string, known map[string]int) (int, error) {
	if at := slices.Index(path, key); at >= 0 {
		var cycle []string
		for _, k := range append(path[at:], key) {
			cycle = append(cycle, s[k].Name)
		}
		return 0, fmt.Errorf("roles: inheritance forms a cycle: %s", strings.Join(cycle, " → "))
	}
	if d, ok := known[key]; ok {
		return d, nil
	}
	path = append(path, key)
	deepest := 0
	for _, parent := range s[key].Parents {
		d, err := s.depth(parent, path, known)
		if err != nil {
			return 0, err
		}
		deepest = max(deepest, d)
	}
	if deepest+1 > MaxDepth {
		return 0, fmt.Errorf("roles: %q would inherit through a chain deeper than %d levels", s[key].Name, MaxDepth)
	}
	known[key] = deepest + 1
	return deepest + 1, nil
}

// Effective returns everything the role at key allows: its own permissions
// and those of its ancestors. Each permission maps to the names, sorted, of
// the roles that hold it as their own, for "inherited from" labels. The set
// must be valid.
func (s Set) Effective(key string) map[Permission][]string {
	effective := map[Permission][]string{}
	seen := map[string]bool{}
	var walk func(string)
	walk = func(key string) {
		r, ok := s[key]
		if !ok || seen[key] {
			return
		}
		seen[key] = true
		for _, p := range r.Permissions {
			effective[p] = append(effective[p], r.Name)
		}
		for _, parent := range r.Parents {
			walk(parent)
		}
	}
	walk(key)
	for _, from := range effective {
		slices.Sort(from)
	}
	return effective
}

// ancestors returns the keys of every role the one at key inherits from,
// directly or through others. The set must be valid.
func (s Set) ancestors(key string) []string {
	var out []string
	var walk func(string)
	walk = func(key string) {
		for _, parent := range s[key].Parents {
			if !slices.Contains(out, parent) {
				out = append(out, parent)
				walk(parent)
			}
		}
	}
	walk(key)
	return out
}
