package igloos

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"strings"
)

// maxManifestBytes bounds a package manifest; a data-plus build lists a few
// thousand packages, well under a megabyte.
const maxManifestBytes = 16 << 20

// Package is one installed package in a template's manifest.
type Package struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Arch    string `json:"arch,omitempty"`
}

// Manifest is what build-template.sh records of a build (spec §12.7): the
// Debian packages (dpkg-query), the Python packages (pip list) and the
// code-server and agent versions, and the workspace apps it ships (§12.15).
type Manifest struct {
	CodeServer string    `json:"code-server,omitempty"`
	Apps       []string  `json:"apps,omitempty"`
	Agent      string    `json:"agent,omitempty"`
	GPUDriver  string    `json:"gpu-driver,omitempty"` // the version of NVIDIA's libraries
	Dpkg       []Package `json:"dpkg"`
	Pip        []Package `json:"pip,omitempty"`
}

// driverVersion is how NVIDIA numbers its drivers.
var driverVersion = regexp.MustCompile(`^\d+(\.\d+){1,2}$`)

// ParseManifest reads a manifest and checks every package has a name.
func ParseManifest(r io.Reader) (Manifest, error) {
	raw, err := io.ReadAll(io.LimitReader(r, maxManifestBytes+1))
	if err != nil {
		return Manifest{}, err
	}
	if len(raw) > maxManifestBytes {
		return Manifest{}, fmt.Errorf("igloos: the manifest is over %d MiB", maxManifestBytes>>20)
	}
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return Manifest{}, fmt.Errorf("igloos: the manifest is not the JSON build-template.sh writes: %w", err)
	}
	if m.Dpkg == nil {
		return Manifest{}, errors.New("igloos: the manifest has no dpkg list")
	}
	if m.Apps != nil {
		if err := checkApps(m.Apps); err != nil {
			return Manifest{}, err
		}
	}
	if m.GPUDriver != "" && !driverVersion.MatchString(m.GPUDriver) {
		return Manifest{}, errors.New("igloos: the manifest's gpu-driver is a version, such as 580.105.08")
	}
	for _, p := range append(m.Dpkg, m.Pip...) {
		if p.Name == "" || p.Version == "" {
			return Manifest{}, errors.New("igloos: every package in the manifest needs a name and a version")
		}
	}
	return m, nil
}

type cdxComponent struct {
	Type    string `json:"type"`
	Name    string `json:"name"`
	Version string `json:"version"`
	Purl    string `json:"purl,omitempty"`
}

// SBOMFromManifest makes a CycloneDX 1.5 SBOM from a manifest, for hosts
// without syft (spec §12.7: "else a manifest-derived SBOM").
func SBOMFromManifest(id, version string, m Manifest) ([]byte, error) {
	purl := func(kind, ns, name, v, arch string) string {
		p := "pkg:" + kind + "/" + ns + url.PathEscape(name) + "@" + url.QueryEscape(v)
		if arch != "" {
			p += "?arch=" + url.QueryEscape(arch)
		}
		return p
	}
	components := []cdxComponent{}
	for _, p := range m.Dpkg {
		components = append(components, cdxComponent{"library", p.Name, p.Version, purl("deb", "debian/", p.Name, p.Version, p.Arch)})
	}
	if m.CodeServer != "" {
		components = append(components, cdxComponent{"application", "code-server", m.CodeServer, purl("generic", "", "code-server", m.CodeServer, "")})
	}
	for _, p := range m.Pip {
		// The purl spec lower-cases PyPI names and writes "_" as "-".
		name := strings.ReplaceAll(strings.ToLower(p.Name), "_", "-")
		components = append(components, cdxComponent{"library", p.Name, p.Version, purl("pypi", "", name, p.Version, "")})
	}
	return json.Marshal(map[string]any{
		"bomFormat": "CycloneDX", "specVersion": "1.5", "version": 1,
		"metadata":   map[string]any{"component": cdxComponent{Type: "container", Name: id, Version: version}},
		"components": components,
	})
}

// CheckSBOM accepts a CycloneDX JSON document, such as `syft -o cyclonedx-json` writes.
func CheckSBOM(raw []byte) error {
	var bom struct {
		BOMFormat   string          `json:"bomFormat"`
		SpecVersion string          `json:"specVersion"`
		Components  json.RawMessage `json:"components"`
	}
	if err := json.NewDecoder(bytes.NewReader(raw)).Decode(&bom); err != nil || bom.BOMFormat != "CycloneDX" || bom.SpecVersion == "" || bom.Components == nil {
		return errors.New("igloos: the SBOM is not CycloneDX JSON; make it with syft -o cyclonedx-json, or leave it out to derive one from the manifest")
	}
	return nil
}
