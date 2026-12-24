package roles

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// eligible adds an eligible assignment that activates for up to hours.
func (f *authFixture) eligible(t *testing.T, role, principalType, principal, scope string, hours int) string {
	t.Helper()
	id := f.assign(t, role, principalType, principal, scope)
	exec(t, f.pool, "UPDATE role_assignments SET eligible = true, max_activation_hours = $2 WHERE id = $1::uuid", id, hours)
	return id
}

func (f *authFixture) at(when time.Time) { f.now = func() time.Time { return when } }

func TestAnEligibleRoleCountsOnlyWhileItIsActivated(t *testing.T) {
	f := newAuthFixture(t)
	ctx := context.Background()
	maya := f.user(t, "maya")
	id := f.eligible(t, "security", PrincipalUser, maya, everywhere, 2)
	holds := func() bool { return f.effective(t, maya, true).Authorize("users.suspend", Resource{}).Allowed }

	if holds() {
		t.Fatal("an eligible role counts before it is activated")
	}
	list, err := f.Eligible(ctx, maya, true)
	if err != nil || len(list) != 1 {
		t.Fatalf("Eligible = %+v, %v; want one role", list, err)
	}
	if got := list[0]; got.AssignmentID != id || got.RoleName != "security" || got.RoleID != f.roleID(t, "security") ||
		got.Scope.Type != ScopeGlobal || got.MaxHours != 2 || got.ExpiresAt != nil || got.ActiveUntil != nil {
		t.Errorf("before activation = %+v", got)
	}

	got, err := f.Activate(ctx, maya, true, id, " On call tonight ", 0)
	if err != nil {
		t.Fatalf("Activate: %v", err)
	}
	if got.AssignmentID != id || got.ActiveUntil == nil || !got.ActiveUntil.Equal(noon.Add(2*time.Hour)) {
		t.Errorf("activated = %+v, want it on until two hours from now", got)
	}
	var reason string
	if err := f.pool.QueryRow(ctx, "SELECT reason FROM role_activations WHERE assignment_id = $1::uuid AND user_id = $2::uuid", id, maya).Scan(&reason); err != nil || reason != "On call tonight" {
		t.Errorf("stored reason = %q, %v", reason, err)
	}
	if !holds() {
		t.Error("an activated role does not count")
	}
	if f.effective(t, maya, false).Authorize("users.suspend", Resource{}).Allowed {
		t.Error("an activated role counts in a GitHub session")
	}
	if list, _ = f.Eligible(ctx, maya, true); len(list) != 1 || list[0].ActiveUntil == nil {
		t.Errorf("while active, Eligible = %+v", list)
	}
	if _, err = f.Activate(ctx, maya, true, id, "Again", 1); problemCode(err) != "active" {
		t.Errorf("activating a role that is on: %v, want the refusal \"active\"", err)
	}

	f.at(noon.Add(2 * time.Hour)) // it ends by itself
	if holds() {
		t.Error("the role still counts after the activation ended")
	}
	if list, _ = f.Eligible(ctx, maya, true); len(list) != 1 || list[0].ActiveUntil != nil {
		t.Errorf("after it ended, Eligible = %+v", list)
	}
	if got, err = f.Activate(ctx, maya, true, id, "Second night", 1); err != nil || !got.ActiveUntil.Equal(noon.Add(3*time.Hour)) {
		t.Errorf("activating again for one hour = %+v, %v", got, err)
	}
}

func problemCode(err error) string {
	if p, ok := errors.AsType[*Problem](err); ok {
		return p.Code
	}
	return ""
}

func TestActivateRefusesWhatIsNotYoursOrNotAllowed(t *testing.T) {
	f := newAuthFixture(t)
	ctx := context.Background()
	maya, nina := f.user(t, "maya"), f.user(t, "nina")
	mine := f.eligible(t, "security", PrincipalUser, maya, everywhere, 2)
	ninas := f.eligible(t, "security", PrincipalUser, nina, everywhere, 2)
	standing := f.assign(t, "helpdesk", PrincipalUser, maya, everywhere)
	ended := f.eligible(t, "auditor", PrincipalUser, maya, everywhere, 2)
	exec(t, f.pool, "UPDATE role_assignments SET expires_at = $2 WHERE id = $1::uuid", ended, noon)

	for _, tc := range []struct {
		why, id, reason string
		hours           int
		microsoft       bool
		code, says      string
	}{
		{"no reason", mine, "  ", 1, true, "invalid", "reason"},
		{"a reason that is too long", mine, strings.Repeat("x", 501), 1, true, "invalid", "500"},
		{"longer than the assignment allows", mine, "On call", 3, true, "invalid", "2 hours"},
		{"a negative time", mine, "On call", -1, true, "invalid", "2 hours"},
		{"someone else's role", ninas, "On call", 1, true, "not_found", "no role"},
		{"a role that is always on", standing, "On call", 1, true, "not_found", "no role"},
		{"an assignment that has ended", ended, "On call", 1, true, "not_found", "no role"},
		{"an id that is not an id", "security", "On call", 1, true, "not_found", "no role"},
		{"a GitHub session", mine, "On call", 1, false, "escalation", "company account"},
	} {
		_, err := f.Activate(ctx, maya, tc.microsoft, tc.id, tc.reason, tc.hours)
		p, ok := errors.AsType[*Problem](err)
		if !ok || p.Code != tc.code || !strings.Contains(p.Message, tc.says) {
			t.Errorf("%s: %v, want %q naming %q", tc.why, err, tc.code, tc.says)
		}
	}
	var n int
	if err := f.pool.QueryRow(ctx, "SELECT count(*) FROM role_activations").Scan(&n); err != nil || n != 0 {
		t.Errorf("refused activations left %d rows, %v", n, err)
	}
	if list, err := f.Eligible(ctx, maya, false); err != nil || len(list) != 0 {
		t.Errorf("a GitHub session is offered %+v, %v", list, err)
	}

	// An account outside the admin account rule can use no role, so it is offered none.
	f.AccountRule = func() (string, error) { return "^adm-", nil }
	if list, err := f.Eligible(ctx, maya, true); err != nil || len(list) != 0 {
		t.Errorf("an account outside the rule is offered %+v, %v", list, err)
	}
	if _, err := f.Activate(ctx, maya, true, mine, "On call", 1); problemCode(err) != "not_found" {
		t.Errorf("an account outside the rule activates: %v", err)
	}
}

