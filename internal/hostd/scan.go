package hostd

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/hostapi"
)

// scanTemplate is scan_template: the vulnerability scan, the SBOM and the
// package lists of a team template (spec §12.16, §12.7). It runs what
// scripts/scan-template.sh runs, but sandboxed: the files are a person's, and
// the scanners parse them as root on the node.
func (s *Server) scanTemplate(w http.ResponseWriter, r *http.Request) {
	var req hostapi.ScanRequest
	if !decodeUpTo(w, r, agentapi.MaxSBOM+1<<10, &req) {
		return
	}
	if err := req.Check(); err != nil {
		refuse(w, r, http.StatusBadRequest, err.Error())
		return
	}
	if !s.scanning.TryLock() { // a scan takes minutes and gigabytes
		refuse(w, r, http.StatusConflict, "another template is being scanned on this node")
		return
	}
	defer s.scanning.Unlock()
	// A scan that iglu-hostd stopped in the middle of goes on without it, and
	// leaves the disk mounted.
	s.stopScans(r.Context())
	var out hostapi.TemplateScan
	if len(req.SBOM) > 0 {
		if err := s.scanSBOM(r.Context(), req.SBOM, &out); err != nil {
			slog.Error("hostd.sbom_unscanned", "error", err.Error())
			refuse(w, r, http.StatusInternalServerError, "the list of parts cannot be scanned")
			return
		}
		done(r, "vmid", req.VMID, "scanner", out.Scanner, "problem", out.Problem)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(out)
		return
	}
	rootfs, unmount, err := s.mountDisk(r.Context(), req.VMID)
	if err != nil && s.Run(r.Context(), "pct", "unmount", strconv.Itoa(req.VMID)) == nil {
		rootfs, unmount, err = s.mountDisk(r.Context(), req.VMID)
	}
	if err != nil {
		refuse(w, r, http.StatusBadGateway, "the container's disk cannot be mounted: "+err.Error())
		return
	}
	defer unmount()
	if out.Dpkg, out.Pip, err = installed(rootfs); err != nil {
		refuse(w, r, http.StatusUnprocessableEntity, "the installed packages cannot be read: "+err.Error())
		return
	}
	s.scan(r.Context(), rootfs, &out)
	done(r, "vmid", req.VMID, "scanner", out.Scanner, "problem", out.Problem)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

// scanSBOM looks the parts in a list up. The scanners' sandbox sees no file in
// /tmp but its own, and reads the folder that is iglu-hostd's alone.
func (s *Server) scanSBOM(ctx context.Context, sbom []byte, out *hostapi.TemplateScan) error {
	f, err := os.CreateTemp(filepath.Dir(s.Creds), "sbom-*.cdx.json")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	_, err = f.Write(sbom)
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	s.judge(ctx, out, [][]string{
		{"trivy", "sbom", "--quiet", "--skip-version-check", "--format", "json", f.Name()},
		{"grype", "sbom:" + f.Name(), "-o", "json", "-q"},
	})
	return nil
}

// scan runs the scanner and syft, those of them the node has.
func (s *Server) scan(ctx context.Context, rootfs string, out *hostapi.TemplateScan) {
	s.judge(ctx, out, [][]string{
		{"trivy", "rootfs", "--quiet", "--scanners", "vuln", "--skip-version-check", "--format", "json", rootfs},
		{"grype", "dir:" + rootfs, "-o", "json", "-q"},
	})
	if program, err := s.Look("syft"); err == nil {
		if out.SBOM, err = s.sandboxed(ctx, program, "dir:"+rootfs, "-o", "cyclonedx-json", "-q", "--base-path", rootfs); err != nil {
			slog.Warn("a template's SBOM was not made", "event", "hostd.sbom_failed", "error", err.Error())
		}
	}
}

// judge runs the first of the scanners that the node has.
func (s *Server) judge(ctx context.Context, out *hostapi.TemplateScan, scanners [][]string) {
	out.Problem = "the node has neither trivy nor grype"
	for _, c := range scanners {
		program, err := s.Look(c[0])
		if err != nil {
			continue
		}
		out.Scanner = c[0]
		if out.Report, err = s.sandboxed(ctx, program, c[1:]...); err != nil {
			slog.Warn("a template was not scanned", "event", "hostd.scan_failed", "scanner", c[0], "error", err.Error())
			out.Problem = c[0] + " failed: " + lastLine(err.Error())
		} else {
			out.Problem = ""
		}
		break
	}
}

// scanUnit begins the names of the scanners' units.
const scanUnit = "iglu-scan-"

// stopScans ends the scanners that still run. That there are none is fine.
func (s *Server) stopScans(ctx context.Context) {
	_ = s.Run(ctx, "systemctl", "stop", scanUnit+"*.service")
}

// scanCache is the scanners' own folder on the node, with their databases.
const scanCache = "iglu-scan"

// sandboxed runs a scanner as a unit of its own that may read every file and
// write only its cache (systemd.exec(5)), and returns the JSON it prints. The
// scanners fetch their database, so the network stays.
func (s *Server) sandboxed(ctx context.Context, program string, args ...string) (json.RawMessage, error) {
	run := []string{"--quiet", "--wait", "--pipe", "--collect", "--unit=" + scanUnit + filepath.Base(program)}
	for _, p := range []string{
		"NoNewPrivileges=yes", "CapabilityBoundingSet=CAP_DAC_READ_SEARCH", "ProtectSystem=strict", "ProtectHome=yes", "PrivateTmp=yes",
		"PrivateDevices=yes", "ProtectKernelTunables=yes", "ProtectControlGroups=yes", "RestrictSUIDSGID=yes", "InaccessiblePaths=-/etc/pve -/etc/iglu-hostd",
		"CacheDirectory=" + scanCache, "MemoryMax=4G", "Nice=10", "RuntimeMaxSec=" + strconv.Itoa(int(hostapi.ScanTimeout.Seconds())/2),
	} {
		run = append(run, "--property="+p)
	}
	cache := "/var/cache/" + scanCache
	env := []string{"HOME=" + cache, "XDG_CACHE_HOME=" + cache, "TRIVY_CACHE_DIR=" + cache + "/trivy", "GRYPE_DB_CACHE_DIR=" + cache + "/grype"}
	for _, k := range []string{"HTTPS_PROXY", "HTTP_PROXY", "NO_PROXY", "https_proxy", "http_proxy", "no_proxy"} {
		if v := os.Getenv(k); v != "" {
			env = append(env, k+"="+v)
		}
	}
	for _, e := range env {
		run = append(run, "--setenv="+e)
	}
	out, err := s.Output(ctx, "systemd-run", append(append(run, "--", program), args...)...)
	if err != nil {
		if ctx.Err() != nil { // only the command that waits for the unit ended
			s.stopScans(context.WithoutCancel(ctx))
		}
		return nil, err
	}
	if !json.Valid(out) {
		return nil, errors.New("its answer is not JSON")
	}
	return out, nil
}

func lastLine(text string) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	last := []rune(strings.TrimSpace(lines[len(lines)-1]))
	return string(last[:min(len(last), 300)])
}

