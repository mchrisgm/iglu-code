package igloos

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// Transferring an igloo (spec §25.2): its owner, or an admin, offers it to
// someone. When they accept, it is stopped and saved, and then changes hands
// in one transaction.

// OfferFor is how long an offer waits for an answer.
const OfferFor = 7 * 24 * time.Hour

// offersKept is how long a closed offer stays; the audit log keeps the rest.
const offersKept = 30 * 24 * time.Hour

// ErrNoOffer means there is no open offer with the id.
var ErrNoOffer = errors.New("no such transfer offer")

// Offer is an open offer of an igloo.
type Offer = store.OpenTransferOffersRow

// Recipient is who an igloo goes to, and what they may have.
type Recipient struct {
	ID string
	// Settings are the igloo's, cut back to what they may have, and Was the
	// stored ones that they were made from.
	Settings map[string]json.RawMessage
	Was      []byte
	// BillingGroup is the group it is billed to from then on, or empty.
	BillingGroup string
	MaxIgloos    int
	// Checks is what the pre-check found, for the audit log.
	Checks map[string]any
}

// transferable are the statuses an igloo may be handed over in.
var transferable = []string{"running", "stopped", "saved", "archived"}

// Transferable refuses to hand over an igloo whose state rules it out.
func (s *Service) Transferable(ctx context.Context, ig Igloo) error {
	switch {
	case ig.Practice:
		return &Refusal{"practice", "A practice igloo can't be transferred."}
	case ig.Status == "quarantined" || string(ig.QuarantineJson) != "{}" || ig.NetworkCutAt.Valid:
		return &Refusal{"kept", "This igloo is under review by IT."}
	case ig.LegalHold:
		return &Refusal{"kept", "This igloo is on legal hold, so it can't be transferred."}
	case !slices.Contains(transferable, ig.Status):
		return &Busy{Status: ig.Status}
	}
	if err := keptJobs(ctx, store.New(s.pool), ig); err != nil {
		return err
	}
	if awaited, err := s.awaited(ctx, ig); err != nil || !awaited {
		return err
	}
	return &Refusal{"in_use", "Another igloo is waiting to be made from this one. Transfer it once that igloo is built."}
}

// CanTake checks that to has room for ig, and returns the name it would get:
// its own, unless they have an igloo of that name.
func (s *Service) CanTake(ctx context.Context, ig Igloo, to Recipient) (name string, err error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback(ctx) }() // only to look
	moved, err := give(ctx, store.New(tx), ig, to)
	return moved.Name, err
}

// give makes ig the recipient's, in q's transaction.
func give(ctx context.Context, q *store.Queries, ig Igloo, to Recipient) (Igloo, error) {
	owner := toUUID(to.ID)
	if status, err := q.UserStatus(ctx, owner); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return ig, err
	} else if status != "active" {
		return ig, &Refusal{"not_active", "That person has no active account."}
	}
	if err := q.LockOwnerIgloos(ctx, to.ID); err != nil {
		return ig, err
	}
	count, err := q.CountIgloosOf(ctx, owner)
	if err != nil {
		return ig, err
	}
	if count.Total >= int64(to.MaxIgloos) {
		return ig, &Refusal{"igloo_limit", fmt.Sprintf("The recipient has as many igloos as they may: %d.", count.Total)}
	}
	taken, err := q.IglooNamesOf(ctx, owner)
	if err != nil {
		return ig, err
	}
	settings, err := json.Marshal(to.Settings)
	if err != nil {
		return ig, err
	}
	p := store.TransferIglooParams{ID: ig.ID, FromUserID: ig.OwnerID, ToUserID: owner, Name: freeName(ig.Name, taken), SettingsJson: settings, Was: to.Was}
	if to.BillingGroup != "" {
		if err := p.BillingGroupID.Scan(to.BillingGroup); err != nil {
			return ig, fmt.Errorf("billing group %q: %w", to.BillingGroup, err)
		}
	}
	moved, err := q.TransferIgloo(ctx, p)
	var pgErr *pgconn.PgError
	switch {
	case errors.Is(err, pgx.ErrNoRows), errors.As(err, &pgErr) && pgErr.Code == "23505": // igloos_owner_name
		return ig, &Refusal{"changed", "The igloo changed a moment ago. Try again."}
	case err != nil:
		return ig, err
	case !p.BillingGroupID.Valid:
		return moved, nil
	}
	return moved, poolsHold(ctx, q, p.BillingGroupID, false) // its sites do not come along
}

