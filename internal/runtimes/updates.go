package runtimes

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Available is a version an upstream release index offers that the
// catalogue does not have yet, with what an import needs (spec §12.22).
type Available struct {
	Lang, Version string
	Windows       bool   // the build for Windows igloos
	URL, SHA256   string // SHA256 is empty where upstream publishes none (R)
	SHA512        string // instead of SHA256, for .NET
	SignatureURL  string // empty where upstream does not sign
	EOL           *time.Time
	NotesURL      string
}

// Problem is an upstream whose index could not be read.
type Problem struct{ Lang, Message string }

// The upstream release indexes, read through the download hosts. Builds are
// for x86_64, which igloos run on.
const (
	nodeIndex      = "https://nodejs.org/dist/index.json"
	nodeSchedule   = "https://raw.githubusercontent.com/nodejs/Release/main/schedule.json"
	pythonLatest   = "https://raw.githubusercontent.com/astral-sh/python-build-standalone/latest-release/latest-release.json"
	pythonCycle    = "https://peps.python.org/api/release-cycle.json"
	goIndex        = "https://go.dev/dl/?mode=json"
	adoptiumIndex  = "https://api.adoptium.net/v3/info/available_releases"
	adoptiumLatest = "https://api.adoptium.net/v3/assets/latest/%d/hotspot?architecture=x64&image_type=jdk&os=%s&vendor=eclipse"
	rustStable     = "https://static.rust-lang.org/dist/channel-rust-stable.toml"
	dotnetIndex    = "https://builds.dotnet.microsoft.com/dotnet/release-metadata/releases-index.json"
	rVersions      = "https://cdn.posit.co/r/versions.json"
	// Posit's portable R build for glibc 2.34 and later, which the Debian 12
	// templates have, unpacked as /opt/R/<version> (Posit's r-builds README).
	rBuild = "https://cdn.posit.co/r/manylinux_2_34/R-%s-manylinux_2_34.tar.gz"
	// CRAN's installer, as Posit builds none for Windows (D-1016).
	rWindows = "https://cloud.r-project.org/bin/windows/base/old/%[1]s/R-%[1]s-win.exe"
)

// maxIndex caps one index; Rust's channel manifest is about 1 MB.
const maxIndex = 16 << 20

// CheckForUpdates reads the upstream release indexes and returns the
// newest version of each supported line that the catalogue lacks, and with
// windows also the Windows builds that it lacks. An index that cannot be read
// is a Problem, and the others still count.
func (s *Service) CheckForUpdates(ctx context.Context, src Source, windows bool, now time.Time) ([]Available, []Problem, error) {
	have, err := s.List(ctx)
	if err != nil {
		return nil, nil, err
	}
	known := map[Available]bool{}
	for _, r := range have {
		known[Available{Lang: r.Lang, Version: r.Version}] = r.ArtifactRef != "" || r.WindowsSha256 == ""
		known[Available{Lang: r.Lang, Version: r.Version, Windows: true}] = r.WindowsSha256 != ""
	}
	checks := []struct {
		lang  string
		check func(context.Context, Source, bool, time.Time) ([]Available, error)
	}{
		{"python", s.pythonUpdates}, {"node", s.nodeUpdates}, {"java", s.javaUpdates}, {"go", s.goUpdates},
		{"r", s.rUpdates}, {"dotnet", s.dotnetUpdates}, {"rust", s.rustUpdates},
	}
	out := []Available{}
	var problems []Problem
	for _, c := range checks {
		found, err := c.check(ctx, src, false, now)
		if windows && err == nil {
			var more []Available
			more, err = c.check(ctx, src, true, now)
			for i := range more {
				more[i].Windows = true
			}
			found = append(found, more...)
		}
		if err != nil {
			problems = append(problems, Problem{c.lang, err.Error()})
			continue
		}
		for _, a := range found {
			if !known[Available{Lang: a.Lang, Version: a.Version, Windows: a.Windows}] {
				out = append(out, a)
			}
		}
	}
	return out, problems, nil
}

func (s *Service) index(ctx context.Context, link string, src Source) ([]byte, error) {
	u, err := url.Parse(link)
	if err != nil {
		return nil, err
	}
	if u, err = src.route(u); err != nil {
		return nil, err
	}
	if err := allowed(u, src.Hosts); err != nil {
		return nil, err
	}
	resp, err := s.get(ctx, u, src)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxIndex+1))
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", u.Hostname(), err)
	}
	if len(body) > maxIndex {
		return nil, fmt.Errorf("%s is larger than %d MB", link, maxIndex>>20)
	}
	return body, nil
}

