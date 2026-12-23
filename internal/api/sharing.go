package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgtype"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/barriers"
	"github.com/mchrisgm/iglu-code/internal/collab"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/roles"
	"github.com/mchrisgm/iglu-code/internal/sharing"
)

var (
	noShare = Error{Error: "not_found", Message: "This igloo is not shared with you any more, or the link is wrong."}
	noFile  = Error{Error: "not_found", Message: "There is no such file or folder."}
	notNow  = map[sharing.State]Error{
		sharing.Saved:       {Error: "saved", Message: "The owner must start the igloo to share files."},
		sharing.Starting:    {Error: "starting", Message: "The igloo is starting. Its files show in a minute or two."},
		sharing.Unavailable: {Error: "unavailable", Message: "This igloo's files are not available just now."},
	}
)

// sharedBy is the caller's own igloo, whose shares are theirs to give.
func (s *Server) sharedBy(ctx context.Context, id string) (ig igloos.Igloo, mine bool, err error) {
	session, ok := currentSession(ctx)
	if !ok || s.sharing == nil || s.igloos == nil {
		return ig, false, nil
	}
	ig, err = s.igloos.Get(ctx, id)
	if errors.Is(err, igloos.ErrNotFound) {
		return ig, false, nil
	}
	return ig, err == nil && ig.OwnerID.String() == session.UserID, err
}

func iglooShare(sh sharing.Share) IglooShare {
	return IglooShare{Id: uuidOf(sh.ID), UserId: uuidOf(sh.UserID), UserName: sh.Name, Message: sh.Message, CreatedAt: sh.CreatedAt, ExpiresAt: sh.ExpiresAt, LastViewedAt: sh.LastViewed}
}

// ListIglooShares lists who an igloo is shared with (spec §12.14).
func (s *Server) ListIglooShares(ctx context.Context, request ListIglooSharesRequestObject) (ListIglooSharesResponseObject, error) {
	if _, ok := currentSession(ctx); !ok {
		return ListIglooShares401JSONResponse{unauthenticated}, nil
	}
	ig, mine, err := s.sharedBy(ctx, request.Id.String())
	if err != nil || !mine {
		return ListIglooShares404JSONResponse(noIgloo.body), err
	}
	l, err := s.sharing.Limits(ctx, ig.OwnerID.String())
	if err != nil {
		return nil, err
	}
	all, err := s.sharing.Of(ctx, ig.ID)
	if err != nil {
		return nil, err
	}
	out := ListIglooShares200JSONResponse{Allowed: l.Allowed, Scope: IglooSharesScope(l.Scope), MaxDays: l.MaxDays, DefaultDays: min(sharing.DefaultDays, l.MaxDays), Shares: make([]IglooShare, len(all))}
	for i, sh := range all {
		out.Shares[i] = iglooShare(sh)
	}
	return out, nil
}

// ListSharePeople finds people an igloo may be shared with.
func (s *Server) ListSharePeople(ctx context.Context, request ListSharePeopleRequestObject) (ListSharePeopleResponseObject, error) {
	if _, ok := currentSession(ctx); !ok {
		return ListSharePeople401JSONResponse{unauthenticated}, nil
	}
	ig, mine, err := s.sharedBy(ctx, request.Id.String())
	if err != nil || !mine {
		return ListSharePeople404JSONResponse(noIgloo.body), err
	}
	people, err := s.sharing.Candidates(ctx, ig, strings.TrimSpace(deref(request.Params.Q)))
	if err != nil {
		return nil, err
	}
	out := ListSharePeople200JSONResponse{People: make([]struct {
		Id   openapi_types.UUID `json:"id"`
		Name string             `json:"name"`
	}, len(people))}
	for i, p := range people {
		out.People[i].Id, out.People[i].Name = uuidOf(p.ID), p.Name
	}
	return out, nil
}

