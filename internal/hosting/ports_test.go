package hosting

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/homeports"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// Extension spec §47: a site at home needs no web zone, because it is on a
// port of its own.
func TestASiteAtHomeIsOnAPortOfItsOwn(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	delete(f.svc.Settings.(values), "hosting.web_zone")
	ports, err := homeports.New(f.pool, "http://192.168.1.10:8787")
	if err != nil {
		t.Fatal(err)
	}
	f.svc.Ports = ports
	free, err := net.Listen("tcp", ":0") //nolint:gosec // G102: as Iglu does
	if err != nil {
		t.Fatal(err)
	}
	first := free.Addr().(*net.TCPAddr).Port
	_ = free.Close()
	app := &upstream{}
	if _, err := f.pool.Exec(ctx, `UPDATE igloos SET ip = '10.20.0.5'`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `INSERT INTO sessions (id_hash, user_id, auth_provider, user_agent, created_at, last_seen_at, expires_at)
		VALUES ('alice', $1, 'home', '', now(), now(), now() + interval '1 day')`, f.owner); err != nil {
		t.Fatal(err)
	}
	e := &Edge{Sites: f.svc, Sessions: keys{"alice": f.owner}, BaseURL: "https://not.this", Now: func() time.Time { return f.now },
		Upstream: func(store.Site, store.Igloo) http.Handler { return app }}
	open := 0
	for _, ln := range ports.Listen(ctx, first, first+2) {
		open++
		srv := &httptest.Server{Listener: ln, Config: &http.Server{Handler: ports.Handler(http.NotFoundHandler(), e)}} //nolint:gosec // G112: a test
		srv.Start()
		defer srv.Close()
	}

	at := homeports.Used(ctx, "http://127.0.0.1:8787", false)
	site, err := f.svc.Create(at, alice, f.igloo, Draft{Name: "myapp", Type: "live_port", Port: 8501, Exposure: "private"})
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(site.Address)
	if err != nil || u.Hostname() != "127.0.0.1" || u.Port() == "" || u.Port() == "8787" {
		t.Fatalf("address = %q", site.Address)
	}
	if again := f.svc.Address(at, "myapp"); again != site.Address {
		t.Errorf("address by name = %q, want %q", again, site.Address)
	}
	if name, err := f.svc.CheckName(at, f.owner, "", "other"); err != nil || !name.Available || name.Address != "" {
		t.Errorf("a name that no site has = %+v, %v", name, err)
	}

	jar, _ := cookiejar.New(nil)
	do := func(c *http.Client, address string) (code int, header http.Header, path, body string) {
		t.Helper()
		req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, address, nil)
		req.Header.Set("User-Agent", browser)
		res, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		raw, _ := io.ReadAll(res.Body)
		return res.StatusCode, res.Header, res.Request.URL.Path, string(raw)
	}
	stays := func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	if code, header, _, _ := do(&http.Client{CheckRedirect: stays}, site.Address+"page?x=1"); code != http.StatusFound || header.Get("Location") != "http://127.0.0.1:8787/sites/open?name=myapp&next=%2Fpage%3Fx%3D1" {
		t.Errorf("a browser without a ticket = %d to %q", code, header.Get("Location"))
	}
	link, err := f.svc.Open(at, audit.Actor{UserID: f.owner}, []byte("alice"), browser, "myapp", "/page?x=1", nil)
	if err != nil || !strings.HasPrefix(link, site.Address) {
		t.Fatalf("open = %q, %v", link, err)
	}
	mine := &http.Client{Jar: jar}
	got, header, path, body := do(mine, link)
	if got != http.StatusOK || body != "hello" || path != "/page" {
		t.Fatalf("the owner sees %d %.200s at %s", got, body, path)
	}
	if header.Get("Strict-Transport-Security") != "" || header.Get("Clear-Site-Data") != "" {
		t.Error("a site has the browser want HTTPS, or forget its cookies, on the whole host")
	}
	if got := header.Values("Set-Cookie"); !slices.Equal(got, []string{"theme=dark; Path=/"}) {
		t.Errorf("the site set %q", got)
	}
	if app.got.Header.Get("Cookie") != "" {
		t.Errorf("the site got %q", app.got.Header.Get("Cookie"))
	}

	// The names of a zone mean nothing at home, and a site that ended has no port.
	if e.Owns(httptest.NewRequest(http.MethodGet, "http://myapp.apps.firm.internal/", nil)) {
		t.Error("a home has names in a web zone")
	}
	if err := f.svc.Revoke(at, alice, site.ID.String(), "done with it"); err != nil {
		t.Fatal(err)
	}
	if code, _, _, _ := do(mine, site.Address); code != http.StatusNotFound {
		t.Errorf("a site that ended = %d", code)
	}
	if left := f.svc.Address(at, "myapp"); left != "" {
		t.Errorf("a site that ended is at %q", left)
	}

	// One more site than there are ports.
	f.ents[f.owner]["hosting.max_sites"] = json.RawMessage(`10`)
	for i := range open + 1 {
		_, err := f.svc.Create(at, alice, f.igloo, Draft{Name: fmt.Sprintf("site-%d", i), Type: "live_port", Port: 8501 + i, Exposure: "private"})
		if want := map[bool]string{true: "no_port"}[i == open]; code(err) != want {
			t.Errorf("site %d of %d ports: %q, want %q", i+1, open, code(err), want)
		}
	}
}
