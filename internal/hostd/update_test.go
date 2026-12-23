package hostd

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/hostapi"
	"github.com/mchrisgm/iglu-code/internal/release"
	"github.com/mchrisgm/iglu-code/internal/release/releasetest"
)

func TestUpdateTakesOnlyASignedHostd(t *testing.T) {
	_, f, key := releasetest.Signed(t, release.Hostd, "v1.3.0", []byte("new"))
	path, left := filepath.Join(t.TempDir(), "iglu-hostd"), 0
	if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := &Server{Addr: "10.0.10.11:8790", Leave: func() { left++ }, Update: release.Program{Name: release.Hostd, Version: "v1.2.0", Path: path, Key: key, Units: t.TempDir(),
		Run: func(context.Context, string, ...string) ([]byte, error) { return []byte("v1.3.0"), nil }}}
	send := func(f release.File, body string) *httptest.ResponseRecorder {
		about, _ := json.Marshal(f)
		req := httptest.NewRequest(http.MethodPost, "/update", strings.NewReader(body))
		req.Header.Set(hostapi.ReleaseHeader, base64.StdEncoding.EncodeToString(about))
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, req)
		return w
	}
	forged := f
	forged.Version = "v9.0.0"
	for name, w := range map[string]*httptest.ResponseRecorder{"forged": send(forged, "new"), "other bytes": send(f, "other")} {
		if now, _ := os.ReadFile(path); w.Code != http.StatusUnprocessableEntity || string(now) != "old" || left != 0 { //nolint:gosec // the test's own file
			t.Errorf("%s: %d %s, with %q in place", name, w.Code, w.Body, now)
		}
	}
	if w := send(f, "new"); w.Code != http.StatusNoContent || left != 1 {
		t.Errorf("the signed one: %d %s, left %d times", w.Code, w.Body, left)
	}
	if now, _ := os.ReadFile(path); string(now) != "new" { //nolint:gosec // the test's own file
		t.Errorf("%q is in place", now)
	}
	if w := post(t, s.Handler(), "version", struct{}{}); !strings.Contains(w.Body.String(), `"v1.2.0"`) {
		t.Errorf("version %s", w.Body)
	}
}
