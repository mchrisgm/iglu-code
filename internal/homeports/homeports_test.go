package homeports

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
)

const base = "http://192.168.1.10:8787"

func newPorts(t *testing.T) (*Ports, *pgxpool.Pool) {
	t.Helper()
	pool, err := store.Open(t.Context(), storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := store.Prepare(t.Context(), pool); err != nil {
		t.Fatal(err)
	}
	p, err := New(pool, base)
	if err != nil {
		t.Fatal(err)
	}
	return p, pool
}

// igloo adds an igloo with a site and returns their ids.
func igloo(t *testing.T, pool *pgxpool.Pool, name string) (ig, site pgtype.UUID) {
	t.Helper()
	if err := pool.QueryRow(t.Context(), `WITH u AS (INSERT INTO users (display_name) VALUES ('Sam') RETURNING id),
		i AS (INSERT INTO igloos (owner_id, name, status) SELECT id, $1, 'running' FROM u RETURNING id, owner_id)
		INSERT INTO sites (igloo_id, owner_id, name, type, port) SELECT id, owner_id, $1 || '-site', 'live_port', 3000 FROM i RETURNING igloo_id, id`, name).Scan(&ig, &site); err != nil {
		t.Fatal(err)
	}
	return ig, site
}

func TestEveryAppAndSiteHasAPortThatStays(t *testing.T) {
	p, pool := newPorts(t)
	p.listening = []int32{8800, 8801, 8803}
	one, site := igloo(t, pool, "one")
	two, _ := igloo(t, pool, "two")
	app := func(ig pgtype.UUID, app, want string) {
		t.Helper()
		if got, err := p.App(t.Context(), ig, app); err != nil || got != want {
			t.Errorf("%s of an igloo is at %s, %v, want %s", app, got, err, want)
		}
	}
	app(one, "vscode", "http://192.168.1.10:8800")
	app(one, "jupyterlab", "http://192.168.1.10:8801")
	app(one, "vscode", "http://192.168.1.10:8800")
	if got, err := p.Site(t.Context(), site); err != nil || got != "http://192.168.1.10:8803" {
		t.Errorf("a site is at %s, %v", got, err)
	}
	if _, err := p.App(t.Context(), two, "vscode"); !errors.Is(err, ErrNoneFree) {
		t.Errorf("a fourth place among three ports = %v", err)
	}

	// The end of a site and of an igloo free their ports, the longest given first.
	if _, err := pool.Exec(t.Context(), "UPDATE sites SET ended_at = now() WHERE id = $1", site); err != nil {
		t.Fatal(err)
	}
	app(two, "vscode", "http://192.168.1.10:8803")
	if _, err := pool.Exec(t.Context(), "DELETE FROM igloos WHERE id = $1", one); err != nil {
		t.Fatal(err)
	}
	app(two, "terminal", "http://192.168.1.10:8800")

	// A port that Iglu no longer listens on is given up.
	p.listening = []int32{8801, 8802}
	app(two, "vscode", "http://192.168.1.10:8802")
	app(two, "terminal", "http://192.168.1.10:8801")
}

func TestLinksUseTheAddressOfTheBrowser(t *testing.T) {
	p, pool := newPorts(t)
	p.listening = []int32{8800}
	ig, _ := igloo(t, pool, "one")
	for _, c := range []struct {
		iglu   string
		secure bool
		want   string
	}{
		{"http://iglu.local:8787", false, "http://iglu.local:8800"},
		{"http://[fd12::3]:8787", false, "http://[fd12::3]:8800"},
		{"https://iglu.local:8787", true, "https://iglu.local:8800"},
		{"https://iglu.example.net", false, "http://iglu.example.net:8800"}, // a proxy has the certificate, not the port
		{"http://no\x7fhost", false, "http://192.168.1.10:8800"},
	} {
		ctx := Used(t.Context(), c.iglu, c.secure)
		if got, err := p.App(ctx, ig, "vscode"); err != nil || got != c.want {
			t.Errorf("from %s, the app is at %s, %v, want %s", c.iglu, got, err, c.want)
		}
	}
	if got := p.Iglu(t.Context()); got != base {
		t.Errorf("with no request, Iglu is at %s", got)
	}

	for host, want := range map[string]string{"192.168.1.10:8800": base, "iglu.local:8800": "http://iglu.local:8787", "[fd12::3]:8800": "http://[fd12::3]:8787"} {
		if got := p.from(&http.Request{Host: host}); got != want {
			t.Errorf("from %s, Iglu is at %s, want %s", host, got, want)
		}
	}
	if got := p.from(&http.Request{Host: "iglu.local:8800", TLS: &tls.ConnectionState{}}); got != "https://iglu.local:8787" {
		t.Errorf("over HTTPS, Iglu is at %s", got)
	}
}

func TestPortsLeaveForHTTPSOnceTheOwnerWantsNothingElse(t *testing.T) {
	p, _ := newPorts(t)
	p.OnlyHTTPS = func() bool { return true }
	h := p.Handler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) }), nil)
	// A page goes over the steps for a device that does not trust Iglu yet.
	for method, want := range map[string]string{
		http.MethodGet: "http://nas:8787/https?to=https%3A%2F%2Fnas%3A8800%2Fa%3Fb%3Dc", http.MethodPost: "https://nas:8800/a?b=c",
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(method, "http://nas:8800/a?b=c", nil))
		if got := rec.Header().Get("Location"); rec.Code != http.StatusTemporaryRedirect || got != want {
			t.Errorf("plain %s = %d to %q", method, rec.Code, got)
		}
	}
	req := httptest.NewRequest(http.MethodGet, "https://nas:8800/a?b=c", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusTeapot {
		t.Errorf("HTTPS = %d", rec.Code)
	}
}

