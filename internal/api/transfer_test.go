package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/source"
)

// giveIgloo is Alice's igloo alpha of copyIgloo, with a repository, where
// every person's policy puts transferring at level.
func giveIgloo(t *testing.T, s *Server, pool *pgxpool.Pool, level string) (id string) {
	t.Helper()
	id = copyIgloo(t, s, pool, "off")
	s.igloos.Notices = s.notify
	if _, err := pool.Exec(t.Context(), `UPDATE policies SET fields = fields || jsonb_build_object('features.transfer', $1::text) WHERE name = 'All'`, level); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `UPDATE igloos SET repo_refs_json = '[{"provider":"github","repo":"firm/iglu-demo"},{"provider":"github","repo":"firm-ds/notebooks"}]' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	return id
}

// connected lets only these people reach GitHub.
func connected(s *Server, people ...string) {
	tokens := func(_ context.Context, person, _ string) (string, error) {
		if !slices.Contains(people, person) {
			return "", errors.New("not connected")
		}
		return "tok", nil
	}
	s.source = source.New(map[string]source.Provider{source.GitHub: source.MockProvider{Name: source.GitHub, Prefix: "tok"}}, tokens, sourceEnts{})
}

func offersOf(t *testing.T, s *Server, who *http.Cookie) []TransferOffer {
	t.Helper()
	rec := call(s, http.MethodGet, "/api/transfers", who)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET transfers = %d %s", rec.Code, rec.Body)
	}
	return decode[ListTransfers200JSONResponse](t, rec).Offers
}

func TestAnOwnerGivesAnIglooToSomeoneWhoAccepts(t *testing.T) {
	s, pool := authServer(t)
	alice, dave, erin := signIn(t, s, "microsoft", "alice"), signIn(t, s, "microsoft", "dave"), signIn(t, s, "microsoft", "erin")
	id := giveIgloo(t, s, pool, "approval")
	aliceID, daveID := userID(t, pool, "Alice Adams"), userID(t, pool, "Dave Diaz")
	connected(s, daveID)
	if _, err := pool.Exec(t.Context(), `UPDATE users SET manager_user_id = NULL`); err != nil {
		t.Fatal(err)
	}
	at := "/api/igloos/" + id + "/transfer"

	if c := decode[TransferChoices](t, call(s, http.MethodGet, at, alice)); !c.May || c.AsAdmin || c.Level != "approval" || c.Check != nil || c.Offer != nil {
		t.Errorf("Alice's choices: %+v", c)
	}
	if rec := call(s, http.MethodGet, at, dave); rec.Code != http.StatusNotFound {
		t.Errorf("Dave's choices = %d", rec.Code)
	}
	if rec := call(s, http.MethodGet, at+"/people?q=da", dave); rec.Code != http.StatusNotFound {
		t.Errorf("Dave looking for people = %d", rec.Code)
	}
	if rec := call(s, http.MethodGet, at+"/people?q=d", alice); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("a search for one letter = %d", rec.Code)
	}
	people := decode[FindTransferPeople200JSONResponse](t, call(s, http.MethodGet, at+"/people?q=ad", alice)).People
	if slices.ContainsFunc(people, func(p NamedRef) bool { return p.Id.String() == aliceID }) {
		t.Errorf("Alice finds herself: %+v", people)
	}
	if people = decode[FindTransferPeople200JSONResponse](t, call(s, http.MethodGet, at+"/people?q=dave", alice)).People; len(people) != 1 || people[0].Id.String() != daveID {
		t.Errorf("Alice finds %+v", people)
	}

	c := decode[TransferChoices](t, call(s, http.MethodGet, at+"?to="+daveID, alice))
	if c.Check == nil || !c.Check.Ok || c.Check.Name != "alpha" || c.Check.ReposRequired {
		t.Fatalf("the check: %+v", c.Check)
	}
	if got := fmt.Sprint(c.Check.Repos); got != "[{yes github firm/iglu-demo} {no github firm-ds/notebooks}]" {
		t.Errorf("repositories: %s", got)
	}
	if len(c.Check.Settings) != 1 || c.Check.Settings[0].Key != "igloos.cores" || fmt.Sprint(c.Check.Settings[0].Before, c.Check.Settings[0].After) != "16 4" || c.Check.Settings[0].Label == "" {
		t.Errorf("settings: %+v", c.Check.Settings)
	}

	rec := send(s, http.MethodPost, at, `{"to":"`+daveID+`","message":" You know this one best. "}`, alice)
	o := decode[TransferOffer](t, rec)
	if rec.Code != http.StatusCreated || o.Status != "open" || o.From.Name != "Alice Adams" || o.To.Name != "Dave Diaz" || o.By.Id != o.From.Id || o.IglooName != "alpha" || o.Message != "You know this one best." || !o.MayWithdraw {
		t.Fatalf("offer = %d %s", rec.Code, rec.Body)
	}
	if d := auditDetails(t, pool, "igloo.transfer_offer"); d["to"] != daveID || d["message"] != "You know this one best." || !strings.Contains(fmt.Sprint(d["checks"]), "firm-ds/notebooks") {
		t.Errorf("igloo.transfer_offer: %v", d)
	}
	if rec := send(s, http.MethodPost, at, `{"to":"`+userID(t, pool, "Erin Evans")+`"}`, alice); rec.Code != http.StatusConflict || decode[Error](t, rec).Error != "offered" {
		t.Errorf("a second offer = %d %s", rec.Code, rec.Body)
	}
	if c := decode[TransferChoices](t, call(s, http.MethodGet, at, alice)); c.May || deref(c.Code) != "offered" || c.Offer == nil || c.Offer.Id != o.Id {
		t.Errorf("Alice's choices once offered: %+v", c)
	}

	one := "/api/transfers/" + o.Id.String()
	for who, cookie := range map[string]*http.Cookie{"Alice": alice, "Dave": dave} {
		if all := offersOf(t, s, cookie); len(all) != 1 || all[0].Id != o.Id || all[0].Check != nil || all[0].MayWithdraw != (who == "Alice") {
			t.Errorf("%s's offers: %+v", who, all)
		}
	}
	if all := offersOf(t, s, erin); len(all) != 0 {
		t.Errorf("Erin's offers: %+v", all)
	}
	todo := decode[ListApprovals200JSONResponse](t, call(s, http.MethodGet, "/api/approvals", dave)).Approvals
	if len(todo) != 1 || todo[0].Kind != ApprovalKindTransfer || todo[0].Subject != "alpha" || todo[0].Requester != "Alice Adams" || todo[0].Link != "/?transfer="+o.Id.String() {
		t.Errorf("Dave's approvals: %+v", todo)
	}
	if todo = decode[ListApprovals200JSONResponse](t, call(s, http.MethodGet, "/api/approvals", alice)).Approvals; len(todo) != 0 {
		t.Errorf("Alice's approvals: %+v", todo)
	}
	if got := decode[TransferOffer](t, call(s, http.MethodGet, one, dave)); got.Check == nil || !got.Check.Ok || len(got.Check.Repos) != 2 {
		t.Errorf("what Dave reads: %+v", got)
	}
	for _, path := range []string{"", "/accept", "/decline", "/withdraw"} {
		method := http.MethodPost
		if path == "" {
			method = http.MethodGet
		}
		if rec := send(s, method, one+path, "", erin); rec.Code != http.StatusNotFound {
			t.Errorf("Erin %s = %d", path, rec.Code)
		}
	}
	for _, path := range []string{"/accept", "/decline"} {
		if rec := send(s, http.MethodPost, one+path, "", alice); rec.Code != http.StatusForbidden {
			t.Errorf("Alice %s = %d %s", path, rec.Code, rec.Body)
		}
	}
	if rec := send(s, http.MethodPost, one+"/withdraw", "", dave); rec.Code != http.StatusForbidden {
		t.Errorf("Dave withdrawing = %d %s", rec.Code, rec.Body)
	}

	// Whoever offered it must still be allowed to when it is accepted.
	may := func(level string) {
		if _, err := pool.Exec(t.Context(), `UPDATE policies SET fields = fields || jsonb_build_object('features.transfer', $1::text) WHERE name = 'All'`, level); err != nil {
			t.Fatal(err)
		}
	}
	may("off")
	if rec := send(s, http.MethodPost, one+"/accept", "", dave); rec.Code != http.StatusConflict || decode[Error](t, rec).Error != "transfer_off" {
		t.Errorf("accepting what Alice may not give away any more = %d %s", rec.Code, rec.Body)
	}
	may("approval")

	rec = send(s, http.MethodPost, one+"/accept", "", dave)
	if got := decode[TransferOffer](t, rec); rec.Code != http.StatusAccepted || got.Status != "handing_over" && got.Status != "accepted" {
		t.Fatalf("accept = %d %s", rec.Code, rec.Body)
	}
	if status := settled(t, pool, id, "saving"); status != "saved" {
		t.Fatalf("the igloo is %s", status)
	}
	ig := decode[Igloo](t, call(s, http.MethodGet, "/api/igloos/"+id, dave))
	if ig.OwnerId.String() != daveID || fmt.Sprint(ig.Settings["igloos.cores"]) != "4" {
		t.Errorf("Dave's igloo: %+v", ig)
	}
	if rec := call(s, http.MethodGet, "/api/igloos/"+id, alice); rec.Code != http.StatusNotFound {
		t.Errorf("Alice still sees it: %d", rec.Code)
	}
	if got := decode[TransferOffer](t, call(s, http.MethodGet, one, alice)); got.Status != "accepted" || got.Check != nil || got.MayWithdraw {
		t.Errorf("the closed offer: %+v", got)
	}
	if d := auditDetails(t, pool, "igloo.transfer_in"); d["from"] != aliceID || !strings.Contains(fmt.Sprint(d["checks"]), "igloos.cores") {
		t.Errorf("igloo.transfer_in: %v", d)
	}
	for _, path := range []string{"/accept", "/decline"} {
		if rec := send(s, http.MethodPost, one+path, "", dave); rec.Code != http.StatusConflict || decode[Error](t, rec).Error != "closed" {
			t.Errorf("Dave %s again = %d %s", path, rec.Code, rec.Body)
		}
	}
}

func TestAnAdminTransfersAnIglooWithAReason(t *testing.T) {
	s, pool := authServer(t)
	alice, carol, dave := signIn(t, s, "microsoft", "alice"), signIn(t, s, "microsoft", "carol"), signIn(t, s, "microsoft", "dave")
	jane := signIn(t, s, "microsoft", "jane")
	id := giveIgloo(t, s, pool, "off")
	daveID := userID(t, pool, "Dave Diaz")
	at, admin := "/api/igloos/"+id+"/transfer", "/api/admin/igloos/"+id+"/transfer"
	if c := decode[TransferChoices](t, call(s, http.MethodGet, at, alice)); c.May || deref(c.Code) != "transfer_off" {
		t.Errorf("Alice: %+v", c)
	}
	if rec := send(s, http.MethodPost, at, `{"to":"`+daveID+`"}`, alice); rec.Code != http.StatusForbidden || decode[Error](t, rec).Error != "transfer_off" {
		t.Errorf("Alice offering = %d %s", rec.Code, rec.Body)
	}
	if c := decode[TransferChoices](t, call(s, http.MethodGet, at, carol)); !c.May || !c.AsAdmin {
		t.Errorf("Carol: %+v", c)
	}
	// Helpdesk may see the igloo, but not give it away.
	if c := decode[TransferChoices](t, call(s, http.MethodGet, at, jane)); c.May || deref(c.Code) != "transfer_admin_only" {
		t.Errorf("Jane: %+v", c)
	}
	body := `{"to":"` + daveID + `","reason":"Alice changes team"}`
	if rec := send(s, http.MethodPost, admin, body, jane); rec.Code != http.StatusForbidden {
		t.Errorf("Jane offering = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, at, body, carol); rec.Code != http.StatusBadRequest && rec.Code != http.StatusForbidden {
		t.Errorf("Carol on the owner's route = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, admin, `{"to":"`+daveID+`","reason":"  "}`, carol); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("no reason = %d %s", rec.Code, rec.Body)
	}
	if _, err := pool.Exec(t.Context(), `UPDATE sessions SET authenticated_at = now() - interval '11 minutes'`); err != nil {
		t.Fatal(err)
	}
	if rec := send(s, http.MethodPost, admin, body, carol); rec.Code != http.StatusForbidden || decode[Error](t, rec).Error != "step_up_required" {
		t.Errorf("an old sign-in = %d %s", rec.Code, rec.Body)
	}
	if _, err := pool.Exec(t.Context(), `UPDATE sessions SET authenticated_at = now()`); err != nil {
		t.Fatal(err)
	}
	rec := send(s, http.MethodPost, admin, body, carol)
	o := decode[TransferOffer](t, rec)
	if rec.Code != http.StatusCreated || o.By.Name != "Carol Clark" || o.From.Name != "Alice Adams" || o.Message != "Alice changes team" || !o.MayWithdraw {
		t.Fatalf("Carol offering = %d %s", rec.Code, rec.Body)
	}
	if n := notices(t, s, alice, "").Notifications; len(n) != 1 || n[0].Kind != notify.IglooTransfer || !strings.Contains(n[0].Body, "Alice changes team") {
		t.Errorf("Alice was told %+v", n)
	}
	one := "/api/transfers/" + o.Id.String()
	if got := offersOf(t, s, alice); len(got) != 1 || got[0].MayWithdraw {
		t.Errorf("Alice's offers: %+v", got)
	}
	if rec := send(s, http.MethodPost, one+"/withdraw", "", alice); rec.Code != http.StatusForbidden {
		t.Errorf("Alice withdrawing an admin's offer = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, one+"/decline", "", dave); rec.Code != http.StatusNoContent {
		t.Errorf("Dave declining = %d %s", rec.Code, rec.Body)
	}
	o = decode[TransferOffer](t, send(s, http.MethodPost, admin, body, carol))
	if rec := send(s, http.MethodPost, "/api/transfers/"+o.Id.String()+"/withdraw", "", carol); rec.Code != http.StatusNoContent {
		t.Errorf("Carol withdrawing = %d %s", rec.Code, rec.Body)
	}
	if got := offersOf(t, s, dave); len(got) != 0 {
		t.Errorf("Dave's offers: %+v", got)
	}
}

func TestATransferIsCheckedForWhoGetsIt(t *testing.T) {
	s, pool := authServer(t)
	alice := signIn(t, s, "microsoft", "alice")
	dave := signIn(t, s, "microsoft", "dave")
	id := giveIgloo(t, s, pool, "approval")
	aliceID, daveID := userID(t, pool, "Alice Adams"), userID(t, pool, "Dave Diaz")
	at := "/api/igloos/" + id + "/transfer"
	check := func(what, to, code string) TransferCheck {
		t.Helper()
		c := decode[TransferChoices](t, call(s, http.MethodGet, at+"?to="+to, alice)).Check
		if c == nil || c.Ok != (code == "") || string(deref(c.Code)) != code || c.Ok != (c.Why == nil) {
			t.Fatalf("%s: %+v", what, c)
		}
		if code == "" {
			return *c
		}
		if rec := send(s, http.MethodPost, at, `{"to":"`+to+`"}`, alice); rec.Code != http.StatusConflict || decode[Error](t, rec).Error != code {
			t.Errorf("%s: the offer = %d %s", what, rec.Code, rec.Body)
		}
		return *c
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(t.Context(), sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	check("to its owner", aliceID, "own")
	check("to nobody", "00000000-0000-4000-8000-000000000000", "not_active")

	// Which data and secrets the owner may have is theirs to know.
	exec(`UPDATE igloos SET settings_json = settings_json || '{"features.docker": true, "secrets.secret_names": ["merger-key"],
		"data.data_access": [{"source": "slug:merger-plans", "mode": "read", "auth_mode": "service"}]}' WHERE id = $1`, id)
	keys := []string{}
	for _, c := range check("what changes", daveID, "").Settings {
		keys = append(keys, c.Key)
	}
	if !slices.Contains(keys, "features.docker") || slices.Contains(keys, "secrets.secret_names") || slices.Contains(keys, "data.data_access") {
		t.Errorf("settings that change: %v", keys)
	}

	// Nobody can say what Dave reaches while he has not connected GitHub.
	connected(s)
	if c := check("not connected", daveID, ""); len(c.Repos) != 2 || c.Repos[0].Access != "unknown" {
		t.Errorf("repositories: %+v", c.Repos)
	}
	if err := s.settings.Set(t.Context(), "igloos.transfer_requires_repo_access", json.RawMessage("true")); err != nil {
		t.Fatal(err)
	}
	if c := check("not connected, but needed", daveID, "repo_access"); !c.ReposRequired {
		t.Errorf("%+v", c)
	}
	connected(s, daveID)
	check("no access to one", daveID, "repo_access")
	exec(`UPDATE igloos SET repo_refs_json = '[{"provider":"github","repo":"Firm/Iglu-Demo"}]' WHERE id = $1`, id)
	check("access to all", daveID, "")

	exec(`UPDATE igloos SET settings_json = settings_json || '{"igloos.disk_gb": 50}' WHERE id = $1`, id)
	check("a disk they may not have", daveID, "disk_too_large")
	exec(`UPDATE igloos SET settings_json = settings_json || '{"igloos.disk_gb": 10}' WHERE id = $1`, id)

	exec(`INSERT INTO igloos (owner_id, name, status, template_id, template_version, settings_json)
		SELECT $1, n, 'saved', 'base', '1', '{}' FROM unnest(ARRAY['alpha', 'beta', 'gamma', 'delta']) n`, daveID)
	if c := check("a name they have", daveID, ""); c.Name != "alpha-2" {
		t.Errorf("it would be %s", c.Name)
	}
	exec(`INSERT INTO igloos (owner_id, name, status, template_id, template_version, settings_json) VALUES ($1, 'epsilon', 'saved', 'base', '1', '{}')`, daveID)
	check("no room", daveID, "igloo_limit")
	exec(`DELETE FROM igloos WHERE owner_id = $1 AND name <> 'alpha'`, daveID)

	exec(`UPDATE policies SET fields = fields || '{"igloos.allowed_templates": []}' WHERE name = 'All'`)
	check("a template they may not use", daveID, "template_not_allowed")
	exec(`UPDATE policies SET fields = fields || '{"igloos.allowed_templates": ["base"]}' WHERE name = 'All'`)

	// What changed since the offer stops the hand-over too.
	o := decode[TransferOffer](t, send(s, http.MethodPost, at, `{"to":"`+daveID+`"}`, alice))
	exec(`UPDATE igloos SET repo_refs_json = '[{"provider":"github","repo":"firm-ds/notebooks"}]' WHERE id = $1`, id)
	if rec := send(s, http.MethodPost, "/api/transfers/"+o.Id.String()+"/accept", "", dave); rec.Code != http.StatusConflict || decode[Error](t, rec).Error != "repo_access" {
		t.Errorf("accepting without access = %d %s", rec.Code, rec.Body)
	}
}

