package igloos

import (
	"context"
	"fmt"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/notify"
)

func (d *dialled) Patch(context.Context) (agentapi.Patched, error) {
	d.patched++
	return d.patch, d.patchErr
}

func TestPatchInstallsSecurityUpdatesAndTellsTheOwnerWhatChanged(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	f.Notices = notify.New(f.pool)
	d := &dialled{patch: agentapi.Patched{Changed: []agentapi.PackageChange{{Name: "libnew1", To: "1.0-1"}, {Name: "openssl", From: "3.0.11-1", To: "3.0.15-1"}}}}
	id := f.built(t, d)
	by := audit.Event{Actor: audit.Actor{UserID: f.owner}}

	ig, err := f.Patch(ctx, id.String(), by)
	if err != nil || ig.Status != "configuring" || ig.StatusDetail != "Installing security updates" {
		t.Fatalf("Patch = %s %q, %v", ig.Status, ig.StatusDetail, err)
	}
	f.actions.Wait()
	if status, reason := f.statusOf(t, id); status != "running" || d.patched != 1 {
		t.Fatalf("after the patch: %s (%s), agent asked %d times", status, reason, d.patched)
	}
	if n := f.audits(t, "igloo.patch", "success"); n != 1 {
		t.Errorf("%d patch audit records", n)
	}
	if got := f.events(t, id, "patch.done"); len(got) != 1 || len(got[0]["changed"].([]any)) != 2 {
		t.Errorf("patch.done events %v", got)
	}
	var title, body string
	if err := f.pool.QueryRow(ctx, "SELECT title, body FROM notifications WHERE kind = $1", notify.IglooPatched).Scan(&title, &body); err != nil ||
		body != "2 packages updated: libnew1 1.0-1 (new), openssl 3.0.11-1 → 3.0.15-1." {
		t.Errorf("notice %q %q, %v", title, body, err)
	}

	// A failed upgrade leaves the igloo running and says why.
	d.patchErr = &agentapi.Refused{Status: 422, Message: "unattended-upgrade failed: exit status 1: E: Could not get lock"}
	if _, err := f.Patch(ctx, id.String(), by); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	if status, _ := f.statusOf(t, id); status != "running" {
		t.Fatalf("after a failed patch: %s", status)
	}
	if got := f.events(t, id, "patch.failed"); len(got) != 1 {
		t.Errorf("patch.failed events %v", got)
	}
}

func TestChangedTextNamesTheFirstFive(t *testing.T) {
	var many []agentapi.PackageChange
	for i := range 7 {
		many = append(many, agentapi.PackageChange{Name: fmt.Sprintf("p%d", i), From: "1", To: "2"})
	}
	for _, c := range []struct {
		in   []agentapi.PackageChange
		want string
	}{
		{nil, "Everything was already up to date."},
		{many[:1], "1 package updated: p0 1 → 2."},
		{many, "7 packages updated: p0 1 → 2, p1 1 → 2, p2 1 → 2, p3 1 → 2, p4 1 → 2, and 2 more."},
	} {
		if got := changedText(c.in); got != c.want {
			t.Errorf("changedText = %q, want %q", got, c.want)
		}
	}
}
