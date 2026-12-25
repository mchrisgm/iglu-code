// Package metrics holds Iglu's Prometheus metrics (spec §19.2). No metric has
// a per-user or per-igloo label, to keep cardinality bounded.
package metrics

import (
	"context"
	"net/http"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// stateTimeout bounds reading the state for one scrape.
const stateTimeout = 5 * time.Second

// Statuses are the igloo statuses, so iglu_igloos reports a zero for a status
// no igloo is in, and a graph of it has no gaps.
var Statuses = []string{
	"waiting", "queued", "creating", "starting", "configuring", "cloning", "running", "stopping", "stopped",
	"saving", "saved", "restoring", "moving", "archived", "quarantined", "error", "deleting",
}

// ChangeStatuses are the change requests' statuses, each always reported.
var ChangeStatuses = []string{"pending", "approved", "rejected", "applied", "expired", "withdrawn"}

// NodeStates are the states of spec §15.3; a node is in one of them.
var NodeStates = []string{"active", "draining", "maintenance", "offline"}

// SiteCount is how many hosted sites have one exposure and state.
type SiteCount struct {
	Exposure, State string
	Sites           int
}

// TemplateCount is how many igloos were made from one template version.
type TemplateCount struct {
	Template, Version string
	Igloos            int
}

// State is what the gauges show, read when Prometheus asks.
type State struct {
	// Igloos counts igloos by status; Agents by agent version.
	Igloos, Agents map[string]int
	Templates      []TemplateCount
	// Workers is when each background worker last finished a pass without
	// error; the zero time if never.
	Workers map[string]time.Time
	// Ready is the outcome of each readiness check of /readyz (spec §19.1).
	Ready map[string]bool
	// GroupQuotas is how much of each pooled limit each group with quotas
	// uses, by group name and resource (spec §5.8).
	GroupQuotas map[string]map[string]float64
	// CapacityCommitted is the committed share of each admission limit, and
	// HostUsage the used share of the cluster's size, by resource (spec §12.9).
	CapacityCommitted, HostUsage map[string]float64
	// ChangeRequests counts configuration changes by status, Drives the
	// network drives attached to running igloos by state, and Sites the
	// hosted sites that have not ended.
	ChangeRequests, Drives map[string]int
	Sites                  []SiteCount
	// Nodes is each compute node's state.
	Nodes map[string]string
	// GPUs is how busy igloos' GPUs are, 0 to 1, by model.
	GPUs map[string]float64
	// OldestBackup is when the igloo longest without a new backup last had
	// one, among those whose policy asks for backups; zero when there is none
	// or it is not measured yet.
	OldestBackup time.Time
	// Drill says how the last restore drill went; nil before the first.
	Drill *bool
	// Tickets are those that ServiceNow or Jira still has to take.
	Tickets int
	// Leads is set on the server that does the work that is done once.
	Leads bool
}

// Metrics is Iglu's metric registry.
type Metrics struct {
	Registry *prometheus.Registry
}

// New returns a registry whose gauges come from state at each scrape, with
// the Go runtime's and the process's own metrics.
func New(state func(context.Context) (State, error)) *Metrics {
	reg := prometheus.NewRegistry()
	reg.MustRegister(collectors.NewGoCollector(), collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}), stateCollector{state})
	reg.MustRegister(events()...)
	return &Metrics{Registry: reg}
}

// Handler serves the registry in the Prometheus text format.
func (m *Metrics) Handler() http.Handler {
	return promhttp.HandlerFor(m.Registry, promhttp.HandlerOpts{})
}