// ShareIgloo lets another person see an igloo's files, and tells them.
func (s *Server) ShareIgloo(ctx context.Context, request ShareIglooRequestObject) (ShareIglooResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return ShareIgloo401JSONResponse(unauthenticated), nil
	}
	ig, mine, err := s.sharedBy(ctx, request.Id.String())
	if err != nil || !mine {
		return ShareIgloo404JSONResponse(noIgloo.body), err
	}
	b := request.Body
	if b == nil || b.Days != nil && *b.Days < 1 {
		return ShareIgloo400JSONResponse{ErrorJSONResponse{Error: "bad_request", Message: "Send who to share with, and for how many days."}}, nil
	}
	sh, err := s.sharing.Create(ctx, ig, b.UserId.String(), deref(b.Days), deref(b.Message))
	if no, ok := errors.AsType[*sharing.Problem](err); ok {
		return ShareIgloo422JSONResponse{Error: "invalid", Message: no.Message, Details: &map[string]any{"field": no.Field}}, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "share.create", TargetType: "igloo", TargetID: ig.ID.String(), Outcome: audit.Success,
		Details: map[string]any{"share_id": sh.ID, "with": sh.UserID, "mode": "view", "expires_at": sh.ExpiresAt.UTC().Format(time.RFC3339)}})
	body := "You can look at its files, read only, until " + sh.ExpiresAt.UTC().Format("2 January 2006") + "."
	if sh.Message != "" {
		body += " " + sh.Message
	}
	s.tell(ctx, []string{sh.UserID}, notify.Notice{Kind: notify.IglooShared, Link: "/shared/" + sh.ID, Title: session.DisplayName + " shared the igloo " + ig.Name + " with you", Body: body})
	return ShareIgloo201JSONResponse(iglooShare(sh)), nil
}

// EndIglooShare stops sharing an igloo with someone.
func (s *Server) EndIglooShare(ctx context.Context, request EndIglooShareRequestObject) (EndIglooShareResponseObject, error) {
	if _, ok := currentSession(ctx); !ok {
		return EndIglooShare401JSONResponse{unauthenticated}, nil
	}
	ig, mine, err := s.sharedBy(ctx, request.Id.String())
	if err != nil || !mine {
		return EndIglooShare404JSONResponse(noIgloo.body), err
	}
	with, err := s.sharing.Revoke(ctx, ig.ID, request.Share.String())
	if errors.Is(err, sharing.ErrNotFound) {
		return EndIglooShare404JSONResponse{Error: "not_found", Message: "That share has ended already."}, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "share.revoke", TargetType: "igloo", TargetID: ig.ID.String(), Outcome: audit.Success,
		Details: map[string]any{"share_id": request.Share.String(), "with": with, "reason": "owner"}})
	return EndIglooShare204Response{}, nil
}

// looksInto is whether the caller may use v now. sharing holds a share to its
// owner's policies; support access lasts only while the person may still give
// support to the owner, whom no barrier may stand between (spec §5.9, §20).
func (s *Server) looksInto(ctx context.Context, session identity.Session, v sharing.View, opening bool) (bool, error) {
	if v.Kind == sharing.KindShare {
		return true, nil
	}
	if !opening { // iglooFor would record an attempt
		stop, err := s.barrierBetween(ctx, session, v.Igloo.OwnerID.String(), barriers.Resource{Kind: barriers.Igloo, ID: v.Igloo.ID.String()})
		if err != nil || stop != nil {
			return false, err
		}
	}
	_, _, may, err := s.iglooFor(ctx, session, v.Igloo.ID.String(), "igloos.support_access")
	return may, err
}

// SupportsWorkspace says whether someone has support access to the workspace
// of an igloo that is not theirs, for the workspace host.
func (s *Server) SupportsWorkspace(ctx context.Context, session identity.Session, igloo pgtype.UUID) (bool, error) {
	if s.sharing == nil {
		return false, nil
	}
	if open, err := s.sharing.Workspace(ctx, session.UserID, igloo); err != nil || !open {
		return false, err
	}
	if _, _, may, err := s.iglooFor(ctx, session, igloo.String(), "igloos.support_access"); err != nil || !may {
		return false, err
	}
	return s.isAdmin(ctx, session)
}

func (s *Server) sharedView(v sharing.View) (SharedView, error) {
	out := SharedView{Id: uuidOf(v.ID), Kind: SharedViewKind(v.Kind), Level: SharedViewLevel(v.Level), IglooName: v.Igloo.Name, OwnerName: v.Owner, Note: v.Note,
		State: SharedViewState(v.State()), CreatedAt: v.CreatedAt, ExpiresAt: v.ExpiresAt}
	if v.Kind == sharing.KindSupport {
		out.IglooId = new(openapi_types.UUID(v.Igloo.ID.Bytes))
		out.Opens = v.Level == sharing.LevelWorkspace && v.Igloo.Status == "running" // as workspace.Open asks
		return out, nil
	}
	if v.Kind == kindGuest { // a session is over when its igloo stops
		return out, nil
	}
	on, err := s.sharing.StartsIgloo()
	out.Starts = on && v.State() == sharing.Saved && startable(v)
	return out, err
}

