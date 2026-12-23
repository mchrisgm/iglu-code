// Package atrest knows whether what Iglu keeps is encrypted at rest (spec
// §18): the storage igloos and their backups are on, and Iglu's own folders.
// It does not look itself, because that takes root on the host that has the
// disks. scripts/check-storage-encryption.sh does, run by iglu-hostd or by
// hand, and this package keeps and judges its reports.
package atrest

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/hostapi"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// Fresh is how long a check counts (spec §18).
const Fresh = 7 * 24 * time.Hour

// keep is how long a check that is not repeated stays listed.
const keep = 30 * 24 * time.Hour

// mostPaths is how many folders one report may hold. Iglu has five.
const mostPaths = 20

// What an Item is about.
const (
	IglooStorage   = "igloo_storage"
	BackupStorage  = "backup_storage"
	ArchiveStorage = "archive_storage"
	ExportStorage  = "export_storage"
	DriveFolder    = "drives"
	OwnFolder      = "folder"
	Database       = "database"
	Other          = "other"
)

// How an Item stands.
const (
	Encrypted   = "encrypted"
	Unencrypted = "unencrypted"
	Stale       = "stale" // encrypted, by a check too old to count
	Unchecked   = "unchecked"
)

// Item is one thing that should be encrypted.
type Item struct {
	Kind, Name string
	// Where is the node of a storage, or the path of a folder of Iglu's.
	Where      string
	State      string
	Cipher     string
	KeysLoaded bool
	// Detail is what the check looked at, or what is wrong.
	Detail    string
	CheckedAt *time.Time
}

// Status is everything that should be encrypted, and how it stands.
type Status struct {
	// Required is the setting storage.require_encrypted.
	Required bool
	// Encrypted says that every item is, but for the other folders.
	Encrypted bool
	// CheckedAt is when the last check ran.
	CheckedAt *time.Time
	Items     []Item
	// Problems are what keeps Iglu from starting while encryption is
	// required: an igloo storage no node has encrypted, a storage of backups or
	// archives that some node has not, or a folder of Iglu's own.
	Problems []string
}

// Folder is one folder Iglu keeps data in. With no Path, Setting names what
// is missing, and the data is in the system's temporary folder meanwhile.
type Folder struct{ Name, Path, Setting string }

// Decode reads one setting.
type Decode func(key string, into any) error

// Service keeps the checks and judges them.
type Service struct {
	pool   *pgxpool.Pool
	config Decode
	Now    func() time.Time
	// Folders lists Iglu's own folders as the settings have them.
	Folders func(Decode) ([]Folder, error)
	// Hosts reaches each node's iglu-hostd; nil when there is none.
	Hosts hostapi.Hosts
	Audit *audit.Log
	// Storage is the igloo storage while cluster.pve_storage is empty, as it
	// is in mock mode.
	Storage string

	mu    sync.Mutex
	asked time.Time // when every node last answered
}

// New returns the service.
func New(pool *pgxpool.Pool, config Decode) *Service {
	return &Service{pool: pool, config: config, Now: time.Now}
}

