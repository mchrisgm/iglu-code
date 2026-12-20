package igloos

import (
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
		return ScanSummary{}, errors.New("igloos: the scan is not a Trivy JSON report (it has no SchemaVersion); run trivy with --format json")
	}
	sum := ScanSummary{Scanner: "trivy", Counts: map[string]int{}, Fixable: map[string]int{}, Top: []CVE{}}
	seen := map[[2]string]bool{}
	for _, result := range report.Results {
		for _, v := range result.Vulnerabilities {
			// One package in two layers or targets is one finding.
			if key := [2]string{v.VulnerabilityID, v.PkgName}; seen[key] {
				continue
			} else {
				seen[key] = true
			}
			severity := strings.ToLower(v.Severity)
			if !slices.Contains(Severities, severity) {
				severity = "unknown"
			}
			sum.Counts[severity]++
			if v.FixedVersion != "" {
				sum.Fixable[severity]++
			}
			sum.Top = append(sum.Top, CVE{ID: v.VulnerabilityID, Package: v.PkgName, Installed: v.InstalledVersion, Fixed: v.FixedVersion, Severity: severity})
		}
	}
	slices.SortFunc(sum.Top, func(a, b CVE) int {
		return cmp.Or(
			cmp.Compare(slices.Index(Severities, b.Severity), slices.Index(Severities, a.Severity)),
			cmp.Compare(b2i(b.Fixed != ""), b2i(a.Fixed != "")),
			cmp.Compare(a.ID, b.ID), cmp.Compare(a.Package, b.Package))
	})
	sum.Top = sum.Top[:min(len(sum.Top), topCVEs)]
	return sum, nil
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
	was, err := store.New(pool).StoreTemplateScan(ctx, store.StoreTemplateScanParams{ID: id, Version: version, Summary: raw, Deprecate: over})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, &Refusal{Code: "not_found", Message: "There is no version " + version + " of template " + id + "."}
	}
	if err != nil {
		return false, fmt.Errorf("igloos: store template scan: %w", err)
	}
	return over && was == "current", nil
}
