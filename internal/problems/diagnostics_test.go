package problems

import (
	"strings"
	"testing"
)

// What an igloo says stays on its line, so it cannot pass for a line of Iglu's.
func TestALineOfDiagnosticsStaysOneLine(t *testing.T) {
	for in, want := range map[string]string{
		"quant\nStatus: running":           "quant Status: running",
		"a\x1b[31mred\u202egnp.exe\u2028b": "a [31mred gnp.exe b",
		"bad \xff byte":                    "bad ? byte",
		strings.Repeat("é", 501):           strings.Repeat("é", 500) + " [cut]",
	} {
		if got := clean(in); got != want {
			t.Errorf("clean(%q) = %q, want %q", in, got, want)
		}
	}
}
