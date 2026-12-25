// Package homeports gives each app of an igloo and each site of a home a port
// of its own, where a company gives it a name (extension spec §47). To a
// browser a port is an origin of its own, except for cookies: it sends those of
// a host to all of its ports, so each port's cookies have names of their own.
package homeports

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// ErrNoneFree means that every port of the range is in use.
var ErrNoneFree = errors.New("homeports: none is free")

// NoneFree says ErrNoneFree in words for the owner.
const NoneFree = "Every port that Iglu has for apps and sites is in use. End a site or delete an igloo, or give Iglu more ports in IGLU_HOME_PORTS."

// lock is the advisory lock on giving a port.
const lock = 0x1961_0047

// Ports gives out the ports that Iglu listens on.
type Ports struct {
	db        *store.DB
	base      *url.URL
	listening []int32
	// OnlyHTTPS says that plain HTTP is not wanted (extension spec §48).
	OnlyHTTPS func() bool
}

// Place is what a port serves: an igloo's app, or a site.
type Place struct {
	Port             int
	Igloo, App, Site string
}

// New gives out ports on base, the address that Iglu was set up at, until a
// request says which one its browser uses.
func New(pool *pgxpool.Pool, base string) (*Ports, error) {
	u, err := url.Parse(base)
	return &Ports{db: store.Route(pool), base: u, OnlyHTTPS: func() bool { return false }}, err
}

// Listen opens the ports from first to last, but for those that something else
// on the server has.
func (p *Ports) Listen(ctx context.Context, first, last int) []net.Listener {
	var open []net.Listener
	for port := first; port <= last; port++ {
		ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", ":"+strconv.Itoa(port))
		if err != nil {
			slog.InfoContext(ctx, "a port for igloos is left out", "event", "home.port_taken", "port", port, "error", err.Error())
			continue
		}
		open, p.listening = append(open, ln), append(p.listening, int32(ln.Addr().(*net.TCPAddr).Port)) //nolint:gosec // G115: a port
	}
	return open
}

// App is the origin of an igloo's app on the address that the browser used for
// Iglu. The app gets its port the first time.
func (p *Ports) App(ctx context.Context, igloo pgtype.UUID, app string) (string, error) {
	return p.origin(ctx, igloo, app, pgtype.UUID{})
}

// Site is App for a site.
func (p *Ports) Site(ctx context.Context, site pgtype.UUID) (string, error) {
	return p.origin(ctx, pgtype.UUID{}, "", site)
}

func (p *Ports) origin(ctx context.Context, igloo pgtype.UUID, app string, site pgtype.UUID) (string, error) {
	find := store.HomePortParams{Listening: p.listening, IglooID: igloo, App: app, SiteID: site}
	port, err := store.New(p.db).HomePort(ctx, find)
	if errors.Is(err, pgx.ErrNoRows) {
		err = pgx.BeginFunc(ctx, p.db, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", lock); err != nil {
				return err
			}
			q := store.New(tx)
			if port, err = q.HomePort(ctx, find); !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
			// One outside the range, from before the range changed.
			if err := q.LeaveHomePort(ctx, store.LeaveHomePortParams{IglooID: igloo, App: app, SiteID: site}); err != nil {
				return err
			}
			port, err = q.GiveHomePort(ctx, store.GiveHomePortParams{IglooID: igloo, App: app, SiteID: site, Listening: p.listening})
			return err
		})
		if errors.Is(err, pgx.ErrNoRows) {
			err = ErrNoneFree
		}
	}
	if err != nil {
		return "", err
	}
	at := p.used(ctx)
	scheme := "http"
	if at.secure {
		scheme = "https"
	}
	return scheme + "://" + net.JoinHostPort(at.iglu.Hostname(), strconv.Itoa(int(port))), nil
}

// used is where a request found Iglu.
type used struct {
	iglu   *url.URL
	secure bool // with a certificate of Iglu's own, which its ports have too
}

type usedKey struct{}

// Used notes the address of Iglu that a request used.
func Used(ctx context.Context, iglu string, secure bool) context.Context {
	u, err := url.Parse(iglu)
	if err != nil {
		return ctx // a Host that is none, which no browser sends
	}
	return context.WithValue(ctx, usedKey{}, used{u, secure})
}

func (p *Ports) used(ctx context.Context) used {
	if u, ok := ctx.Value(usedKey{}).(used); ok {
		return u
	}
	return used{iglu: p.base}
}

// Iglu is the address that Used noted, or empty.
func Iglu(ctx context.Context) string {
	if u, ok := ctx.Value(usedKey{}).(used); ok {
		return u.iglu.String()
	}
	return ""
}

