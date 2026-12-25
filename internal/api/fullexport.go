package api

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
)

// Full exports and imports (spec §25.3). The guard checked igloos.export_any
// and the sign-in for each of these operations.

// fullExport is why an igloo can't be exported whole; nil when it can.
func (s *Server) fullExport(ctx context.Context, ig igloos.Igloo) (*refused, error) {
	level, err := s.exportLevel(ctx, ig)
	if err != nil {
		return nil, err
	}
	if level == "off" {
		return &exportOff, nil
	}
	if err = igloos.Copyable(ig, "exported"); err == nil {
		_, err = s.igloos.ExportStorage()
	}
	if no, ok := copyRefusal(err); ok {
		return &no, nil
	}
	return nil, err
}

func copyRefusal(err error) (refused, bool) {
	if busy, ok := errors.AsType[*igloos.Busy](err); ok {
		return refused{status: http.StatusConflict, body: Error{Error: "busy",
			Message: "The igloo is " + busy.Status + " just now. It can be exported while it is running, stopped or saved."}}, true
	}
	if no, ok := errors.AsType[*igloos.Refusal](err); ok {
		status := http.StatusConflict
		if no.Code == "no_export" {
			status = http.StatusNotFound
		}
		return refused{status: status, body: Error{Error: no.Code, Message: no.Message}}, true
	}
	return refused{}, false
}

// ExportFullIgloo backs an igloo up to the export storage.
func (s *Server) ExportFullIgloo(ctx context.Context, request ExportFullIglooRequestObject) (ExportFullIglooResponseObject, error) {
	if s.igloos == nil {
		return noIgloo, nil
	}
	session, _ := currentSession(ctx) // the guard admitted it, so there is one
	ig, err := s.igloos.Get(ctx, request.Igloo.String())
	if errors.Is(err, igloos.ErrNotFound) {
		return noIgloo, nil
	}
	if err != nil {
		return nil, err
	}
	reason := strings.TrimSpace(request.Body.Reason)
	if reason == "" || len(reason) > 2000 {
		return invalid("reason", "Say why you export this igloo, in up to 2,000 characters."), nil
	}
	no, err := s.fullExport(ctx, ig)
	if err != nil {
		return nil, err
	} else if no != nil {
		return *no, nil
	}
	ig, err = s.igloos.Export(ctx, ig.ID.String(), reason, audit.Event{Actor: s.auditActor(ctx, session), RequestID: RequestID(ctx)})
	if no, ok := copyRefusal(err); ok {
		return no, nil
	} else if err != nil {
		return nil, err
	}
	if owner := ig.OwnerID.String(); owner != session.UserID {
		s.tell(ctx, []string{owner}, notify.Notice{Kind: notify.IglooExported, Severity: "warning", Link: "/igloos/" + ig.ID.String(),
			Title: cmp.Or(session.DisplayName, "An admin") + " is exporting your whole igloo " + ig.Name,
			Body:  "It is stopped while its disk is copied, and starts again if it ran. The reason given: " + reason})
	}
	return ExportFullIgloo202JSONResponse(igloo(ig)), nil
}

func invalid(field, message string) refused {
	return refused{status: http.StatusUnprocessableEntity, body: Error{Error: "invalid", Message: message}, details: map[string]any{"field": field}}
}

// exports lists the full exports the session may see: not those of people
// across a barrier.
func (s *Server) exports(ctx context.Context, session identity.Session) ([]igloos.Export, []string, error) {
	all, away, err := s.igloos.Exports(ctx)
	if err != nil {
		return nil, nil, err
	}
	barred, err := s.barredThings(ctx, session)
	return slices.DeleteFunc(all, func(e igloos.Export) bool {
		return e.Record.ID.Valid && barred(e.Record.OwnerID.String(), "igloo", e.Record.IglooID.String())
	}), away, err
}

