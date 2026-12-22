package agent

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// Bake unpacks a folder written by "iglu-admin runtimes export" into Root
// during a template build (spec §12.7). Each version gets the same marker
// as one applied later, so an igloo cloned from the template skips it.
func (rt Runtimes) Bake(ctx context.Context, dir string) error {
	list, err := os.ReadFile(filepath.Join(dir, agentapi.RuntimesList)) //nolint:gosec // the build's own folder
	if err != nil {
		return err
	}
	rt.Fetch = func(_ context.Context, sum string) (io.ReadCloser, error) {
		return os.Open(filepath.Join(dir, sum)) //nolint:gosec // sum is checked against sumPattern below
	}
	for _, line := range strings.Split(strings.TrimSpace(string(list)), "\n") {
		if line == "" {
			continue
		}
		f := strings.Fields(line)
		if len(f) != 3 || !langPattern.MatchString(f[0]) || !versionPattern.MatchString(f[1]) || !sumPattern.MatchString(f[2]) {
			return fmt.Errorf("%q is not a runtime line", line)
		}
		v := agentapi.Runtime{Lang: f[0], Version: f[1], SHA256: f[2]}
		if err := rt.install(ctx, v, filepath.Join(rt.Root, v.Lang, v.Version)); err != nil {
			return fmt.Errorf("%s %s: %w", v.Lang, v.Version, err)
		}
	}
	return nil
}
