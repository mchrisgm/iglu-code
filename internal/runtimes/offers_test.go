package runtimes

import (
	"errors"
	"reflect"
	"slices"
	"testing"
)

func TestMatchesVersionsPatternsAndPrefixes(t *testing.T) {
	for _, c := range []struct {
		pattern, version string
		want             bool
	}{
		{"3.12.8", "3.12.8", true},
		{"3.12.*", "3.12.8", true},
		{"3.12", "3.12.8", true},
		{"3.1", "3.12.8", false},
		{"22", "22.12.0", true},
		{"2", "22.12.0", false},
		{"3.13.*", "3.12.8", false},
		{"[", "3.12.8", false},
	} {
		if got := Matches(c.pattern, c.version); got != c.want {
			t.Errorf("Matches(%q, %q) = %v", c.pattern, c.version, got)
		}
	}
}

func installable(pairs ...string) []Installable {
	var out []Installable
	for i := 0; i+1 < len(pairs); i += 2 {
		lang, version := pairs[i], pairs[i+1]
		out = append(out, Installable{Lang: lang, Version: version, Status: "supported"})
	}
	return out
}

func versions(o Offer) []string {
	var out []string
	for _, r := range o.Versions {
		out = append(out, r.Version)
	}
	return out
}

func TestOffersAreTheAllowedVersionsWithTheirDefault(t *testing.T) {
	all := installable("python", "3.12.8", "python", "3.13.1", "python", "3.12.10", "python", "3.11.11", "node", "22.12.0", "go", "1.24.1")
	offers := Offers(all, map[string][]string{"python": {"3.12.*", "3.13"}, "node": {"22"}, "rust": {"1.92"}},
		map[string]string{"python": "3.12", "go": "1.24"})
	if len(offers) != 2 || offers[0].Lang != "python" || offers[1].Lang != "node" {
		t.Fatalf("offers = %+v", offers)
	}
	if got := versions(offers[0]); !reflect.DeepEqual(got, []string{"3.13.1", "3.12.10", "3.12.8"}) {
		t.Errorf("python versions = %v", got)
	}
	if offers[0].Default != "3.12.10" || offers[1].Default != "" {
		t.Errorf("defaults = %q, %q", offers[0].Default, offers[1].Default)
	}
}

func TestChooseTakesTheDefaultsOrChecksWhatWasAsked(t *testing.T) {
	offers := Offers(installable("python", "3.12.8", "python", "3.13.1", "node", "22.12.0"),
		map[string][]string{"python": {"3.*"}, "node": {"22"}}, map[string]string{"python": "3.12"})

	got, err := Choose(offers, nil)
	if err != nil || !reflect.DeepEqual(got, map[string]Choice{"python": {"3.12.8", "policy"}}) {
		t.Errorf("defaults = %v, %v", got, err)
	}
	got, err = Choose(offers, map[string]string{"python": "3.13.1", "node": "22.12.0"})
	want := map[string]Choice{"python": {"3.13.1", "user"}, "node": {"22.12.0", "user"}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("asked = %v, %v", got, err)
	}
	if got, err = Choose(offers, map[string]string{}); err != nil || len(got) != 0 {
		t.Errorf("none asked = %v, %v", got, err)
	}
	var no *Refusal
	for _, asked := range []map[string]string{{"python": "3.11.11"}, {"rust": "1.92.0"}} {
		if _, err := Choose(offers, asked); !errors.As(err, &no) || no.Code != "not_entitled" {
			t.Errorf("Choose(%v) = %v", asked, err)
		}
	}
}

func TestResolvePinTakesTheNewestMatchOrTheNearest(t *testing.T) {
	offered := installable("python", "3.13.1", "python", "3.12.10", "python", "3.12.8", "python", "2.7.18")
	for _, c := range []struct {
		pin  string
		want Pinned
	}{
		{"3.12", Pinned{"3.12.10", false}},
		{"3.12.8", Pinned{"3.12.8", false}},
		{"3.9", Pinned{"3.13.1", true}}, // shares "3", newest of those
		{"3.12.3", Pinned{"3.12.10", true}},
		{"2", Pinned{"2.7.18", false}},
		{"4.0", Pinned{"3.13.1", true}}, // shares nothing: the newest
	} {
		if got := ResolvePin(c.pin, offered); got != c.want {
			t.Errorf("ResolvePin(%q) = %+v, want %+v", c.pin, got, c.want)
		}
	}
	if got := ResolvePin("3.12", nil); got != (Pinned{}) {
		t.Errorf("nothing offered = %+v", got)
	}
}

func TestUpgradesAreTheNewestOfEachNewerLine(t *testing.T) {
	offered := installable("python", "3.14.0", "python", "3.13.1", "python", "3.13.2", "python", "3.12.10", "python", "3.12.8", "python", "3.11.11")
	for current, want := range map[string][]string{
		"3.12.8": {"3.14.0", "3.13.2"}, // 3.12.10 is a patch
		"3.14.0": nil,
		"3.11":   {"3.14.0", "3.13.2", "3.12.10"},
	} {
		if got := Upgrades(current, offered); !slices.Equal(got, want) {
			t.Errorf("Upgrades(%s) = %v, want %v", current, got, want)
		}
	}
	if Line("22.12.0") != "22.12" || Line("1.27.5") != "1.27" || Line("22") != "22" {
		t.Error("Line")
	}
}