// Look finds a scanner on the node.
func Look(name string) (string, error) { return exec.LookPath(name) }

// maxDpkgStatus bounds /var/lib/dpkg/status; a full desktop's is about 5 MB.
const maxDpkgStatus = 64 << 20

// pythonPackages are where a template's Python packages are: Iglu's own
// environment, the person's and the system's.
var pythonPackages = []struct{ dir, inside string }{
	{"opt/iglu/venv/lib", "site-packages"}, {"home/dev/.local/lib", "site-packages"}, {"usr/local/lib", "dist-packages"},
}

// installed lists the Debian and Python packages on a mounted disk. It reads
// files and runs nothing of the disk's.
func installed(rootfs string) (dpkg, pip []hostapi.TemplatePackage, err error) {
	root, err := os.OpenRoot(rootfs)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = root.Close() }()
	if dpkg, err = debian(root); err != nil {
		return nil, nil, err
	}
	pip = []hostapi.TemplatePackage{}
	for _, at := range pythonPackages {
		versions, err := list(root, at.dir)
		if err != nil {
			return nil, nil, err
		}
		for _, v := range versions {
			if !strings.HasPrefix(v, "python3") {
				continue
			}
			names, err := list(root, path.Join(at.dir, v, at.inside))
			if err != nil {
				return nil, nil, err
			}
			for _, n := range names {
				base, ok := strings.CutSuffix(n, ".dist-info")
				if i := strings.LastIndexByte(base, '-'); ok && i > 0 && i < len(base)-1 {
					pip = append(pip, hostapi.TemplatePackage{Name: base[:i], Version: base[i+1:]})
				}
			}
		}
	}
	return dpkg, tidy(pip), nil
}

