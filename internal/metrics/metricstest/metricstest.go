// Package metricstest reads metrics in tests.
package metricstest

import (
	"github.com/prometheus/client_golang/prometheus"

	"github.com/mchrisgm/iglu-code/internal/metrics"
)

// Total is metrics.Sum. Metrics are shared by the whole test binary, so
// compare a Total before and after, not with a fixed number.
func Total(c prometheus.Collector, labels ...string) float64 {
	return metrics.Sum(c, labels...)
}
