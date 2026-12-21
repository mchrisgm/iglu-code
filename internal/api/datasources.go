package api

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/datasources"
)

// ListDataSources lists the data source catalogue (spec §8.1).
func (s *Server) ListDataSources(ctx context.Context, _ ListDataSourcesRequestObject) (ListDataSourcesResponseObject, error) {
	all, err := s.dataSources.List(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]DataSource, len(all))
	for i, d := range all {
		if out[i], err = dataSourceRow(d); err != nil {
			return nil, err
		}
	}
	return ListDataSources200JSONResponse{Sources: out}, nil
}

// GetDataSource returns one source.
func (s *Server) GetDataSource(ctx context.Context, request GetDataSourceRequestObject) (GetDataSourceResponseObject, error) {
	d, err := s.dataSources.Get(ctx, request.Source)
	if ref, ok := dataRefusal(err); ok {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	row, err := dataSourceRow(d)
	return GetDataSource200JSONResponse(row), err
}

// CreateDataSource adds a source.
func (s *Server) CreateDataSource(ctx context.Context, request CreateDataSourceRequestObject) (CreateDataSourceResponseObject, error) {
	draft, err := dataDraft(request.Body)
	if err != nil {
		return nil, err
	}
	d, err := s.dataSources.Create(ctx, request.Body.Slug, draft)
	if ref, ok := dataRefusal(err); ok {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, dataSourceEvent("data_source.create", d))
	row, err := dataSourceRow(d)
	return CreateDataSource201JSONResponse(row), err
}

// ChangeDataSource replaces a source; disabling is a change of `enabled`.
func (s *Server) ChangeDataSource(ctx context.Context, request ChangeDataSourceRequestObject) (ChangeDataSourceResponseObject, error) {
	draft, err := dataDraft(request.Body)
	if err != nil {
		return nil, err
	}
	d, err := s.dataSources.Change(ctx, request.Source, request.Body.Version, draft)
	if ref, ok := dataRefusal(err); ok {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, dataSourceEvent("data_source.change", d))
	row, err := dataSourceRow(d)
	return ChangeDataSource200JSONResponse(row), err
}

// DeleteDataSource removes a source.
func (s *Server) DeleteDataSource(ctx context.Context, request DeleteDataSourceRequestObject) (DeleteDataSourceResponseObject, error) {
	err := s.dataSources.Delete(ctx, request.Source)
	if ref, ok := dataRefusal(err); ok {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "data_source.delete", TargetType: "data_source", TargetID: request.Source, Outcome: audit.Success})
	return DeleteDataSource204Response{}, nil
}

// dataDraft reads a create or change body: the API's JSON is the draft's.
// A source is enabled unless the body says otherwise.
func dataDraft(body any) (datasources.Draft, error) {
	d := datasources.Draft{Enabled: true}
	raw, err := json.Marshal(body)
	if err != nil {
		return d, err
	}
	return d, json.Unmarshal(raw, &d)
}

func dataSourceRow(d datasources.Source) (DataSource, error) {
	var out DataSource
	raw, err := json.Marshal(d)
	if err != nil {
		return out, err
	}
	return out, json.Unmarshal(raw, &out)
}

// dataSourceEvent records a source as it now stands; secret names are not
// secrets.
func dataSourceEvent(action string, d datasources.Source) audit.Event {
	return audit.Event{Action: action, TargetType: "data_source", TargetID: d.Slug, Outcome: audit.Success,
		Details: map[string]any{"name": d.Name, "version": d.Version, "type": d.Type, "environment": d.Environment,
			"classification": d.Classification, "owners": d.Owners, "steward": d.Steward, "config": d.Config, "auth_modes": d.AuthModes,
			"secrets": d.Secrets, "discoverable": d.Discoverable, "owner_can_grant": d.OwnerCanGrant, "enabled": d.Enabled}}
}

var dataRefusals = map[string]int{
	"not_found": http.StatusNotFound, "conflict": http.StatusConflict, "slug_taken": http.StatusConflict,
	"name_taken": http.StatusConflict, "in_use": http.StatusConflict, "invalid": http.StatusUnprocessableEntity,
	"not_allowed": http.StatusForbidden,
}

func dataRefusal(err error) (refused, bool) {
	var p *datasources.Problem
	if !errors.As(err, &p) {
		return refused{}, false
	}
	code := p.Code
	if code == "conflict" {
		code = "stale"
	}
	r := refused{status: dataRefusals[p.Code], body: Error{Error: code, Message: p.Message}}
	if p.Field != "" {
		r.details = map[string]any{"field": p.Field}
	}
	return r, true
}

func (r refused) VisitGetDataSourceResponse(w http.ResponseWriter) error    { return r.write(w) }
func (r refused) VisitCreateDataSourceResponse(w http.ResponseWriter) error { return r.write(w) }
func (r refused) VisitChangeDataSourceResponse(w http.ResponseWriter) error { return r.write(w) }
func (r refused) VisitDeleteDataSourceResponse(w http.ResponseWriter) error { return r.write(w) }

// TestDataSource tries each network target of a source from the gateway path.
func (s *Server) TestDataSource(ctx context.Context, request TestDataSourceRequestObject) (TestDataSourceResponseObject, error) {
	src, err := s.dataSources.Get(ctx, request.Source)
	if isNotFound(err) {
		return noSuchSource, nil
	}
	if err != nil {
		return nil, err
	}
	roots, err := x509.SystemCertPool()
	if err != nil {
		roots = x509.NewCertPool()
	}
	if src.Config.CABundle != "" {
		b, err := s.caBundles.Get(ctx, src.Config.CABundle)
		if err != nil {
			return nil, err
		}
		roots.AppendCertsFromPEM([]byte(b.PEM))
	}
	got := s.dataSources.Prober(roots).Test(ctx, src)
	out := make([]DataSourceProbe, len(got))
	outcome := audit.Success
	for i, p := range got {
		out[i] = DataSourceProbe{Target: p.Target, Ok: p.OK, Check: p.Check, Detail: p.Detail, LatencyMs: int(p.Latency.Milliseconds())}
		if !p.OK {
			outcome = audit.Failure
		}
	}
	s.record(ctx, audit.Event{Action: "data_source.test", TargetType: "data_source", TargetID: src.ID, Outcome: outcome, Details: map[string]any{"results": got}})
	return TestDataSource200JSONResponse{Results: out}, nil
}

func (r refused) VisitTestDataSourceResponse(w http.ResponseWriter) error { return r.write(w) }