func (s *Service) indexJSON(ctx context.Context, link string, src Source, into any) error {
	body, err := s.index(ctx, link, src)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(body, into); err != nil {
		return fmt.Errorf("%s is not the JSON Iglu expects: %w", link, err)
	}
	return nil
}

// newestPerLine keeps the newest version of each line (line(version)),
// in the order the lines first appear.
func newestPerLine(found []Available, line func(string) string) []Available {
	best := map[string]int{}
	var out []Available
	for _, a := range found {
		l := line(a.Version)
		if i, ok := best[l]; ok {
			if Compare(a.Version, out[i].Version) > 0 {
				out[i] = a
			}
			continue
		}
		best[l] = len(out)
		out = append(out, a)
	}
	return out
}

func major(v string) string { return strings.SplitN(v, ".", 2)[0] }

func minor(v string) string {
	parts := strings.SplitN(v, ".", 3)
	return strings.Join(parts[:min(2, len(parts))], ".")
}

func date(s string) *time.Time {
	for _, layout := range []string{time.DateOnly, "2006-01"} {
		if t, err := time.Parse(layout, s); err == nil {
			return &t
		}
	}
	return nil
}

// nodeUpdates: the newest release of each major still in its schedule.
func (s *Service) nodeUpdates(ctx context.Context, src Source, windows bool, now time.Time) ([]Available, error) {
	var releases []struct{ Version string }
	if err := s.indexJSON(ctx, nodeIndex, src, &releases); err != nil {
		return nil, err
	}
	var schedule map[string]struct{ End string }
	if err := s.indexJSON(ctx, nodeSchedule, src, &schedule); err != nil {
		return nil, err
	}
	var found []Available
	build := "-linux-x64.tar.xz"
	if windows {
		build = "-win-x64.zip"
	}
	for _, r := range releases {
		v := strings.TrimPrefix(r.Version, "v")
		if strings.Contains(v, "-") {
			continue // a pre-release
		}
		end, ok := schedule["v"+major(v)]
		eol := date(end.End)
		if !ok || eol == nil || !eol.After(now) {
			continue
		}
		dist := "https://nodejs.org/dist/v" + v + "/"
		found = append(found, Available{Lang: "node", Version: v, URL: dist + "node-v" + v + build,
			SignatureURL: dist + "SHASUMS256.txt.asc", EOL: eol, NotesURL: "https://nodejs.org/en/blog/release/v" + v})
	}
	found = newestPerLine(found, major)
	for i := range found {
		sums, err := s.index(ctx, strings.TrimSuffix(found[i].SignatureURL, ".asc"), src)
		if err != nil {
			return nil, err
		}
		if found[i].SHA256 = sumFor(sums, "node-v"+found[i].Version+build); found[i].SHA256 == "" {
			return nil, fmt.Errorf("SHASUMS256.txt of Node.js %s does not list node-v%[1]s%s", found[i].Version, build)
		}
	}
	return found, nil
}

// sumFor finds a file's SHA-256 in a "<sum>  <name>" checksum list.
func sumFor(list []byte, name string) string {
	lines := bufio.NewScanner(bytes.NewReader(list))
	for lines.Scan() {
		if f := strings.Fields(lines.Text()); len(f) == 2 && strings.TrimPrefix(f[1], "*") == name && sumPattern.MatchString(strings.ToLower(f[0])) {
			return strings.ToLower(f[0])
		}
	}
	return ""
}

var pythonBuild = regexp.MustCompile(`^cpython-(\d+\.\d+\.\d+)\+\d+-x86_64-(unknown-linux-gnu|pc-windows-msvc)-install_only\.tar\.gz$`)

