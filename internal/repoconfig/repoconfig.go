// Package repoconfig reads what a repository says about the igloos made for
// it (spec §11.1): .iglu.yml, or a part of .devcontainer/devcontainer.json.
// Iglu reads it at the provider and the agent again in the clone, so both
// find the same steps in the same bytes.
package repoconfig

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// The files, in the order they are looked for.
const (
	File         = ".iglu.yml"
	Devcontainer = ".devcontainer/devcontainer.json"
)

// Files are the files Iglu looks for; the first one there counts.
var Files = []string{File, Devcontainer}

// MaxBytes bounds a file.
const MaxBytes = 64 << 10

// StepMinutes is how long a setup step may run when it does not say, and
// MaxStepMinutes the most it may ask for.
const (
	StepMinutes    = 15
	MaxStepMinutes = 60
)

const maxList = 50

// Config is what a file asks for. Everything in it is a request: Iglu
// checks each value against what the person may have.
type Config struct {
	Template   string            `json:"template,omitempty"`
	Size       Size              `json:"size"`
	EgressSets []string          `json:"egress_sets,omitempty"`
	Data       []Data            `json:"data,omitempty"`
	Profiles   []string          `json:"profiles,omitempty"`
	Runtimes   map[string]string `json:"runtimes,omitempty"`
	Extensions []string          `json:"extensions,omitempty"`
	Providers  []string          `json:"ai_providers,omitempty"`
	Secrets    []string          `json:"secrets,omitempty"`
	Env        map[string]string `json:"env,omitempty"`
	Setup      []Step            `json:"setup,omitempty"`
	Sites      []Site            `json:"sites,omitempty"`
	Jobs       []Job             `json:"jobs,omitempty"`
}

// Size is the igloo's size; 0 leaves a value to the person's defaults.
type Size struct {
	Cores    int `json:"cores,omitempty"`
	MemoryMB int `json:"memory_mb,omitempty"`
	DiskGB   int `json:"disk_gb,omitempty"`
}

// Data is a data source to attach, by slug.
type Data struct {
	Source string `json:"source"`
	Mode   string `json:"mode"`
}

// Step is a command run once, in the repository's folder, as dev. Run is a
// program and its arguments.
type Step struct {
	Name           string   `json:"name"`
	Run            []string `json:"run"`
	TimeoutMinutes int      `json:"timeout_minutes"`
}

// Site is a site to suggest (spec §24): a port, and what serves it.
type Site struct {
	Label string   `json:"label"`
	Port  int      `json:"port"`
	Start []string `json:"start,omitempty"`
}

// Job is a job to suggest (spec §23.4).
type Job struct {
	Name string   `json:"name"`
	Run  []string `json:"run"`
}

// Problem is something in a file, where it is and what is wrong with it.
// Line is 0 when the file's format gives none.
type Problem struct {
	Path    string `json:"path"`
	Line    int    `json:"line,omitempty"`
	Message string `json:"message"`
}

// Read is a file as read: what it asks for, what is wrong with it, and what
// Iglu passes over. A file with errors asks for nothing.
type Read struct {
	Config   Config
	Errors   []Problem
	Warnings []Problem
	// Ignored are the keys of a devcontainer.json Iglu has no use for.
	Ignored []string
}

// Digest is a file's SHA-256, by which the agent knows the one Iglu read.
func Digest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// Parse reads the bytes of file, one of Files.
func Parse(file string, data []byte) Read {
	r := &reader{}
	switch {
	case len(data) > MaxBytes:
		r.fail(nil, "", "the file is over 64 KB")
	case file == Devcontainer:
		r.devcontainer(data)
	default:
		r.iglu(data)
	}
	if len(r.out.Errors) > 0 {
		r.out.Config = Config{}
	}
	return r.out
}

