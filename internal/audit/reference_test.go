package audit

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// TestEveryActionIsInTheReference reads the actions the code records and
// checks that docs/audit-events.md lists each one (spec §21, §32 item 3). An
// action is what an Event's Action is set to: a literal, a variable's literals,
// or the literals given to a helper that takes the action as an argument.
func TestEveryActionIsInTheReference(t *testing.T) {
	doc, err := os.ReadFile("../../docs/audit-events.md")
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]string{}
	set := token.NewFileSet()
	for _, root := range []string{"../../internal", "../../cmd"} {
		err := filepath.WalkDir(root, func(dir string, d fs.DirEntry, err error) error {
			if err != nil || !d.IsDir() {
				return err
			}
			names, err := filepath.Glob(filepath.Join(dir, "*.go"))
			if err != nil {
				return err
			}
			var files []*ast.File
			for _, name := range names {
				if strings.HasSuffix(name, "_test.go") || strings.HasSuffix(name, ".gen.go") {
					continue
				}
				f, err := parser.ParseFile(set, name, nil, 0)
				if err != nil {
					return err
				}
				files = append(files, f)
			}
			for at, action := range actionsIn(files) {
				found[action] = set.Position(at).String()
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(found) < 200 {
		t.Fatalf("found only %d actions: has the way they are recorded changed?", len(found))
	}
	listed := string(doc)
	for action, at := range found {
		// A literal that ends in "_" is the start of a name, such as
		// "barrier.crossing_" + decision.
		if !strings.Contains(listed, "`"+strings.TrimSuffix(action+"`", "_`")) {
			t.Errorf("%s records %q, which docs/audit-events.md does not list", at, action)
		}
	}
}

var actionPattern = regexp.MustCompile(`^[a-z_]+(\.[a-z_]+)+$`)

// actionsIn finds the actions recorded in one package's files, by position.
func actionsIn(files []*ast.File) map[token.Pos]string {
	out := map[token.Pos]string{}
	literals := func(e ast.Node) {
		ast.Inspect(e, func(n ast.Node) bool {
			if l, ok := n.(*ast.BasicLit); ok && l.Kind == token.STRING {
				if s, err := strconv.Unquote(l.Value); err == nil && actionPattern.MatchString(s) {
					out[l.Pos()] = s
				}
			}
			return true
		})
	}
	// helpers maps a function to the place of its action argument; it grows
	// while helpers that call helpers are found.
	helpers := map[string]int{}
	// source follows an action expression inside fn to its literals, and
	// reports whether it found a new helper.
	source := func(fn *ast.FuncDecl, e ast.Expr) bool {
		literals(e)
		id, ok := e.(*ast.Ident)
		if !ok {
			return false
		}
		i := 0
		for _, p := range fn.Type.Params.List {
			for _, n := range p.Names {
				if n.Name == id.Name {
					_, known := helpers[fn.Name.Name]
					helpers[fn.Name.Name] = i
					return !known
				}
				i++
			}
		}
		ast.Inspect(fn, func(n ast.Node) bool {
			a, ok := n.(*ast.AssignStmt)
			if ok {
				for j, l := range a.Lhs {
					if li, ok := l.(*ast.Ident); ok && li.Name == id.Name && j < len(a.Rhs) {
						literals(a.Rhs[j])
					}
				}
			}
			return true
		})
		return false
	}
	for again := true; again; {
		again = false
		for _, f := range files {
			for _, d := range f.Decls {
				fn, ok := d.(*ast.FuncDecl)
				if !ok {
					continue
				}
				ast.Inspect(fn, func(n ast.Node) bool {
					switch n := n.(type) {
					case *ast.CompositeLit:
						if !isEvent(n.Type) {
							return true
						}
						for _, el := range n.Elts {
							if kv, ok := el.(*ast.KeyValueExpr); ok {
								if k, ok := kv.Key.(*ast.Ident); ok && k.Name == "Action" && source(fn, kv.Value) {
									again = true
								}
							}
						}
					case *ast.CallExpr:
						name := ""
						switch c := n.Fun.(type) {
						case *ast.Ident:
							name = c.Name
						case *ast.SelectorExpr:
							name = c.Sel.Name
						}
						if i, ok := helpers[name]; ok && i < len(n.Args) && source(fn, n.Args[i]) {
							again = true
						}
					}
					return true
				})
			}
		}
	}
	return out
}

// isEvent is audit.Event, or Event inside this package.
func isEvent(t ast.Expr) bool {
	switch t := t.(type) {
	case *ast.Ident:
		return t.Name == "Event"
	case *ast.SelectorExpr:
		x, ok := t.X.(*ast.Ident)
		return ok && x.Name == "audit" && t.Sel.Name == "Event"
	}
	return false
}
