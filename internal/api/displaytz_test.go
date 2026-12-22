package api

import (
	"encoding/json"
	"net/http"
	"testing"
)

// The web shows dates in the firm's zone (spec §29 Design), so it is told it.
func TestMeNamesTheDisplayTimeZone(t *testing.T) {
	s, _ := authServer(t)
	alice := signIn(t, s, "microsoft", "alice")
	if err := s.settings.Set(t.Context(), "system.display_tz", json.RawMessage(`"Europe/London"`)); err != nil {
		t.Fatal(err)
	}
	me := decode[Me](t, call(s, http.MethodGet, "/api/me", alice))
	if me.DisplayTz == nil || *me.DisplayTz != "Europe/London" {
		t.Errorf("display_tz = %v", me.DisplayTz)
	}
}
