package learning

import (
	"slices"
	"strings"
	"testing"
)

// The kill-switch drill checks each step happened (spec §29.3).
func TestAStopAndItsReleaseAreTutorialEvents(t *testing.T) {
	for action, event := range map[string]string{
		"ops.emergency_stop":         "emergency_stop.started",
		"ops.emergency_stop_restore": "emergency_stop.released",
	} {
		if !slices.Contains(activityEvents[action], event) || !slices.Contains(Events, event) {
			t.Errorf("%s does not complete %s", action, event)
		}
	}
}

// The tutorials of the features built so far check that their actions
// happened (spec §29.3).
func TestAdminTutorialsCheckTheirSteps(t *testing.T) {
	c, err := Builtins()
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range strings.Fields(`request-access add-data-source group-and-policies per-group-setting package-registries
		live-console kill-switch-drill export-import-config information-barrier export-person-data retention-purge manage-team-quotas approve-downloads`) {
		if !slices.ContainsFunc(c[id].Steps, func(s Step) bool { return s.CompleteWhen != nil }) {
			t.Errorf("%s checks no step", id)
		}
	}
}
