package configio

import (
	"archive/zip"
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"sort"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

// SchemaVersion is the bundle layout this Iglu writes.
const SchemaVersion = 1

// Manifest describes a bundle. It is signed; the signature is in
// manifest.sig beside it.
type Manifest struct {
	IgluVersion   string         `json:"iglu_version" yaml:"iglu_version"`
	SchemaVersion int            `json:"schema_version" yaml:"schema_version"`
	ExportedAt    time.Time      `json:"exported_at" yaml:"exported_at"`
	Exporter      Person         `json:"exporter" yaml:"exporter"`
	Selection     Selection      `json:"selection" yaml:"selection"`
	Format        string         `json:"format" yaml:"format"`
	Counts        map[string]int `json:"counts" yaml:"counts"`
	Files         []FileHash     `json:"files" yaml:"files"`
	Signature     SignatureKey   `json:"signature" yaml:"signature"`
}

// Person is who exported, by name and UPN.
type Person struct {
	Name string `json:"name" yaml:"name"`
	UPN  string `json:"upn,omitempty" yaml:"upn,omitempty"`
}

// FileHash is one file of the bundle and its SHA-256.
type FileHash struct {
	Path   string `json:"path" yaml:"path"`
	SHA256 string `json:"sha256" yaml:"sha256"`
}

// SignatureKey names the key that signed the manifest.
type SignatureKey struct {
	Algorithm string `json:"algorithm" yaml:"algorithm"`
	KeyID     string `json:"key_id" yaml:"key_id"`
	PublicKey string `json:"public_key" yaml:"public_key"`
}

// file is one object to write, before encoding.
type file struct {
	kind, path string // path without its extension
	object     any
}

// encode writes v as YAML or JSON.
func encode(format string, v any) ([]byte, error) {
	if format == "json" {
		b, err := json.MarshalIndent(v, "", "  ")
		return append(b, '\n'), err
	}
	var buf bytes.Buffer
	e := yaml.NewEncoder(&buf)
	e.SetIndent(2)
	if err := e.Encode(v); err != nil {
		return nil, err
	}
	return buf.Bytes(), e.Close()
}

// write zips the files with their signed manifest. Every entry carries the
// export time, so the same configuration exported at the same moment gives
// the same bytes.
func write(m Manifest, files []file, key Key) ([]byte, error) {
	ext := "." + m.Format
	sort.Slice(files, func(i, j int) bool { return files[i].path < files[j].path })
	bodies := make([][]byte, len(files))
	m.Counts = map[string]int{}
	m.Files = make([]FileHash, len(files))
	for i, f := range files {
		b, err := encode(m.Format, f.object)
		if err != nil {
			return nil, fmt.Errorf("configio: %s: %w", f.path, err)
		}
		sum := sha256.Sum256(b)
		bodies[i] = b
		m.Files[i] = FileHash{Path: f.path + ext, SHA256: hex.EncodeToString(sum[:])}
		m.Counts[f.kind]++
	}
	return pack(m, bodies, &key)
}

// pack zips m and the files it lists, whose bodies are in the same order,
// signed with key; without one the bundle reads as unsigned.
func pack(m Manifest, bodies [][]byte, key *Key) ([]byte, error) {
	ext := "." + m.Format
	if key != nil {
		m.Signature = SignatureKey{Algorithm: "ed25519", KeyID: key.ID, PublicKey: base64.StdEncoding.EncodeToString(key.Public)}
	}
	manifest, err := encode(m.Format, m)
	if err != nil {
		return nil, fmt.Errorf("configio: manifest: %w", err)
	}

	var out bytes.Buffer
	z := zip.NewWriter(&out)
	add := func(name string, body []byte) error {
		w, err := z.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate, Modified: m.ExportedAt})
		if err != nil {
			return err
		}
		_, err = w.Write(body)
		return err
	}
	if err := add("manifest"+ext, manifest); err != nil {
		return nil, err
	}
	if key != nil {
		signature := base64.StdEncoding.EncodeToString(ed25519.Sign(key.private, manifest)) + "\n"
		if err := add("manifest.sig", []byte(signature)); err != nil {
			return nil, err
		}
	}
	for i, f := range m.Files {
		if err := add(f.Path, bodies[i]); err != nil {
			return nil, err
		}
	}
	if err := z.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// Limits on a bundle read back, so an upload cannot exhaust memory.
