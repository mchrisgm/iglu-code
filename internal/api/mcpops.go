package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"unicode"

	"go.yaml.in/yaml/v3"

	spec "github.com/mchrisgm/iglu-code/api"
	"github.com/mchrisgm/iglu-code/internal/identity"
)

// An assistant that works as its person reaches everything that has no tool of
// its own through the API's operations (extension spec §53): it finds one,
// reads what it takes, and calls it. The call goes through the API's own
// routes as the person, so it can do no more than their pages.

// assistedKey is the context key of the session for a request that an
// assistant makes through call_operation.
type assistedKey struct{}

// mcpOperation is an operation of api/openapi.yaml.
type mcpOperation struct {
	id, method, path, area, summary string
	bodyType                        string // empty when it takes none
	spec                            map[string]any
	params                          []map[string]any
}

// admin says that the operation needs a role, or a group of one's own.
func (o mcpOperation) admin() bool {
	return strings.HasPrefix(o.path, "/api/admin/") || strings.HasPrefix(o.path, "/api/groups/") || strings.HasPrefix(o.path, "/api/home")
}

// keptAreas are the parts of the API that are for browsers, programs and
// other servers.
var keptAreas = []string{"assistants", "auth", "cli", "health", "internal", "mock", "scim", "webhooks"}

// keptOperations are what a person does themselves, by the reason.
var keptOperations = map[string]string{
	"startLink": keptSignIn, "unlinkIdentity": keptSignIn, "startAdoPush": keptSignIn, "unlinkAdoPush": keptSignIn, "startSignInTest": keptSignIn,
	"endMyOtherSessions": keptSignIn, "addMySshKey": keptSignIn, "createAssistantKey": keptSignIn, "confirmMyAssistant": keptSignIn,
	"createScimToken": keptSignIn, "putMyDataCredential": keptSignIn,
	"enterPasscode": keptSignIn, "setHomePasscode": keptSignIn, "setHomeProxmox": keptSignIn, "setHomeGithub": keptSignIn, "removeHomeGithub": keptSignIn,
	"makeHomeHttps": keptSignIn, "setHomeHttps": keptSignIn, "getHomeCertificate": keptSignIn,
	"getFirstStart": keptStart, "tryFirstStartProxmox": keptStart, "finishFirstStart": keptStart,
	"openSharedView": keptOpen, "joinCollabSession": keptOpen,
	"readSharedFile": keptContent, "previewDownloadFile": keptContent, "readIglooFile": keptContent, "getJobRunLog": keptContent, "getIglooSetupLog": keptContent,
}

const (
	keptSignIn  = "It is about how people sign in, or gives out a password or key, so the person does it themselves in Iglu."
	keptStart   = "It is for an Iglu that nobody has set up yet."
	keptOpen    = "It opens a page in the person's browser. Tell them where it is in Iglu."
	keptContent = "It shows what is in files and logs. For the person's own igloos use read_file, run_command or job_log_tail."
)

// readTypes are the answers that an assistant can read.
var readTypes = []string{"application/json", "application/yaml", "text/csv", "text/plain"}

var apiSpec = sync.OnceValue(func() map[string]any {
	var root map[string]any
	if err := yaml.Unmarshal(spec.YAML, &root); err != nil {
		panic(err) // the file is built in, and every test reads it
	}
	return root
})

// mcpOperations are the operations an assistant can be offered, by their path.
var mcpOperations = sync.OnceValue(func() []mcpOperation {
	var out []mcpOperation
	paths := apiSpec()["paths"].(map[string]any)
	for _, path := range slices.Sorted(maps.Keys(paths)) {
		item := paths[path].(map[string]any)
		for _, method := range []string{"get", "post", "put", "patch", "delete"} {
			o, ok := item[method].(map[string]any)
			if !ok {
				continue
			}
			op := mcpOperation{id: o["operationId"].(string), method: strings.ToUpper(method), path: path, spec: o}
			op.summary, _ = o["summary"].(string)
			tags, _ := o["tags"].([]any)
			op.area, _ = tags[0].(string)
			if slices.Contains(keptAreas, op.area) || !answersText(o) {
				continue
			}
			if body := specRef(o["requestBody"]); body != nil {
				types := slices.Collect(maps.Keys(body["content"].(map[string]any)))
				if op.bodyType = types[0]; len(types) != 1 || op.bodyType != "application/json" && op.bodyType != "application/yaml" {
					continue // it takes an upload
				}
			}
			for _, from := range []any{item["parameters"], o["parameters"]} {
				list, _ := from.([]any)
				for _, p := range list {
					op.params = append(op.params, specRef(p))
				}
			}
			out = append(out, op)
		}
	}
	return out
})

