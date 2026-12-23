package hosting

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"golang.org/x/time/rate"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// RequestLog writes each request a site answered to l, a JSON logger, as one
// line, at most perSecond a second; the rest are not written (spec §19.5).
// The path carries no query string, which can hold a site's own secrets.
func RequestLog(l *slog.Logger, perSecond int) func(site store.Site, r Request) {
	limit := rate.NewLimiter(rate.Limit(perSecond), perSecond)
	return func(site store.Site, r Request) {
		if !limit.Allow() {
			return
		}
		level := slog.LevelInfo
		if r.Status >= 500 {
			level = slog.LevelWarn
		}
		l.Log(context.Background(), level, fmt.Sprintf("%s %s%s %d (%d ms)", r.Method, site.Name, r.Path, r.Status, r.Ms), // #nosec G706 -- l writes JSON, which escapes control characters in the path
			"event", "edge.request", "site", site.Name, "site_id", site.ID.String(), "igloo_id", site.IglooID.String(),
			"viewer_id", r.Viewer, "method", r.Method, "path", r.Path, "status", r.Status, "ms", r.Ms, "bytes", r.Bytes)
	}
}

// ParseRequest reads back a line of RequestLog's, if it is of the site.
func ParseRequest(line []byte, site string) (Request, bool) {
	var l struct {
		Site   string    `json:"site_id"`
		At     time.Time `json:"ts"`
		Method string    `json:"method"`
		Path   string    `json:"path"`
		Status int       `json:"status"`
		Ms     int       `json:"ms"`
		Viewer string    `json:"viewer_id"`
		Bytes  int64     `json:"bytes"`
	}
	if !bytes.Contains(line, []byte(site)) || json.Unmarshal(line, &l) != nil || l.Site != site {
		return Request{}, false
	}
	return Request{At: l.At, Method: l.Method, Path: l.Path, Status: l.Status, Ms: l.Ms, Viewer: l.Viewer, Bytes: l.Bytes}, true
}
