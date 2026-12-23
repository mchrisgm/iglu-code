package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/barriers"
	"github.com/mchrisgm/iglu-code/internal/entitlements"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/registry"
)

// ListGpuOffers is what the dialogs offer of the cluster's GPUs (spec §12.17).
func (s *Server) ListGpuOffers(ctx context.Context, _ ListGpuOffersRequestObject) (ListGpuOffersResponseObject, error) {
	session, _ := currentSession(ctx)
	out := ListGpuOffers200JSONResponse{Offers: []GpuOffer{}}
	if s.igloos == nil {
		return out, nil
	}
	ents, err := s.entitlements.For(ctx, session.UserID)
	if err != nil {
		return nil, err
	}
	offers, err := s.igloos.GPUOffers(ctx)
	if err != nil {
		return nil, err
	}
	var defs []registry.Definition
	for _, d := range registry.All() {
		if strings.HasPrefix(d.Key, "gpu.") {
			defs = append(defs, d)
		}
	}
	for _, o := range offers {
		// The rule a new igloo is held to, so that nothing is offered that is then refused.
		ask := map[string]json.RawMessage{"gpu.max_per_igloo": json.RawMessage("1")}
		if ask["gpu.mode"], err = json.Marshal(o.Mode); err != nil {
			return nil, err
		}
		if ask["gpu.models"], err = json.Marshal([]string{o.Model}); err != nil {
			return nil, err
		}
		_, no, err := entitlements.ValidateSettings(defs, ents, ask)
		if err != nil {
			return nil, err
		}
		if len(no) == 0 {
			out.Offers = append(out.Offers, GpuOffer{Mode: GpuOfferMode(o.Mode), Model: o.Model, Driver: o.Driver, MemoryMb: o.MemoryMB,
				Free: o.Free, Total: o.Total, Most: min(o.Most, entitled[int](ents, "gpu.max_per_igloo"))})
		}
	}
	return out, nil
}

// ListGpus is the cluster's cards in Admin → Cluster (spec §12.17).
func (s *Server) ListGpus(ctx context.Context, _ ListGpusRequestObject) (ListGpusResponseObject, error) {
	all, err := s.gpuCards(ctx)
	return ListGpus200JSONResponse{Gpus: all}, err
}

// ChangeGpu chooses what a card is used for (spec §12.17).
func (s *Server) ChangeGpu(ctx context.Context, request ChangeGpuRequestObject) (ChangeGpuResponseObject, error) {
	if s.igloos == nil || request.Body == nil {
		return refusedAnswer(noGPU)
	}
	session, _ := currentSession(ctx)
	profile := ""
	if p := request.Body.MigProfile; p != nil {
		profile = *p
	}
	id := request.Body.Id.String()
	err := s.igloos.SetGPUMode(ctx, audit.Event{Actor: s.auditActor(ctx, session), RequestID: RequestID(ctx)}, id, string(request.Body.Mode), profile)
	var no *igloos.Refusal
	switch {
	case errors.Is(err, igloos.ErrNoGPU):
		return refusedAnswer(noGPU)
	case errors.As(err, &no):
		status := http.StatusBadRequest
		if no.Code == "gpu_in_use" {
			status = http.StatusConflict
		}
		return refusedAnswer(refused{status: status, body: Error{Error: no.Code, Message: no.Message}})
	case err != nil:
		return nil, err
	}
	all, err := s.gpuCards(ctx)
	if err != nil {
		return nil, err
	}
	for _, g := range all {
		if g.Id == request.Body.Id {
			return ChangeGpu200JSONResponse(g), nil
		}
	}
	return refusedAnswer(noGPU)
}

var noGPU = refused{status: http.StatusNotFound, body: Error{Error: "not_found", Message: "Iglu has not seen that GPU in the cluster."}}

func (a answer) VisitChangeGpuResponse(w http.ResponseWriter) error { return a.write(w) }

// gpuCards lists every card as the caller may see it: who holds one only with
// cluster.manage, and no names across an information barrier.
func (s *Server) gpuCards(ctx context.Context) ([]Gpu, error) {
	out := []Gpu{}
	if s.igloos == nil {
		return out, nil
	}
	session, _ := currentSession(ctx)
	barred, err := s.barredThings(ctx, session)
	if err != nil {
		return nil, err
	}
	manages := false
	if s.roles != nil {
		held, err := s.roles.Effective(ctx, session.UserID, true)
		if err != nil {
			return nil, err
		}
		manages, _, _ = held.Reach("cluster.manage")
	}
	cards, err := s.igloos.GPUCards(ctx)
	if err != nil {
		return nil, err
	}
	for _, c := range cards {
		g := Gpu{Id: c.ID.Bytes, Node: c.Node, PciAddress: c.PciAddress, Model: c.Model, MemoryGb: int(c.MemoryGb), Driver: c.Driver, Mode: GpuUse(c.Mode),
			MigCapable: c.MigCapable, MigProfile: c.MigProfile, MigProfiles: c.MigProfiles, State: GpuState(c.State), StateReason: c.StateReason,
			Places: c.Places, Held: len(c.Holders), Holders: []GpuHolder{}}
		if manages {
			for _, h := range c.Holders {
				if barred(h.OwnerID.String(), barriers.Igloo, h.IglooID.String()) {
					h.Name, h.OwnerName = barrierHidden, barrierHidden
				}
				g.Holders = append(g.Holders, GpuHolder{Id: h.IglooID.Bytes, Name: h.Name, OwnerName: h.OwnerName, Slice: h.Slice})
			}
		}
		out = append(out, g)
	}
	return out, nil
}
