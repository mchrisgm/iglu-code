package api

import (
	"bytes"
	"context"
	"encoding/csv"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/datasources"
	"github.com/mchrisgm/iglu-code/internal/roles"
)

// GetDataAccessReport is the data access report: every source's holders in
// one list, filtered by owner, classification and environment (spec §8.7).
func (s *Server) GetDataAccessReport(ctx context.Context, request GetDataAccessReportRequestObject) (GetDataAccessReportResponseObject, error) {
	if _, ok := currentSession(ctx); !ok {
		return GetDataAccessReport401JSONResponse{unauthenticated}, nil
	}
	_, held, err := s.actor(ctx)
	if err != nil {
		return nil, err
	}
	if !held.Authorize("data.report.read", roles.Resource{}).Allowed {
		return GetDataAccessReport403JSONResponse{Error: "forbidden", Message: "Denied: the data access report needs data.report.read."}, nil
	}
	p := request.Params
	all, err := s.dataSources.List(ctx)
	if err != nil {
		return nil, err
	}
	srcs := slices.DeleteFunc(all, func(src datasources.Source) bool {
		return p.Owner != nil && !slices.Contains(src.Owners, p.Owner.String()) ||
			p.Classification != nil && src.Classification != *p.Classification ||
			p.Environment != nil && src.Environment != *p.Environment
	})
	holders, err := s.dataHolders(ctx, srcs)
	if err != nil {
		return nil, err
	}
	var owners []string
	for _, src := range srcs {
		owners = append(owners, src.Owners...)
	}
	names, err := s.dataAccess.Names(ctx, owners)
	if err != nil {
		return nil, err
	}
	rows := []DataAccessReportRow{}
	for _, src := range srcs {
		for _, h := range holders[src.Slug] {
			var r DataAccessReportRow
			r.Holder = h
			r.Source.Slug, r.Source.Name, r.Source.Type = src.Slug, src.Name, DataSourceType(src.Type)
			r.Source.Environment, r.Source.Classification = src.Environment, src.Classification
			r.Source.Owners = []PersonRef{}
			for _, o := range src.Owners {
				r.Source.Owners = append(r.Source.Owners, PersonRef{Id: uuidOf(o), Name: names[o]})
			}
			rows = append(rows, r)
		}
	}
	format := "json"
	if p.Format != nil {
		format = string(*p.Format)
	}
	s.record(ctx, audit.Event{Action: "data.report", TargetType: "data_source", Outcome: audit.Success,
		Details: map[string]any{"format": format, "rows": len(rows)}})
	if format != "csv" {
		return GetDataAccessReport200JSONResponse{Body: struct {
			Rows []DataAccessReportRow `json:"rows"`
		}{rows}}, nil
	}
	var buf bytes.Buffer
	if err := dataReportCSV(&buf, rows); err != nil {
		return nil, err
	}
	name := `attachment; filename="data-access-` + time.Now().UTC().Format("2006-01-02") + `.csv"`
	return GetDataAccessReport200TextcsvResponse{Body: &buf, ContentLength: int64(buf.Len()),
		Headers: GetDataAccessReport200ResponseHeaders{ContentDisposition: &name}}, nil
}

var dataReportHeader = []string{"source", "source_name", "type", "environment", "classification", "owners", "person", "mode", "auth_mode",
	"via", "policy", "group", "policy_version", "approved_by", "expires_at", "last_credential_at", "bytes_30d", "igloos"}

// dataReportCSV writes one row per person and way.
func dataReportCSV(buf *bytes.Buffer, rows []DataAccessReportRow) error {
	w := csv.NewWriter(buf)
	if err := w.Write(dataReportHeader); err != nil {
		return err
	}
	names := func(people []PersonRef) string {
		out := make([]string, len(people))
		for i, p := range people {
			out[i] = p.Name
		}
		return strings.Join(out, "; ")
	}
	at := func(t *time.Time) string {
		if t == nil {
			return ""
		}
		return t.UTC().Format(time.RFC3339)
	}
	for _, r := range rows {
		h := r.Holder
		var policy, group, version string
		if h.Rule != nil {
			policy, version = h.Rule.Policy, strconv.Itoa(h.Rule.Version)
			if h.Rule.Group != nil {
				group = *h.Rule.Group
			}
		}
		var bytes string
		if h.Bytes30d != nil {
			bytes = strconv.FormatInt(*h.Bytes30d, 10)
		}
		igloos := make([]string, len(h.Igloos))
		for i, ig := range h.Igloos {
			igloos[i] = ig.String()
		}
		cells := []string{r.Source.Slug, r.Source.Name, string(r.Source.Type), r.Source.Environment, r.Source.Classification, names(r.Source.Owners),
			h.Person.Name, string(h.Mode), string(h.AuthMode), string(h.Via), policy, group, version, names(h.ApprovedBy),
			at(h.ExpiresAt), at(h.LastCredentialAt), bytes, strings.Join(igloos, "; ")}
		for i := range cells {
			cells[i] = csvSafe(cells[i])
		}
		if err := w.Write(cells); err != nil {
			return err
		}
	}
	w.Flush()
	return w.Error()
}
