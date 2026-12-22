package cliapi

import "testing"

func TestBehind(t *testing.T) {
	for _, c := range []struct {
		a, b   string
		older  bool
		minors int
	}{
		{"1.2.0", "1.2.0", false, 0},
		{"v1.1.9", "1.2.0", true, 1},
		{"1.0.0", "v1.4.2", true, 4},
		{"1.2.0", "1.2.1", true, 0},
		{"0.9.0", "1.0.0", true, 0},
		{"1.3.0", "1.2.9", false, 0},
		{"2.0.0", "1.9.9", false, 0},
		{"1.2.0-rc.1", "1.3.0+abc", true, 1},
		{"dev", "1.0.0", false, 0},
		{"0.0.0-20261222175016-48d485710000+dirty", "0.1.0", false, 0},
		{"1.0.0", "commit 0123456789ab", false, 0},
		{"", "1.0.0", false, 0},
		{"1.0", "1.1.0", false, 0},
		{"1.-1.0", "1.1.0", false, 0},
	} {
		if older, minors := Behind(c.a, c.b); older != c.older || minors != c.minors {
			t.Errorf("Behind(%q, %q) = %v, %d; want %v, %d", c.a, c.b, older, minors, c.older, c.minors)
		}
	}
}
