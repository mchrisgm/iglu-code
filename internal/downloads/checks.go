package downloads

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/zricethezav/gitleaks/v8/detect"
)

// Blocked is a file a check refuses outright.
type Blocked struct {
	File   string `json:"file"`
	Reason string `json:"reason"`
}

// maxArchiveEntries bounds how many entries of one archive are read.
const maxArchiveEntries = 10000

// check runs the checks of spec §16.2 step 4 on the staged files: the
// extension lists, the size, the contents of archives, and the DLP scan.
// Blocked files refuse the request; findings are stored with it.
func (s *Service) check(ctx context.Context, dir string, files []File, rules Rules) ([]Blocked, []Finding, error) {
	var blocked []Blocked
	var findings []Finding
	var patterns []*namedPattern
	if rules.DLPScan == "secrets_and_patterns" && s.Patterns != nil {
		for _, id := range rules.DLPPatterns {
			p, err := s.Patterns.Get(ctx, id)
			if errors.Is(err, errNoPattern) {
				continue // validated when the policy was saved; a pattern is never deleted
			}
			if err != nil {
				return nil, nil, err
			}
			re, err := regexp.Compile(p.Regex)
			if err != nil {
				continue // compiled when stored
			}
			patterns = append(patterns, &namedPattern{id: p.ID, re: re})
		}
	}
	for i, f := range files {
		if reason := typeRefusal(f.Path, rules); reason != "" {
			blocked = append(blocked, Blocked{File: f.Path, Reason: reason})
			continue
		}
		if limit := int64(rules.MaxFileMB) << 20; rules.MaxFileMB > 0 && f.Size > limit {
			blocked = append(blocked, Blocked{File: f.Path, Reason: fmt.Sprintf("It is larger than %d MB.", rules.MaxFileMB)})
			continue
		}
		name := filepath.Join(dir, strconv.Itoa(i))
		inside, err := archiveEntries(name, f.MIME)
		if err != nil {
			blocked = append(blocked, Blocked{File: f.Path, Reason: "It looks like an archive that cannot be read, so its contents cannot be checked."})
			continue
		}
		for _, e := range inside {
			if reason := typeRefusal(e, Rules{BlockedExtensions: rules.BlockedExtensions}); reason != "" {
				blocked = append(blocked, Blocked{File: f.Path, Reason: "It holds " + e + ", a blocked file type."})
				break
			}
		}
		if rules.DLPScan == "secrets" || rules.DLPScan == "secrets_and_patterns" {
			found, err := scan(name, f.Path, patterns)
			if err != nil {
				return nil, nil, err
			}
			findings = append(findings, found...)
		}
	}
	return blocked, findings, nil
}

// typeRefusal says why a file's extension is refused, or "" when it is not.
// Blocked extensions always win; an empty allow list allows any other.
func typeRefusal(name string, rules Rules) string {
	ext, base := strings.ToLower(path.Ext(name)), strings.ToLower(path.Base(name))
	for _, b := range rules.BlockedExtensions {
		b = strings.ToLower(b)
		if strings.HasSuffix(base, b) { // .env catches prod.env and .env alike
			return "Files of type " + b + " are blocked."
		}
	}
	if len(rules.AllowedExtensions) > 0 && !slices.ContainsFunc(rules.AllowedExtensions, func(a string) bool { return strings.EqualFold(a, ext) }) {
		if ext == "" {
			return "Files without an extension are not on the allowed list."
		}
		return "Files of type " + ext + " are not on the allowed list."
	}
	return ""
}

// archiveEntries lists the names in a zip, tar or gzipped tar, by content.
// shortcut: one level only; an archive inside an archive is not opened, open nested ones if the anomaly feed shows them used to get around the check (#299).
func archiveEntries(name, mime string) ([]string, error) {
	switch mime {
	case "application/zip":
		r, err := zip.OpenReader(name)
		if err != nil {
			return nil, err
		}
		defer func() { _ = r.Close() }()
		out := make([]string, 0, len(r.File))
		for i, f := range r.File {
			if i == maxArchiveEntries {
				break
			}
			out = append(out, f.Name)
		}
		return out, nil
	case "application/x-gzip":
		f, err := os.Open(name) //nolint:gosec // G304: a name Iglu made
		if err != nil {
			return nil, err
		}
		defer func() { _ = f.Close() }()
		gz, err := gzip.NewReader(f)
		if err != nil {
			return nil, err
		}
		names, err := tarEntries(gz)
		if err != nil {
			return nil, nil // a gzipped file that is not a tar holds no names
		}
		return names, nil
	}
	f, err := os.Open(name) //nolint:gosec // G304: a name Iglu made
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	head := make([]byte, 512)
	if n, _ := io.ReadFull(f, head); n < 262 || string(head[257:262]) != "ustar" {
		return nil, nil
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	return tarEntries(f)
}

func tarEntries(r io.Reader) ([]string, error) {
	tr := tar.NewReader(r)
	var out []string
	for len(out) < maxArchiveEntries {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		out = append(out, h.Name)
	}
	return out, nil
}

type namedPattern struct {
	id string
	re *regexp.Regexp
}

// scan runs gitleaks' rules, then the named patterns, over a text file.
// Binary files are not scanned (spec §16.2: "on text content").
// shortcut: text inside office files and archives is not scanned; extract it if DLP must cover XLSX and DOCX contents (#299).
func scan(name, display string, patterns []*namedPattern) ([]Finding, error) {
	data, err := os.ReadFile(name) //nolint:gosec // G304: a name Iglu made
	if err != nil {
		return nil, fmt.Errorf("downloads: read a staged file: %w", err)
	}
	if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return nil, nil
	}
	text := string(data)
	// A detector per scan: gitleaks does not say a Detector is safe to share.
	d, err := detect.NewDetectorDefaultConfig()
	if err != nil {
		return nil, fmt.Errorf("downloads: gitleaks: %w", err)
	}
	out := []Finding{}
	for _, f := range d.DetectString(text) {
		secret := f.Secret
		if secret == "" {
			secret = f.Match
		}
		out = append(out, Finding{File: display, Rule: f.RuleID, Line: f.StartLine + 1, Masked: mask(secret)})
	}
	for _, p := range patterns {
		for _, at := range p.re.FindAllStringIndex(text, 100) {
			out = append(out, Finding{File: display, Rule: "pattern:" + p.id, Line: strings.Count(text[:at[0]], "\n") + 1, Masked: mask(text[at[0]:at[1]])})
		}
	}
	return out, nil
}

// mask hides all but the first and last character of a match, and keeps
// the result short.
func mask(s string) string {
	r := []rune(s)
	switch {
	case len(r) <= 2:
		return strings.Repeat("•", len(r))
	case len(r) > 24:
		return string(r[0]) + strings.Repeat("•", 22) + string(r[len(r)-1])
	}
	return string(r[0]) + strings.Repeat("•", len(r)-2) + string(r[len(r)-1])
}
