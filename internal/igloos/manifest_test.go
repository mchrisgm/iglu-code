package igloos

import (
	"encoding/json"
	"strings"
	"testing"
)

const manifest = `{"code-server": "4.96.4", "agent": "1.0.0",
  "dpkg": [{"name": "openssl", "version": "3.0.15-1~deb12u1", "arch": "amd64"}, {"name": "git", "version": "1:2.39.5-0+deb12u1", "arch": "amd64"}],
  "pip": [{"name": "Pandas", "version": "2.2.3"}]}`

func TestParseManifestKeepsTheBuildsPackageLists(t *testing.T) {
	m, err := ParseManifest(strings.NewReader(manifest))
	if err != nil {
		t.Fatal(err)
	}
	if m.CodeServer != "4.96.4" || len(m.Dpkg) != 2 || m.Pip[0].Name != "Pandas" {
		t.Errorf("manifest = %+v", m)
	}
	for _, bad := range []string{``, `[]`, `{"dpkg": "openssl"}`, `{"code-server": 4}`, `{"dpkg": [{"version": "1"}]}`} {
		if _, err := ParseManifest(strings.NewReader(bad)); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
	if _, err := ParseManifest(strings.NewReader(`{"dpkg": [], "x": "` + strings.Repeat("a", maxManifestBytes) + `"}`)); err == nil {
		t.Error("an oversized manifest was accepted")
	}
}

func TestSBOMFromManifestIsCycloneDXWithAPurlPerPackage(t *testing.T) {
	m, err := ParseManifest(strings.NewReader(manifest))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := SBOMFromManifest("base", "2026.12.1", m)
	if err != nil {
		t.Fatal(err)
	}
	var bom struct {
		BOMFormat, SpecVersion string
		Version                int
		Metadata               struct {
			Component struct{ Name, Version string }
		}
		Components []struct{ Type, Name, Version, Purl string }
	}
	if err := json.Unmarshal(raw, &bom); err != nil {
		t.Fatal(err)
	}
	if bom.BOMFormat != "CycloneDX" || bom.SpecVersion != "1.5" || bom.Version != 1 || bom.Metadata.Component.Name != "base" || bom.Metadata.Component.Version != "2026.12.1" {
		t.Errorf("header = %+v", bom)
	}
	var purls []string
	for _, c := range bom.Components {
		purls = append(purls, c.Purl)
	}
	want := "pkg:deb/debian/openssl@3.0.15-1~deb12u1?arch=amd64 pkg:deb/debian/git@1%3A2.39.5-0%2Bdeb12u1?arch=amd64 pkg:generic/code-server@4.96.4 pkg:pypi/pandas@2.2.3"
	if got := strings.Join(purls, " "); got != want {
		t.Errorf("purls\n got %s\nwant %s", got, want)
	}
}

func TestCheckSBOMAcceptsOnlyCycloneDXJSON(t *testing.T) {
	if err := CheckSBOM([]byte(`{"bomFormat": "CycloneDX", "specVersion": "1.6", "components": []}`)); err != nil {
		t.Errorf("a CycloneDX SBOM was refused: %v", err)
	}
	for _, bad := range []string{`{"spdxVersion": "SPDX-2.3"}`, `[]`, `not json`, `{"bomFormat": "CycloneDX"}`} {
		if err := CheckSBOM([]byte(bad)); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}
