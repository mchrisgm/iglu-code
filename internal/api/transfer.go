package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/mchrisgm/iglu-code/internal/barriers"
	"github.com/mchrisgm/iglu-code/internal/entitlements"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/registry"
	"github.com/mchrisgm/iglu-code/internal/source"
	"github.com/mchrisgm/iglu-code/internal/ticketing"
)

// transferring is what a session may do about giving an igloo away (spec
// §25.2), as the owner's policies say now.
type transferring struct {
	level string
	// admin: someone acts for the organisation, so they say why, sign in
	// again and the owner hears of it.
	admin bool
	// no is why they may not; nil when they may.
	no *refused
}

// transferRights says who may offer an igloo to someone: an admin with
// igloos.transfer_any always, its owner when their policies say so.
func (s *Server) transferRights(ctx context.Context, session identity.Session, ig igloos.Igloo) (transferring, error) {
	ents, err := s.entitlements.For(ctx, ig.OwnerID.String())
	if err != nil {
		return transferring{}, err
	}
	t := transferring{level: entitled[string](ents, "features.transfer")}
	if t.level != "admin_only" && t.level != "approval" {
		t.level = "off"
	}
	mine := ig.OwnerID.String() == session.UserID
	if mine && t.level == "approval" {
		return t, nil
	}
	if _, t.admin, err = s.asAdmin(ctx, session, ig, "igloos.transfer_any"); err != nil || t.admin {
		return t, err
	}
	t.no = &refused{status: http.StatusForbidden, body: Error{Error: "transfer_admin_only", Message: "Only an admin with igloos.transfer_any can transfer this igloo."}}
	if mine && t.level == "off" {
		t.no.body = Error{Error: "transfer_off", Message: "Your policies don't let you transfer an igloo. An admin can do it for you."}
	}
	return t, nil
}

// transferStop is the barrier an igloo would cross on its way to someone.
// It is the owner's: that an admin or an exempt owner may reach both sides
// does not let their files across.
func (s *Server) transferStop(ctx context.Context, session identity.Session, ig igloos.Igloo, to string) (*barriers.Stop, error) {
	if s.barriers == nil {
		return nil, nil
	}
	owner, other := ig.OwnerID.String(), to
	if session.UserID == to {
		other = owner
	}
	on := barriers.Resource{Kind: barriers.Igloo, ID: ig.ID.String()}
	if session.UserID != "" { // else the ticketing tool decided, and names someone Iglu does not know
		if stop, err := s.barrierStop(ctx, session, other, barriers.Transfer, on); err != nil || stop != nil {
			return stop, err
		}
	}
	stop, err := s.barriers.Check(ctx, owner, to, on)
	if err != nil || stop == nil {
		return nil, err
	}
	return stop, s.stopped(ctx, session, stop, other, barriers.Transfer, map[string]any{"mode": stop.Mode, "owner": owner})
}

