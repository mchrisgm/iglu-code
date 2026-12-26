package workspace

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/homeports"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// Extension spec §47 and §57.5, criterion 8: an app at home is on a port of its
// own, whose page can do nothing as the owner on another port.
func TestAnAppAtHomeIsOnAPortOfItsOwn(t *testing.T) {
	f := newFixture(t, Config{BaseURL: "http://192.168.1.10:8787"})
	ports, err := homeports.New(f.pool, f.cfg.BaseURL)
	if err != nil {
		t.Fatal(err)
	}
	f.cfg.Ports = ports
	free, err := net.Listen("tcp", ":0") //nolint:gosec // G102: as Iglu does
	if err != nil {
		t.Fatal(err)
	}
	first := free.Addr().(*net.TCPAddr).Port
	_ = free.Close()
	for _, ln := range ports.Listen(t.Context(), first, first+4) {
		srv := &httptest.Server{Listener: ln, Config: &http.Server{Handler: ports.Handler(f, http.NotFoundHandler())}} //nolint:gosec // G112: a test
		srv.Start()
		defer srv.Close()
	}
	var sent http.Header
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sent = r.Header
		w.Header().Add("Set-Cookie", "iglu=stolen")
		w.Header().Set("Clear-Site-Data", `"cookies"`)
		w.Header().Set("Strict-Transport-Security", "max-age=1")
		w.Header().Add("Set-Cookie", "theme=dark")
		_, _ = io.WriteString(w, "code-server")
	}))
	defer app.Close()
	target, _ := url.Parse(app.URL)
	f.Upstream = func(ig store.Igloo, v Visitor) http.Handler { return f.reverse(target, ig, v) }

	session, id, _ := f.person(t, "Sam")
	newBrowser := func() *http.Client {
		jar, _ := cookiejar.New(nil) // like a browser's, it knows no ports
		return &http.Client{Jar: jar}
	}
	mine := newBrowser()
	do := func(c *http.Client, method, address, origin string) (int, http.Header, string) {
		t.Helper()
		req, _ := http.NewRequestWithContext(context.Background(), method, address, nil)
		req.Header.Set("User-Agent", "test")
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		res, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		body, _ := io.ReadAll(res.Body)
		return res.StatusCode, res.Header, string(body)
	}
	open := func(app string) string {
		t.Helper()
		ctx := homeports.Used(t.Context(), "http://127.0.0.1:8787", false) // the browser used another address than the first start
		link, err := f.Open(ctx, session, id, "test", app)
		if err != nil {
			t.Fatal(err)
		}
		if code, _, body := do(mine, http.MethodGet, link, ""); code != http.StatusOK || body != "code-server" {
			t.Fatalf("%s at %s = %d %.200s", app, link, code, body)
		}
		u, _ := url.Parse(link)
		return "http://" + u.Host
	}
	code := open("vscode")
	if sent.Get("Cookie") != "" {
		t.Errorf("the igloo got %q", sent.Get("Cookie"))
	}
	_, header, _ := do(mine, http.MethodGet, code+"/", "")
	if header.Get("Strict-Transport-Security") != "" || header.Get("Clear-Site-Data") != "" {
		t.Error("an app has the browser want HTTPS, or forget its cookies, on the whole host")
	}
	if got := header.Values("Set-Cookie"); !slices.Equal(got, []string{"theme=dark"}) {
		t.Errorf("the igloo set %q", got)
	}
	if header.Get("Strict-Transport-Security") != "" {
		t.Error("a port asks for HTTPS, which would shut the browser out of the whole host")
	}

	// The jar sends each port's cookies to all of them.
	if _, err := f.pool.Exec(t.Context(), `UPDATE igloos SET apps_json = '{"apps":["vscode","terminal"]}'`); err != nil {
		t.Fatal(err)
	}
	terminal := open("terminal")
	if terminal == code {
		t.Fatal("two apps share a port")
	}
	if got, _, _ := do(newBrowser(), http.MethodGet, terminal+"/", ""); got != http.StatusNotFound {
		t.Errorf("a browser without a ticket = %d", got)
	}
	if got, _, _ := do(mine, http.MethodPost, terminal+"/", code); got != http.StatusForbidden {
		t.Errorf("a page on one port posts to another = %d", got)
	}
	if got, _, _ := do(mine, http.MethodPost, terminal+"/", terminal); got != http.StatusOK {
		t.Errorf("a page posts to its own port = %d", got)
	}
	if _, _, body := do(mine, http.MethodGet, "http://"+net.JoinHostPort("127.0.0.1", strconv.Itoa(first+4))+"/", ""); !strings.Contains(body, "http://127.0.0.1:8787") {
		t.Errorf("a port that nothing has shows %.300s", body)
	}
}
