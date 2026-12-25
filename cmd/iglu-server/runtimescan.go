package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
	if err := unpack(ctx, artifact, dir); err != nil {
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

// unpack puts what an artifact holds into dir. It already matched upstream's
// checksum (and signature, where upstream signs).
func unpack(ctx context.Context, artifact, dir string) error {
	f, err := os.Open(artifact) //nolint:gosec // a store path Iglu made
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	start := make([]byte, 2)
	if _, err := io.ReadFull(f, start); err != nil {
		return err
	}
	switch string(start) {
	case "PK": // the builds for Windows are ZIP files
		z, err := zip.OpenReader(artifact)
		if err != nil {
			return err
		}
		defer func() { _ = z.Close() }()
		return os.CopyFS(dir, z) // which has no absolute or ".." names
	case "MZ":
		// R's installer for Windows. Trivy knows no R packages, in the Linux build
		// neither, so there would be nothing to find in it.
		return nil
	}
	// GNU tar refuses absolute and ".." names and defers links that point out of
	// the folder.
	_, err = runTool(ctx, "tar", "-xf", artifact, "-C", dir, "--no-same-owner", "--no-same-permissions")
	return err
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
