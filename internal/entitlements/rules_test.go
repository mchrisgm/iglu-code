package entitlements

import (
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
