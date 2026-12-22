package hostd

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/hostapi"
)

func TestConntrackFlushEndsTheIgloosFlowsToTheTarget(t *testing.T) {
	for name, c := range map[string]struct {
		flows hostapi.Flows
		want  string
	}{
		"one service": {hostapi.Flows{Igloo: "10.77.0.23", Target: "10.20.1.5", Protocol: "tcp", Port: 1433},
			"conntrack -D -f ipv4 -s 10.77.0.23 -d 10.20.1.5 -p tcp --dport 1433"},
		"every flow of an igloo": {hostapi.Flows{Igloo: "10.77.0.23"},
			"conntrack -D -f ipv4 -s 10.77.0.23"},
		"every flow to a target": {hostapi.Flows{Igloo: "10.77.0.23", Target: "10.20.1.5"},
			"conntrack -D -f ipv4 -s 10.77.0.23 -d 10.20.1.5"},
		"ipv6": {hostapi.Flows{Igloo: "fd00:77::23", Target: "fd00:20::5", Protocol: "udp", Port: 53},
			"conntrack -D -f ipv6 -s fd00:77::23 -d fd00:20::5 -p udp --dport 53"},
	} {
		s, r := mounting(t)
		if rec := post(t, s.Handler(), "conntrack_flush", c.flows); rec.Code != http.StatusNoContent {
			t.Fatalf("%s: %d %s", name, rec.Code, rec.Body)
		}
		if len(r.cmds) != 1 || strings.Join(r.cmds[0], " ") != c.want {
			t.Errorf("%s: ran %q", name, r.cmds)
		}
	}
}

func TestConntrackFlushWithNothingToEndIsFine(t *testing.T) {
	s, r := mounting(t)
	// What conntrack 1.4.8 does when no entry matches: exit 1 and this line.
	r.fail = errors.New("exit status 1: conntrack v1.4.8 (conntrack-tools): 0 flow entries have been deleted.")
	if rec := post(t, s.Handler(), "conntrack_flush", hostapi.Flows{Igloo: "10.77.0.23", Target: "10.20.1.5"}); rec.Code != http.StatusNoContent {
		t.Errorf("%d %s", rec.Code, rec.Body)
	}
	r.fail = errors.New("exit status 1: conntrack v1.4.8 (conntrack-tools): Operation failed: Permission denied")
	if rec := post(t, s.Handler(), "conntrack_flush", hostapi.Flows{Igloo: "10.77.0.23", Target: "10.20.1.5"}); rec.Code != http.StatusBadGateway {
		t.Errorf("a real failure: %d %s", rec.Code, rec.Body)
	}
}

func TestConntrackFlushRefusesWhatIsNotOneIglooAndOneTarget(t *testing.T) {
	ok := hostapi.Flows{Igloo: "10.77.0.23", Target: "10.20.1.5", Protocol: "tcp", Port: 1433}
	for name, change := range map[string]func(*hostapi.Flows){
		"a host name":            func(f *hostapi.Flows) { f.Target = "sql1.firm" },
		"a network":              func(f *hostapi.Flows) { f.Target = "10.20.0.0/16" },
		"no igloo":               func(f *hostapi.Flows) { f.Igloo = "" },
		"an unspecified address": func(f *hostapi.Flows) { f.Igloo = "0.0.0.0" },
		"mixed families":         func(f *hostapi.Flows) { f.Target = "fd00::5" },
		"an unknown protocol":    func(f *hostapi.Flows) { f.Protocol = "icmp" },
		"a port without one":     func(f *hostapi.Flows) { f.Protocol = "" },
		"a port with no target":  func(f *hostapi.Flows) { f.Target = "" },
		"a port out of range":    func(f *hostapi.Flows) { f.Port = 70000 },
		"an option in the ip":    func(f *hostapi.Flows) { f.Igloo = "-F" },
	} {
		s, r := mounting(t)
		f := ok
		change(&f)
		if rec := post(t, s.Handler(), "conntrack_flush", f); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
		if len(r.cmds) != 0 {
			t.Errorf("%s: ran %q", name, r.cmds)
		}
	}
}
