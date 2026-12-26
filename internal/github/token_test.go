package github

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/identity"
)

func TestATokenOfOnesOwn(t *testing.T) {
	status, body := http.StatusOK, `{"id":583231,"login":"robin","name":""}`
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/user" || r.Header.Get("Authorization") != "Bearer github_pat_1" {
			t.Errorf("asked %s with %q", r.URL, r.Header.Get("Authorization"))
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	defer gh.Close()
	own, ctx := NewToken(gh.URL), context.Background()

	p, err := own.Profile(ctx, "github_pat_1")
	if err != nil || p.Provider != identity.GitHub || p.Subject != "583231" || p.Login != "robin" || p.DisplayName != "robin" || p.RefreshToken != "github_pat_1" {
		t.Errorf("profile %+v, %v", p, err)
	}
	now, err := own.Refresh(ctx, "github_pat_1")
	if err != nil || now.AccessToken != "github_pat_1" || now.RefreshToken != "github_pat_1" || now.Subject != "583231" || !now.GroupsUnknown || now.AccessExpiry.IsZero() {
		t.Errorf("refreshed %+v, %v", now, err)
	}

	status, body = http.StatusUnauthorized, `{"message":"Bad credentials"}`
	if _, err := own.Refresh(ctx, "github_pat_1"); !errors.Is(err, identity.ErrRevoked) {
		t.Errorf("a withdrawn token: %v", err)
	}
	status = http.StatusBadGateway
	if _, err := own.Refresh(ctx, "github_pat_1"); err == nil || errors.Is(err, identity.ErrRevoked) {
		t.Errorf("GitHub is down: %v", err)
	}
}
