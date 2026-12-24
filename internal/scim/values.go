package scim

import (
	"encoding/json"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgtype"
)

const (
	userSchema       = "urn:ietf:params:scim:schemas:core:2.0:User"
	groupSchema      = "urn:ietf:params:scim:schemas:core:2.0:Group"
	enterpriseSchema = "urn:ietf:params:scim:schemas:extension:enterprise:2.0:User"

	// textMax bounds every text Iglu keeps of a record.
	textMax = 255
)

// attribute is an attribute's name in small letters, without the schema that
// may stand before it: names are not case-sensitive (RFC 7643 §2.1), and those
// Iglu keeps are different in each schema.
func attribute(name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	for _, schema := range []string{userSchema, groupSchema, enterpriseSchema} {
		if rest, ok := strings.CutPrefix(name, strings.ToLower(schema)+":"); ok {
			return rest
		}
	}
	return name
}

// each calls do for every attribute of an object, always in the same order.
func each(object map[string]any, do func(name string, v any) error) error {
	for _, key := range slices.Sorted(maps.Keys(object)) {
		if err := do(attribute(key), object[key]); err != nil {
			return err
		}
	}
	return nil
}

// member returns the value under name in v, if v is an object that has it.
func member(v any, name string) any {
	object, _ := v.(map[string]any)
	for key, v := range object {
		if strings.EqualFold(key, name) {
			return v
		}
	}
	return nil
}

// list returns v as a list. One value stands for a list of it.
func list(v any) []any {
	switch v := v.(type) {
	case nil:
		return nil
	case []any:
		return v
	default:
		return []any{v}
	}
}

// text reads a text that may be left out.
func text(what string, v any) (string, error) {
	if v == nil {
		return "", nil
	}
	s, ok := v.(string)
	if !ok {
		return "", invalid("%s must be text.", what)
	}
	if s = strings.TrimSpace(s); utf8.RuneCountInString(s) > textMax {
		return "", invalid("%s is longer than %d characters.", what, textMax)
	}
	if strings.ContainsFunc(s, func(r rune) bool { return unicode.IsControl(r) || r == unicode.ReplacementChar }) {
		return "", invalid("%s has characters that cannot be shown.", what)
	}
	return s, nil
}

// truth reads a yes or no. Some providers send it as text.
func truth(what string, v any) (bool, error) {
	switch v := v.(type) {
	case bool:
		return v, nil
	case string:
		if b, err := strconv.ParseBool(strings.ToLower(v)); err == nil {
			return b, nil
		}
	}
	return false, invalid("%s must be true or false.", what)
}

// operation is one step of a PATCH (RFC 7644 §3.5.2).
type operation struct {
	op, path string
	value    any
}

// operations reads the steps of a PATCH.
func operations(body map[string]any) ([]operation, error) {
	const most = 1000
	steps, _ := member(body, "Operations").([]any)
	if len(steps) == 0 || len(steps) > most {
		return nil, &Refusal{Status: http.StatusBadRequest, Type: "invalidSyntax", Detail: "A PATCH needs a list of 1 to 1,000 Operations."}
	}
	out := make([]operation, 0, len(steps))
	for _, step := range steps {
		op, _ := member(step, "op").(string)
		path, _ := member(step, "path").(string)
		o := operation{op: strings.ToLower(op), path: path, value: member(step, "value")}
		switch o.op {
		case "add", "replace":
		case "remove":
			if path == "" {
				return nil, &Refusal{Status: http.StatusBadRequest, Type: "noTarget", Detail: "A remove operation needs a path."}
			}
		default:
			return nil, &Refusal{Status: http.StatusBadRequest, Type: "invalidSyntax", Detail: "An operation is add, replace or remove."}
		}
		out = append(out, o)
	}
	return out, nil
}

// selected is a path that picks some values of a list, such as
// members[value eq "…"] or emails[type eq "work"].value.
var selected = regexp.MustCompile(`(?i)^([a-z.]+)\[\s*([a-z.]+)\s+eq\s+("(?:[^"\\]|\\.)*"|true|false)\s*\](?:\.([a-z]+))?$`)

// comparison is the one filter Iglu knows: an attribute that equals a value.
var comparison = regexp.MustCompile(`(?i)^\s*([a-z0-9.:$-]+)\s+eq\s+("(?:[^"\\]|\\.)*"|true|false)\s*$`)

// literal reads the value a filter compares with.
func literal(s string) string {
	var text string
	if json.Unmarshal([]byte(s), &text) == nil {
		return text
	}
	return strings.ToLower(s)
}

// filter reads the filter of a list: the attribute, and what it must equal.
// Both are empty when there is none.
func filter(q url.Values, known ...string) (name, value string, err error) {
	raw := q.Get("filter")
	if raw == "" {
		return "", "", nil
	}
	if m := comparison.FindStringSubmatch(raw); m != nil {
		if name = attribute(m[1]); slices.Contains(known, name) {
			return name, literal(m[2]), nil
		}
	}
	return "", "", &Refusal{Status: http.StatusBadRequest, Type: "invalidFilter", Detail: "Iglu filters by one attribute with eq: " + strings.Join(known, ", ") + "."}
}

const (
	pageDefault = 100
	pageMax     = 200
)

// page reads which records of a list are wanted: how many to leave out, and
// how many to send at most.
func page(q url.Values) (skip, count int32, err error) {
	skip, count = 0, pageDefault
	if raw := q.Get("startIndex"); raw != "" {
		n, err := strconv.ParseInt(raw, 10, 32)
		if err != nil {
			return 0, 0, invalid("startIndex must be a number.")
		}
		skip = int32(max(n, 1) - 1) //nolint:gosec // G115: read as 32 bits
	}
	if raw := q.Get("count"); raw != "" {
		n, err := strconv.ParseInt(raw, 10, 32)
		if err != nil {
			return 0, 0, invalid("count must be a number.")
		}
		count = int32(min(max(n, 0), pageMax)) //nolint:gosec // G115: 200 at most
	}
	return skip, count, nil
}

// listed is the answer to a list.
func listed(total int64, skip int32, records []any) reply {
	return reply{status: http.StatusOK, body: map[string]any{
		"schemas":      []string{"urn:ietf:params:scim:api:messages:2.0:ListResponse"},
		"totalResults": total, "startIndex": skip + 1, "itemsPerPage": len(records), "Resources": records,
	}}
}

// ids reads the records that values of members name.
func ids(values []any) ([]pgtype.UUID, error) {
	out := make([]pgtype.UUID, 0, len(values))
	for _, v := range values {
		if strings.EqualFold(kindOf(v), "Group") {
			return nil, errNested
		}
		s, ok := v.(string)
		if !ok {
			s, ok = member(v, "value").(string)
		}
		var id pgtype.UUID
		if !ok || id.Scan(s) != nil {
			return nil, errNoMember
		}
		out = append(out, id)
	}
	return out, nil
}

func kindOf(v any) string {
	kind, _ := member(v, "type").(string)
	return kind
}

var (
	errNested = &Refusal{Status: http.StatusBadRequest, Type: "invalidValue",
		Detail: "A group cannot be a member of a group here. Have the provider send the people of the groups inside it as direct members."}
	errNoMember = &Refusal{Status: http.StatusBadRequest, Type: "invalidValue", Detail: "A member is not a person Iglu was sent. Send the person first."}
)