// startable is whether opening a share may start its igloo at all.
func startable(v sharing.View) bool {
	return slices.Contains([]string{"saved", "stopped"}, v.Igloo.Status)
}

// ListSharedWithMe lists the igloos the caller may look into.
func (s *Server) ListSharedWithMe(ctx context.Context, _ ListSharedWithMeRequestObject) (ListSharedWithMeResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return ListSharedWithMe401JSONResponse{unauthenticated}, nil
	}
	out := ListSharedWithMe200JSONResponse{Views: []SharedView{}}
	if s.sharing == nil {
		return out, nil
	}
	views, err := s.sharing.Views(ctx, session.UserID)
	if err != nil {
		return nil, err
	}
	for _, v := range views {
		may, err := s.looksInto(ctx, session, v, false)
		if err != nil {
			return nil, err
		}
		if !may {
			continue
		}
		one, err := s.sharedView(v)
		if err != nil {
			return nil, err
		}
		out.Views = append(out.Views, one)
	}
	return out, nil
}

// viewOfMine finds a view the caller may use now. Opening something in it is
// an attempt that a barrier records; the open page asking again is none.
func (s *Server) viewOfMine(ctx context.Context, id string, opening bool) (v sharing.View, found bool, err error) {
	session, ok := currentSession(ctx)
	if !ok || s.sharing == nil {
		return v, false, nil
	}
	v, err = s.sharing.View(ctx, session.UserID, id, opening)
	if errors.Is(err, sharing.ErrNotFound) {
		return s.guestView(ctx, session.UserID, id, opening)
	}
	if err != nil {
		return v, false, err
	}
	found, err = s.looksInto(ctx, session, v, opening)
	return v, found, err
}

// kindGuest is a sharing.View of an igloo whose live session the person joined.
const kindGuest = "guest"

// guestView shows a guest of the live session with the id its igloo's files,
// where their invitation has them (spec §12.19).
func (s *Server) guestView(ctx context.Context, user, id string, opening bool) (v sharing.View, found bool, err error) {
	if s.collab == nil {
		return v, false, nil
	}
	x, err := s.collab.Get(ctx, user, id, opening)
	if errors.Is(err, collab.ErrNotFound) {
		return v, false, nil
	}
	if err != nil {
		return v, false, err
	}
	a, in, err := s.collab.Guest(ctx, user, x.Igloo.ID)
	v = sharing.View{ID: x.ID, Kind: kindGuest, Level: sharing.LevelView, Igloo: x.Igloo, Owner: x.Owner, CreatedAt: x.StartedAt, ExpiresAt: a.EndsAt}
	return v, in && slices.Contains(a.Apps, collab.FilesApp), err
}

// GetSharedView is one of the igloos the caller may look into.
func (s *Server) GetSharedView(ctx context.Context, request GetSharedViewRequestObject) (GetSharedViewResponseObject, error) {
	if _, ok := currentSession(ctx); !ok {
		return GetSharedView401JSONResponse{unauthenticated}, nil
	}
	v, found, err := s.viewOfMine(ctx, request.View.String(), false)
	if err != nil || !found {
		return GetSharedView404JSONResponse(noShare), err
	}
	out, err := s.sharedView(v)
	return GetSharedView200JSONResponse(out), err
}

// EndSupportAccess ends the caller's own support access early.
func (s *Server) EndSupportAccess(ctx context.Context, request EndSupportAccessRequestObject) (EndSupportAccessResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return EndSupportAccess401JSONResponse{unauthenticated}, nil
	}
	if s.sharing == nil {
		return EndSupportAccess404JSONResponse(noShare), nil
	}
	igloo, err := s.sharing.EndSupport(ctx, session.UserID, request.View.String())
	if errors.Is(err, sharing.ErrNotFound) {
		return EndSupportAccess404JSONResponse(noShare), nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "support_access.end", TargetType: "igloo", TargetID: igloo, Outcome: audit.Success,
		Details: map[string]any{"session_id": request.View.String(), "reason": "ended"}})
	return EndSupportAccess204Response{}, nil
}