func TestNoIglooCrossesAnInformationBarrier(t *testing.T) {
	s, pool := authServer(t)
	ctx := t.Context()
	alice, dave, carol := signIn(t, s, "microsoft", "alice"), signIn(t, s, "microsoft", "dave"), signIn(t, s, "microsoft", "carol")
	id := giveIgloo(t, s, pool, "approval")
	aliceID, daveID := userID(t, pool, "Alice Adams"), userID(t, pool, "Dave Diaz")
	at := "/api/igloos/" + id + "/transfer"
	o := decode[TransferOffer](t, send(s, http.MethodPost, at, `{"to":"`+daveID+`"}`, alice))
	research, trading := twoGroups(t, pool)
	if _, err := pool.Exec(ctx, `INSERT INTO group_members (group_id, user_id) VALUES ($1, $2), ($3, $4)`, research, aliceID, trading, daveID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `WITH b AS (INSERT INTO barriers (name, mode, enabled) VALUES ('Wall', 'block', true) RETURNING id)
		INSERT INTO barrier_sides (barrier_id, group_id, side) SELECT id, $1::uuid, 'a' FROM b UNION ALL SELECT id, $2::uuid, 'b' FROM b`, research, trading); err != nil {
		t.Fatal(err)
	}
	if rec := send(s, http.MethodPost, "/api/transfers/"+o.Id.String()+"/accept", "", dave); rec.Code != http.StatusConflict || decode[Error](t, rec).Error != "barrier" {
		t.Errorf("accepting across a barrier = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, "/api/transfers/"+o.Id.String()+"/withdraw", "", alice); rec.Code != http.StatusNoContent {
		t.Errorf("withdrawing = %d %s", rec.Code, rec.Body)
	}
	for who, cookie := range map[string]*http.Cookie{"Alice": alice, "Carol, who is on neither side": carol} {
		if people := decode[FindTransferPeople200JSONResponse](t, call(s, http.MethodGet, at+"/people?q=dave", cookie)).People; len(people) != 0 {
			t.Errorf("%s finds %+v", who, people)
		}
		if c := decode[TransferChoices](t, call(s, http.MethodGet, at+"?to="+daveID, cookie)).Check; c == nil || c.Ok || deref(c.Code) != "barrier" || len(c.Repos) != 0 || c.Name != "" {
			t.Errorf("%s's check: %+v", who, c)
		}
	}
	if rec := send(s, http.MethodPost, "/api/admin"+strings.TrimPrefix(at, "/api"), `{"to":"`+daveID+`","reason":"New team"}`, carol); rec.Code != http.StatusConflict || decode[Error](t, rec).Error != "barrier" {
		t.Errorf("Carol offering across a barrier = %d %s", rec.Code, rec.Body)
	}
	var stops int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM barrier_events WHERE purpose = 'transfer'`).Scan(&stops); err != nil || stops < 3 {
		t.Errorf("stopped attempts = %d, %v", stops, err)
	}
}

func TestWhatStaysBehindIsNamedOnlyToWhoMayKnow(t *testing.T) {
	s, pool := authServer(t)
	alice, dave := signIn(t, s, "microsoft", "alice"), signIn(t, s, "microsoft", "dave")
	id := giveIgloo(t, s, pool, "approval")
	daveID := userID(t, pool, "Dave Diaz")
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO data_sources (slug, name, type, environment, classification, auth_modes_allowed, discoverable) VALUES
			('trades', 'Trades', 'postgres', 'prod', 'internal', '{service}', true),
			('merger-plans', 'Merger plans', 'postgres', 'prod', 'restricted', '{service}', false);
		INSERT INTO data_attachments (igloo_id, source_id, mode, auth_mode) SELECT i.id, d.id, 'read', 'service' FROM igloos i, data_sources d;
		INSERT INTO ai_providers (id, name, egress_domains, via_gateway, enabled) VALUES ('copilot', 'Copilot', '{*.githubcopilot.com}', false, true);
		UPDATE policies SET fields = fields || '{"ai.ai_providers": ["copilot"]}' WHERE name = 'All';
		UPDATE igloos SET settings_json = settings_json || '{"ai.ai_providers": ["copilot"]}'`); err != nil {
		t.Fatal(err)
	}
	o := decode[TransferOffer](t, send(s, http.MethodPost, "/api/igloos/"+id+"/transfer", `{"to":"`+daveID+`"}`, alice))
	one := "/api/transfers/" + o.Id.String()
	read := func(who *http.Cookie) TransferCheck {
		t.Helper()
		got := decode[TransferOffer](t, call(s, http.MethodGet, one, who))
		if got.Check == nil {
			t.Fatalf("no check: %+v", got)
		}
		return *got.Check
	}
	if c := read(alice); fmt.Sprint(c.Data) != "[trades merger-plans]" || c.DataHidden != 0 {
		t.Errorf("Alice reads %v and %d more", c.Data, c.DataHidden)
	}
	c := read(dave)
	if fmt.Sprint(c.Data) != "[trades]" || c.DataHidden != 1 {
		t.Errorf("Dave reads %v and %d more", c.Data, c.DataHidden)
	}
	if d := fmt.Sprint(auditDetails(t, pool, "igloo.transfer_offer")["checks"]); !strings.Contains(d, "merger-plans") {
		t.Errorf("the audit log lacks a data source: %s", d)
	}
	// Dave has not accepted the usage policy of Copilot.
	ai := func(c TransferCheck) string {
		for _, set := range c.Settings {
			if set.Key == "ai.ai_providers" {
				return fmt.Sprint(set.Before, set.After)
			}
		}
		return "kept"
	}
	if got := ai(c); got != "[copilot] []" {
		t.Errorf("AI providers: %s", got)
	}
	if rec := send(s, http.MethodPost, "/api/me/ai-acknowledgements", `{"provider":"copilot"}`, dave); rec.Code/100 != 2 {
		t.Fatalf("tick = %d %s", rec.Code, rec.Body)
	}
	if got := ai(read(dave)); got != "kept" {
		t.Errorf("AI providers once accepted: %s", got)
	}
}
