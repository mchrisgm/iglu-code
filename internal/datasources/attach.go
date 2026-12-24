package datasources

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// Use is how an igloo may use a source: through a rule needing no approval,
// or through a grant (spec §8.3, §8.4).
type Use struct {
	Mode, AuthMode string
	Subpaths       []string // the drive paths the rule or grants name; none is the whole share
	Rule           *Origin  // the rule, when the use stands on one
	Grant          *Grant   // the grant, or the oldest of several, when the use stands on one
}

// Strongest is the grant that lets a person do most with a source and, of those,
// the one that lasts longest. ok is false when there is none.
func Strongest(grants []Grant) (g Grant, ok bool) {
	for i, x := range grants {
		if d := modeRank[x.Mode] - modeRank[g.Mode]; i == 0 || d > 0 || d == 0 && x.ExpiresAt.After(g.ExpiresAt) {
			g = x
		}
	}
	return g, len(grants) > 0
}

// Refusal says why an igloo may not use a source: not_entitled, barred by an
// information barrier, not_found, or blocked with the conditions the igloo
// does not meet.
type Refusal struct {
	Code  string
	Unmet []string
}

// Choose picks how a person may use src at mode in ig: the most permissive
// rule needing no approval whose conditions ig meets, else a grant in force
// that a rule still stands behind (or an owner's grant), with the conditions
// of the rules it was asked under. Further grants with the same sign-in that ig
// meets as well add their folders to it.
func Choose(src Source, mode string, opts []Option, grants []Grant, g Guardrails, ig Igloo) (Use, *Refusal) {
	var unmet []string
	for _, o := range opts {
		if o.RequiresApproval != "none" || modeRank[o.Mode] < modeRank[mode] {
			continue
		}
		u := append(notInMachine(ig, src, o.AuthMode, o.Subpaths), o.Unmet(ig)...)
		if len(u) == 0 {
			from := o.From
			return Use{Mode: mode, AuthMode: o.AuthMode, Subpaths: o.Subpaths, Rule: &from}, nil
		}
		if unmet == nil {
			unmet = u
		}
	}
	var held *Use
	for i, gr := range grants {
		if gr.Source != src.Slug || modeRank[gr.Mode] < modeRank[mode] || !Usable(gr, src, opts) {
			continue
		}
		u := append(notInMachine(ig, src, gr.AuthMode, gr.Subpaths), grantUnmet(src, gr, opts, g, ig)...)
		switch {
		case len(u) > 0:
			if unmet == nil {
				unmet = u
			}
		case held == nil:
			held = &Use{Mode: mode, AuthMode: gr.AuthMode, Subpaths: slices.Clone(gr.Subpaths), Grant: &grants[i]}
		case gr.AuthMode != held.AuthMode || len(held.Subpaths) == 0:
		case len(gr.Subpaths) == 0:
			held.Subpaths = nil // the whole share
		default:
			for _, p := range gr.Subpaths {
				if !slices.Contains(held.Subpaths, p) {
					held.Subpaths = append(held.Subpaths, p)
				}
			}
		}
	}
	if held != nil {
		return *held, nil
	}
	if unmet != nil {
		return Use{}, &Refusal{Code: "blocked", Unmet: unmet}
	}
	return Use{}, &Refusal{Code: "not_entitled"}
}

// grantUnmet is what ig lacks for a grant: the conditions of the best rule
// that lets the person ask for it, or for an owner's grant, the firm's
// production guardrail.
func grantUnmet(src Source, gr Grant, opts []Option, g Guardrails, ig Igloo) []string {
	if gr.Rule == nil {
		if src.Environment == "prod" && g.ProdDenyOpenNetwork {
			return Option{All: []Conditions{{NetworkModes: []string{"none", "allowlist"}}}}.Unmet(ig)
		}
		return nil
	}
	var best []string
	for _, o := range opts {
		if o.RequiresApproval == "none" || modeRank[o.Mode] < modeRank[gr.Mode] {
			continue
		}
		u := o.Unmet(ig)
		if best == nil || len(u) < len(best) {
			best = u
		}
	}
	return best
}

// Attachment is a source attached to an igloo.
type Attachment struct {
	Source, Mode, AuthMode string
	GrantID                string
	Rule                   *Origin
	Status, StatusReason   string
	AttachedAt             time.Time
}

