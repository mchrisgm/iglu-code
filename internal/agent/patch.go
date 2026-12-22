package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os/exec"
	"sort"
	"strings"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// Patcher installs the igloo's security updates (spec §12.7).
type Patcher struct {
	// Run runs argv as root with a fixed environment and returns what it
	// printed.
	Run func(ctx context.Context, argv []string) ([]byte, error)
}

// DefaultPatcher runs the real commands. apt reaches the egress proxy or
// the firm's mirror through the files apply-config wrote.
func DefaultPatcher() Patcher {
	return Patcher{Run: func(ctx context.Context, argv []string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, argv[0], argv[1:]...) //nolint:gosec // argv is one of patch's fixed commands
		cmd.Env = []string{"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin", "DEBIAN_FRONTEND=noninteractive", "LC_ALL=C"}
		return cmd.CombinedOutput()
	}}
}

// The fixed commands: the installed packages, the package lists, and the
// security upgrade unattended-upgrades is set up for.
var (
	listInstalled = []string{"dpkg-query", "-W", "-f", "${binary:Package}\t${Version}\n"}
	refreshLists  = []string{"apt-get", "update", "-q"}
	upgrade       = []string{"unattended-upgrade"}
)

// patch runs the security upgrade and answers with the packages it changed.
func (s *Server) patch(w http.ResponseWriter, r *http.Request) {
	s.patching.Add(1)
	defer s.patching.Add(-1)
	changed, err := s.Patch.patch(r.Context())
	if err != nil {
		slog.Error("the security upgrade failed", "event", "agent.patch_failed", "error", err.Error())
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(agentapi.Patched{Changed: changed})
}

func (p Patcher) patch(ctx context.Context) ([]agentapi.PackageChange, error) {
	before, err := p.installed(ctx)
	if err != nil {
		return nil, err
	}
	for _, argv := range [][]string{refreshLists, upgrade} {
		if out, err := p.Run(ctx, argv); err != nil {
			return nil, fmt.Errorf("%s failed: %w: %s", argv[0], err, tail(out))
		}
	}
	after, err := p.installed(ctx)
	if err != nil {
		return nil, err
	}
	changed := []agentapi.PackageChange{}
	for name, to := range after {
		if from := before[name]; from != to {
			changed = append(changed, agentapi.PackageChange{Name: name, From: from, To: to})
		}
	}
	sort.Slice(changed, func(i, j int) bool { return changed[i].Name < changed[j].Name })
	return changed, nil
}

// installed maps each installed package to its version.
func (p Patcher) installed(ctx context.Context) (map[string]string, error) {
	out, err := p.Run(ctx, listInstalled)
	if err != nil {
		return nil, fmt.Errorf("dpkg-query failed: %w: %s", err, tail(out))
	}
	got := map[string]string{}
	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		if name, version, ok := strings.Cut(sc.Text(), "\t"); ok && name != "" {
			got[name] = version
		}
	}
	return got, sc.Err()
}

// tail is the end of a command's output, for an error message.
func tail(out []byte) string {
	s := strings.TrimSpace(string(out))
	if len(s) > 400 {
		s = "…" + s[len(s)-400:]
	}
	return s
}
