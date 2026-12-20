package api

import (
	"context"
)

// GetIglooDiskUsage says how much of a running igloo's disk its work
// folder's largest folders take (spec §19.3). Open to whoever may see the
// igloo.
func (s *Server) GetIglooDiskUsage(ctx context.Context, request GetIglooDiskUsageRequestObject) (GetIglooDiskUsageResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return GetIglooDiskUsage401JSONResponse{unauthenticated}, nil
	}
	ig, see, _, err := s.iglooFor(ctx, session, request.Id.String(), "igloos.control")
	if err != nil {
		return nil, err
	}
	if !see {
		return GetIglooDiskUsage404JSONResponse(noIgloo.body), nil
	}
	usage, at, checked := s.igloos.DiskUsage(ctx, ig)
	out := GetIglooDiskUsage200JSONResponse{Checked: checked, Path: usage.Path, Folders: []FolderUsage{},
		RestBytes: int64(usage.Rest), Complete: usage.Complete} //nolint:gosec // no disk holds 2^63 bytes
	if checked {
		out.MeasuredAt = &at
	}
	for _, f := range usage.Folders {
		out.Folders = append(out.Folders, FolderUsage{Name: f.Name, Bytes: int64(f.Bytes)}) //nolint:gosec // as above
	}
	return out, nil
}
