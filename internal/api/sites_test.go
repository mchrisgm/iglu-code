package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/entitlements"
	"github.com/mchrisgm/iglu-code/internal/hosting"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/settings"
)

// hosting allows hosting to everyone through the policy fields' global
// values, and gives Alice (signed in already) an igloo whose sites may be
// shown to Iglu users.
func hostingIgloo(t *testing.T, s *Server, pool *pgxpool.Pool) string {
	t.Helper()
	if _, err := pool.Exec(t.Context(), `INSERT INTO settings (key, value_json) VALUES
		('hosting.web_zone', '"apps.firm.internal"'), ('hosting.enabled', 'true'), ('hosting.site_types', '["live_port","static_live"]'),
		('hosting.max_exposure', '"iglu_users"'), ('hosting.audience', '"any_user"'), ('hosting.ports', '["1024-65535"]'), ('hosting.max_sites', '5')`); err != nil {
		t.Fatal(err)
	}
	config := settings.New(pool)
	if err := config.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	s.settings, s.entitlements = config, entitlements.NewService(pool, config)
	s.igloos = igloos.New(pool, proxmox.NewFake(9000), s.audit, nil, 20000, 29999)
	s.hosting = hosting.New(pool, config)
	s.hosting.Audit = s.audit
	s.hosting.Entitlements = func(ctx context.Context, user string) (map[string]json.RawMessage, error) {
		held, err := s.entitlements.For(ctx, user)
		out := map[string]json.RawMessage{}
		for k, f := range held {
			out[k] = f.Value
		}
		return out, err
	}
	s.hosting.Groups = func(context.Context, string) ([]hosting.GroupRef, error) { return nil, nil }
	var id string
	if err := pool.QueryRow(t.Context(), `INSERT INTO igloos (owner_id, name, status, settings_json)
		SELECT id, 'risk', 'running', '{"hosting.max_exposure": "iglu_users", "hosting.audience": "any_user"}' FROM users WHERE display_name = 'Alice Adams'
		RETURNING id::text`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestHostingASiteThroughTheAPI(t *testing.T) {
	s, pool := authServer(t)
	alice := signIn(t, s, "microsoft", "alice")
	igloo := hostingIgloo(t, s, pool)
	dave := signIn(t, s, "microsoft", "dave")
	harry := signIn(t, s, "microsoft", "harry")
	base := "/api/igloos/" + igloo + "/sites"

	if rec := send(s, http.MethodPost, base, `{"name":"myriskapp","type":"live_port","port":8081}`, alice); rec.Code != http.StatusConflict || decode[Error](t, rec).Error != "port" {
		t.Errorf("an agent port = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, base, `{"name":"myriskapp","type":"live_port","port":8501}`, dave); rec.Code != http.StatusNotFound {
		t.Errorf("someone else's igloo = %d", rec.Code)
	}
	rec := send(s, http.MethodPost, base, `{"name":"myriskapp","type":"live_port","port":8501,"exposure":"iglu_users"}`, alice)
	site := decode[Site](t, rec)
	if rec.Code != http.StatusCreated || site.Address != "https://myriskapp.apps.firm.internal/" || site.State != "starting" || site.EffectiveExposure != "iglu_users" {
		t.Fatalf("create = %d %s", rec.Code, rec.Body)
	}
	// Any Iglu user may be picked here; Dave cannot list Alice's candidates.
	rec = call(s, http.MethodGet, base+"/audience?q=dav", alice)
	if got := decode[struct{ Candidates []AudienceCandidate }](t, rec).Candidates; rec.Code != http.StatusOK || len(got) != 1 || got[0].Kind != "person" {
		t.Errorf("candidates = %d %s", rec.Code, rec.Body)
	}
	if rec := call(s, http.MethodGet, base+"/audience", dave); rec.Code != http.StatusNotFound {
		t.Errorf("someone else's candidates = %d", rec.Code)
	}
	// Only a site with a managed process has its process's logs to read.
	if rec := call(s, http.MethodGet, "/api/sites/"+site.Id.String()+"/logs", alice); rec.Code != http.StatusConflict || decode[Error](t, rec).Error != "no_process" {
		t.Errorf("logs without a process = %d %s", rec.Code, rec.Body)
	}
	if rec := call(s, http.MethodGet, "/api/sites/"+site.Id.String()+"/logs", dave); rec.Code != http.StatusNotFound {
		t.Errorf("someone else's site's logs = %d", rec.Code)
	}
	// Opening a site: a ticket for its owner, the same 404 page for Dave, and
	// a sign-in that comes back here for someone signed out (spec §24.6).
	if rec := call(s, http.MethodGet, "/sites/open?name=myriskapp&next=/x", alice); rec.Code != http.StatusSeeOther ||
		!strings.HasPrefix(rec.Header().Get("Location"), "https://myriskapp.apps.firm.internal/__iglu/auth?ticket=") {
		t.Errorf("open as the owner = %d %s", rec.Code, rec.Header().Get("Location"))
	}
	if rec := call(s, http.MethodGet, "/sites/open?name=myriskapp", dave); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/sites/not-found" {
		t.Errorf("open outside the audience = %d %s", rec.Code, rec.Header().Get("Location"))
	}
	rec = call(s, http.MethodGet, "/sites/open?name=myriskapp&next=/x")
	if back := cookie(rec, returnCookie); rec.Header().Get("Location") != "/sign-in" || back == nil || back.Value != "/sites/open?name=myriskapp&next=%2Fx" {
		t.Errorf("open signed out = %d %s %v", rec.Code, rec.Header().Get("Location"), back)
	}
	if rec := send(s, http.MethodPost, "/api/admin/sites/"+site.Id.String()+"/inspect", `{"reason":"checking a report"}`, dave); rec.Code != http.StatusForbidden {
		t.Errorf("Dave inspecting = %d", rec.Code)
	}
	carol := signIn(t, s, "microsoft", "carol")
	if got := decode[struct{ Url string }](t, send(s, http.MethodPost, "/api/admin/sites/"+site.Id.String()+"/inspect", `{"reason":"checking a report"}`, carol)); !strings.Contains(got.Url, "/__iglu/auth?ticket=") {
		t.Errorf("an admin inspecting = %q", got.Url)
	}
	if got := decode[SiteNameCheck](t, call(s, http.MethodGet, "/api/site-names/myriskapp", dave)); got.Available || got.Problem == nil {
		t.Errorf("a taken name = %+v", got)
	}
	// The igloo has no container in this test, so its agent cannot be asked.
	if rec := call(s, http.MethodGet, "/api/igloos/"+igloo+"/ports", alice); rec.Code != http.StatusBadGateway && rec.Code != http.StatusConflict {
		t.Errorf("ports = %d %s", rec.Code, rec.Body)
	}
	if rec := call(s, http.MethodGet, "/api/igloos/"+igloo+"/ports", dave); rec.Code != http.StatusNotFound {
		t.Errorf("Dave's view of Alice's ports = %d", rec.Code)
	}
	if got := decode[SiteNameCheck](t, call(s, http.MethodGet, "/api/site-names/riskboard", dave)); !got.Available || got.Address != "https://riskboard.apps.firm.internal/" {
		t.Errorf("a free name = %+v", got)
	}
	list := decode[struct {
		Sites  []Site
		Limits HostingLimits
	}](t, call(s, http.MethodGet, base, alice))
	if len(list.Sites) != 1 || list.Limits.MaxExposure != "iglu_users" || list.Limits.Zone != "apps.firm.internal" {
		t.Errorf("list = %+v", list)
	}
	one := "/api/sites/" + site.Id.String()
	if rec := call(s, http.MethodGet, one, dave); rec.Code != http.StatusNotFound {
		t.Errorf("Dave reading Alice's site = %d", rec.Code)
	}
	detail := decode[SiteDetail](t, call(s, http.MethodGet, one, alice))
	if len(detail.Hours) != 24 || detail.Site.Name != "myriskapp" {
		t.Errorf("detail = %+v", detail)
	}
	rec = send(s, http.MethodPatch, one, `{"name":"riskboard","type":"live_port","port":8502,"exposure":"iglu_users"}`, alice)
	if got := decode[Site](t, rec); rec.Code != http.StatusOK || got.Name != "riskboard" || *got.Port != 8502 {
		t.Errorf("rename = %d %s", rec.Code, rec.Body)
	}
	if got := decode[Site](t, send(s, http.MethodPost, one+"/pause", ``, alice)); got.State != "paused" {
		t.Errorf("pause = %+v", got)
	}

	// Security narrows, suspends and revokes.
	admin := "/api/admin/sites/" + site.Id.String()
	all := decode[struct{ Sites []AdminSite }](t, call(s, http.MethodGet, "/api/admin/sites", harry))
	if rec := call(s, http.MethodGet, "/api/admin/sites", harry); rec.Code != http.StatusForbidden && len(all.Sites) != 1 {
		t.Errorf("security listing = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPatch, admin, `{"exposure":"firm","reason":"x"}`, harry); rec.Code != http.StatusConflict {
		t.Errorf("widening = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPatch, admin, `{"exposure":"private","reason":"too wide"}`, harry); rec.Code != http.StatusOK || decode[AdminSite](t, rec).Exposure != "private" {
		t.Errorf("narrowing = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, admin+"/suspend", `{"reason":"investigating"}`, harry); rec.Code != http.StatusOK || decode[AdminSite](t, rec).State != "suspended" {
		t.Errorf("suspend = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, one+"/resume", ``, alice); rec.Code != http.StatusConflict {
		t.Errorf("the owner resuming a suspended site = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, admin+"/revoke", `{"reason":""}`, harry); rec.Code != http.StatusBadRequest {
		t.Errorf("revoke without a reason = %d", rec.Code)
	}
	if rec := send(s, http.MethodPost, admin+"/revoke", `{"reason":"done"}`, harry); rec.Code != http.StatusNoContent {
		t.Errorf("revoke = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, "/api/admin/sites/"+site.Id.String()+"/revoke", `{"reason":"x"}`, dave); rec.Code != http.StatusForbidden {
		t.Errorf("Dave revoking = %d", rec.Code)
	}
	names := decode[struct {
		Names   []HeldSiteName
		Builtin []string
	}](t, call(s, http.MethodGet, "/api/admin/site-names", harry))
	if len(names.Names) != 2 || len(names.Builtin) != 11 {
		t.Errorf("names = %+v (the old name's redirect and the cooldown)", names)
	}
	if rec := send(s, http.MethodPost, "/api/admin/site-names", `{"name":"quant","reason":"for the quants"}`, harry); rec.Code != http.StatusCreated {
		t.Errorf("reserve = %d %s", rec.Code, rec.Body)
	}
	if got := decode[SiteNameCheck](t, call(s, http.MethodGet, "/api/site-names/quant", alice)); got.Available {
		t.Error("a reserved name is free")
	}
	if rec := send(s, http.MethodDelete, "/api/admin/site-names/quant", ``, harry); rec.Code != http.StatusNoContent {
		t.Errorf("release = %d %s", rec.Code, rec.Body)
	}
}

// An igloo can be deleted while its owner's list is being put together, as
// when the dashboard asks again during a delete. It then has no sites; the
// list must not fail.
func TestTheListSurvivesAnIglooDeletedMeanwhile(t *testing.T) {
	s, pool := authServer(t)
	signIn(t, s, "microsoft", "alice")
	id := hostingIgloo(t, s, pool)
	ig, err := s.igloos.Get(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), "DELETE FROM igloos WHERE id = $1", ig.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.onCard(t.Context(), ig, igloos.TemplateNote{}, &Igloo{}); err != nil {
		t.Fatalf("a deleted igloo's card: %v", err)
	}
}
