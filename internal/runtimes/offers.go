package runtimes

import (
	"context"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// Installable is a version igloos may be given: published, not blocked.
type Installable = store.InstallableRuntimesRow

// Installable lists the versions that Linux igloos, or Windows igloos, may be
// given.
func (s *Service) Installable(ctx context.Context, windows bool) ([]Installable, error) {
	all, err := store.New(s.pool).InstallableRuntimes(ctx, windows)
	if err != nil {
		return nil, fmt.Errorf("runtimes: installable: %w", err)
	}
	return all, nil
}

// Matches says whether version is allowed by pattern, as runtimes.allowed
// and runtimes.defaults write them (spec §12.22): the version itself, a
// glob such as 3.12.*, or a prefix of whole parts such as 3.12 or 22.
func Matches(pattern, version string) bool {
	if pattern == version || strings.HasPrefix(version, pattern+".") {
		return true
	}
	ok, err := path.Match(pattern, version)
	return err == nil && ok
}

// Offer is one language in the new-igloo dialog's Languages picker: the
// versions a person may choose, newest first, and the one picked first.
type Offer struct {
	Lang     string
	Versions []Installable
	Default  string // a version in Versions, or empty for none
}

// Offers are the languages and versions allowed (lang to patterns) among
// the installable ones, in Kind order, with each language's default the
// newest version its defaults pattern matches (spec §12.22).
func Offers(all []Installable, allowed map[string][]string, defaults map[string]string) []Offer {
	var out []Offer
	for _, lang := range append(append([]string{}, Languages...), Tools...) {
		o := Offer{Lang: lang}
		for _, r := range all {
			if r.Lang == lang && slices.ContainsFunc(allowed[lang], func(p string) bool { return Matches(p, r.Version) }) {
				o.Versions = append(o.Versions, r)
			}
		}
		if len(o.Versions) == 0 {
			continue
		}
		slices.SortFunc(o.Versions, func(a, b Installable) int { return Compare(b.Version, a.Version) })
		if want, ok := defaults[lang]; ok {
			for _, r := range o.Versions {
				if Matches(want, r.Version) {
					o.Default = r.Version
					break
				}
			}
		}
		out = append(out, o)
	}
	return out
}

// Choice is a version chosen for an igloo, and whether the policy's
// default or the person picked it.
type Choice struct {
	Version string `json:"version"`
	Source  string `json:"source"` // policy or user
}

// Choose checks the versions asked for (lang to version) against the
// offers. With none asked (nil), the igloo gets every default.
func Choose(offers []Offer, asked map[string]string) (map[string]Choice, error) {
	out := map[string]Choice{}
	if asked == nil {
		for _, o := range offers {
			if o.Default != "" {
				out[o.Lang] = Choice{o.Default, "policy"}
			}
		}
		return out, nil
	}
	for lang, version := range asked {
		i := slices.IndexFunc(offers, func(o Offer) bool { return o.Lang == lang })
		if i < 0 || !slices.ContainsFunc(offers[i].Versions, func(r Installable) bool { return r.Version == version }) {
			return nil, &Refusal{"not_entitled", "You may not use " + lang + " " + version + "."}
		}
		source := "user"
		if version == offers[i].Default {
			source = "policy"
		}
		out[lang] = Choice{version, source}
	}
	return out, nil
}

// Pinned is what a repository's pin of lang resolves to (spec §12.22): the
// newest offered version it matches, or, when it matches none, the nearest
// offered one (Fallback set). Version is empty when the language is not
// offered at all.
type Pinned struct {
	Version  string
	Fallback bool
}

// ResolvePin resolves pin among a language's offered versions, newest
// first. The nearest version shares the most leading parts with the pin,
// the newest of those on a tie.
func ResolvePin(pin string, offered []Installable) Pinned {
	best, shared := "", -1
	for _, r := range offered {
		if Matches(pin, r.Version) {
			return Pinned{Version: r.Version}
		}
		if n := commonParts(pin, r.Version); n > shared {
			best, shared = r.Version, n
		}
	}
	return Pinned{Version: best, Fallback: best != ""}
}

func commonParts(a, b string) int {
	pa, pb := strings.FieldsFunc(a, dot), strings.FieldsFunc(b, dot)
	n := 0
	for n < len(pa) && n < len(pb) && pa[n] == pb[n] {
		n++
	}
	return n
}

// Line is a version's release line, its first two parts: 3.12 for 3.12.8,
// 22.12 for 22.12.0. Versions on one line differ only by patches.
func Line(version string) string {
	parts := strings.FieldsFunc(version, dot)
	return strings.Join(parts[:min(2, len(parts))], ".")
}

// Upgrades are the minor and major upgrades offered from current (spec
// §12.22): the newest offered version of each release line newer than
// current's, newest first. Patches on current's own line are not upgrades;
// they roll out on their own.
func Upgrades(current string, offered []Installable) []string {
	newest := slices.Clone(offered)
	slices.SortFunc(newest, func(a, b Installable) int { return Compare(b.Version, a.Version) })
	var out []string
	seen := map[string]bool{Line(current): true}
	for _, r := range newest {
		line := Line(r.Version)
		if seen[line] || Compare(r.Version, current) <= 0 {
			continue
		}
		seen[line] = true
		out = append(out, r.Version)
	}
	return out
}
