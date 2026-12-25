package hostd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/hostapi"
)

const dpkgStatus = `Package: bash
Status: install ok installed
Architecture: amd64
Version: 5.2.15-2+b7
Description: GNU Bourne Again SHell
 Version: not this one

Package: old-tool
Status: deinstall ok config-files
Architecture: all
Version: 1.0

Package: code-server
Status: install ok installed
Architecture: amd64
Version: 4.99.0
`

// templateDisk is a container's disk as pct mount shows it.
func templateDisk(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for name, text := range map[string]string{
		"var/lib/dpkg/status": dpkgStatus,
		"opt/iglu/venv/lib/python3.12/site-packages/pandas-2.2.3.dist-info/METADATA":           "",
		"opt/iglu/venv/lib/python3.12/site-packages/typing_extensions-4.12.2.dist-info/RECORD": "",
		"home/dev/.local/lib/python3.11/site-packages/QuantLib-1.36.dist-info/METADATA":        "",
		"opt/iglu/venv/lib/python3.12/site-packages/pandas/__init__.py":                        "",
	} {
		name = filepath.Join(root, name)
		if err := errors.Join(os.MkdirAll(filepath.Dir(name), 0o750), os.WriteFile(name, []byte(text), 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestScanTemplateRunsTheScannersInASandboxAndListsThePackages(t *testing.T) {
	root := templateDisk(t)
	s := server(t)
	s.Look = func(name string) (string, error) {
		if name == "grype" {
			return "", errors.New("not found")
		}
		return "/usr/bin/" + name, nil
	}
	var ran []string
	s.Run = func(_ context.Context, name string, args ...string) error {
		ran = append(ran, strings.Join(append([]string{name}, args...), " "))
		return nil
	}
	s.Output = func(_ context.Context, name string, args ...string) ([]byte, error) {
		line := strings.Join(append([]string{name}, args...), " ")
		ran = append(ran, line)
		switch {
		case name == "pct":
			return []byte("mounted CT 40001 in '" + root + "'\n"), nil
		case strings.Contains(line, "/usr/bin/trivy"):
			return []byte(`{"SchemaVersion":2,"Results":[]}`), nil
		case strings.Contains(line, "/usr/bin/syft"):
			return []byte(`{"bomFormat":"CycloneDX","specVersion":"1.6","components":[]}`), nil
		}
		return nil, errors.New("unexpected: " + line)
	}
	rec := post(t, s.Handler(), "scan_template", hostapi.ScanRequest{VMID: 40001})
	if rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	var got hostapi.TemplateScan
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Scanner != "trivy" || !strings.Contains(string(got.Report), "SchemaVersion") || !strings.Contains(string(got.SBOM), "CycloneDX") || got.Problem != "" {
		t.Errorf("scan %+v", got)
	}
	if want := []hostapi.TemplatePackage{{Name: "bash", Version: "5.2.15-2+b7", Arch: "amd64"}, {Name: "code-server", Version: "4.99.0", Arch: "amd64"}}; !slices.Equal(got.Dpkg, want) {
		t.Errorf("Debian packages %+v", got.Dpkg)
	}
	if want := []hostapi.TemplatePackage{{Name: "QuantLib", Version: "1.36"}, {Name: "pandas", Version: "2.2.3"}, {Name: "typing_extensions", Version: "4.12.2"}}; !slices.Equal(got.Pip, want) {
		t.Errorf("Python packages %+v", got.Pip)
	}
	// What a scan that was cut short left running goes first.
	if ran[0] != "systemctl stop iglu-scan-*.service" || ran[1] != "pct mount 40001" || ran[len(ran)-1] != "pct unmount 40001" {
		t.Errorf("ran %q", ran)
	}
	if last := ran[len(ran)-2]; !strings.Contains(last, "--base-path "+root) {
		t.Errorf("syft may follow the disk's links to the node's files: %s", last)
	}
	for _, line := range ran[2 : len(ran)-1] {
		if !strings.HasPrefix(line, "systemd-run ") || !strings.Contains(line, "ProtectSystem=strict") || !strings.Contains(line, "CapabilityBoundingSet=CAP_DAC_READ_SEARCH") {
			t.Errorf("a scanner reads a person's files outside the sandbox: %s", line)
		}
	}
}

// The disk of a virtual machine is a person's file system, so the node does not
// mount it: the scanner looks the list of its parts up.
func TestScanTemplateLooksAListOfPartsUp(t *testing.T) {
	s := server(t)
	s.Look = func(n string) (string, error) { return "/usr/bin/" + n, nil }
	s.Run = func(context.Context, string, ...string) error { return nil }
	const parts = `{"bomFormat":"CycloneDX","specVersion":"1.6","components":[{"name":"log4j-core"}]}`
	var ran []string
	s.Output = func(_ context.Context, name string, args ...string) ([]byte, error) {
		ran = append(ran, name+" "+strings.Join(args, " "))
		if read, err := os.ReadFile(args[len(args)-1]); err != nil || string(read) != parts { //nolint:gosec // the file that scan wrote
			t.Errorf("the scanner reads %s, %v", read, err)
		}
		return []byte(`{"SchemaVersion":2,"Results":[]}`), nil
	}
	rec := post(t, s.Handler(), "scan_template", hostapi.ScanRequest{VMID: 40001, SBOM: json.RawMessage(parts)})
	var got hostapi.TemplateScan
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || got.Scanner != "trivy" || got.Problem != "" || len(got.Report) == 0 {
		t.Fatalf("%d %s, %v", rec.Code, rec.Body, err)
	}
	if len(ran) != 1 || !strings.HasPrefix(ran[0], "systemd-run ") || !strings.Contains(ran[0], "/usr/bin/trivy sbom ") {
		t.Errorf("ran %q", ran)
	}
	if left, err := filepath.Glob(filepath.Join(filepath.Dir(s.Creds), "sbom-*")); err != nil || len(left) != 0 {
		t.Errorf("left behind: %q, %v", left, err)
	}
}

// systemd runs the scanner, so it goes on when its caller is gone, and a disk
// that is being read cannot be unmounted: the template would stay locked.
func TestScanTemplateStopsWithItsCaller(t *testing.T) {
	root := templateDisk(t)
	s := server(t)
	s.Look = func(n string) (string, error) { return "/usr/bin/" + n, nil }
	ctx, hangUp := context.WithCancel(context.Background())
	var ran []string
	s.Run = func(ctx context.Context, name string, args ...string) error {
		if ctx.Err() == nil {
			ran = append(ran, name+" "+args[0])
		}
		return nil
	}
	s.Output = func(ctx context.Context, name string, _ ...string) ([]byte, error) {
		if name == "pct" {
			return []byte("mounted CT 40001 in '" + root + "'\n"), nil
		}
		hangUp()
		return nil, ctx.Err()
	}
	body, err := json.Marshal(hostapi.ScanRequest{VMID: 40001})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/scan_template", bytes.NewReader(body))
	s.scanTemplate(httptest.NewRecorder(), req)
	if n := len(ran); n < 3 || ran[n-2] != "systemctl stop" || ran[n-1] != "pct unmount" {
		t.Errorf("ran %q", ran)
	}
}

// A disk that an earlier scan left mounted, because iglu-hostd stopped, is
// taken over.
func TestScanTemplateTakesOverAMountedDisk(t *testing.T) {
	root := templateDisk(t)
	s := server(t)
	s.Look = func(string) (string, error) { return "", errors.New("not found") }
	mounted := true
	s.Run = func(_ context.Context, name string, _ ...string) error {
		mounted = mounted && name != "pct"
		return nil
	}
	s.Output = func(context.Context, string, ...string) ([]byte, error) {
		if mounted {
			return nil, errors.New("CT is locked (mounted)")
		}
		return []byte("mounted CT 40001 in '" + root + "'\n"), nil
	}
	if rec := post(t, s.Handler(), "scan_template", hostapi.ScanRequest{VMID: 40001}); rec.Code != http.StatusOK {
		t.Errorf("%d %s", rec.Code, rec.Body)
	}
}

// A node without a scanner, or one whose database cannot be fetched, still
// lists the packages: the owners decide without a scan.
func TestScanTemplateSaysWhenThereIsNoScan(t *testing.T) {
	root := templateDisk(t)
	for name, tc := range map[string]struct {
		look    func(string) (string, error)
		scanner string
		problem string
	}{
		"no scanner":            {func(string) (string, error) { return "", errors.New("not found") }, "", "neither trivy nor grype"},
		"the scanner failed":    {func(n string) (string, error) { return "/usr/bin/" + n, nil }, "trivy", "database"},
		"an answer not in JSON": {func(n string) (string, error) { return "/opt/" + n, nil }, "trivy", "JSON"},
	} {
		t.Run(name, func(t *testing.T) {
			s := server(t)
			s.Look = tc.look
			s.Run = func(context.Context, string, ...string) error { return nil }
			s.Output = func(_ context.Context, name string, args ...string) ([]byte, error) {
				if name == "pct" {
					return []byte("mounted CT 40001 in '" + root + "'\n"), nil
				}
				if strings.Contains(strings.Join(args, " "), "/opt/") {
					return []byte("Killed"), nil
				}
				return nil, errors.New("exit status 1: the vulnerability database cannot be downloaded")
			}
			rec := post(t, s.Handler(), "scan_template", hostapi.ScanRequest{VMID: 40001})
			var got hostapi.TemplateScan
			if err := json.Unmarshal(rec.Body.Bytes(), &got); rec.Code != http.StatusOK || err != nil {
				t.Fatalf("%d %s", rec.Code, rec.Body)
			}
			if got.Scanner != tc.scanner || got.Report != nil || !strings.Contains(got.Problem, tc.problem) || len(got.Dpkg) != 2 {
				t.Errorf("%+v", got)
			}
		})
	}
}

func TestScanTemplateRefusals(t *testing.T) {
	s := server(t)
	s.Output = func(context.Context, string, ...string) ([]byte, error) { return nil, errors.New("CT is locked") }
	s.Run = func(context.Context, string, ...string) error { return errors.New("it is not mounted") }
	if rec := post(t, s.Handler(), "scan_template", hostapi.ScanRequest{VMID: 7}); rec.Code != http.StatusBadRequest {
		t.Errorf("a vmid below 100: %d", rec.Code)
	}
	if rec := post(t, s.Handler(), "scan_template", hostapi.ScanRequest{VMID: 40001}); rec.Code != http.StatusBadGateway {
		t.Errorf("a disk that does not mount: %d", rec.Code)
	}
	s.scanning.Lock()
	defer s.scanning.Unlock()
	if rec := post(t, s.Handler(), "scan_template", hostapi.ScanRequest{VMID: 40001}); rec.Code != http.StatusConflict {
		t.Errorf("a second scan at once: %d", rec.Code)
	}
}

// The disk is a person's: a link in it never leads the reader to the node.
func TestScanTemplateNeverFollowsALinkOutOfTheDisk(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	if err := errors.Join(
		os.MkdirAll(filepath.Join(root, "var/lib/dpkg"), 0o750),
		os.WriteFile(filepath.Join(outside, "status"), []byte(dpkgStatus), 0o600),
		os.Symlink(filepath.Join(outside, "status"), filepath.Join(root, "var/lib/dpkg/status")),
	); err != nil {
		t.Fatal(err)
	}
	if got, _, err := installed(root); err == nil {
		t.Errorf("read %+v from outside the disk", got)
	}
}

// A pipe where a file should be would hold the scan, and the node's only turn,
// for ever.
func TestScanTemplateDoesNotWaitOnAPipe(t *testing.T) {
	root := templateDisk(t)
	status, lib := filepath.Join(root, "var/lib/dpkg/status"), filepath.Join(root, "home/dev/.local/lib")
	if err := errors.Join(os.RemoveAll(lib), syscall.Mkfifo(lib, 0o600)); err != nil {
		t.Fatal(err)
	}
	if dpkg, pip, err := installed(root); err != nil || len(dpkg) != 2 || len(pip) != 2 {
		t.Errorf("%v %v %v", dpkg, pip, err)
	}
	if err := errors.Join(os.Remove(status), syscall.Mkfifo(status, 0o600)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := installed(root); err == nil {
		t.Error("a pipe was read as dpkg's status")
	}
}
