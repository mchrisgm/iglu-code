package metrics

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus/testutil"
)

func TestStateGauges(t *testing.T) {
	m := New(func(context.Context) (State, error) {
		return State{
			Igloos:    map[string]int{"running": 3, "queued": 2},
			Templates: []TemplateCount{{Template: "python-data", Version: "4", Igloos: 5}},
			Agents:    map[string]int{"1.2.0": 4},
			Workers:   map[string]time.Time{"reconcile": time.Unix(1700000000, 0), "never": {}},
		}, nil
	})
	want := `
# HELP iglu_agent_versions Igloos running each agent version.
# TYPE iglu_agent_versions gauge
iglu_agent_versions{version="1.2.0"} 4
# HELP iglu_igloos Igloos in each status.
# TYPE iglu_igloos gauge
iglu_igloos{status="archived"} 0
iglu_igloos{status="cloning"} 0
iglu_igloos{status="configuring"} 0
iglu_igloos{status="creating"} 0
iglu_igloos{status="deleting"} 0
iglu_igloos{status="error"} 0
iglu_igloos{status="quarantined"} 0
iglu_igloos{status="queued"} 2
iglu_igloos{status="restoring"} 0
iglu_igloos{status="running"} 3
iglu_igloos{status="saved"} 0
iglu_igloos{status="saving"} 0
iglu_igloos{status="starting"} 0
iglu_igloos{status="stopped"} 0
iglu_igloos{status="stopping"} 0
# HELP iglu_igloos_by_template Igloos made from each template version.
# TYPE iglu_igloos_by_template gauge
iglu_igloos_by_template{template="python-data",version="4"} 5
# HELP iglu_queue_length Igloos waiting to be provisioned.
# TYPE iglu_queue_length gauge
iglu_queue_length 2
# HELP iglu_worker_last_run_timestamp When each background worker last finished a pass without error, in Unix seconds; 0 if never.
# TYPE iglu_worker_last_run_timestamp gauge
iglu_worker_last_run_timestamp{worker="never"} 0
iglu_worker_last_run_timestamp{worker="reconcile"} 1.7e+09
`
	if err := testutil.GatherAndCompare(m.Registry, strings.NewReader(want),
		"iglu_agent_versions", "iglu_igloos", "iglu_igloos_by_template", "iglu_queue_length", "iglu_worker_last_run_timestamp"); err != nil {
		t.Error(err)
	}
}

// A failing database must fail the scrape, not report zero igloos.
func TestStateErrorFailsTheScrape(t *testing.T) {
	m := New(func(context.Context) (State, error) { return State{}, errors.New("database is down") })
	if _, err := m.Registry.Gather(); err == nil {
		t.Error("want the scrape to fail when the state cannot be read")
	}
}
