package api

import (
	"context"
	"runtime/debug"
	"slices"
	"strings"
	"time"

	"github.com/mchrisgm/iglu-code/internal/workers"
)

// GetSystemStatus shows what /readyz checks, with causes, plus versions and
// the background workers (spec §19.1). Needs system.read.
func (s *Server) GetSystemStatus(ctx context.Context, _ GetSystemStatusRequestObject) (GetSystemStatusResponseObject, error) {
	out := GetSystemStatus200JSONResponse{Version: version(), Checks: []SystemCheck{}, Workers: []SystemWorker{},
		Agents: []AgentVersion{}, Templates: []TemplateCodeServer{}}
	for name, err := range s.runChecks(ctx) {
		c := SystemCheck{Name: name, Ok: err == nil}
		if err != nil {
			c.Error = err.Error() // admins only: /readyz never says why
		}
		out.Checks = append(out.Checks, c)
	}
	slices.SortFunc(out.Checks, func(a, b SystemCheck) int { return strings.Compare(a.Name, b.Name) })
	now := time.Now()
	for _, w := range s.workers.List() {
		o := SystemWorker{Name: w.Name, Error: w.Error, Alive: w.Connected || !w.Listening && !w.BeatAt.IsZero() && now.Sub(w.BeatAt) <= workers.Silence}
		if !w.BeatAt.IsZero() {
			o.BeatAt = &w.BeatAt
		}
		if !w.OkAt.IsZero() {
			o.OkAt = &w.OkAt
		}
		out.Workers = append(out.Workers, o)
	}
	if s.igloos != nil {
		agents, templates, err := s.igloos.Versions(ctx)
		if err != nil {
			return nil, err
		}
		for _, a := range agents {
			out.Agents = append(out.Agents, AgentVersion{Version: a.AgentVersion, Igloos: int(a.Igloos)})
		}
		for _, t := range templates {
			out.Templates = append(out.Templates, TemplateCodeServer{Id: t.ID, Version: t.Version, CodeServer: t.CodeServer})
		}
	}
	return out, nil
}

// version is Iglu's version as the Go toolchain stamped it: the module
// version, or the commit for a build from a checkout.
func version() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "unknown"
	}
	v := info.Main.Version
	for _, s := range info.Settings {
		if s.Key == "vcs.revision" && (v == "" || v == "(devel)") && len(s.Value) >= 12 {
			v = "commit " + s.Value[:12]
		}
	}
	return v
}