// freeName is name, or with the first -2, -3, … ending that is not taken.
func freeName(name string, taken []string) string {
	free := name
	for n := 2; slices.Contains(taken, free); n++ {
		suffix := "-" + strconv.Itoa(n)
		free = strings.TrimRight(name[:min(len(name), 64-len(suffix))], "-") + suffix
	}
	return free
}

// OfferTransfer offers ig to someone, as by asks. The caller has checked the
// igloo, the person and the rights of who asks.
func (s *Service) OfferTransfer(ctx context.Context, ig Igloo, to Recipient, message string, by audit.Event) (Offer, error) {
	var id pgtype.UUID
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		now := s.Now()
		o, err := q.InsertTransferOffer(ctx, store.InsertTransferOfferParams{IglooID: ig.ID, FromUserID: ig.OwnerID, ToUserID: toUUID(to.ID), OfferedBy: toUUID(by.Actor.UserID),
			Message: message, Now: s.stamp(), ExpiresAt: pgtype.Timestamptz{Time: now.Add(OfferFor), Valid: true}})
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" { // transfer_offers_open
			return &Refusal{"offered", "This igloo is offered to someone already. Withdraw that offer first."}
		} else if err != nil {
			return err
		}
		id = o.ID
		if err := event(ctx, q, ig.ID, "transfer.offered", map[string]any{"by": by.Actor.UserID}); err != nil {
			return err
		}
		return s.recordTransfer(ctx, tx, by, "igloo.transfer_offer", o, map[string]any{"message": message, "checks": to.Checks})
	})
	if err != nil {
		return Offer{}, err
	}
	o, err := s.Offer(ctx, id.String())
	if err != nil {
		return o, err
	}
	s.tellOf(ctx, o, o.TransferOffer.ToUserID, "info", o.ByName+" offers you the igloo "+ig.Name, "Accept it or decline it within 7 days. "+message)
	if o.TransferOffer.OfferedBy != ig.OwnerID {
		s.tellOf(ctx, o, ig.OwnerID, "warning", o.ByName+" offered your igloo "+ig.Name+" to "+o.ToName, "It stays yours until they accept. The reason given: "+message)
	}
	return o, nil
}

func (s *Service) recordTransfer(ctx context.Context, tx pgx.Tx, by audit.Event, action string, o store.TransferOffer, details map[string]any) error {
	by.Action, by.TargetType, by.TargetID, by.Outcome = action, "igloo", o.IglooID.String(), audit.Success
	by.Details = map[string]any{"owner": o.FromUserID.String(), "to": o.ToUserID.String(), "offer": o.ID.String()}
	if o.OfferedBy != o.FromUserID {
		by.Details["offered_by"] = o.OfferedBy.String()
	}
	for k, v := range details {
		by.Details[k] = v
	}
	return s.audit.Record(ctx, tx, by)
}

// Offer is one offer, open or not.
func (s *Service) Offer(ctx context.Context, id string) (Offer, error) {
	o, err := store.New(s.pool).TransferOffer(ctx, toUUID(id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Offer{}, ErrNoOffer
	}
	return Offer(o), err
}

// OffersOf lists the open offers a person made or was made, and those about
// their igloos.
func (s *Service) OffersOf(ctx context.Context, user string) ([]Offer, error) {
	return store.New(s.pool).OpenTransferOffers(ctx, store.OpenTransferOffersParams{Now: s.stamp(), UserID: toUUID(user)})
}

// OfferOn is the open offer of an igloo, or nil.
func (s *Service) OfferOn(ctx context.Context, igloo pgtype.UUID) (*Offer, error) {
	all, err := store.New(s.pool).OpenTransferOffers(ctx, store.OpenTransferOffersParams{Now: s.stamp(), IglooID: igloo})
	if err != nil || len(all) == 0 {
		return nil, err
	}
	return &all[0], nil
}

// DeclineOffer and WithdrawOffer close an offer, for its recipient and for
// the side that made it.
func (s *Service) DeclineOffer(ctx context.Context, o Offer, by audit.Event) error {
	if err := s.closeOffer(ctx, o, "declined", "igloo.transfer_decline", by); err != nil {
		return err
	}
	s.tellOf(ctx, o, o.TransferOffer.OfferedBy, "warning", o.ToName+" declined the igloo "+o.IglooName, "It stays with "+o.FromName+".")
	return nil
}

// WithdrawOffer takes an offer back.
func (s *Service) WithdrawOffer(ctx context.Context, o Offer, by audit.Event) error {
	if err := s.closeOffer(ctx, o, "withdrawn", "igloo.transfer_withdraw", by); err != nil {
		return err
	}
	s.tellOf(ctx, o, o.TransferOffer.ToUserID, "info", "The offer of the igloo "+o.IglooName+" was withdrawn", "You need not do anything.")
	return nil
}

func (s *Service) closeOffer(ctx context.Context, o Offer, status, action string, by audit.Event) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		if err := q.KeepIgloo(ctx, o.TransferOffer.IglooID); err != nil {
			return err
		}
		closed, err := q.CloseTransferOffer(ctx, store.CloseTransferOfferParams{ID: o.TransferOffer.ID, Status: status, Now: s.stamp()})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNoOffer
		} else if err != nil {
			return err
		}
		if err := event(ctx, q, closed.IglooID, "transfer."+status, map[string]any{"by": by.Actor.UserID}); err != nil {
			return err
		}
		return s.recordTransfer(ctx, tx, by, action, closed, nil)
	})
}