// ListIglooExports is Admin → Exports.
func (s *Server) ListIglooExports(ctx context.Context, _ ListIglooExportsRequestObject) (ListIglooExportsResponseObject, error) {
	out := ListIglooExports200JSONResponse{Exports: []IglooExport{}, UnreachableNodes: []string{}}
	if s.igloos == nil {
		return out, nil
	}
	session, _ := currentSession(ctx)
	var err error
	if out.Storage, err = s.igloos.ExportStorage(); err != nil {
		no, ok := copyRefusal(err)
		if !ok {
			return nil, err
		}
		out.Problem = &no.body.Message
	}
	all, away, err := s.exports(ctx, session)
	if err != nil {
		return nil, err
	}
	out.UnreachableNodes = append(out.UnreachableNodes, away...)
	for _, e := range all {
		row := IglooExport{Status: IglooExportStatus(e.Status), File: e.File, Node: e.Node, Bytes: e.Bytes, At: e.Taken, Note: e.Note}
		if r := e.Record; r.ID.Valid {
			var made struct {
				Template string `json:"template"`
				Version  string `json:"template_version"`
				DiskGB   int    `json:"disk_gb"`
			}
			_ = json.Unmarshal(r.MadeOf, &made) // written by Iglu
			row.Id, row.Igloo, row.Reason, row.Problem = new(openapi_types.UUID(r.ID.Bytes)), &r.IglooName, &r.Reason, optional(r.Problem)
			row.Owner = &NamedRef{Id: r.OwnerID.Bytes, Name: e.OwnerName}
			if r.ExportedBy.Valid {
				row.By = &NamedRef{Id: r.ExportedBy.Bytes, Name: e.ByName}
			}
			row.Template, row.DiskGb = new(made.Template+" "+made.Version), &made.DiskGB
		}
		out.Exports = append(out.Exports, row)
	}
	return out, nil
}

var noExport = refused{status: http.StatusNotFound, body: Error{Error: "no_export", Message: "There is no such export."}}

// DeleteIglooExport removes an export and its file.
func (s *Server) DeleteIglooExport(ctx context.Context, request DeleteIglooExportRequestObject) (DeleteIglooExportResponseObject, error) {
	if s.igloos == nil {
		return noExport, nil
	}
	session, _ := currentSession(ctx)
	all, _, err := s.exports(ctx, session)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(all, func(e igloos.Export) bool { return e.Record.ID == pgtype.UUID{Bytes: request.Export, Valid: true} })
	if i < 0 {
		return noExport, nil
	}
	err = s.igloos.DeleteExport(ctx, all[i], audit.Event{Actor: s.auditActor(ctx, session), RequestID: RequestID(ctx)})
	if no, ok := copyRefusal(err); ok {
		return no, nil
	} else if err != nil {
		return nil, err
	}
	return DeleteIglooExport204Response{}, nil
}

// ImportIglooExport makes a new igloo from an export, for someone.
func (s *Server) ImportIglooExport(ctx context.Context, request ImportIglooExportRequestObject) (ImportIglooExportResponseObject, error) {
	session, _ := currentSession(ctx)
	raw, err := json.Marshal(request.Body)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(raw)
	return s.once(ctx, session.UserID, request.Params.IdempotencyKey, "import", "sha256:"+hex.EncodeToString(sum[:]), func() (int, []byte, error) {
		a, err := s.importIgloo(ctx, session, *request.Body)
		return a.status, a.body, err
	})
}

