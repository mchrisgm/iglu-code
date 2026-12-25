package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mchrisgm/iglu-code/internal/changes"
	"github.com/mchrisgm/iglu-code/internal/entitlements"
	"go.yaml.in/yaml/v3"
)

// changeServer is authServer with change approval on. Carol and Lucy (admins)
// and Fiona (approver) can approve once they have signed in: until two of
// them have, Iglu is in bootstrap mode.
func changeServer(t *testing.T) (*Server, *pgxpool.Pool) {
	t.Helper()
	s, pool := authServer(t)
	s.changes = changes.New(pool)
	s.changes.RequireFourEyes = func() bool {
		on := true
		_ = s.settings.Decode("admins.require_four_eyes", &on)
		return on
	}
	s.changes.Approvers = func(ctx context.Context) (int, error) {
		holders, err := s.roles.Holders(ctx, "changes.approve")
		return len(holders), err
	}
	s.changes.Sources = changes.Sources{Entitlements: s.entitlements.For, Group: s.entitlements.ForGroup,
		Permissions: func(ctx context.Context, user string) ([]string, error) {
			held, err := s.roles.Effective(ctx, user, true)
			return held.Names(), err
		}}
	return s, pool
}

// propose sends a change with a reason, as the dashboard does.
func propose(s *Server, method, target, body, reason string, who *http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.Host = "iglu.firm.example"
	req.Header.Set("Origin", origin)
	req.Header.Set("Content-Type", "application/json")
	if reason != "" {
		req.Header.Set("Iglu-Change-Reason", url.PathEscape(reason))
	}
	req.AddCookie(who)
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	return rec
}

type proposed struct {
	ChangeRequest ChangeRequest `json:"change_request"`
}

func policyNames(t *testing.T, s *Server, who *http.Cookie) []string {
	t.Helper()
	var names []string
	for _, p := range decode[ListPolicies200JSONResponse](t, call(s, http.MethodGet, "/api/admin/policies", who)).Policies {
		names = append(names, p.Name)
	}
	return names
}

