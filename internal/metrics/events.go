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
	// Logins counts sign-in attempts by provider and outcome.
	Logins = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "iglu_logins_total", Help: "Sign-in attempts by provider and outcome (success, denied, failure).",
	}, []string{"provider", "outcome"})
)

func events() []prometheus.Collector {
	return []prometheus.Collector{ProvisionDuration, QueueWait, EgressRequests, egressBytes, ReconcileCorrections,
		ReconcileDuration, externalDuration, externalErrors, Logins, DataCredentialsIssued}
}

// The external systems of spec §19.2.
const (
	Entra       = "entra"
	Graph       = "graph"
	GitHub      = "github"
	AzureDevOps = "ado"
	Proxmox     = "proxmox"
)

// Transport times every request an HTTP client sends to an external system
// and counts the ones that fail: no answer, or a 5xx.
type Transport struct {
	// Next sends the request; nil means http.DefaultTransport.
	Next http.RoundTripper
	// System names the system a request goes to.
	System func(*http.Request) string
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
	for _, system := range []string{Entra, Graph, GitHub, AzureDevOps, Proxmox} {
		errors[system] = Sum(externalErrors, "system", system)
		requests[system] = Sum(externalDuration, "system", system)
	}
	return errors, requests
}
