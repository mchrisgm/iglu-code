// Package apidocs renders api/openapi.yaml as one HTML page with no scripts
// (spec §28: rendered docs at /api/docs).
package apidocs

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"fmt"
	"html/template"
	"maps"
	"slices"
	"strings"
	"sync"

	"go.yaml.in/yaml/v3"

	spec "github.com/mchrisgm/iglu-code/api"
)

var (
	//go:embed page.html
	pageHTML string
	//go:embed page.css
	pageCSS string

	page = template.Must(template.New("apidocs").Funcs(template.FuncMap{
		"paragraphs": func(s string) []string { return strings.Split(strings.TrimSpace(s), "\n\n") },
	}).Parse(pageHTML))

	// StyleHash is the page's inline style for its Content-Security-Policy.
	StyleHash = func() string {
		sum := sha256.Sum256([]byte(pageCSS))
		return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
	}()

	// Page is the rendered page. The file it comes from is built in, so it is
	// worked out once.
	Page = sync.OnceValues(func() ([]byte, error) { return render(spec.YAML) })
)

var methods = []string{"get", "post", "put", "patch", "delete", "head", "options"}

type document struct {
	CSS     template.CSS
	Title   string
	About   string
	Tags    []tagged
	Schemas []named
}

type tagged struct {
	Name       string
	Operations []operation
}

type operation struct {
	ID, Method, Path, Summary, Description string
	Parameters                             []field
	Body                                   *message
	Responses                              []message
}

type message struct {
	Status, Description string
	Content             []content
}

type content struct {
	Type   string
	Schema *shape
}

// shape is one schema: a link to a named one, or what it holds.
type shape struct {
	Ref, Kind, Description string
	Fields                 []field
	Of                     []*shape
}

type field struct {
	Name, In, Description string
	Required              bool
	Schema                *shape
}

type named struct {
	Name   string
	Schema *shape
}

type obj = map[string]any

func text(v any) string { s, _ := v.(string); return s }
func asObj(v any) obj   { o, _ := v.(obj); return o }
func list(v any) []any  { l, _ := v.([]any); return l }

type builder struct {
	root obj
	used map[string]bool // named schemas the shown operations reach
	todo []string
}

// resolve follows a $ref to a shared parameter, body or response.
func (b *builder) resolve(v any) obj {
	o := asObj(v)
	ref, ok := strings.CutPrefix(text(o["$ref"]), "#/components/")
	if !ok {
		return o
	}
	kind, name, _ := strings.Cut(ref, "/")
	return asObj(asObj(asObj(b.root["components"])[kind])[name])
}

func (b *builder) shape(v any) *shape {
	o := asObj(v)
	if o == nil {
		return nil
	}
	if ref, ok := strings.CutPrefix(text(o["$ref"]), "#/components/schemas/"); ok {
		if !b.used[ref] {
			b.used[ref] = true
			b.todo = append(b.todo, ref)
		}
		return &shape{Ref: ref}
	}
	s := &shape{Kind: text(o["type"]), Description: text(o["description"])}
	if f := text(o["format"]); f != "" {
		s.Kind += " (" + f + ")"
	}
	if values := list(o["enum"]); len(values) > 0 {
		parts := make([]string, len(values))
		for i, e := range values {
			parts[i] = fmt.Sprint(e)
		}
		s.Kind += ", one of " + strings.Join(parts, ", ")
	}
	for _, c := range []struct{ key, word string }{{"allOf", "all of"}, {"oneOf", "one of"}, {"anyOf", "any of"}} {
		for _, part := range list(o[c.key]) {
			s.Kind = c.word
			s.Of = append(s.Of, b.shape(part))
		}
	}
	if o["items"] != nil {
		s.Kind, s.Of = "list of", []*shape{b.shape(o["items"])}
	}
	if extra := asObj(o["additionalProperties"]); extra != nil {
		s.Kind, s.Of = "map of text to", []*shape{b.shape(extra)}
	}
	properties := asObj(o["properties"])
	for _, name := range slices.Sorted(maps.Keys(properties)) {
		p := b.shape(properties[name])
		s.Fields = append(s.Fields, field{Name: name, Schema: p, Required: slices.Contains(list(o["required"]), any(name))})
	}
	s.Kind = cmp.Or(s.Kind, "object")
	return s
}

func (b *builder) message(status string, v any) message {
	o := b.resolve(v)
	m := message{Status: status, Description: text(o["description"])}
	types := asObj(o["content"])
	for _, t := range slices.Sorted(maps.Keys(types)) {
		m.Content = append(m.Content, content{Type: t, Schema: b.shape(asObj(types[t])["schema"])})
	}
	return m
}

func render(raw []byte) ([]byte, error) {
	var root obj
	if err := yaml.Unmarshal(raw, &root); err != nil {
		return nil, fmt.Errorf("apidocs: %w", err)
	}
	b := &builder{root: root, used: map[string]bool{}}
	doc := document{CSS: template.CSS(pageCSS), Title: text(asObj(root["info"])["title"]), About: text(asObj(root["info"])["description"])} //nolint:gosec // G203: our own embedded stylesheet, not input
	byTag := map[string][]operation{}
	paths := asObj(root["paths"])
	for _, path := range slices.Sorted(maps.Keys(paths)) {
		item := asObj(paths[path])
		for _, method := range methods {
			o := asObj(item[method])
			if o == nil || slices.Contains(list(o["tags"]), any("internal")) {
				continue
			}
			op := operation{ID: text(o["operationId"]), Method: strings.ToUpper(method), Path: path,
				Summary: text(o["summary"]), Description: text(o["description"])}
			for _, v := range slices.Concat(list(item["parameters"]), list(o["parameters"])) {
				p := b.resolve(v)
				required, _ := p["required"].(bool)
				op.Parameters = append(op.Parameters, field{Name: text(p["name"]), In: text(p["in"]), Required: required,
					Description: text(p["description"]), Schema: b.shape(p["schema"])})
			}
			if o["requestBody"] != nil {
				m := b.message("", o["requestBody"])
				op.Body = &m
			}
			responses := asObj(o["responses"])
			for _, status := range slices.Sorted(maps.Keys(responses)) {
				op.Responses = append(op.Responses, b.message(status, responses[status]))
			}
			tag := "other"
			if tags := list(o["tags"]); len(tags) > 0 {
				tag = text(tags[0])
			}
			byTag[tag] = append(byTag[tag], op)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(byTag)) {
		doc.Tags = append(doc.Tags, tagged{Name: name, Operations: byTag[name]})
	}
	schemas := asObj(asObj(root["components"])["schemas"])
	found := map[string]*shape{}
	for len(b.todo) > 0 {
		name := b.todo[0]
		b.todo = b.todo[1:]
		found[name] = b.shape(schemas[name])
	}
	for _, name := range slices.Sorted(maps.Keys(found)) {
		doc.Schemas = append(doc.Schemas, named{Name: name, Schema: found[name]})
	}
	var out bytes.Buffer
	if err := page.Execute(&out, doc); err != nil {
		return nil, fmt.Errorf("apidocs: %w", err)
	}
	return out.Bytes(), nil
}