func (s *Server) importIgloo(ctx context.Context, session identity.Session, b ImportIglooExportJSONRequestBody) (answer, error) {
	if s.igloos == nil {
		return refusedAnswer(noExport)
	}
	reason, to := strings.TrimSpace(b.Reason), b.Owner.String()
	if reason == "" || len(reason) > 2000 {
		return refusedAnswer(invalid("reason", "Say why you import this igloo, in up to 2,000 characters."))
	}
	all, _, err := s.exports(ctx, session)
	if err != nil {
		return answer{}, err
	}
	i := slices.IndexFunc(all, func(e igloos.Export) bool { return e.File == b.File && e.Node == b.Node && e.File != "" })
	if i < 0 {
		return refusedAnswer(noExport)
	}
	e := all[i]
	n, err := s.igloos.ImportOf(e)
	if no, ok := copyRefusal(err); ok {
		return refusedAnswer(no)
	} else if err != nil {
		return answer{}, err
	}
	was := igloos.Igloo{ID: e.Record.IglooID, OwnerID: e.Record.OwnerID}
	named := b.TemplateId != nil || b.TemplateVersion != nil
	switch {
	case e.Record.ID.Valid && (named || b.DiskGb != nil):
		return refusedAnswer(invalid("template_id", "Iglu knows this export's template and disk. Leave them out."))
	case !e.Record.ID.Valid && (deref(b.TemplateId) == "" || deref(b.TemplateVersion) == ""):
		return refusedAnswer(invalid("template_id", "Iglu has no record of this file. Say which template and version its igloo was made from."))
	case !e.Record.ID.Valid:
		n.Template, n.TemplateVersion = *b.TemplateId, *b.TemplateVersion
		was.OwnerID = pgtype.UUID{Bytes: b.Owner, Valid: true} // unknown, so the caller and the new owner are all there is to check
	}
	stop, err := s.transferStop(ctx, session, was, to)
	if err != nil {
		return answer{}, err
	} else if stop != nil {
		return refusedAnswer(refused{status: http.StatusConflict, body: Error{Error: "barrier", Message: "An information barrier (" + stop.Name + ") keeps this igloo from them."}})
	}
	ents, err := s.entitlements.For(ctx, to)
	if err != nil {
		return answer{}, err
	}
	ents, t, err := s.forTemplate(ctx, ents, n.Template)
	if err != nil {
		return answer{}, err
	}
	allowed, err := s.mayUseTemplate(ctx, to, ents, n.Template)
	switch vm := proxmox.VMBackup(e.File); {
	case err != nil:
		return answer{}, err
	case t.ID != "" && vm != igloos.IsVM(t.Kind):
		return refusedAnswer(invalid("template_id", "This file holds "+map[bool]string{true: "a virtual machine", false: "a container"}[vm]+", and the template makes "+workspaceKinds[t.Kind]+"."))
	case !allowed || !mayHave(ents, cmp.Or(t.Kind, igloos.KindContainer)):
		return refusedAnswer(refused{status: http.StatusConflict, body: Error{Error: "template_not_allowed", Message: "They may not use the igloo's template."}})
	}
	if n.Settings, err = s.settingsFor(ctx, to, ents, n.Settings); err != nil {
		return answer{}, err
	}
	chosen, err := json.Marshal(n.Runtimes)
	if err != nil {
		return answer{}, err
	}
	versions, err := s.keptRuntimes(ctx, ents, t.Kind, chosen)
	if err != nil {
		return answer{}, err
	}
	asked := map[string]any{}
	if b.DiskGb != nil {
		asked["igloos.disk_gb"] = *b.DiskGb
	}
	n.Owner, n.Name, n.Reason = to, b.Name, reason
	a, err := s.createIgloo(ctx, n, asked, versions, nil)
	if err != nil || a.status != http.StatusAccepted {
		return a, err
	}
	by, of := cmp.Or(session.DisplayName, "An admin"), "a file on the export storage"
	if e.Record.ID.Valid {
		of = "an export of " + e.Record.IglooName
	}
	if to != session.UserID {
		var made struct{ ID string }
		_ = json.Unmarshal(a.body, &made) // written by createIgloo
		s.tell(ctx, []string{to}, notify.Notice{Kind: notify.IglooTransfer, Severity: "info", Link: "/igloos/" + made.ID, Title: by + " gave you the igloo " + n.Name,
			Body: "It is made from " + of + ", and is ready in a few minutes. The reason given: " + reason})
	}
	if owner := e.Record.OwnerID.String(); e.Record.ID.Valid && owner != to && owner != session.UserID {
		s.tell(ctx, []string{owner}, notify.Notice{Kind: notify.IglooExported, Severity: "warning", Title: by + " made an igloo for someone else from your igloo " + e.Record.IglooName,
			Body: "It is made from the export of " + e.Record.CreatedAt.Time.UTC().Format("2 January 2006") + ". The reason given: " + reason})
	}
	return a, nil
}

func (a answer) VisitImportIglooExportResponse(w http.ResponseWriter) error  { return a.write(w) }
func (r refused) VisitExportFullIglooResponse(w http.ResponseWriter) error   { return r.write(w) }
func (r refused) VisitDeleteIglooExportResponse(w http.ResponseWriter) error { return r.write(w) }