func TestAPolicyChangeWaitsForASecondPerson(t *testing.T) {
	s, pool := changeServer(t)
	frank := signIn(t, s, "microsoft", "frank") // policy admin
	carol := signIn(t, s, "microsoft", "carol") // admin, approves
	fiona := signIn(t, s, "microsoft", "fiona") // approver
	draft := `{"name":"Developers","kind":"grant","fields":{"igloos.cores":8}}`

	// No reason, nothing stored; a change Iglu refuses is refused at once.
	if rec := propose(s, http.MethodPost, "/api/admin/policies", draft, "", frank); rec.Code != http.StatusUnprocessableEntity ||
		decode[Error](t, rec).Error != "reason_required" || !strings.Contains(rec.Body.String(), `"emergency":true`) {
		t.Fatalf("no reason = %d %s", rec.Code, rec.Body)
	}
	if rec := propose(s, http.MethodPost, "/api/admin/policies", `{"name":"","kind":"grant","fields":{}}`, "x", frank); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("an invalid policy = %d %s, want the operation's own 422", rec.Code, rec.Body)
	}

	rec := propose(s, http.MethodPost, "/api/admin/policies", draft, "Bigger igloos for the developers", frank)
	cr := decode[proposed](t, rec).ChangeRequest
	if rec.Code != http.StatusAccepted || cr.Status != "pending" || cr.Mode != "four_eyes" || cr.Kind != "policy" || cr.Operation != "createPolicy" ||
		cr.Reason != "Bigger igloos for the developers" || cr.Author == nil || cr.Author.Name != "Frank Foster" || cr.CanDecide || !cr.CanWithdraw {
		t.Fatalf("proposal = %d %s", rec.Code, rec.Body)
	}
	if names := policyNames(t, s, frank); len(names) != 1 {
		t.Fatalf("policies before approval: %q", names)
	}
	var stored int
	if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM change_requests").Scan(&stored); err != nil || stored != 1 {
		t.Fatalf("stored requests = %d (%v): refused proposals must store nothing", stored, err)
	}

	// The author and a policy admin cannot approve; the approver sees it waiting.
	path := "/api/admin/change-requests/" + cr.Id.String()
	if rec := send(s, http.MethodPost, path+"/approve", `{}`, frank); rec.Code != http.StatusForbidden {
		t.Errorf("author without changes.approve = %d", rec.Code)
	}
	queue := decode[ListChangeRequests200JSONResponse](t, call(s, http.MethodGet, "/api/admin/change-requests", fiona)).ChangeRequests
	if len(queue) != 1 || !queue[0].CanDecide {
		t.Fatalf("Fiona's queue = %+v", queue)
	}
	if mine := decode[ListChangeRequests200JSONResponse](t, call(s, http.MethodGet, "/api/admin/change-requests?queue=mine", frank)).ChangeRequests; len(mine) != 1 {
		t.Errorf("Frank's own = %+v", mine)
	}

	rec = send(s, http.MethodPost, path+"/approve", `{"comment":"Fine"}`, carol)
	done := decode[ChangeRequest](t, rec)
	if rec.Code != http.StatusOK || done.Status != "applied" || done.TargetId == "" || done.DecidedBy == nil || done.DecidedBy.Name != "Carol Clark" ||
		done.DecisionComment != "Fine" || done.AppliedAt == nil || done.After == nil {
		t.Fatalf("approve = %d %s", rec.Code, rec.Body)
	}
	if names := policyNames(t, s, frank); len(names) != 2 {
		t.Fatalf("policies after approval: %q", names)
	}
	if rec := send(s, http.MethodPost, path+"/approve", `{}`, fiona); rec.Code != http.StatusConflict || decode[Error](t, rec).Error != "decided" {
		t.Errorf("approving twice = %d %s", rec.Code, rec.Body)
	}
	var events int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM audit_events WHERE action IN ('change_request.propose','change_request.approve','policy.create')`).Scan(&events); err != nil || events != 3 {
		t.Errorf("audit events = %d (%v), want propose, create and approve", events, err)
	}
}

func TestNobodyApprovesTheirOwnChange(t *testing.T) {
	s, pool := changeServer(t)
	carol := signIn(t, s, "microsoft", "carol")
	lucy := signIn(t, s, "microsoft", "lucy")
	rec := propose(s, http.MethodPost, "/api/admin/policies", `{"name":"Analysts","kind":"grant","fields":{}}`, "For analysts", carol)
	cr := decode[proposed](t, rec).ChangeRequest
	path := "/api/admin/change-requests/" + cr.Id.String()
	if rec := send(s, http.MethodPost, path+"/approve", `{}`, carol); rec.Code != http.StatusForbidden || decode[Error](t, rec).Error != "own_change" {
		t.Errorf("own approval = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, path+"/reject", `{"comment":"no"}`, carol); rec.Code != http.StatusForbidden {
		t.Errorf("own rejection = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, path+"/withdraw", ``, lucy); rec.Code != http.StatusForbidden {
		t.Errorf("someone else withdrawing = %d %s", rec.Code, rec.Body)
	}

	// Nor a role for themselves, whoever proposed it.
	approver := roleNamed(t, s, carol, "approver")
	body := `{"role_id":"` + approver.Id.String() + `","principal_type":"user","principal_id":"` + userID(t, pool, "Lucy Lopez") +
		`","scope":{"type":"global"},"reason":"Covers approvals"}`
	rec = propose(s, http.MethodPost, "/api/admin/role-assignments", body, "Lucy covers approvals", carol)
	given := decode[proposed](t, rec).ChangeRequest
	if rec.Code != http.StatusAccepted {
		t.Fatalf("propose an assignment = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, "/api/admin/change-requests/"+given.Id.String()+"/approve", `{}`, lucy); rec.Code != http.StatusForbidden ||
		decode[Error](t, rec).Error != "own_change" {
		t.Errorf("the beneficiary approving = %d %s", rec.Code, rec.Body)
	}
}

func TestRejectWithdrawAndStaleRequests(t *testing.T) {
	s, _ := changeServer(t)
	carol := signIn(t, s, "microsoft", "carol")
	frank := signIn(t, s, "microsoft", "frank")
	fiona := signIn(t, s, "microsoft", "fiona")
	a := decode[proposed](t, propose(s, http.MethodPost, "/api/admin/policies", `{"name":"A","kind":"grant","fields":{}}`, "a", frank)).ChangeRequest
	path := "/api/admin/change-requests/" + a.Id.String()
	if rec := send(s, http.MethodPost, path+"/reject", `{"comment":" "}`, fiona); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("reject without a comment = %d %s", rec.Code, rec.Body)
	}
	rec := send(s, http.MethodPost, path+"/reject", `{"comment":"Use the existing policy"}`, fiona)
	if got := decode[ChangeRequest](t, rec); rec.Code != http.StatusOK || got.Status != "rejected" {
		t.Fatalf("reject = %d %s", rec.Code, rec.Body)
	}
	if names := policyNames(t, s, frank); len(names) != 1 {
		t.Errorf("a rejected change applied: %q", names)
	}
	b := decode[proposed](t, propose(s, http.MethodPost, "/api/admin/policies", `{"name":"B","kind":"grant","fields":{}}`, "b", frank)).ChangeRequest
	if rec := send(s, http.MethodPost, "/api/admin/change-requests/"+b.Id.String()+"/withdraw", ``, frank); rec.Code != http.StatusOK ||
		decode[ChangeRequest](t, rec).Status != "withdrawn" {
		t.Errorf("withdraw = %d %s", rec.Code, rec.Body)
	}

	// Two changes to one policy: the second goes stale when the first applies.
	rec = propose(s, http.MethodPost, "/api/admin/policies", `{"name":"Shared","kind":"grant","fields":{}}`, "base", frank)
	base := decode[proposed](t, rec).ChangeRequest
	rec = send(s, http.MethodPost, "/api/admin/change-requests/"+base.Id.String()+"/approve", `{}`, carol)
	policy := decode[ChangeRequest](t, rec).TargetId
	one := decode[proposed](t, propose(s, http.MethodPut, "/api/admin/policies/"+policy,
		`{"name":"Shared","kind":"grant","fields":{"igloos.cores":4},"version":1}`, "four cores", frank)).ChangeRequest
	two := decode[proposed](t, propose(s, http.MethodPut, "/api/admin/policies/"+policy,
		`{"name":"Shared","kind":"grant","fields":{"igloos.cores":6},"version":1}`, "six cores", frank)).ChangeRequest
	if one.TargetId != policy || two.TargetId != policy {
		t.Fatalf("targets = %q %q, want %q", one.TargetId, two.TargetId, policy)
	}
	if rec := send(s, http.MethodPost, "/api/admin/change-requests/"+one.Id.String()+"/approve", `{}`, fiona); rec.Code != http.StatusOK {
		t.Fatalf("approve one = %d %s", rec.Code, rec.Body)
	}
	got := decode[ChangeRequest](t, call(s, http.MethodGet, "/api/admin/change-requests/"+two.Id.String(), frank))
	if !got.Stale || got.Status != "pending" {
		t.Errorf("the other request = %+v, want pending and stale", got)
	}
	if rec := send(s, http.MethodPost, "/api/admin/change-requests/"+two.Id.String()+"/approve", `{}`, fiona); rec.Code != http.StatusConflict ||
		decode[Error](t, rec).Error != "stale" {
		t.Errorf("approving a stale request = %d %s", rec.Code, rec.Body)
	}
}

func TestSettingsWaitOnlyWhenMarkedForApproval(t *testing.T) {
	s, pool := changeServer(t)
	carol := signIn(t, s, "microsoft", "carol")
	lucy := signIn(t, s, "microsoft", "lucy")
	// system.auto_migrate is not marked four-eyes: it applies at once.
	if rec := propose(s, http.MethodPatch, "/api/admin/settings", `{"changes":[{"key":"system.auto_migrate","value":false}]}`, "", carol); rec.Code != http.StatusOK {
		t.Fatalf("an ordinary setting = %d %s", rec.Code, rec.Body)
	}
	// Anything in Admins & roles is; the whole set waits, as one request.
	rec := propose(s, http.MethodPatch, "/api/admin/settings",
		`{"changes":[{"key":"system.auto_migrate","value":true},{"key":"admins.min_admins","value":3}]}`, "Three admins", carol)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("a four-eyes setting = %d %s", rec.Code, rec.Body)
	}
	var on bool
	if err := s.settings.Decode("system.auto_migrate", &on); err != nil || on {
		t.Errorf("part of a held set applied: auto_migrate = %v (%v)", on, err)
	}
	cr := decode[proposed](t, rec).ChangeRequest
	if rec := send(s, http.MethodPost, "/api/admin/change-requests/"+cr.Id.String()+"/approve", `{}`, lucy); rec.Code != http.StatusOK {
		t.Fatalf("approve = %d %s", rec.Code, rec.Body)
	}
	var minimum int
	if err := s.settings.Decode("admins.min_admins", &minimum); err != nil || minimum != 3 {
		t.Errorf("after approval min_admins = %d (%v): the server's values were not reloaded", minimum, err)
	}
	var stamped string
	if err := pool.QueryRow(t.Context(), `SELECT coalesce(change_request_id::text, '') FROM settings WHERE key = 'admins.min_admins'`).Scan(&stamped); err != nil ||
		stamped != cr.Id.String() {
		t.Errorf("the setting names change request %q (%v), want %s", stamped, err, cr.Id)
	}

	// With four-eyes off, changes apply at once and are kept for the record.
	if _, err := pool.Exec(t.Context(), `INSERT INTO settings (key, value_json) VALUES ('admins.require_four_eyes', 'false')`); err != nil {
		t.Fatal(err)
	}
	if err := s.settings.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	if rec := propose(s, http.MethodPost, "/api/admin/policies", `{"name":"Now","kind":"grant","fields":{}}`, "", carol); rec.Code != http.StatusCreated {
		t.Fatalf("with four-eyes off = %d %s", rec.Code, rec.Body)
	}
	var mode string
	if err := pool.QueryRow(t.Context(), `SELECT mode FROM change_requests WHERE operation = 'CreatePolicy'`).Scan(&mode); err != nil || mode != "off" {
		t.Errorf("record of the change = %q (%v)", mode, err)
	}
}

