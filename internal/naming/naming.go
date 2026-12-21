// Package naming renders and checks names for repositories, projects, igloos
// and hosted sites from an admin's naming rule (spec §10.1).
package naming

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

// DefaultPattern is the allowed pattern when a rule sets none.
const DefaultPattern = `^[a-z0-9][a-z0-9-]{1,62}[a-z0-9]$`

// How far a person may change a generated name.
const (
	Locked   = "locked"
	Editable = "editable_within_rules"
)

// Rule is one naming rule, as the naming_rules table holds it.
type Rule struct {
	AppliesTo      string
	Template       string
	AllowedPattern string
	MinLen, MaxLen int
	Case           string // lower or any
	Separator      string
	ReservedWords  []string
	Uniqueness     string // provider_org or global
	UserEditable   string
}

// Vars are the values the template tokens take.
type Vars struct {
	Project, Name, User, Group, CostCentre string
	Now                                    time.Time
	// Seq is the number {seq} renders: the caller raises it until the name is free.
	Seq int
}

// Violation is one way a name breaks its rule.
type Violation struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

var tokenRe = regexp.MustCompile(`\{([^{}]*)\}`)

// Render fills the template's tokens and applies their filters.
func Render(template string, v Vars) (string, error) {
	if strings.Count(template, "{") != strings.Count(template, "}") {
		return "", errors.New("naming: unbalanced braces")
	}
	var err error
	out := tokenRe.ReplaceAllStringFunc(template, func(m string) string {
		s, e := token(m[1:len(m)-1], v)
		if e != nil && err == nil {
			err = e
		}
		return s
	})
	if err != nil {
		return "", err
	}
	if strings.ContainsAny(out, "{}") {
		return "", errors.New("naming: unbalanced braces")
	}
	return out, nil
}

func token(expr string, v Vars) (string, error) {
	parts := strings.Split(expr, "|")
	name, arg, _ := strings.Cut(parts[0], ":")
	var s string
	switch name {
	case "project":
		s = v.Project
	case "name":
		s = v.Name
	case "user":
		s = v.User
	case "group":
		s = v.Group
	case "costcentre":
		s = v.CostCentre
	case "yyyy":
		s = v.Now.Format("2006")
	case "yy":
		s = v.Now.Format("06")
	case "mm":
		s = v.Now.Format("01")
	case "seq":
		width := 1
		if arg != "" {
			n, err := strconv.Atoi(arg)
			if err != nil || n < 1 || n > 9 {
				return "", fmt.Errorf("naming: bad width in {%s}", expr)
			}
			width = n
		}
		s = fmt.Sprintf("%0*d", width, v.Seq)
	default:
		return "", fmt.Errorf("naming: unknown token {%s}", name)
	}
	if arg != "" && name != "seq" {
		return "", fmt.Errorf("naming: {%s} takes no argument", name)
	}
	for _, f := range parts[1:] {
		fname, farg, _ := strings.Cut(f, ":")
		switch fname {
		case "lower":
			s = strings.ToLower(s)
		case "upper":
			s = strings.ToUpper(s)
		case "kebab":
			s = join(s, "-")
		case "snake":
			s = join(s, "_")
		case "ascii":
			s = ascii(s)
		case "trunc":
			n, err := strconv.Atoi(farg)
			if err != nil || n < 1 {
				return "", fmt.Errorf("naming: bad length in |%s", f)
			}
			if r := []rune(s); len(r) > n {
				s = strings.TrimRight(string(r[:n]), "-_ ")
			}
		default:
			return "", fmt.Errorf("naming: unknown filter |%s", fname)
		}
	}
	return s, nil
}

// join lowercases s and joins its runs of letters and digits with sep.
func join(s, sep string) string {
	words := strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	return strings.Join(words, sep)
}

// ascii drops accents (é to e) and then anything still outside ASCII.
func ascii(s string) string {
	t := transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)
	out, _, err := transform.String(t, s)
	if err != nil {
		out = s
	}
	return strings.Map(func(r rune) rune {
		if r > unicode.MaxASCII {
			return -1
		}
		return r
	}, out)
}

// Prefix is the template's literal leading text, which an edited name must keep.
func Prefix(template string) string {
	if i := strings.IndexByte(template, '{'); i >= 0 {
		return template[:i]
	}
	return template
}

// Check lists how name breaks the rule and, when provider is set, that
// provider's own rules for repository names.
func (r Rule) Check(name, provider string) []Violation {
	var out []Violation
	add := func(code, msg string) { out = append(out, Violation{code, msg}) }
	pattern := r.AllowedPattern
	if pattern == "" {
		pattern = DefaultPattern
	}
	if re, err := regexp.Compile(pattern); err != nil || !re.MatchString(name) {
		add("pattern", "Use only the characters the rule allows: "+pattern)
	}
	n := len([]rune(name))
	if r.MinLen > 0 && n < r.MinLen {
		add("too_short", fmt.Sprintf("Use at least %d characters.", r.MinLen))
	}
	if r.MaxLen > 0 && n > r.MaxLen {
		add("too_long", fmt.Sprintf("Use at most %d characters.", r.MaxLen))
	}
	if r.Case == "lower" && name != strings.ToLower(name) {
		add("case", "Use lower case only.")
	}
	lower := strings.ToLower(name)
	for _, w := range r.ReservedWords {
		if w != "" && strings.Contains(lower, strings.ToLower(w)) {
			add("reserved", fmt.Sprintf("%q is a reserved word.", w))
			break
		}
	}
	if msg := providerRule(name, provider); msg != "" {
		add("provider", msg)
	}
	return out
}

