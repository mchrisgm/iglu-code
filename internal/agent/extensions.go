package agent

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// machineSettings is the settings file code-server's own process reads:
// VS Code checks its extensions.allowed before every install, from the page
// or a .vsix (allowedExtensionsService.ts, serverServices.ts). It is the dev
// user's file, so the allowlist is advisory (spec §5.2).
const (
	machineSettings   = ".local/share/code-server/Machine/settings.json"
	allowedExtensions = "extensions.allowed"
	// These two are Iglu's on every igloo (spec §26.1): machine settings win
	// over the person's own, which settings sync brings along.
	telemetryLevel = "telemetry.telemetryLevel"
	httpProxy      = "http.proxy"
)

// machine sets what the igloo's settings decide in the editor and keeps every
// other setting in the file: no telemetry, Iglu's proxy, and the extension
// allowlist with what the template came with always on it; a nil allowlist
// takes it away.
func (f Files) machine(cfg agentapi.Config) error {
	home, err := openHome(f.Root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil // no dev user yet
	}
	if err != nil {
		return err
	}
	defer func() { _ = home.Close() }()
	settings := map[string]json.RawMessage{}
	file, err := regular(home.OpenFile(machineSettings, os.O_RDONLY|syscall.O_NONBLOCK, 0))
	if err == nil {
		data, rerr := io.ReadAll(io.LimitReader(file, 1<<20))
		_ = file.Close()
		if rerr != nil {
			return rerr
		}
		if json.Unmarshal(data, &settings) != nil && len(strings.TrimSpace(string(data))) > 0 {
			// Comments, most likely: put aside for the person rather than lost.
			if err := home.Rename(machineSettings, machineSettings+".before-iglu"); err != nil {
				return err
			}
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("~/%s: %w", machineSettings, err)
	}
	if settings == nil { // the file held null
		settings = map[string]json.RawMessage{}
	}
	settings[telemetryLevel] = json.RawMessage(`"off"`)
	delete(settings, httpProxy)
	if cfg.Proxy != "" {
		if settings[httpProxy], err = json.Marshal(cfg.Proxy); err != nil {
			return err
		}
	}
	delete(settings, allowedExtensions)
	if cfg.ExtensionsAllowed != nil {
		if settings[allowedExtensions], err = allowlist(cfg.ExtensionsAllowed, filepath.Join(f.Root, agentapi.TemplateExtensions)); err != nil {
			return err
		}
	}
	data, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return err
	}
	if err := devDirs(f.Root, ".local", ".local/share", ".local/share/code-server", filepath.Dir(machineSettings)); err != nil {
		return err
	}
	if _, err := replaceIn(home, machineSettings, append(data, '\n'), 0o644); err != nil {
		return err
	}
	// The dev user's, as code-server would have made it: extensions save
	// their own machine settings here.
	return giveToDev(home, machineSettings)
}

// allowlist is allowed as VS Code reads it, with what the template came with, by its
// own list, always on it.
func allowlist(allowed map[string]bool, shipped string) (json.RawMessage, error) {
	own, err := os.ReadFile(shipped) //nolint:gosec // a fixed path
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	all := map[string]bool{}
	for id := range strings.FieldsSeq(string(own)) {
		all[strings.ToLower(id)] = true
	}
	maps.Copy(all, allowed)
	return json.Marshal(all)
}