func TestBootstrapModeAppliesAtOnceUntilTwoCanApprove(t *testing.T) {
	s, pool := changeServer(t)
	approvers := 1
	s.changes.Approvers = func(context.Context) (int, error) { return approvers, nil }
	carol := signIn(t, s, "microsoft", "carol")
	if rec := propose(s, http.MethodPost, "/api/admin/policies", `{"name":"First","kind":"grant","fields":{}}`, "", carol); rec.Code != http.StatusCreated {
		t.Fatalf("in bootstrap mode = %d %s", rec.Code, rec.Body)
	}
	approvers = 2
	if rec := propose(s, http.MethodPost, "/api/admin/policies", `{"name":"Second","kind":"grant","fields":{}}`, "Two now", carol); rec.Code != http.StatusAccepted {
		t.Fatalf("with two approvers = %d %s", rec.Code, rec.Body)
	}
	approvers = 1 // bootstrap mode does not come back
	if rec := propose(s, http.MethodPost, "/api/admin/policies", `{"name":"Third","kind":"grant","fields":{}}`, "One again", carol); rec.Code != http.StatusAccepted {
		t.Fatalf("after bootstrap ended = %d %s", rec.Code, rec.Body)
	}
	var modes string
	if err := pool.QueryRow(t.Context(), `SELECT string_agg(mode || ':' || status, ',' ORDER BY created_at) FROM change_requests`).Scan(&modes); err != nil ||
		modes != "bootstrap:applied,four_eyes:pending,four_eyes:pending" {
		t.Errorf("requests = %q (%v)", modes, err)
	}
	// Applying without a second person is in the audit log (spec §13.1).
	var applied string
	if err := pool.QueryRow(t.Context(), `SELECT string_agg(details_json->>'mode', ',') FROM audit_events WHERE action = 'change_request.apply'`).Scan(&applied); err != nil || applied != "bootstrap" {
		t.Errorf("applied without a second person = %q (%v)", applied, err)
	}
}

