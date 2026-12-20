package egress

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
)

func TestDecisionsAreLoggedAndSampled(t *testing.T) {
	var buf bytes.Buffer
	log := DecisionLog(slog.New(slog.NewJSONHandler(&buf, nil)), 3)
	ig := Igloo{ID: "ig1", Owner: "u1"}
	log(ig, "api.github.com", 443, "")
	log(ig, "evil.example", 443, DenyNotAllowed)
	for range 10 {
		log(ig, "pypi.org", 443, "")
	}
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("want 3 lines in a burst limited to 3, got %d", len(lines))
	}
	var deny map[string]any
	if err := json.Unmarshal([]byte(lines[1]), &deny); err != nil {
		t.Fatal(err)
	}
	if deny["msg"] != "deny evil.example:443 (not_allowed)" || deny["level"] != "WARN" || deny["event"] != "egress.deny" || deny["igloo_id"] != "ig1" {
		t.Errorf("deny line = %v", deny)
	}
	if !strings.Contains(lines[0], `"msg":"allow api.github.com:443"`) {
		t.Errorf("allow line = %s", lines[0])
	}
}
