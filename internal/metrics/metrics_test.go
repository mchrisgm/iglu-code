package metrics

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus/testutil"
)

func TestStateGauges(t *testing.T) {
	m := New(func(context.Context) (State, error) {
		return State{
			Igloos:            map[string]int{"running": 3, "queued": 2},
			Templates:         []TemplateCount{{Template: "python-data", Version: "4", Igloos: 5}},
			Agents:            map[string]int{"1.2.0": 4},
			Workers:           map[string]time.Time{"reconcile": time.Unix(1700000000, 0), "never": {}},
			Ready:             map[string]bool{"database": true, "proxmox": false},
			GroupQuotas:       map[string]map[string]float64{"Technology": {"running_cores": 0.5}},
			CapacityCommitted: map[string]float64{"cpu": 0.75},
			HostUsage:         map[string]float64{"disk": 0.25},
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
iglu_igloos{status="moving"} 0
iglu_igloos{status="quarantined"} 0
iglu_igloos{status="queued"} 2
iglu_igloos{status="restoring"} 0
iglu_igloos{status="running"} 3
iglu_igloos{status="saved"} 0
iglu_igloos{status="saving"} 0
iglu_igloos{status="starting"} 0
iglu_igloos{status="stopped"} 0
iglu_igloos{status="stopping"} 0
iglu_igloos{status="waiting"} 0
# HELP iglu_capacity_committed_ratio How much of each admission limit igloos have committed: cpu, memory, disk and igloos (spec §12.9).
# TYPE iglu_capacity_committed_ratio gauge
iglu_capacity_committed_ratio{resource="cpu"} 0.75
# HELP iglu_host_usage_ratio How much of the cluster's cpu, memory and igloo storage is in use, as last sampled (spec §12.9).
# TYPE iglu_host_usage_ratio gauge
iglu_host_usage_ratio{resource="disk"} 0.25
# HELP iglu_group_quota_used_ratio How much of each pooled limit a group with quotas uses, 0 to 1 and more when over (spec §5.8).
# TYPE iglu_group_quota_used_ratio gauge
iglu_group_quota_used_ratio{group="Technology",resource="running_cores"} 0.5
# HELP iglu_igloos_by_template Igloos made from each template version.
# TYPE iglu_igloos_by_template gauge
iglu_igloos_by_template{template="python-data",version="4"} 5
# HELP iglu_queue_length Igloos waiting to be provisioned.
# TYPE iglu_queue_length gauge
iglu_queue_length 2
# HELP iglu_ready Each readiness check of /readyz: 1 passing, 0 failing.
# TYPE iglu_ready gauge
iglu_ready{check="database"} 1
iglu_ready{check="proxmox"} 0
# HELP iglu_worker_last_run_timestamp When each background worker last finished a pass without error, in Unix seconds; 0 if never.
# TYPE iglu_worker_last_run_timestamp gauge
iglu_worker_last_run_timestamp{worker="never"} 0
iglu_worker_last_run_timestamp{worker="reconcile"} 1.7e+09
`
	if err := testutil.GatherAndCompare(m.Registry, strings.NewReader(want),
		"iglu_agent_versions", "iglu_igloos", "iglu_capacity_committed_ratio", "iglu_host_usage_ratio", "iglu_group_quota_used_ratio", "iglu_igloos_by_template", "iglu_queue_length", "iglu_ready", "iglu_worker_last_run_timestamp"); err != nil {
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

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestTransportTimesRequestsAndCountsFailures(t *testing.T) {
	answers := []func() (*http.Response, error){
		func() (*http.Response, error) { return &http.Response{StatusCode: 200}, nil },
		func() (*http.Response, error) { return &http.Response{StatusCode: 404}, nil }, // the system answered: not its failure
		func() (*http.Response, error) { return &http.Response{StatusCode: 502}, nil },
		func() (*http.Response, error) { return nil, errors.New("connection refused") },
	}
	system := "test-" + t.Name()
	n := 0
	tr := Transport{System: To(system), Next: roundTrip(func(*http.Request) (*http.Response, error) { n++; return answers[n-1]() })}
	for range answers {
		r, _ := http.NewRequest(http.MethodPost, "https://pve.example/api2/json/nodes/pve1/lxc/101/status/start", nil)
		_, _ = tr.RoundTrip(r) //nolint:bodyclose // the fake answers carry no body
	}
	if got := testutil.ToFloat64(externalErrors.WithLabelValues(system)); got != 2 {
		t.Errorf("errors = %v, want 2 (the 502 and the refused connection)", got)
	}
	if got := testutil.CollectAndCount(externalDuration.MustCurryWith(map[string]string{"system": system})); got != 1 {
		t.Errorf("duration series = %d, want 1: the op is the method, never the path", got)
	}
}
