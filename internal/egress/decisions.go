package egress

import (
	"log/slog"
	"net"
	"strconv"

	"golang.org/x/time/rate"
)

// DecisionLog writes each decision to l, a JSON logger, as one line, at most perSecond a
// second; the rest are not written (spec §19.5: sampled at ≤200 lines/s).
func DecisionLog(l *slog.Logger, perSecond int) func(ig Igloo, host string, port int, reason string) {
	limit := rate.NewLimiter(rate.Limit(perSecond), perSecond)
	return func(ig Igloo, host string, port int, reason string) {
		if !limit.Allow() {
			return
		}
		to := net.JoinHostPort(host, strconv.Itoa(port))
		if reason == "" {
			l.Info("allow "+to, // #nosec G706 -- l writes JSON, which escapes control characters in the client's host
				"event", "egress.allow", "igloo_id", ig.ID, "user_id", ig.Owner, "host", host, "port", port)
			return
		}
		l.Warn("deny "+to+" ("+reason+")", // #nosec G706 -- as above
			"event", "egress.deny", "igloo_id", ig.ID, "user_id", ig.Owner, "host", host, "port", port, "reason", reason)
	}
}
