package igloos

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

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

// An edit that makes a running igloo bigger takes the new size at once, so it
// needs the room a start would (spec §5.8, §12.9); a disk needs it always.
func TestAnEditGrowsAnIglooOnlyWhereThereIsRoom(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t, 20000, 20099)
	id := f.igloo(t, "risk", "running", 20001, 0)
	sized := func(cores, disk int) map[string]json.RawMessage {
		return map[string]json.RawMessage{"igloos.cores": json.RawMessage(strconv.Itoa(cores)),
			"igloos.memory_mb": json.RawMessage(`1024`), "igloos.disk_gb": json.RawMessage(strconv.Itoa(disk))}
	}
	fresh := func(status string) {
		t.Helper()
		f.exec(t, `UPDATE igloos SET status = $2, node = 'pve1', settings_json = '{"igloos.cores": 1, "igloos.memory_mb": 1024, "igloos.disk_gb": 10}' WHERE id = $1`, id, status)
	}
	by := audit.Event{Actor: audit.Actor{UserID: f.owner}}
	edit := func(status string, cores, disk int) (string, string) {
		t.Helper()
		fresh(status)
		_, _, err := f.EditSettings(ctx, id.String(), by, sized(cores, disk), "")
		if no := (*Refusal)(nil); errors.As(err, &no) {
			return no.Code, no.Message
		} else if err != nil {
			t.Fatal(err)
		}
		return "", ""
	}

	// The team's pool: 1 core and 10 GB, both taken by this igloo.
	var team pgtype.UUID
	if err := f.pool.QueryRow(ctx, `WITH g AS (INSERT INTO groups (name) VALUES ('Technology') RETURNING id), i AS (UPDATE igloos SET billing_group_id = (SELECT id FROM g))
		INSERT INTO group_quotas (group_id, running_cores, total_disk_gb) SELECT id, 1, 10 FROM g RETURNING group_id`).Scan(&team); err != nil {
		t.Fatal(err)
	}
	if code, why := edit("running", 16, 10); code != "no_capacity" || !strings.Contains(why, "Technology is using 1 of 1 cores") {
		t.Errorf("16 cores of a pool of 1 = %q %q", code, why)
	}
	for _, status := range []string{"running", "stopped"} {
		if code, why := edit(status, 1, 400); code != "no_capacity" || !strings.Contains(why, "Technology is using 10 of 10 GB of disk") {
			t.Errorf("%s, 400 GB of a pool of 10 = %q %q", status, code, why)
		}
	}
	if code, why := edit("stopped", 16, 10); code != "" {
		t.Errorf("a stopped igloo asks at its next start, but %q %q", code, why)
	}
	f.exec(t, `UPDATE group_quotas SET running_cores = 4, total_disk_gb = 20`)
	if code, why := edit("running", 4, 20); code != "" {
		t.Errorf("exactly the pool = %q %q", code, why)
	}

	// The cluster: two nodes of 4 cores, of which igloos may take 12 each; what
	// it grows by must fit on its own.
	f.exec(t, `DELETE FROM group_quotas`)
	f.exec(t, `INSERT INTO capacity_nodes (node, online, cores, memory_mb, storage_gb, storage_used_gb, sampled_at, last_seen)
		VALUES ('pve1', true, 4, 65536, 100, 0, now(), now()), ('pve2', true, 4, 65536, 100, 0, now(), now())`)
	if code, why := edit("running", 13, 10); code != "no_capacity" || !strings.Contains(why, "no room for 12 more cores") {
		t.Errorf("13 cores on a node of 12 = %q %q", code, why)
	}
	if code, why := edit("stopped", 1, 180); code != "no_capacity" || !strings.Contains(why, "10 of 170 GB of disk") {
		t.Errorf("180 GB of 170 = %q %q", code, why)
	}
	if code, why := edit("running", 12, 170); code != "" {
		t.Errorf("exactly the node and the disk ceiling = %q %q", code, why)
	}
	f.exec(t, `UPDATE igloos SET practice = true, practice_tutorial = 'first-igloo'`)
	if code, _ := edit("running", 9, 10); code != "practice_full" {
		t.Errorf("9 cores of a practice pool of 8 = %q", code)
	}
}
