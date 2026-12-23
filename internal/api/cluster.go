package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/barriers"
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
		out.Nodes = append(out.Nodes, s.clusterNodeOf(r))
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
			n := s.clusterNodeOf(r)
			return &n, nil
		}
	}
	return nil, nil
}

var noNode = refused{status: http.StatusNotFound, body: Error{Error: "not_found", Message: "Iglu has not seen that node in the cluster."}}

func (s *Server) clusterNodeOf(r store.ClusterNodesRow) ClusterNode {
	n := ClusterNode{Name: r.Node, State: ClusterNodeState(r.State), StateReason: r.StateReason, Labels: r.Labels, Cores: int(r.Cores),
		MemoryMb: r.MemoryMb, StorageGb: r.StorageGb, StorageUsedGb: r.StorageUsedGb, Gpus: int(r.Gpus), StorageIds: r.StorageIds,
		Igloos: int(r.Igloos), Running: int(r.Running), CoresCommitted: int(r.CoresCommitted), MemoryCommittedMb: r.MemoryCommittedMb,
		ToMove: int(r.ToMove), DrainNote: r.DrainNote, Recovering: new(r.RecoverAt.Valid), HostdVersion: r.HostdVersion, HostdError: r.HostdError}
	if s.igloos != nil && r.HostdVersion != "" {
		n.HostdUpdate = s.igloos.Updates.HostdAfter(r.HostdVersion)
	}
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

// ListClusterNodeIgloos lists the igloos on a node (spec §15.3).
func (s *Server) ListClusterNodeIgloos(ctx context.Context, request ListClusterNodeIgloosRequestObject) (ListClusterNodeIgloosResponseObject, error) {
	out := ListClusterNodeIgloos200JSONResponse{Igloos: []NodeIgloo{}}
	if s.igloos == nil {
		return out, nil
	}
	session, _ := currentSession(ctx)
	barred, err := s.barredThings(ctx, session)
	if err != nil {
		return nil, err
	}
	rows, err := s.igloos.OnNode(ctx, request.Node)
	for _, r := range rows {
		if barred(r.OwnerID.String(), barriers.Igloo, r.ID.String()) {
			r.Name, r.OwnerName = barrierHidden, barrierHidden
		}
		out.Igloos = append(out.Igloos, NodeIgloo{Id: r.ID.Bytes, Name: r.Name, OwnerName: r.OwnerName, Status: r.Status})
	}
	return out, err
}

// recoverAsked checks a recovery request: a reason, the powered-off
// confirmation and a recent sign-in.
func (s *Server) recoverAsked(ctx context.Context, b *RecoverRequest) *refused {
	session, _ := currentSession(ctx)
	switch {
	case b == nil || strings.TrimSpace(b.Reason) == "" || len(b.Reason) > 500:
		return &refused{status: http.StatusBadRequest, body: Error{Error: "bad_request", Message: "Say why, in up to 500 characters."}}
	case !b.PoweredOff:
		return &refused{status: http.StatusBadRequest, body: Error{Error: "confirm_powered_off", Message: "Check that the node is powered off first: a node that is only cut off still runs its igloos, and two copies would damage their disks."}}
	case time.Since(session.AuthenticatedAt) > s.stepUpWindow():
		return &stepUpRequired
	}
	return nil
}

// RecoverClusterNode starts recovering a failed node's igloos (spec §15.3).
func (s *Server) RecoverClusterNode(ctx context.Context, request RecoverClusterNodeRequestObject) (RecoverClusterNodeResponseObject, error) {
	if no := s.recoverAsked(ctx, request.Body); no != nil {
		return refusedAnswer(*no)
	}
	if s.capacity == nil || s.igloos == nil {
		return refusedAnswer(noNode)
	}
	n, err := s.clusterNode(ctx, request.Node)
	if err != nil || n == nil {
		return refusedAnswer(noNode)
	}
	if n.State != ClusterNodeStateOffline {
		return refusedAnswer(refused{status: http.StatusConflict, body: Error{Error: "node_online", Message: "Only an offline node's igloos are recovered. Drain a node that is up."}})
	}
	reason := strings.TrimSpace(request.Body.Reason)
	if err := s.capacity.Recover(ctx, request.Node, reason); errors.Is(err, capacity.ErrNoNode) {
		return refusedAnswer(noNode)
	} else if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "cluster.node.recover", TargetType: "node", TargetID: request.Node, Outcome: audit.Success,
		Details: map[string]any{"reason": reason, "powered_off": true}})
	if n, err = s.clusterNode(ctx, request.Node); err != nil || n == nil {
		return refusedAnswer(noNode)
	}
	return RecoverClusterNode200JSONResponse(*n), nil
}

// RecoverIgloo recovers one igloo from a failed node (spec §15.3).
func (s *Server) RecoverIgloo(ctx context.Context, request RecoverIglooRequestObject) (RecoverIglooResponseObject, error) {
	if no := s.recoverAsked(ctx, request.Body); no != nil {
		return refusedAnswer(*no)
	}
	if s.igloos == nil {
		return refusedAnswer(noIgloo)
	}
	session, _ := currentSession(ctx)
	by := audit.Event{Actor: s.auditActor(ctx, session), RequestID: RequestID(ctx),
		Details: map[string]any{"reason": strings.TrimSpace(request.Body.Reason), "powered_off": true}}
	ig, err := s.igloos.RecoverIgloo(ctx, request.Id.String(), by)
	var no *igloos.Refusal
	var busy *igloos.Busy
	switch {
	case errors.As(err, &no):
		return refusedAnswer(refused{status: http.StatusConflict, body: Error{Error: no.Code, Message: no.Message}})
	case errors.As(err, &busy):
		return refusedAnswer(refused{status: http.StatusConflict, body: Error{Error: "busy", Message: "The igloo is " + busy.Status + "; it can be recovered from running, stopped, saved or error."}})
	case errors.Is(err, igloos.ErrNotFound):
		return refusedAnswer(noIgloo)
	case err != nil:
		return nil, err
	}
	body, err := json.Marshal(igloo(ig))
	return answer{http.StatusAccepted, body}, err
}

func (a answer) VisitRecoverClusterNodeResponse(w http.ResponseWriter) error { return a.write(w) }
func (a answer) VisitRecoverIglooResponse(w http.ResponseWriter) error       { return a.write(w) }
