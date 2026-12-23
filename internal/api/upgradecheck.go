package api

import (
	"context"

	"github.com/mchrisgm/iglu-code/internal/release"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/upgrade"
)

// GetUpgradeCheck shows what runs, what the next release changes and how the
// last upgrades went (spec §15.4).
func (s *Server) GetUpgradeCheck(ctx context.Context, _ GetUpgradeCheckRequestObject) (GetUpgradeCheckResponseObject, error) {
	now, err := upgrade.Check(ctx, s.export.Pool, Version())
	if err != nil {
		return nil, err
	}
	out := GetUpgradeCheck200JSONResponse{Version: now.Version, Servers: []UpgradeServer{}, Templates: upgradeTemplates(now), Nodes: []UpgradeNode{}, Upgrades: []ServerUpgrade{}}
	for _, v := range now.Servers {
		out.Servers = append(out.Servers, UpgradeServer(v))
	}
	for _, n := range now.Nodes {
		out.Nodes = append(out.Nodes, UpgradeNode{Node: n.Node, Hostd: n.Hostd})
	}
	saved, err := upgrade.Saved(ctx, s.export.Pool)
	if err != nil {
		return nil, err
	}
	if saved != nil && release.Newer(saved.Version, now.Version) {
		next := upgradeReport(*saved)
		out.Next = &next
	}
	past, err := store.New(s.export.Pool).Upgrades(ctx)
	if err != nil {
		return nil, err
	}
	for _, u := range past {
		o := ServerUpgrade{Host: u.Host, From: u.FromVersion, Version: u.Version, State: ServerUpgradeState(u.State), Detail: u.Detail, StartedAt: u.StartedAt.Time}
		if u.EndedAt.Valid {
			o.EndedAt = &u.EndedAt.Time
		}
		out.Upgrades = append(out.Upgrades, o)
	}
	return out, nil
}

func upgradeReport(r upgrade.Report) UpgradeReport {
	out := UpgradeReport{Version: r.Version, CheckedAt: r.CheckedAt, Problems: r.Problems, Templates: upgradeTemplates(r),
		Notes: []UpgradeNote{}, Steps: []UpgradeStep{}, Migrations: []UpgradeMigration{}, Agents: []AgentInUse{}}
	for _, n := range r.Notes {
		out.Notes = append(out.Notes, UpgradeNote{Version: n.Version, Title: n.Title, Body: n.Body})
	}
	for _, s := range r.Steps {
		out.Steps = append(out.Steps, UpgradeStep{Step: s.Step, Version: s.Version})
	}
	for _, m := range r.Migrations {
		out.Migrations = append(out.Migrations, UpgradeMigration{Name: m.Name, Needs: m.Needs})
	}
	for _, a := range r.Agents {
		out.Agents = append(out.Agents, AgentInUse{Version: a.Version, Protocol: a.Protocol, Supported: a.Supported, Igloos: a.Igloos})
	}
	return out
}

func upgradeTemplates(r upgrade.Report) []UpgradeTemplate {
	out := []UpgradeTemplate{}
	for _, t := range r.Templates {
		out = append(out, UpgradeTemplate{Id: t.ID, Version: t.Version, Agent: t.Agent, Supported: t.Supported})
	}
	return out
}
