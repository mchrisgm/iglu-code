package agent

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"
)

// Spec §15.3: with several servers each calls from its own address. An agent
// takes calls from the ones Iglu names, however late they were added, and
// from nobody else.
func TestTheAgentTakesCallsFromEveryServerIgluNames(t *testing.T) {
	const own, second, third, stranger = "10.77.0.2", "10.77.0.4", "10.77.0.5", "10.77.0.99"
	named, asked, down := []string{own}, 0, false
	iglu := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked++
		if down || r.URL.Path != "/internal/servers" || r.Header.Get("Authorization") != "" {
			http.Error(w, "down", http.StatusBadGateway)
			return
		}
		_, _ = fmt.Fprintf(w, `{"addresses":["%s"]}`, strings.Join(named, `","`))
	}))
	defer iglu.Close()
	c := &Callers{Iglu: netip.MustParseAddr(own), Ask: AskServers(iglu.URL, iglu.Client())}
	has := func(a string) bool { return c.Has(netip.MustParseAddr(a)) }
	later := func() { c.asked = time.Now().Add(-askEvery) }

	if !has(own) || !has("::ffff:"+own) || asked != 0 {
		t.Fatalf("Iglu's own address was refused, or asked about %d times", asked)
	}
	if has("127.0.0.1") || asked != 0 {
		t.Fatalf("a call from inside the igloo was taken, or asked about %d times", asked)
	}
	if has(stranger) || has(second) || asked != 1 {
		t.Fatalf("an address Iglu does not name was taken, or asked about %d times in a row", asked)
	}

	named = append(named, second, third)
	later()
	if !has(second) || !has(third) || has(stranger) || asked != 2 {
		t.Fatalf("servers added later: asked %d times", asked)
	}

	// While Iglu does not answer, the servers known stay.
	down = true
	c.Refresh()
	if !has(second) || has(stranger) {
		t.Fatal("the servers were lost while Iglu did not answer")
	}
	// A server that was removed is forgotten.
	down, named = false, []string{own, third}
	c.Refresh()
	if has(second) || !has(third) {
		t.Fatal("a removed server is still taken, or a kept one is not")
	}
}
