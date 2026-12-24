package metrics

import (
	"net/http"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
)

// The counters and histograms below are counted where things happen, by the
// packages that do them (spec §19.2). They live for the process, so several
// registries (tests make many) share them. Label values are fixed sets:
// never a person, an igloo or a host.
var (
	// ProvisionDuration is how long each provisioning step took.
	ProvisionDuration = prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name: "iglu_provision_duration_seconds", Help: "How long each provisioning step took.",
		Buckets: []float64{0.5, 1, 2.5, 5, 10, 20, 30, 60, 120, 300, 600},
	}, []string{"step"})
	// QueueWait is how long an igloo waited before provisioning took it.
	QueueWait = prometheus.NewHistogram(prometheus.HistogramOpts{
		Name: "iglu_queue_wait_seconds", Help: "How long igloos waited in the provisioning queue.",
		Buckets: []float64{1, 5, 15, 30, 60, 120, 300, 900, 1800, 3600},
	})
	// EgressRequests counts the egress proxy's decisions: allow with no
	// reason, or deny with the proxy's reason code.
	EgressRequests = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "iglu_egress_requests_total", Help: "Requests the egress proxy allowed and denied, with the reason for a denial.",
	}, []string{"decision", "reason"})
	egressBytes = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "iglu_egress_bytes_total", Help: "Bytes through the egress proxy: out from igloos to destinations, in from destinations.",
	}, []string{"direction"})
	// EgressBytesOut and EgressBytesIn are resolved once: they are added to
	// on every read and write through the proxy.
	EgressBytesOut = egressBytes.WithLabelValues("out")
	EgressBytesIn  = egressBytes.WithLabelValues("in")
	// ReconcileCorrections counts what the reconcile loop put right, by kind.
	ReconcileCorrections = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "iglu_reconcile_corrections_total", Help: "Corrections the reconcile loop made, by what it corrected.",
	}, []string{"kind"})
	// ReconcileDuration is how long each reconcile pass took.
	ReconcileDuration = prometheus.NewHistogram(prometheus.HistogramOpts{
		Name: "iglu_reconcile_duration_seconds", Help: "How long each reconcile pass over the running igloos took.",
		Buckets: []float64{0.1, 0.5, 1, 2.5, 5, 10, 30, 60, 120, 300},
	})
	externalDuration = prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name: "iglu_external_request_duration_seconds", Help: "How long requests to external systems took.",
		Buckets: prometheus.DefBuckets,
	}, []string{"system", "op"})
	externalErrors = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "iglu_external_errors_total", Help: "Requests to external systems that got no answer or a 5xx answer.",
	}, []string{"system"})
	// DataCredentialsIssued counts the data broker's issuances by source type
	// and auth mode (spec §8.6).
	DataCredentialsIssued = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "iglu_data_credentials_issued_total", Help: "Credentials the data broker gave igloos, by source type and auth mode.",
	}, []string{"type", "auth_mode"})
	// Alerts counts the alerts anomaly rules raise (spec §17).
	Alerts = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "iglu_alerts_total", Help: "Alerts raised, by anomaly rule and severity.",
	}, []string{"rule", "severity"})
	// Logins counts sign-in attempts by provider and outcome.
	Logins = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "iglu_logins_total", Help: "Sign-in attempts by provider and outcome (success, denied, failure).",
	}, []string{"provider", "outcome"})
)

// Counted by the features of spec §10, §12.10, §16, §24, §29.1 and §19.5.
var (
	// CredentialsIssued counts the git credential broker's tokens by provider
	// and whether they may push: read or write.
	CredentialsIssued = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "iglu_credential_issued_total", Help: "Git credentials Iglu gave igloos, by provider and mode (read, write).",
	}, []string{"provider", "mode"})
	// SecretsFetched counts the values read from the secrets store.
	SecretsFetched = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "iglu_secrets_fetched_total", Help: "Secret values read from the secrets store for igloos and data sources.",
	})
	// Downloads counts how download requests ended.
	Downloads = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "iglu_downloads_total", Help: "Downloads by outcome: auto_approved, approved, rejected, expired or blocked requests, failed exports, and direct ones from an app.",
	}, []string{"outcome"})
	// SiteRequests counts what the edge passed on to hosted sites, by the
	// site's exposure and the answer's class: 2xx, 4xx and so on.
	SiteRequests = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "iglu_site_requests_total", Help: "Requests to hosted sites, by exposure and class of answer.",
	}, []string{"exposure", "code_class"})
	// SearchLatency is how long global search took to answer.
	SearchLatency = prometheus.NewHistogram(prometheus.HistogramOpts{
		Name: "iglu_search_latency_seconds", Help: "How long global search took to answer.",
		Buckets: prometheus.DefBuckets,
	})
	// LiveConsoles is how many operations consoles are open on this server.
	LiveConsoles = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "iglu_live_consoles", Help: "Live operations consoles open on this Iglu server.",
	})

	// TunnelsActive is how many of the iglu command's tunnels are open on
	// this server (spec §24.7).
	TunnelsActive = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "iglu_tunnels_active", Help: "Ports and sites the iglu command has open through this Iglu server.",
	})

	// SSHSessionsActive is how many connections the SSH gateway carries on
	// this server (spec §26.3).
	SSHSessionsActive = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "iglu_ssh_sessions_active", Help: "SSH connections into igloos open through this Iglu server.",
	})

	// DesktopSessionsActive is how many Windows desktops are open in browsers
	// through this server (spec §12.18).
	DesktopSessionsActive = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "iglu_desktop_sessions_active", Help: "Windows desktops open in browsers through this Iglu server.",
	})
)

