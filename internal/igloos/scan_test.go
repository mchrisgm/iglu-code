package igloos

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// trivyReport is `trivy rootfs --format json` cut down to what Iglu reads.
const trivyReport = `{"SchemaVersion": 2, "ArtifactName": "/var/lib/lxc/9000/rootfs", "Results": [
  {"Target": "debian 12.8", "Class": "os-pkgs", "Type": "debian", "Vulnerabilities": [
    {"VulnerabilityID": "CVE-2024-0001", "PkgName": "openssl", "InstalledVersion": "3.0.11-1", "FixedVersion": "3.0.15-1", "Severity": "CRITICAL"},
    {"VulnerabilityID": "CVE-2024-0002", "PkgName": "zlib1g", "InstalledVersion": "1.2.13", "FixedVersion": "", "Severity": "CRITICAL"},
    {"VulnerabilityID": "CVE-2024-0003", "PkgName": "curl", "InstalledVersion": "7.88.1", "FixedVersion": "7.88.1-10+deb12u8", "Severity": "HIGH"},
    {"VulnerabilityID": "CVE-2024-0003", "PkgName": "curl", "InstalledVersion": "7.88.1", "FixedVersion": "7.88.1-10+deb12u8", "Severity": "HIGH"}
  ]},
  {"Target": "Python", "Class": "lang-pkgs", "Type": "python-pkg", "Vulnerabilities": [
    {"VulnerabilityID": "CVE-2024-0004", "PkgName": "jinja2", "InstalledVersion": "3.1.2", "FixedVersion": "3.1.5", "Severity": "MEDIUM"},
    {"VulnerabilityID": "CVE-2024-0005", "PkgName": "odd", "InstalledVersion": "1", "Severity": "WHATEVER"}
  ]},
  {"Target": "nothing found"}
]}`

func TestSummariseTrivyCountsBySeverityAndKeepsTheWorstFirst(t *testing.T) {
	sum, err := SummariseTrivy(strings.NewReader(trivyReport))
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(sum.Counts, sum.Fixable); got != "map[critical:2 high:1 medium:1 unknown:1] map[critical:1 high:1 medium:1]" {
		t.Errorf("counts and fixable = %s", got)
	}
	// Worst first; within a severity the ones with a fix come first.
	var order []string
	for _, c := range sum.Top {
		order = append(order, c.ID)
	}
	if got := strings.Join(order, " "); got != "CVE-2024-0001 CVE-2024-0002 CVE-2024-0003 CVE-2024-0004 CVE-2024-0005" {
		t.Errorf("top = %s", got)
	}
	if top := sum.Top[0]; top.Package != "openssl" || top.Installed != "3.0.11-1" || top.Fixed != "3.0.15-1" || top.Severity != "critical" {
		t.Errorf("top[0] = %+v", top)
	}

	var many strings.Builder
	many.WriteString(`{"SchemaVersion": 2, "Results": [{"Target": "t", "Vulnerabilities": [`)
	for i := range 30 {
		fmt.Fprintf(&many, `%s{"VulnerabilityID": "CVE-2025-%04d", "PkgName": "p", "InstalledVersion": "1", "Severity": "LOW"}`, map[bool]string{true: ",", false: ""}[i > 0], i)
	}
	many.WriteString(`]}]}`)
	if sum, err := SummariseTrivy(strings.NewReader(many.String())); err != nil || len(sum.Top) != 20 || sum.Counts["low"] != 30 {
		t.Errorf("30 findings gave %d listed, %v, %v", len(sum.Top), sum.Counts, err)
	}

	for _, bad := range []string{``, `[]`, `{"matches": []}`, `{"SchemaVersion": 2`} {
		if _, err := SummariseTrivy(strings.NewReader(bad)); err == nil {
			t.Errorf("%q was read as a Trivy report", bad)
		}
	}
}

