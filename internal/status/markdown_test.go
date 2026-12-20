package status

import (
	"strings"
	"testing"
)

func TestMarkdownIsSanitised(t *testing.T) {
	got := string(Markdown("**Slow** sign-in. <script>alert(1)</script> [x](javascript:alert(1)) ![logo](https://evil.example/t.png) [docs](https://intranet.example/x)"))
	for _, bad := range []string{"<script", "javascript:", "<img", "evil.example"} {
		if strings.Contains(got, bad) {
			t.Errorf("rendered %q contains %q", got, bad)
		}
	}
	for _, want := range []string{"<strong>Slow</strong>", "logo", `href="https://intranet.example/x"`} {
		if !strings.Contains(got, want) {
			t.Errorf("rendered %q lacks %q", got, want)
		}
	}
}
