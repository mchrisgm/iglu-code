package agent

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/release"
)

// clientName is a file of an editor extension that may come with a new agent
// (spec §12.20), as make clients names them.
var clientName = regexp.MustCompile(`^(iglu\.vsix|igluaddin\.tar\.gz|jupyterlab_iglu-[0-9A-Za-z.]{1,40}-py3-none-any\.whl)$`)

// checkClients says whether the editor extensions that come with the agent f may
// be taken: each signed, and of the same release.
func (u Updater) checkClients(f release.File, clients []release.File) error {
	for _, c := range clients {
		if err := c.Verify(u.Key); err != nil {
			return &release.Refused{Reason: err.Error()}
		}
		if !clientName.MatchString(c.Program) || c.Platform != release.AnyPlatform || c.Version != f.Version {
			return &release.Refused{Reason: c.Program + " " + c.Version + " does not come with the agent " + f.Version}
		}
	}
	return nil
}

// installClients puts them where the template has its own and installs them over
// those, as deploy/template/provision.sh does. An editor that is open has them
// once its page is loaded again, and JupyterLab once it starts again.
func (s *Server) installClients(ctx context.Context, clients []release.File) error {
	dir := filepath.Dir(s.Runtimes.RAddin)
	if err := os.MkdirAll(dir, 0o755); err != nil { //nolint:gosec // read by every user's editor
		return err
	}
	for _, f := range clients {
		if err := s.installClient(ctx, filepath.Join(dir, f.Program), f); err != nil {
			return fmt.Errorf("%s: %w", f.Program, err)
		}
	}
	return nil
}

func (s *Server) installClient(ctx context.Context, path string, f release.File) error {
	body, err := s.Update.Fetch(ctx, f.SHA256)
	if err != nil {
		return err
	}
	defer func() { _ = body.Close() }()
	if err := f.Save(path+".next", body, 0o644); err != nil {
		return err
	}
	if err := os.Rename(path+".next", path); err != nil {
		return err
	}
	var out []byte
	switch filepath.Ext(path) {
	case ".vsix":
		out, err = s.asCodeServer(ctx, "--install-extension", path, "--force")
	case ".gz":
		s.Runtimes.addin(ctx, s.Runtimes.installedR(), true)
	case ".whl":
		defer func() { _ = os.Remove(path) }()
		if _, err := os.Stat(filepath.Join(s.Files.Root, venv)); err != nil {
			return nil // the base flavour has no Python of its own
		}
		out, err = s.Runtimes.Run(ctx, "/", []string{"uv", "pip", "install", "--python", venv, "--offline", "--no-deps", "--reinstall", path})
	}
	if err != nil {
		return fmt.Errorf("%w: %s", err, tail(out))
	}
	return nil
}

// venv is the Python that the template runs JupyterLab with.
const venv = "/opt/iglu/venv"

// installedR are the R versions this igloo has.
func (rt Runtimes) installedR() (out []agentapi.Runtime) {
	dirs, _ := filepath.Glob(filepath.Join(rt.Root, "r", "*", "bin", "R"))
	for _, d := range dirs {
		out = append(out, agentapi.Runtime{Lang: "r", Version: filepath.Base(filepath.Dir(filepath.Dir(d)))})
	}
	return out
}
