package entitlements

import (
	"encoding/json"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/registry"
)

func TestDirectionFollowsEachFieldsCeilingRule(t *testing.T) {
	langs := def("runtimes.languages", registry.TypeList, registry.MergeUnion, []any{})
	app := def("ide.default_app", registry.TypeString, registry.MergePreference, "vscode")
	for _, c := range []struct {
		name          string
		def           registry.Definition
		before, after string
		want          string
	}{
		{"more cores", cores, `2`, `4`, "gained"},
		{"fewer cores", cores, `4`, `2`, "lost"},
		{"unlimited lifetime", lifetime, `30`, `0`, "gained"},
		{"docker taken away", docker, `true`, `false`, "lost"},
		{"a requirement switched on", required, `false`, `true`, "lost"},
		{"a language added", langs, `["python"]`, `["python","r"]`, "gained"},
		{"languages swapped", langs, `["python"]`, `["r"]`, "changed"},
		{"a preference", app, `"vscode"`, `"rstudio"`, "changed"},
		{"unchanged", cores, `2`, `2`, ""},
	} {
		if got := Direction(c.def, json.RawMessage(c.before), json.RawMessage(c.after)); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}
