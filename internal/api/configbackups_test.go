package api

import (
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestAnAuditorSeesTheNightlyBackups(t *testing.T) {
	s, pool := authServer(t)
	erin := signIn(t, s, "microsoft", "erin") // auditor: config.export
	dave := signIn(t, s, "microsoft", "dave")
	const path = "/api/admin/config-backups"

	if rec := call(s, http.MethodGet, path, dave); rec.Code != http.StatusForbidden {
		t.Fatalf("someone without config.export = %d", rec.Code)
	}
	got := decode[GetConfigBackups200JSONResponse](t, call(s, http.MethodGet, path, erin))
	if got.Path != "" || got.RetentionDays != 90 || len(got.Backups) != 0 {
		t.Fatalf("defaults = %+v", got)
	}
	dir := filepath.Join(t.TempDir(), "backups")
	if _, err := s.export.BackUp(t.Context(), dir, 30); err != nil {
		t.Fatal(err)
	}
	got = decode[GetConfigBackups200JSONResponse](t, call(s, http.MethodGet, path, erin))
	if len(got.Backups) != 1 || !got.Backups[0].Present || got.Backups[0].Sha256 == "" {
		t.Fatalf("backups = %+v", got.Backups)
	}
	if !slices.ContainsFunc(events(t, pool), func(e string) bool {
		return strings.HasPrefix(e, "config.backup success") && strings.Contains(e, got.Backups[0].Sha256)
	}) {
		t.Errorf("the backup is not audited with its hash: %v", events(t, pool))
	}
}
