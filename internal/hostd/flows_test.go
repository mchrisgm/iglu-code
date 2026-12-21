package hostd

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/hostapi"
)

// nftSet is `nft -j list set` output for a counted set, as nft 1.0.9 prints it.
func nftSet(name string, elems string) string {
	return `{"nftables": [{"metainfo": {"version": "1.0.9", "json_schema_version": 1}}, {"set": {"family": "inet", "name": "` + name +
		`", "table": "iglu_gateway", "type": ["ipv4_addr", "ipv4_addr", "inet_service"], "flags": ["timeout", "dynamic"], "timeout": 10800, "elem": [` +
		elems + `], "stmt": [{"counter": null}]}}]}`
}

func elem(igloo, target string, port, packets, bytes int) string {
	b, _ := json.Marshal(map[string]any{"elem": map[string]any{"val": map[string]any{"concat": []any{igloo, target, port}}, "expires": 10790,
		"counter": map[string]any{"packets": packets, "bytes": bytes}}})
	return string(b)
}

func TestFlowCountsJoinsTheGatewaysThreeSets(t *testing.T) {
	s := server(t)
	sets := map[string]string{
		"data_up":   nftSet("data_up", elem("10.77.0.23", "10.20.1.5", 1433, 40, 5200)+","+elem("10.77.0.24", "10.20.1.9", 5432, 3, 300)),
		"data_down": nftSet("data_down", elem("10.77.0.23", "10.20.1.5", 1433, 90, 880000)),
		"data_new":  nftSet("data_new", elem("10.77.0.23", "10.20.1.5", 1433, 2, 120)),
	}
	s.Output = func(_ context.Context, name string, args ...string) ([]byte, error) {
		if name != "nft" || len(args) != 6 || args[0] != "-j" || args[3] != "inet" || args[4] != "iglu_gateway" {
			t.Fatalf("ran %s %v", name, args)
		}
		return []byte(sets[args[5]]), nil
	}
	rec := post(t, s.Handler(), "flow_counts", struct{}{})
	var got hostapi.FlowCounts
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &got) != nil {
		t.Fatalf("flow_counts: %d %s", rec.Code, rec.Body)
	}
	want := []hostapi.FlowCount{
		{Igloo: "10.77.0.23", Target: "10.20.1.5", Port: 1433, Connections: 2, BytesUp: 5200, BytesDown: 880000},
		{Igloo: "10.77.0.24", Target: "10.20.1.9", Port: 5432, BytesUp: 300},
	}
	if !got.Gateway || len(got.Flows) != 2 || got.Flows[0] != want[0] || got.Flows[1] != want[1] {
		t.Errorf("got %+v", got)
	}
}

func TestANodeThatIsNotTheGatewayCountsNothing(t *testing.T) {
	s := server(t)
	s.Output = func(context.Context, string, ...string) ([]byte, error) {
		return nil, errors.New("exit status 1: Error: No such file or directory")
	}
	rec := post(t, s.Handler(), "flow_counts", struct{}{})
	if rec.Code != http.StatusOK || rec.Body.String() != "{\"gateway\":false,\"flows\":[]}\n" {
		t.Errorf("not a gateway: %d %s", rec.Code, rec.Body)
	}
}
