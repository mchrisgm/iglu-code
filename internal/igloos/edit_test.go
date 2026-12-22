package igloos

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/audit"
)

func TestEditSettingsStoresThemAndSaysWhatWaitsForARestart(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	d := &dialled{}
	id := f.built(t, d)
	by := audit.Event{Actor: audit.Actor{UserID: f.owner}}
	ig, err := f.Get(ctx, id.String())
	if err != nil {
		t.Fatal(err)
	}
	var settings map[string]json.RawMessage
	if err := json.Unmarshal(ig.SettingsJson, &settings); err != nil {
		t.Fatal(err)
	}
	with := func(changes map[string]string) map[string]json.RawMessage {
		out := map[string]json.RawMessage{}
		for k, v := range settings {
			out[k] = v
		}
		for k, v := range changes {
			out[k] = json.RawMessage(v)
		}
		return out
	}

	// Nothing changed: nothing stored, nothing audited.
	if _, restart, err := f.EditSettings(ctx, id.String(), by, with(nil), ""); err != nil || len(restart) != 0 {
		t.Fatalf("unchanged = %v, %v", restart, err)
	}
	if n := f.audits(t, "igloo.settings", audit.Success); n != 0 {
		t.Errorf("%d records for no change", n)
	}

	edited, restart, err := f.EditSettings(ctx, id.String(), by, with(map[string]string{"igloos.cores": "2", "igloos.disk_gb": "20"}), "")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(restart, []string{"igloos.cores", "igloos.disk_gb"}) || edited.Status != "running" {
		t.Errorf("restart %v, status %s", restart, edited.Status)
	}
	var stored map[string]any
	if err := json.Unmarshal(edited.SettingsJson, &stored); err != nil || stored["igloos.cores"] != 2.0 || stored["igloos.disk_gb"] != 20.0 {
		t.Fatalf("stored %v, %v", stored, err)
	}
	if n := f.audits(t, "igloo.settings", audit.Success); n != 1 {
		t.Errorf("%d igloo.settings records", n)
	}
	vmid := f.vmidOf(t, id)
	if c, _ := f.fake.Container(vmid); c.Config.Get("cores") != "1" {
		t.Errorf("cores changed while running: %s", c.Config.Get("cores"))
	}

	// A disk grows but never shrinks.
	if _, _, err := f.EditSettings(ctx, id.String(), by, with(map[string]string{"igloos.cores": "2", "igloos.disk_gb": "15"}), ""); refusal(err) != "disk_shrink" {
		t.Errorf("shrinking the disk = %v", err)
	}

	// The next start gives the container what the settings ask for.
	if _, err := f.Stop(ctx, id.String(), by); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	// Stopped, a change waits for the next start anyway: no restart to ask for.
	if _, restart, err := f.EditSettings(ctx, id.String(), by, with(map[string]string{"igloos.cores": "2", "igloos.disk_gb": "20", "igloos.memory_mb": "4096"}), ""); err != nil || len(restart) != 0 {
		t.Fatalf("stopped edit = %v, %v", restart, err)
	}
	if _, err := f.Start(ctx, id.String(), by); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	if status, reason := f.statusOf(t, id); status != "running" {
		t.Fatalf("after the start: %s (%s)", status, reason)
	}
	c, _ := f.fake.Container(vmid)
	if c.Config.Get("cores") != "2" || c.Config.Get("memory") != "4096" || c.Disks["rootfs"] != "20G" {
		t.Errorf("cores %s, memory %s, rootfs %s", c.Config.Get("cores"), c.Config.Get("memory"), c.Disks["rootfs"])
	}

	busy := f.igloo(t, "busy", "stopping", 20050, 0)
	var b *Busy
	if _, _, err := f.EditSettings(ctx, busy.String(), by, with(nil), ""); !errors.As(err, &b) || b.Status != "stopping" {
		t.Errorf("busy igloo = %v", err)
	}
	if _, _, err := f.EditSettings(ctx, "not-an-id", by, with(nil), ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("no igloo = %v", err)
	}
}

func TestDiskMBReadsTheSizeOfAProxmoxDiskEntry(t *testing.T) {
	for entry, want := range map[string]int64{
		"local-zfs:subvol-101-disk-0,size=10G": 10240, "local:vm-1-disk-0,size=512M": 512,
		"x,size=1T,ro=1": 1024 * 1024, "x,size=2048K": 2,
	} {
		if got, ok := diskMB(entry); !ok || got != want {
			t.Errorf("diskMB(%q) = %d, %v", entry, got, ok)
		}
	}
	for _, entry := range []string{"", "local:vm-1-disk-0", "x,size=10Q", "x,size=G"} {
		if _, ok := diskMB(entry); ok {
			t.Errorf("diskMB(%q) read a size", entry)
		}
	}
}
