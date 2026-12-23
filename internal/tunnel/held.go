package tunnel

import (
	"context"
	"errors"
	"io"
	"net/http"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/cliapi"
	"github.com/mchrisgm/iglu-code/internal/live"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// Held is one connection that has nothing to do with the iglu command, and is
// checked, counted and killed as its tunnels are.
type Held struct {
	c     *command
	h     *held
	leave func()
}

// OpenDesktop opens a desktop of an igloo for user in the browser (spec §12.18).
// The caller has checked that they may use it; check asks that again while it is
// open, and answers with Refuse or End. Refusal says why it failed when it is
// the person's to know. record is as in Serve; when ctx ends, so does the
// connection. With joins it is one more view of the desktop with that id, and
// ends with it (spec §12.19).
func (s *Service) OpenDesktop(ctx context.Context, user pgtype.UUID, ig store.Igloo, joins pgtype.UUID, check func(ctx context.Context) error, record func(ctx context.Context, opened bool, t Tunnel)) (*Held, error) {
	h := &held{Tunnel: Tunnel{UserID: user.String(), Kind: KindDesktop}, check: check, joined: joins}
	return s.hold(ctx, &s.desktops, h, "desktops", ig, store.InsertTunnelParams{UserID: user, JoinedID: joins}, record)
}

// Share lets others join the desktop, by the gateway's own id of it.
func (x *Held) Share(ctx context.Context, gateway string) error {
	return store.New(x.c.s.pool).ShareDesktop(ctx, store.ShareDesktopParams{ID: x.h.id, GatewayID: gateway})
}

// endViews ends the views of a desktop that closed. Those that another server
// holds end with its next Pass.
func (s *Service) endViews(desktop pgtype.UUID) {
	for h, c := range s.open() {
		if h.joined == desktop {
			c.cut(h, OwnerLeft)
		}
	}
}

// hold opens h, a connection to ig of the many that seats has room for.
func (s *Service) hold(ctx context.Context, seats *live.Seats, h *held, many string, ig store.Igloo, row store.InsertTunnelParams, record func(ctx context.Context, opened bool, t Tunnel)) (*Held, error) {
	q := store.New(s.pool)
	if err := ready(ig); err != nil {
		return nil, err
	}
	if err := underStop(ctx, q, ig); err != nil {
		return nil, err
	}
	leave, err := seats.Take(h.UserID)
	if err != nil {
		return nil, refused(http.StatusTooManyRequests, "too_many", "You have too many %s open. Close one and try again.", many)
	}
	row.Kind, row.IglooID, row.Now = h.Kind, ig.ID, at(s.Now())
	if h.id, err = q.InsertTunnel(ctx, row); err != nil {
		leave()
		return nil, err
	}
	h.igloo, h.ID, h.IglooID = ig.ID, h.id.String(), ig.ID.String()
	c := &command{s: s, caller: Caller{UserID: h.UserID}, record: record, open: map[string]*held{}, killed: map[string]bool{}}
	c.ctx, c.end = context.WithCancelCause(ctx)
	c.mu.Lock()
	c.keep(h.Kind, h)
	c.mu.Unlock()
	s.mu.Lock()
	s.commands[c] = struct{}{}
	s.mu.Unlock()
	return &Held{c: c, h: h, leave: leave}, nil
}

// Refusal is what to tell the person about an error of this package, and
// false for one that is not theirs to know.
func Refusal(err error) (cliapi.Refusal, bool) {
	why, ok := errors.AsType[*refusal](err)
	if !ok {
		return cliapi.Refusal{}, false
	}
	return why.Refusal, true
}

// Refuse is a refusal with the caller's own reason.
func Refuse(code, message string) error { return refused(http.StatusForbidden, code, "%s", message) }

// End is what OpenDesktop's check answers to end the desktop for one of this
// package's reasons.
func End(why string) error { return ended(why) }

// Stop is a context for OpenSSH and OpenDesktop that ends when ctx does, with
// Stopping as the reason in the record.
func Stop(ctx context.Context) (context.Context, context.CancelFunc) {
	out, end := context.WithCancelCause(context.WithoutCancel(ctx))
	stop := context.AfterFunc(ctx, func() { end(ended(Stopping)) })
	return out, func() { stop(); end(ended(Finished)) }
}

// ID is the connection's in the tunnels table.
func (x *Held) ID() string { return x.h.ID }

// Done is closed when Iglu cuts the connection; Why then says what for.
func (x *Held) Done() <-chan struct{} { return x.h.ctx.Done() }

// Why is one of this package's reasons. Call it after Done.
func (x *Held) Why() string {
	<-x.h.ctx.Done()
	x.c.mu.Lock() // close holds it
	defer x.c.mu.Unlock()
	if x.h.why != "" {
		return x.h.why
	}
	return x.c.why()
}

// Close ends the connection and writes that it did, for why unless Iglu had
// a reason of its own already.
func (x *Held) Close(why string) {
	x.End(why)
	x.c.s.leave(x.c)
	x.c.s.endViews(x.h.id)
	x.leave()
}

// End cuts the connection, as Iglu does itself, for why unless it had a reason
// already. Its holder still calls Close.
func (x *Held) End(why string) { x.c.end(ended(why)) }

// Worked says that the person in front of a desktop did something.
func (x *Held) Worked() { x.h.worked.Store(true) }

// Moved counts bytes that went to the igloo, and to the person's computer.
func (x *Held) Moved(in, out int) {
	x.h.in.Add(int64(in))
	x.h.out.Add(int64(out))
}

// In counts what is written to w, towards the igloo.
func (x *Held) In(w io.Writer) io.Writer { return counter{w, func(n int) { x.Moved(n, 0) }} }

// Out counts what is written to w, towards the person's computer.
func (x *Held) Out(w io.Writer) io.Writer { return counter{w, func(n int) { x.Moved(0, n) }} }

type counter struct {
	io.Writer
	add func(n int)
}

func (c counter) Write(p []byte) (int, error) {
	n, err := c.Writer.Write(p)
	c.add(n)
	return n, err
}