var (
	idName  = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)
	envName = regexp.MustCompile(`^[A-Z_][A-Z0-9_]{0,63}$`)
	version = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.+_-]{0,39}$`)
)

// setByIglu are variables a repository may not set: Iglu sets them itself,
// or they change which programs run.
func setByIglu(name string) bool {
	return slices.Contains([]string{"PATH", "HOME", "USER", "LOGNAME", "SHELL", "ENV", "IFS", "BASH_ENV", "BASHOPTS", "SHELLOPTS", "PROMPT_COMMAND", "PS4", "NODE_OPTIONS", "PYTHONSTARTUP"}, name) ||
		strings.HasPrefix(name, "LD_") || strings.HasPrefix(name, "IGLU_") || strings.HasPrefix(name, "GIT_") || strings.HasSuffix(name, "_PROXY")
}

type reader struct{ out Read }

func (r *reader) fail(n *yaml.Node, path, format string, args ...any) {
	r.out.Errors = append(r.out.Errors, problem(n, path, format, args...))
}

func (r *reader) warn(n *yaml.Node, path, format string, args ...any) {
	r.out.Warnings = append(r.out.Warnings, problem(n, path, format, args...))
}

func problem(n *yaml.Node, path, format string, args ...any) Problem {
	p := Problem{Path: path, Message: fmt.Sprintf(format, args...)}
	if n != nil {
		p.Line = n.Line
	}
	return p
}

// iglu reads .iglu.yml.
func (r *reader) iglu(data []byte) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var doc, more yaml.Node
	if err := dec.Decode(&doc); err != nil {
		if errors.Is(err, io.EOF) {
			r.fail(nil, "", "the file is empty; it needs version: 1")
			return
		}
		r.fail(nil, "", "it is not YAML: %s", strings.TrimPrefix(err.Error(), "yaml: "))
		return
	}
	if err := dec.Decode(&more); !errors.Is(err, io.EOF) {
		r.fail(nil, "", "the file must hold one YAML document")
		return
	}
	c, said := &r.out.Config, false
	r.fields(doc.Content[0], "", map[string]func(*yaml.Node, string){
		"version": func(n *yaml.Node, path string) {
			said = true
			if v, ok := r.number(n, path); ok && v != 1 {
				r.fail(n, path, "this Iglu reads version 1")
			}
		},
		"template": func(n *yaml.Node, path string) { c.Template = r.id(n, path) },
		"size": func(n *yaml.Node, path string) {
			r.fields(n, path, map[string]func(*yaml.Node, string){
				"cores":     func(n *yaml.Node, path string) { c.Size.Cores = r.atLeastOne(n, path) },
				"memory_mb": func(n *yaml.Node, path string) { c.Size.MemoryMB = r.atLeastOne(n, path) },
				"disk_gb":   func(n *yaml.Node, path string) { c.Size.DiskGB = r.atLeastOne(n, path) },
			})
		},
		"network": func(n *yaml.Node, path string) {
			r.fields(n, path, map[string]func(*yaml.Node, string){"egress_sets": func(n *yaml.Node, path string) { c.EgressSets = r.ids(n, path) }})
		},
		"packages": func(n *yaml.Node, path string) {
			r.fields(n, path, map[string]func(*yaml.Node, string){"profiles": func(n *yaml.Node, path string) { c.Profiles = r.ids(n, path) }})
		},
		"data":     func(n *yaml.Node, path string) { r.data(n, path) },
		"runtimes": func(n *yaml.Node, path string) { c.Runtimes = r.pairs(n, path, r.runtime) },
		"extensions": func(n *yaml.Node, path string) {
			c.Extensions = r.matching(n, path, agentapi.ExtensionID, "an extension's id, such as ms-python.python")
		},
		"ai_providers": func(n *yaml.Node, path string) { c.Providers = r.ids(n, path) },
		"secrets":      func(n *yaml.Node, path string) { c.Secrets = r.matching(n, path, secretID, "a secret's name") },
		"env":          func(n *yaml.Node, path string) { c.Env = r.pairs(n, path, r.variable) },
		"setup":        func(n *yaml.Node, path string) { r.setup(n, path) },
		"sites":        func(n *yaml.Node, path string) { r.sites(n, path) },
		"jobs":         func(n *yaml.Node, path string) { r.jobs(n, path) },
	})
	if !said {
		r.fail(doc.Content[0], "version", "version: 1 is missing")
	}
}

var secretID = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_-]{0,63}$`)

func at(path, key string) string {
	if path == "" {
		return key
	}
	return path + "." + key
}

// target is the node an alias stands for.
func target(n *yaml.Node) *yaml.Node {
	if n.Kind == yaml.AliasNode {
		return n.Alias
	}
	return n
}

// fields reads a mapping. Keys nothing knows are warnings (spec §11.1).
func (r *reader) fields(n *yaml.Node, path string, known map[string]func(*yaml.Node, string)) {
	n = target(n)
	if n.Kind != yaml.MappingNode {
		where := path
		if where == "" {
			where = "the file"
		}
		r.fail(n, path, "%s must hold keys and values", where)
		return
	}
	seen := map[string]bool{}
	for i := 0; i < len(n.Content); i += 2 {
		key := n.Content[i]
		switch read := known[key.Value]; {
		case seen[key.Value]:
			r.fail(key, at(path, key.Value), "it is there twice")
		case read == nil:
			r.warn(key, at(path, key.Value), "Iglu does not know this key and ignores it")
		default:
			read(target(n.Content[i+1]), at(path, key.Value))
		}
		seen[key.Value] = true
	}
}