// AcceptOffer hands an offered igloo to its recipient: at once from the
// archive, else in the background once it is stopped and saved, and
// cancelJobs has ended its jobs. Until it changes hands, nothing is lost: a
// failure leaves it with its owner and the offer open.
func (s *Service) AcceptOffer(ctx context.Context, o Offer, to Recipient, cancelJobs func(context.Context) error, by audit.Event) (Igloo, error) {
	id := o.TransferOffer.IglooID.String()
	ig, err := s.Get(ctx, id)
	if err != nil {
		return ig, err
	}
	if on, err := s.OfferOn(ctx, ig.ID); err != nil {
		return ig, err
	} else if on == nil || on.TransferOffer.ID != o.TransferOffer.ID {
		return ig, ErrNoOffer
	}
	if ig.Status == "archived" { // no container, and nothing of its owner's in one
		if err := s.Transferable(ctx, ig); err != nil {
			return ig, err
		}
		return s.handOver(ctx, ig, o, to, by)
	}
	return s.act(ctx, id, by, &action{
		name: "transfer", from: []string{"running", "stopped", "saved"}, to: "saving", detail: transferringTo + o.ToName, done: "saved", quiet: true,
		details: map[string]any{"to": to.ID, "offer": o.TransferOffer.ID.String()},
		check: func(ctx context.Context, ig Igloo) error {
			if err := s.Transferable(ctx, ig); err != nil {
				return err
			}
			if _, err := s.CanTake(ctx, ig, to); err != nil {
				return err
			}
			return cancelJobs(ctx)
		},
		still: func(ctx context.Context, q *store.Queries, ig Igloo) error {
			if _, err := q.LockTransferOffer(ctx, store.LockTransferOfferParams{ID: o.TransferOffer.ID, Now: s.stamp()}); errors.Is(err, pgx.ErrNoRows) {
				return ErrNoOffer
			} else if err != nil {
				return err
			}
			return q.ClearIglooWait(ctx, ig.ID)
		},
		work: func(ctx context.Context, ig Igloo, was string) error {
			err := s.setAside(ctx, ig, was)
			if err == nil {
				back := was
				if was == "running" {
					back = "stopped"
				}
				_, err = s.handOver(ctx, ig, o, to, by)
				err = intact(back, err)
			}
			if err != nil {
				s.notHandedOver(context.WithoutCancel(ctx), o, err)
			}
			return err
		},
	})
}

// transferringTo starts the detail of an igloo on its way to a new owner.
const transferringTo = "Being handed over to "

// HandingOver says whether the igloo of an offer is on its way to its
// recipient, who accepted it.
func HandingOver(o Offer) bool {
	return o.TransferOffer.Status == "open" && o.IglooStatus == "saving" && strings.HasPrefix(o.IglooDetail, transferringTo)
}

