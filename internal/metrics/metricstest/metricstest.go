// Package metricstest reads metrics in tests.
package metricstest

import (
	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
)

// Total is the sum of a collector's counters and gauges, plus the number of
// observations in its histograms, over the series whose labels include
// every name=value pair in labels. Metrics are shared by the whole test
// binary, so compare a Total before and after, not with a fixed number.
func Total(c prometheus.Collector, labels ...string) float64 {
	ch := make(chan prometheus.Metric)
	go func() { c.Collect(ch); close(ch) }()
	var total float64
series:
	for m := range ch {
		var out dto.Metric
		if err := m.Write(&out); err != nil {
			panic(err)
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
