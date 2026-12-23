package atrest_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/atrest"
	"github.com/mchrisgm/iglu-code/internal/hostapi"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
)

// now is the real time, because the simulated nodes date their reports with it.
var now = time.Now().UTC().Truncate(time.Second)

// values stands in for the settings.
type values map[string]any

func (v values) Decode(key string, into any) error {
	raw, err := json.Marshal(v[key])
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, into)
}

func service(t *testing.T, config values) (*atrest.Service, *pgxpool.Pool) {
	t.Helper()
	pool, err := store.Open(t.Context(), storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := store.Prepare(t.Context(), pool); err != nil {
		t.Fatal(err)
	}
	s := atrest.New(pool, config.Decode)
	s.Now = func() time.Time { return now }
	return s, pool
}

func node(t *testing.T, pool *pgxpool.Pool, name string, storages ...string) {
	t.Helper()
	at := pgtype.Timestamptz{Time: now, Valid: true}
	if err := store.New(pool).UpsertCapacityNode(t.Context(), store.UpsertCapacityNodeParams{Node: name, Online: true, Cores: 16, MemoryMb: 64 << 10,
		SampledAt: at, StorageIds: storages, SharedStorageIds: []string{}, TemplateVmids: []int32{}}); err != nil {
		t.Fatal(err)
	}
}

func report(name string, at time.Time, storages ...string) hostapi.EncryptionReport {
	r := hostapi.EncryptionReport{Version: 1, Node: name, CheckedAt: at}
	for _, id := range storages {
		id, open := strings.CutPrefix(id, "open:")
		e := hostapi.Encryption{Encrypted: true, Cipher: "aes-256-gcm", KeysLoaded: true, Detail: "ZFS dataset rpool/" + id}
		if open {
			e = hostapi.Encryption{Detail: "ZFS dataset rpool/" + id + " is not encrypted"}
		}
		r.Storages = append(r.Storages, hostapi.EncryptedStorage{ID: id, Type: "zfspool", Encryption: e})
	}
	return r
}

func imported(t *testing.T, s *atrest.Service, r hostapi.EncryptionReport) {
	t.Helper()
	if err := s.Import(t.Context(), r); err != nil {
		t.Fatal(err)
	}
}

func folders(s *atrest.Service, f ...atrest.Folder) {
	s.Folders = func(atrest.Decode) ([]atrest.Folder, error) { return f, nil }
}

// states is each item as "what@where: state", but for the connection to the
// test database, which is on this machine and always counts as encrypted.
func states(st atrest.Status) []string {
	var out []string
	for _, i := range st.Items {
		if i.Kind != atrest.Database {
			out = append(out, i.Kind+" "+i.Name+"@"+i.Where+": "+i.State)
		}
	}
	return out
}

func status(t *testing.T, s *atrest.Service) atrest.Status {
	t.Helper()
	st, err := s.Status(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func TestStatusOfTheStorageIgloosUse(t *testing.T) {
	s, pool := service(t, values{"cluster.pve_storage": "igloos", "backup.storage": "backups"})
	node(t, pool, "pve1", "igloos", "backups", "local")
	node(t, pool, "pve2", "igloos", "backups")
	node(t, pool, "pve3", "local") // takes no igloos

	st := status(t, s)
	want := []string{"igloo_storage igloos@pve1: unchecked", "igloo_storage igloos@pve2: unchecked",
		"backup_storage backups@pve1: unchecked", "backup_storage backups@pve2: unchecked"}
	if got := states(st); !slices.Equal(got, want) || st.Encrypted || st.CheckedAt != nil || st.Required {
		t.Fatalf("before any check: %q %+v", got, st)
	}
	if len(st.Problems) != 2 || !strings.Contains(st.Problems[0], "igloos") || !strings.Contains(st.Problems[1], "backups") {
		t.Errorf("problems %q", st.Problems)
	}

	imported(t, s, report("pve1", now.Add(-time.Hour), "igloos", "backups"))
	imported(t, s, report("pve2", now.Add(-8*24*time.Hour), "igloos", "open:backups"))
	st = status(t, s)
	want = []string{"igloo_storage igloos@pve1: encrypted", "igloo_storage igloos@pve2: stale",
		"backup_storage backups@pve1: encrypted", "backup_storage backups@pve2: unencrypted"}
	// Placement keeps igloos off pve2. Nothing keeps its backups off it.
	if got := states(st); !slices.Equal(got, want) || st.Encrypted || len(st.Problems) != 1 || !strings.Contains(st.Problems[0], "backups was not found encrypted on pve2") {
		t.Errorf("one node checked: %q, problems %q", got, st.Problems)
	}
	if st.CheckedAt == nil || !st.CheckedAt.Equal(now.Add(-time.Hour)) || st.Items[0].Cipher != "aes-256-gcm" || !st.Items[0].KeysLoaded {
		t.Errorf("the last check: %+v", st)
	}

	imported(t, s, report("pve2", now, "igloos", "backups"))
	if st = status(t, s); !st.Encrypted {
		t.Errorf("all encrypted: %q", states(st))
	}
	// A report that took its time does not undo a newer one.
	imported(t, s, report("pve2", now.Add(-time.Minute), "open:igloos"))
	if st = status(t, s); !st.Encrypted {
		t.Errorf("after an older report: %q", states(st))
	}
}

// Iglu knows its own folders again by what it wrote into them, whatever the
// host calls them.
func TestStatusOfIglusOwnFolders(t *testing.T) {
	s, _ := service(t, values{})
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "none"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	folders(s, atrest.Folder{Name: "Download staging", Path: dir}, atrest.Folder{Name: "Forensic bundles", Path: filepath.Join(dir, "none")})
	st := status(t, s)
	if got, want := states(st), []string{"igloo_storage @: unchecked", "folder Download staging@" + dir + ": unchecked", "folder Forensic bundles@" + dir + "/none: unchecked"}; !slices.Equal(got, want) {
		t.Fatalf("got %q", got)
	}
	if len(st.Problems) != 2 {
		t.Errorf("problems %q", st.Problems)
	}
	raw, err := os.ReadFile(filepath.Join(dir, ".iglu-volume")) //nolint:gosec // the test's own folder
	marker := strings.TrimSpace(string(raw))
	if err != nil || len(marker) != 32 {
		t.Fatalf("marker %q, %v", raw, err)
	}
	on := func(host, path string, at time.Time, encrypted bool) hostapi.EncryptionReport {
		return hostapi.EncryptionReport{Version: 1, Node: host, CheckedAt: at, Paths: []hostapi.EncryptedPath{{Path: path, Marker: marker,
			Encryption: hostapi.Encryption{Encrypted: encrypted, KeysLoaded: encrypted, Detail: "LUKS device iglu"}}}}
	}
	imported(t, s, on("iglu", "/host/iglu/downloads", now.Add(-time.Hour), true))
	if st = status(t, s); st.Items[1].State != "encrypted" || st.Items[1].Detail != "LUKS device iglu" {
		t.Errorf("checked from the host: %q", states(st))
	}
	// Copied to another machine, marker and all: the newest check counts.
	imported(t, s, on("iglu2", "/var/lib/iglu/downloads", now, false))
	if st = status(t, s); st.Items[1].State != "unencrypted" {
		t.Errorf("moved to an open disk: %q", states(st))
	}
}

// A folder checked that is not Iglu's, such as the database's, is listed but
// decides nothing; the drive folder of a node does count.
func TestStatusListsOtherCheckedFolders(t *testing.T) {
	s, pool := service(t, values{"cluster.pve_storage": "igloos"})
	node(t, pool, "pve1", "igloos")
	r := report("pve1", now, "igloos")
	r.Paths = []hostapi.EncryptedPath{{Path: "/var/lib/postgresql"}, {Path: hostapi.DrivesRoot, Encryption: hostapi.Encryption{Encrypted: true}}}
	imported(t, s, r)
	st := status(t, s)
	if !slices.ContainsFunc(st.Items, func(i atrest.Item) bool { return i.Kind == atrest.Database && i.State == atrest.Encrypted }) {
		t.Errorf("no database connection in %+v", st.Items)
	}
	want := []string{"igloo_storage igloos@pve1: encrypted", "drives " + hostapi.DrivesRoot + "@pve1: encrypted", "other /var/lib/postgresql@pve1: unencrypted"}
	if got := states(st); !slices.Equal(got, want) || !st.Encrypted {
		t.Errorf("got %q, all encrypted %v", got, st.Encrypted)
	}
	r.Paths[1].Encrypted = false
	imported(t, s, r)
	if st = status(t, s); st.Encrypted || len(st.Problems) != 0 {
		t.Errorf("an open drive folder: %q, problems %q", states(st), st.Problems)
	}
}

func TestStatusOfTheDatabaseConnection(t *testing.T) {
	for url, want := range map[string]string{
		"postgres://iglu:x@127.0.0.1:5432/iglu?sslmode=disable":        "encrypted",
		"postgres://iglu:x@localhost:5432/iglu?sslmode=disable":        "encrypted",
		"postgres://iglu:x@/iglu?host=/var/run/postgresql":             "encrypted",
		"postgres://iglu:x@db.example:5432/iglu?sslmode=verify-full":   "encrypted",
		"postgres://iglu:x@db.example:5432/iglu?sslmode=disable":       "unencrypted",
		"postgres://iglu:x@db.example:5432/iglu?sslmode=prefer":        "unencrypted",
		"postgres://iglu:x@db.example:5432/iglu?sslmode=require":       "unencrypted",
		"postgres://iglu:x@127.0.0.1,db2.example/iglu?sslmode=disable": "unencrypted",
	} {
		cfg, err := pgxpool.ParseConfig(url)
		if err != nil {
			t.Fatal(err)
		}
		if got := atrest.Connection(cfg.ConnConfig); got.State != want || got.Detail == "" {
			t.Errorf("%s: %+v, want %s", url, got, want)
		}
	}
}

// Archives and exports are written by whichever node the igloo was on, so
// their storages count as the backups' does (spec §12.8, §18, §25.3).
func TestTheArchiveAndExportStoragesMustBeEncryptedOnEveryNode(t *testing.T) {
	for key, kind := range map[string]string{"saving.archive_storage": "archive", "igloos.export_storage": "export"} {
		config := values{"cluster.pve_storage": "igloos", key: "cold", "storage.require_encrypted": true}
		s, pool := service(t, config)
		s.Hosts = hostapi.NewFake().Hosts()
		node(t, pool, "pve1", "igloos", "cold")
		node(t, pool, "pve2", "igloos", "cold")
		if failed, err := s.Check(t.Context()); err != nil || len(failed) != 0 {
			t.Fatal(failed, err)
		}
		if got := states(status(t, s)); !slices.Contains(got, kind+"_storage cold@pve1: encrypted") || !slices.Contains(got, kind+"_storage cold@pve2: encrypted") {
			t.Fatalf("the nodes were not asked about it: %q", got)
		}
		imported(t, s, report("pve2", now.Add(4*time.Minute), "igloos", "open:cold")) // after the node's own, however slow the tests are
		if st := status(t, s); len(st.Problems) != 1 || !strings.Contains(st.Problems[0], "the "+kind+" storage cold was not found encrypted on pve2") {
			t.Errorf("problems %q", st.Problems)
		}
		config[key] = ""
		if st := status(t, s); len(st.Problems) != 0 {
			t.Errorf("%s is empty, yet %q", key, st.Problems)
		}
		if stops, err := s.Stops(t.Context(), map[string]json.RawMessage{key: json.RawMessage(`"cold"`)}); err != nil || len(stops) != 1 {
			t.Errorf("naming an open storage: %q %v", stops, err)
		}
	}
}

func TestAskingEveryNode(t *testing.T) {
	s, pool := service(t, values{"cluster.pve_storage": "igloos", "backup.storage": "backups"})
	for _, n := range []string{"pve1", "pve2", "pve3"} {
		node(t, pool, n, "igloos", "backups")
	}
	node(t, pool, "pve4", "igloos")
	fake := hostapi.NewFake()
	s.Hosts = func(n string) (hostapi.Host, error) {
		switch n {
		case "pve2":
			return nil, hostapi.ErrNoHelper
		case "pve3":
			return broken{}, nil
		}
		return fake.Hosts()(n)
	}
	failed, err := s.Check(t.Context())
	if err != nil || len(failed) != 1 || !strings.Contains(failed["pve3"], "no answer") {
		t.Fatalf("failed %v, %v", failed, err)
	}
	got := states(status(t, s))
	want := []string{"igloo_storage igloos@pve1: encrypted", "igloo_storage igloos@pve2: unchecked", "igloo_storage igloos@pve3: unchecked", "igloo_storage igloos@pve4: encrypted",
		"backup_storage backups@pve1: encrypted", "backup_storage backups@pve2: unchecked", "backup_storage backups@pve3: unchecked",
		"drives " + hostapi.DrivesRoot + "@pve1: encrypted", "drives " + hostapi.DrivesRoot + "@pve4: encrypted"}
	if !slices.Equal(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}

type broken struct{ hostapi.Host }

func (broken) CheckEncryption(context.Context, hostapi.EncryptionCheck) (hostapi.EncryptionReport, error) {
	return hostapi.EncryptionReport{}, errors.New("no answer")
}

func TestReportsThatCannotBeUsed(t *testing.T) {
	s, _ := service(t, values{})
	s.Now = func() time.Time { return time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC) }
	good := `{"version":1,"node":"pve1","checked_at":"2026-12-23T11:59:00Z","storages":[],"paths":[]}`
	if _, err := s.Parse(strings.NewReader(good)); err != nil {
		t.Errorf("a good report: %v", err)
	}
	for name, text := range map[string]string{
		"not JSON":          `hello`,
		"another version":   strings.Replace(good, `"version":1`, `"version":2`, 1),
		"no host":           strings.Replace(good, `pve1`, ``, 1),
		"a strange host":    strings.Replace(good, `pve1`, `pve1 or 2`, 1),
		"from the future":   strings.Replace(good, `11:59`, `12:06`, 1),
		"no time":           strings.Replace(good, `"checked_at":"2026-12-23T11:59:00Z",`, ``, 1),
		"a bad storage":     strings.Replace(good, `"storages":[]`, `"storages":[{"id":"a b"}]`, 1),
		"a relative folder": strings.Replace(good, `"paths":[]`, `"paths":[{"path":"srv"}]`, 1),
		"a bad marker":      strings.Replace(good, `"paths":[]`, `"paths":[{"path":"/srv","marker":"<b>"}]`, 1),
		"a long detail":     strings.Replace(good, `"paths":[]`, `"paths":[{"path":"/srv","detail":"`+strings.Repeat("x", 1001)+`"}]`, 1),
		"too many folders":  strings.Replace(good, `"paths":[]`, `"paths":[`+strings.Repeat(`{"path":"/srv"},`, 20)+`{"path":"/srv"}]`, 1),
		"two reports":       good + good,
	} {
		if _, err := s.Parse(strings.NewReader(text)); err == nil {
			t.Errorf("%s was taken", name)
		}
	}
}

// While encryption is required, Iglu starts only when what it keeps is
// encrypted (spec §31). It asks the nodes again before it refuses.
func TestStartingWhileEncryptionIsRequired(t *testing.T) {
	config := values{"cluster.pve_storage": "igloos"}
	s, pool := service(t, config)
	node(t, pool, "pve1", "igloos")
	fake := hostapi.NewFake()
	fake.Unencrypted = []string{"igloos"}
	if err := s.MayStart(t.Context()); err != nil {
		t.Errorf("not required: %v", err)
	}
	config["storage.require_encrypted"] = true
	if err := s.MayStart(t.Context()); err == nil || !strings.Contains(err.Error(), "igloo storage igloos") || !strings.Contains(err.Error(), "import-check") {
		t.Errorf("never checked: %v", err)
	}
	s.Hosts = fake.Hosts()
	if err := s.MayStart(t.Context()); err == nil {
		t.Error("Iglu started on an open storage")
	}
	fake.Unencrypted = nil
	if err := s.MayStart(t.Context()); err != nil {
		t.Errorf("encrypted since: %v", err)
	}
	dir := t.TempDir()
	folders(s, atrest.Folder{Name: "Download staging", Path: dir})
	if err := s.MayStart(t.Context()); err == nil || !strings.Contains(err.Error(), dir) {
		t.Errorf("an unchecked folder: %v", err)
	}
}

// A node that is off makes no backups, so it does not hold Iglu up. One that
// is on and was not checked does.
func TestBackupsOfEveryNode(t *testing.T) {
	s, pool := service(t, values{"backup.storage": "backups"})
	node(t, pool, "pve1", "backups")
	node(t, pool, "pve2", "backups")
	imported(t, s, report("pve1", now, "backups"))
	if st := status(t, s); len(st.Problems) != 1 || !strings.Contains(st.Problems[0], "pve2") {
		t.Errorf("an unchecked node: %q", st.Problems)
	}
	if _, err := pool.Exec(t.Context(), `UPDATE capacity_nodes SET online = false WHERE node = 'pve2'`); err != nil {
		t.Fatal(err)
	}
	if st := status(t, s); len(st.Problems) != 0 {
		t.Errorf("a node that is off: %q", st.Problems)
	}
	imported(t, s, report("pve2", now, "open:backups"))
	if st := status(t, s); len(st.Problems) != 1 {
		t.Errorf("a node that is off, found open: %q", st.Problems)
	}
}

// Placement asks which nodes may take an igloo (spec §18).
func TestNodesWithEncryptedStorage(t *testing.T) {
	config := values{}
	s, pool := service(t, config)
	imported(t, s, report("pve1", now, "igloos"))
	imported(t, s, report("pve2", now, "open:igloos"))
	imported(t, s, report("pve3", now.Add(-8*24*time.Hour), "igloos"))
	if required, nodes, err := s.Nodes(t.Context(), store.New(pool), "igloos"); required || nodes != nil || err != nil {
		t.Errorf("not required = %v %v %v", required, nodes, err)
	}
	config["storage.require_encrypted"] = true
	if required, nodes, err := s.Nodes(t.Context(), store.New(pool), "igloos"); !required || !slices.Equal(nodes, []string{"pve1"}) || err != nil {
		t.Errorf("required = %v %v %v", required, nodes, err)
	}
	s.Storage = "igloos" // what mock mode calls it, with no setting
	if _, nodes, _ := s.Nodes(t.Context(), store.New(pool), ""); !slices.Equal(nodes, []string{"pve1"}) {
		t.Errorf("without a storage set = %v", nodes)
	}
}

// The check repeats on its schedule, and a node that was off is asked again
// before that.
func TestCheckingOnSchedule(t *testing.T) {
	s, pool := service(t, values{"cluster.pve_storage": "igloos", "storage.check_every_hours": 24})
	node(t, pool, "pve1", "igloos")
	asked, up := 0, false
	fake := hostapi.NewFake()
	s.Hosts = func(name string) (hostapi.Host, error) {
		asked++
		if !up {
			return broken{}, nil
		}
		return fake.Hosts()(name)
	}
	at := now
	s.Now = func() time.Time { return at }
	for _, step := range []struct {
		wait time.Duration
		up   bool
		want int
	}{{0, false, 1}, {10 * time.Minute, true, 2}, {10 * time.Minute, true, 2}, {24 * time.Hour, true, 3}} {
		at, up = at.Add(step.wait), step.up
		if err := s.Watch(t.Context()); err != nil {
			t.Fatal(err)
		}
		if asked != step.want {
			t.Errorf("after %s: asked %d times, want %d", at.Sub(now), asked, step.want)
		}
	}
}

// A settings change that would keep Iglu from starting is refused before it
// is made (spec §31), with what to do first.
func TestSettingsThatWouldStopIglu(t *testing.T) {
	config := values{"cluster.pve_storage": "igloos"}
	s, pool := service(t, config)
	node(t, pool, "pve1", "igloos")
	s.Folders = func(decode atrest.Decode) ([]atrest.Folder, error) {
		f := atrest.Folder{Name: "download staging", Setting: "storage.staging_path"}
		err := decode(f.Setting, &f.Path)
		return []atrest.Folder{f}, err
	}
	stops := func(changed string) []string {
		t.Helper()
		var c map[string]json.RawMessage
		if err := json.Unmarshal([]byte(changed), &c); err != nil {
			t.Fatal(err)
		}
		got, err := s.Stops(t.Context(), c)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got := stops(`{"storage.staging_path": ""}`); got != nil {
		t.Errorf("while it is not required: %q", got)
	}
	if got := stops(`{"storage.require_encrypted": true}`); len(got) != 2 || !strings.Contains(got[0], "igloo storage igloos") || !strings.Contains(got[1], "storage.staging_path") {
		t.Errorf("requiring it with nothing checked: %q", got)
	}
	dir := t.TempDir()
	config["storage.staging_path"] = dir
	if got := stops(`{"storage.require_encrypted": true}`); len(got) != 2 {
		t.Errorf("an unchecked folder: %q", got)
	}
	mark, err := os.ReadFile(filepath.Join(dir, ".iglu-volume")) //nolint:gosec // the test's own folder
	if err != nil {
		t.Fatal(err) // Iglu left its marker, so the check can find the folder
	}
	r := report("pve1", now, "igloos")
	r.Paths = []hostapi.EncryptedPath{{Path: "/srv/staging", Marker: strings.TrimSpace(string(mark)), Encryption: hostapi.Encryption{Encrypted: true}}}
	imported(t, s, r)
	if got := stops(`{"storage.require_encrypted": true}`); len(got) != 0 {
		t.Errorf("all checked: %q", got)
	}
	config["storage.require_encrypted"] = true
	if got := stops(`{"storage.staging_path": ""}`); len(got) != 1 {
		t.Errorf("taking the folder away: %q", got)
	}
	config["cluster.pve_storage"] = "other" // open already, so not this change's doing
	if got := stops(`{"storage.staging_path": "` + dir + `"}`); len(got) != 0 {
		t.Errorf("a change that fixes nothing and breaks nothing: %q", got)
	}
	if got := stops(`{"storage.require_encrypted": false}`); got != nil {
		t.Errorf("switching it off: %q", got)
	}
}
