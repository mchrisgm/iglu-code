package entitlements

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/registry"
)

func TestCrossFieldRulesClampWhatWouldBypassFileTransferControls(t *testing.T) {
	compute := func(fields string) map[string]Field {
		t.Helper()
		got, err := Compute(registry.All(), Input{Grants: []Source{src("A", "A", 0, fields)}})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	got := compute(`{"sync.local_ide":"ssh_gateway","features.file_upload":"on","features.file_download":"approval","features.export":"approval","hosting.local_forward":true}`)
	want(t, got, "sync.local_ide", `"off"`)
	want(t, got, "features.export", `"off"`)
	want(t, got, "hosting.local_forward", "false")
	from := got["sync.local_ide"].From()
	if from.Layer != LayerRule || from.Reason != "would bypass file transfer controls" {
		t.Errorf("local_ide from %+v", from)
	}

	got = compute(`{"sync.local_ide":"ssh_gateway","features.file_upload":"off","features.file_download":"on","features.export":"approval","hosting.local_forward":true}`)
	want(t, got, "sync.local_ide", `"off"`)
	want(t, got, "features.export", `"approval"`)
	want(t, got, "hosting.local_forward", "true")

	got = compute(`{"sync.local_ide":"ssh_gateway","features.file_upload":"on","features.file_download":"on"}`)
	want(t, got, "sync.local_ide", `"ssh_gateway"`)
	noRuleStep := func(got map[string]Field, key string) {
		t.Helper()
		for _, s := range got[key].Steps {
			if s.Layer == LayerRule {
				t.Errorf("%s: a rule that changed nothing left a step: %+v", key, s)
			}
		}
	}
	noRuleStep(got, "sync.local_ide")
	noRuleStep(compute(`{"features.file_upload":"off"}`), "sync.local_ide") // off already
}

// A person allowed all three may still turn downloads off for one igloo, and
// that igloo then takes no editor over SSH (spec §26.3).
func TestCrossFieldRulesHoldForAnIgloosOwnSettings(t *testing.T) {
	ents, err := Compute(registry.All(), Input{Grants: []Source{src("A", "A", 0, `{"sync.local_ide":"ssh_gateway","features.file_upload":"on","features.file_download":"on"}`)}})
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		settings string
		want     string
		refused  bool
	}{
		"all on":                        {`{"sync.local_ide":"ssh_gateway","features.file_upload":"on","features.file_download":"on"}`, `"ssh_gateway"`, false},
		"left out":                      {`{}`, `"off"`, false}, // each igloo's owner turns it on
		"downloads need approval":       {`{"sync.local_ide":"ssh_gateway","features.file_download":"approval"}`, `"off"`, true},
		"uploads off":                   {`{"sync.local_ide":"ssh_gateway","features.file_upload":"off"}`, `"off"`, true},
		"uploads off, editor not asked": {`{"features.file_upload":"off"}`, `"off"`, false},
		"off, and downloads off":        {`{"sync.local_ide":"off","features.file_download":"off"}`, `"off"`, false},
	} {
		t.Run(name, func(t *testing.T) {
			var settings map[string]json.RawMessage
			if err := json.Unmarshal([]byte(c.settings), &settings); err != nil {
				t.Fatal(err)
			}
			out, violations, err := ValidateSettings(registry.All(), ents, settings)
			if err != nil {
				t.Fatal(err)
			}
			if got := string(out["sync.local_ide"]); got != c.want {
				t.Errorf("local_ide = %s, want %s", got, c.want)
			}
			if refused := len(violations) == 1 && violations[0].Field == "sync.local_ide" && strings.Contains(violations[0].Message, "file upload and file download"); refused != c.refused || len(violations) > 1 {
				t.Errorf("violations = %+v", violations)
			}
		})
	}
}
