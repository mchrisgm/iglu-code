package learning

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"

	"cel.dev/cel-go/cel"
	"cel.dev/cel-go/common"
	"cel.dev/cel-go/common/ast"
	"cel.dev/cel-go/common/types"
	"cel.dev/cel-go/common/types/ref"
	"cel.dev/cel-go/parser"

	"github.com/mchrisgm/iglu-code/internal/registry"
)

// Facts are what an expression may read about a person (spec §29.3): their
// effective entitlements, keyed as in the registry ("hosting.enabled"), the
// data sources they are entitled to and the admin permissions they hold.
type Facts struct {
	Entitlements map[string]json.RawMessage
	DataAccess   []DataSource
	Permissions  []string
	// Home is true where Iglu is one person's (home spec §44): what needs other
	// people is then not offered.
	Home bool
}

// DataSource is one entitled data source, as data_access lists it.
type DataSource struct {
	Slug           string `json:"slug"`
	Classification string `json:"classification"`
	Environment    string `json:"environment"`
	// Type is the kind of source, such as postgres, smb or nfs.
	Type string `json:"type"`
	// Tags are the source's tags; not readable by expressions.
	Tags []string `json:"-"`
}

// The CEL environment is built once: one dyn variable per top-level group
// of policy fields ("hosting", "workspace", ...) plus data_access,
// permissions (so admin tutorials go only to admins) and home, and only
// CEL's standard functions and the any() macro (spec §29.3).
var (
	envOnce sync.Once
	env     *cel.Env
	envErr  error
)

// any binds each element of data_access as source, and of any other list as
// it: data_access.any(source.slug == 'trades-uat') (spec §29.3).
var anyMacro = parser.NewReceiverMacro("any", 1, func(eh parser.ExprHelper, target ast.Expr, args []ast.Expr) (ast.Expr, *common.Error) {
	name := "it"
	if target.Kind() == ast.IdentKind && target.AsIdent() == "data_access" {
		name = "source"
	}
	return parser.MakeExists(eh, target, []ast.Expr{eh.NewIdent(name), args[0]})
})

func celEnv() (*cel.Env, error) {
	envOnce.Do(func() {
		opts := []cel.EnvOption{cel.Macros(anyMacro), cel.Variable("data_access", cel.ListType(cel.MapType(cel.StringType, cel.StringType))), cel.Variable("permissions", cel.ListType(cel.StringType)),
			cel.Variable("home", cel.BoolType)}
		for _, g := range groups() {
			opts = append(opts, cel.Variable(g, cel.DynType))
		}
		env, envErr = cel.NewEnv(opts...)
	})
	return env, envErr
}

// groups are the top-level names of the policy fields.
func groups() []string {
	var out []string
	for _, d := range registry.All() {
		if !slices.Contains(d.Scopes, registry.ScopePolicy) {
			continue
		}
		g, _, _ := strings.Cut(d.Key, ".")
		if !slices.Contains(out, g) {
			out = append(out, g)
		}
	}
	return out
}

// checkExpr compiles an expression and checks it gives a bool; empty is fine.
func checkExpr(expr string) error {
	_, err := compile(expr)
	return err
}

// programs caches compiled expressions: tutorials are few and fixed, and a
// listing evaluates each one per person.
var programs sync.Map

func compile(expr string) (cel.Program, error) {
	if p, ok := programs.Load(expr); ok {
		return p.(cel.Program), nil
	}
	prg, err := compileNew(expr)
	if err == nil && prg != nil {
		programs.Store(expr, prg)
	}
	return prg, err
}

func compileNew(expr string) (cel.Program, error) {
	if strings.TrimSpace(expr) == "" {
		return nil, nil
	}
	if len(expr) > 500 {
		return nil, fmt.Errorf("at most 500 characters")
	}
	e, err := celEnv()
	if err != nil {
		return nil, err
	}
	checked, iss := e.Compile(expr)
	if iss.Err() != nil {
		return nil, iss.Err()
	}
	if checked.OutputType() != cel.BoolType && checked.OutputType() != cel.DynType {
		return nil, fmt.Errorf("must be true or false, not %s", checked.OutputType())
	}
	prg, err := e.Program(checked, cel.CostLimit(10000))
	if err != nil || checked.OutputType() == cel.BoolType {
		return prg, err
	}
	// The compiler does not know what a policy field holds, so the defaults show
	// it: a field alone that is not on or off would never hold (D-189).
	out, _, err := prg.Eval(Facts{Entitlements: policyDefaults()}.activation())
	if err != nil {
		return nil, err
	}
	if out.Type() != types.BoolType {
		return nil, fmt.Errorf("must be true or false, not %s; compare it with a value", out.Type().TypeName())
	}
	return prg, nil
}

// policyDefaults are every policy field's default value.
func policyDefaults() map[string]json.RawMessage {
	out := map[string]json.RawMessage{}
	for _, d := range registry.All() {
		if slices.Contains(d.Scopes, registry.ScopePolicy) {
			out[d.Key], _ = json.Marshal(d.Default)
		}
	}
	return out
}

// Holds evaluates an expression for a person: empty holds, and so does
// nothing else that fails to give true. An expression that errors (such as a
// field the person has no value for) does not hold.
func Holds(expr string, f Facts) bool {
	prg, err := compile(expr)
	if err != nil {
		return false
	}
	if prg == nil {
		return true
	}
	out, _, err := prg.Eval(f.activation())
	return err == nil && out == types.True
}

// activation turns the facts into CEL variables: "hosting.enabled" becomes
// hosting["enabled"]. An enum whose options are ordered (it merges by most
// or least permissive) compares by that order, so
// hosting.max_exposure >= 'iglu_users' means "at least iglu_users".
func (f Facts) activation() map[string]any {
	vars := map[string]any{}
	for _, g := range groups() {
		vars[g] = map[string]any{}
	}
	for key, raw := range f.Entitlements {
		g, name, ok := strings.Cut(key, ".")
		m, known := vars[g].(map[string]any)
		if !ok || !known {
			continue
		}
		var v any
		if json.Unmarshal(raw, &v) != nil {
			continue
		}
		if d, ok := registry.Lookup(key); ok && d.Type == registry.TypeEnum && (d.Merge == registry.MergeMostPermissive || d.Merge == registry.MergeLeastPermissive) {
			if s, ok := v.(string); ok {
				v = ranked{String: types.String(s), order: d.Allowed}
			}
		}
		m[name] = v
	}
	sources := make([]map[string]string, 0, len(f.DataAccess))
	for _, s := range f.DataAccess {
		sources = append(sources, map[string]string{"slug": s.Slug, "classification": s.Classification, "environment": s.Environment, "type": s.Type})
	}
	vars["data_access"] = sources
	vars["permissions"] = append([]string{}, f.Permissions...)
	vars["home"] = f.Home
	return vars
}

// ranked is an enum value that orders by its field's options.
type ranked struct {
	types.String
	order []string
}

// Compare implements traits.Comparer.
func (r ranked) Compare(other ref.Val) ref.Val {
	s, ok := other.(types.String)
	a, b := slices.Index(r.order, string(r.String)), slices.Index(r.order, string(s))
	if !ok || a < 0 || b < 0 {
		return types.NewErr("%q and %v cannot be ordered", string(r.String), other)
	}
	return types.Int(min(max(a-b, -1), 1))
}
