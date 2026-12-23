package api

import (
	"context"
	"log/slog"
	"time"

	"github.com/mchrisgm/iglu-code/internal/proxmox"
)

// GetIglooGraphs gives an igloo's CPU, memory, disk and network over the last
// hour, day or week (spec §19.3). Open to whoever may see the igloo.
func (s *Server) GetIglooGraphs(ctx context.Context, request GetIglooGraphsRequestObject) (GetIglooGraphsResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return GetIglooGraphs401JSONResponse(unauthenticated), nil
	}
	ig, see, _, err := s.iglooFor(ctx, session, request.Id.String(), "igloos.control")
	if err != nil {
		return nil, err
	}
	if !see {
		return GetIglooGraphs404JSONResponse(noIgloo.body), nil
	}
	timeframe := GetIglooGraphsParamsTimeframeHour
	if request.Params.Timeframe != nil {
		timeframe = *request.Params.Timeframe
	}
	if !timeframe.Valid() {
		return GetIglooGraphs400JSONResponse{ErrorJSONResponse{Error: "bad_request", Message: "Choose hour, day or week."}}, nil
	}
	g, err := s.igloos.Graphs(ctx, ig, string(timeframe))
	if err != nil {
		slog.WarnContext(ctx, "igloo statistics unavailable", "event", "igloo.statistics_unavailable", "igloo_id", ig.ID.String(), "error", err.Error())
		return GetIglooGraphs503JSONResponse{Error: "statistics_unavailable", Message: "The igloo's statistics cannot be read right now. Try again in a minute."}, nil
	}
	out := GetIglooGraphs200JSONResponse{Timeframe: IglooGraphsTimeframe(timeframe), StorageOnly: g.StorageOnly, Points: make([]GraphPoint, len(g.Points))}
	for i, p := range g.Points {
		out.Points[i] = graphPoint(p)
	}
	if n := len(g.Points); n > 1 {
		busy, err := s.igloos.GPUGraph(ctx, ig, time.Unix(g.Points[0].Time, 0), int32(g.Points[1].Time-g.Points[0].Time)) //nolint:gosec // hours at most
		if err != nil {
			return nil, err
		}
		for _, b := range busy {
			if i := int(b.Period); i < n {
				out.Points[i].Gpu, out.Points[i].GpuMemory = known(b.Used), known(b.Memory)
			}
		}
	}
	return out, nil
}

// known is v, or nil for the -1 of a figure nobody could give.
func known(v float64) *float64 {
	if v < 0 {
		return nil
	}
	return &v
}

func graphPoint(p proxmox.RRDPoint) GraphPoint {
	return GraphPoint{
		Time: time.Unix(p.Time, 0).UTC(), Cpu: p.CPU, Cores: p.MaxCPU, Memory: p.Mem, MemoryMax: p.MaxMem,
		Disk: p.Disk, DiskMax: p.MaxDisk, NetIn: p.NetIn, NetOut: p.NetOut, DiskRead: p.DiskRead, DiskWrite: p.DiskWrite,
	}
}
