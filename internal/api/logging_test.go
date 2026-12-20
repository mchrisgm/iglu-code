package api

import (
	"bytes"
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
)

// Spec §19.4: ts, level, request_id, user_id, igloo_id, event and msg.
func TestLogLinesCarryTheRequestsFields(t *testing.T) {
	logs := captureLogs(t)
	ctx := context.WithValue(context.Background(), logKey{}, &logFields{requestID: "r1"})
	noteLogUser(ctx, "u1")
	noteLogIgloo(ctx, "i1")
	slog.InfoContext(ctx, "something happened", "event", "test.happened")

	line := logs()[0]
	for key, want := range map[string]any{"level": "INFO", "msg": "something happened", "event": "test.happened",
		"request_id": "r1", "user_id": "u1", "igloo_id": "i1"} {
		if line[key] != want {
			t.Errorf("%s = %v, want %v", key, line[key], want)
		}
	}
	if _, ok := line["ts"]; !ok {
		t.Error("no ts")
	}
	if _, ok := line["time"]; ok {
		t.Error("time is still there; it is called ts")
	}
}

func TestALogLineKeepsTheFieldsItGives(t *testing.T) {
	var buf bytes.Buffer
	ctx := context.WithValue(context.Background(), logKey{}, &logFields{requestID: "r1", userID: "session-user"})
	NewLogger(&buf).InfoContext(ctx, "x", "event", "test.x", "user_id", "named-user")
	if got := strings.Count(buf.String(), `"user_id"`); got != 1 {
		t.Errorf("user_id appears %d times: %s", got, buf.String())
	}
	if !strings.Contains(buf.String(), `"user_id":"named-user"`) {
		t.Errorf("the call's own user_id was replaced: %s", buf.String())
	}
}

func TestLogsOutsideARequestHaveNoRequestFields(t *testing.T) {
	logs := captureLogs(t)
	slog.Info("started", "event", "test.started")
	for _, key := range []string{"request_id", "user_id", "igloo_id"} {
		if _, ok := logs()[0][key]; ok {
			t.Errorf("%s set outside a request", key)
		}
	}
}

func TestIglooPathTakesOnlyAnIglooID(t *testing.T) {
	for path, want := range map[string]string{
		"/api/igloos/0b9e2f4c-1d2a-4c3b-8e7f-123456789abc/start": "0b9e2f4c-1d2a-4c3b-8e7f-123456789abc",
		"/api/igloos/0b9e2f4c-1d2a-4c3b-8e7f-123456789abc":       "0b9e2f4c-1d2a-4c3b-8e7f-123456789abc",
		"/api/igloos/choices":                                    "",
		"/api/igloos/0b9e2f4c-1d2a-4c3b-8e7f-123456789abcX":      "",
		"/api/admin/igloos/0b9e2f4c-1d2a-4c3b-8e7f-123456789abc": "",
	} {
		got := ""
		if m := iglooPath.FindStringSubmatch(path); m != nil {
			got = m[1]
		}
		if got != want {
			t.Errorf("%s: igloo %q, want %q", path, got, want)
		}
	}
}

// Every log call in the server names its event (spec §19.4), so lines can be
// found by what happened rather than by their wording. The agent and host
// daemon log to journald inside their machines and are left out.
func TestEveryServerLogCallNamesAnEvent(t *testing.T) {
	skip := map[string]bool{"agent": true, "hostd": true, "iglu-agent": true, "iglu-hostd": true, "iglu-admin": true}
	fset := token.NewFileSet()
	calls := 0
	for _, root := range []string{"../../internal", "../../cmd"} {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() && skip[d.Name()] {
				return filepath.SkipDir
			}
			if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			file, err := parser.ParseFile(fset, path, nil, 0)
			if err != nil {
				return err
			}
			ast.Inspect(file, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				if pkg, ok := sel.X.(*ast.Ident); !ok || pkg.Name != "slog" ||
					!strings.HasPrefix(sel.Sel.Name, "Info") && !strings.HasPrefix(sel.Sel.Name, "Warn") &&
						!strings.HasPrefix(sel.Sel.Name, "Error") && !strings.HasPrefix(sel.Sel.Name, "Debug") {
					return true
				}
				calls++
				for _, arg := range call.Args {
					if lit, ok := arg.(*ast.BasicLit); ok && lit.Value == `"event"` {
						return true
					}
				}
				t.Errorf("%s: log call names no event", fset.Position(call.Pos()))
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if calls < 50 {
		t.Errorf("found only %d log calls; is the walk looking in the right place?", calls)
	}
}