// Attach attaches src to the igloo as u allows, replacing an earlier
// attachment of it; the caller has chosen u with Choose.
func (a *Access) Attach(ctx context.Context, iglooID string, src Source, u Use) (Attachment, error) {
	p := store.UpsertDataAttachmentParams{Mode: u.Mode, AuthMode: u.AuthMode}
	if err := errors.Join(p.IglooID.Scan(iglooID), p.SourceID.Scan(src.ID)); err != nil {
		return Attachment{}, err
	}
	if u.Grant != nil {
		if err := p.GrantID.Scan(u.Grant.ID); err != nil {
			return Attachment{}, err
		}
		if u.Grant.Rule != nil { // none for an owner's grant
			p.RuleRef, _ = json.Marshal(u.Grant.Rule)
		}
	} else if u.Rule != nil {
		p.RuleRef, _ = json.Marshal(u.Rule)
	}
	row, err := store.New(a.pool).UpsertDataAttachment(ctx, p)
	if err != nil {
		return Attachment{}, fmt.Errorf("datasources: attach: %w", err)
	}
	return attachmentOf(row, src.Slug)
}

// Detach takes src off the igloo.
func (a *Access) Detach(ctx context.Context, iglooID string, src Source) error {
	var p store.DeleteDataAttachmentParams
	if err := errors.Join(p.IglooID.Scan(iglooID), p.SourceID.Scan(src.ID)); err != nil {
		return err
	}
	n, err := store.New(a.pool).DeleteDataAttachment(ctx, p)
	if err != nil {
		return fmt.Errorf("datasources: detach: %w", err)
	}
	if n == 0 {
		return &Problem{Code: "not_found", Message: "That source is not attached to this igloo."}
	}
	return nil
}

// Attachments returns the sources attached to the igloo, oldest first.
func (a *Access) Attachments(ctx context.Context, iglooID string) ([]Attachment, error) {
	var id pgtype.UUID
	if id.Scan(iglooID) != nil {
		return nil, nil
	}
	rows, err := store.New(a.pool).DataAttachmentsOf(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("datasources: attachments: %w", err)
	}
	srcs, err := a.slugs(ctx, func(yield func(pgtype.UUID) bool) {
		for _, r := range rows {
			if !yield(r.SourceID) {
				return
			}
		}
	})
	if err != nil {
		return nil, err
	}
	out := make([]Attachment, 0, len(rows))
	for _, r := range rows {
		at, err := attachmentOf(r, srcs[r.SourceID].Slug)
		if err != nil {
			return nil, err
		}
		out = append(out, at)
	}
	return out, nil
}

// AttachedElsewhere counts the owner's other igloos that have src attached,
// for max_attached_igloos.
func (a *Access) AttachedElsewhere(ctx context.Context, src Source, ownerID, iglooID string) (int, error) {
	var p store.AttachedElsewhereParams
	if err := errors.Join(p.SourceID.Scan(src.ID), p.OwnerID.Scan(ownerID), p.IglooID.Scan(iglooID)); err != nil {
		return 0, err
	}
	n, err := store.New(a.pool).AttachedElsewhere(ctx, p)
	if err != nil {
		return 0, fmt.Errorf("datasources: attached: %w", err)
	}
	return int(n), nil
}

// PendingFor returns the person's open requests that name the igloo.
func (a *Access) PendingFor(ctx context.Context, userID, iglooID string) ([]Request, error) {
	var p store.OpenDataRequestsForParams
	if err := errors.Join(p.UserID.Scan(userID), p.IglooID.Scan(iglooID)); err != nil {
		return nil, err
	}
	rows, err := store.New(a.pool).OpenDataRequestsFor(ctx, p)
	if err != nil {
		return nil, fmt.Errorf("datasources: pending: %w", err)
	}
	return a.requests(ctx, rows)
}

func attachmentOf(r store.DataAttachment, slug string) (Attachment, error) {
	out := Attachment{Source: slug, Mode: r.Mode, AuthMode: r.AuthMode, GrantID: uuidText(r.GrantID), Status: r.Status,
		StatusReason: r.StatusReason, AttachedAt: r.AttachedAt.Time}
	if len(r.RuleRef) > 0 && string(r.RuleRef) != "null" {
		out.Rule = &Origin{}
		if err := json.Unmarshal(r.RuleRef, out.Rule); err != nil {
			return out, err
		}
	}
	return out, nil
}