// Iglu is the address of Iglu itself for the request of ctx.
func (p *Ports) Iglu(ctx context.Context) string { return p.used(ctx).iglu.String() }

// Host is the host of Iglu for the request of ctx, which its ports are on.
func (p *Ports) Host(ctx context.Context) string { return p.used(ctx).iglu.Hostname() }

type placeKey struct{}

// At is the place whose port a request came in on.
func At(ctx context.Context) (Place, bool) {
	place, ok := ctx.Value(placeKey{}).(Place)
	return place, ok
}

// Handler answers on the ports: with sites on a site's, and with apps on an
// app's and on one that nothing has.
func (p *Ports) Handler(apps, sites http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS == nil && p.OnlyHTTPS() {
			to := "https://" + r.Host + r.URL.RequestURI()
			if r.Method == http.MethodGet { // by way of the steps to trust Iglu, for a device that does not yet
				to = p.from(r) + "/https?to=" + url.QueryEscape(to)
			}
			http.Redirect(w, r, to, http.StatusTemporaryRedirect) //nolint:gosec // G710: the host that the browser asked
			return
		}
		ctx := Used(r.Context(), p.from(r), r.TLS != nil)
		next := apps
		if local, ok := ctx.Value(http.LocalAddrContextKey).(*net.TCPAddr); ok {
			at, err := store.New(p.db).AtHomePort(ctx, int32(local.Port)) //nolint:gosec // G115: a port
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				slog.ErrorContext(ctx, "what a port serves is not known", "event", "home.port_failed", "port", local.Port, "error", err.Error())
			}
			if at.Site != "" {
				next = sites
			}
			ctx = context.WithValue(ctx, placeKey{}, Place{Port: local.Port, Igloo: at.Igloo, App: at.App, Site: at.Site})
		}
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// from is the address of Iglu for a browser on one of the ports: the one that
// Iglu was set up at, with the host that the browser used.
func (p *Ports) from(r *http.Request) string {
	u := url.URL{Scheme: p.base.Scheme, Host: hostname(r.Host)}
	if r.TLS != nil {
		u.Scheme = "https"
	}
	if port := p.base.Port(); port != "" {
		u.Host = net.JoinHostPort(u.Host, port)
	} else if strings.Contains(u.Host, ":") {
		u.Host = "[" + u.Host + "]"
	}
	return u.String()
}

func hostname(host string) string {
	if h, _, err := net.SplitHostPort(host); err == nil {
		return h
	}
	return strings.Trim(host, "[]")
}

// Origin is the origin of the port that r came in on, as its browser sees it.
func Origin(r *http.Request) string {
	if r.TLS != nil {
		return "https://" + r.Host
	}
	return "http://" + r.Host
}

// Cookie is a port's own name for a cookie of Iglu's. Without HTTPS a browser
// refuses the prefix __Host-.
func Cookie(r *http.Request, name string) string {
	place, _ := At(r.Context())
	name += "-" + strconv.Itoa(place.Port)
	if r.TLS == nil {
		return strings.TrimPrefix(name, "__Host-")
	}
	return name
}

// Greet has a browser forget what it stored for the place that had the port
// before place. A browser does so only over HTTPS, and only there can a page
// have left a program behind that answers for the next one.
func Greet(w http.ResponseWriter, r *http.Request, place string) {
	name := Cookie(r, "__Host-iglu-at")
	was, err := r.Cookie(name)
	if err == nil && was.Value == place {
		return
	}
	if err == nil {
		w.Header().Set("Clear-Site-Data", `"cache", "storage"`)
	}
	http.SetCookie(w, &http.Cookie{Name: name, Value: place, Path: "/", MaxAge: 400 * 24 * 3600, HttpOnly: true, Secure: r.TLS != nil, SameSite: http.SameSiteLaxMode}) //nolint:gosec // G124: a home without HTTPS (D-978)
}

// Ours says whether a cookie at home is one of Iglu's own, which no app or site
// gets.
func Ours(name string) bool {
	return strings.HasPrefix(strings.TrimPrefix(name, "__Host-"), "iglu")
}

// Clean takes out of an app's answer what would reach beyond its port, to all
// of the host: cookies in place of Iglu's own, the end of all cookies, and the
// end of plain HTTP.
func Clean(h http.Header) {
	h.Del("Clear-Site-Data")
	h.Del("Strict-Transport-Security")
	h["Set-Cookie"] = slices.DeleteFunc(h["Set-Cookie"], func(line string) bool {
		c, err := http.ParseSetCookie(line)
		return err != nil || Ours(c.Name)
	})
}