// Azure DevOps repository names (learn.microsoft.com, "Naming restrictions",
// Git repository names, checked 2026-12-21).
var (
	adoBad      = "\\/:*?\"<>;#$*{},+=[]|"
	adoReserved = []string{"aux", "con", "nul", "prn", "server", "signalr", "web", "defaultcollection",
		"com1", "com2", "com3", "com4", "com5", "com6", "com7", "com8", "com9", "com10",
		"lpt1", "lpt2", "lpt3", "lpt4", "lpt5", "lpt6", "lpt7", "lpt8", "lpt9"}
	githubRe = regexp.MustCompile(`^[A-Za-z0-9._-]{1,100}$`)
)

func providerRule(name, provider string) string {
	switch provider {
	case "azure_devops":
		switch {
		case len([]rune(name)) > 64:
			return "Azure DevOps repository names have at most 64 characters."
		case strings.ContainsAny(name, adoBad) || strings.IndexFunc(name, unicode.IsControl) >= 0:
			return "Azure DevOps repository names cannot contain \\ / : * ? \" < > ; # $ { } , + = [ ] |."
		case strings.HasPrefix(name, "_"), strings.HasPrefix(name, "."), strings.HasSuffix(name, "."):
			return "Azure DevOps repository names cannot start with _ or . or end with ."
		case slices.Contains(adoReserved, strings.ToLower(name)):
			return "That name is reserved by Azure DevOps."
		}
	case "github":
		// shortcut: GitHub documents no formal rule; this is the set its
		// create-repository form keeps (letters, digits, . _ -, up to 100).
		if !githubRe.MatchString(name) || name == "." || name == ".." {
			return "GitHub repository names use letters, digits, . _ and - only, up to 100 characters."
		}
	}
	return ""
}

// CheckEdited checks a name the person changed from the generated one: the
// rule must allow edits, and the name must keep the template's prefix and
// still pass Check.
func (r Rule) CheckEdited(name, provider string) []Violation {
	if r.UserEditable != Editable {
		return []Violation{{"locked", "This name is set by your firm's naming rule and cannot be changed."}}
	}
	var out []Violation
	if p := Prefix(r.Template); !strings.HasPrefix(name, p) {
		out = append(out, Violation{"prefix", fmt.Sprintf("Keep the %q at the start.", p)})
	}
	return append(out, r.Check(name, provider)...)
}

// Follows reports whether the template could have given name: {project}, {name}
// and {seq} take anything, and every other token its value from v as a slug.
// For names a person types whole, where nothing is generated.
func (r Rule) Follows(name string, v Vars) bool {
	var pattern strings.Builder
	last := 0
	for _, m := range tokenRe.FindAllStringSubmatchIndex(r.Template, -1) {
		pattern.WriteString(regexp.QuoteMeta(r.Template[last:m[0]]))
		last = m[1]
		expr := r.Template[m[2]:m[3]]
		head, _, _ := strings.Cut(expr, "|")
		switch t, _, _ := strings.Cut(head, ":"); t {
		case "project", "name":
			// shortcut: a free part's filters, such as |trunc:30, are not checked.
			pattern.WriteString(".+")
		case "seq":
			pattern.WriteString("[0-9]+")
		default:
			value, err := token(expr, v)
			if value = join(ascii(value), "-"); err != nil || value == "" {
				return false // a part the rule asks for that the person has no value for
			}
			pattern.WriteString(regexp.QuoteMeta(value))
		}
	}
	pattern.WriteString(regexp.QuoteMeta(r.Template[last:]))
	re, err := regexp.Compile("^" + pattern.String() + "$")
	return err == nil && re.MatchString(name)
}

// CheckEdited checks whether name is one Suggest gives after v's, so it counts
// as generated even under a locked rule, and returns v moved on to it.
func (r Rule) Offered(v Vars, name string) (Vars, bool) {
	for range 99 {
		next, err := Suggest(r, v)
		if err != nil {
			break
		}
		v.Seq++
		if next == name {
			return v, true
		}
	}
	return v, false
}

// Suggest gives the next name to try after a collision: {seq} raised by one,
// or the separator and the next number appended when the template has none.
func Suggest(r Rule, v Vars) (string, error) {
	if strings.Contains(r.Template, "{seq") {
		v.Seq++
		return Render(r.Template, v)
	}
	name, err := Render(r.Template, v)
	if err != nil {
		return "", err
	}
	sep := r.Separator
	if sep == "" {
		sep = "-"
	}
	return name + sep + strconv.Itoa(max(v.Seq, 1)+1), nil
}
