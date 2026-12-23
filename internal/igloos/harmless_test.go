package igloos

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
)

// locked is a Proxmox whose containers are locked, as by a running backup.
type locked struct{ proxmox.API }

func (locked) Snapshot(context.Context, string, int, string, string) (string, error) {
	return "", errors.New("CT is locked (backup)")
}

func (locked) DeleteSnapshot(context.Context, string, int, string) (string, error) {
	return "", errors.New("CT is locked (backup)")
}

func TestAFailedSavePointLeavesTheIglooUsable(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	f.Notices = notify.New(f.pool)
	id := f.built(t, &dialled{})
	if _, err := f.fake.Snapshot(ctx, proxmox.FakeNode, f.vmidOf(t, id), "save-old", ""); err != nil {
		t.Fatal(err)
	}
	f.pve = locked{f.fake}

	for _, c := range []struct {
		action, want string
		do           func() error
	}{
		{"autosave", "running", func() error { _, err := f.Autosave(ctx, id.String()); return err }},
		{"snapshot", "running", func() error { _, err := f.Snapshot(ctx, id.String(), "", 5, audit.Event{}); return err }},
		{"save_point.delete", "running", func() error { _, err := f.DeleteSavePoint(ctx, id.String(), "save-old", audit.Event{}); return err }},
		// The container shut down cleanly before the save point failed.
		{"park", "stopped", func() error { _, err := f.Park(ctx, id.String(), "idle"); return err }},
	} {
		if err := c.do(); err != nil {
			t.Fatalf("%s: %v", c.action, err)
		}
		f.actions.Wait()
		if status, reason := f.statusOf(t, id); status != c.want {
			t.Fatalf("after a failed %s: %s (%s), want %s", c.action, status, reason, c.want)
		}
	}
	if ev := f.events(t, id, "action.failed"); len(ev) != 4 {
		t.Errorf("failure events %v", ev)
	}
	if got := f.told(t, notify.IglooError); len(got) != 4 || !strings.Contains(got[0], "CT is locked") {
		t.Errorf("notices %q", got)
	}
}

func TestStopBringsAFailedIglooBack(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	id := f.built(t, &dialled{})
	f.exec(t, `UPDATE igloos SET status = 'error', error = 'stuck' WHERE id = $1`, id)

	if _, err := f.Stop(ctx, id.String(), audit.Event{}); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	if status, reason := f.statusOf(t, id); status != "stopped" || reason != "" {
		t.Fatalf("after the retry: %s (%s)", status, reason)
	}
	if c, _ := f.fake.Container(f.vmidOf(t, id)); c.Status != "stopped" {
		t.Errorf("container %s", c.Status)
	}
}

func TestAHalfBuiltOrQuarantinedIglooIsNotBroughtBack(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	id := f.built(t, &dialled{})
	refused := func(what string) {
		t.Helper()
		var r *Refusal
		if _, err := f.Stop(ctx, id.String(), audit.Event{}); !errors.As(err, &r) {
			t.Errorf("%s: Stop = %v, want a refusal", what, err)
		}
	}
	f.exec(t, `UPDATE igloos SET status = 'error', quarantine_json = '{"reason": "x"}' WHERE id = $1`, id)
	refused("quarantined")
	// No base save point: the build never finished, and may lack its firewall.
	f.exec(t, `UPDATE igloos SET quarantine_json = '{}' WHERE id = $1`, id)
	if _, err := f.fake.DeleteSnapshot(ctx, proxmox.FakeNode, f.vmidOf(t, id), BaseSnapshot); err != nil {
		t.Fatal(err)
	}
	refused("half built")
}

// scannedMeanwhile is a Proxmox that has the template locked for its first two
// clones, as while iglu-hostd scans it.
type scannedMeanwhile struct {
	proxmox.API
	asked int
}

func (s *scannedMeanwhile) Clone(ctx context.Context, req proxmox.CloneRequest) (string, error) {
	if s.asked++; s.asked <= 2 {
		return "", errors.New("CT is locked (mounted)")
	}
	return s.API.Clone(ctx, req)
}

func TestAnIglooWaitsForATemplateThatIsBeingScanned(t *testing.T) {
	every := copyRetry
	copyRetry = 10 * time.Millisecond
	t.Cleanup(func() { copyRetry = every })
	f := newFixture(t, 20000, 20099)
	pve := &scannedMeanwhile{API: f.fake}
	f.pve = pve
	if id := f.built(t, &dialled{}); pve.asked != 3 {
		status, reason := f.statusOf(t, id)
		t.Errorf("asked %d times: %s (%s)", pve.asked, status, reason)
	}
}
