package api

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/configio"
)

// maxBundleBytes is the largest configuration bundle an import accepts.
const maxBundleBytes = 64 << 20

// ValidateConfigImport is an import's dry run (spec §13.4): it reads the
// bundle and says what importing it would do, changing nothing but the
// record of the upload.
func (s *Server) ValidateConfigImport(ctx context.Context, request ValidateConfigImportRequestObject) (ValidateConfigImportResponseObject, error) {
	session, _ := currentSession(ctx)
	bundle, err := io.ReadAll(request.Body)
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		return refused{status: http.StatusRequestEntityTooLarge, body: Error{Error: "too_large", Message: "A bundle can be at most 64 MB."}}, nil
	}
	if err != nil {
		return nil, err
	}
	v, err := s.export.Validate(ctx, bundle, session.UserID)
	if err != nil {
		return nil, err
	}
	out, err := s.validated(ctx, v, "")
	return ValidateConfigImport200JSONResponse(out), err
}

// validated records a dry run and gives it as the API's type. commit is the
// configuration repository's, when the bundle came from there.
func (s *Server) validated(ctx context.Context, v configio.Validation, commit string) (ImportValidation, error) {
	details := map[string]any{"import_id": v.ID, "signature": v.Signature, "schema_version": v.Manifest.SchemaVersion, "counts": v.Manifest.Counts,
		"problems": len(v.Problems), "mappings": len(v.Mappings)}
	if commit != "" {
		details["git_commit"] = commit
	}
	s.record(ctx, audit.Event{Action: "config.import_validate", Outcome: audit.Success, Details: details})
	var out ImportValidation
	b, err := json.Marshal(v)
	if err == nil {
		err = json.Unmarshal(b, &out)
	}
	return out, err
}

func (r refused) VisitValidateConfigImportResponse(w http.ResponseWriter) error { return r.write(w) }
func (r refused) VisitImportConfigResponse(w http.ResponseWriter) error         { return r.write(w) }

func importInvalid(message string) refused {
	return refused{status: http.StatusUnprocessableEntity, body: Error{Error: "invalid", Message: message}}
}

// ImportConfig applies a validated bundle (spec §13.4 steps 5 and 6). It is
// a governed operation: proposing it tries it and keeps one change request;
// approving it runs it again, against Iglu as it is then, in one
// transaction.
func (s *Server) ImportConfig(ctx context.Context, request ImportConfigRequestObject) (ImportConfigResponseObject, error) {
	session, _ := currentSession(ctx)
	rp, _ := ctx.Value(replayKey{}).(replay)
	p := request.Body
	id := p.ImportId.String()
	bundle, status, err := s.export.Bundle(ctx, id)
	if errors.Is(err, configio.ErrNoObject) {
		return refused{status: http.StatusNotFound, body: Error{Error: "not_found", Message: "There is no such import. Upload the bundle to check it first."}}, nil
	}
	if err != nil {
		return nil, err
	}
	switch {
	case status == "applied":
		return refused{status: http.StatusConflict, body: Error{Error: "applied", Message: "This bundle has been imported already. Upload it again to import it again."}}, nil
	case status == "proposed" && rp.trial:
		return refused{status: http.StatusConflict, body: Error{Error: "proposed", Message: "This import already waits for approval."}}, nil
	}
	v, objects, err := s.export.Inspect(ctx, bundle)
	if err != nil {
		return nil, err
	}
	if len(v.Problems) > 0 {
		return importInvalid("The bundle cannot be imported: " + v.Problems[0]), nil
	}
	if v.Signature.Status != "trusted" && (p.AcceptUntrusted == nil || !*p.AcceptUntrusted) {
		return importInvalid("This bundle is not signed by this Iglu. Confirm that you trust where it came from to import it."), nil
	}
	ids, err := s.export.IDs(ctx, v)
	if err != nil {
		return nil, err
	}
	im := &importer{s: s, ctx: ctx, rp: replay{session: session, trial: rp.trial, later: rp.later, stops: rp.stops}, strategy: string(p.Strategy), mirror: p.Mirror != nil && *p.Mirror,
		diffs: map[string]configio.ObjectDiff{}, values: map[string]any{}, ids: ids, renamed: map[string]map[string]string{},
		people: map[string]string{}, links: map[string]string{}, members: v.Manifest.Selection.GroupMembers}
	if p.Values != nil {
		im.values = *p.Values
	}
	if p.Mappings != nil {
		for _, m := range *p.Mappings {
			if m.Type == ImportRequestMappingsTypeUser {
				if _, ok := ids["user"][strings.ToLower(m.Replacement)]; m.Replacement != "" && !ok {
					return importInvalid(fmt.Sprintf("There is nobody here signed in as %s to stand in for %s.", m.Replacement, m.Ref)), nil
				}
				im.people[strings.ToLower(m.Ref)] = m.Replacement
			} else {
				im.links[string(m.Type)+"\x00"+m.Ref] = m.Replacement
			}
		}
	}
	for _, m := range v.Mappings {
		if slices.Contains(configio.NamesOnly, m.Type) {
			continue // kept as written unless replaced
		}
		_, person := im.people[strings.ToLower(m.Ref)]
		_, link := im.links[m.Type+"\x00"+m.Ref]
		if m.Type == "user" && !person || m.Type != "user" && !link {
			return importInvalid(fmt.Sprintf("Choose who or what stands in for %s, which this Iglu cannot find.", m.Ref)), nil
		}
	}
	for _, o := range v.Objects {
		im.diffs[o.Path] = o
	}
	im.chosen = func(string) bool { return true }
	if p.Objects != nil {
		chosen := map[string]bool{}
		for _, path := range *p.Objects {
			chosen[path] = true
		}
		im.chosen = func(path string) bool { return chosen[path] }
	}
	for _, o := range objects {
		configio.MapNames(o.Value, func(kind, name string) string { return cmp.Or(im.links[kind+"\x00"+name], name) })
	}
	var refusal *stepRefused
	if err := im.run(objects); errors.As(err, &refusal) {
		return importInvalid(fmt.Sprintf("Iglu refused %s: %s", refusal.path, refusal.message)), nil
	} else if err != nil {
		return nil, err
	}
	summary := map[string]int{}
	for _, a := range im.applied {
		summary[string(a.Action)]++
	}
	s.record(ctx, audit.Event{Action: "config.import", TargetType: "config_import", TargetID: id, Outcome: audit.Success, Details: map[string]any{
		"summary": summary, "strategy": im.strategy, "mirror": im.mirror, "mappings": p.Mappings, "signature": v.Signature,
		"redacted_filled": len(im.values)}})
	applied := im.applied
	if applied == nil {
		applied = []ImportStep{}
	}
	return ImportConfig200JSONResponse{Id: p.ImportId, Applied: applied}, nil
}
