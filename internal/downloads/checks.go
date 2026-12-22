package downloads

import (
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

	"github.com/zricethezav/gitleaks/v8/detect"
)

// Blocked is a file a check refuses outright.
type Blocked struct {
	File   string `json:"file"`
	Reason string `json:"reason"`
}

// check runs the checks of spec §16.2 step 4 on the staged files: the
// extension lists, the size, the contents of archives, and the DLP scan.
// Blocked files refuse the request; findings are stored with it.
func (s *Service) check(ctx context.Context, dir string, files []File, rules Rules) ([]Blocked, []Finding, error) {
	var blocked []Blocked
	var findings []Finding
	patterns, err := s.patterns(ctx, rules)
	if err != nil {
		return nil, nil, err
	}
	detector, err := newDetector(rules)
	if err != nil {
		return nil, nil, err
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
		found, err := inspectFile(filepath.Join(dir, strconv.Itoa(i)), f.Path, rules, patterns, detector)
		if reason, ok := errors.AsType[uncheckable](err); ok {
			blocked = append(blocked, Blocked{File: f.Path, Reason: string(reason)})
			continue
		}
		if err != nil {
			return nil, nil, err
		}
		findings = append(findings, found...)
		findings = findings[:min(len(findings), maxFindings)]
	}
	return blocked, findings, nil
}

// patterns are the DLP patterns the rules name, when they ask for them.
func (s *Service) patterns(ctx context.Context, rules Rules) ([]*namedPattern, error) {
	if rules.DLPScan != "secrets_and_patterns" || s.Patterns == nil {
		return nil, nil
	}
	var out []*namedPattern
	for _, id := range rules.DLPPatterns {
		p, err := s.Patterns.Get(ctx, id)
		if errors.Is(err, errNoPattern) {
			continue // validated when the policy was saved; a pattern is never deleted
		}
		if err != nil {
			return nil, err
		}
		re, err := regexp.Compile(p.Regex)
		if err != nil {
			continue // compiled when stored
		}
		out = append(out, &namedPattern{id: p.ID, re: re})
	}
	return out, nil
}

// newDetector is the secret scanner the rules ask for, or nil. gitleaks does
// not say it is safe to share, so files use one only in turn.
func newDetector(rules Rules) (*detect.Detector, error) {
	if rules.DLPScan != "secrets" && rules.DLPScan != "secrets_and_patterns" {
		return nil, nil
	}
	d, err := detect.NewDetectorDefaultConfig()
	if err != nil {
		return nil, fmt.Errorf("downloads: gitleaks: %w", err)
	}
	return d, nil
}

// inspectFile inspects the staged file name.
func inspectFile(name, display string, rules Rules, patterns []*namedPattern, detector *detect.Detector) ([]Finding, error) {
	f, err := os.Open(name) //nolint:gosec // G304: a name Iglu made
	if err != nil {
		return nil, fmt.Errorf("downloads: read a staged file: %w", err)
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("downloads: read a staged file: %w", err)
	}
	return inspect(f, info.Size(), display, rules, patterns, detector)
}

// inspect looks inside a file for what the rules refuse, and scans its text
// with detector when they ask for it.
func inspect(r io.ReaderAt, size int64, display string, rules Rules, patterns []*namedPattern, detector *detect.Detector) ([]Finding, error) {
	c := inspection{file: display, rules: rules, patterns: patterns, detector: detector}
	err := c.contents("", r, size, 0)
	return c.findings, err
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

type namedPattern struct {
	id string
	re *regexp.Regexp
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