// checkTransfer is the pre-check of a transfer (spec §25.2): whether an
// igloo can go to someone, and what they get. session is whoever reads it.
func (s *Server) checkTransfer(ctx context.Context, session identity.Session, ig igloos.Igloo, to string) (igloos.Recipient, TransferCheck, error) {
	r := igloos.Recipient{ID: to, Was: ig.SettingsJson}
	c := TransferCheck{Repos: []TransferRepo{}, Settings: []TransferSetting{}, Data: []string{}}
	no := func(code, why string) (igloos.Recipient, TransferCheck, error) {
		c.Ok, c.Code, c.Why = false, new(TransferCheckCode(code)), &why
		return r, c, nil
	}
	owner := ig.OwnerID.String()
	if to == owner {
		return no("own", "The igloo is theirs already.")
	}
	stop, err := s.transferStop(ctx, session, ig, to)
	if err != nil {
		return r, c, err
	} else if stop != nil {
		return no("barrier", "An information barrier ("+stop.Name+") keeps this igloo from them.")
	}

	ents, err := s.entitlements.For(ctx, to)
	if err != nil {
		return r, c, err
	}
	ents = entitlements.ForKind(ents, ig.WorkspaceKind)
	var own map[string]json.RawMessage
	if err := json.Unmarshal(ig.SettingsJson, &own); err != nil {
		return r, c, err
	}
	if r.Settings, err = s.settingsFor(ctx, to, ents, own); err != nil {
		return r, c, err
	}
	for key, raw := range own {
		if strings.HasPrefix(key, "data.") || strings.HasPrefix(key, "secrets.") {
			continue // the owner's own access, which never goes along
		}
		if now := r.Settings[key]; !sameJSON(raw, now) {
			d, _ := registry.Lookup(key)
			c.Settings = append(c.Settings, TransferSetting{Key: key, Label: d.Label, Unit: d.Unit, Before: raw, After: now})
		}
	}
	slices.SortFunc(c.Settings, func(a, b TransferSetting) int { return strings.Compare(a.Key, b.Key) })
	if r.BillingGroup, _, err = s.pickBilling(ctx, to, ents, ""); err != nil {
		return r, c, err
	}
	r.MaxIgloos = entitled[int](ents, "igloos.max_igloos")

	c.Name, err = s.igloos.CanTake(ctx, ig, r)
	refusal, full := errors.AsType[*igloos.Refusal](err)
	if err != nil && !full {
		return r, c, err
	}
	if full && refusal.Code == "not_active" { // nobody to check the rest for
		return no(refusal.Code, refusal.Message)
	}
	data, err := s.leftBehind(ctx, session, ig, &c)
	if err != nil {
		return r, c, err
	}
	missing := s.repoAccess(ctx, ig, to, &c)
	if s.settings != nil {
		if err := s.settings.Decode("igloos.transfer_requires_repo_access", &c.ReposRequired); err != nil {
			return r, c, err
		}
	}
	r.Checks = map[string]any{"name": c.Name, "settings": c.Settings, "repos": c.Repos, "jobs": c.Jobs, "sites": c.Sites, "data": data}
	was, now := settingInt(own, "igloos.disk_gb"), settingInt(r.Settings, "igloos.disk_gb")
	allowed, err := s.mayUseTemplate(ctx, to, ents, ig.TemplateID)
	switch {
	case err != nil:
		return r, c, err
	case !allowed || !mayHave(ents, ig.WorkspaceKind):
		return no("template_not_allowed", "They may not use the igloo's template.")
	case now < was:
		return no("disk_too_large", fmt.Sprintf("Its disk has %d GB and they may have %d. A disk can't be made smaller.", was, now))
	case full:
		return no(refusal.Code, refusal.Message)
	case c.ReposRequired && missing:
		return no("repo_access", "They need access to all of its repositories first.")
	}
	c.Ok = true
	return r, c, nil
}

// settingsFor are an igloo's settings as someone else may have them. An AI
// provider they may not choose, or have not accepted the policy of, goes,
// and so does a package profile with credentials that are not for them.
func (s *Server) settingsFor(ctx context.Context, user string, ents map[string]entitlements.Field, own map[string]json.RawMessage) (map[string]json.RawMessage, error) {
	held, err := withinRights(ents, stored(own))
	if err != nil {
		return nil, err
	}
	out := make(map[string]json.RawMessage, len(held))
	for key, v := range held {
		out[key], _ = v.(json.RawMessage) // as withinRights gives them
	}
	keep := func(key string, bad func(id string) (bool, error)) error {
		var chosen, left []string
		if json.Unmarshal(out[key], &chosen) != nil || len(chosen) == 0 {
			return nil
		}
		left = []string{}
		for _, id := range chosen {
			if no, err := bad(id); err != nil {
				return err
			} else if !no {
				left = append(left, id)
			}
		}
		out[key], err = json.Marshal(left)
		return err
	}
	if err := keep("ai.ai_providers", func(id string) (bool, error) {
		no, err := s.aiViolations(ctx, user, ents, []string{id})
		return len(no) > 0, err
	}); err != nil {
		return nil, err
	}
	return out, keep("packages.package_profiles", func(id string) (bool, error) {
		locked, err := s.igloos.LockedProfiles(ctx, []string{id}, entitled[[]string](ents, "secrets.secret_names"))
		return locked[id] != nil, err
	})
}

