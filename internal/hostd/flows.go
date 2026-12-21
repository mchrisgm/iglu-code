package hostd

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"

	"github.com/mchrisgm/iglu-code/internal/hostapi"
)

// The gateway's counted sets (deploy/igloo-gateway.nft): bytes from igloos
// to data services, bytes back, and new connections, each keyed igloo .
// service . port.
const gatewayTable = "iglu_gateway"

var flowSets = []string{"data_up", "data_down", "data_new"}

// nftList is the part of `nft -j list set` flowCounts reads.
type nftList struct {
	Nftables []struct {
		Set *struct {
			Elem []struct {
				Elem struct {
					Val struct {
						Concat []json.RawMessage `json:"concat"`
					} `json:"val"`
					Counter struct {
						Packets int64 `json:"packets"`
						Bytes   int64 `json:"bytes"`
					} `json:"counter"`
				} `json:"elem"`
			} `json:"elem"`
		} `json:"set"`
	} `json:"nftables"`
}

// flowCounts reads the gateway's per-flow counters for Iglu's data usage
// (spec §8.7). A node without the iglu_gateway table routes no igloos and
// says so.
func (s *Server) flowCounts(w http.ResponseWriter, r *http.Request) {
	type key struct {
		igloo, target string
		port          int
	}
	counts := map[key]*hostapi.FlowCount{}
	var order []key
	out := hostapi.FlowCounts{Gateway: true, Flows: []hostapi.FlowCount{}}
	for _, set := range flowSets {
		raw, err := s.Output(r.Context(), "nft", "-j", "list", "set", "inet", gatewayTable, set)
		if err != nil {
			if strings.Contains(err.Error(), "No such file or directory") {
				out.Gateway = false
				break
			}
			refuse(w, r, http.StatusBadGateway, "the gateway's counters cannot be read: "+err.Error())
			return
		}
		var l nftList
		if err := json.Unmarshal(raw, &l); err != nil {
			refuse(w, r, http.StatusBadGateway, "the gateway's counters cannot be read: "+err.Error())
			return
		}
		for _, n := range l.Nftables {
			if n.Set == nil {
				continue
			}
			for _, e := range n.Set.Elem {
				var k key
				c := e.Elem.Val.Concat
				if len(c) != 3 || json.Unmarshal(c[0], &k.igloo) != nil || json.Unmarshal(c[1], &k.target) != nil || json.Unmarshal(c[2], &k.port) != nil {
					slog.Warn("a gateway counter has an unexpected key", "event", "hostd.flow_key_skipped", "set", set)
					continue
				}
				f, ok := counts[k]
				if !ok {
					f = &hostapi.FlowCount{Igloo: k.igloo, Target: k.target, Port: k.port}
					counts[k] = f
					order = append(order, k)
				}
				switch set {
				case "data_up":
					f.BytesUp = e.Elem.Counter.Bytes
				case "data_down":
					f.BytesDown = e.Elem.Counter.Bytes
				case "data_new":
					f.Connections = e.Elem.Counter.Packets
				}
			}
		}
	}
	if out.Gateway {
		for _, k := range order {
			out.Flows = append(out.Flows, *counts[k])
		}
	}
	done(r, "gateway", out.Gateway, "flows", len(out.Flows))
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}
