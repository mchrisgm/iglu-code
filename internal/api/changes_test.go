package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"go.yaml.in/yaml/v3"

	"github.com/mchrisgm/iglu-code/internal/changes"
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
		decode[Error](t, rec).Error != "reason_required" {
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
}

// Every admin operation that changes something is either governed or named
// as left out, with its reason, so a new one cannot slip past approval.
func TestEveryAdminChangeIsGovernedOrExplained(t *testing.T) {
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
	seen := 0
	for path, item := range doc.Paths {
		for method, op := range item {
			if !strings.HasPrefix(path, "/api/admin/") || method == "get" || op.OperationID == "" {
				continue
			}
			seen++
			name := strings.ToUpper(op.OperationID[:1]) + op.OperationID[1:]
			_, governed := governedOperations[name]
			_, explained := ungoverned[name]
			if governed == explained {
				t.Errorf("%s %s (%s): governed %v, explained %v; want exactly one", method, path, name, governed, explained)
			}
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

func emergency(s *Server, method, target, body, reason string, who *http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.Host = "iglu.firm.example"
	req.Header.Set("Origin", origin)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Iglu-Change-Emergency", "true")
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
