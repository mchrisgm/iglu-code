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
	"time"

	"github.com/mchrisgm/iglu-code/internal/downloads"
	"github.com/mchrisgm/iglu-code/internal/entitlements"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/notify"
)

// duplicating is what a session may do about duplicating an igloo (spec
// §25.1), as the owner's policies say now.
type duplicating struct {
	level string
	// admin: someone acts for the organisation, not for themselves, so they
	// say why, sign in again and the owner hears of it.
	admin bool
	// no is why they may not; nil when they may.
	no *refused
	// leave is the owner's open request for it, or the approval they have.
	leave *downloads.Request
}

// duplicateRights reads the owner's rights and what they let the session do.
// may is iglooFor's answer for igloos.control, which is yes for every owner.
func (s *Server) duplicateRights(ctx context.Context, session identity.Session, ig igloos.Igloo, may bool) (map[string]entitlements.Field, duplicating, error) {
	owner := ig.OwnerID.String()
	ents, err := s.entitlements.For(ctx, owner)
	if err != nil {
		return nil, duplicating{}, err
	}
	ents = entitlements.ForKind(ents, ig.WorkspaceKind)
	d, mine := duplicating{level: entitled[string](ents, "features.duplicate")}, owner == session.UserID
	forbid := func(code, message string) *refused {
		return &refused{status: http.StatusForbidden, body: Error{Error: code, Message: message}}
	}
	switch {
	case d.level != "admin_only" && d.level != "approval":
		d.level, d.no = "off", forbid("duplicate_off", "Duplicating is off for this igloo: the policies of its owner don't allow it.")
	case d.level == "approval" && mine:
		if s.downloads == nil {
			d.no = &noDownload
			break
		}
		if d.leave, err = s.downloads.DuplicateLeave(ctx, ig.ID.String(), owner); err != nil {
			return nil, d, err
		}
		switch {
		case d.leave == nil:
			d.no = forbid("approval_needed", "Your policies ask for an approval each time you duplicate an igloo. Ask for one first.")
		case d.leave.Status == "pending":
			d.no = forbid("approval_waiting", "Your request to duplicate this igloo waits for a decision.")
		}
	default:
		d.admin = true
		if mine { // being the owner is not enough
			if _, may, err = s.asAdmin(ctx, session, ig, "igloos.control"); err != nil {
				return nil, d, err
			}
		}
		if !may {
			d.no = forbid("duplicate_admin_only", "Only an admin with igloos.control can duplicate this igloo.")
		}
	}
	return ents, d, nil
}

// GetDuplicateChoices gives the Duplicate dialog what it starts from.
func (s *Server) GetDuplicateChoices(ctx context.Context, request GetDuplicateChoicesRequestObject) (GetDuplicateChoicesResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return notSignedIn, nil
	}
	ig, see, may, err := s.iglooFor(ctx, session, request.Id.String(), "igloos.control")
	if err != nil {
		return nil, err
	}
	if !see {
		return noIgloo, nil
	}
	ents, d, err := s.duplicateRights(ctx, session, ig, may)
	if err != nil {
		return nil, err
	}
	out := GetDuplicateChoices200JSONResponse{Level: DuplicateChoicesLevel(d.level), AsAdmin: d.admin, DiskGb: 1,
		Settings: map[string]any{}, Adjusted: []string{}, Runtimes: map[string]string{}, Data: []string{}, SavePoints: []CopyPoint{}}
	allowed, err := s.mayUseTemplate(ctx, ig.OwnerID.String(), ents, ig.TemplateID)
	if err != nil {
		return nil, err
	}
	if d.no == nil && (!allowed || !mayHave(ents, ig.WorkspaceKind)) {
		d.no = &refused{body: Error{Error: "template_not_allowed", Message: "The igloo's owner may no longer use its template, so it can't be duplicated."}}
	}
	if d.leave != nil && d.leave.Status == "approved" {
		out.ApprovedUntil = d.leave.LinkExpiresAt
	}
	if d.no == nil {
		var busy *igloos.Busy
		var no *igloos.Refusal
		switch err := igloos.Copyable(ig, "duplicated"); {
		case errors.As(err, &busy):
			d.no = new(copyBusy(busy))
		case errors.As(err, &no):
			d.no = &refused{body: Error{Error: no.Code, Message: no.Message}}
		}
	}
	if out.May = d.no == nil; !out.May {
		out.Code, out.Why = new(DuplicateChoicesCode(d.no.body.Error)), &d.no.body.Message
		return out, nil
	}

	var own map[string]json.RawMessage
	if err := json.Unmarshal(ig.SettingsJson, &own); err != nil {
		return nil, err
	}
	if out.Settings, err = withinRights(ents, stored(own)); err != nil {
		return nil, err
	}
	for key, raw := range own {
		if now, _ := out.Settings[key].(json.RawMessage); !sameJSON(raw, now) {
			out.Adjusted = append(out.Adjusted, key)
		}
	}
	slices.Sort(out.Adjusted)
	if out.Runtimes, err = s.keptRuntimes(ctx, ents, ig.WorkspaceKind, ig.RuntimesJson); err != nil {
		return nil, err
	}
	attached, err := s.dataAccess.Attachments(ctx, ig.ID.String())
	if err != nil {
		return nil, err
	}
	for _, a := range attached {
		out.Data = append(out.Data, a.Source)
	}
	if s.jobs != nil {
		all, _, err := s.jobs.Of(ctx, ig)
		if err != nil {
			return nil, err
		}
		out.Jobs = len(all)
	}
	from, err := s.igloos.CopyChoices(ctx, ig)
	if err != nil {
		return nil, err
	}
	out.NeedsStop, out.DiskGb = from.NeedsStop, from.DiskGB
	for _, p := range from.SavePoints {
		to := CopyPoint{Name: p.Name, Note: p.Note, Kind: CopyPointKind(p.Kind), DiskGb: p.DiskGB, Usable: p.Why == ""}
		if p.Why != "" {
			to.Why = new(CopyPointWhy(p.Why))
		}
		if !p.Taken.IsZero() {
			to.TakenAt = &p.Taken
		}
		out.SavePoints = append(out.SavePoints, to)
	}
	return out, nil
}

