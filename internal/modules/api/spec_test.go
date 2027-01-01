package api

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestContractCoversRegisteredManagementRoutes(t *testing.T) {
	want := map[string]bool{}
	err := filepath.WalkDir("..", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) < 1 {
				return true
			}
			for _, p := range shelved(call) {
				want[p] = true
			}
			fn, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || (fn.Sel.Name != "HandleFunc" && fn.Sel.Name != "Handle") {
				return true
			}
			lit, ok := call.Args[0].(*ast.BasicLit)
			if !ok {
				return true
			}
			pattern, _ := strconv.Unquote(lit.Value)
			if strings.Contains(pattern, " /api/") {
				want[pattern] = true
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	ids := map[string]bool{}
	for _, r := range catalog {
		key := r.method + " " + r.path
		if !want[key] {
			t.Errorf("Contract has no registered handler: %s", key)
		}
		if seen[key] {
			t.Errorf("Duplicate route: %s", key)
		}
		seen[key] = true
		id := operationID(r.method, r.path)
		if ids[id] {
			t.Errorf("Duplicate operation ID: %s", id)
		}
		ids[id] = true
	}
	for key := range want {
		if !seen[key] {
			t.Errorf("Missing contract: %s", key)
		}
	}
}

func TestContractReferencesAndExport(t *testing.T) {
	b, err := json.Marshal(Specification())
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if json.Unmarshal(b, &doc) != nil {
		t.Fatal("invalid JSON")
	}
	s := doc["components"].(map[string]any)["schemas"].(map[string]any)
	var walk func(any)
	walk = func(v any) {
		switch v := v.(type) {
		case map[string]any:
			if ref, ok := v["$ref"].(string); ok {
				if _, ok := s[strings.TrimPrefix(ref, "#/components/schemas/")]; !ok {
					t.Errorf("Unknown schema: %s", ref)
				}
			}
			for _, child := range v {
				walk(child)
			}
		case []any:
			for _, child := range v {
				walk(child)
			}
		}
	}
	walk(doc)
	exported, err := os.ReadFile("../../../docs/openapi.json")
	if err != nil {
		t.Fatal(err)
	}
	var saved any
	if err = json.Unmarshal(exported, &saved); err != nil {
		t.Fatal(err)
	}
	canonical, _ := json.Marshal(saved)
	if string(canonical) != string(b) {
		t.Fatal("docs/openapi.json is stale; run go run ./cmd/openapi -out docs/openapi.json")
	}
}

// TestClientsFresh keeps the generated client libraries in step with the catalog.
func TestClientsFresh(t *testing.T) {
	for path, want := range map[string]string{
		"../../../clients/typescript/src/generated.ts":      NodeClient(),
		"../../../clients/rust/src/operations.rs":           RustClient(),
		"../../../clients/rust/src/models.rs":               RustModels(),
		"../../../clients/python/wemanageit/_operations.py": PythonClient(),
		"../../cli/operations.json":                         OperationsJSON(),
	} {
		got, err := os.ReadFile(path)
		if err != nil || string(got) != want {
			t.Fatalf("%s is stale; run go run ./cmd/clients", path)
		}
	}
}

// TestPathParametersAreUsableNames refuses a path parameter whose name is a
// reserved word of TypeScript or Python: the generated clients name an
// argument after it, and would not compile.
func TestPathParametersAreUsableNames(t *testing.T) {
	reserved := map[string]bool{}
	for _, w := range strings.Fields(`and as assert async await break case catch class const continue debugger def default
		del delete do elif else enum except export extends false finally for from function global if implements import in
		instanceof interface is lambda let new nonlocal not null or package pass private protected public query raise return
		self static super switch this throw true try typeof var void while with yield`) {
		reserved[w] = true
	}
	for _, c := range clientRoutes() {
		for _, p := range c.params {
			if reserved[p] {
				t.Errorf("%s %s: name the parameter {%s} otherwise, a generated client can't have an argument of that name", c.method, c.path, p)
			}
		}
	}
}
