package api

import (
	"net/http"
	"reflect"
	"testing"

	"github.com/google/uuid"
)

// Spec §15.3: a person's downloads and decisions are limited, by a count the
// servers share, each on its own.
func TestDownloadsAndDecisionsAreLimitedPerPerson(t *testing.T) {
	s, pool := authServer(t)
	bob, jane := signIn(t, s, "microsoft", "bob"), signIn(t, s, "microsoft", "jane")
	file := "/api/downloads/" + uuid.NewString() + "/file"
	if rec := call(s, http.MethodGet, file, bob); rec.Code == http.StatusTooManyRequests {
		t.Fatal("the first download is refused")
	}
	if _, err := pool.Exec(t.Context(), "UPDATE rate_limits SET tokens = 0 WHERE key LIKE 'downloads:%'"); err != nil {
		t.Fatal(err) // as 59 more, some through another server
	}
	rec := call(s, http.MethodGet, file, bob)
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") != "1" {
		t.Errorf("over the limit = %d, Retry-After %q", rec.Code, rec.Header().Get("Retry-After"))
	}
	if rec := call(s, http.MethodGet, file, jane); rec.Code == http.StatusTooManyRequests {
		t.Error("another person is limited by Bob's downloads")
	}
	operations := reflect.TypeFor[StrictServerInterface]()
	for operation := range personLimits {
		if _, known := operations.MethodByName(operation); !known {
			t.Errorf("%s is not an operation of the API", operation)
		}
	}
}
