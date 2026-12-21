package agent

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// pinFiles are read in this order; the first that pins a language wins,
// as mise prefers its own files to the idiomatic ones (spec §12.22).
var pinFiles = []string{"mise.toml", ".mise.toml", ".tool-versions", ".python-version", ".nvmrc", ".node-version", "go.mod", "global.json"}

// toolNames maps the names repositories use to the catalogue's.
var toolNames = map[string]string{"nodejs": "node", "golang": "go", "dotnet-core": "dotnet"}

// readPins reads the language versions a repository pins in its top folder
// (spec §12.22): lang to version, only names and versions the agent could
// install. Each file is read only if it is a regular file, never through a
// link, through a root opened on the repository, as the agent runs as root
// and the repository is anyone's.
func readPins(repo *os.Root) map[string]string {
	pins := map[string]string{}
	pin := func(lang, version string) {
		if name, ok := toolNames[lang]; ok {
			lang = name
		}
		version = strings.TrimPrefix(strings.TrimSpace(version), "v")
		if _, taken := pins[lang]; !taken && langPattern.MatchString(lang) && versionPattern.MatchString(version) {
			pins[lang] = version
		}
	}
	for _, name := range pinFiles {
		text, ok := readSmall(repo, name)
		if !ok {
			continue
		}
		switch name {
		case "mise.toml", ".mise.toml":
			for lang, version := range miseTomlTools(text) {
				pin(lang, version)
			}
		case ".tool-versions":
			for _, line := range lines(text) {
				if f := strings.Fields(line); len(f) >= 2 {
					pin(f[0], f[1])
				}
			}
		case ".python-version":
			if l := lines(text); len(l) > 0 {
				pin("python", l[0])
			}
		case ".nvmrc", ".node-version":
			if l := lines(text); len(l) > 0 {
				pin("node", l[0]) // lts/* and other aliases fail the version pattern
			}
		case "go.mod":
			for _, line := range lines(text) {
				if v, ok := strings.CutPrefix(line, "toolchain go"); ok {
					pin("go", v)
				}
			}
		case "global.json":
			var g struct {
				SDK struct {
					Version string `json:"version"`
				} `json:"sdk"`
			}
			if json.Unmarshal([]byte(text), &g) == nil && g.SDK.Version != "" {
				pin("dotnet", g.SDK.Version)
			}
		}
	}
	return pins
}

// readSmall reads a regular file of up to 64 KB without following a link.
func readSmall(repo *os.Root, name string) (string, bool) {
	if st, err := repo.Lstat(name); err != nil || !st.Mode().IsRegular() {
		return "", false
	}
	// dev can swap it for a pipe or a link after the check: do not wait on a
	// pipe, and a link cannot lead out of the root.
	f, err := regular(repo.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0))
	if err != nil {
		return "", false
	}
	defer func() { _ = f.Close() }()
	raw, err := io.ReadAll(io.LimitReader(f, 64<<10))
	return string(raw), err == nil
}

// lines are a file's lines without comments or blanks.
func lines(text string) []string {
	var out []string
	for _, l := range strings.Split(text, "\n") {
		l, _, _ = strings.Cut(l, "#")
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out
}

// miseTomlTools reads the [tools] table of a mise file: key = "version" or
// key = ["version", ...], the first version of a list.
// shortcut: plain keys and string values only; a version in an inline table
// ({ version = "x" }) or a quoted key is skipped. Use a TOML parser if repos need them.
func miseTomlTools(text string) map[string]string {
	out := map[string]string{}
	in := false
	for _, l := range lines(text) {
		if strings.HasPrefix(l, "[") {
			in = l == "[tools]"
			continue
		}
		key, value, ok := strings.Cut(l, "=")
		if !in || !ok {
			continue
		}
		value = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(value), "["))
		if rest, quoted := strings.CutPrefix(value, `"`); quoted {
			if first, _, ok := strings.Cut(rest, `"`); ok {
				out[strings.TrimSpace(key)] = first
			}
		}
	}
	return out
}

// pins answers GET /pins: each repository's pins, for every folder of the
// work folder that holds a git repository. Links are not followed.
func (s *Server) pins(w http.ResponseWriter, _ *http.Request) {
	out := agentapi.Pins{Repos: map[string]map[string]string{}}
	root, err := openBelow(filepath.Dir(s.Git.WorkDir), s.Git.WorkDir)
	if errors.Is(err, fs.ErrNotExist) {
		_ = json.NewEncoder(w).Encode(out)
		return
	}
	if err != nil {
		http.Error(w, "the work folder cannot be read", http.StatusInternalServerError)
		return
	}
	defer func() { _ = root.Close() }()
	for _, name := range names(root) {
		if !agentapi.ValidDir(name) {
			continue
		}
		if fi, err := root.Lstat(name); err != nil || !fi.IsDir() {
			continue
		}
		if p := repoPins(root, name); len(p) > 0 {
			out.Repos[name] = p
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

// repoPins are the pins of the repository name in the work folder, or none
// when it is not a git repository.
func repoPins(work *os.Root, name string) map[string]string {
	repo, err := work.OpenRoot(name)
	if err != nil {
		return nil
	}
	defer func() { _ = repo.Close() }()
	if fi, err := repo.Lstat(".git"); err != nil || !fi.IsDir() {
		return nil
	}
	return readPins(repo)
}
