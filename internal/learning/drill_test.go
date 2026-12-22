package learning

import (
	"slices"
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