// items calls read for each entry of a list.
func (r *reader) items(n *yaml.Node, path string, most int, read func(n *yaml.Node, path string)) {
	switch {
	case n.Kind != yaml.SequenceNode:
		r.fail(n, path, "it must be a list")
	case len(n.Content) > most:
		r.fail(n, path, "it holds at most %d entries", most)
	default:
		for i, item := range n.Content {
			read(target(item), path+"["+strconv.Itoa(i)+"]")
		}
	}
}

func (r *reader) text(n *yaml.Node, path string, most int) string {
	if n.Kind != yaml.ScalarNode || n.Tag == "!!null" {
		r.fail(n, path, "it must be a text")
		return ""
	}
	if s := n.Value; s != "" && len(s) <= most && !strings.ContainsAny(s, "\x00\r\n") {
		return s
	}
	r.fail(n, path, "it must be one line of 1 to %d characters", most)
	return ""
}

func (r *reader) number(n *yaml.Node, path string) (int, bool) {
	var v int
	if n.Kind != yaml.ScalarNode || n.Tag != "!!int" || n.Decode(&v) != nil {
		r.fail(n, path, "it must be a whole number")
		return 0, false
	}
	return v, true
}

func (r *reader) atLeastOne(n *yaml.Node, path string) int {
	v, ok := r.number(n, path)
	if ok && (v < 1 || v > 1<<30) {
		r.fail(n, path, "it must be 1 or more")
	}
	return v
}

func (r *reader) id(n *yaml.Node, path string) string {
	s := r.text(n, path, 63)
	if s != "" && !idName.MatchString(s) {
		r.fail(n, path, "%q is not an id: use lower-case letters, digits, dashes and underscores", s)
	}
	return s
}

func (r *reader) ids(n *yaml.Node, path string) []string {
	return r.matching(n, path, idName, "an id")
}

// matching reads a list of texts that each match.
func (r *reader) matching(n *yaml.Node, path string, rule *regexp.Regexp, what string) []string {
	out := []string{}
	r.items(n, path, maxList, func(n *yaml.Node, path string) {
		s := r.text(n, path, 255)
		if s != "" && !rule.MatchString(s) {
			r.fail(n, path, "%q is not %s", s, what)
		}
		if !slices.Contains(out, s) {
			out = append(out, s)
		}
	})
	return out
}

// pairs reads a mapping of names to texts, each checked.
func (r *reader) pairs(n *yaml.Node, path string, check func(name string, value *yaml.Node, path string)) map[string]string {
	out := map[string]string{}
	if n.Kind != yaml.MappingNode {
		r.fail(n, path, "%s must hold keys and values", path)
		return nil
	}
	if len(n.Content)/2 > maxList {
		r.fail(n, path, "it holds at most %d entries", maxList)
		return nil
	}
	for i := 0; i < len(n.Content); i += 2 {
		name, value := n.Content[i], target(n.Content[i+1])
		where := at(path, name.Value)
		if _, twice := out[name.Value]; twice {
			r.fail(name, where, "it is there twice")
			continue
		}
		if value.Kind != yaml.ScalarNode {
			r.fail(value, where, "it must be a text")
			continue
		}
		check(name.Value, value, where)
		out[name.Value] = value.Value // as written: 3.10 stays 3.10
	}
	return out
}

func (r *reader) runtime(lang string, v *yaml.Node, path string) {
	if !idName.MatchString(lang) || !version.MatchString(v.Value) {
		r.fail(v, path, "write a language and its version, such as python: \"3.12\"")
	}
}

func (r *reader) variable(name string, v *yaml.Node, path string) {
	switch {
	case !envName.MatchString(name):
		r.fail(v, path, "a variable's name is upper-case letters, digits and underscores")
	case setByIglu(name):
		r.fail(v, path, "a repository may not set %s", name)
	case len(v.Value) > 1024 || strings.ContainsRune(v.Value, 0):
		r.fail(v, path, "its value is over 1 KB")
	}
}

