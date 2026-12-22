package hostd

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/hostapi"
)

func TestSetDockerChangesOnlyAnIgloosFeatureFlags(t *testing.T) {
	const igloo = "arch: amd64\ntags: iglu;iglu-abc;owner-1234\nunprivileged: 1\n"
	for name, c := range map[string]struct {
		config string
		on     bool
		status int
		ran    string // the pct set, if any
	}{
		"on":                  {igloo + "features: nesting=1\n", true, http.StatusNoContent, "pct set 101 --features nesting=1,keyctl=1"},
		"already on":          {igloo + "features: keyctl=1,nesting=1\n", true, http.StatusNoContent, ""},
		"off":                 {igloo + "features: nesting=1,keyctl=1\n", false, http.StatusNoContent, "pct set 101 --delete features"},
		"already off":         {igloo, false, http.StatusNoContent, ""},
		"another guest":       {"tags: igluish\nunprivileged: 1\n", true, http.StatusConflict, ""},
		"a privileged igloo":  {"tags: iglu\n", true, http.StatusConflict, ""},
		"flags off elsewhere": {"unprivileged: 1\nfeatures: keyctl=1\n", false, http.StatusNoContent, "pct set 101 --delete features"},
	} {
		s, r := mounting(t)
		s.Output = func(context.Context, string, ...string) ([]byte, error) { return []byte(c.config), nil }
		if rec := post(t, s.Handler(), "set_docker", hostapi.Docker{VMID: 101, On: c.on}); rec.Code != c.status {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
		ran := ""
		for _, cmd := range r.cmds {
			ran += strings.Join(cmd, " ")
		}
		if ran != c.ran {
			t.Errorf("%s: ran %q, want %q", name, ran, c.ran)
		}
	}
	s, _ := mounting(t)
	if rec := post(t, s.Handler(), "set_docker", hostapi.Docker{VMID: 7, On: true}); rec.Code != http.StatusBadRequest {
		t.Errorf("vmid 7: %d", rec.Code)
	}
}
