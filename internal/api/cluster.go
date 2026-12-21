package api

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/capacity"
	"github.com/mchrisgm/iglu-code/internal/igloos"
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
	n, err := s.clusterNode(ctx, request.Node)
	if err != nil || n == nil {
		return refusedAnswer(noNode)
	}
	return ChangeClusterNode200JSONResponse(*n), err
}

// DrainClusterNode starts moving every igloo off a node (spec §15.3).
func (s *Server) DrainClusterNode(ctx context.Context, request DrainClusterNodeRequestObject) (DrainClusterNodeResponseObject, error) {
	session, _ := currentSession(ctx)
	b := request.Body
	if b == nil || strings.TrimSpace(b.Reason) == "" || len(b.Reason) > 500 {
		return refusedAnswer(refused{status: http.StatusBadRequest, body: Error{Error: "bad_request", Message: "Say why the node is drained, in up to 500 characters."}})
	}
	if time.Since(session.AuthenticatedAt) > s.stepUpWindow() {
		return refusedAnswer(stepUpRequired)
	}
	if s.capacity == nil || s.igloos == nil {
		return refusedAnswer(noNode)
	}
	n, err := s.clusterNode(ctx, request.Node)
	if err != nil || n == nil {
		return refusedAnswer(noNode)
	}
	if n.State != ClusterNodeStateActive && n.State != ClusterNodeStateDraining {
		return refusedAnswer(refused{status: http.StatusConflict, body: Error{Error: "node_" + string(n.State), Message: "Only an active node can be drained; this one is " + string(n.State) + "."}})
	}
	urgent := b.Urgent != nil && *b.Urgent
	at := time.Now().Add(igloos.DrainNotice)
	if urgent {
		at = time.Now()
	}
	if at, err = s.capacity.Drain(ctx, request.Node, strings.TrimSpace(b.Reason), at); errors.Is(err, capacity.ErrNoNode) {
		return refusedAnswer(noNode)
	} else if err != nil {
		return nil, err
	}
	if err := s.igloos.WarnDrain(ctx, request.Node, at); err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "cluster.node.drain", TargetType: "node", TargetID: request.Node, Outcome: audit.Success,
		Details: map[string]any{"reason": strings.TrimSpace(b.Reason), "urgent": urgent, "drain_at": at}})
	if n, err = s.clusterNode(ctx, request.Node); err != nil || n == nil {
		return refusedAnswer(noNode)
	}
	return DrainClusterNode200JSONResponse(*n), nil
}

// ReturnClusterNode puts a drained node back in service (spec §15.3).
func (s *Server) ReturnClusterNode(ctx context.Context, request ReturnClusterNodeRequestObject) (ReturnClusterNodeResponseObject, error) {
	session, _ := currentSession(ctx)
	if time.Since(session.AuthenticatedAt) > s.stepUpWindow() {
		return refusedAnswer(stepUpRequired)
	}
	if s.capacity == nil {
		return refusedAnswer(noNode)
	}
	err := s.capacity.Return(ctx, request.Node)
	if errors.Is(err, capacity.ErrNoNode) {
		return refusedAnswer(refused{status: http.StatusConflict, body: Error{Error: "not_drained", Message: "That node is not draining or in maintenance."}})
	} else if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "cluster.node.return", TargetType: "node", TargetID: request.Node, Outcome: audit.Success})
	n, err := s.clusterNode(ctx, request.Node)
	if err != nil || n == nil {
		return refusedAnswer(noNode)
	}
	return ReturnClusterNode200JSONResponse(*n), nil
}

// clusterNode is one node as Admin → Cluster shows it, or nil.
func (s *Server) clusterNode(ctx context.Context, name string) (*ClusterNode, error) {
	rows, err := s.capacity.Nodes(ctx, time.Now())
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		if r.Node == name {
			n := clusterNode(r)
			return &n, nil
		}
	}
	return nil, nil
}

var noNode = refused{status: http.StatusNotFound, body: Error{Error: "not_found", Message: "Iglu has not seen that node in the cluster."}}

func clusterNode(r store.ClusterNodesRow) ClusterNode {
	n := ClusterNode{Name: r.Node, State: ClusterNodeState(r.State), StateReason: r.StateReason, Labels: r.Labels, Cores: int(r.Cores),
		MemoryMb: r.MemoryMb, StorageGb: r.StorageGb, StorageUsedGb: r.StorageUsedGb, Gpus: int(r.Gpus), StorageIds: r.StorageIds,
		Igloos: int(r.Igloos), Running: int(r.Running), CoresCommitted: int(r.CoresCommitted), MemoryCommittedMb: r.MemoryCommittedMb,
		ToMove: int(r.ToMove), DrainNote: r.DrainNote}
	if r.DrainAt.Valid {
		n.DrainAt = &r.DrainAt.Time
	}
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
func (a answer) VisitDrainClusterNodeResponse(w http.ResponseWriter) error  { return a.write(w) }
func (a answer) VisitReturnClusterNodeResponse(w http.ResponseWriter) error { return a.write(w) }