// leftBehind notes what of an igloo does not go to its new owner, and returns
// the slugs of its data sources. Someone other than its owner reads those
// they can find in the catalogue, and how many more there are. Someone Iglu
// does not know, who decided in a ticket, finds none.
func (s *Server) leftBehind(ctx context.Context, session identity.Session, ig igloos.Igloo, c *TransferCheck) ([]string, error) {
	attached, err := s.dataAccess.Attachments(ctx, ig.ID.String())
	if err != nil {
		return nil, err
	}
	all, mine, found := []string{}, ig.OwnerID.String() == session.UserID, map[string]bool{}
	if len(attached) > 0 && !mine && session.UserID != "" {
		v, err := s.dataCheck.View(ctx, session.UserID)
		if err != nil {
			return nil, err
		}
		for _, src := range v.Sources {
			granted := len(v.Grants[src.Slug]) > 0
			found[src.Slug] = src.Enabled && !v.Barred[src.Slug] && (granted || len(v.Options[src.Slug]) > 0 || src.Discoverable)
		}
	}
	for _, a := range attached {
		all = append(all, a.Source)
		if mine || found[a.Source] {
			c.Data = append(c.Data, a.Source)
		} else {
			c.DataHidden++
		}
	}
	if s.jobs != nil {
		jobs, _, err := s.jobs.Of(ctx, ig)
		if err != nil {
			return nil, err
		}
		c.Jobs = len(jobs)
	}
	if s.hosting != nil {
		sites, _, err := s.hosting.Of(ctx, ig.ID)
		if err != nil {
			return nil, err
		}
		c.Sites = len(sites)
	}
	points, err := s.igloos.ProgramPoints(ctx, ig)
	c.ProgramPoints = len(points)
	return all, err
}

// repoAccess notes which of an igloo's repositories someone reaches with
// their own accounts, and whether any is missing or could not be checked.
func (s *Server) repoAccess(ctx context.Context, ig igloos.Igloo, to string, c *TransferCheck) (missing bool) {
	for _, r := range igloo(ig).Repos {
		access := RepoAccessUnknown
		if s.source != nil {
			switch _, err := s.source.Repo(ctx, to, string(r.Provider), r.Repo); {
			case err == nil:
				access = RepoAccessYes
			case errors.Is(err, source.ErrNoRepo):
				access = RepoAccessNo
			}
		}
		missing = missing || access != RepoAccessYes
		c.Repos = append(c.Repos, TransferRepo{Provider: r.Provider, Repo: r.Repo, Access: access})
	}
	return missing
}

// transferOffer is an offer as someone sees it. manages: they may transfer
// the owner's igloos as an admin.
func transferOffer(o igloos.Offer, session identity.Session, manages bool) TransferOffer {
	t := o.TransferOffer
	named := func(id openapi_types.UUID, name string) NamedRef { return NamedRef{Id: id, Name: name} }
	out := TransferOffer{Id: t.ID.Bytes, IglooId: t.IglooID.Bytes, IglooName: o.IglooName, Message: t.Message, Status: TransferOfferStatus(t.Status),
		From: named(t.FromUserID.Bytes, o.FromName), To: named(t.ToUserID.Bytes, o.ToName), By: named(t.OfferedBy.Bytes, o.ByName),
		Problem: optional(t.Problem), CreatedAt: t.CreatedAt.Time, ExpiresAt: t.ExpiresAt.Time}
	switch {
	case igloos.HandingOver(o):
		out.Status = TransferOfferStatusHandingOver
	case t.Status == "open" && !t.ExpiresAt.Time.After(time.Now()): // the next pass closes it
		out.Status = TransferOfferStatusExpired
	case t.Status == "open":
		out.MayWithdraw = manages || t.OfferedBy.String() == session.UserID
	}
	return out
}

// transferable is why an igloo's state keeps it from being transferred.
func (s *Server) transferable(ctx context.Context, ig igloos.Igloo) (*refused, error) {
	err := s.igloos.Transferable(ctx, ig)
	if r, ok := transferRefusal(err); ok {
		return &r, nil
	}
	return nil, err
}