func TestImportScanStoresTheSummaryAndDeprecatesAVersionWithAFixableFindingAtTheThreshold(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	f.templates(t,
		store.UpsertTemplateParams{ID: "base", Version: "1", Name: "Base", Flavour: "base", Status: "current", Vmid: 9000},
		store.UpsertTemplateParams{ID: "base", Version: "2", Name: "Base", Flavour: "base", Status: "blocked", Vmid: 9001})
	sum, err := SummariseTrivy(strings.NewReader(trivyReport))
	if err != nil {
		t.Fatal(err)
	}
	status := func(version string) (status string, critical int, scanned bool) {
		t.Helper()
		if err := f.pool.QueryRow(ctx, `SELECT status, coalesce((vuln_summary_json->'counts'->>'critical')::int, 0), scanned_at IS NOT NULL
			FROM templates WHERE id = 'base' AND version = $1`, version).Scan(&status, &critical, &scanned); err != nil {
			t.Fatal(err)
		}
		return
	}

	// "none" never deprecates; the summary is stored all the same.
	if dep, err := ImportScan(ctx, f.pool, "none", "base", "1", sum); err != nil || dep {
		t.Fatalf("threshold none: %v %v", dep, err)
	}
	if s, critical, scanned := status("1"); s != "current" || critical != 2 || !scanned {
		t.Errorf("after the first import: %s %d %v", s, critical, scanned)
	}
	// An unfixable critical finding alone does not count (spec: "with a fix available").
	unfixable := ScanSummary{Counts: map[string]int{"critical": 1}, Fixable: map[string]int{}}
	if dep, err := ImportScan(ctx, f.pool, "critical", "base", "1", unfixable); err != nil || dep {
		t.Errorf("unfixable: %v %v", dep, err)
	}
	// A fixable high finding counts at "high" and above it at "medium".
	high := ScanSummary{Counts: map[string]int{"high": 1}, Fixable: map[string]int{"high": 1}}
	if dep, err := ImportScan(ctx, f.pool, "critical", "base", "1", high); err != nil || dep {
		t.Errorf("high under a critical threshold: %v %v", dep, err)
	}
	if dep, err := ImportScan(ctx, f.pool, "medium", "base", "1", high); err != nil || !dep {
		t.Errorf("high under a medium threshold: %v %v", dep, err)
	}
	if s, _, _ := status("1"); s != "deprecated" {
		t.Errorf("status = %s", s)
	}
	// Already deprecated or blocked: nothing to report again, and blocked stays blocked.
	if dep, err := ImportScan(ctx, f.pool, "critical", "base", "1", sum); err != nil || dep {
		t.Errorf("a second scan: %v %v", dep, err)
	}
	if dep, err := ImportScan(ctx, f.pool, "critical", "base", "2", sum); err != nil || dep {
		t.Errorf("a blocked version: %v %v", dep, err)
	}
	if s, critical, _ := status("2"); s != "blocked" || critical != 2 {
		t.Errorf("blocked version: %s %d", s, critical)
	}
	if _, err := ImportScan(ctx, f.pool, "critical", "base", "9", sum); refusal(err) != "not_found" {
		t.Errorf("a missing version: %v", err)
	}
}

// grypeReport is `grype dir:ROOTFS -o json` (grype 0.124) cut down to what Iglu reads.
const grypeReport = `{"matches": [
  {"vulnerability": {"id": "GHSA-462w-v97r-4m45", "severity": "High", "fix": {"versions": ["2.10.1"], "state": "fixed"}},
   "artifact": {"name": "jinja2", "version": "2.10", "type": "python"}},
  {"vulnerability": {"id": "GHSA-462w-v97r-4m45", "severity": "High", "fix": {"versions": ["2.10.1"], "state": "fixed"}},
   "artifact": {"name": "jinja2", "version": "2.10", "type": "python"}},
  {"vulnerability": {"id": "CVE-2024-0002", "severity": "Critical", "fix": {"versions": [], "state": "not-fixed"}},
   "artifact": {"name": "zlib1g", "version": "1.2.13", "type": "deb"}},
  {"vulnerability": {"id": "CVE-2024-0006", "severity": "Negligible", "fix": {"versions": [], "state": "wont-fix"}},
   "artifact": {"name": "tar", "version": "1.34", "type": "deb"}}
], "source": {"type": "directory"}, "descriptor": {"name": "grype", "version": "0.124.0"}}`

func TestSummariseScanReadsGrypeToo(t *testing.T) {
	sum, err := SummariseScan(strings.NewReader(grypeReport))
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(sum.Scanner, " ", sum.Counts, " ", sum.Fixable); got != "grype map[critical:1 high:1 low:1] map[high:1]" {
		t.Errorf("summary = %s", got)
	}
	if c := sum.Top[1]; c.ID != "GHSA-462w-v97r-4m45" || c.Package != "jinja2" || c.Installed != "2.10" || c.Fixed != "2.10.1" || c.Severity != "high" {
		t.Errorf("top[1] = %+v", c)
	}
	if sum, err := SummariseScan(strings.NewReader(trivyReport)); err != nil || sum.Scanner != "trivy" {
		t.Errorf("trivy through SummariseScan: %+v %v", sum, err)
	}
	for _, bad := range []string{`{}`, `{"matches": "x"}`, `[]`} {
		if _, err := SummariseScan(strings.NewReader(bad)); err == nil {
			t.Errorf("%q was read as a scan", bad)
		}
	}
}