// sameJSON says whether two values are the same, however they are written.
func sameJSON(a, b json.RawMessage) bool {
	var x, y any
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		return false
	}
	one, _ := json.Marshal(x)
	two, _ := json.Marshal(y)
	return string(one) == string(two)
}

// keptRuntimes are the language versions of an igloo of a kind that its owner
// may still have (spec §12.22), as a create asks for them.
func (s *Server) keptRuntimes(ctx context.Context, ents map[string]entitlements.Field, kind string, chosen []byte) (map[string]string, error) {
	var have map[string]struct {
		Version string `json:"version"`
	}
	_ = json.Unmarshal(chosen, &have) // written by Iglu
	offers, err := s.runtimeOffers(ctx, ents["runtimes.allowed"].Value, ents, kind)
	out := map[string]string{}
	for _, o := range offers {
		for _, v := range o.Versions {
			if have[o.Lang].Version == v.Version {
				out[o.Lang] = v.Version
			}
		}
	}
	return out, err
}

func copyBusy(b *igloos.Busy) refused {
	return refused{status: http.StatusConflict, body: Error{Error: "busy",
		Message: "The igloo is " + b.Status + " just now. It can be duplicated while it is running, stopped or saved."}}
}

// DuplicateIgloo makes a new igloo that is a copy of one (spec §25.1).
func (s *Server) DuplicateIgloo(ctx context.Context, request DuplicateIglooRequestObject) (DuplicateIglooResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return refusedAnswer(refused{status: http.StatusUnauthorized, body: Error(unauthenticated)})
	}
	b := request.Body
	if b == nil || b.Name == "" || b.Settings != nil && len(*b.Settings) > 200 || b.Data != nil && len(*b.Data) > 50 || len(deref(b.SavePoint)) > 64 {
		return refusedAnswer(refused{status: http.StatusBadRequest, body: Error{Error: "bad_request",
			Message: "Send the new igloo's name and, if any are changed, the settings as an object of at most 200 entries."}})
	}
	raw, err := json.Marshal(b)
	if err != nil {
		return nil, err
	}
	id := request.Id.String()
	sum := sha256.Sum256(append([]byte(id), raw...))
	return s.once(ctx, session.UserID, request.Params.IdempotencyKey, "duplicate", "sha256:"+hex.EncodeToString(sum[:]), func() (int, []byte, error) {
		a, err := s.duplicateIgloo(ctx, session, id, *b)
		return a.status, a.body, err
	})
}

