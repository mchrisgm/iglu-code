package agentapi

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"io"
)

// Fake is the mock agent (spec §30): it answers as an enrolled agent in a
// healthy igloo would.
// shortcut: status, sync, apply-config, clone, patch, runtimes and the work archive only; it clones nothing, and
// reports the repositories it is given. Jobs, the file tree and staged downloads join it with the features that call them (§23, §16, row 15).
type Fake struct {
	Version string
	Repos   []RepoStatus
}

// ApplyConfig implements the agent's POST /apply-config.
func (f Fake) ApplyConfig(context.Context, Config) (Applied, error) { return Applied{}, nil }

// Clone implements the agent's POST /clone: it clones nothing.
func (f Fake) Clone(_ context.Context, req CloneRequest) (Cloned, error) {
	return Cloned{Dir: req.Dir}, nil
}

// Sync implements the agent's POST /sync.
func (f Fake) Sync(context.Context) error { return nil }

// Status implements the agent's GET /status.
func (f Fake) Status(context.Context) (Status, error) {
	return Status{Version: f.Version, UptimeSeconds: 1, DiskTotal: 10 << 30, DiskUsed: 2 << 30, Repos: append([]RepoStatus{}, f.Repos...)}, nil
}

// Patch implements the agent's POST /patch with a made-up upgrade.
func (f Fake) Patch(context.Context) (Patched, error) {
	return Patched{Changed: []PackageChange{{Name: "libexample1", From: "1.2.3-1", To: "1.2.3-1+deb12u1"}, {Name: "libsample2", From: "0.9.1-4", To: "0.9.1-5"}}}, nil
}

// fakeWork is the mock's work folder: one small file.
var fakeWork = []byte("# Notes\n\nMade in the mock igloo.\n")

// WorkArchive implements the agent's GET /work-archive with a one-file
// folder.
func (f Fake) WorkArchive(context.Context) (io.ReadCloser, int64, error) {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	if err := tw.WriteHeader(&tar.Header{Name: "notes/README.md", Typeflag: tar.TypeReg, Mode: 0o644, Size: int64(len(fakeWork))}); err != nil {
		return nil, 0, err
	}
	if _, err := tw.Write(fakeWork); err != nil {
		return nil, 0, err
	}
	if err := tw.Close(); err != nil {
		return nil, 0, err
	}
	return io.NopCloser(&buf), int64(len(fakeWork)), nil
}

// RestoreWork implements the agent's POST /work-archive: it reads the tar
// and keeps nothing.
func (f Fake) RestoreWork(_ context.Context, r io.Reader) (Restored, error) {
	var got Restored
	tr := tar.NewReader(r)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return got, nil
		}
		if err != nil {
			return got, err
		}
		if hdr.Typeflag == tar.TypeReg {
			got.Files++
			got.Bytes += hdr.Size
		}
	}
}

// ApplyRuntimes implements the agent's POST /runtimes/apply: it installs
// nothing and reports every version installed.
func (f Fake) ApplyRuntimes(_ context.Context, req RuntimesRequest) (RuntimesApplied, error) {
	out := RuntimesApplied{Installed: []string{}, Present: []string{}, Kernels: []string{}, NoKernel: []string{}, Overridden: []string{}}
	for _, o := range req.Overrides {
		out.Overridden = append(out.Overridden, o.Dir+"/"+o.Lang)
	}
	for _, r := range req.Runtimes {
		out.Installed = append(out.Installed, r.Lang+"@"+r.Version)
		if r.Lang == "python" || r.Lang == "r" {
			out.Kernels = append(out.Kernels, r.Lang+"@"+r.Version)
		}
	}
	return out, nil
}
