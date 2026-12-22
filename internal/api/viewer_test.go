package api

import (
	"bytes"
	"encoding/base64"
	"net/http"
	"net/netip"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/datasources"
	"github.com/mchrisgm/iglu-code/internal/hostapi"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/keyring"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
)

func TestSecurityReadsAQuarantinedIglooThroughTheViewerAndEachFileIsAudited(t *testing.T) {
	s, pool := authServer(t)
	ctx := t.Context()
	harry := signIn(t, s, "microsoft", "harry") // security: forensics.export
	jane := signIn(t, s, "microsoft", "jane")   // helpdesk: no viewer
	signIn(t, s, "microsoft", "bob")
	keys, err := keyring.Parse("test:" + base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	s.igloos = igloos.New(pool, proxmox.NewFake(9000), s.audit, keys, 20000, 29999)
	s.igloos.Dial = func(netip.AddrPort, string, string) igloos.Agent { return agentapi.Fake{} }
	var id string
	if err := pool.QueryRow(ctx, `INSERT INTO igloos (owner_id, name, status, ip)
		SELECT id, 'bobs', 'running', '10.77.0.9' FROM users WHERE display_name = 'Bob Brown' RETURNING id::text`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	sealed, err := keys.Seal([]byte("control"), []byte("igloos.agent_control_sealed:"+id))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "UPDATE igloos SET agent_control_sealed = $2 WHERE id = $1", id, sealed); err != nil {
		t.Fatal(err)
	}
	base := "/api/admin/igloos/" + id

	if rec := call(s, http.MethodGet, base+"/files", harry); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "not_quarantined") {
		t.Errorf("a running igloo = %d %s", rec.Code, rec.Body)
	}
	if _, err := pool.Exec(ctx, "UPDATE igloos SET status = 'quarantined' WHERE id = $1", id); err != nil {
		t.Fatal(err)
	}
	if rec := call(s, http.MethodGet, base+"/files", jane); rec.Code != http.StatusForbidden {
		t.Errorf("helpdesk = %d", rec.Code)
	}
	home := decode[IglooFolder](t, call(s, http.MethodGet, base+"/files", harry))
	if home.Path != "." || len(home.Entries) != 2 || home.Entries[1].Kind != "dir" {
		t.Errorf("home %+v", home)
	}
	f := decode[IglooFile](t, call(s, http.MethodGet, base+"/file?path=.bash_history", harry))
	if !strings.Contains(f.Text, "paste.example") {
		t.Errorf("file %+v", f)
	}
	if rec := call(s, http.MethodGet, base+"/file?path=nothing", harry); rec.Code != http.StatusNotFound {
		t.Errorf("missing = %d", rec.Code)
	}
	var n int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM audit_events WHERE action = 'igloo.file_view' AND target_id = $1 AND details_json::text LIKE '%bash_history%'", id).Scan(&n); err != nil || n != 1 {
		t.Errorf("%d igloo.file_view records, %v", n, err)
	}
	// Drives are refused unless the owner's policy allows them (§8.5).
	for _, p := range []string{"/files?path=@drives", "/file?path=@drives/research/q3.csv"} {
		if rec := call(s, http.MethodGet, base+p, harry); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "drives") {
			t.Errorf("%s without the policy = %d %s", p, rec.Code, rec.Body)
		}
	}
	if _, err := pool.Exec(ctx, `WITH p AS (INSERT INTO policies (name, kind, fields) VALUES ('Drive downloads', 'grant',
		'{"data.download_from_drives": true}') RETURNING id)
		INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, p WHERE g.name = 'Everyone'`); err != nil {
		t.Fatal(err)
	}
	if rec := call(s, http.MethodGet, base+"/file?path=@drives/research/q3.csv", harry); rec.Code == http.StatusBadRequest {
		t.Errorf("a drive's file with the policy = %d %s", rec.Code, rec.Body)
	}
	// Without an answering agent (a quarantine that stopped it) the viewer says why.
	if _, err := pool.Exec(ctx, "UPDATE igloos SET ip = NULL WHERE id = $1", id); err != nil {
		t.Fatal(err)
	}
	if rec := call(s, http.MethodGet, base+"/files", harry); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "unreachable") {
		t.Errorf("no agent = %d %s", rec.Code, rec.Body)
	}
	// With iglu-hostd on its node, a stopped igloo's disk is read instead.
	s.igloos.Drives = &datasources.Drives{Hosts: hostapi.NewFake().Hosts()}
	if _, err := pool.Exec(ctx, "UPDATE igloos SET vmid = 20001, node = $2 WHERE id = $1", id, proxmox.FakeNode); err != nil {
		t.Fatal(err)
	}
	stopped := decode[IglooFile](t, call(s, http.MethodGet, base+"/file?path=.bash_history", harry))
	if !strings.Contains(stopped.Text, "stopped disk") {
		t.Errorf("from the disk %+v", stopped)
	}
}
