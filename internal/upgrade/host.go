package upgrade

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"time"
)

// Host is how Iglu runs on this computer (docs/admin/installing.md).
type Host struct {
	// Name is what the server calls its host in the database.
	Name string
	// Start puts the new release in the place of the one that runs, keeps that
	// one, and starts the new one. Back undoes it, as far as it came, also from
	// another run of iglu-admin when this one was cut off, and again when Back was.
	Start, Back func(context.Context) error
	// Ready names the readiness checks that fail; an error means no answer.
	Ready func(context.Context) (failing []string, err error)
}

// Exec runs a program and gives everything it prints; release.Exec, but for tests.
type Exec func(ctx context.Context, name string, args ...string) ([]byte, error)

// do runs a command and says what it printed when it fails.
func (run Exec) do(ctx context.Context, name string, args ...string) error {
	if out, err := run(ctx, name, args...); err != nil {
		return fmt.Errorf("%s %s: %w: %s", name, args[0], err, out)
	}
	return nil
}

// Installed is what docs/admin/installing.md puts on a host without containers,
// by its name in the folder of a release.
var Installed = map[string]string{
	"iglu-server": "/usr/local/bin/iglu-server",
	"iglu-admin":  "/usr/local/bin/iglu-admin",
	"release":     "/usr/local/share/iglu/release",
}

// Systemd is a host where systemd runs Iglu. The new release is in the folder
// from, as make build or make programs leaves it.
func Systemd(from string, installed map[string]string, run Exec, ready func(context.Context) ([]string, error)) Host {
	host, _ := os.Hostname()
	names := make([]string, 0, len(installed))
	for name := range installed {
		names = append(names, name)
	}
	slices.Sort(names)
	started := false
	restart := func(ctx context.Context) error { return run.do(ctx, "systemctl", "restart", "iglu-server") }
	return Host{Name: host, Ready: ready,
		Start: func(ctx context.Context) error {
			started = true
			// From here on a .previous means that this upgrade put it there.
			for _, name := range names {
				if err := os.RemoveAll(installed[name] + ".previous"); err != nil {
					return err
				}
			}
			for _, name := range names { // first all that can fail for want of room
				if err := lay(filepath.Join(from, name), installed[name]+".new"); err != nil {
					return err
				}
			}
			for _, name := range names {
				if err := swapIn(installed[name]); err != nil {
					return err
				}
			}
			return restart(ctx)
		},
		Back: func(ctx context.Context) error {
			undone := false
			for _, name := range names {
				did, err := swapBack(installed[name])
				if err != nil {
					return err
				}
				undone = undone || did
			}
			if started && !undone {
				return nil // nothing was replaced, so nothing was stopped
			}
			return restart(ctx)
		},
	}
}

// lay copies a program or a folder of them to path. A release without signed
// programs for igloos and nodes has no folder; an empty one stands for it.
func lay(from, path string) error {
	if err := os.RemoveAll(path); err != nil {
		return err
	}
	info, err := os.Stat(from)
	switch {
	case errors.Is(err, fs.ErrNotExist) && filepath.Base(from) == "release":
		return os.MkdirAll(path, 0o755) //nolint:gosec // G301: the user iglu reads what it offers igloos
	case err != nil:
		return err
	case info.IsDir():
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil { //nolint:gosec // G301: as above
			return err
		}
		return os.CopyFS(path, os.DirFS(from))
	}
	in, err := os.Open(from) //nolint:gosec // G304: the release the admin runs
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o755) //nolint:gosec // G302: a program that the user iglu runs
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	return errors.Join(err, out.Sync(), out.Close())
}

// swapIn puts path.new at path, and what was there at path.previous.
func swapIn(path string) error {
	err := os.Rename(path, path+".previous")
	if errors.Is(err, fs.ErrNotExist) && filepath.Base(path) == "release" {
		err = os.Mkdir(path+".previous", 0o755) //nolint:gosec // G301: as in lay; going back then offers igloos nothing again
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return os.Rename(path+".new", path)
}

// swapBack undoes swapIn, wherever that or an earlier swapBack stopped. did is
// false when there was nothing to undo.
func swapBack(path string) (did bool, err error) {
	if _, err := os.Lstat(path + ".previous"); errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err := os.RemoveAll(path + ".new"); err != nil {
		return false, err
	}
	if err := os.Rename(path, path+".new"); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	return true, os.Rename(path+".previous", path)
}

// Compose is a host where Docker Compose runs Iglu's image, as
// deploy/docker-compose.yml has it. The new release is the image; files are
// the options of docker compose that name the deployment.
func Compose(image string, files []string, run Exec, ready func(context.Context) ([]string, error)) Host {
	host, _ := os.Hostname() // the container uses the host's network, and with it its name
	kept := false
	up := func(ctx context.Context, image string) error {
		if err := run.do(ctx, "docker", "tag", image, "iglu"); err != nil {
			return err
		}
		return run.do(ctx, "docker", slices.Concat([]string{"compose"}, files, []string{"--profile", "iglu", "up", "--detach", "--no-build", "--no-deps", "iglu"})...)
	}
	started := false
	return Host{Name: host, Ready: ready,
		Start: func(ctx context.Context) error {
			started = true
			// An image that is not there fails before anything changes.
			if err := run.do(ctx, "docker", "image", "inspect", image); err != nil {
				return err
			}
			// shortcut: cut off right here, a rollback starts the release before last, and then says that it is the wrong one.
			if err := run.do(ctx, "docker", "tag", "iglu", "iglu:previous"); err != nil {
				return err
			}
			kept = true
			return up(ctx, image)
		},
		Back: func(ctx context.Context) error {
			if started && !kept {
				return nil
			}
			return up(ctx, "iglu:previous")
		},
	}
}

// Readyz asks the server at url, such as http://127.0.0.1:8787.
func Readyz(url string) func(context.Context) ([]string, error) {
	client := &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{}} // never through a proxy
	return func(ctx context.Context) ([]string, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url+"/readyz", nil)
		if err != nil {
			return nil, err
		}
		resp, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		defer func() { _ = resp.Body.Close() }()
		var got struct {
			Checks map[string]string `json:"checks"`
		}
		if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&got); err != nil || got.Checks == nil {
			return nil, fmt.Errorf("%s answers %s, which is not Iglu's", req.URL, resp.Status)
		}
		var failing []string
		for name, state := range got.Checks {
			if state != "ok" {
				failing = append(failing, name)
			}
		}
		slices.Sort(failing)
		return failing, nil
	}
}