// pythonUpdates: the newest python-build-standalone build of each Python
// minor version in bugfix or security support.
func (s *Service) pythonUpdates(ctx context.Context, src Source, windows bool, now time.Time) ([]Available, error) {
	var latest struct {
		Tag            string `json:"tag"`
		ReleaseURL     string `json:"release_url"`
		AssetURLPrefix string `json:"asset_url_prefix"`
	}
	if err := s.indexJSON(ctx, pythonLatest, src, &latest); err != nil {
		return nil, err
	}
	var cycle map[string]struct {
		Status    string `json:"status"`
		EndOfLife string `json:"end_of_life"`
	}
	if err := s.indexJSON(ctx, pythonCycle, src, &cycle); err != nil {
		return nil, err
	}
	sums, err := s.index(ctx, latest.AssetURLPrefix+"/SHA256SUMS", src)
	if err != nil {
		return nil, err
	}
	var found []Available
	lines := bufio.NewScanner(bytes.NewReader(sums))
	for lines.Scan() {
		f := strings.Fields(lines.Text())
		if len(f) != 2 || !sumPattern.MatchString(f[0]) {
			continue
		}
		m := pythonBuild.FindStringSubmatch(f[1])
		if m == nil || windows != (m[2] == "pc-windows-msvc") {
			continue
		}
		c, ok := cycle[minor(m[1])]
		eol := date(c.EndOfLife)
		if !ok || !slices.Contains([]string{"bugfix", "security"}, c.Status) || (eol != nil && !eol.After(now)) {
			continue
		}
		found = append(found, Available{Lang: "python", Version: m[1], URL: latest.AssetURLPrefix + "/" + strings.ReplaceAll(f[1], "+", "%2B"),
			SHA256: f[0], EOL: eol, NotesURL: latest.ReleaseURL})
	}
	return newestPerLine(found, minor), nil
}

// goUpdates: the stable releases go.dev lists, which are the supported ones.
func (s *Service) goUpdates(ctx context.Context, src Source, windows bool, _ time.Time) ([]Available, error) {
	var releases []struct {
		Version string
		Stable  bool
		Files   []struct{ Filename, OS, Arch, Kind, SHA256 string }
	}
	if err := s.indexJSON(ctx, goIndex, src, &releases); err != nil {
		return nil, err
	}
	var found []Available
	system := "linux"
	if windows {
		system = "windows"
	}
	for _, r := range releases {
		if !r.Stable {
			continue
		}
		for _, f := range r.Files {
			if f.OS == system && f.Arch == "amd64" && f.Kind == "archive" && sumPattern.MatchString(f.SHA256) {
				found = append(found, Available{Lang: "go", Version: strings.TrimPrefix(r.Version, "go"), URL: "https://go.dev/dl/" + f.Filename,
					SHA256: f.SHA256, SignatureURL: "https://go.dev/dl/" + f.Filename + ".asc", NotesURL: "https://go.dev/doc/devel/release"})
			}
		}
	}
	return newestPerLine(found, minor), nil
}

// javaUpdates: the newest Temurin JDK of each LTS release and of the most
// recent feature release.
func (s *Service) javaUpdates(ctx context.Context, src Source, windows bool, _ time.Time) ([]Available, error) {
	var info struct {
		LTS    []int `json:"available_lts_releases"`
		Recent int   `json:"most_recent_feature_release"`
	}
	if err := s.indexJSON(ctx, adoptiumIndex, src, &info); err != nil {
		return nil, err
	}
	var found []Available
	system := "linux"
	if windows {
		system = "windows"
	}
	for _, feature := range slices.Compact(slices.Sorted(slices.Values(append(info.LTS, info.Recent)))) {
		var assets []struct {
			ReleaseName string `json:"release_name"`
			ReleaseLink string `json:"release_link"`
			Binary      struct {
				Package struct {
					Link          string `json:"link"`
					Checksum      string `json:"checksum"`
					SignatureLink string `json:"signature_link"`
				} `json:"package"`
			} `json:"binary"`
		}
		if err := s.indexJSON(ctx, fmt.Sprintf(adoptiumLatest, feature, system), src, &assets); err != nil {
			return nil, err
		}
		if len(assets) == 0 {
			continue // no x64 JDK for this release
		}
		a := assets[0]
		found = append(found, Available{Lang: "java", Version: strings.TrimPrefix(strings.TrimPrefix(a.ReleaseName, "jdk-"), "jdk"), URL: a.Binary.Package.Link,
			SHA256: strings.ToLower(a.Binary.Package.Checksum), SignatureURL: a.Binary.Package.SignatureLink, NotesURL: a.ReleaseLink})
	}
	slices.Reverse(found) // newest first, as the other languages
	return found, nil
}