// list names what is in a folder of the disk; a folder that is not there, or
// is a link that leads out, has nothing.
func list(root *os.Root, dir string) ([]string, error) {
	f, err := root.OpenFile(dir, os.O_RDONLY|syscall.O_NONBLOCK, 0) // a pipe there is not waited on
	if err != nil {
		return nil, nil //nolint:nilerr // absent, or not the folder it should be
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil || !info.IsDir() {
		return nil, err
	}
	return f.Readdirnames(-1)
}

// debian reads dpkg's status file: paragraphs of "Field: value" lines.
func debian(root *os.Root) ([]hostapi.TemplatePackage, error) {
	f, err := root.OpenFile("var/lib/dpkg/status", os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() {
		return nil, errors.Join(err, errors.New("dpkg's status is not a file"))
	}
	out := []hostapi.TemplatePackage{}
	var p hostapi.TemplatePackage
	var here bool
	add := func() {
		if here && p.Name != "" && p.Version != "" {
			out = append(out, p)
		}
		p, here = hostapi.TemplatePackage{}, false
	}
	sc := bufio.NewScanner(io.LimitReader(f, maxDpkgStatus))
	sc.Buffer(nil, 4<<20)
	for sc.Scan() {
		line := sc.Text()
		if line == "" {
			add()
			continue
		}
		field, value, _ := strings.Cut(line, ":") // a continuation line starts with a space
		value = strings.TrimSpace(value)
		switch field {
		case "Package":
			p.Name = value
		case "Version":
			p.Version = value
		case "Architecture":
			p.Arch = value
		case "Status":
			here = strings.HasSuffix(value, " installed")
		}
	}
	add()
	return tidy(out), sc.Err()
}

// maxPackages and maxPackageText bound what a disk can make Iglu keep.
const maxPackages, maxPackageText = 20_000, 200

func tidy(list []hostapi.TemplatePackage) []hostapi.TemplatePackage {
	list = slices.DeleteFunc(list, func(p hostapi.TemplatePackage) bool {
		return len(p.Name) > maxPackageText || len(p.Version) > maxPackageText || len(p.Arch) > maxPackageText
	})
	slices.SortFunc(list, func(a, b hostapi.TemplatePackage) int {
		return strings.Compare(a.Name+"\x00"+a.Version, b.Name+"\x00"+b.Version)
	})
	list = slices.Compact(list)
	return list[:min(len(list), maxPackages)]
}

// mountDisk mounts a stopped container's disk with pct and says where, and
// how to unmount it.
func (s *Server) mountDisk(ctx context.Context, id int) (rootfs string, unmount func(), err error) {
	vmid := strconv.Itoa(id)
	out, err := s.Output(ctx, "pct", "mount", vmid)
	if err != nil {
		return "", nil, err
	}
	// The Proxmox manual does not name the path (D-403), so read it, with its usual place to fall back on.
	rootfs = filepath.Join("/var/lib/lxc", vmid, "rootfs")
	if m := mounted.FindSubmatch(out); m != nil {
		rootfs = string(m[1])
	}
	return rootfs, func() {
		// The unmount outlives a caller who hangs up: a disk left mounted keeps the container locked.
		if err := s.Run(context.WithoutCancel(ctx), "pct", "unmount", vmid); err != nil {
			slog.ErrorContext(ctx, "hostd.unmount_failed", "vmid", id, "error", err.Error())
		}
	}, nil
}
