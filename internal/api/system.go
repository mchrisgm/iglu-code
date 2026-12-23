package api

import (
	"context"
	"runtime/debug"
	"slices"
	"strings"
	"time"

	"github.com/mchrisgm/iglu-code/internal/servers"
	"github.com/mchrisgm/iglu-code/internal/workers"
)

// GetSystemStatus shows what /readyz checks, with causes, plus versions and
// the background workers (spec §19.1). Needs system.read.
func (s *Server) GetSystemStatus(ctx context.Context, _ GetSystemStatusRequestObject) (GetSystemStatusResponseObject, error) {
	out := GetSystemStatus200JSONResponse{Version: Version(), Checks: []SystemCheck{}, Workers: []SystemWorker{},
		Agents: []AgentVersion{}, Templates: []TemplateCodeServer{}, Servers: []SystemServer{}, DatabaseRole: SystemStatusDatabaseRoleUnreachable}
	for name, err := range s.runChecks(ctx) {
		if name == "database" {
			out.DatabaseRole = SystemStatusDatabaseRole(databaseRole(err))
		}
		c := SystemCheck{Name: name, Ok: err == nil}
		if err != nil {
			c.Error = err.Error() // admins only: /readyz never says why
		}
		out.Checks = append(out.Checks, c)
	}
	slices.SortFunc(out.Checks, func(a, b SystemCheck) int { return strings.Compare(a.Name, b.Name) })
	now, all := time.Now(), s.workers.List()
	if s.servers != nil {
		all = s.servers.Workers(all)
		found, err := s.servers.List(ctx)
		if err != nil {
			return nil, err
		}
		for _, i := range found {
			out.Servers = append(out.Servers, systemServer(i, now))
		}
	}
	for _, w := range all {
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

// systemServer is one of the servers that share the database (spec §15.3).
func systemServer(i servers.Instance, now time.Time) SystemServer {
	out := SystemServer{Host: i.Host, Version: i.Version, StartedAt: i.StartedAt, SeenAt: i.SeenAt, Here: i.Here, Role: SystemServerRoleStandby, Failing: []string{}}
	switch {
	case i.Lost:
		out.Role = SystemServerRoleLost
		return out // what it last said of its workers no longer holds
	case i.Leads:
		out.Role = SystemServerRoleLeader
	}
	for _, w := range i.Report.Workers {
		if state := w.State(now); state == "failing" || state == "silent" {
			out.Failing = append(out.Failing, w.Name)
		}
	}
	return out
}

// Version is Iglu's version as the Go toolchain stamped it: the module
// version, or the commit for a build from a checkout.
func Version() string {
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
