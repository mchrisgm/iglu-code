package agent

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/hostapi"
)

const (
	// devUID owns the files of a drive, as nobody else works in the igloo.
	devUID = "1000"
	// mountTimeout is how long one drive may keep the others waiting.
	mountTimeout = time.Minute
	driveSilent  = "Its file server is not answering. Files on it cannot be opened until it is back."
)

// Drives mounts the network drives of a Linux virtual machine, which no node can
// do for it (spec §8.5, §12.18). Iglu names what to mount in Shares, only to a
// virtual machine: without them the agent leaves every mount alone.
// shortcut: a drive keeps the sign-in it was mounted with until it is detached or
// the machine starts again, as a container's does until its next start.
type Drives struct {
	// File keeps the attached drives, for an agent that starts again.
	File string
	// Root is where they are mounted, and Creds a folder in memory for sign-ins.
	Root, Creds string
	// Broker asks Iglu for a drive's sign-in (Server.Broker).
	Broker func(ctx context.Context, r agentapi.DataCredentialRequest) (status int, body []byte, err error)
	// Run runs mount and umount, and Mounts lists what is mounted below Root and
	// whether it answers.
	Run    func(ctx context.Context, name string, args ...string) error
	Mounts func() ([]hostapi.Mount, error)

	bringing sync.Mutex             // one pass at a time; it guards made
	made     map[string]driveFolder // what this agent mounted, by path
	mu       sync.Mutex             // guards File and problems
	problems map[string]string
}

// driveFolder is one mount: what it is of, and what it needs.
type driveFolder struct {
	agentapi.DriveShare
	slug, mode, auth, domain string
}

// Set notes the attached sources; Bring mounts and unmounts what changed.
func (d *Drives) Set(sources []agentapi.DataSource) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	drives := []agentapi.DataSource{}
	for _, s := range sources {
		if len(s.Shares) > 0 {
			drives = append(drives, s)
		}
	}
	if _, err := os.Stat(d.File); len(drives) == 0 && errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	data, err := json.Marshal(drives)
	if err != nil {
		return err
	}
	_, err = replace(d.File, data, 0o600)
	return err
}

// Problems says what is wrong with attached drives, by source.
func (d *Drives) Problems() map[string]string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return maps.Clone(d.problems)
}

func (d *Drives) attached() (sources []agentapi.DataSource, err error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	data, err := os.ReadFile(d.File)
	if err != nil {
		return nil, err
	}
	return sources, json.Unmarshal(data, &sources)
}

