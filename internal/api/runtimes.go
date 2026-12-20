package api

import (
	"context"
	"errors"
	"net/http"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/runtimes"
)

// ListRuntimes lists the runtime catalogue (spec §12.22).
func (s *Server) ListRuntimes(ctx context.Context, _ ListRuntimesRequestObject) (ListRuntimesResponseObject, error) {
	out := ListRuntimes200JSONResponse{Runtimes: []RuntimeVersion{}}
	if s.runtimes == nil {
		return out, nil
	}
	all, err := s.runtimes.List(ctx)
	if err != nil {
		return nil, err
	}
	for _, r := range all {
		out.Runtimes = append(out.Runtimes, runtimeRow(r))
	}
	return out, nil
}

// SetRuntimeStatus publishes, deprecates or blocks a runtime version.
func (s *Server) SetRuntimeStatus(ctx context.Context, request SetRuntimeStatusRequestObject) (SetRuntimeStatusResponseObject, error) {
	if s.runtimes == nil {
		return refused{status: http.StatusNotFound, body: Error{Error: "not_found", Message: "Iglu has no runtime catalogue."}}, nil
	}
	session, _ := currentSession(ctx)
	status := string(request.Body.Status)
	change, err := s.runtimes.SetStatus(ctx, request.Lang, request.Version, status, session.UserID)
	var no *runtimes.Refusal
	if errors.As(err, &no) {
		code := http.StatusNotFound
		if no.Code == "invalid" {
			code = http.StatusUnprocessableEntity
		}
		return refused{status: code, body: Error{Error: no.Code, Message: no.Message}}, nil
	}
	if err != nil {
		return nil, err
	}
	action := "runtime.status"
	switch {
	case change.Published:
		action = "runtime.publish"
	case status == "blocked" && change.Was != "blocked":
		action = "runtime.block"
	}
	s.record(ctx, audit.Event{Action: action, TargetType: "runtime", TargetID: request.Lang + " " + request.Version,
		Outcome: audit.Success, Details: map[string]any{"from": change.Was, "status": status}})
	row, err := s.runtimeVersion(ctx, request.Lang, request.Version)
	if err != nil {
		return nil, err
	}
	return SetRuntimeStatus200JSONResponse(row), nil
}

// ImportRuntime downloads a runtime version into the runtime store,
// checked against its published checksum, unpublished (spec §12.22).
func (s *Server) ImportRuntime(ctx context.Context, request ImportRuntimeRequestObject) (ImportRuntimeResponseObject, error) {
	if s.runtimes == nil {
		return refused{status: http.StatusNotFound, body: Error{Error: "not_found", Message: "Iglu has no runtime catalogue."}}, nil
	}
	b := request.Body
	var src runtimes.Source
	if err := s.settings.Decode("runtimes.store_dir", &src.Dir); err != nil {
		return nil, err
	}
	if err := s.settings.Decode("runtimes.download_hosts", &src.Hosts); err != nil {
		return nil, err
	}
	in := runtimes.Import{Lang: b.Lang, Version: b.Version, URL: b.Url, SHA256: b.Sha256}
	if b.EolDate != nil {
		in.EOL = &b.EolDate.Time
	}
	if b.SignatureUrl != nil {
		in.SignatureURL = *b.SignatureUrl
	}
	if b.Notes != nil {
		in.Notes = *b.Notes
	}
	target := b.Lang + " " + b.Version
	_, err := s.runtimes.Import(ctx, in, src)
	var no *runtimes.Refusal
	if errors.As(err, &no) {
		if no.Code == "checksum_mismatch" || no.Code == "signature_invalid" {
			s.record(ctx, audit.Event{Action: "runtime.import", TargetType: "runtime", TargetID: target, Outcome: audit.Failure,
				Details: map[string]any{"url": b.Url, "sha256": in.SHA256, "reason": no.Message}})
		}
		code := http.StatusUnprocessableEntity
		switch no.Code {
		case "no_store", "published":
			code = http.StatusConflict
		case "download_failed":
			code = http.StatusBadGateway
		}
		return refused{status: code, body: Error{Error: no.Code, Message: no.Message}}, nil
	}
	if err != nil {
		return nil, err
	}
	row, err := s.runtimeVersion(ctx, b.Lang, b.Version)
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "runtime.import", TargetType: "runtime", TargetID: target, Outcome: audit.Success,
		Details: map[string]any{"url": b.Url, "sha256": row.Sha256, "signature_ok": row.SignatureOk}})
	return ImportRuntime200JSONResponse(row), nil
}

func (s *Server) runtimeVersion(ctx context.Context, lang, version string) (RuntimeVersion, error) {
	all, err := s.runtimes.List(ctx)
	if err != nil {
		return RuntimeVersion{}, err
	}
	for _, r := range all {
		if r.Lang == lang && r.Version == version {
			return runtimeRow(r), nil
		}
	}
	return RuntimeVersion{}, errors.New("api: the runtime version went away")
}

func runtimeRow(r runtimes.Runtime) RuntimeVersion {
	row := RuntimeVersion{Lang: r.Lang, Kind: RuntimeVersionKind(runtimes.Kind(r.Lang)), Version: r.Version, Status: RuntimeStatus(r.Status),
		Published: r.PublishedAt.Valid, ArtifactRef: r.ArtifactRef, Sha256: r.Sha256, SignatureOk: r.SignatureOk, Notes: r.Notes, Igloos: int(r.Igloos)}
	if r.PublishedAt.Valid {
		row.PublishedAt = &r.PublishedAt.Time
	}
	if r.PublishedBy.Valid {
		id := openapi_types.UUID(r.PublishedBy.Bytes)
		row.PublishedBy = &id
	}
	if r.EolDate.Valid {
		row.EolDate = &openapi_types.Date{Time: r.EolDate.Time}
	}
	if r.BlockedAt.Valid {
		row.BlockedAt = &r.BlockedAt.Time
	}
	return row
}

func (r refused) VisitSetRuntimeStatusResponse(w http.ResponseWriter) error { return r.write(w) }
func (r refused) VisitImportRuntimeResponse(w http.ResponseWriter) error    { return r.write(w) }
