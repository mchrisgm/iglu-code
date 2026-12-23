package igloos

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// Severities are the vulnerability severities, least first. VulnThresholds
// adds "none" for the setting that never deprecates.
var Severities = []string{"unknown", "low", "medium", "high", "critical"}

// topCVEs is how many findings a summary lists (spec §12.7).
const topCVEs = 20

// CVE is one finding of a template scan.
type CVE struct {
	ID        string `json:"id"`
	Package   string `json:"package"`
	Installed string `json:"installed"`
	Fixed     string `json:"fixed"` // empty when no fixed version exists yet
	Severity  string `json:"severity"`
}

// ScanSummary is what Iglu keeps of a template scan: how many findings of
// each severity, how many of those have a fix, and the worst twenty.
type ScanSummary struct {
	Scanner string         `json:"scanner"`
	Counts  map[string]int `json:"counts"`
	Fixable map[string]int `json:"fixable"`
	Top     []CVE          `json:"top"`
}

// SummariseScan reads the JSON report of `trivy rootfs --format json` or
// `grype dir:ROOTFS -o json`, whichever it is.
func SummariseScan(r io.Reader) (ScanSummary, error) {
	raw, err := io.ReadAll(r)
	if err != nil {
		return ScanSummary{}, err
	}
	var probe struct {
		SchemaVersion int
		Matches       json.RawMessage `json:"matches"`
	}
	if err := json.Unmarshal(raw, &probe); err != nil {
		return ScanSummary{}, fmt.Errorf("igloos: the scan is not a JSON report: %w", err)
	}
	if probe.Matches != nil && probe.SchemaVersion == 0 {
		return summariseGrype(raw)
	}
	return SummariseTrivy(bytes.NewReader(raw))
}

// SummariseTrivy reads the JSON report of `trivy rootfs --format json`.
func SummariseTrivy(r io.Reader) (ScanSummary, error) {
	var report struct {
		SchemaVersion int
		Results       []struct {
			Vulnerabilities []struct {
				VulnerabilityID, PkgName, InstalledVersion, FixedVersion, Severity string
			}
		}
	}
	if err := json.NewDecoder(r).Decode(&report); err != nil {
		return ScanSummary{}, fmt.Errorf("igloos: the scan is not a JSON report: %w", err)
	}
	if report.SchemaVersion == 0 {
		return ScanSummary{}, errors.New("igloos: the scan is neither a Trivy nor a Grype JSON report; run trivy with --format json or grype with -o json")
	}
	var found []CVE
	for _, result := range report.Results {
		for _, v := range result.Vulnerabilities {
			found = append(found, CVE{ID: v.VulnerabilityID, Package: v.PkgName, Installed: v.InstalledVersion, Fixed: v.FixedVersion, Severity: v.Severity})
		}
	}
	return summarise("trivy", found), nil
}

// summariseGrype reads grype's JSON: matches[] with vulnerability.{id,
// severity, fix.{versions, state}} and artifact.{name, version}.
func summariseGrype(raw []byte) (ScanSummary, error) {
	var report struct {
		Matches []struct {
			Vulnerability struct {
				ID, Severity string
				Fix          struct {
					Versions []string
					State    string
				}
			}
			Artifact struct{ Name, Version string }
		} `json:"matches"`
	}
	if err := json.Unmarshal(raw, &report); err != nil {
		return ScanSummary{}, fmt.Errorf("igloos: the scan is not a Grype JSON report: %w", err)
	}
	found := make([]CVE, 0, len(report.Matches))
	for _, m := range report.Matches {
		c := CVE{ID: m.Vulnerability.ID, Package: m.Artifact.Name, Installed: m.Artifact.Version, Severity: m.Vulnerability.Severity}
		if m.Vulnerability.Fix.State == "fixed" && len(m.Vulnerability.Fix.Versions) > 0 {
			c.Fixed = strings.Join(m.Vulnerability.Fix.Versions, ", ")
		}
		if strings.EqualFold(c.Severity, "negligible") { // grype's step below low
			c.Severity = "low"
		}
		found = append(found, c)
	}
	return summarise("grype", found), nil
}

// summarise counts findings by severity and keeps the worst twenty.
func summarise(scanner string, found []CVE) ScanSummary {
	sum := ScanSummary{Scanner: scanner, Counts: map[string]int{}, Fixable: map[string]int{}, Top: []CVE{}}
	seen := map[[2]string]bool{}
	for _, c := range found {
		// One package found in two places or targets is one finding.
		key := [2]string{c.ID, c.Package}
		if seen[key] {
			continue
		}
		seen[key] = true
		c.Severity = strings.ToLower(c.Severity)
		if !slices.Contains(Severities, c.Severity) {
			c.Severity = "unknown"
		}
		sum.Counts[c.Severity]++
		if c.Fixed != "" {
			sum.Fixable[c.Severity]++
		}
		sum.Top = append(sum.Top, c)
	}
	slices.SortFunc(sum.Top, func(a, b CVE) int {
		return cmp.Or(
			cmp.Compare(slices.Index(Severities, b.Severity), slices.Index(Severities, a.Severity)),
			cmp.Compare(b2i(b.Fixed != ""), b2i(a.Fixed != "")),
			cmp.Compare(a.ID, b.ID), cmp.Compare(a.Package, b.Package))
	})
	sum.Top = sum.Top[:min(len(sum.Top), topCVEs)]
	return sum
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// OverThreshold says whether the summary has a finding with a fix available
// at the threshold severity or worse. The threshold "none" is never reached.
func (s ScanSummary) OverThreshold(threshold string) bool {
	at := slices.Index(Severities, threshold)
	if at < 1 { // none, or not a severity; "unknown" is not a threshold
		return false
	}
	for _, severity := range Severities[at:] {
		if s.Fixable[severity] > 0 {
			return true
		}
	}
	return false
}

// ImportScan stores a version's scan summary. A current version over the
// threshold (templates.vuln_block_severity) becomes deprecated, and
// deprecated reports that it did, so the caller can alert admins once.
// Blocking stays an admin's decision (spec §12.7).
func ImportScan(ctx context.Context, pool *pgxpool.Pool, threshold, id, version string, sum ScanSummary) (deprecated bool, err error) {
	raw, err := json.Marshal(sum)
	if err != nil {
		return false, err
	}
	over := sum.OverThreshold(threshold)
	was, err := store.New(pool).StoreTemplateScan(ctx, store.StoreTemplateScanParams{ID: id, Version: version, Summary: raw, Deprecate: over, Note: "A scan found vulnerabilities that have a fix available."})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, &Refusal{Code: "not_found", Message: "There is no version " + version + " of template " + id + "."}
	}
	if err != nil {
		return false, fmt.Errorf("igloos: store template scan: %w", err)
	}
	return over && was == "current", nil
}
