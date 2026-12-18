package api

import "context"

// ListIglooOrphans lists containers tagged iglu that no igloo owns (spec §12.1).
func (s *Server) ListIglooOrphans(ctx context.Context, _ ListIglooOrphansRequestObject) (ListIglooOrphansResponseObject, error) {
	out := ListIglooOrphans200JSONResponse{Orphans: []IglooOrphan{}}
	if s.igloos == nil {
		return out, nil
	}
	got, err := s.igloos.Orphans(ctx)
	if err != nil {
		return nil, err
	}
	for _, o := range got {
		out.Orphans = append(out.Orphans, IglooOrphan{Vmid: o.VMID, Node: o.Node, Name: o.Name, Tags: o.Tags, FirstSeen: o.FirstSeen, LastSeen: o.LastSeen})
	}
	return out, nil
}
