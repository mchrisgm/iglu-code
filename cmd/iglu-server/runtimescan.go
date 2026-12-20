package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/mchrisgm/iglu-code/internal/igloos"
)

// scanRuntime scans a runtime artifact with the Iglu host's Trivy (spec
// §12.22): it unpacks the archive into a scratch folder beside it in the
// store and runs `trivy rootfs` there, returning the same summary a
// template scan keeps (§12.7).
func scanRuntime(ctx context.Context, artifact string) (json.RawMessage, error) {
	trivy, err := exec.LookPath("trivy")
	if err != nil {
		return nil, errors.New("trivy is not installed on the Iglu host")
	}
	dir, err := os.MkdirTemp(filepath.Dir(artifact), ".scan-*")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	// GNU tar refuses absolute and ".." names and defers links that point
	// out of the folder, and the artifact already matched upstream's
	// checksum (and signature, where upstream signs).
	if _, err := runTool(ctx, "tar", "-xf", artifact, "-C", dir, "--no-same-owner", "--no-same-permissions"); err != nil {
		return nil, fmt.Errorf("the artifact could not be unpacked: %w", err)
	}
	report, err := runTool(ctx, trivy, "rootfs", "--format", "json", "--scanners", "vuln", "--quiet", dir)
	if err != nil {
		return nil, fmt.Errorf("trivy: %w", err)
	}
	sum, err := igloos.SummariseTrivy(bytes.NewReader(report))
	if err != nil {
		return nil, err
	}
	return json.Marshal(sum)
}

// runTool runs a command and returns its output, or an error with the end of
// what it wrote to stderr.
func runTool(ctx context.Context, name string, args ...string) ([]byte, error) {
	var out, errOut bytes.Buffer
	cmd := exec.CommandContext(ctx, name, args...) //nolint:gosec // fixed programs; the arguments are store paths Iglu made
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(errOut.String())
		if len(msg) > 300 {
			msg = msg[len(msg)-300:]
		}
		return nil, fmt.Errorf("%w: %s", err, msg)
	}
	return out.Bytes(), nil
}
