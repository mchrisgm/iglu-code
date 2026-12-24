package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

func do(t *testing.T, s *Server, method, path string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, httptest.NewRequest(method, path, nil))
	return rec
}

func decode[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("Content-Type = %q, want application/json", ct)
	}
	var v T
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatalf("body is not JSON: %v\n%s", err, rec.Body.String())
	}
	return v
}

// TestRoutesMatchOpenAPI is the spec §3 route check: a route in code but not in
// api/openapi.yaml, or the reverse, fails the build.
func TestRoutesMatchOpenAPI(t *testing.T) {
	raw, err := os.ReadFile("../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Paths map[string]map[string]any `yaml:"paths"`
	}
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	methods := []string{"get", "put", "post", "delete", "options", "head", "patch", "trace"}
	var inSpec []string
	for path, item := range doc.Paths {
		for key, op := range item {
			// Routes tagged internal are served by internal/internalapi, and
			// those tagged scim by internal/scim, whose tests compare them.
			fields, _ := op.(map[string]any)
			if tags, _ := fields["tags"].([]any); slices.Contains(tags, any("internal")) || slices.Contains(tags, any("scim")) {
				continue
			}
			if slices.Contains(methods, key) {
				inSpec = append(inSpec, strings.ToUpper(key)+" "+path)
			}
		}
	}
	inCode := slices.Clone(New(Config{}).routes)
	slices.Sort(inSpec)
	slices.Sort(inCode)

	if len(inSpec) == 0 {
		t.Fatal("no routes found in api/openapi.yaml; the check would pass on nothing")
	}
	if !slices.Equal(inSpec, inCode) {
		t.Errorf("routes differ\n in api/openapi.yaml: %q\n in code:             %q", inSpec, inCode)
	}
}

func TestHealthzReportsOK(t *testing.T) {
	rec := do(t, New(Config{}), http.MethodGet, "/healthz")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if got := decode[Health](t, rec); got.Status != HealthStatusOk {
		t.Errorf("status field = %q, want ok", got.Status)
	}
}

func TestHealthzIgnoresFailingDependencies(t *testing.T) {
	// Liveness is "the process is up" (spec §19.1); a broken database must not
	// make an orchestrator restart a healthy process.
	s := New(Config{Checks: map[string]Check{"database": func(context.Context) error { return errors.New("down") }}})
	if rec := do(t, s, http.MethodGet, "/healthz"); rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200", rec.Code)
	}
}

func TestReadyzPassesWhenEveryCheckPasses(t *testing.T) {
	ok := func(context.Context) error { return nil }
	rec := do(t, New(Config{Checks: map[string]Check{"database": ok, "migrations": ok}}), http.MethodGet, "/readyz")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	got := decode[Readiness](t, rec)
	if got.Status != ReadinessStatusOk {
		t.Errorf("status field = %q, want ok", got.Status)
	}
	if len(got.Checks) != 2 || got.Checks["database"] != ReadinessChecksOk || got.Checks["migrations"] != ReadinessChecksOk {
		t.Errorf("checks = %v", got.Checks)
	}
}

func TestReadyzNamesTheFailingCheckWithoutItsCause(t *testing.T) {
	s := New(Config{Checks: map[string]Check{
		"database":   func(context.Context) error { return errors.New("dial tcp 10.0.0.5:5432: refused") },
		"migrations": func(context.Context) error { return nil },
	}})
	rec := do(t, s, http.MethodGet, "/readyz")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", rec.Code)
	}
	got := decode[Readiness](t, rec)
	if got.Status != ReadinessStatusFailing {
		t.Errorf("status field = %q, want failing", got.Status)
	}
	if got.Checks["database"] != ReadinessChecksFailing || got.Checks["migrations"] != ReadinessChecksOk {
		t.Errorf("checks = %v", got.Checks)
	}
	// /readyz is unauthenticated, so internal addresses must not leak through it.
	if strings.Contains(rec.Body.String(), "10.0.0.5") {
		t.Errorf("body leaks the failure cause: %s", rec.Body.String())
	}
}

// Spec §15.3: a load balancer must not take every server out because
// something they share, such as Proxmox, is down.
func TestReadyzRunsTheOneCheckALoadBalancerNeeds(t *testing.T) {
	s := New(Config{Checks: map[string]Check{
		"database": func(context.Context) error { return nil },
		"proxmox":  func(context.Context) error { return errors.New("down") },
	}})
	for path, want := range map[string]int{"/readyz": 503, "/readyz?check=database": 200, "/readyz?check=proxmox": 503, "/readyz?check=databse": 503} {
		if rec := do(t, s, http.MethodGet, path); rec.Code != want {
			t.Errorf("%s = %d, want %d", path, rec.Code, want)
		}
	}
	if got := decode[Readiness](t, do(t, s, http.MethodGet, "/readyz?check=database")); len(got.Checks) != 1 || got.DatabaseRole == nil {
		t.Errorf("one check = %+v", got)
	}
}

func TestReadyzSendsTheLoadBalancerAwayFromAServerThatLeaves(t *testing.T) {
	leaving := false
	s := New(Config{Checks: map[string]Check{"database": func(context.Context) error { return nil }}, Leaving: func() bool { return leaving }})
	for _, want := range []int{200, 503} {
		if rec := do(t, s, http.MethodGet, "/readyz?check=database"); rec.Code != want {
			t.Errorf("leaving %v: %d, want %d", leaving, rec.Code, want)
		}
		leaving = true
	}
}

func TestReadyzTreatsAPanickingCheckAsFailing(t *testing.T) {
	s := New(Config{Checks: map[string]Check{"database": func(context.Context) error { panic("boom") }}})
	rec := do(t, s, http.MethodGet, "/readyz")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", rec.Code)
	}
}

func TestUnknownRouteReturnsTheErrorShape(t *testing.T) {
	rec := do(t, New(Config{}), http.MethodGet, "/api/no-such-thing")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
	got := decode[Error](t, rec)
	if got.Error != "not_found" || got.Message == "" {
		t.Errorf("error body = %+v", got)
	}
}

func TestWrongMethodReturns405WithAllow(t *testing.T) {
	rec := do(t, New(Config{}), http.MethodPost, "/healthz")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", rec.Code)
	}
	if allow := rec.Header().Get("Allow"); !strings.Contains(allow, http.MethodGet) {
		t.Errorf("Allow = %q, want it to list GET", allow)
	}
	if got := decode[Error](t, rec); got.Error != "method_not_allowed" {
		t.Errorf("error code = %q", got.Error)
	}
}

func TestWriteErrorProducesTheDocumentedShape(t *testing.T) {
	rec := httptest.NewRecorder()
	WriteError(rec, http.StatusUnprocessableEntity, "invalid_settings", "CPU is above your limit.", map[string]any{"field": "cpu"})

	if rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("status = %d", rec.Code)
	}
	var raw map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"error":   "invalid_settings",
		"message": "CPU is above your limit.",
		"details": map[string]any{"field": "cpu"},
	}
	if got, _ := json.Marshal(raw); string(got) != mustJSON(t, want) {
		t.Errorf("body = %s, want %s", got, mustJSON(t, want))
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Error("error responses must set X-Content-Type-Options: nosniff")
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestACheckOutlivesTheRequestThatAskedForIt(t *testing.T) {
	gone, cancel := context.WithCancel(context.Background())
	cancel()
	if err := runCheck(gone, func(ctx context.Context) error { return ctx.Err() }); err != nil {
		t.Fatalf("err = %v", err)
	}
}
