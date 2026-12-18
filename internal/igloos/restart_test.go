package igloos

import (
	"context"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/notify"
)

func TestSmallerResourcesWaitForARestartAndTheOwnerIsToldOnce(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	smaller := ents{"igloos.cores": "8", "igloos.memory_mb": "1024", "igloos.disk_gb": "50", "features.sudo": "true"}
	id, _, r := f.running(t, smaller)
	vmid := f.vmidOf(t, id)

	for range 2 {
		if err := r.Pass(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if ct, _ := f.fake.Container(vmid); ct.Config.Get("memory") != "2048" {
		t.Errorf("a running igloo's memory changed to %s before a restart", ct.Config.Get("memory"))
	}
	var notices int
	if err := f.pool.QueryRow(ctx, "SELECT count(*) FROM notifications WHERE kind = $1", notify.IglooRestartNeeded).Scan(&notices); err != nil || notices != 1 {
		t.Errorf("restart notices %d, %v", notices, err)
	}
	if got := f.fixes(t, id); len(got) != 3 || got[2] != "restart_needed" {
		t.Errorf("fixes %v", got)
	}

	if _, err := f.Restart(ctx, id.String(), audit.Event{Actor: audit.Actor{UserID: f.owner}}); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	if status, reason := f.statusOf(t, id); status != "running" {
		t.Fatalf("after the restart: %s (%s)", status, reason)
	}
	ct, _ := f.fake.Container(vmid)
	if ct.Config.Get("memory") != "1024" || ct.Config.Get("swap") != "512" || ct.Status != "running" {
		t.Errorf("memory %s, swap %s, %s after the restart", ct.Config.Get("memory"), ct.Config.Get("swap"), ct.Status)
	}
	if err := r.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	if got := f.fixes(t, id); len(got) != 3 {
		t.Errorf("fixes after the restart %v", got)
	}
}
