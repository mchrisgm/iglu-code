package workspace

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// toPerson proxies to the editor or terminal that v has of their own in ig
// (spec §12.19). The igloo's agent starts it once it hears of them.
func (s *Service) toPerson(ig store.Igloo, v Visitor) http.Handler {
	// The host names whose app it is, so that no connection is used for another.
	p := s.reverse(&url.URL{Scheme: "http", Host: strings.Join([]string{v.App, v.ID, ig.ID.String()}, ".")}, ig, v)
	p.Transport = s.people
	failed := p.ErrorHandler
	p.ErrorHandler = func(w http.ResponseWriter, r *http.Request, err error) {
		no, ok := errors.AsType[*agentapi.Refused](err)
		if ok && no.Status == http.StatusNotFound {
			slog.InfoContext(r.Context(), "a person's own app does not run yet", "event", "workspace.person_starting", "igloo_id", ig.ID.String(), "app", v.App)
			Starting(w, ig, v.App)
			return
		}
		if ok && no.Status == http.StatusPreconditionFailed {
			slog.WarnContext(r.Context(), "a guest's own app cannot run", "event", "workspace.person_refused", "igloo_id", ig.ID.String(), "app", v.App, "error", no.Message)
			render(w, http.StatusServiceUnavailable, blocked, map[string]string{"Why": "The server that " + ig.Name + " runs on is not set up to give guests an editor. Please tell an Iglu admin: the guide to live collaboration says how, in step 4."})
			return
		}
		failed(w, r, err)
	}
	return p
}

// peopleTransport connects to people's own apps, through each igloo's agent.
func (s *Service) peopleTransport() *http.Transport {
	return &http.Transport{
		MaxIdleConnsPerHost: 8, IdleConnTimeout: time.Minute, // an editor is hundreds of small files
		DialContext: func(ctx context.Context, _, addr string) (net.Conn, error) {
			host, _, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			parts := strings.Split(host, ".")
			var id pgtype.UUID
			if len(parts) != 3 || s.Person == nil {
				return nil, errors.New("workspace: nobody's own app is at " + host)
			}
			if err := id.Scan(parts[2]); err != nil {
				return nil, err
			}
			ig, err := store.New(s.pool).IglooByID(ctx, id)
			if err != nil {
				return nil, err
			}
			// The connection outlives the request it was made for.
			c, err := s.Person(context.WithoutCancel(ctx), ig, parts[1], parts[0])
			if err != nil {
				return nil, err
			}
			return streamConn{c}, nil
		},
	}
}

// streamConn is an agent's stream as a connection. The proxy sets no
// deadlines on it.
type streamConn struct{ agentapi.Stream }

func (streamConn) LocalAddr() net.Addr              { return &net.TCPAddr{} }
func (streamConn) RemoteAddr() net.Addr             { return &net.TCPAddr{} }
func (streamConn) SetDeadline(time.Time) error      { return nil }
func (streamConn) SetReadDeadline(time.Time) error  { return nil }
func (streamConn) SetWriteDeadline(time.Time) error { return nil }
