package hostd

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/hostapi"
)

func TestSetServicesReplacesTheGatewaysSetInOneTransaction(t *testing.T) {
	s := server(t)
	var ran []string
	s.Run = func(_ context.Context, name string, args ...string) error {
		ran = append(ran, name+" "+strings.Join(args, " "))
		return nil
	}
	rec := post(t, s.Handler(), "set_services", hostapi.Services{Elements: []string{"10.20.1.5", "10.30.0.0/24", "10.30.0.7", "10.20.1.5/32", "10.40.0.9/24"}})
	want := "nft flush set inet iglu_gateway iglu_services ; add element inet iglu_gateway iglu_services { 10.20.1.5 , 10.30.0.0/24 , 10.40.0.0/24 }"
	if rec.Code != http.StatusOK || len(ran) != 1 || ran[0] != want {
		t.Fatalf("set_services: %d %s ran %q", rec.Code, rec.Body, ran)
	}
	ran = nil
	if rec := post(t, s.Handler(), "set_services", hostapi.Services{}); rec.Code != http.StatusOK || len(ran) != 1 || ran[0] != "nft flush set inet iglu_gateway iglu_services" {
		t.Errorf("an empty list: %d %q", rec.Code, ran)
	}
}

func TestSetServicesRefusesAnythingButAddresses(t *testing.T) {
	s := server(t)
	s.Run = func(context.Context, string, ...string) error { t.Error("nft ran"); return nil }
	for _, bad := range []string{"", "db.firm.example", "10.0.0.1 }; flush ruleset", "10.0.0.1\nflush ruleset", "10.0.0.1-10.0.0.9", "@other",
		"0.0.0.0/0", "10.0.0.0/4", "0.0.0.0", "127.0.0.1", "169.254.169.254", "224.0.0.1", "fd00::1", "::ffff:10.0.0.1"} {
		if rec := post(t, s.Handler(), "set_services", hostapi.Services{Elements: []string{"10.20.1.5", bad}}); rec.Code != http.StatusBadRequest {
			t.Errorf("%q: %d", bad, rec.Code)
		}
	}
}

func TestSetServicesOnANodeThatIsNotTheGateway(t *testing.T) {
	s := server(t)
	s.Run = func(context.Context, string, ...string) error {
		return errors.New("exit status 1: Error: No such file or directory")
	}
	rec := post(t, s.Handler(), "set_services", hostapi.Services{Elements: []string{"10.20.1.5"}})
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"gateway":false}` {
		t.Errorf("%d %s", rec.Code, rec.Body)
	}
}