// changingOperations is the path of every operation in the API's description
// that is not a GET.
func changingOperations(t *testing.T) map[string]string {
	t.Helper()
	raw, err := os.ReadFile("../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Paths map[string]map[string]struct {
			OperationID string `yaml:"operationId"`
		} `yaml:"paths"`
	}
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for path, item := range doc.Paths {
		for method, op := range item {
			if method != "get" && op.OperationID != "" {
				out[strings.ToUpper(op.OperationID[:1])+op.OperationID[1:]] = path
			}
		}
	}
	return out
}

// Every admin operation that changes something is either governed or named
// as left out, with its reason, so a new one cannot slip past approval.
func TestEveryAdminChangeIsGovernedOrExplained(t *testing.T) {
	seen := 0
	for name, path := range changingOperations(t) {
		if !strings.HasPrefix(path, "/api/admin/") {
			continue
		}
		seen++
		_, governed := governedOperations[name]
		_, explained := ungoverned[name]
		if governed == explained {
			t.Errorf("%s (%s): governed %v, explained %v; want exactly one", path, name, governed, explained)
		}
	}
	if seen == 0 {
		t.Fatal("no admin changes found; the check would pass on nothing")
	}
	for name := range governedOperations {
		if _, ok := adminOperations[name]; !ok {
			t.Errorf("governedOperations names %s, which is not an admin operation", name)
		}
	}
}

func emergency(s *Server, method, target, body, reason string, who *http.Cookie, ticket ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.Host = "iglu.firm.example"
	req.Header.Set("Origin", origin)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Iglu-Change-Emergency", "true")
	for _, number := range ticket {
		req.Header.Set("Iglu-Change-Ticket", number)
	}
	if reason != "" {
		req.Header.Set("Iglu-Change-Reason", url.PathEscape(reason))
	}
	req.AddCookie(who)
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	return rec
}

func warningCodes(t *testing.T, s *Server, who *http.Cookie) []string {
	t.Helper()
	var codes []string
	for _, w := range decode[ListAdminWarnings200JSONResponse](t, call(s, http.MethodGet, "/api/admin/warnings", who)).Warnings {
		codes = append(codes, string(w.Code))
	}
	return codes
}