func transferRefusal(err error) (refused, bool) {
	if busy, ok := errors.AsType[*igloos.Busy](err); ok {
		return refused{status: http.StatusConflict, body: Error{Error: "busy",
			Message: "The igloo is " + busy.Status + " just now. It can be transferred while it is running, stopped, saved or archived."}}, true
	}
	if no, ok := errors.AsType[*igloos.Refusal](err); ok {
		return refused{status: http.StatusConflict, body: Error{Error: no.Code, Message: no.Message}}, true
	}
	if errors.Is(err, igloos.ErrNoOffer) {
		return refused{status: http.StatusConflict, body: Error{Error: "closed", Message: "This offer is closed."}}, true
	}
	return refused{}, false
}

// GetTransferChoices gives the Transfer dialog what it starts from.
func (s *Server) GetTransferChoices(ctx context.Context, request GetTransferChoicesRequestObject) (GetTransferChoicesResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return notSignedIn, nil
	}
	ig, see, _, err := s.iglooFor(ctx, session, request.Id.String(), "igloos.transfer_any")
	if err != nil {
		return nil, err
	}
	if !see {
		return noIgloo, nil
	}
	t, err := s.transferRights(ctx, session, ig)
	if err != nil {
		return nil, err
	}
	out := GetTransferChoices200JSONResponse{Level: TransferChoicesLevel(t.level), AsAdmin: t.admin}
	o, err := s.igloos.OfferOn(ctx, ig.ID)
	if err != nil {
		return nil, err
	}
	if o != nil {
		out.Offer = new(transferOffer(*o, session, t.admin))
	}
	if t.no == nil {
		if t.no, err = s.transferable(ctx, ig); err != nil {
			return nil, err
		}
	}
	if t.no == nil && o != nil {
		t.no = &refused{body: Error{Error: "offered", Message: "This igloo is offered to " + o.ToName + " already."}}
	}
	if out.May = t.no == nil; !out.May {
		out.Code, out.Why = new(TransferChoicesCode(t.no.body.Error)), &t.no.body.Message
		return out, nil
	}
	if to := request.Params.To; to != nil {
		_, c, err := s.checkTransfer(ctx, session, ig, to.String())
		if err != nil {
			return nil, err
		}
		out.Check = &c
	}
	return out, nil
}

// FindTransferPeople lets whoever may offer an igloo find who to offer it
// to: id and name only, active, and never across a barrier.
func (s *Server) FindTransferPeople(ctx context.Context, request FindTransferPeopleRequestObject) (FindTransferPeopleResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return notSignedIn, nil
	}
	ig, see, _, err := s.iglooFor(ctx, session, request.Id.String(), "igloos.transfer_any")
	if err != nil {
		return nil, err
	}
	if !see {
		return noIgloo, nil
	}
	if t, err := s.transferRights(ctx, session, ig); err != nil {
		return nil, err
	} else if t.no != nil {
		return *t.no, nil
	}
	q := strings.TrimSpace(request.Params.Q)
	if n := utf8.RuneCountInString(q); n < 2 || n > 100 {
		return refused{status: http.StatusUnprocessableEntity, body: Error{Error: "invalid", Message: "Type at least 2 characters of a name."}}, nil
	}
	users, _, err := s.identity.Users(ctx, identity.UserFilter{Query: q, Status: "active", Everywhere: true})
	if err != nil {
		return nil, err
	}
	out, owner := FindTransferPeople200JSONResponse{People: []NamedRef{}}, ig.OwnerID.String()
	on := barriers.Resource{Kind: barriers.Igloo, ID: ig.ID.String()}
	for _, u := range users {
		if u.ID == owner {
			continue
		}
		stop, err := s.barrierBetween(ctx, session, u.ID, on)
		if err == nil && stop == nil && s.barriers != nil {
			stop, err = s.barriers.Check(ctx, owner, u.ID, on)
		}
		if err != nil {
			return nil, err
		} else if stop != nil {
			continue
		}
		id, err := uuid.Parse(u.ID)
		if err != nil {
			return nil, err
		}
		if out.People = append(out.People, NamedRef{Id: id, Name: u.Name}); len(out.People) == 20 {
			break
		}
	}
	return out, nil
}