func (s *Server) duplicateIgloo(ctx context.Context, session identity.Session, id string, b DuplicateIglooJSONRequestBody) (answer, error) {
	ig, see, may, err := s.iglooFor(ctx, session, id, "igloos.control")
	if err != nil {
		return answer{}, err
	}
	if !see {
		return refusedAnswer(noIgloo)
	}
	ents, d, err := s.duplicateRights(ctx, session, ig, may)
	if err != nil {
		return answer{}, err
	}
	reason := strings.TrimSpace(deref(b.Reason))
	switch {
	case d.no != nil:
		return refusedAnswer(*d.no)
	case d.admin && time.Since(session.AuthenticatedAt) > s.stepUpWindow():
		return refusedAnswer(stepUpRequired)
	case d.admin && (reason == "" || len(reason) > 2000):
		return refusedAnswer(refused{status: http.StatusUnprocessableEntity, body: Error{Error: "invalid", Message: "Say why you duplicate this igloo, in up to 2,000 characters."},
			details: map[string]any{"field": "reason"}})
	}
	n, err := s.igloos.Duplicate(ctx, ig, deref(b.SavePoint), deref(b.Stop))
	var busy *igloos.Busy
	var no *igloos.Refusal
	switch {
	case errors.As(err, &busy):
		return refusedAnswer(copyBusy(busy))
	case errors.As(err, &no):
		return refusedAnswer(refused{status: http.StatusConflict, body: Error{Error: no.Code, Message: no.Message}})
	case err != nil:
		return answer{}, err
	}
	n.Name, n.CopyJobs, n.BillingGroup = b.Name, deref(b.CopyJobs), text(b.BillingGroup)
	if b.Description != nil {
		n.Description = *b.Description
	}
	if d.admin {
		n.Reason = reason
	} else {
		n.ApprovedFor = session.UserID
	}
	if n.BillingGroup == "" && ig.BillingGroupID.Valid {
		// The team the igloo is billed to, while its owner may still choose it.
		if _, not, err := s.pickBilling(ctx, n.Owner, ents, ig.BillingGroupID.String()); err != nil {
			return answer{}, err
		} else if not == nil {
			n.BillingGroup = ig.BillingGroupID.String()
		}
	}
	versions := deref(b.Runtimes)
	if b.Runtimes == nil {
		if versions, err = s.keptRuntimes(ctx, ents, ig.WorkspaceKind, ig.RuntimesJson); err != nil {
			return answer{}, err
		}
	}
	a, err := s.createIgloo(ctx, n, deref(b.Settings), versions, deref(b.Data))
	if err == nil && a.status == http.StatusAccepted && n.Owner != session.UserID {
		s.tell(ctx, []string{n.Owner}, notify.Notice{Kind: notify.IglooDuplicated, Severity: "warning", Link: "/igloos/" + ig.ID.String(),
			Title: cmp.Or(session.DisplayName, "An admin") + " duplicated your igloo " + ig.Name, Body: "The copy is " + n.Name + ", and it is yours. The reason given: " + reason})
	}
	return a, err
}

// RequestDuplicate asks for leave to duplicate the caller's igloo once.
func (s *Server) RequestDuplicate(ctx context.Context, request RequestDuplicateRequestObject) (RequestDuplicateResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return notSignedIn, nil
	}
	if s.igloos == nil || s.downloads == nil {
		return noIgloo, nil
	}
	ig, err := s.igloos.Get(ctx, request.Id.String())
	if errors.Is(err, igloos.ErrNotFound) || err == nil && ig.OwnerID.String() != session.UserID {
		return noIgloo, nil
	}
	if err != nil {
		return nil, err
	}
	_, d, err := s.duplicateRights(ctx, session, ig, false)
	if err != nil {
		return nil, err
	}
	if d.level != "approval" {
		return refused{status: http.StatusConflict, body: Error{Error: "not_under_approval", Message: "Your policies don't let you ask for this: duplicating is off, or for admins only."}}, nil
	}
	req, err := s.downloads.AskDuplicate(ctx, downloads.Ask{IglooID: ig.ID.String(), IglooName: ig.Name, RequesterID: session.UserID, Justification: request.Body.Reason})
	if r, ok := downloadRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, downloadEvent("duplicate.request", req))
	return RequestDuplicate201JSONResponse(downloadRow(req)), nil
}

func (a answer) VisitDuplicateIglooResponse(w http.ResponseWriter) error       { return a.write(w) }
func (r refused) VisitGetDuplicateChoicesResponse(w http.ResponseWriter) error { return r.write(w) }
func (r refused) VisitRequestDuplicateResponse(w http.ResponseWriter) error    { return r.write(w) }