func TestAnAdminMakesAnEmergencyChangeThatAnotherReviews(t *testing.T) {
	s, _ := changeServer(t)
	carol := signIn(t, s, "microsoft", "carol") // admin
	lucy := signIn(t, s, "microsoft", "lucy")   // admin
	frank := signIn(t, s, "microsoft", "frank") // policy admin
	draft := `{"name":"Hotfix","kind":"grant","fields":{}}`
	if rec := emergency(s, http.MethodPost, "/api/admin/policies", draft, "Outage", frank); rec.Code != http.StatusForbidden {
		t.Errorf("a policy admin's emergency = %d %s", rec.Code, rec.Body)
	}
	if rec := emergency(s, http.MethodPost, "/api/admin/policies", draft, "", carol); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("an emergency without a reason = %d %s", rec.Code, rec.Body)
	}
	if rec := emergency(s, http.MethodPost, "/api/admin/policies", draft, "Outage", carol); rec.Code != http.StatusCreated {
		t.Fatalf("emergency = %d %s, want it applied at once", rec.Code, rec.Body)
	}
	if codes := warningCodes(t, s, lucy); !slices.Contains(codes, "unreviewed_changes") {
		t.Errorf("warnings = %q", codes)
	}
	queue := decode[ListChangeRequests200JSONResponse](t, call(s, http.MethodGet, "/api/admin/change-requests?queue=review", lucy)).ChangeRequests
	if len(queue) != 1 || queue[0].Mode != "emergency" || !queue[0].NeedsReview || !queue[0].CanReview {
		t.Fatalf("review queue = %+v", queue)
	}
	path := "/api/admin/change-requests/" + queue[0].Id.String() + "/review"
	if rec := send(s, http.MethodPost, path, `{}`, carol); rec.Code != http.StatusForbidden {
		t.Errorf("reviewing one's own emergency = %d %s", rec.Code, rec.Body)
	}
	rec := send(s, http.MethodPost, path, `{"comment":"Checked"}`, lucy)
	got := decode[ChangeRequest](t, rec)
	if rec.Code != http.StatusOK || got.NeedsReview || got.ReviewedBy == nil || got.ReviewedBy.Name != "Lucy Lopez" || got.ReviewComment != "Checked" {
		t.Fatalf("review = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, path, `{}`, lucy); rec.Code != http.StatusConflict {
		t.Errorf("reviewing twice = %d", rec.Code)
	}
	if codes := warningCodes(t, s, lucy); slices.Contains(codes, "unreviewed_changes") {
		t.Errorf("warnings after the review = %q", codes)
	}
}

func TestBootstrapChangesWaitForReviewOnceItEnds(t *testing.T) {
	s, _ := changeServer(t)
	approvers := 1
	s.changes.Approvers = func(context.Context) (int, error) { return approvers, nil }
	carol := signIn(t, s, "microsoft", "carol")
	lucy := signIn(t, s, "microsoft", "lucy")
	if codes := warningCodes(t, s, carol); !slices.Contains(codes, "bootstrap") {
		t.Errorf("warnings in bootstrap mode = %q", codes)
	}
	if rec := propose(s, http.MethodPost, "/api/admin/policies", `{"name":"Early","kind":"grant","fields":{}}`, "", carol); rec.Code != http.StatusCreated {
		t.Fatalf("bootstrap change = %d %s", rec.Code, rec.Body)
	}
	if q := decode[ListChangeRequests200JSONResponse](t, call(s, http.MethodGet, "/api/admin/change-requests?queue=review", lucy)).ChangeRequests; len(q) != 0 {
		t.Errorf("review queue during bootstrap = %d", len(q))
	}
	approvers = 2
	if codes := warningCodes(t, s, carol); slices.Contains(codes, "bootstrap") || !slices.Contains(codes, "unreviewed_changes") {
		t.Errorf("warnings once two can approve = %q", codes)
	}
	approvers = 1
	if codes := warningCodes(t, s, carol); !slices.Contains(codes, "few_approvers") {
		t.Errorf("warnings with one approver after bootstrap = %q", codes)
	}
	q := decode[ListChangeRequests200JSONResponse](t, call(s, http.MethodGet, "/api/admin/change-requests?queue=review", lucy)).ChangeRequests
	if len(q) != 1 || q[0].Mode != "bootstrap" || !q[0].CanReview {
		t.Fatalf("review queue after bootstrap = %+v", q)
	}
}