// OfferTransfer offers the caller's own igloo to someone (spec §25.2).
func (s *Server) OfferTransfer(ctx context.Context, request OfferTransferRequestObject) (OfferTransferResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return notSignedIn, nil
	}
	ig, see, _, err := s.iglooFor(ctx, session, request.Id.String(), "igloos.transfer_any")
	if err != nil {
		return nil, err
	}
	if !see {
		return noIgloo, nil
	}
	t, err := s.transferRights(ctx, session, ig)
	switch {
	case err != nil:
		return nil, err
	case t.no != nil:
		return *t.no, nil
	case t.admin:
		return refused{status: http.StatusForbidden, body: Error{Error: "transfer_admin_only", Message: "Transfer this igloo as an admin, with a reason."}}, nil
	}
	o, no, err := s.offerTransfer(ctx, session, ig, request.Body.To.String(), deref(request.Body.Message))
	if err != nil {
		return nil, err
	} else if no != nil {
		return *no, nil
	}
	return OfferTransfer201JSONResponse(transferOffer(o, session, false)), nil
}

// OfferTransferAsAdmin offers someone's igloo to another person. The guard
// checked igloos.transfer_any, the sign-in and the barrier to its owner.
func (s *Server) OfferTransferAsAdmin(ctx context.Context, request OfferTransferAsAdminRequestObject) (OfferTransferAsAdminResponseObject, error) {
	if s.igloos == nil {
		return noIgloo, nil
	}
	session, _ := currentSession(ctx) // the guard admitted it, so there is one
	reason := strings.TrimSpace(request.Body.Reason)
	if n := utf8.RuneCountInString(reason); n < 1 || n > 500 {
		return refused{status: http.StatusUnprocessableEntity, body: Error(badReason()), details: map[string]any{"field": "reason"}}, nil
	}
	ig, err := s.igloos.Get(ctx, request.Igloo.String())
	if errors.Is(err, igloos.ErrNotFound) {
		return noIgloo, nil
	}
	if err != nil {
		return nil, err
	}
	o, no, err := s.offerTransfer(ctx, session, ig, request.Body.To.String(), reason)
	if err != nil {
		return nil, err
	} else if no != nil {
		return *no, nil
	}
	return OfferTransferAsAdmin201JSONResponse(transferOffer(o, session, true)), nil
}

// offerTransfer checks the igloo and the person, and makes the offer.
func (s *Server) offerTransfer(ctx context.Context, session identity.Session, ig igloos.Igloo, to, message string) (igloos.Offer, *refused, error) {
	message = strings.TrimSpace(message)
	if !utf8.ValidString(message) || utf8.RuneCountInString(message) > 2000 {
		return igloos.Offer{}, &refused{status: http.StatusUnprocessableEntity, body: Error{Error: "invalid", Message: "Write a message of at most 2,000 characters."},
			details: map[string]any{"field": "message"}}, nil
	}
	if no, err := s.transferable(ctx, ig); no != nil || err != nil {
		return igloos.Offer{}, no, err
	}
	if o, err := s.igloos.OfferOn(ctx, ig.ID); err != nil {
		return igloos.Offer{}, nil, err
	} else if o != nil {
		return igloos.Offer{}, &refused{status: http.StatusConflict, body: Error{Error: "offered", Message: "This igloo is offered to " + o.ToName + " already. Withdraw that offer first."}}, nil
	}
	r, c, err := s.checkTransfer(ctx, session, ig, to)
	if err != nil {
		return igloos.Offer{}, nil, err
	} else if !c.Ok {
		return igloos.Offer{}, notTaken(c), nil
	}
	o, err := s.igloos.OfferTransfer(ctx, ig, r, message, s.adminEvent(ctx))
	if no, ok := transferRefusal(err); ok {
		return o, &no, nil
	}
	return o, nil, err
}

func notTaken(c TransferCheck) *refused {
	return &refused{status: http.StatusConflict, body: Error{Error: string(*c.Code), Message: *c.Why}}
}

// ListTransfers lists the open offers the caller is part of.
func (s *Server) ListTransfers(ctx context.Context, _ ListTransfersRequestObject) (ListTransfersResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return ListTransfers401JSONResponse{unauthenticated}, nil
	}
	out := ListTransfers200JSONResponse{Offers: []TransferOffer{}}
	if s.igloos == nil {
		return out, nil
	}
	all, err := s.igloos.OffersOf(ctx, session.UserID)
	for _, o := range all {
		out.Offers = append(out.Offers, transferOffer(o, session, false))
	}
	if err != nil {
		return nil, err
	}
	return out, withTickets(ctx, s, ticketing.Transfer, out.Offers, func(r *TransferOffer) (openapi_types.UUID, **RequestTicket) { return r.Id, &r.Ticket })
}