const (
	maxFiles    = 20000
	maxFileSize = 8 << 20
	maxTotal    = 256 << 20
)

// Read opens a bundle, checks every file against the manifest and the
// manifest against its signature. It returns the manifest, the files by
// path, and whether the signature is good for the public key the manifest
// names; the caller decides whether it trusts that key.
func Read(bundle []byte) (Manifest, map[string][]byte, bool, error) {
	var m Manifest
	z, err := zip.NewReader(bytes.NewReader(bundle), int64(len(bundle)))
	if err != nil {
		return m, nil, false, fmt.Errorf("configio: not a zip file: %w", err)
	}
	if len(z.File) > maxFiles {
		return m, nil, false, fmt.Errorf("configio: more than %d files", maxFiles)
	}
	files := map[string][]byte{}
	total := 0
	for _, f := range z.File {
		name := f.Name
		if name != path.Clean(name) || strings.HasPrefix(name, "/") || strings.HasPrefix(name, "../") || strings.Contains(name, "\\") {
			return m, nil, false, fmt.Errorf("configio: unsafe file name %q", name)
		}
		if f.FileInfo().IsDir() {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return m, nil, false, fmt.Errorf("configio: %s: %w", name, err)
		}
		limit := maxFileSize
		if strings.HasPrefix(name, starterPacks) {
			limit = 4 * maxFileSize // a 20 MB starter in base64
		}
		body, err := io.ReadAll(io.LimitReader(rc, int64(limit)+1))
		_ = rc.Close()
		if err != nil {
			return m, nil, false, fmt.Errorf("configio: %s: %w", name, err)
		}
		if total += len(body); len(body) > limit || total > maxTotal {
			return m, nil, false, errors.New("configio: the bundle is too large")
		}
		if _, dup := files[name]; dup {
			return m, nil, false, fmt.Errorf("configio: %s appears twice", name)
		}
		files[name] = body
	}
	raw, format := files["manifest.yaml"], "yaml"
	if raw == nil {
		raw, format = files["manifest.json"], "json"
	}
	if raw == nil {
		return m, nil, false, errors.New("configio: the bundle has no manifest")
	}
	if format == "json" {
		err = json.Unmarshal(raw, &m)
	} else {
		err = yaml.Unmarshal(raw, &m)
	}
	if err != nil {
		return m, nil, false, fmt.Errorf("configio: manifest: %w", err)
	}
	listed := map[string]bool{"manifest." + format: true, "manifest.sig": true}
	for _, f := range m.Files {
		body, ok := files[f.Path]
		if !ok {
			return m, nil, false, fmt.Errorf("configio: %s is in the manifest but not the bundle", f.Path)
		}
		sum := sha256.Sum256(body)
		if hex.EncodeToString(sum[:]) != f.SHA256 {
			return m, nil, false, fmt.Errorf("configio: %s does not match its checksum", f.Path)
		}
		listed[f.Path] = true
	}
	for name := range files {
		if !listed[name] {
			return m, nil, false, fmt.Errorf("configio: %s is not in the manifest", name)
		}
	}
	signed := false
	public, err1 := base64.StdEncoding.DecodeString(m.Signature.PublicKey)
	signature, err2 := base64.StdEncoding.DecodeString(strings.TrimSpace(string(files["manifest.sig"])))
	if err1 == nil && err2 == nil && len(public) == ed25519.PublicKeySize && m.Signature.Algorithm == "ed25519" &&
		KeyID(public) == m.Signature.KeyID {
		signed = ed25519.Verify(public, raw, signature)
	}
	return m, files, signed, nil
}