func TestAProposalShowsWhoAndWhatItReaches(t *testing.T) {
	s, pool := changeServer(t)
	frank := signIn(t, s, "microsoft", "frank")
	signIn(t, s, "microsoft", "carol")
	fiona := signIn(t, s, "microsoft", "fiona")
	signIn(t, s, "microsoft", "dave")
	var policy string
	if err := pool.QueryRow(t.Context(), `
		WITH p AS (INSERT INTO policies (name, kind, fields) VALUES ('Developers', 'grant', '{"igloos.cores": 4, "igloos.max_lifetime_days": 60}') RETURNING id),
		     a AS (INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, p WHERE g.name = 'Everyone')
		SELECT id FROM p`).Scan(&policy); err != nil {
		t.Fatal(err)
	}
	// Dave's igloo uses the cores (they wait for a restart), Fiona's the
	// lifetime (the loop clamps it at once); a stopped igloo is reached but not tightened.
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO igloos (owner_id, name, status, settings_json) VALUES
			($1, 'big', 'running', '{"igloos.cores": 4}'), ($2, 'long', 'running', '{"igloos.max_lifetime_days": 60}'), ($1, 'idle', 'stopped', '{"igloos.cores": 4}')`,
		userID(t, pool, "Dave Diaz"), userID(t, pool, "Fiona Fox")); err != nil {
		t.Fatal(err)
	}

	rec := propose(s, http.MethodPut, "/api/admin/policies/"+policy,
		`{"name":"Developers","kind":"grant","fields":{"igloos.cores":2,"igloos.max_lifetime_days":30},"version":1}`, "Smaller igloos", frank)
	cr := decode[proposed](t, rec).ChangeRequest
	if rec.Code != http.StatusAccepted || cr.Impact == nil {
		t.Fatalf("proposal = %d %s", rec.Code, rec.Body)
	}
	got := decode[ChangeRequest](t, call(s, http.MethodGet, "/api/admin/change-requests/"+cr.Id.String(), fiona)).Impact
	if got == nil || got.People.Count != 4 || got.Groups.Count == 0 || !slices.Contains(got.Groups.Names, "Everyone") {
		t.Fatalf("impact = %+v", got)
	}
	if len(got.Fields) != 2 || got.Fields[0].Key != "igloos.cores" || got.Fields[0].Lost != 4 || got.Fields[1].Key != "igloos.max_lifetime_days" || got.Fields[1].Lost != 4 {
		t.Errorf("fields = %+v", got.Fields)
	}
	if got.Igloos.Count != 3 || got.TightenedOnRestart.Count != 1 || got.TightenedOnRestart.Names[0] != "big (Dave Diaz)" ||
		got.TightenedNow.Count != 1 || got.TightenedNow.Names[0] != "long (Fiona Fox)" {
		t.Errorf("igloos = %+v, now %+v, on restart %+v", got.Igloos, got.TightenedNow, got.TightenedOnRestart)
	}
	if len(got.Permissions) != 0 {
		t.Errorf("permissions = %+v, want none moved", got.Permissions)
	}

	// A role for Dave moves permissions, not entitlements.
	approver := roleNamed(t, s, frank, "approver")
	body := `{"role_id":"` + approver.Id.String() + `","principal_type":"user","principal_id":"` + userID(t, pool, "Dave Diaz") +
		`","scope":{"type":"global"},"reason":"Cover"}`
	carol := signIn(t, s, "microsoft", "carol")
	role := decode[proposed](t, propose(s, http.MethodPost, "/api/admin/role-assignments", body, "Dave covers approvals", carol)).ChangeRequest
	gained := false
	if role.Impact != nil {
		for _, p := range role.Impact.Permissions {
			gained = gained || p.Permission == "changes.approve" && p.Gained == 1
		}
	}
	if role.Impact == nil || role.Impact.People.Count != 1 || role.Impact.People.Names[0] != "Dave Diaz" || len(role.Impact.Fields) != 0 || !gained {
		t.Errorf("role impact = %+v", role.Impact)
	}
}

// A change that needs no approval only makes a version: nobody reads whom it
// reaches, so that is not worked out (it takes seconds with many people).
func TestAChangeWithoutApprovalDoesNotWorkOutItsReach(t *testing.T) {
	s, pool := changeServer(t)
	carol := signIn(t, s, "microsoft", "carol")
	research, _ := twoGroups(t, pool)
	if _, err := pool.Exec(t.Context(), `INSERT INTO group_owners (group_id, user_id) VALUES ($1, $2)`, research, userID(t, pool, "Carol Clark")); err != nil {
		t.Fatal(err)
	}
	asked := 0
	of := s.changes.Sources.Entitlements
	s.changes.Sources.Entitlements = func(ctx context.Context, user string) (map[string]entitlements.Field, error) {
		asked++
		return of(ctx, user)
	}
	if rec := send(s, http.MethodPatch, "/api/admin/groups/"+research, `{"version":1,"description":"The research desk"}`, carol); rec.Code != http.StatusOK {
		t.Fatalf("describing a group = %d %s", rec.Code, rec.Body)
	}
	if asked != 0 {
		t.Errorf("describing a group worked out %d people's access", asked)
	}
	var kept int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM object_versions WHERE object_id = $1`, research).Scan(&kept); err != nil || kept == 0 {
		t.Errorf("versions kept = %d, %v", kept, err)
	}
}

func TestMeSaysWhoMayMakeEmergencyChanges(t *testing.T) {
	s, _ := changeServer(t)
	carol := signIn(t, s, "microsoft", "carol")
	frank := signIn(t, s, "microsoft", "frank")
	if !decode[Me](t, call(s, http.MethodGet, "/api/me", carol)).EmergencyChanges {
		t.Error("Carol, an admin, may make emergency changes")
	}
	if decode[Me](t, call(s, http.MethodGet, "/api/me", frank)).EmergencyChanges {
		t.Error("Frank, a policy admin, may not")
	}
}

// Spec §4.1: an approver is not the beneficiary "directly or through a group
// they belong to".
func TestNobodyApprovesARoleForAGroupTheyAreIn(t *testing.T) {
	s, pool := changeServer(t)
	carol := signIn(t, s, "microsoft", "carol")
	fiona := signIn(t, s, "microsoft", "fiona") // approver
	var group string
	if err := pool.QueryRow(t.Context(), `INSERT INTO groups (name) VALUES ('Desk') RETURNING id::text`).Scan(&group); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO group_members (group_id, user_id) VALUES ($1, $2)`, group, userID(t, pool, "Fiona Fox")); err != nil {
		t.Fatal(err)
	}
	body := `{"role_id":"` + roleNamed(t, s, carol, "approver").Id.String() + `","principal_type":"iglu_group","principal_id":"` + group +
		`","scope":{"type":"global"},"reason":"Covers approvals"}`
	rec := propose(s, http.MethodPost, "/api/admin/role-assignments", body, "Desk covers approvals", carol)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("propose = %d %s", rec.Code, rec.Body)
	}
	path := "/api/admin/change-requests/" + decode[proposed](t, rec).ChangeRequest.Id.String() + "/approve"
	if rec := send(s, http.MethodPost, path, `{}`, fiona); rec.Code != http.StatusForbidden || decode[Error](t, rec).Error != "own_change" {
		t.Errorf("a member approving = %d %s", rec.Code, rec.Body)
	}
	if _, err := pool.Exec(t.Context(), `DELETE FROM group_members WHERE group_id = $1`, group); err != nil {
		t.Fatal(err)
	}
	if rec := send(s, http.MethodPost, path, `{}`, fiona); rec.Code != http.StatusOK {
		t.Errorf("someone outside the group approving = %d %s", rec.Code, rec.Body)
	}
}