// offerFor is an offer the session may see, with its igloo, or a refusal.
func (s *Server) offerFor(ctx context.Context, id string) (o igloos.Offer, ig igloos.Igloo, session identity.Session, manages bool, no *refused, err error) {
	session, ok := currentSession(ctx)
	if !ok {
		return o, ig, session, false, &refused{status: http.StatusUnauthorized, body: Error(unauthenticated)}, nil
	}
	missing := &refused{status: http.StatusNotFound, body: Error{Error: "not_found", Message: "There is no such offer."}}
	if s.igloos == nil {
		return o, ig, session, false, missing, nil
	}
	if o, err = s.igloos.Offer(ctx, id); errors.Is(err, igloos.ErrNoOffer) {
		return o, ig, session, false, missing, nil
	} else if err != nil {
		return o, ig, session, false, nil, err
	}
	if ig, err = s.igloos.Get(ctx, o.TransferOffer.IglooID.String()); err != nil {
		return o, ig, session, false, nil, err
	}
	t := o.TransferOffer
	part := slices.Contains([]string{t.FromUserID.String(), t.ToUserID.String(), t.OfferedBy.String()}, session.UserID)
	if t.Status == "open" { // only then can an admin do anything about it
		if _, manages, err = s.asAdmin(ctx, session, ig, "igloos.transfer_any"); err != nil {
			return o, ig, session, false, nil, err
		}
	}
	if !part && !manages {
		return o, ig, session, false, missing, nil
	}
	return o, ig, session, manages, nil, nil
}

// GetTransfer is one offer, with the check as it comes out now.
func (s *Server) GetTransfer(ctx context.Context, request GetTransferRequestObject) (GetTransferResponseObject, error) {
	o, ig, session, manages, no, err := s.offerFor(ctx, request.Id.String())
	if err != nil {
		return nil, err
	} else if no != nil {
		return *no, nil
	}
	out := transferOffer(o, session, manages)
	if out.Status == TransferOfferStatusOpen {
		_, c, err := s.checkTransfer(ctx, session, ig, o.TransferOffer.ToUserID.String())
		if err != nil {
			return nil, err
		}
		out.Check = &c
	}
	return GetTransfer200JSONResponse(out), nil
}

// answering is an open offer that the session is the recipient of.
func (s *Server) answering(ctx context.Context, id string) (igloos.Offer, igloos.Igloo, identity.Session, *refused, error) {
	o, ig, session, _, no, err := s.offerFor(ctx, id)
	if err == nil && no == nil {
		switch status := transferOffer(o, session, false).Status; {
		case o.TransferOffer.ToUserID.String() != session.UserID:
			no = &refused{status: http.StatusForbidden, body: Error{Error: "forbidden", Message: "Only " + o.ToName + " can answer this offer."}}
		case status == TransferOfferStatusHandingOver:
			no = &refused{status: http.StatusConflict, body: Error{Error: "busy", Message: "The igloo is on its way to you."}}
		case status != TransferOfferStatusOpen:
			no = &refused{status: http.StatusConflict, body: Error{Error: "closed", Message: "This offer is closed."}}
		}
	}
	return o, ig, session, no, err
}

// AcceptTransfer gives an offered igloo to the caller.
func (s *Server) AcceptTransfer(ctx context.Context, request AcceptTransferRequestObject) (AcceptTransferResponseObject, error) {
	o, ig, session, no, err := s.answering(ctx, request.Id.String())
	if err != nil {
		return nil, err
	} else if no != nil {
		return *no, nil
	}
	if no, err := s.inTicket(ctx, ticketing.Transfer, request.Id.String()); no != nil || err != nil {
		return no, err
	}
	if no, err := s.handOver(ctx, session, o, ig); no != nil || err != nil {
		return no, err
	}
	o, err = s.igloos.Offer(ctx, request.Id.String())
	return AcceptTransfer202JSONResponse(transferOffer(o, session, false)), err
}

