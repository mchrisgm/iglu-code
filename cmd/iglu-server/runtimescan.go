package main

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"

	"github.com/ulikunitz/xz"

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

// unpack puts what an artifact holds into dir, without the help of a program: Iglu's
// image has none. It already matched upstream's checksum (and signature, where
// upstream signs).
func unpack(ctx context.Context, artifact, dir string) error {
	f, err := os.Open(artifact) //nolint:gosec // a store path Iglu made
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	start := make([]byte, 2)
	if _, err := f.ReadAt(start, 0); err != nil {
		return err
	}
	var packed io.Reader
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
	case "\x1f\x8b":
		packed, err = gzip.NewReader(f)
	default:
		packed, err = xz.NewReader(bufio.NewReader(f))
	}
	if err != nil {
		return err
	}
	return untar(ctx, tar.NewReader(packed), dir)
}

// untar puts the files of an archive into dir, which no name in it leads out of. Links
// are left out, as what they lead to is in the archive too.
func untar(ctx context.Context, from *tar.Reader, dir string) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	for {
		h, err := from.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err := cmp.Or(err, ctx.Err()); err != nil {
			return err
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		name := path.Clean(h.Name)
		if err := root.MkdirAll(path.Dir(name), 0o700); err != nil {
			return err
		}
		to, err := root.OpenFile(name, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, h.FileInfo().Mode().Perm()|0o600) // Trivy looks into programs that may run
		if err != nil {
			return err
		}
		_, err = io.Copy(to, from) //nolint:gosec // the size of a build that upstream signed
		if err := errors.Join(err, to.Close()); err != nil {
			return err
		}
	}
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
