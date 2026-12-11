package agents

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestTenantGateIsTheOnlyWayToAgents is a static check on the code that
// sends work to agents. Tenant work is gated in one place, start, so the
// gate holds only while:
//   - a task reaches an agent only by being signed in this package, from
//     the queue (m.tasks) that the poll reads;
//   - only start puts tasks in that queue, and start runs the tenant gate
//     (tenantTask) first;
//   - nothing outside this package signs tasks.
//
// A new path that queues or signs a task elsewhere (a module, Flows, a
// plugin, a scheduled job) fails this test, and must go through start.
func TestTenantGateIsTheOnlyWayToAgents(t *testing.T) {
	queueWrites, signs := map[string]int{}, map[string]int{}
	gated := false
	fset := token.NewFileSet()
	files, _ := filepath.Glob("*.go")
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range f.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				switch x := n.(type) {
				case *ast.AssignStmt:
					for _, l := range x.Lhs {
						if ix, ok := l.(*ast.IndexExpr); ok && selector(ix.X) == "m.tasks" {
							queueWrites[fn.Name.Name]++
						}
					}
				case *ast.CallExpr:
					switch selector(x.Fun) {
					case "agentprotocol.SignTask":
						signs[fn.Name.Name]++
					case "m.tenantTask":
						if fn.Name.Name == "start" {
							gated = true
						}
					}
				}
				return true
			})
		}
	}
	if len(queueWrites) != 1 || queueWrites["start"] != 1 {
		t.Fatalf("tasks are queued outside start: %v", queueWrites)
	}
	if !gated {
		t.Fatal("start no longer runs the tenant gate")
	}
	if len(signs) != 1 || signs["poll"] != 1 {
		t.Fatalf("tasks are signed outside the poll that reads the queue: %v", signs)
	}
	// Nothing else in Core signs tasks.
	root := filepath.Join("..", "..")
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return err
		}
		dir := filepath.ToSlash(filepath.Dir(p))
		if strings.HasSuffix(dir, "modules/agents") || strings.HasSuffix(dir, "/agentprotocol") {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if strings.Contains(string(b), "SignTask(") {
			t.Errorf("%s signs agent tasks outside the tenant gate", p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// selector renders a.b for a selector expression, "" otherwise.
func selector(e ast.Expr) string {
	s, ok := e.(*ast.SelectorExpr)
	if !ok {
		return ""
	}
	if id, ok := s.X.(*ast.Ident); ok {
		return id.Name + "." + s.Sel.Name
	}
	return ""
}