// specRef follows a $ref to a shared parameter, body, response or schema.
func specRef(v any) map[string]any {
	o, _ := v.(map[string]any)
	ref, ok := o["$ref"].(string)
	if !ok {
		return o
	}
	var at any = apiSpec()
	for part := range strings.SplitSeq(strings.TrimPrefix(ref, "#/"), "/") {
		at = at.(map[string]any)[part]
	}
	return at.(map[string]any)
}

// answersText says that an operation answers with text, or nothing, and not
// with a stream, a file, or a page to go to.
func answersText(o map[string]any) bool {
	readable := true
	for status, r := range o["responses"].(map[string]any) {
		switch status[0] {
		case '1', '3':
			return false
		case '2':
			content, _ := specRef(r)["content"].(map[string]any)
			readable = readable && (len(content) == 0 || slices.ContainsFunc(readTypes, func(t string) bool { return content[t] != nil }))
		}
	}
	return readable
}

// mayAdmin says that the assistant was given its person's admin access, and
// that their sign-in still counts for it.
func mayAdmin(session identity.Session) bool { return session.AuthProvider != cliProvider }

const noAdminNote = "Administration is left out: the person did not give this assistant their admin access, or has none, or has to sign in to Iglu again."

func findOperationsTool(_ *Server, _ context.Context, session identity.Session, in struct {
	Query string `json:"query,omitempty" jsonschema:"Words to look for, such as: transfer igloo. The areas are listed when it is left out."`
	Area  string `json:"area,omitempty" jsonschema:"Only this area."`
}) (any, error) {
	type found struct {
		Operation string `json:"operation"`
		Method    string `json:"method"`
		Area      string `json:"area"`
		Summary   string `json:"summary"`
		hits      int
	}
	words := strings.FieldsFunc(strings.ToLower(in.Query), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	list, areas, out := []found{}, map[string]int{}, map[string]any{}
	for _, op := range mcpOperations() {
		if keptOperations[op.id] != "" {
			continue
		}
		if op.admin() && !mayAdmin(session) {
			out["note"] = noAdminNote
			continue
		}
		areas[op.area]++
		if in.Area != "" && !strings.EqualFold(in.Area, op.area) {
			continue
		}
		one := found{Operation: op.id, Method: op.method, Area: op.area, Summary: op.summary}
		id, text := strings.ToLower(op.id), strings.ToLower(op.path+" "+op.summary)
		for _, w := range words {
			w = strings.TrimSuffix(w, "s")
			if strings.Contains(id, w) {
				one.hits += 2
			}
			if strings.Contains(text, w) {
				one.hits++
			}
		}
		if one.hits > 0 || in.Area != "" && len(words) == 0 {
			list = append(list, one)
		}
	}
	if len(words) == 0 && in.Area == "" {
		out["areas"] = areas
		return out, nil
	}
	slices.SortStableFunc(list, func(a, b found) int { return b.hits - a.hits })
	if most := 30; len(words) > 0 && len(list) > most {
		out["left_out"], list = len(list)-most, list[:most]
	}
	out["operations"] = list
	return out, nil
}

// oneOperation is the operation an assistant names, unless it is kept from it.
func oneOperation(session identity.Session, id string) (mcpOperation, error) {
	if why := keptOperations[id]; why != "" {
		return mcpOperation{}, refuse(http.StatusForbidden, "not_for_assistants", "An assistant cannot use %s. %s", id, why)
	}
	i := slices.IndexFunc(mcpOperations(), func(o mcpOperation) bool { return o.id == id })
	if i < 0 {
		return mcpOperation{}, refuse(http.StatusNotFound, "unknown_operation", "There is no operation %q for assistants. find_operations looks for one.", truncate(id, 80))
	}
	op := mcpOperations()[i]
	if op.admin() && !mayAdmin(session) {
		return mcpOperation{}, refuse(http.StatusForbidden, "no_admin", "%s is administration, which this assistant may not do: the person did not give it their admin access, or has none, or has to sign in to Iglu again.", id)
	}
	return op, nil
}

type operationArgument struct {
	Operation string `json:"operation" jsonschema:"The operation's name, from find_operations."`
}

func describeOperationTool(_ *Server, _ context.Context, session identity.Session, in operationArgument) (any, error) {
	op, err := oneOperation(session, in.Operation)
	if err != nil {
		return nil, err
	}
	out := map[string]any{"operation": op.id, "method": op.method, "summary": op.summary, "changes_something": !op.reads()}
	if about, _ := op.spec["description"].(string); about != "" {
		out["description"] = about
	}
	for _, p := range op.params {
		in := map[string]string{"path": "path", "query": "query", "header": "headers"}[p["in"].(string)]
		if in == "" {
			continue
		}
		of, _ := out[in].(map[string]any)
		if of == nil {
			of = map[string]any{}
			out[in] = of
		}
		one := maps.Clone(unfolded(p["schema"], 3))
		if p["description"] != nil {
			one["description"] = p["description"]
		}
		if p["required"] == true {
			one["required"] = true
		}
		of[p["name"].(string)] = one
	}
	if body := specRef(op.spec["requestBody"]); body != nil {
		if op.bodyType == "application/json" {
			out["body"] = unfolded(body["content"].(map[string]any)[op.bodyType].(map[string]any)["schema"], 8)
		} else {
			out["body"] = map[string]any{"type": "string", "description": "The text of a YAML file."}
		}
	}
	for status, r := range op.spec["responses"].(map[string]any) {
		if content, _ := specRef(r)["content"].(map[string]any); status[0] == '2' && content["application/json"] != nil {
			out["answer"] = unfolded(content["application/json"].(map[string]any)["schema"], 2)
		}
	}
	return out, nil
}

// unfolded is a schema with what it refers to in place, as deep as deep.
func unfolded(v any, deep int) map[string]any {
	of := specRef(v)
	out := map[string]any{}
	for k, part := range of {
		switch k {
		case "properties":
			if deep == 0 {
				out["description"] = strings.TrimSpace(fmt.Sprint(cmpText(of["description"]), " (its fields are left out here)"))
				continue
			}
			fields := map[string]any{}
			for name, p := range part.(map[string]any) {
				fields[name] = unfolded(p, deep-1)
			}
			out[k] = fields
		case "items", "additionalProperties":
			if _, is := part.(map[string]any); !is {
				out[k] = part
			} else if deep > 0 {
				out[k] = unfolded(part, deep-1)
			}
		case "allOf", "oneOf", "anyOf":
			if deep == 0 {
				continue
			}
			var all []any
			for _, p := range part.([]any) {
				all = append(all, unfolded(p, deep-1))
			}
			out[k] = all
		default:
			if _, has := out[k]; !has {
				out[k] = part
			}
		}
	}
	if own, _ := v.(map[string]any); own["description"] != nil { // beside a $ref
		out["description"] = own["description"]
	}
	return out
}

func cmpText(v any) string { s, _ := v.(string); return s }

// reads says that an operation changes nothing: a GET, or one that only
// checks or previews what it is sent.
func (o mcpOperation) reads() bool {
	return o.method == http.MethodGet || o.method == http.MethodPost && (strings.HasPrefix(o.id, "preview") || strings.HasPrefix(o.id, "validate"))
}

type operationCall struct {
	Operation string            `json:"operation" jsonschema:"The operation's name, from find_operations."`
	Path      map[string]any    `json:"path,omitempty" jsonschema:"The values that describe_operation lists under path."`
	Query     map[string]any    `json:"query,omitempty" jsonschema:"The values it lists under query."`
	Headers   map[string]string `json:"headers,omitempty" jsonschema:"The values it lists under headers, such as Iglu-Change-Reason."`
	Body      any               `json:"body,omitempty" jsonschema:"The body, as it describes it."`
}

func callOperationTool(s *Server, ctx context.Context, session identity.Session, in operationCall) (mcpPlan, error) {
	op, err := oneOperation(session, in.Operation)
	if err != nil {
		return mcpPlan{}, err
	}
	target, header, err := op.address(in)
	if err != nil {
		return mcpPlan{}, err
	}
	var body []byte
	if text, is := in.Body.(string); op.bodyType == "application/yaml" && is {
		body = []byte(text)
	} else if op.bodyType == "" && in.Body != nil {
		return mcpPlan{}, refuse(http.StatusBadRequest, "bad_arguments", "%s takes no body.", op.id)
	} else if in.Body != nil {
		if body, err = json.Marshal(in.Body); err != nil {
			return mcpPlan{}, err
		}
	}
	plan := mcpPlan{now: op.reads(), do: func(ctx context.Context) (any, error) {
		return s.operate(ctx, session, op, target, header, body)
	}}
	if plan.now {
		return plan, nil
	}
	preview := map[string]any{"does": op.summary, "operation": op.id}
	for name, given := range map[string]any{"path": in.Path, "query": in.Query, "headers": in.Headers, "body": in.Body} {
		if raw, err := json.Marshal(given); err == nil && string(raw) != "null" {
			preview[name] = given
		}
	}
	if about := s.operationIsAbout(ctx, session, op, in); about != nil {
		preview["about"] = about
	}
	plan.preview = preview
	return plan, nil
}

// address is where the operation is with these values, and its headers.
func (o mcpOperation) address(in operationCall) (string, http.Header, error) {
	path, query, header := o.path, url.Values{}, http.Header{}
	known := map[string]bool{}
	for _, p := range o.params {
		name, where := p["name"].(string), p["in"].(string)
		var v any
		given := false
		switch where {
		case "path":
			v, given = in.Path[name]
		case "query":
			v, given = in.Query[name]
		case "header":
			v, given = in.Headers[name]
			where = "headers"
		}
		known[where+"."+name] = true
		if !given {
			if p["required"] == true {
				return "", nil, refuse(http.StatusBadRequest, "bad_arguments", "%s needs %s in %s.", o.id, name, where)
			}
			continue
		}
		values := []any{v}
		if many, is := v.([]any); is && where == "query" {
			values = many
		}
		for _, one := range values {
			text, is := one.(string)
			if !is {
				raw, err := json.Marshal(one)
				if err != nil {
					return "", nil, err
				}
				text = string(raw)
			}
			switch where {
			case "path":
				if text == "" || text == "." || text == ".." {
					return "", nil, refuse(http.StatusBadRequest, "bad_arguments", "%q cannot be the %s.", text, name)
				}
				path = strings.ReplaceAll(path, "{"+name+"}", url.PathEscape(text))
			case "query":
				query.Add(name, text)
			case "headers":
				header.Set(name, text)
			}
		}
	}
	for where, names := range map[string][]string{"path": slices.Collect(maps.Keys(in.Path)), "query": slices.Collect(maps.Keys(in.Query)), "headers": slices.Collect(maps.Keys(in.Headers))} {
		for _, name := range names {
			if !known[where+"."+name] {
				return "", nil, refuse(http.StatusBadRequest, "bad_arguments", "%s takes no %s in %s. describe_operation says what it takes.", o.id, truncate(name, 80), where)
			}
		}
	}
	if len(query) > 0 {
		path += "?" + query.Encode()
	}
	return path, header, nil
}

// maxOperationAnswer is how much of an answer an assistant gets.
const maxOperationAnswer = 100 << 10

// operate makes the call through the API's own routes, as the person.
func (s *Server) operate(ctx context.Context, session identity.Session, op mcpOperation, target string, header http.Header, body []byte) (any, error) {
	rec := &recorded{header: http.Header{}}
	//nolint:gosec // G704: served by this server's own mux, never sent over the network
	req, err := http.NewRequestWithContext(context.WithValue(ctx, assistedKey{}, session), op.method, target, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header = header
	if len(body) > 0 {
		req.Header.Set("Content-Type", op.bodyType)
	}
	s.mux.ServeHTTP(rec, req)
	raw := rec.body.Bytes()
	if !rec.ok() {
		no := refused{status: rec.status}
		if json.Unmarshal(raw, &no.body) != nil || no.body.Message == "" {
			return nil, refuse(rec.status, "refused", "Iglu answered %d %s.", rec.status, http.StatusText(rec.status))
		}
		if no.body.Error == stepUpRequired.body.Error {
			no.body.Details = nil
			no.body.Message = "Nothing was done. Iglu wants to know that it is the person who changes this. Ask them to open " + s.address(ctx) + "/profile, sign in again there if asked, and choose Confirm admin access for this assistant. Then try again."
		}
		return nil, refusedErr{no}
	}
	out := map[string]any{"status": rec.status}
	switch {
	case len(raw) > maxOperationAnswer:
		out["text"], out["left_out_bytes"] = strings.ToValidUTF8(string(raw[:maxOperationAnswer]), ""), len(raw)-maxOperationAnswer
	case json.Valid(raw):
		out["answer"] = json.RawMessage(raw)
	case len(raw) > 0:
		out["text"] = string(raw)
	}
	return out, nil
}

// operationIsAbout names what a change is about, so that a preview says more
// than an id: what GET answers at the change's address, or above it.
func (s *Server) operationIsAbout(ctx context.Context, session identity.Session, op mcpOperation, in operationCall) map[string]any {
	for path := op.path; strings.Contains(path, "{"); path = path[:strings.LastIndexByte(path, '/')] {
		if !strings.HasSuffix(path, "}") {
			continue
		}
		i := slices.IndexFunc(mcpOperations(), func(o mcpOperation) bool { return o.method == http.MethodGet && o.path == path })
		if i < 0 {
			continue
		}
		get, values := mcpOperations()[i], map[string]any{}
		for name, v := range in.Path {
			if strings.Contains(path, "{"+name+"}") {
				values[name] = v
			}
		}
		target, _, err := get.address(operationCall{Path: values})
		if err != nil {
			return nil // it needs more than the path
		}
		got, err := s.operate(ctx, session, get, target, http.Header{}, nil)
		if err != nil {
			return nil // the change itself will say why
		}
		raw, _ := got.(map[string]any)["answer"].(json.RawMessage)
		var all, about map[string]any
		_ = json.Unmarshal(raw, &all)
		for _, k := range []string{"name", "title", "display_name", "slug", "status", "state"} {
			if v, is := all[k].(string); is && v != "" {
				if about == nil {
					about = map[string]any{}
				}
				about[k] = v
			}
		}
		return about
	}
	return nil
}
