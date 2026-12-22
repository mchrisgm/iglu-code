package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// Spec §29.3: a step may show a video, only from a host an admin lists, with
// words for it, and the CSP lets the player load from those hosts alone.
func TestTutorialVideos(t *testing.T) {
	s, _ := authServer(t)
	frank := signIn(t, s, "microsoft", "carol")
	create := func(video, caption string) (int, string) {
		rec := send(s, http.MethodPost, "/api/admin/tutorials", `{"document":{"id":"desk-video","version":1,"title":"Desk","audience":["everyone"],"duration_min":2,"steps":[{"title":"Watch","video":"`+video+`","video_caption":"`+caption+`"}]}}`, frank)
		return rec.Code, rec.Body.String()
	}
	const video = "https://video.firm.example/desk.mp4"
	if code, body := create(video, "How to sit."); code != http.StatusUnprocessableEntity || !strings.Contains(body, "learning.video_hosts") {
		t.Errorf("a host not listed = %d %s", code, body)
	}
	if err := s.settings.Set(t.Context(), "learning.video_hosts", json.RawMessage(`["video.firm.example"]`)); err != nil {
		t.Fatal(err)
	}
	for what, v := range map[string][2]string{"no words": {video, ""}, "not https": {"http://video.firm.example/a.mp4", "x"}, "another host": {"https://evil.example/a.mp4", "x"}} {
		if code, body := create(v[0], v[1]); code != http.StatusUnprocessableEntity {
			t.Errorf("%s = %d %s", what, code, body)
		}
	}
	if code, body := create(video, "How to sit."); code != http.StatusCreated || !strings.Contains(body, video) {
		t.Fatalf("a listed host = %d %s", code, body)
	}
	got := send(s, http.MethodGet, "/api/tutorials/desk-video", "", frank)
	if !strings.Contains(got.Body.String(), `"video_caption":"How to sit."`) {
		t.Errorf("the player's step = %s", got.Body)
	}
	if csp := got.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "media-src 'self' https://video.firm.example;") {
		t.Errorf("CSP = %q", csp)
	}
}