var (
	hostName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,62}$`)
	markerID = regexp.MustCompile(`^([0-9a-f]{32})?$`)
)

// Parse reads a report that a person gives Iglu.
func (s *Service) Parse(r io.Reader) (hostapi.EncryptionReport, error) {
	var out hostapi.EncryptionReport
	d := json.NewDecoder(io.LimitReader(r, 1<<20))
	if err := d.Decode(&out); err != nil {
		return out, fmt.Errorf("this is not what check-storage-encryption.sh prints: %w", err)
	}
	if d.More() {
		return out, errors.New("this holds more than one report: give them one at a time")
	}
	return out, s.valid(out)
}

func (s *Service) valid(r hostapi.EncryptionReport) error {
	switch {
	case r.Version != 1:
		return fmt.Errorf("the report is of version %d, and this Iglu reads version 1: use the script that came with it", r.Version)
	case !hostName.MatchString(r.Node):
		return errors.New("the report does not name its host")
	case r.CheckedAt.IsZero():
		return errors.New("the report does not say when the check ran")
	case r.CheckedAt.After(s.Now().Add(5 * time.Minute)):
		return errors.New("the report is from the future: set the clock of " + r.Node)
	case len(r.Paths) > mostPaths:
		return fmt.Errorf("the report holds more than %d folders", mostPaths)
	}
	var ids []string
	for _, st := range r.Storages {
		ids = append(ids, st.ID)
		if err := sized(st.Encryption); err != nil || len(st.Type) > 100 {
			return fmt.Errorf("the report on %s is too long", st.ID)
		}
	}
	for _, p := range r.Paths {
		if !filepath.IsAbs(p.Path) || len(p.Path) > 1000 || !markerID.MatchString(p.Marker) || sized(p.Encryption) != nil {
			return errors.New("the report holds a folder that cannot be read")
		}
	}
	return hostapi.EncryptionCheck{Storages: ids}.Check()
}

func sized(e hostapi.Encryption) error {
	if len(e.Cipher) > 100 || len(e.Detail) > 1000 {
		return errors.New("too long")
	}
	return nil
}

// Import keeps a report that a person gave Iglu.
func (s *Service) Import(ctx context.Context, r hostapi.EncryptionReport) error {
	return s.save(ctx, r, "import")
}

// save keeps a report. A person's is always audited; a node's only when it
// says something new, because one comes every day.
func (s *Service) save(ctx context.Context, r hostapi.EncryptionReport, source string) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		before, err := q.StorageChecks(ctx)
		if err != nil {
			return err
		}
		changed := false
		var open []string
		add := func(kind, name, typ, marker string, e hostapi.Encryption) error {
			i := slices.IndexFunc(before, func(c store.StorageCheck) bool { return c.Node == r.Node && c.Kind == kind && c.Name == name })
			changed = changed || i < 0 || before[i].Encrypted != e.Encrypted || before[i].Cipher != e.Cipher
			if !e.Encrypted {
				open = append(open, name)
			}
			return q.SaveStorageCheck(ctx, store.SaveStorageCheckParams{Node: r.Node, Kind: kind, Name: name, Type: typ, Marker: marker,
				Encrypted: e.Encrypted, Cipher: e.Cipher, KeysLoaded: e.KeysLoaded, Detail: e.Detail, Source: source,
				CheckedAt: pgtype.Timestamptz{Time: r.CheckedAt, Valid: true}})
		}
		for _, st := range r.Storages {
			if err := add("storage", st.ID, st.Type, "", st.Encryption); err != nil {
				return err
			}
		}
		for _, p := range r.Paths {
			if err := add("path", p.Path, "", p.Marker, p.Encryption); err != nil {
				return err
			}
		}
		if err := q.DropStorageChecksBefore(ctx, pgtype.Timestamptz{Time: s.Now().Add(-keep), Valid: true}); err != nil {
			return err
		}
		if s.Audit == nil || !changed && source == "node" {
			return nil
		}
		return s.Audit.Record(ctx, tx, audit.Event{Action: "storage.checked", TargetType: "host", TargetID: r.Node, Outcome: audit.Success,
			Details: map[string]any{"source": source, "checked": len(r.Storages) + len(r.Paths), "unencrypted": open}})
	})
}

// Check asks every node with an iglu-hostd, and says which did not answer
// and why. A node without one waits for a report by hand.
func (s *Service) Check(ctx context.Context) (failed map[string]string, err error) {
	nodes, err := store.New(s.pool).CapacityNodes(ctx)
	if err != nil {
		return nil, fmt.Errorf("atrest: nodes: %w", err)
	}
	storages, err := s.storages(s.config)
	if err != nil {
		return nil, err
	}
	failed = map[string]string{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, n := range nodes {
		host, err := s.Hosts.For(n.Node)
		if errors.Is(err, hostapi.ErrNoHelper) {
			continue
		}
		wg.Go(func() {
			if err == nil {
				ask := hostapi.EncryptionCheck{Storages: []string{}}
				for _, st := range storages {
					if slices.Contains(n.StorageIds, st.id) && !slices.Contains(ask.Storages, st.id) {
						ask.Storages = append(ask.Storages, st.id)
					}
				}
				var r hostapi.EncryptionReport
				if r, err = host.CheckEncryption(ctx, ask); err == nil {
					r.Node = n.Node // what Iglu calls it, not what it calls itself
					if err = s.valid(r); err == nil {
						err = s.save(ctx, r, "node")
					}
				}
			}
			if err != nil {
				mu.Lock()
				failed[n.Node] = err.Error()
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	if len(nodes) > 0 && len(failed) == 0 { // else Watch asks again soon
		s.mu.Lock()
		s.asked = s.Now()
		s.mu.Unlock()
	}
	return failed, nil
}

// Watch checks again once the last check is storage.check_every_hours old. A
// node that did not answer is asked again at the next call. It runs from a
// ticker.
func (s *Service) Watch(ctx context.Context) error {
	var hours int
	if err := s.config("storage.check_every_hours", &hours); err != nil {
		return err
	}
	s.mu.Lock()
	due := s.Now().Sub(s.asked) >= time.Duration(hours)*time.Hour
	s.mu.Unlock()
	if !due {
		return nil
	}
	failed, err := s.Check(ctx)
	for node, why := range failed {
		slog.WarnContext(ctx, "a node did not say whether its storage is encrypted", "event", "storage.check_failed", "node", node, "error", why)
	}
	return err
}

// Nodes says whether encrypted storage is required, and which nodes' storage
// of this name was found so in the last 7 days. It asks on q, which may be
// inside a transaction that others wait for.
func (s *Service) Nodes(ctx context.Context, q *store.Queries, storage string) (required bool, nodes []string, err error) {
	if err := s.config("storage.require_encrypted", &required); err != nil || !required {
		return false, nil, err
	}
	nodes, err = q.EncryptedNodes(ctx, store.EncryptedNodesParams{Storage: cmp.Or(storage, s.Storage),
		Since: pgtype.Timestamptz{Time: s.Now().Add(-Fresh), Valid: true}})
	return true, nodes, err
}

// storage is one storage in Proxmox, and what Iglu keeps on it.
type storage struct{ kind, id, what string }

// storages are the Proxmox storages of igloos, their backups, their archives
// and their exports. An id may be empty.
func (s *Service) storages(config Decode) ([]storage, error) {
	var igloos, backups, archives, exports string
	err := errors.Join(config("cluster.pve_storage", &igloos), config("backup.storage", &backups), config("saving.archive_storage", &archives),
		config("igloos.export_storage", &exports))
	return []storage{{IglooStorage, cmp.Or(igloos, s.Storage), "the igloo storage "}, {BackupStorage, backups, "the backup storage "},
		{ArchiveStorage, archives, "the archive storage "}, {ExportStorage, exports, "the export storage "}}, err
}

// Status judges everything that should be encrypted.
func (s *Service) Status(ctx context.Context) (Status, error) { return s.status(ctx, s.config) }

// Stops says what these settings, once changed, would keep Iglu from
// starting over (spec §31): nothing when encryption is not required then, or
// when it was missing before too.
func (s *Service) Stops(ctx context.Context, changed map[string]json.RawMessage) ([]string, error) {
	touched := false
	after, err := s.status(ctx, func(key string, into any) error {
		raw, ok := changed[key]
		if !ok {
			return s.config(key, into)
		}
		touched = true
		return json.Unmarshal(raw, into)
	})
	if err != nil || !touched || !after.Required {
		return nil, err
	}
	before, err := s.Status(ctx)
	if err != nil || !before.Required {
		return after.Problems, err
	}
	return slices.DeleteFunc(after.Problems, func(p string) bool { return slices.Contains(before.Problems, p) }), nil
}

func (s *Service) status(ctx context.Context, config Decode) (Status, error) {
	var out Status
	storages, err := s.storages(config)
	if err == nil {
		err = config("storage.require_encrypted", &out.Required)
	}
	var folders []Folder
	if err == nil && s.Folders != nil {
		folders, err = s.Folders(config)
	}
	if err != nil {
		return out, err
	}
	q := store.New(s.pool)
	checks, err := q.StorageChecks(ctx)
	if err != nil {
		return out, fmt.Errorf("atrest: checks: %w", err)
	}
	nodes, err := q.CapacityNodes(ctx)
	if err != nil {
		return out, fmt.Errorf("atrest: nodes: %w", err)
	}
	if len(checks) > 0 {
		out.CheckedAt = &checks[0].CheckedAt.Time
	}
	find := func(match func(store.StorageCheck) bool) *store.StorageCheck {
		if i := slices.IndexFunc(checks, match); i >= 0 {
			return &checks[i]
		}
		return nil
	}
	for _, st := range storages {
		if st.id == "" {
			if st.kind == IglooStorage {
				out.Items = append(out.Items, Item{Kind: st.kind, State: Unchecked, Detail: "Set the storage that igloos go on first (cluster.pve_storage)"})
			}
			continue
		}
		one := false
		var not []string
		for _, n := range having(nodes, checks, st.id) {
			item := s.judge(st.kind, st.id, n, find(func(c store.StorageCheck) bool { return c.Kind == "storage" && c.Name == st.id && c.Node == n }))
			one = one || item.State == Encrypted
			// A node that is off writes nothing there, and nobody can check it.
			off := slices.ContainsFunc(nodes, func(nd store.CapacityNode) bool { return nd.Node == n && !nd.Online })
			if item.State != Encrypted && (item.State == Unencrypted || !off) {
				not = append(not, n)
			}
			out.Items = append(out.Items, item)
		}
		// Placement keeps igloos off the nodes that are not encrypted. Every
		// node makes backups, archives and exports.
		if !one {
			out.Problems = append(out.Problems, st.what+st.id+" was not found encrypted on any node in the last 7 days")
		} else if st.kind != IglooStorage && len(not) > 0 {
			out.Problems = append(out.Problems, st.what+st.id+" was not found encrypted on "+strings.Join(not, ", ")+" in the last 7 days")
		}
	}
	mine := map[string]bool{}
	for _, f := range folders {
		if f.Path == "" {
			out.Items = append(out.Items, Item{Kind: OwnFolder, Name: f.Name, Where: os.TempDir(), State: Unencrypted,
				Detail: "No folder is set (" + f.Setting + "), so this is in the temporary folder, which no check can vouch for"})
			out.Problems = append(out.Problems, "no folder is set for "+f.Name+" ("+f.Setting+")")
			continue
		}
		mark, err := marker(f.Path)
		var c *store.StorageCheck
		if err == nil {
			mine[mark] = true
			c = find(func(c store.StorageCheck) bool { return c.Kind == "path" && c.Marker == mark })
		}
		item := s.judge(OwnFolder, f.Name, f.Path, c)
		if err != nil {
			item.Detail = "Iglu cannot write to it: " + err.Error()
		}
		out.Items = append(out.Items, item)
		if item.State != Encrypted {
			out.Problems = append(out.Problems, "the folder "+f.Path+" ("+f.Name+") was not found encrypted in the last 7 days")
		}
	}
	var others []Item
	for i := range checks {
		c := &checks[i]
		switch {
		case c.Kind != "path" || mine[c.Marker]:
		case c.Name == hostapi.DrivesRoot:
			out.Items = append(out.Items, s.judge(DriveFolder, c.Name, c.Node, c))
		default:
			others = append(others, s.judge(Other, c.Name, c.Node, c))
		}
	}
	out.Items = append(out.Items, Connection(s.pool.Config().ConnConfig))
	out.Encrypted = !slices.ContainsFunc(out.Items, func(i Item) bool { return i.State != Encrypted })
	out.Items = append(out.Items, others...)
	return out, nil
}

// MayStart says why Iglu may not start, if encryption is required and
// something it keeps is not known to be encrypted (spec §31). It asks the
// nodes again first, so a server that was off for a week starts by itself.
func (s *Service) MayStart(ctx context.Context) error {
	st, err := s.Status(ctx)
	if err != nil || !st.Required || len(st.Problems) == 0 {
		return err
	}
	if _, err := s.Check(ctx); err != nil {
		return err
	}
	if st, err = s.Status(ctx); err != nil || len(st.Problems) == 0 {
		return err
	}
	return errors.New("encrypted storage is required (storage.require_encrypted), but " + strings.Join(st.Problems, "; ") +
		". Run scripts/check-storage-encryption.sh on the host that has it, give the result to \"iglu-admin storage import-check\", and start Iglu again")
}

// having are the nodes that hold the storage, or, before Iglu has seen the
// cluster, those that reported on it; an empty name when there is none.
func having(nodes []store.CapacityNode, checks []store.StorageCheck, id string) []string {
	var out []string
	for _, n := range nodes {
		if slices.Contains(n.StorageIds, id) {
			out = append(out, n.Node)
		}
	}
	if len(nodes) == 0 {
		for _, c := range checks {
			if c.Kind == "storage" && c.Name == id {
				out = append(out, c.Node)
			}
		}
	}
	if len(out) == 0 {
		return []string{""}
	}
	slices.Sort(out)
	return out
}

// judge is an item as its last check, if any, leaves it.
func (s *Service) judge(kind, name, where string, c *store.StorageCheck) Item {
	item := Item{Kind: kind, Name: name, Where: where, State: Unchecked}
	if c == nil {
		return item
	}
	item.Cipher, item.KeysLoaded, item.Detail, item.CheckedAt = c.Cipher, c.KeysLoaded, c.Detail, &c.CheckedAt.Time
	switch {
	case !c.Encrypted:
		item.State = Unencrypted
	case s.Now().Sub(c.CheckedAt.Time) >= Fresh:
		item.State = Stale
	default:
		item.State = Encrypted
	}
	return item
}

// marker is what Iglu wrote into its folder dir, written now if it is not
// there yet. The host's check reads it back, which proves that the folder it
// looked at is this one, whatever each side calls it.
func marker(dir string) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil { // as whatever fills it does
		return "", err
	}
	file := filepath.Join(dir, ".iglu-volume")
	read := func() (string, error) {
		raw, err := os.ReadFile(file) //nolint:gosec // G304: a folder from Iglu's own configuration
		text := strings.TrimSpace(string(raw))
		if err == nil && (text == "" || !markerID.MatchString(text)) {
			err = errors.New(file + " is damaged: delete it, and run the check again")
		}
		return text, err
	}
	if text, err := read(); !errors.Is(err, fs.ErrNotExist) {
		return text, err
	}
	raw := make([]byte, 16)
	_, _ = rand.Read(raw) // never fails (crypto/rand)
	text := hex.EncodeToString(raw)
	tmp, err := os.CreateTemp(dir, ".iglu-volume-*")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	_, err = tmp.WriteString(text + "\n")
	if err = cmp.Or(err, tmp.Close()); err != nil {
		return "", err
	}
	// A link appears whole and never replaces the one another server made.
	if err := os.Link(tmp.Name(), file); err != nil && !errors.Is(err, fs.ErrExist) {
		return "", err
	}
	return read()
}

// Connection says whether what goes to the database is encrypted on the way
// (spec §18): TLS that checks the server's name, or no network at all.
func Connection(cfg *pgx.ConnConfig) Item {
	item := Item{Kind: Database, Name: "Database connection", Where: cfg.Host, State: Encrypted, Detail: "On this machine"}
	hosts := []struct {
		host string
		full bool
	}{{cfg.Host, cfg.TLSConfig != nil && !cfg.TLSConfig.InsecureSkipVerify}}
	for _, f := range cfg.Fallbacks {
		hosts = append(hosts, struct {
			host string
			full bool
		}{f.Host, f.TLSConfig != nil && !f.TLSConfig.InsecureSkipVerify})
	}
	for _, h := range hosts {
		switch {
		case strings.HasPrefix(h.host, "/") || h.host == "localhost" || net.ParseIP(h.host).IsLoopback():
		case h.full:
			item.Detail = "TLS that checks the server's name"
		default:
			item.State, item.Detail = Unencrypted, "Use sslmode=verify-full in IGLU_DATABASE_URL, so that nobody on the network can read or change what goes to the database"
			return item
		}
	}
	return item
}
