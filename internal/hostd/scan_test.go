package hostd

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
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
	if ran[0] != "pct mount 40001" || ran[len(ran)-1] != "pct unmount 40001" {
		t.Errorf("ran %q", ran)
	}
	for _, line := range ran[1 : len(ran)-1] {
		if !strings.HasPrefix(line, "systemd-run ") || !strings.Contains(line, "ProtectSystem=strict") || !strings.Contains(line, "CapabilityBoundingSet=CAP_DAC_READ_SEARCH") {
			t.Errorf("a scanner reads a person's files outside the sandbox: %s", line)
		}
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