func (r *reader) data(n *yaml.Node, path string) {
	r.items(n, path, maxList, func(n *yaml.Node, path string) {
		d := Data{Mode: "read"}
		r.fields(n, path, map[string]func(*yaml.Node, string){
			"source": func(n *yaml.Node, path string) { d.Source = r.id(n, path) },
			"mode": func(n *yaml.Node, path string) {
				if d.Mode = r.text(n, path, 20); d.Mode != "read" && d.Mode != "read_write" {
					r.fail(n, path, "it must be read or read_write")
				}
			},
		})
		if d.Source == "" {
			r.fail(n, path, "it needs a source")
		}
		r.out.Config.Data = append(r.out.Config.Data, d)
	})
}

// command reads a program and its arguments; a shell line is refused.
func (r *reader) command(n *yaml.Node, path string) []string {
	var argv []string
	if n.Kind == yaml.ScalarNode {
		r.fail(n, path, `write the program and each argument as a list, such as ["uv", "sync"]`)
		return nil
	}
	r.items(n, path, 256, func(n *yaml.Node, path string) {
		if n.Kind != yaml.ScalarNode {
			r.fail(n, path, "it must be a text")
		}
		argv = append(argv, n.Value)
	})
	if err := agentapi.CheckJobCommand(argv, agentapi.JobWork, nil); n.Kind == yaml.SequenceNode && err != nil {
		r.fail(n, path, "%s", err)
	}
	return argv
}

func (r *reader) setup(n *yaml.Node, path string) {
	r.items(n, path, 20, func(n *yaml.Node, path string) {
		s := Step{TimeoutMinutes: StepMinutes}
		r.fields(n, path, map[string]func(*yaml.Node, string){
			"name": func(n *yaml.Node, path string) { s.Name = r.text(n, path, 100) },
			"run":  func(n *yaml.Node, path string) { s.Run = r.command(n, path) },
			"timeout_minutes": func(n *yaml.Node, path string) {
				if s.TimeoutMinutes = r.atLeastOne(n, path); s.TimeoutMinutes > MaxStepMinutes {
					r.fail(n, path, "a step may take at most %d minutes", MaxStepMinutes)
				}
			},
		})
		if s.Name == "" || s.Run == nil {
			r.fail(n, path, "a step needs a name and what to run")
		}
		r.out.Config.Setup = append(r.out.Config.Setup, s)
	})
}

// sites reads suggested sites. A file Iglu exported (spec §13.4) names a
// site instead of labelling it, and holds sites that serve a folder.
func (r *reader) sites(n *yaml.Node, path string) {
	r.items(n, path, 20, func(n *yaml.Node, path string) {
		var s Site
		static := false
		r.fields(n, path, map[string]func(*yaml.Node, string){
			"label": func(n *yaml.Node, path string) { s.Label = r.text(n, path, 60) },
			"name": func(n *yaml.Node, path string) {
				if s.Label == "" {
					s.Label = r.text(n, path, 60)
				}
			},
			"port": func(n *yaml.Node, path string) {
				if s.Port = r.atLeastOne(n, path); s.Port > 65535 {
					r.fail(n, path, "a port is at most 65535")
				}
			},
			"start": func(n *yaml.Node, path string) { s.Start = r.command(n, path) },
			"type": func(n *yaml.Node, path string) {
				if static = strings.HasPrefix(n.Value, "static_"); !static && n.Value != "live_port" {
					r.warn(n, path, "Iglu does not know this key and ignores it")
				}
			},
		})
		switch {
		case static:
			r.warn(n, path, "Iglu suggests only sites on a port, so it ignores this one")
		case s.Label == "" || s.Port == 0:
			r.fail(n, path, "a site needs a label and a port")
		default:
			r.out.Config.Sites = append(r.out.Config.Sites, s)
		}
	})
}

func (r *reader) jobs(n *yaml.Node, path string) {
	r.items(n, path, 20, func(n *yaml.Node, path string) {
		var j Job
		notebook := false
		r.fields(n, path, map[string]func(*yaml.Node, string){
			"name":     func(n *yaml.Node, path string) { j.Name = r.text(n, path, 80) },
			"run":      func(n *yaml.Node, path string) { j.Run = r.command(n, path) },
			"notebook": func(*yaml.Node, string) { notebook = true },
		})
		switch {
		case notebook:
			r.warn(n, path, "Iglu suggests only jobs that run a command, so it ignores this one")
		case j.Name == "" || j.Run == nil:
			r.fail(n, path, "a job needs a name and what to run")
		default:
			r.out.Config.Jobs = append(r.out.Config.Jobs, j)
		}
	})
}