// Spec §4.1 again, for the other ways a group's role can reach the approver:
// a link to a Microsoft group they hold, their own group put under it, and
// being added as a member.
func TestNobodyApprovesTheirWayIntoAGroupWithARole(t *testing.T) {
	s, pool := changeServer(t)
	carol := signIn(t, s, "microsoft", "carol")
	fiona := signIn(t, s, "microsoft", "fiona") // approver
	ctx := t.Context()
	if err := s.settings.Set(ctx, "admins.membership_changes_need_approval", json.RawMessage(`true`)); err != nil {
		t.Fatal(err)
	}
	insert := func(sql string, args ...any) string {
		t.Helper()
		var id string
		if err := pool.QueryRow(ctx, sql, args...).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	desk := insert(`INSERT INTO groups (name) VALUES ('Desk') RETURNING id::text`)
	team := insert(`INSERT INTO groups (name) VALUES ('Team') RETURNING id::text`)
	me := userID(t, pool, "Fiona Fox")
	insert(`INSERT INTO group_members (group_id, user_id) VALUES ($1, $2) RETURNING group_id::text`, team, me)
	insert(`INSERT INTO role_assignments (role_id, principal_type, principal_id) SELECT id, 'iglu_group', $1 FROM roles WHERE name = 'approver' RETURNING id::text`, desk)
	insert(`INSERT INTO external_groups (provider, subject, group_id, name) SELECT provider, subject, '3f2c0a9e-6f0b-4c2e-9d1a-5b7e8c9d0a1b', 'Desk' FROM identities WHERE user_id = $1 RETURNING group_id`, me)

	insert(`INSERT INTO group_owners (group_id, user_id) VALUES ($1, $2) RETURNING group_id::text`, team, userID(t, pool, "Carol Clark"))
	var version int
	if err := pool.QueryRow(ctx, `SELECT version FROM groups WHERE id = $1`, team).Scan(&version); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct{ method, path, body string }{
		"link":   {http.MethodPost, "/api/admin/groups/" + desk + "/external-links", `{"provider":"microsoft","ref":"3f2c0a9e-6f0b-4c2e-9d1a-5b7e8c9d0a1b","name":"Desk"}`},
		"nest":   {http.MethodPatch, "/api/admin/groups/" + team, `{"version":` + strconv.Itoa(version) + `,"parents":["` + desk + `"]}`},
		"add":    {http.MethodPost, "/api/admin/groups/" + desk + "/members", `{"users":["` + me + `"]}`},
		"import": {http.MethodPost, "/api/admin/groups/" + desk + "/members/import", `{"format":"list","text":"fiona@firm.example","apply":true}`},
	} {
		rec := propose(s, c.method, c.path, c.body, name, carol)
		if rec.Code != http.StatusAccepted {
			t.Errorf("%s: propose = %d %s", name, rec.Code, rec.Body)
			continue
		}
		path := "/api/admin/change-requests/" + decode[proposed](t, rec).ChangeRequest.Id.String() + "/approve"
		if rec := send(s, http.MethodPost, path, `{}`, fiona); rec.Code != http.StatusForbidden || decode[Error](t, rec).Error != "own_change" {
			t.Errorf("%s: the beneficiary approving = %d %s", name, rec.Code, rec.Body)
		}
	}
}

// And for changes that are about more than one assignment: a role the
// approver holds that gains a permission, and an import.
func TestNobodyApprovesAChangeThatGivesThemMore(t *testing.T) {
	s, pool := changeServer(t)
	carol := signIn(t, s, "microsoft", "carol")
	// Alone, she needs no approval.
	desk := decode[Role](t, send(s, http.MethodPost, "/api/admin/roles", `{"name":"desk","permissions":["groups.read"]}`, carol))
	fiona := signIn(t, s, "microsoft", "fiona") // approver
	lucy := signIn(t, s, "microsoft", "lucy")   // approver too
	me := userID(t, pool, "Fiona Fox")
	give := func(role, person, scope string) string {
		t.Helper()
		var id string
		if err := pool.QueryRow(t.Context(), `INSERT INTO role_assignments (role_id, principal_type, principal_id, scope_json) VALUES ($1, 'user', $2, $3) RETURNING id::text`, role, person, scope).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	give(desk.Id.String(), me, `{"type":"global"}`)
	admin := give(roleNamed(t, s, carol, "admin").Id.String(), me, `{"type":"global"}`)
	bundle := send(s, http.MethodPost, "/api/admin/export", `{"kinds":["roles","role_assignments"]}`, carol).Body.Bytes()
	if _, err := pool.Exec(t.Context(), `DELETE FROM role_assignments WHERE id = $1`, admin); err != nil {
		t.Fatal(err)
	}
	v := decode[ImportValidation](t, upload(s, "/api/admin/import/validate", bundle, carol))

	for _, c := range []struct{ name, method, path, body string }{
		{"a wider role", http.MethodPatch, "/api/admin/roles/" + desk.Id.String(), fmt.Sprintf(`{"version":%d,"permissions":["groups.read","roles.manage"]}`, desk.Version)},
		{"an import", http.MethodPost, "/api/admin/import", `{"import_id":"` + v.Id.String() + `","strategy":"overwrite"}`},
	} {
		name := c.name
		rec := propose(s, c.method, c.path, c.body, name, carol)
		if rec.Code != http.StatusAccepted {
			t.Errorf("%s: propose = %d %s", name, rec.Code, rec.Body)
			continue
		}
		path := "/api/admin/change-requests/" + decode[proposed](t, rec).ChangeRequest.Id.String() + "/approve"
		if rec := send(s, http.MethodPost, path, `{}`, fiona); rec.Code != http.StatusForbidden || decode[Error](t, rec).Error != "own_change" {
			t.Errorf("%s: the beneficiary approving = %d %s", name, rec.Code, rec.Body)
		}
		if n := len(decode[Me](t, call(s, http.MethodGet, "/api/me", fiona)).Permissions); n > 12 {
			t.Errorf("%s: Fiona has %d permissions", name, n)
		}
		if rec := send(s, http.MethodPost, path, `{}`, lucy); rec.Code != http.StatusOK {
			t.Errorf("%s: somebody else approving = %d %s", name, rec.Code, rec.Body)
		}
	}
}

// Spec §5.7: a group's own value for a setting is one change request, which
// applies both the policy that holds it and its attachment to the group.
func TestAGroupsOwnValueIsOneChangeRequest(t *testing.T) {
	s, pool := changeServer(t)
	frank := signIn(t, s, "microsoft", "frank")
	carol := signIn(t, s, "microsoft", "carol")
	signIn(t, s, "microsoft", "fiona") // two can approve: four-eyes
	var quants string
	if err := pool.QueryRow(t.Context(), `INSERT INTO groups (name) VALUES ('Quants') RETURNING id::text`).Scan(&quants); err != nil {
		t.Fatal(err)
	}
	attached := func() string {
		t.Helper()
		var got string
		if err := pool.QueryRow(t.Context(), `SELECT coalesce(string_agg(p.fields::text, ','), '') FROM group_policies gp JOIN policies p ON p.id = gp.policy_id WHERE gp.group_id = $1`, quants).Scan(&got); err != nil {
			t.Fatal(err)
		}
		return got
	}
	rec := propose(s, http.MethodPost, "/api/admin/settings/igloos.max_running_igloos/group-values", fmt.Sprintf(`{"group":%q,"value":3}`, quants), "More for quants", frank)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("propose = %d %s", rec.Code, rec.Body)
	}
	if n := count(t, pool, "change_requests"); n != 1 || attached() != "" || len(policyNames(t, s, carol)) != 1 {
		t.Errorf("before approval: %d requests, attached %q, policies %q", n, attached(), policyNames(t, s, carol))
	}
	approve(t, s, decode[proposed](t, rec).ChangeRequest, carol)
	if n := count(t, pool, "change_requests"); n != 1 || attached() != `{"igloos.max_running_igloos": 3}` {
		t.Errorf("after approval: %d requests, attached %q", n, attached())
	}
}
