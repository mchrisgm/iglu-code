//go:build idp

package idptest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/mchrisgm/iglu-code/internal/store/storetest"
)

// node is the real Proxmox VE that deploy/test-proxmox/node.sh made. The folder
// has its SSH key, its API's certificate authority and Iglu's API token.
type node string

// withKey sends an assistant's key with every request.
type withKey struct {
	http.RoundTripper
	key string
}

func (w withKey) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.Header.Set("Authorization", "Bearer "+w.key)
	return w.RoundTripper.RoundTrip(req)
}

func (n node) file(name string) string { return filepath.Join(string(n), name) }

func (n node) read(t *testing.T, name string) string {
	t.Helper()
	raw, err := os.ReadFile(n.file(name)) //nolint:gosec // G703: the folder that make test-proxmox made
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(raw))
}

// run runs a command as root on the node and gives what it printed.
func (n node) run(t *testing.T, command string) string {
	t.Helper()
	ssh := exec.CommandContext(t.Context(), "ssh", "-q", "-i", n.file("id"), "-p", "2022", "-o", "UserKnownHostsFile="+n.file("known_hosts"), "root@127.0.0.1", command) //nolint:gosec // G204: the test writes these commands
	out, err := ssh.CombinedOutput()
	if err != nil {
		t.Fatalf("on the node: %s: %v\n%s", command, err, out)
	}
	return strings.TrimSpace(string(out))
}

