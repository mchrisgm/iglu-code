package status

import (
	"crypto/sha256"
	"encoding/base64"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestThePageShowsEachComponentAsAnIconAndAWord(t *testing.T) {
	var b strings.Builder
	s := Status{State: Degraded, UpdatedAt: time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC), Components: []Component{
		{ID: "egress", Name: "Egress", State: Degraded, Message: "<b>slow</b>"},
		{ID: "node-1", Name: "Compute node 1", State: Operational},
	}}
	if err := Render(&b, s, false); err != nil {
		t.Fatal(err)
	}
	html := b.String()
	for _, want := range []string{"Some parts of Iglu are slow", "Compute node 1", "badge--degraded", ">Degraded</span>", "&lt;b&gt;slow&lt;/b&gt;", `datetime="2026-12-20T12:00:00Z"`} {
		if !strings.Contains(html, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	style := regexp.MustCompile(`(?s)<style>(.*)</style>`).FindStringSubmatch(html)[1]
	sum := sha256.Sum256([]byte(style))
	if "'sha256-"+base64.StdEncoding.EncodeToString(sum[:])+"'" != StyleHash {
		t.Fatal("the inline style does not match the hash the Content-Security-Policy allows")
	}

	b.Reset()
	if err := Render(&b, s, true); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(b.String(), "Egress") || !strings.Contains(b.String(), "Sign in") {
		t.Fatal("signed out, the page shows only how to sign in")
	}
}

// The page copies Iglu's tokens; each copy must equal the token it names.
func TestThePageUsesTheDesignTokens(t *testing.T) {
	raw, err := os.ReadFile("../../web/src/styles/tokens.css")
	if err != nil {
		t.Fatal(err)
	}
	decl := regexp.MustCompile(`(?m)^\s*(--[a-z0-9-]+):\s*([^;]+);`)
	tokens := map[string]string{}
	for _, m := range decl.FindAllStringSubmatch(string(raw), -1) {
		if _, seen := tokens[m[1]]; !seen { // the first is :root's; later ones are media queries
			tokens[m[1]] = m[2]
		}
	}
	ref := regexp.MustCompile(`^var\((--[a-z0-9-]+)\)$`)
	resolve := func(v string) string {
		for m := ref.FindStringSubmatch(v); m != nil; m = ref.FindStringSubmatch(v) {
			v = tokens[m[1]]
		}
		return v
	}
	root := pageCSS[:strings.Index(pageCSS, "}")]
	copies := decl.FindAllStringSubmatch(root, -1)
	if len(copies) < 10 {
		t.Fatalf("found only %d copied tokens", len(copies))
	}
	for _, m := range copies {
		if got := resolve(tokens[m[1]]); got != m[2] {
			t.Errorf("%s is %q in tokens.css, %q on the status page", m[1], got, m[2])
		}
	}
}

func TestTheFeedListsPostsNewestChangeFirst(t *testing.T) {
	at := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	s := Status{UpdatedAt: at, Active: []Incident{{ID: "11111111-1111-1111-1111-111111111111", Kind: KindIncident, Title: "Slow <sign-in>", Body: "**Looking**", Impact: Degraded,
		StartsAt: at, CreatedAt: at, UpdatedAt: at, Updates: []Update{{Body: "Found it", At: at.Add(time.Hour)}}}},
		Past: []Incident{{ID: "22222222-2222-2222-2222-222222222222", Kind: KindMaintenance, Title: "Upgrade", Impact: Maintenance, StartsAt: at.Add(-48 * time.Hour), CreatedAt: at.Add(-72 * time.Hour), UpdatedAt: at.Add(-48 * time.Hour)}}}
	var b strings.Builder
	if err := Feed(&b, s, "https://iglu.firm.example/"); err != nil {
		t.Fatal(err)
	}
	feed := b.String()
	for _, want := range []string{`<feed xmlns="http://www.w3.org/2005/Atom">`, "<id>https://iglu.firm.example/status</id>", "<updated>2026-12-20T13:00:00Z</updated>",
		"<title>Slow &lt;sign-in&gt; (Degraded)</title>", "&lt;strong&gt;Looking&lt;/strong&gt;", "Found it", `rel="self"`, "urn:uuid:2222"} {
		if !strings.Contains(feed, want) {
			t.Errorf("feed lacks %q:\n%s", want, feed)
		}
	}
	if strings.Index(feed, "urn:uuid:1111") > strings.Index(feed, "urn:uuid:2222") {
		t.Error("the newest change comes first")
	}
}