// OpenSharedView starts a saved igloo someone opens the share of, where an
// admin lets that happen (spec §12.14).
func (s *Server) OpenSharedView(ctx context.Context, request OpenSharedViewRequestObject) (OpenSharedViewResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return OpenSharedView401JSONResponse{unauthenticated}, nil
	}
	v, found, err := s.viewOfMine(ctx, request.View.String(), true)
	if err != nil || !found {
		return OpenSharedView404JSONResponse(noShare), err
	}
	out, err := s.sharedView(v)
	if err != nil {
		return nil, err
	}
	if out.Starts {
		ig, err := s.startIgloo(ctx, v.Igloo.ID.String(), audit.Event{Actor: s.auditActor(ctx, session), RequestID: RequestID(ctx),
			Details: map[string]any{"share_id": v.ID, "reason": "share_opened"}})
		_, busy := errors.AsType[*igloos.Busy](err)
		_, no := errors.AsType[*igloos.Refusal](err)
		if busy || no { // the refusal's own words are for the owner
			return OpenSharedView409JSONResponse{Error: "not_started", Message: "The igloo cannot start just now. Ask " + v.Owner + " to start it."}, nil
		}
		if err != nil {
			return nil, err
		}
		v.Igloo = ig
		if out, err = s.sharedView(v); err != nil {
			return nil, err
		}
	}
	return OpenSharedView200JSONResponse(out), nil
}

// lookingAt is the view and the clean path a request reads, or the refusal
// and its status. A hidden name is answered as one that does not exist.
func (s *Server) lookingAt(ctx context.Context, id string, asked *string) (v sharing.View, rel string, hidden func(string) bool, no *Error, status int, err error) {
	v, found, err := s.viewOfMine(ctx, id, true)
	if err != nil {
		return v, "", nil, nil, 0, err
	}
	if !found {
		return v, "", nil, &noShare, http.StatusNotFound, nil
	}
	if v.State() != sharing.Ready {
		return v, "", nil, new(notNow[v.State()]), http.StatusConflict, nil
	}
	if hidden, err = s.sharing.Hidden(); err != nil {
		return v, "", nil, nil, 0, err
	}
	rel = path.Clean("/" + deref(asked))[1:]
	if !utf8.ValidString(rel) || strings.ContainsRune(rel, 0) {
		return v, "", nil, &Error{Error: "invalid", Message: "That path can't be read."}, http.StatusBadRequest, nil
	}
	if hidden(rel) {
		return v, "", nil, &noFile, http.StatusNotFound, nil
	}
	return v, rel, hidden, nil, 0, nil
}

// readProblem maps an agent's refusal or silence for someone looking in.
func readProblem(err error) (*Error, int) {
	if refused, ok := errors.AsType[*agentapi.Refused](err); ok {
		if refused.Status == http.StatusNotFound {
			return &noFile, http.StatusNotFound
		}
		return &Error{Error: "invalid", Message: "That path can't be read: " + refused.Message + "."}, http.StatusBadRequest
	}
	return &Error{Error: "unreachable", Message: "The igloo does not answer just now. Try again in a minute."}, http.StatusConflict
}

// ListSharedFiles lists a folder of an igloo the caller may look into.
func (s *Server) ListSharedFiles(ctx context.Context, request ListSharedFilesRequestObject) (ListSharedFilesResponseObject, error) {
	if _, ok := currentSession(ctx); !ok {
		return ListSharedFiles401JSONResponse(unauthenticated), nil
	}
	v, rel, hidden, no, status, err := s.lookingAt(ctx, request.View.String(), request.Params.Path)
	if err != nil {
		return nil, err
	}
	if no == nil {
		l, err := s.igloos.SharedFiles(ctx, v.Igloo, rel)
		if err == nil {
			var out ListSharedFiles200JSONResponse
			l.Entries = slices.DeleteFunc(l.Entries, func(e agentapi.FileEntry) bool { return hidden(path.Join(rel, e.Name)) })
			raw, _ := json.Marshal(l) // the agent's own type
			return out, json.Unmarshal(raw, &out)
		}
		no, status = readProblem(err)
	}
	switch status {
	case http.StatusNotFound:
		return ListSharedFiles404JSONResponse(*no), nil
	case http.StatusBadRequest:
		return ListSharedFiles400JSONResponse{ErrorJSONResponse(*no)}, nil
	}
	return ListSharedFiles409JSONResponse(*no), nil
}