// setAside stops and saves an igloo that is to change hands, without its
// network drives.
func (s *Service) setAside(ctx context.Context, ig Igloo, was string) error {
	back := was
	if was == "running" {
		if err := s.stopWork(ctx, ig); err != nil {
			return err
		}
		back = "stopped"
	}
	vmid := int(ig.Vmid.Int32)
	if err := s.unbindDrives(ctx, ig); err != nil {
		return intact(back, err)
	}
	programs, err := s.ProgramPoints(ctx, ig)
	if err != nil {
		return intact(back, err)
	}
	if was == "saved" && len(programs) == 0 {
		return nil
	}
	if err := s.task(ctx, func() (string, error) {
		return s.pve.Snapshot(ctx, ig.Node, vmid, autoPrefix+s.Now().UTC().Format("20060102-150405"), "Saved by Iglu before a transfer")
	}); err != nil {
		return intact(back, fmt.Errorf("the save point was not taken: %w", err))
	}
	for _, name := range programs {
		if err := s.task(ctx, func() (string, error) { return s.pve.DeleteSnapshot(ctx, ig.Node, vmid, name) }); err != nil {
			return intact(back, fmt.Errorf("save point %s holds its owner's running programs and could not be deleted: %w", name, err))
		}
	}
	return intact(back, s.pruneAutosaves(ctx, ig))
}

// ProgramPoints are the save points of ig that hold its programs as they ran.
// Their memory has its owner's secrets and sign-ins in it, so they do not go
// to a new owner.
func (s *Service) ProgramPoints(ctx context.Context, ig Igloo) ([]string, error) {
	if !IsVM(ig.WorkspaceKind) {
		return nil, nil
	}
	points, err := s.SavePoints(ctx, ig)
	var names []string
	for _, p := range points {
		if p.Programs {
			names = append(names, p.Name)
		}
	}
	return names, err
}

// handOver gives a stopped igloo to the recipient of an offer, with nothing
// of what was its previous owner's alone.
func (s *Service) handOver(ctx context.Context, ig Igloo, o Offer, to Recipient, by audit.Event) (Igloo, error) {
	var moved Igloo
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		if now, err := q.LockIglooStatus(ctx, ig.ID); err != nil {
			return err
		} else if now != ig.Status {
			return &Busy{Status: now}
		} else if err := keptJobs(ctx, q, ig); err != nil {
			return err
		}
		offer, err := q.LockTransferOffer(ctx, store.LockTransferOfferParams{ID: o.TransferOffer.ID, Now: s.stamp()})
		if errors.Is(err, pgx.ErrNoRows) {
			return &Refusal{"no_offer", "The offer was withdrawn."}
		} else if err != nil {
			return err
		}
		if moved, err = give(ctx, q, ig, to); err != nil {
			return err
		}
		if err := errors.Join(
			revokeAgentToken(ctx, q, moved),
			q.ClearIglooWait(ctx, ig.ID), // an archived one's owner may have asked for it back
			q.ForgetPersonalEvents(ctx, ig.ID),
			q.DetachAllData(ctx, ig.ID),
			q.EndIglooSharing(ctx, ig.ID),
			q.EndIglooCollab(ctx, ig.ID),
			q.WithdrawCollabRequests(ctx, ig.ID),
			q.EndIglooSessions(ctx, ig.ID),
			q.EndIglooDownloads(ctx, store.EndIglooDownloadsParams{IglooID: ig.ID, RequesterID: ig.OwnerID, Now: s.stamp()}),
			q.IglooPersonalTransferred(ctx, store.IglooPersonalTransferredParams{IglooID: ig.ID, UserID: moved.OwnerID}),
		); err != nil {
			return err
		}
		jobs, err := q.DeleteIglooJobs(ctx, ig.ID)
		if err != nil {
			return err
		}
		if _, err := q.CloseTransferOffer(ctx, store.CloseTransferOfferParams{ID: offer.ID, Status: "accepted", Now: s.stamp()}); err != nil {
			return err
		}
		if err := event(ctx, q, ig.ID, "transfer.accepted", map[string]any{"by": to.ID}); err != nil {
			return err
		}
		// One record for each side, both with what the pre-check found.
		details := map[string]any{"from": ig.OwnerID.String(), "name": moved.Name, "name_before": ig.Name, "jobs_removed": jobs, "checks": to.Checks}
		if err := s.recordTransfer(ctx, tx, by, "igloo.transfer_out", offer, details); err != nil {
			return err
		}
		details["owner"] = to.ID
		return s.recordTransfer(ctx, tx, by, "igloo.transfer_in", offer, details)
	})
	if err != nil {
		return ig, err
	}
	if s.EndSites != nil {
		if err := s.EndSites(ctx, ig.ID, "Its igloo has a new owner."); err != nil { // hosting's next pass ends them
			slog.WarnContext(ctx, "a transferred igloo's sites are not ended yet", "event", "igloo.transfer_sites_left", "igloo_id", ig.ID.String(), "error", err.Error())
		}
	}
	s.relabel(ctx, moved)
	s.tellOf(ctx, o, moved.OwnerID, "info", moved.Name+" is yours now", "Its files and save points came along. Its secrets, data sources, jobs, shares and sites did not.")
	s.tellOf(ctx, o, ig.OwnerID, "info", ig.Name+" now belongs to "+o.ToName, "You no longer have access to it.")
	if o.TransferOffer.OfferedBy != ig.OwnerID {
		s.tellOf(ctx, o, o.TransferOffer.OfferedBy, "info", o.ToName+" accepted the igloo "+ig.Name, "It is theirs now.")
	}
	return moved, nil
}