// Bring mounts the attached drives that are not mounted, unmounts those that
// changed or are not attached any more, and notes what went wrong.
func (d *Drives) Bring(ctx context.Context) {
	d.bringing.Lock()
	defer d.bringing.Unlock()
	sources, err := d.attached()
	if errors.Is(err, fs.ErrNotExist) {
		return
	}
	var have []hostapi.Mount
	if err == nil {
		have, err = d.Mounts()
	}
	if err != nil {
		slog.Error("the network drives were not looked at", "event", "agent.drives_failed", "error", err.Error())
		return
	}
	want := map[string]driveFolder{}
	for _, s := range sources {
		mode := "ro"
		if s.Mode == "read_write" {
			mode = "rw"
		}
		for _, f := range s.Shares {
			want[filepath.Join(d.Root, s.Slug, f.Sub)] = driveFolder{f, s.Slug, mode, s.AuthMode, s.Settings["domain"]}
		}
	}
	problems := map[string]string{}
	mounted := map[string]bool{}
	for _, m := range have {
		w, wanted := want[m.Path]
		made, known := d.made[m.Path]
		if wanted && (made == w || !known && strings.EqualFold(m.Source, w.Remote) && m.ReadOnly == (w.mode == "ro")) {
			mounted[m.Path] = true
			if m.Stale {
				problems[w.slug] = driveSilent
			}
			continue
		}
		// Lazy: a program may have a file open there, or the server may be gone.
		if err := d.Run(ctx, "umount", "-l", m.Path); err != nil {
			slog.Error("a drive was not unmounted", "event", "agent.drive_failed", "path", m.Path, "error", err.Error())
			continue
		}
		delete(d.made, m.Path)
		_ = os.Remove(m.Path) // the empty mount point
		if dir := filepath.Dir(m.Path); dir != d.Root {
			_ = os.Remove(dir) // the source's folder, once it holds no other
		}
	}
	for _, s := range sources {
		if p := d.mount(ctx, s, want, mounted); p != "" {
			problems[s.Slug] = p
		}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.problems = problems
}

// mount mounts the folders of s that are not mounted yet, and says what went wrong.
func (d *Drives) mount(ctx context.Context, s agentapi.DataSource, want map[string]driveFolder, mounted map[string]bool) (problem string) {
	file := ""
	for _, share := range s.Shares {
		path := filepath.Join(d.Root, s.Slug, share.Sub)
		if mounted[path] {
			continue
		}
		if file == "" {
			if file, problem = d.signIn(ctx, s); problem != "" {
				return problem
			}
		}
		if err := d.mountOne(ctx, want[path], path, file); err != nil {
			slog.Warn("a drive was not mounted", "event", "agent.drive_failed", "source", s.Slug, "error", err.Error())
			problem = "It could not be mounted: " + err.Error()
		}
	}
	return problem
}

// signIn is the credentials file for s, from Iglu's data broker.
func (d *Drives) signIn(ctx context.Context, s agentapi.DataSource) (file, problem string) {
	user, password, problem := driveSignIn(ctx, d.Broker, s.Slug)
	if problem != "" {
		return "", problem
	}
	file, err := hostapi.CredentialFile(user, password, s.Settings["domain"])
	if err != nil {
		return "", err.Error()
	}
	return file, ""
}

func (d *Drives) mountOne(ctx context.Context, f driveFolder, path, credentials string) error {
	ctx, cancel := context.WithTimeout(ctx, mountTimeout)
	defer cancel()
	const name = "mount"
	args, err := hostapi.MountArgs(hostapi.MountRequest{Drive: hostapi.Drive{Mode: f.mode}, Type: "smb", Remote: f.Remote, Credential: name,
		SMBVersion: f.Version, Seal: f.Seal, NoDFS: f.NoDFS}, path, d.Creds, devUID)
	if err != nil {
		return err
	}
	if err := errors.Join(os.MkdirAll(path, 0o755), os.MkdirAll(d.Creds, 0o700)); err != nil { //nolint:gosec // G301: dev must traverse the mount point
		return err
	}
	secret := filepath.Join(d.Creds, name)
	defer func() { _ = os.Remove(secret) }()
	if err := os.WriteFile(secret, []byte(credentials), 0o600); err != nil {
		return err
	}
	if err := d.Run(ctx, "mount", args...); err != nil {
		return err
	}
	if d.made == nil {
		d.made = map[string]driveFolder{}
	}
	d.made[path] = f
	return nil
}

// driveSignIn asks Iglu for the sign-in of a network drive that the agent
// connects itself, or says why there is none.
func driveSignIn(ctx context.Context, broker func(context.Context, agentapi.DataCredentialRequest) (int, []byte, error), slug string) (user, password, problem string) {
	code, body, err := broker(ctx, agentapi.DataCredentialRequest{Source: slug, Purpose: agentapi.DriveMountPurpose})
	var got struct {
		Username string `json:"username"`
		Password string `json:"password"`
		Message  string `json:"message"`
	}
	if err == nil {
		err = json.Unmarshal(body, &got)
	}
	switch {
	case err != nil:
		return "", "", "Iglu cannot be reached for its sign-in."
	case code != http.StatusOK:
		return "", "", cmp.Or(got.Message, "Iglu gave no sign-in for it.")
	}
	return got.Username, got.Password, ""
}