func TestAPortAnswersForWhatHasIt(t *testing.T) {
	p, pool := newPorts(t)
	taken, err := net.Listen("tcp", ":0") //nolint:gosec // G102: as Iglu does
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = taken.Close() }()
	first := taken.Addr().(*net.TCPAddr).Port
	open := p.Listen(context.Background(), first, first+3)
	if len(open) == 0 || len(open) > 3 || open[0].Addr().(*net.TCPAddr).Port == first {
		t.Fatalf("%d ports are open beside one that something else has", len(open))
	}
	say := func(who string) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			at, _ := At(r.Context())
			_, _ = io.WriteString(w, who+" "+at.App+at.Site+" "+Cookie(r, "__Host-iglu-ws")+" "+p.Iglu(r.Context())) //nolint:gosec // G705: a test
		})
	}
	handler := p.Handler(say("app"), say("site"))
	for _, ln := range open {
		srv := &httptest.Server{Listener: ln, Config: &http.Server{Handler: handler}} //nolint:gosec // G112: a test
		srv.Start()
		defer srv.Close()
	}
	get := func(port int32) string {
		res, err := http.Get("http://127.0.0.1:" + strconv.Itoa(int(port)))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		body, _ := io.ReadAll(res.Body)
		return string(body)
	}
	ig, site := igloo(t, pool, "one")
	if _, err := p.App(t.Context(), ig, "vscode"); err != nil {
		t.Fatal(err)
	}
	port := strconv.Itoa(int(p.listening[0]))
	if got := get(p.listening[0]); got != "app vscode iglu-ws-"+port+" http://127.0.0.1:8787" {
		t.Errorf("the app's port said %q", got)
	}
	if _, err := pool.Exec(t.Context(), "UPDATE home_ports SET igloo_id = NULL, app = '', site_id = $1", site); err != nil {
		t.Fatal(err)
	}
	if got := get(p.listening[0]); !strings.HasPrefix(got, "site one-site ") {
		t.Errorf("the site's port said %q", got)
	}
	if _, err := pool.Exec(t.Context(), "UPDATE sites SET ended_at = now()"); err != nil {
		t.Fatal(err)
	}
	if got := get(p.listening[0]); !strings.HasPrefix(got, "app  ") {
		t.Errorf("a port that nothing has said %q", got)
	}
}

func TestABrowserForgetsWhatThePlaceBeforeStored(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "https://iglu.local:8800/", nil)
	r = r.WithContext(context.WithValue(r.Context(), placeKey{}, Place{Port: 8800}))
	greet := func(place string) (cleared bool) {
		rec := httptest.NewRecorder()
		Greet(rec, r, place)
		for _, c := range rec.Result().Cookies() {
			if c.Name != "__Host-iglu-at-8800" || !Ours(c.Name) {
				t.Errorf("the cookie is %s", c.Name)
			}
			r.Header.Set("Cookie", c.Name+"="+c.Value)
		}
		return rec.Header().Get("Clear-Site-Data") != ""
	}
	for i, c := range []struct {
		place   string
		cleared bool
	}{{"one", false}, {"one", false}, {"two", true}, {"two", false}} {
		if got := greet(c.place); got != c.cleared {
			t.Errorf("visit %d, to %s: cleared = %t", i, c.place, got)
		}
	}
}