func events() []prometheus.Collector {
	return []prometheus.Collector{ProvisionDuration, QueueWait, EgressRequests, egressBytes, ReconcileCorrections,
		ReconcileDuration, externalDuration, externalErrors, Logins, Alerts, DataCredentialsIssued,
		CredentialsIssued, SecretsFetched, Downloads, SiteRequests, SearchLatency, LiveConsoles, TunnelsActive, SSHSessionsActive, DesktopSessionsActive}
}

// The external systems of spec §19.2, whose error rates the status page reads,
// then the others whose failures §33 wants counted.
const (
	Entra       = "entra"
	OIDC        = "oidc" // the firm's OpenID Connect provider
	SCIM        = "scim" // the same provider, sending its directory
	Graph       = "graph"
	GitHub      = "github"
	AzureDevOps = "ado"
	Proxmox     = "proxmox"
	KeyVault    = "keyvault"
	Vault       = "vault" // HashiCorp Vault or OpenBao, in Key Vault's place

	Agent    = "agent"     // igloos' agents
	Hostd    = "hostd"     // the nodes' iglu-hostd
	Registry = "registry"  // package registries, when Iglu tests one
	Runtimes = "runtimes"  // where language versions are downloaded from
	STS      = "sts"       // temporary keys for S3 data sources
	Tickets  = "ticketing" // ServiceNow and Jira
)

// Transport times every request an HTTP client sends to an external system
// and counts the ones that fail: no answer, or a 5xx.
type Transport struct {
	// Next sends the request; nil means http.DefaultTransport.
	Next http.RoundTripper
	// System names the system a request goes to.
	System func(*http.Request) string
}

// Count wraps a client's transport in a Transport for one system.
func Count(system string) func(http.RoundTripper) http.RoundTripper {
	return func(next http.RoundTripper) http.RoundTripper { return Transport{Next: next, System: To(system)} }
}

// To is a Transport.System for a client that talks to one system.
func To(system string) func(*http.Request) string {
	return func(*http.Request) string { return system }
}

// RoundTrip implements http.RoundTripper.
func (t Transport) RoundTrip(r *http.Request) (*http.Response, error) {
	next := t.Next
	if next == nil {
		next = http.DefaultTransport
	}
	system, start := t.System(r), time.Now()
	resp, err := next.RoundTrip(r)
	// shortcut: op is the HTTP method, because paths hold ids and names; name the operations when a dashboard needs them apart.
	externalDuration.WithLabelValues(system, strings.ToLower(r.Method)).Observe(time.Since(start).Seconds())
	if err != nil || resp.StatusCode >= 500 {
		externalErrors.WithLabelValues(system).Inc()
	}
	return resp, err
}

// Answered counts a request that an external system sent to Iglu, with the
// status Iglu answered.
func Answered(system, method string, status int, took time.Duration) {
	externalDuration.WithLabelValues(system, strings.ToLower(method)).Observe(took.Seconds())
	if status >= 500 {
		externalErrors.WithLabelValues(system).Inc()
	}
}

// CloseIdleConnections passes on http.Client's call of the same name.
func (t Transport) CloseIdleConnections() {
	if c, ok := t.Next.(interface{ CloseIdleConnections() }); ok {
		c.CloseIdleConnections()
	}
}

// Sum is the sum of a collector's counters and gauges, plus the number of
// observations in its histograms, over the series whose labels include
// every name=value pair in labels. The live console reads the egress
// denials from it (spec §19.5).
func Sum(c prometheus.Collector, labels ...string) float64 {
	ch := make(chan prometheus.Metric)
	go func() { c.Collect(ch); close(ch) }()
	var total float64
series:
	for m := range ch {
		var out dto.Metric
		if m.Write(&out) != nil {
			continue // only a broken collector fails, and none of ours is
		}
		for i := 0; i+1 < len(labels); i += 2 {
			found := false
			for _, l := range out.GetLabel() {
				found = found || l.GetName() == labels[i] && l.GetValue() == labels[i+1]
			}
			if !found {
				continue series
			}
		}
		total += out.GetCounter().GetValue() + out.GetGauge().GetValue() + float64(out.GetHistogram().GetSampleCount())
	}
	return total
}

// External returns, per external system, the requests Iglu sent it and how
// many failed, counted since the process started. The status page works
// error rates out from it (spec §19.6).
func External() (errors, requests map[string]float64) {
	errors, requests = map[string]float64{}, map[string]float64{}
	for _, system := range []string{Entra, OIDC, Graph, GitHub, AzureDevOps, Proxmox, KeyVault, Vault} {
		errors[system] = Sum(externalErrors, "system", system)
		requests[system] = Sum(externalDuration, "system", system)
	}
	return errors, requests
}