// TestIgluOnProxmox makes a template and an igloo on a real Proxmox VE, and
// takes the igloo through its life. `make test-proxmox` gives it the node.
func TestIgluOnProxmox(t *testing.T) {
	pve := node(os.Getenv("IGLU_TEST_NODE"))
	if pve == "" {
		t.Skip("IGLU_TEST_NODE names no folder of deploy/test-proxmox/node.sh")
	}
	iglu, provider := overTLS(t, "127.0.0.1:0", igluPlain), overTLS(t, authentikAt, authentikPlain)
	authorities := authoritiesFile(t, provider)
	newAuthentik(t, iglu.URL+"/auth/callback/oidc")
	database := storetest.NewEmptyDatabase(t)
	env := append(environment(t, database, iglu.URL, authorities),
		"PVE_URL=https://127.0.0.1:8006", "PVE_TOKEN_ID=iglu@pve!iglu", "IGLU_PVE_TOKEN_SECRET="+pve.read(t, "token"), "PVE_CA_BUNDLE="+pve.file("ca.pem"), "PVE_STORAGE=local-zfs",
		"IGLU_HOSTD_NODES=pve=127.0.0.1", "IGLU_HOSTD_CA="+pve.file("hostd/ca.crt"), "IGLU_HOSTD_CERT="+pve.file("hostd/iglu.crt"), "IGLU_HOSTD_KEY="+pve.file("hostd/iglu.key"),
		"IGLU_COLLAB_KEY="+os.Getenv("IGLU_COLLAB_KEY"), "IGLU_COLLAB_URL=http://127.0.0.1:8100")
	startIglu(t, env)
	admin := func(stdin string, args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "../../bin/iglu-admin", args...) //nolint:gosec // G204: the program that make built
		cmd.Env, cmd.Stdin = env, strings.NewReader(stdin)
		var problems bytes.Buffer
		cmd.Stderr = &problems
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("iglu-admin %s: %v\n%s", args[0], err, problems.String())
		}
		return string(out)
	}
	pool, err := pgxpool.New(t.Context(), database)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	step := func(name string, f func(t *testing.T)) {
		t.Helper()
		start := time.Now()
		if !t.Run(name, f) {
			t.FailNow() // the next steps build on this one
		}
		t.Logf("%s: %s", name, time.Since(start).Round(time.Second))
	}
	ada, ben := newBrowser(t, iglu, "ada"), newBrowser(t, iglu, "ben")

	step("Iglu reaches the node", func(t *testing.T) {
		ada.signIn()
		eventually(t, "every check passes", time.Minute, func() bool {
			status, _ := try(t, http.DefaultClient, http.MethodGet, igluPlain+"/readyz", nil, nil)
			return status == http.StatusOK
		})
		ada.api(http.MethodPatch, "/api/admin/settings", object{"changes": []object{{"key": "backup.storage", "value": "local"}}}, nil)
	})

	step("a template", func(t *testing.T) {
		pve.run(t, "cat >/root/iglu/internal-ca.pem <<'PEM'\n"+admin("", "internal-ca")+"PEM")
		out := pve.run(t, "cd /root/iglu && IGLU_URL=https://10.77.0.2:8788 AGENT=bin/iglu-agent CA=internal-ca.pem STORAGE=local-zfs scripts/build-template.sh base 1.0.0")
		made := regexp.MustCompile(`(?s)is container (\d+) \(build ([^)]+)\).*<<'KEY'\n(.*?)\nKEY`).FindStringSubmatch(out)
		if made == nil {
			t.Fatalf("build-template.sh printed\n%s", out)
		}
		manifest := filepath.Join(t.TempDir(), "manifest.json")
		if err := os.WriteFile(manifest, []byte(pve.run(t, "cat /root/iglu-templates/base-1.0.0/manifest.json")), 0o600); err != nil { //nolint:gosec // G703: the test made the folder
			t.Fatal(err)
		}
		admin(made[3], "template", "register", "--id", "base", "--version", "1.0.0", "--vmid", made[1], "--build-id", made[2], "--name", "Base", "--manifest", manifest)
	})

	var me struct{ ID string }
	ada.api(http.MethodGet, "/api/me", nil, &me)
	var igloo struct{ ID, Status, Status_detail, Error string }
	reaches := func(t *testing.T, status string, within time.Duration) {
		t.Helper()
		was, start := "", time.Now()
		defer func() {
			if t.Failed() {
				t.Log(pve.run(t, "pct list; tail -n 20 /var/log/pve/tasks/index; for id in $(pct list | awk '$2 == \"running\" { print $1 }'); do pct exec $id -- journalctl -b -u iglu-agent -n 40 --no-pager; done"))
			}
		}()
		eventually(t, "the igloo is "+status, within, func() bool {
			ada.api(http.MethodGet, "/api/igloos/"+igloo.ID, nil, &igloo)
			if now := igloo.Status + " " + igloo.Status_detail + igloo.Error; now != was {
				t.Logf("after %s: %s", time.Since(start).Round(time.Second), now)
				was = now
			}
			if igloo.Status == "error" && status != "error" {
				t.FailNow()
			}
			return igloo.Status == status
		})
	}
	var vmid, unguarded string
	inside := func(t *testing.T, command string) string { // as the igloo's owner, in its terminal
		t.Helper()
		return pve.run(t, fmt.Sprintf("pct exec %s -- su - dev -c '%s'", vmid, command))
	}

	create := func(name string) {
		t.Helper()
		ada.api(http.MethodPost, "/api/igloos", object{"name": name, "template_id": "base", "settings": object{"igloos.cores": 2, "igloos.memory_mb": 2048, "igloos.disk_gb": 20}}, &igloo)
	}
	step("an igloo", func(t *testing.T) {
		var group, policy struct{ ID string }
		ada.api(http.MethodPost, "/api/admin/groups", object{"name": "Testers", "owners": []string{me.ID}}, &group)
		ada.api(http.MethodPost, "/api/admin/groups/"+group.ID+"/members", object{"users": []string{me.ID}}, nil)
		ada.api(http.MethodPost, "/api/admin/policies", object{"name": "Testers", "kind": "grant", "fields": object{
			"igloos.max_igloos": 2, "igloos.max_running_igloos": 2, "igloos.cores": 2, "igloos.memory_mb": 2048, "igloos.disk_gb": 20, "igloos.allowed_templates": []string{"base"},
			"features.terminal": true, "features.snapshots": true, "features.reset": true, "saving.save_points_max": 5, "backup.schedule": "daily", "workspace.apps": []string{"vscode", "terminal"},
			"collab.collaboration": "pair", "collab.audience": "any_user", "network.network_mode": "allowlist", // without a network no shared editor
			"ai.mcp": "full", "features.file_download": "on",
		}}, &policy)
		ada.api(http.MethodPost, "/api/admin/groups/"+group.ID+"/policies", object{"policy": policy.ID}, nil)

		create("unguarded")
		reaches(t, "error", 5*time.Minute)
		if !strings.Contains(igloo.Error, "the firewall of this igloo has no effect") {
			t.Fatal("not because the cluster's firewall is off")
		}
		unguarded = igloo.ID
		ada.api(http.MethodDelete, "/api/igloos/"+unguarded+"?confirm=unguarded", nil, nil)
		pve.run(t, "pvesh set /cluster/firewall/options --enable 1")

		create("first")
		reaches(t, "running", 5*time.Minute)
		if err := pool.QueryRow(t.Context(), `SELECT vmid::text FROM igloos WHERE id = $1`, igloo.ID).Scan(&vmid); err != nil {
			t.Fatal(err)
		}
		if start := time.Now(); inside(t, "id -un") != "dev" || time.Since(start) > 5*time.Second {
			t.Errorf("a login took %s", time.Since(start))
		}
	})

	step("its editor opens", func(t *testing.T) {
		status, page := try(t, ada.Client, http.MethodGet, iglu.URL+"/api/igloos/"+igloo.ID+"/open?app=vscode", nil, nil)
		if status != http.StatusOK || !bytes.Contains(page, []byte("code-server")) {
			t.Errorf("code-server = %d %.600s", status, page)
		}
	})

	step("two people edit one file", func(t *testing.T) {
		ben.signIn()
		var he, invited struct {
			ID      string
			Session struct{ ID string }
		}
		ben.api(http.MethodGet, "/api/me", nil, &he)
		inside(t, "echo from Ada >work/together.txt")
		ada.api(http.MethodPost, "/api/igloos/"+igloo.ID+"/collab-sessions", object{"user_ids": []string{he.ID}, "role": "pair", "minutes": 60}, &invited)
		ben.api(http.MethodPost, "/api/collab-sessions/"+invited.Session.ID+"/join", nil, nil)
		at, err := url.Parse(iglu.URL)
		if err != nil {
			t.Fatal(err)
		}
		told, err := json.Marshal(object{"address": iglu.URL, "igloo": igloo.ID, "screen": pve.file("screen.png"), "cookies": object{"ada": ada.Jar.Cookies(at), "ben": ben.Jar.Cookies(at)}})
		if err != nil {
			t.Fatal(err)
		}
		editors := exec.CommandContext(t.Context(), "node", "together.mjs")
		editors.Stdin = bytes.NewReader(told)
		if out, err := editors.CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s\n%s", err, out, pve.run(t, "pct exec "+vmid+" -- journalctl -b -n 80 --no-pager"))
		}
		if got := inside(t, "cat work/together.txt"); got != "from Ada\nand from Ben" {
			t.Errorf("the file says %q", got)
		}
		ada.api(http.MethodPost, "/api/collab-sessions/"+invited.Session.ID+"/end", nil, nil)
	})

	step("an assistant codes in it", func(t *testing.T) {
		var made struct{ Key string }
		ada.api(http.MethodPost, "/api/me/assistant-keys", object{"name": "Test", "rights": []string{"mcp", "mcp:work"}, "days": 1}, &made)
		client := *iglu.Client()
		client.Transport = withKey{client.Transport, made.Key}
		assistant, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(t.Context(), &mcp.StreamableClientTransport{Endpoint: iglu.URL + "/mcp", HTTPClient: &client}, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = assistant.Close() }()
		type answer struct {
			Command, Output, Result string
			Running                 bool
		}
		use := func(tool string, args object) (out answer) {
			t.Helper()
			args["igloo"] = "first"
			res, err := assistant.CallTool(t.Context(), &mcp.CallToolParams{Name: tool, Arguments: args})
			if err != nil {
				t.Fatalf("%s: %v", tool, err)
			}
			said, _ := res.Content[0].(*mcp.TextContent)
			if res.IsError || json.Unmarshal([]byte(said.Text), &out) != nil {
				t.Fatalf("%s = %s", tool, said.Text)
			}
			return out
		}
		use("write_file", object{"path": "hello.sh", "content": "echo \"$(id -un) in $PWD\"\n"})
		if got := use("run_command", object{"command": "bash hello.sh"}); got.Result != "succeeded" || !strings.Contains(got.Output, "dev in /home/dev/work") {
			t.Errorf("ran %+v", got)
		}
		if got := inside(t, "stat -c %U:%a work/hello.sh"); got != "dev:644" {
			t.Errorf("its file is %s", got)
		}
		server := use("run_command", object{"command": "sleep 4711", "wait_seconds": 0})
		if !server.Running {
			t.Errorf("a server %+v", server)
		}
		if got := use("stop_command", object{"command": server.Command}); got.Running || got.Result != "cancelled" {
			t.Errorf("stopped %+v", got)
		}
		if got := inside(t, "pgrep -fx \"sleep 4711\" || echo gone"); got != "gone" {
			t.Errorf("the server still runs as %s", got)
		}
	})

	step("back to a save point", func(t *testing.T) {
		inside(t, "echo before >work/note")
		ada.api(http.MethodPost, "/api/igloos/"+igloo.ID+"/snapshot", object{}, nil)
		reaches(t, "running", time.Minute)
		inside(t, "echo after >work/note")
		var list struct{ Save_points []struct{ Name string } }
		ada.api(http.MethodGet, "/api/igloos/"+igloo.ID+"/save-points", nil, &list)
		if len(list.Save_points) != 2 { // base and this one
			t.Fatalf("save points %+v", list.Save_points)
		}
		ada.api(http.MethodPost, "/api/igloos/"+igloo.ID+"/restore", object{"name": list.Save_points[1].Name, "confirm": true}, &igloo)
		reaches(t, "running", 3*time.Minute)
		if got := inside(t, "cat work/note"); got != "before" {
			t.Errorf("the note says %q", got)
		}
	})

	step("stopped and started", func(t *testing.T) {
		ada.api(http.MethodPost, "/api/igloos/"+igloo.ID+"/stop", nil, &igloo)
		reaches(t, "stopped", 2*time.Minute)
		ada.api(http.MethodPost, "/api/igloos/"+igloo.ID+"/start", nil, &igloo)
		reaches(t, "running", 3*time.Minute)
	})

	step("its network is closed", func(t *testing.T) {
		// The node's SSH and API answer, so a refusal is the firewall's.
		t.Log("\n" + pve.run(t, "/root/iglu/scripts/verify-network.sh "+vmid+" 10.77.0.2 10.77.0.1:22 10.77.0.1:8006 10.0.2.15:8006"))
	})

	step("back from a backup", func(t *testing.T) {
		eventually(t, "the node has a job for the igloo", 11*time.Minute, func() bool { // Iglu looks every ten
			return strings.Contains(pve.run(t, "pvesh get /cluster/backup --output-format json"), vmid)
		})
		inside(t, "echo saved >work/note")
		pve.run(t, "vzdump "+vmid+" --storage local --mode snapshot --exclude-path /var/lib/iglu --exclude-path /run/iglu") // as the job does at night
		inside(t, "echo lost >work/note")
		var list struct{ Backups []struct{ Volid string } }
		ada.api(http.MethodGet, "/api/igloos/"+igloo.ID+"/backups", nil, &list)
		if len(list.Backups) != 1 {
			t.Fatalf("backups %+v", list.Backups)
		}
		ada.api(http.MethodPost, "/api/igloos/"+igloo.ID+"/backups/restore", object{"volid": list.Backups[0].Volid, "confirm": true}, &igloo)
		reaches(t, "running", 5*time.Minute)
		if got := inside(t, "cat work/note"); got != "saved" {
			t.Errorf("the note says %q", got)
		}
	})

	step("deleted", func(t *testing.T) {
		ada.api(http.MethodDelete, "/api/igloos/"+igloo.ID+"?confirm=first", nil, nil)
		eventually(t, "both igloos are gone", 2*time.Minute, func() bool {
			return ada.status(http.MethodGet, "/api/igloos/"+igloo.ID, nil) == http.StatusNotFound && ada.status(http.MethodGet, "/api/igloos/"+unguarded, nil) == http.StatusNotFound
		})
		// Beside the template there may be a restore drill, which Iglu starts by itself.
		if left := pve.run(t, "pct list"); strings.Contains(left, "iglu-first") || strings.Contains(left, "iglu-unguarded") {
			t.Errorf("a container is still there:\n%s", left)
		}
	})
}
