package metrics

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
)

// pending are metrics the shipped dashboard and alerts already use whose
// feature is later in the build order (STATUS.md names the row).
var pending = map[string]string{
	"iglu_capacity_committed_ratio": "row 11, capacity and admission control",
	"iglu_host_usage_ratio":         "row 11, capacity and admission control",
}

// The Grafana dashboard and the alert rules (spec §19.4) must name only
// metrics Iglu publishes, or a typo would leave a panel empty and an alert
// silent for ever.
func TestDeployFilesNamePublishedMetrics(t *testing.T) {
	published := map[string]bool{}
	descs := make(chan *prometheus.Desc, 64)
	go func() {
		stateCollector{}.Describe(descs)
		for _, c := range events() {
			c.Describe(descs)
		}
		close(descs)
	}()
	fqName := regexp.MustCompile(`fqName: "([a-z_]+)"`)
	for d := range descs {
		published[fqName.FindStringSubmatch(d.String())[1]] = true
	}

	name := regexp.MustCompile(`\biglu_[a-z_]+`)
	for _, file := range []string{"../../deploy/grafana/iglu-dashboard.json", "../../deploy/prometheus/alerts.yml"} {
		raw, err := os.ReadFile(file) //nolint:gosec // G304: a fixed list of repository files
		if err != nil {
			t.Fatal(err)
		}
		used := 0
		for _, n := range name.FindAllString(string(raw), -1) {
			base := strings.TrimSuffix(strings.TrimSuffix(strings.TrimSuffix(n, "_bucket"), "_count"), "_sum")
			if !published[base] && pending[base] == "" {
				t.Errorf("%s names %s, which Iglu does not publish", file, n)
			}
			used++
		}
		if used == 0 {
			t.Errorf("%s names no Iglu metric", file)
		}
	}
}