// ReadSharedFile shows the start of one file, and records that it was opened.
func (s *Server) ReadSharedFile(ctx context.Context, request ReadSharedFileRequestObject) (ReadSharedFileResponseObject, error) {
	if _, ok := currentSession(ctx); !ok {
		return ReadSharedFile401JSONResponse(unauthenticated), nil
	}
	v, rel, _, no, status, err := s.lookingAt(ctx, request.View.String(), request.Params.Path)
	if err != nil {
		return nil, err
	}
	if no == nil {
		f, err := s.igloos.SharedFile(ctx, v.Igloo, rel)
		if err == nil {
			if err := s.fileSeen(ctx, v, f); err != nil {
				return nil, err // no record, no file
			}
			return ReadSharedFile200JSONResponse{Path: f.Path, Size: f.Size, Modified: f.Modified, Binary: f.Binary, Truncated: f.Truncated, Text: f.Text}, nil
		}
		no, status = readProblem(err)
	}
	switch status {
	case http.StatusNotFound:
		return ReadSharedFile404JSONResponse(*no), nil
	case http.StatusBadRequest:
		return ReadSharedFile400JSONResponse{ErrorJSONResponse(*no)}, nil
	}
	return ReadSharedFile409JSONResponse(*no), nil
}

// fileSeen audits a file someone opened, before they get it.
func (s *Server) fileSeen(ctx context.Context, v sharing.View, f agentapi.FileContent) error {
	e := s.adminEvent(ctx)
	e.Action, e.TargetType, e.TargetID, e.Outcome = "share.view", "igloo", v.Igloo.ID.String(), audit.Success
	e.Details = map[string]any{"owner": v.Igloo.OwnerID.String(), "path": f.Path, "bytes": f.Size}
	switch v.Kind {
	case sharing.KindSupport:
		e.Action, e.Details["session_id"] = "support_access.view", v.ID
	case kindGuest:
		e.Action, e.Details["session_id"] = "collab.view", v.ID
	default:
		e.Details["share_id"] = v.ID
	}
	if s.audit != nil {
		if err := s.audit.Write(ctx, e); err != nil {
			return fmt.Errorf("sharing: the view was not audited: %w", err)
		}
	}
	return s.sharing.Viewed(ctx, v)
}

// ListSharedCommits lists the last commits of the repository that holds a
// folder: the folder directly under the work folder, where Iglu clones.
func (s *Server) ListSharedCommits(ctx context.Context, request ListSharedCommitsRequestObject) (ListSharedCommitsResponseObject, error) {
	if _, ok := currentSession(ctx); !ok {
		return ListSharedCommits401JSONResponse(unauthenticated), nil
	}
	v, rel, _, no, status, err := s.lookingAt(ctx, request.View.String(), request.Params.Path)
	if err != nil {
		return nil, err
	}
	if no == nil {
		repo, _, _ := strings.Cut(rel, "/")
		l, err := s.igloos.SharedLog(ctx, v.Igloo, repo)
		if err == nil {
			out := ListSharedCommits200JSONResponse{}
			raw, _ := json.Marshal(l) // the agent's own type
			return out, json.Unmarshal(raw, &out)
		}
		no, status = readProblem(err)
	}
	switch status {
	case http.StatusNotFound:
		return ListSharedCommits404JSONResponse(*no), nil
	case http.StatusBadRequest:
		return ListSharedCommits400JSONResponse{ErrorJSONResponse(*no)}, nil
	}
	return ListSharedCommits409JSONResponse(*no), nil
}

// opensWorkspace is whether support access asks for more than the files,
// which waits for a second admin (spec §20).
func opensWorkspace(_ context.Context, _ *Server, _ string, body []byte) (bool, error) {
	var in struct {
		Level string `json:"level"`
	}
	_ = json.Unmarshal(body, &in) // not a request: the operation refuses it
	return in.Level == sharing.LevelWorkspace, nil
}

