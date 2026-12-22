package workspace

import (
	"bufio"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// An app may answer 103 first, and the reverse proxy then clears every
// header: Iglu's own must still be on the real answer.
func TestAnEarlyAnswerKeepsIglusOwnHeaders(t *testing.T) {
	f := newFixture(t, Config{Domain: "ws.example", BaseURL: "https://iglu.example"})
	ada, id, short := f.person(t, "Ada")
	link, err := f.Open(context.Background(), ada, id, browser, "")
	if err != nil {
		t.Fatal(err)
	}
	cookie := f.do("GET", link, nil).Result().Cookies()[0]

	app, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = app.Close() }()
	go func() {
		c, err := app.Accept()
		if err != nil {
			return
		}
		defer func() { _ = c.Close() }()
		_, _ = http.ReadRequest(bufio.NewReader(c))
		_, _ = io.WriteString(c, "HTTP/1.1 103 Early Hints\r\nLink: </a.css>; rel=preload\r\n\r\nHTTP/1.1 200 OK\r\nContent-Length: 2\r\n\r\nhi")
	}()
	f.Upstream = func(ig store.Igloo, _ string) http.Handler {
		return f.proxyTo(&url.URL{Scheme: "http", Host: app.Addr().String()}, ig, "vscode")
	}
	front := httptest.NewServer(f.Service)
	defer front.Close()
	req, _ := http.NewRequest(http.MethodGet, front.URL+"/", nil)
	req.Host = short + ".ws.example"
	req.Header.Set("User-Agent", browser)
	req.AddCookie(cookie)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	h := res.Header
	if res.StatusCode != http.StatusOK || h.Get("X-Frame-Options") != "DENY" || h.Get("X-Content-Type-Options") != "nosniff" ||
		!strings.Contains(h.Get("Content-Security-Policy"), "frame-ancestors 'none'") || h.Get("Strict-Transport-Security") == "" {
		t.Errorf("after an early answer: %d %v", res.StatusCode, h)
	}
}