// handOver gives an offered igloo to whom it is offered.
func (s *Server) handOver(ctx context.Context, session identity.Session, o igloos.Offer, ig igloos.Igloo) (*refused, error) {
	// An owner may have lost the right to give it away since. An admin's offer stands.
	if o.TransferOffer.OfferedBy == ig.OwnerID {
		if t, err := s.transferRights(ctx, identity.Session{UserID: ig.OwnerID.String()}, ig); err != nil {
			return nil, err
		} else if t.no != nil {
			return &refused{status: http.StatusConflict, body: Error{Error: "transfer_off", Message: o.FromName + "'s policies no longer let them transfer an igloo. An admin can transfer it to you."}}, nil
		}
	}
	r, c, err := s.checkTransfer(ctx, session, ig, o.TransferOffer.ToUserID.String())
	if err != nil {
		return nil, err
	} else if !c.Ok {
		return notTaken(c), nil
	}
	by := s.adminEvent(ctx)
	_, err = s.igloos.AcceptOffer(ctx, o, r, func(ctx context.Context) error {
		if s.jobs == nil {
			return nil
		}
		return s.jobs.CancelAll(ctx, by.Actor, ig.ID, "Cancelled because the igloo goes to someone else.")
	}, by)
	if no, ok := transferRefusal(err); ok {
		return &no, nil
	}
	return nil, err
}

// DeclineTransfer turns an offer down.
func (s *Server) DeclineTransfer(ctx context.Context, request DeclineTransferRequestObject) (DeclineTransferResponseObject, error) {
	o, _, _, no, err := s.answering(ctx, request.Id.String())
	if err == nil && no == nil {
		err = s.igloos.DeclineOffer(ctx, o, s.adminEvent(ctx))
	}
	if r, ok := transferRefusal(err); ok {
		no = &r
	} else if err != nil {
		return nil, err
	}
	if no != nil {
		return *no, nil
	}
	return DeclineTransfer204Response{}, nil
}

// WithdrawTransfer takes an offer back.
func (s *Server) WithdrawTransfer(ctx context.Context, request WithdrawTransferRequestObject) (WithdrawTransferResponseObject, error) {
	o, _, session, manages, no, err := s.offerFor(ctx, request.Id.String())
	if err != nil {
		return nil, err
	} else if no != nil {
		return *no, nil
	}
	switch out := transferOffer(o, session, manages); {
	case out.Status == TransferOfferStatusHandingOver:
		return refused{status: http.StatusConflict, body: Error{Error: "busy", Message: "The igloo is on its way to " + o.ToName + " already."}}, nil
	case out.Status != TransferOfferStatusOpen:
		return refused{status: http.StatusConflict, body: Error{Error: "closed", Message: "This offer is closed."}}, nil
	case !out.MayWithdraw:
		return refused{status: http.StatusForbidden, body: Error{Error: "forbidden", Message: "Only " + o.ByName + " or an admin can withdraw this offer."}}, nil
	}
	if err := s.igloos.WithdrawOffer(ctx, o, s.adminEvent(ctx)); err != nil {
		if r, ok := transferRefusal(err); ok {
			return r, nil
		}
		return nil, err
	}
	return WithdrawTransfer204Response{}, nil
}

func (r refused) VisitGetTransferChoicesResponse(w http.ResponseWriter) error   { return r.write(w) }
func (r refused) VisitFindTransferPeopleResponse(w http.ResponseWriter) error   { return r.write(w) }
func (r refused) VisitOfferTransferResponse(w http.ResponseWriter) error        { return r.write(w) }
func (r refused) VisitOfferTransferAsAdminResponse(w http.ResponseWriter) error { return r.write(w) }
func (r refused) VisitGetTransferResponse(w http.ResponseWriter) error          { return r.write(w) }
func (r refused) VisitAcceptTransferResponse(w http.ResponseWriter) error       { return r.write(w) }
func (r refused) VisitDeclineTransferResponse(w http.ResponseWriter) error      { return r.write(w) }
func (r refused) VisitWithdrawTransferResponse(w http.ResponseWriter) error     { return r.write(w) }