// StartSupportAccess lets support staff look into someone's igloo (spec §20).
// With level workspace it runs once a second admin approved it.
func (s *Server) StartSupportAccess(ctx context.Context, request StartSupportAccessRequestObject) (StartSupportAccessResponseObject, error) {
	if s.igloos == nil || s.sharing == nil {
		return nil, errNoIgloos
	}
	session, _ := currentSession(ctx) // the guard admitted it, so there is one
	b := request.Body
	if b == nil || !b.Level.Valid() {
		return StartSupportAccess400JSONResponse{ErrorJSONResponse{Error: "bad_request", Message: "Send a level, a reason and how many minutes."}}, nil
	}
	reason, workspace, secret := strings.TrimSpace(b.Reason), string(b.Level) == sharing.LevelWorkspace, deref(b.SecurityInvestigation)
	if n := utf8.RuneCountInString(reason); n < 10 || n > 500 || !utf8.ValidString(reason) {
		return StartSupportAccess422JSONResponse{Error: "invalid", Message: "Give a reason of 10 to 500 characters.", Details: &map[string]any{"field": "reason"}}, nil
	}
	ig, see, may, err := s.iglooFor(ctx, session, request.Igloo.String(), "igloos.support_access")
	switch {
	case err != nil:
		return nil, err
	case !see:
		return StartSupportAccess404JSONResponse(noIgloo.body), nil
	case !may:
		return StartSupportAccess403JSONResponse{Error: "forbidden", Message: "Denied: this needs igloos.support_access for the igloo's owner."}, nil
	case ig.OwnerID.String() == session.UserID:
		return StartSupportAccess409JSONResponse{Error: "own", Message: "This is your own igloo. Open it from My igloos."}, nil
	case ig.Status == "quarantined" || ig.Status == "deleting":
		return StartSupportAccess409JSONResponse{Error: "quarantined", Message: "This igloo is in quarantine or being deleted. Security has a viewer of its own for quarantined igloos."}, nil
	}
	if workspace {
		if admin, err := s.isAdmin(ctx, session); err != nil {
			return nil, err
		} else if !admin {
			return StartSupportAccess403JSONResponse{Error: "forbidden", Message: "Denied: only someone with the admin role for the whole organisation can open another person's workspace. You can look at its files."}, nil
		}
	}
	if secret {
		if _, _, investigates, err := s.iglooFor(ctx, session, ig.ID.String(), "forensics.export"); err != nil {
			return nil, err
		} else if !investigates {
			return StartSupportAccess403JSONResponse{Error: "forbidden", Message: "Denied: only forensics.export holders may look into an igloo without telling its owner."}, nil
		}
		if workspace {
			// Whoever approves or reads change requests would find this one, also
			// with a role they can switch on.
			held, err := s.roles.Effective(roles.AsActivated(ctx), ig.OwnerID.String(), true)
			if err != nil {
				return nil, err
			}
			if slices.Contains(held.Names(), "changes.approve") || slices.Contains(held.Names(), "policies.read") {
				return StartSupportAccess409JSONResponse{Error: "owner_would_know", Message: "The owner can see change requests, so they would see this one. Look at the igloo's files instead, which needs no approval."}, nil
			}
		}
	}
	v, err := s.sharing.StartSupport(ctx, sharing.Support{Igloo: ig.ID, User: session.UserID, Level: string(b.Level), Reason: reason, Security: secret, For: time.Duration(b.Minutes) * time.Minute})
	if no, ok := errors.AsType[*sharing.Problem](err); ok {
		return StartSupportAccess422JSONResponse{Error: "invalid", Message: no.Message, Details: &map[string]any{"field": no.Field}}, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "support_access.start", TargetType: "igloo", TargetID: ig.ID.String(), Outcome: audit.Success,
		Details: map[string]any{"owner": ig.OwnerID.String(), "session_id": v.ID, "level": v.Level, "reason": reason, "minutes": b.Minutes, "security_investigation": secret, "owner_told": !secret}})
	if !secret {
		what := "can look at the files of "
		if workspace {
			what = "can open the workspace of "
		}
		s.tell(ctx, []string{ig.OwnerID.String()}, notify.Notice{Kind: notify.IglooSupportAccess, Severity: "warning", Link: "/igloos/" + ig.ID.String(),
			Title: session.DisplayName + " " + what + ig.Name + " for " + minutes(b.Minutes), Body: "Support access. Reason: " + reason})
	}
	out, err := s.sharedView(v)
	return StartSupportAccess201JSONResponse(out), err
}

func minutes(n int) string {
	switch n {
	case 60:
		return "1 hour"
	case 120:
		return "2 hours"
	}
	return fmt.Sprintf("%d minutes", n)
}