// notHandedOver tells the recipient why the igloo did not reach them.
func (s *Service) notHandedOver(ctx context.Context, o Offer, reason error) {
	if err := store.New(s.pool).TransferOfferProblem(ctx, store.TransferOfferProblemParams{ID: o.TransferOffer.ID, Problem: reason.Error()}); err != nil {
		slog.ErrorContext(ctx, "a transfer's problem was not noted", "event", "igloo.transfer_not_noted", "offer_id", o.TransferOffer.ID.String(), "error", err.Error())
	}
	s.tellOf(ctx, o, o.TransferOffer.ToUserID, "warning", "The igloo "+o.IglooName+" was not handed over", "You can accept the offer again. What went wrong: "+reason.Error())
}

var ownerTag = regexp.MustCompile(`\bowner-[0-9a-f]{8}\b`)

// relabel puts the new owner on the container or VM. It is only a label, so a
// failure is logged.
func (s *Service) relabel(ctx context.Context, ig Igloo) {
	if ig.Status == "archived" || !ig.Vmid.Valid {
		return
	}
	err := func() error {
		upn, err := store.New(s.pool).UserPrincipalName(ctx, ig.OwnerID)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		have, err := s.pve.Config(ctx, ig.Node, int(ig.Vmid.Int32))
		if err != nil {
			return err
		}
		return s.pve.Configure(ctx, ig.Node, int(ig.Vmid.Int32), url.Values{
			"description": {description(ig.ID, upn)}, "tags": {ownerTag.ReplaceAllString(have["tags"], tagOf(ig.OwnerID))}, nameKey(proxmox.IsVM(have)): {"iglu-" + ig.Name}})
	}()
	if err != nil {
		slog.WarnContext(ctx, "a transferred igloo still names its previous owner", "event", "igloo.relabel_failed", "igloo_id", ig.ID.String(), "error", err.Error())
	}
}

// tellOf tells someone about an offer.
func (s *Service) tellOf(ctx context.Context, o Offer, who pgtype.UUID, severity, title, body string) {
	if s.Notices == nil {
		return
	}
	if _, err := s.Notices.Send(ctx, []string{who.String()}, notify.Notice{Kind: notify.IglooTransfer, Severity: severity, Title: title, Body: strings.TrimSpace(body),
		Link: "/?transfer=" + o.TransferOffer.ID.String()}); err != nil {
		slog.ErrorContext(ctx, "a notice about a transfer was not sent", "event", "igloo.transfer_notice_failed", "offer_id", o.TransferOffer.ID.String(), "error", err.Error())
	}
}

// EndOffers expires the offers nobody can accept any more and forgets old
// ones.
func (s *Service) EndOffers(ctx context.Context) error {
	var ended []store.ExpireTransferOffersRow
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) (err error) {
		q := store.New(tx)
		if ended, err = q.ExpireTransferOffers(ctx, s.stamp()); err != nil {
			return err
		}
		for _, e := range ended {
			err := s.recordTransfer(ctx, tx, audit.Event{}, "igloo.transfer_expire",
				store.TransferOffer{ID: e.ID, IglooID: e.IglooID, FromUserID: e.FromUserID, ToUserID: e.ToUserID, OfferedBy: e.OfferedBy}, nil)
			if err = errors.Join(err, event(ctx, q, e.IglooID, "transfer.expired", nil)); err != nil {
				return err
			}
		}
		_, err = q.PurgeTransferOffers(ctx, pgtype.Timestamptz{Time: s.Now().Add(-offersKept), Valid: true})
		return err
	})
	if err != nil {
		return err
	}
	for _, e := range ended {
		o := Offer{TransferOffer: store.TransferOffer{ID: e.ID}}
		s.tellOf(ctx, o, e.OfferedBy, "info", "The offer of the igloo "+e.IglooName+" ended", e.ToName+" did not accept it in time, or can't any more. Offer it again if it is still needed.")
	}
	return nil
}