func TestEachMemberOfAGroupActivatesForThemselves(t *testing.T) {
	f := newAuthFixture(t)
	ctx := context.Background()
	maya, nina := f.user(t, "maya", groupOne), f.user(t, "nina", groupOne)
	id := f.eligible(t, "helpdesk", PrincipalEntraGroup, groupOne, cc100, 8)
	// The assignment ends in 90 minutes, and no activation outlives it.
	ends := noon.Add(90 * time.Minute)
	exec(t, f.pool, "UPDATE role_assignments SET expires_at = $2 WHERE id = $1::uuid", id, ends)
	// The setting was lowered after the assignment was made: the lower one counts.
	f.ActivationLimit = func() int { return 6 }

	list, err := f.Eligible(ctx, maya, true)
	if err != nil || len(list) != 1 || list[0].MaxHours != 6 || list[0].Scope.Type != ScopeCostCentres || list[0].ExpiresAt == nil {
		t.Fatalf("Eligible = %+v, %v", list, err)
	}
	if _, err = f.Activate(ctx, maya, true, id, "Cover", 7); problemCode(err) != "invalid" {
		t.Errorf("seven hours under a limit of six: %v", err)
	}
	got, err := f.Activate(ctx, maya, true, id, "Cover", 6)
	if err != nil || !got.ActiveUntil.Equal(ends) {
		t.Fatalf("Activate = %+v, %v; want it to end with the assignment", got, err)
	}
	inScope := Resource{CostCentre: "CC-100"}
	if !f.effective(t, maya, true).Authorize("users.suspend", inScope).Allowed {
		t.Error("the member who activated does not hold the role")
	}
	if f.effective(t, nina, true).Authorize("users.suspend", inScope).Allowed {
		t.Error("another member holds the role without activating it")
	}
	if list, _ = f.Eligible(ctx, nina, true); len(list) != 1 || list[0].ActiveUntil != nil {
		t.Errorf("the other member's list = %+v", list)
	}
	// Leaving the group ends it at once.
	exec(t, f.pool, "DELETE FROM external_groups WHERE subject = 'oid-maya'")
	if f.effective(t, maya, true).Authorize("users.suspend", inScope).Allowed {
		t.Error("the role still counts after leaving the group")
	}
}

func TestAssignMakesAnEligibleAssignmentWithinTheLimit(t *testing.T) {
	f := newAuthFixture(t)
	ctx := context.Background()
	carol, held := f.admin(t, "carol")
	jane := f.user(t, "jane")
	n := NewAssignment{RoleID: f.roleID(t, "helpdesk"), PrincipalType: PrincipalUser, PrincipalID: jane, Scope: Scope{Type: ScopeGlobal}, Eligible: true}

	got, err := f.Assign(ctx, carol, held, n)
	if err != nil || !got.Eligible || got.MaxActivationHours != 4 {
		t.Fatalf("with no hours named = %+v, %v; want eligible for the default 4 hours", got, err)
	}
	if f.effective(t, jane, true).Authorize("users.suspend", Resource{}).Allowed {
		t.Error("a new eligible assignment counts at once")
	}
	n.MaxActivationHours = 3
	if got, err = f.Assign(ctx, carol, held, n); err != nil || got.MaxActivationHours != 3 {
		t.Errorf("three hours = %+v, %v", got, err)
	}
	for _, hours := range []int{5, -1} {
		n.MaxActivationHours = hours
		if _, err = f.Assign(ctx, carol, held, n); problemCode(err) != "invalid" || !strings.Contains(err.Error(), "4 hours") {
			t.Errorf("%d hours under a limit of 4: %v", hours, err)
		}
	}
	// Hours mean nothing for a role that is always on.
	n.Eligible, n.MaxActivationHours = false, 2
	if _, err = f.Assign(ctx, carol, held, n); problemCode(err) != "invalid" {
		t.Errorf("activation hours on a standing assignment: %v", err)
	}
}
