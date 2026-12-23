package repoconfig

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// devcontainer reads the part of a devcontainer.json Iglu has a use for:
// customizations.vscode.extensions, postCreateCommand and forwardPorts
// (https://containers.dev/implementors/json_reference/). The rest is listed
// as ignored.
func (r *reader) devcontainer(data []byte) {
	plain, err := withoutComments(data)
	if err != nil {
		r.fail(nil, "", "%s", err)
		return
	}
	top, ok := r.object(plain, "")
	if !ok {
		return
	}
	for _, key := range slices.Sorted(maps.Keys(top)) {
		switch key {
		case "$schema", "name":
		case "postCreateCommand":
			r.postCreate(top[key])
		case "forwardPorts":
			r.forwardPorts(top[key])
		case "customizations":
			tools, _ := r.object(top[key], key)
			for _, tool := range slices.Sorted(maps.Keys(tools)) {
				if tool != "vscode" {
					r.out.Ignored = append(r.out.Ignored, key+"."+tool)
					continue
				}
				vscode, _ := r.object(tools[tool], "customizations.vscode")
				for _, k := range slices.Sorted(maps.Keys(vscode)) {
					if k == "extensions" {
						r.extensions(vscode[k])
					} else {
						r.out.Ignored = append(r.out.Ignored, "customizations.vscode."+k)
					}
				}
			}
		default:
			r.out.Ignored = append(r.out.Ignored, key)
		}
	}
}

func (r *reader) object(raw []byte, path string) (map[string]json.RawMessage, bool) {
	var out map[string]json.RawMessage
	dec := json.NewDecoder(bytes.NewReader(raw))
	err := dec.Decode(&out)
	if err == nil {
		if _, more := dec.Token(); more != io.EOF {
			err = fmt.Errorf("something follows its end")
		}
	}
	switch {
	case err != nil && path == "":
		r.fail(nil, path, "it is not JSON with comments: %s", err)
	case err != nil || out == nil:
		r.fail(nil, path, "it must be an object")
	}
	return out, err == nil && out != nil
}

func (r *reader) extensions(raw json.RawMessage) {
	const path = "customizations.vscode.extensions"
	var ids []string
	if json.Unmarshal(raw, &ids) != nil || len(ids) > maxList {
		r.fail(nil, path, "it must be a list of at most %d extension ids", maxList)
		return
	}
	for _, id := range ids {
		id = strings.ToLower(id) // as policies write them
		switch {
		case strings.HasPrefix(id, "-"): // asks to leave out one another file adds
		case !agentapi.ExtensionID.MatchString(id):
			r.fail(nil, path, "%q is not an extension's id, such as ms-python.python", id)
		case !slices.Contains(r.out.Config.Extensions, id):
			r.out.Config.Extensions = append(r.out.Config.Extensions, id)
		}
	}
}

// postCreate turns postCreateCommand into setup steps. A text is a shell
// line by the format's own rules, a list is a program with its arguments, and
// an object names several, which the format runs side by side and Iglu one
// after another.
func (r *reader) postCreate(raw json.RawMessage) {
	const path = "postCreateCommand"
	add := func(name, path string, raw json.RawMessage) {
		var line string
		var argv []string
		if json.Unmarshal(raw, &line) == nil {
			if strings.TrimSpace(line) == "" {
				return
			}
			argv = []string{"/bin/sh", "-c", line}
		} else if json.Unmarshal(raw, &argv) != nil {
			r.fail(nil, path, "it must be a command, or a list of a program and its arguments")
			return
		}
		if err := agentapi.CheckJobCommand(argv, agentapi.JobWork, nil); err != nil {
			r.fail(nil, path, "%s", err)
			return
		}
		r.out.Config.Setup = append(r.out.Config.Setup, Step{Name: name, Run: argv, TimeoutMinutes: MaxStepMinutes})
	}
	var named map[string]json.RawMessage
	if json.Unmarshal(raw, &named) != nil || named == nil {
		add("postCreateCommand", path, raw)
		return
	}
	if len(named) > 20 {
		r.fail(nil, path, "it holds at most 20 commands")
		return
	}
	for _, name := range slices.Sorted(maps.Keys(named)) {
		if name == "" || len(name) > 100 || strings.ContainsAny(name, "\x00\r\n") {
			r.fail(nil, path, "each command needs a name of 1 to 100 characters")
			continue
		}
		add(name, path+"."+name, named[name])
	}
}

// forwardPorts turns ports into suggested sites. A "host:port" is one of
// another container, which an igloo does not have.
func (r *reader) forwardPorts(raw json.RawMessage) {
	const path = "forwardPorts"
	var ports []any
	if json.Unmarshal(raw, &ports) != nil || len(ports) > 20 {
		r.fail(nil, path, "it must be a list of at most 20 ports")
		return
	}
	for _, p := range ports {
		n, ok := p.(float64)
		switch {
		case !ok:
			r.warn(nil, path, "Iglu ignores %v: an igloo has no other containers", p)
		case n != float64(int(n)) || n < 1 || n > 65535:
			r.fail(nil, path, "%v is not a port", p)
		default:
			r.out.Config.Sites = append(r.out.Config.Sites, Site{Label: fmt.Sprintf("Port %d", int(n)), Port: int(n)})
		}
	}
}

// withoutComments turns JSON with comments and trailing commas into JSON,
// keeping every line where it was.
func withoutComments(in []byte) ([]byte, error) {
	in = bytes.TrimPrefix(in, []byte("\xef\xbb\xbf"))
	out := make([]byte, 0, len(in))
	comma := -1 // where in out a comma is that nothing followed yet
	for i := 0; i < len(in); i++ {
		c := in[i]
		switch {
		case c == '"':
			end := i + 1
			for end < len(in) && in[end] != '"' {
				if in[end] == '\\' {
					end++
				}
				end++
			}
			if end >= len(in) {
				return nil, fmt.Errorf("a text in it does not end")
			}
			out, comma, i = append(out, in[i:end+1]...), -1, end
		case c == '/' && i+1 < len(in) && in[i+1] == '/':
			for i < len(in) && in[i] != '\n' {
				i++
			}
			i-- // the line break stays
		case c == '/' && i+1 < len(in) && in[i+1] == '*':
			end := bytes.Index(in[i+2:], []byte("*/"))
			if end < 0 {
				return nil, fmt.Errorf("a comment in it does not end")
			}
			i += end + 3
		case c == ' ' || c == '\t' || c == '\r' || c == '\n':
			out = append(out, c)
		case c == ',':
			comma, out = len(out), append(out, c)
		default:
			if comma >= 0 && (c == '}' || c == ']') {
				out[comma] = ' '
			}
			out, comma = append(out, c), -1
		}
	}
	return out, nil
}
