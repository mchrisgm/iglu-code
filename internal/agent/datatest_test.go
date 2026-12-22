package agent

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// §8.4: Test from the igloo runs as dev and answers what was tried.
func TestAnAttachedSourceIsTestedFromTheIgloo(t *testing.T) {
	var ran []string
	said := "motd\n{\"ok\": true, \"check\": \"SELECT 1\", \"detail\": \"\"}\n"
	s := &Server{Git: Git{Run: func(_ context.Context, argv, _ []string, _ io.Writer) ([]byte, error) {
		ran = argv
		return []byte(said), nil
	}}}
	get := func(source string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		s.testData(w, httptest.NewRequest(http.MethodGet, "/data/test?source="+source, nil))
		return w
	}
	if w := get("trades-uat"); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"ok":true,"check":"SELECT 1"`) || ran[len(ran)-1] != "trades-uat" {
		t.Errorf("%d %s %v", w.Code, w.Body, ran)
	}
	ran = nil
	if w := get("..%2Fetc"); w.Code != http.StatusBadRequest || ran != nil {
		t.Errorf("a bad name: %d %v", w.Code, ran)
	}
	said = "Traceback"
	if w := get("trades-uat"); !strings.Contains(w.Body.String(), `"ok":false`) {
		t.Errorf("no answer: %s", w.Body)
	}
}
