package api

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/roles"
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
	if no, err := s.publishable(ctx, request.Lang, request.Version, status); err != nil || no != nil {
		if no != nil {
			return refused{status: http.StatusConflict, body: Error{Error: no.Code, Message: no.Message}}, nil
		}
		return nil, err
	}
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
	if change.Rollout {
		s.record(ctx, audit.Event{Action: "runtime.rollout.start", TargetType: "runtime", TargetID: request.Lang + " " + request.Version,
			Outcome: audit.Success, Details: map[string]any{"stage": 5}})
	}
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
	src, err := s.runtimeSource()
	if err != nil {
		return nil, err
	}
	platform := cmp.Or(deref(b.Platform), Linux)
	if !platform.Valid() {
		return refused{status: http.StatusUnprocessableEntity, body: Error{Error: "invalid", Message: "A build is for linux or windows."}}, nil
	}
	in := runtimes.Import{Lang: b.Lang, Version: b.Version, Windows: platform == Windows, URL: b.Url}
	if b.Sha256 != nil {
		in.SHA256 = *b.Sha256
	}
	if b.Sha512 != nil {
		in.SHA512 = *b.Sha512
	}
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
	sum, err := s.runtimes.Import(ctx, in, src)
	var no *runtimes.Refusal
	if errors.As(err, &no) {
		if no.Code == "checksum_mismatch" || no.Code == "signature_invalid" {
			s.record(ctx, audit.Event{Action: "runtime.import", TargetType: "runtime", TargetID: target, Outcome: audit.Failure,
				Details: map[string]any{"platform": platform, "url": b.Url, "sha256": in.SHA256, "sha512": in.SHA512, "reason": no.Message}})
		}
		code := http.StatusUnprocessableEntity
		switch no.Code {
		case "no_store", "published", "no_scanner":
			code = http.StatusConflict
		case "download_failed", "scan_failed":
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
	signed := row.SignatureOk
	if in.Windows {
		signed = row.Windows.SignatureOk
	}
	s.record(ctx, audit.Event{Action: "runtime.import", TargetType: "runtime", TargetID: target, Outcome: audit.Success,
		Details: map[string]any{"platform": platform, "url": b.Url, "sha256": sum, "signature_ok": signed}})
	return ImportRuntime200JSONResponse(row), nil
}

// AddRuntimeMetadata records a version with no artifact, which a
// configuration import brings (spec §13.4). It is never published.
func (s *Server) AddRuntimeMetadata(ctx context.Context, request AddRuntimeMetadataRequestObject) (AddRuntimeMetadataResponseObject, error) {
	if s.runtimes == nil {
		return refused{status: http.StatusNotFound, body: Error{Error: "not_found", Message: "Iglu has no runtime catalogue."}}, nil
	}
	b := request.Body
	if !runtimes.ValidName(b.Lang, b.Version) {
		return refused{status: http.StatusUnprocessableEntity, body: Error{Error: "invalid", Message: "That is not a language and version the catalogue keeps."}}, nil
	}
	var eol *time.Time
	if b.EolDate != nil {
		eol = &b.EolDate.Time
	}
	notes := ""
	if b.Notes != nil {
		notes = *b.Notes
	}
	added, err := s.runtimes.AddMetadata(ctx, b.Lang, b.Version, b.Sha256, notes, eol)
	if err != nil {
		return nil, err
	}
	if !added {
		return refused{status: http.StatusConflict, body: Error{Error: "exists", Message: "The catalogue already has that version."}}, nil
	}
	s.record(ctx, audit.Event{Action: "runtime.import", TargetType: "runtime", TargetID: b.Lang + " " + b.Version, Outcome: audit.Success,
		Details: map[string]any{"sha256": b.Sha256, "metadata_only": true}})
	return AddRuntimeMetadata204Response{}, nil
}

// CheckRuntimeUpdates lists the versions upstream release indexes offer
// that the catalogue lacks (spec §12.22).
func (s *Server) CheckRuntimeUpdates(ctx context.Context, _ CheckRuntimeUpdatesRequestObject) (CheckRuntimeUpdatesResponseObject, error) {
	if s.runtimes == nil {
		return refused{status: http.StatusNotFound, body: Error{Error: "not_found", Message: "Iglu has no runtime catalogue."}}, nil
	}
	src, err := s.runtimeSource()
	if err != nil {
		return nil, err
	}
	windows := false
	if s.igloos != nil {
		templates, err := s.igloos.Templates(ctx)
		if err != nil {
			return nil, err
		}
		windows = slices.ContainsFunc(templates, func(t igloos.LatestTemplate) bool { return t.Kind == igloos.KindWindowsVM })
	}
	found, problems, err := s.runtimes.CheckForUpdates(ctx, src, windows, time.Now())
	if err != nil {
		return nil, err
	}
	out := CheckRuntimeUpdates200JSONResponse{Available: make([]AvailableRuntime, len(found)), Problems: []struct {
		Lang    string `json:"lang"`
		Message string `json:"message"`
	}{}}
	for i, a := range found {
		row := AvailableRuntime{Lang: a.Lang, Version: a.Version, Platform: Linux, Url: a.URL, NotesUrl: a.NotesURL}
		if a.Windows {
			row.Platform = Windows
		}
		if a.SHA256 != "" {
			row.Sha256 = &a.SHA256
		}
		if a.SHA512 != "" {
			row.Sha512 = &a.SHA512
		}
		if a.SignatureURL != "" {
			row.SignatureUrl = &a.SignatureURL
		}
		if a.EOL != nil {
			row.EolDate = &openapi_types.Date{Time: *a.EOL}
		}
		out.Available[i] = row
	}
	for _, p := range problems {
		out.Problems = append(out.Problems, struct {
			Lang    string `json:"lang"`
			Message string `json:"message"`
		}{p.Lang, p.Message})
	}
	return out, nil
}

// publishable refuses to publish a version (move one with an unpublished build
// to current or supported) without a clean import scan of the build: none, or
// one with a fixable finding at templates.vuln_block_severity or worse.
func (s *Server) publishable(ctx context.Context, lang, version, status string) (*runtimes.Refusal, error) {
	if status != "current" && status != "supported" {
		return nil, nil
	}
	all, err := s.runtimes.List(ctx)
	if err != nil {
		return nil, err
	}
	for _, r := range all {
		if r.Lang != lang || r.Version != version {
			continue
		}
		linux, windows := !r.PublishedAt.Valid && (r.ArtifactRef != "" || r.WindowsSha256 == ""), !r.WindowsPublishedAt.Valid && r.WindowsSha256 != ""
		if linux {
			if no, err := s.cleanScan(lang+" "+version, r.ScannedAt, r.ScanJson); no != nil || err != nil {
				return no, err
			}
		}
		if windows {
			return s.cleanScan(lang+" "+version+" for Windows", r.WindowsScannedAt, r.WindowsScanJson)
		}
	}
	return nil, nil
}

// cleanScan refuses to publish the build called what for its scan, or for want of one.
func (s *Server) cleanScan(what string, at pgtype.Timestamptz, raw []byte) (*runtimes.Refusal, error) {
	var scan igloos.ScanSummary
	if !at.Valid || json.Unmarshal(raw, &scan) != nil {
		return &runtimes.Refusal{Code: "not_scanned", Message: what + " has no vulnerability scan; import it again to scan it."}, nil
	}
	threshold := "critical"
	if err := s.settings.Decode("templates.vuln_block_severity", &threshold); err != nil {
		return nil, err
	}
	if scan.OverThreshold(threshold) {
		return &runtimes.Refusal{Code: "vulnerable", Message: "The scan of " + what + " has fixable findings at " + threshold + " severity or worse, so it is not published."}, nil
	}
	return nil, nil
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
	if r.ChangeRequestID.Valid {
		id := openapi_types.UUID(r.ChangeRequestID.Bytes)
		row.ChangeRequestId = &id
	}
	if r.EolDate.Valid {
		row.EolDate = &openapi_types.Date{Time: r.EolDate.Time}
	}
	if r.BlockedAt.Valid {
		row.BlockedAt = &r.BlockedAt.Time
	}
	var scan igloos.ScanSummary
	// A summary that cannot be read is shown as no scan; the import wrote it.
	if r.ScannedAt.Valid && json.Unmarshal(r.ScanJson, &scan) == nil {
		row.ScannedAt = &r.ScannedAt.Time
		row.Vulnerabilities = vulnerabilities(scan)
	}
	if r.WindowsSha256 != "" {
		row.Windows = &RuntimeWindowsBuild{Sha256: r.WindowsSha256, SignatureOk: r.WindowsSignatureOk, Published: r.WindowsPublishedAt.Valid}
		if r.WindowsPublishedAt.Valid {
			row.Windows.PublishedAt = &r.WindowsPublishedAt.Time
		}
		var scan igloos.ScanSummary
		if r.WindowsScannedAt.Valid && json.Unmarshal(r.WindowsScanJson, &scan) == nil {
			row.Windows.ScannedAt = &r.WindowsScannedAt.Time
			row.Windows.Vulnerabilities = vulnerabilities(scan)
		}
	}
	return row
}

func (r refused) VisitSetRuntimeStatusResponse(w http.ResponseWriter) error    { return r.write(w) }
func (r refused) VisitAddRuntimeMetadataResponse(w http.ResponseWriter) error  { return r.write(w) }
func (r refused) VisitImportRuntimeResponse(w http.ResponseWriter) error       { return r.write(w) }
func (r refused) VisitCheckRuntimeUpdatesResponse(w http.ResponseWriter) error { return r.write(w) }

// GetRuntimeReport reports which runtime versions the igloos the caller's
// igloos.read_all reaches have installed (spec §12.22).
func (s *Server) GetRuntimeReport(ctx context.Context, _ GetRuntimeReportRequestObject) (GetRuntimeReportResponseObject, error) {
	out := GetRuntimeReport200JSONResponse{ByGroup: []RuntimeGroupUse{}, AtRisk: []RuntimeIglooAtRisk{}}
	if s.runtimes == nil {
		return out, nil
	}
	me, _ := currentSession(ctx)
	held, err := s.roles.Effective(ctx, me.UserID, me.Admin())
	if err != nil {
		return nil, err
	}
	var reach runtimes.Reach
	var scopes []roles.Scope
	reach.Everywhere, reach.CostCentres, scopes = held.Reach("igloos.read_all")
	if reach.Groups, err = s.roles.GroupsIn(ctx, scopes); err != nil {
		return nil, err
	}
	report, err := s.runtimes.Report(ctx, reach)
	if err != nil {
		return nil, err
	}
	for _, g := range report.ByGroup {
		out.ByGroup = append(out.ByGroup, RuntimeGroupUse{GroupId: g.GroupID.Bytes, GroupName: g.GroupName, Lang: g.Lang, Version: g.Version, Igloos: int(g.Igloos)})
	}
	for _, a := range report.AtRisk {
		row := RuntimeIglooAtRisk{IglooId: a.IglooID.Bytes, IglooName: a.IglooName, OwnerId: a.OwnerID.Bytes, OwnerName: a.OwnerName,
			Lang: a.Lang, Version: a.Version, Status: RuntimeStatus(a.Status)}
		if a.EolDate.Valid {
			row.EolDate = &openapi_types.Date{Time: a.EolDate.Time}
		}
		if a.BlockedAt.Valid {
			row.BlockedAt = &a.BlockedAt.Time
		}
		out.AtRisk = append(out.AtRisk, row)
	}
	return out, nil
}

// runtimeSource is where runtimes come from and are kept: the allowed
// download hosts and the Artifactory mirrors standing in for them.
func (s *Server) runtimeSource() (runtimes.Source, error) {
	var src runtimes.Source
	for key, into := range map[string]any{"runtimes.store_dir": &src.Dir, "runtimes.download_hosts": &src.Hosts, "runtimes.index_mirrors": &src.Mirrors} {
		if err := s.settings.Decode(key, into); err != nil {
			return src, err
		}
	}
	return src, nil
}