var (
	igloosDesc    = prometheus.NewDesc("iglu_igloos", "Igloos in each status.", []string{"status"}, nil)
	templatesDesc = prometheus.NewDesc("iglu_igloos_by_template", "Igloos made from each template version.", []string{"template", "version"}, nil)
	agentsDesc    = prometheus.NewDesc("iglu_agent_versions", "Igloos running each agent version.", []string{"version"}, nil)
	queueDesc     = prometheus.NewDesc("iglu_queue_length", "Igloos waiting to be provisioned.", nil, nil)
	workersDesc   = prometheus.NewDesc("iglu_worker_last_run_timestamp",
		"When each background worker last finished a pass without error, in Unix seconds; 0 if never.", []string{"worker"}, nil)
	readyDesc = prometheus.NewDesc("iglu_ready", "Each readiness check of /readyz: 1 passing, 0 failing.", []string{"check"}, nil)
	// Only groups with quotas get a series, which bounds the group label.
	groupQuotaDesc = prometheus.NewDesc("iglu_group_quota_used_ratio",
		"How much of each pooled limit a group with quotas uses, 0 to 1 and more when over (spec §5.8).", []string{"group", "resource"}, nil)
	committedDesc = prometheus.NewDesc("iglu_capacity_committed_ratio",
		"How much of each admission limit igloos have committed: cpu, memory, disk and igloos (spec §12.9).", []string{"resource"}, nil)
	hostUsageDesc = prometheus.NewDesc("iglu_host_usage_ratio",
		"How much of the cluster's cpu, memory and igloo storage is in use, as last sampled (spec §12.9).", []string{"resource"}, nil)
	changesDesc   = prometheus.NewDesc("iglu_change_requests", "Configuration change requests in each status (spec §13.1).", []string{"status"}, nil)
	drivesDesc    = prometheus.NewDesc("iglu_drive_mounts", "Network drives attached to running igloos, by state (spec §8.5).", []string{"state"}, nil)
	sitesDesc     = prometheus.NewDesc("iglu_sites", "Hosted sites that have not ended, by exposure and state (spec §24).", []string{"exposure", "state"}, nil)
	nodeStateDesc = prometheus.NewDesc("iglu_node_state", "Each compute node's state: 1 for the state it is in, 0 for the others (spec §15.3).", []string{"node", "state"}, nil)
	gpuDesc       = prometheus.NewDesc("iglu_gpu_utilisation_ratio", "How busy the GPUs igloos hold are, 0 to 1, averaged by model; slices have a figure only while no program uses one (spec §12.17).", []string{"model"}, nil)
	backupAgeDesc = prometheus.NewDesc("iglu_backup_age_seconds_max",
		"The longest any igloo that should be backed up has gone without a new backup, in seconds (spec §15.3).", nil, nil)
	drillDesc  = prometheus.NewDesc("iglu_restore_drill_success", "1 when the last restore drill passed, 0 when it failed (spec §15.3).", nil, nil)
	ticketDesc = prometheus.NewDesc("iglu_ticket_queue_length", "Tickets that wait to reach ServiceNow or Jira (spec §13.5).", nil, nil)
	leaderDesc = prometheus.NewDesc("iglu_leader", "1 on the Iglu server that does the work that is done once, 0 on the others (spec §15.3).", nil, nil)
)

type stateCollector struct {
	state func(context.Context) (State, error)
}

func (stateCollector) Describe(ch chan<- *prometheus.Desc) {
	for _, d := range []*prometheus.Desc{igloosDesc, templatesDesc, agentsDesc, queueDesc, workersDesc, readyDesc, groupQuotaDesc, committedDesc, hostUsageDesc,
		changesDesc, drivesDesc, sitesDesc, nodeStateDesc, gpuDesc, backupAgeDesc, drillDesc, ticketDesc, leaderDesc} {
		ch <- d
	}
}

func (c stateCollector) Collect(ch chan<- prometheus.Metric) {
	ctx, cancel := context.WithTimeout(context.Background(), stateTimeout)
	defer cancel()
	s, err := c.state(ctx)
	if err != nil {
		// Fails the scrape: zeros would read as "no igloos".
		ch <- prometheus.NewInvalidMetric(igloosDesc, err)
		return
	}
	gauge := func(d *prometheus.Desc, v float64, labels ...string) {
		ch <- prometheus.MustNewConstMetric(d, prometheus.GaugeValue, v, labels...)
	}
	for _, status := range Statuses {
		gauge(igloosDesc, float64(s.Igloos[status]), status)
	}
	for _, t := range s.Templates {
		gauge(templatesDesc, float64(t.Igloos), t.Template, t.Version)
	}
	for version, n := range s.Agents {
		gauge(agentsDesc, float64(n), version)
	}
	gauge(queueDesc, float64(s.Igloos["queued"]))
	for worker, at := range s.Workers {
		v := 0.0
		if !at.IsZero() {
			v = float64(at.Unix())
		}
		gauge(workersDesc, v, worker)
	}
	for group, ratios := range s.GroupQuotas {
		for resource, v := range ratios {
			gauge(groupQuotaDesc, v, group, resource)
		}
	}
	for resource, v := range s.CapacityCommitted {
		gauge(committedDesc, v, resource)
	}
	for resource, v := range s.HostUsage {
		gauge(hostUsageDesc, v, resource)
	}
	for check, ok := range s.Ready {
		gauge(readyDesc, one(ok), check)
	}
	for _, status := range ChangeStatuses {
		gauge(changesDesc, float64(s.ChangeRequests[status]), status)
	}
	for state, n := range s.Drives {
		gauge(drivesDesc, float64(n), state)
	}
	for _, c := range s.Sites {
		gauge(sitesDesc, float64(c.Sites), c.Exposure, c.State)
	}
	for node, state := range s.Nodes {
		for _, is := range NodeStates {
			gauge(nodeStateDesc, one(state == is), node, is)
		}
	}
	for model, v := range s.GPUs {
		gauge(gpuDesc, v, model)
	}
	if !s.OldestBackup.IsZero() {
		gauge(backupAgeDesc, max(0, time.Since(s.OldestBackup).Seconds()))
	}
	if s.Drill != nil {
		gauge(drillDesc, one(*s.Drill))
	}
	gauge(ticketDesc, float64(s.Tickets))
	gauge(leaderDesc, one(s.Leads))
}

func one(b bool) float64 {
	if b {
		return 1
	}
	return 0
}
