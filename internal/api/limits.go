package api

import (
	"context"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/mchrisgm/iglu-code/internal/servers"
)

// personPerMinute is how many downloads a person may start, and how many
// requests they may decide, a minute (spec §15.3): more than anyone does by
// hand, too few to empty an igloo or wave everything through with a script.
const personPerMinute = 60

// personLimits are the operations each person's limits count, by limit.
// Answers in an access review are not among them: it asks for hundreds.
var personLimits = map[string]string{
	"CreateDownloadRequest": "downloads",
	"GetDownloadFile":       "downloads",

	"DecideDownloadRequest":   "decisions",
	"DecideAccessRequest":     "decisions",
	"DecideDataAccessRequest": "decisions",
	"DecideBarrierCrossing":   "decisions",
	"DecideBudgetTopUp":       "decisions",
	"DecideCommandRequest":    "decisions",
	"ApproveChangeRequest":    "decisions",
	"RejectChangeRequest":     "decisions",
	"ReviewChangeRequest":     "decisions",
}

// withinPersonLimit counts a request against its person's limit, if it has
// one, and answers 429 when they are over it.
func (s *Server) withinPersonLimit(ctx context.Context, w http.ResponseWriter, operation string) bool {
	limit := personLimits[operation]
	session, signedIn := currentSession(ctx)
	if limit == "" || !signedIn {
		return true
	}
	ok, retry, err := servers.Allow(ctx, s.export.Pool, limit+":"+session.UserID, personPerMinute)
	if err != nil {
		slog.ErrorContext(ctx, "a rate limit could not be read", "event", "http.limit_failed", "limit", limit, "error", err.Error())
		WriteError(w, http.StatusInternalServerError, "internal", "Something went wrong on our side.", nil)
		return false
	}
	if !ok {
		retryAfter(w, retry)
		WriteError(w, http.StatusTooManyRequests, "rate_limited", "That was a lot of "+limit+" in one minute. Wait a moment and try again.", nil)
	}
	return ok
}

func retryAfter(w http.ResponseWriter, d time.Duration) {
	w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(d.Seconds()))))
}
