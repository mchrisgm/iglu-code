package api

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"time"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/capacity"
	"github.com/mchrisgm/iglu-code/internal/store"
)

var nodeLabel = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

// ListClusterNodes is Admin → Cluster (spec §15.3).
func (s *Server) ListClusterNodes(ctx context.Context, _ ListClusterNodesRequestObject) (ListClusterNodesResponseObject, error) {
	session, _ := currentSession(ctx)
	out := ListClusterNodes200JSONResponse{Nodes: []ClusterNode{}}
	if s.roles != nil {
		held, err := s.roles.Effective(ctx, session.UserID, true)
		if err != nil {
			return nil, err
		}
		out.CanManage, _, _ = held.Reach("cluster.manage")
	}
	if s.capacity == nil {
		return out, nil
	}
	rows, err := s.capacity.Nodes(ctx, time.Now())
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		out.Nodes = append(out.Nodes, clusterNode(r))
	}
	return out, nil
}

// ChangeClusterNode sets a node's labels and GPU count (spec §15.3).
func (s *Server) ChangeClusterNode(ctx context.Context, request ChangeClusterNodeRequestObject) (ChangeClusterNodeResponseObject, error) {
	b := request.Body
	bad := func(msg string) (ChangeClusterNodeResponseObject, error) {
		return refusedAnswer(refused{status: http.StatusBadRequest, body: Error{Error: "bad_request", Message: msg}})
	}
	if b == nil || b.Gpus < 0 || b.Gpus > 64 {
		return bad("Send the labels and a GPU count from 0 to 64.")
	}
	if len(b.Labels) > 20 {
		return bad("A node has at most 20 labels.")
	}
	labels := []string{}
	seen := map[string]bool{}
	for _, l := range b.Labels {
		if !nodeLabel.MatchString(l) {
			return bad("Labels are lowercase letters, digits and dashes, up to 32 characters: " + l)
		}
		if !seen[l] {
			seen[l] = true
			labels = append(labels, l)
		}
	}
	if s.capacity == nil {
		return refusedAnswer(noNode)
	}
	err := s.capacity.SetLabels(ctx, request.Node, labels, b.Gpus)
	if errors.Is(err, capacity.ErrNoNode) {
		return refusedAnswer(noNode)
	} else if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "cluster.node.change", TargetType: "node", TargetID: request.Node, Outcome: audit.Success,
		Details: map[string]any{"labels": labels, "gpus": b.Gpus}})
	rows, err := s.capacity.Nodes(ctx, time.Now())
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		if r.Node == request.Node {
			return ChangeClusterNode200JSONResponse(clusterNode(r)), nil
		}
	}
	return refusedAnswer(noNode)
}

var noNode = refused{status: http.StatusNotFound, body: Error{Error: "not_found", Message: "Iglu has not seen that node in the cluster."}}

func clusterNode(r store.ClusterNodesRow) ClusterNode {
	n := ClusterNode{Name: r.Node, State: ClusterNodeState(r.State), StateReason: r.StateReason, Labels: r.Labels, Cores: int(r.Cores),
		MemoryMb: r.MemoryMb, StorageGb: r.StorageGb, StorageUsedGb: r.StorageUsedGb, Gpus: int(r.Gpus), StorageIds: r.StorageIds,
		Igloos: int(r.Igloos), Running: int(r.Running), CoresCommitted: int(r.CoresCommitted), MemoryCommittedMb: r.MemoryCommittedMb}
	if r.LastSeen.Valid {
		n.LastSeen = &r.LastSeen.Time
	}
	if r.StateAt.Valid {
		n.StateAt = &r.StateAt.Time
	}
	if n.Labels == nil {
		n.Labels = []string{}
	}
	if n.StorageIds == nil {
		n.StorageIds = []string{}
	}
	return n
}

func (a answer) VisitChangeClusterNodeResponse(w http.ResponseWriter) error { return a.write(w) }
