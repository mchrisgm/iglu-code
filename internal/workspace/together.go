package workspace

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// ownPath is where a workspace's host answers for Iglu and not for the app.
const ownPath = "/__iglu/"

// banner shows who else is in the igloo, on every page of its apps (spec
// §12.19).
//
//go:embed banner.js
var banner []byte

// together serves the banner's script and what it shows.
func (s *Service) together(w http.ResponseWriter, r *http.Request, ig store.Igloo, v visit, rest string) {
	h := w.Header()
	switch rest {
	case ownPath + "together.js":
		h.Set("Content-Type", "text/javascript; charset=utf-8")
		h.Set("Cache-Control", "no-cache")
		_, _ = w.Write(banner)
	case ownPath + "together":
		var with Together
		if s.Together != nil {
			var err error
			if with, err = s.Together(r.Context(), ig.ID); err != nil {
				slog.ErrorContext(r.Context(), "who is in an igloo is not known", "event", "workspace.together_failed", "igloo_id", ig.ID.String(), "error", err.Error())
				http.Error(w, "Iglu cannot say who is here just now.", http.StatusInternalServerError)
				return
			}
		}
		// Everyone but the reader; for a guest, the owner first.
		said := map[string]any{"role": v.Role, "link": s.iglu(r.Context()) + "/igloos/" + ig.ID.String()}
		people := []Present{}
		if v.guest() {
			people = append(people, Present{Name: with.Owner, Role: Owner})
			said["until"], said["link"] = v.as.Until, s.iglu(r.Context())+v.as.Page
		}
		for _, p := range with.Guests {
			if p.ID != v.ID {
				people = append(people, p)
			}
		}
		said["people"] = people
		h.Set("Content-Type", "application/json")
		h.Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(said)
	default:
		s.page(w, r, http.StatusNotFound, notFound, nil)
	}
}

// isPage says whether the browser asks for a page of its own, as opposed to a
// frame or a file.
func isPage(r *http.Request) bool {
	return r.Method == http.MethodGet && r.Header.Get("Sec-Fetch-Dest") == "document"
}

// maxPage bounds a page that gets the banner. The terminal's holds its whole
// program, under 1 MB.
const maxPage = 8 << 20

var headTag = regexp.MustCompile(`(?i)<head(\s[^>]*)?>`)

// addBanner puts the banner's script into an app's own page.
func (s *Service) addBanner(res *http.Response, at string) error {
	if res.StatusCode != http.StatusOK || !isPage(res.Request) || res.Header.Get("Content-Encoding") != "" ||
		!strings.HasPrefix(res.Header.Get("Content-Type"), "text/html") || res.Header.Get("Content-Disposition") != "" || res.ContentLength > maxPage {
		return nil
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, maxPage+1))
	if err != nil {
		return err
	}
	if where := headTag.FindIndex(body); where != nil && len(body) <= maxPage {
		tag := `<script src="` + s.prefix(at) + ownPath + `together.js" defer></script>`
		body = append(body[:where[1]:where[1]], append([]byte(tag), body[where[1]:]...)...)
	}
	res.Body = struct {
		io.Reader
		io.Closer
	}{io.MultiReader(bytes.NewReader(body), res.Body), res.Body}
	if res.ContentLength = -1; len(body) <= maxPage {
		res.ContentLength = int64(len(body))
		res.Header.Set("Content-Length", strconv.Itoa(len(body)))
	} else {
		res.Header.Del("Content-Length")
	}
	res.Header.Del("ETag") // a copy the browser kept may lack the banner
	return nil
}