// rustUpdates: the current stable release, from its channel manifest.
func (s *Service) rustUpdates(ctx context.Context, src Source, windows bool, _ time.Time) ([]Available, error) {
	manifest, err := s.index(ctx, rustStable, src)
	if err != nil {
		return nil, err
	}
	// GNU's build brings its own linker; the other one needs Visual Studio's.
	target := "[pkg.rust.target.x86_64-unknown-linux-gnu]"
	if windows {
		target = "[pkg.rust.target.x86_64-pc-windows-gnu]"
	}
	var section, version, link, sum string
	lines := bufio.NewScanner(bytes.NewReader(manifest))
	lines.Buffer(make([]byte, 0, 64<<10), 1<<20)
	for lines.Scan() {
		line := strings.TrimSpace(lines.Text())
		if strings.HasPrefix(line, "[") {
			section = line
			continue
		}
		key, value, ok := strings.Cut(line, " = ")
		if !ok {
			continue
		}
		value = strings.Trim(value, `"`)
		switch {
		case section == "[pkg.rust]" && key == "version":
			version = strings.Fields(value + " ")[0]
		case section == target && key == "xz_url":
			link = value
		case section == target && key == "xz_hash":
			sum = value
		}
	}
	if version == "" || link == "" || !sumPattern.MatchString(sum) {
		return nil, fmt.Errorf("%s does not name the Rust build of %s", rustStable, target)
	}
	return []Available{{Lang: "rust", Version: version, URL: link, SHA256: sum, SignatureURL: link + ".asc",
		NotesURL: "https://github.com/rust-lang/rust/blob/stable/RELEASES.md"}}, nil
}

// dotnetUpdates: the newest SDK of each .NET release in support. Microsoft
// publishes SHA-512 checksums only.
func (s *Service) dotnetUpdates(ctx context.Context, src Source, windows bool, now time.Time) ([]Available, error) {
	var index struct {
		Releases []struct {
			Phase    string `json:"support-phase"`
			EOL      string `json:"eol-date"`
			Releases string `json:"releases.json"`
		} `json:"releases-index"`
	}
	if err := s.indexJSON(ctx, dotnetIndex, src, &index); err != nil {
		return nil, err
	}
	var found []Available
	rid, ext := "linux-x64", ".tar.gz"
	if windows {
		rid, ext = "win-x64", ".zip"
	}
	for _, channel := range index.Releases {
		eol := date(channel.EOL)
		if !slices.Contains([]string{"active", "maintenance"}, channel.Phase) || (eol != nil && !eol.After(now)) {
			continue
		}
		var releases struct {
			Releases []struct {
				Notes string `json:"release-notes"`
				SDK   struct {
					Version string
					Files   []struct{ Name, RID, URL, Hash string }
				} `json:"sdk"`
			} `json:"releases"`
		}
		if err := s.indexJSON(ctx, channel.Releases, src, &releases); err != nil {
			return nil, err
		}
		if len(releases.Releases) == 0 {
			continue
		}
		latest := releases.Releases[0]
		for _, f := range latest.SDK.Files {
			if f.RID == rid && strings.HasSuffix(f.Name, ext) && sum512Pattern.MatchString(strings.ToLower(f.Hash)) {
				found = append(found, Available{Lang: "dotnet", Version: latest.SDK.Version, URL: f.URL, SHA512: strings.ToLower(f.Hash),
					EOL: eol, NotesURL: latest.Notes})
			}
		}
	}
	return found, nil
}

var rRelease = regexp.MustCompile(`^\d+\.\d+\.\d+$`)

// rUpdates: the newest release of R's two newest minor versions, as Posit
// builds them, or CRAN for Windows. Neither publishes a SHA-256, so the import
// needs one from elsewhere, such as the firm's Artifactory.
func (s *Service) rUpdates(ctx context.Context, src Source, windows bool, _ time.Time) ([]Available, error) {
	var index struct {
		Versions []string `json:"r_versions"`
	}
	if err := s.indexJSON(ctx, rVersions, src, &index); err != nil {
		return nil, err
	}
	var found []Available
	build := rBuild
	if windows {
		build = rWindows
	}
	for _, v := range index.Versions {
		if rRelease.MatchString(v) {
			found = append(found, Available{Lang: "r", Version: v, URL: fmt.Sprintf(build, v), NotesURL: "https://cran.r-project.org/doc/manuals/r-release/NEWS.html"})
		}
	}
	found = newestPerLine(found, minor)
	slices.SortFunc(found, func(a, b Available) int { return Compare(b.Version, a.Version) })
	return found[:min(2, len(found))], nil
}
