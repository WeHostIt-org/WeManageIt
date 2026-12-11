package tenancy

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// platformCaches are process-wide caches filled from tenant-owned or
// shared tables without the tenant in their key, and why that is safe.
// Each is in a module that is closed inside tenants, so no request of a
// tenant reads it; when such a module opens, its cache must take the
// tenant into its key (or be filled per request) and leave this list.
var platformCaches = map[string]string{}

// TestCachesKeyedByTenant reads Core's code for process-wide caches: a
// function that checks how old a remembered value is (time.Since on a
// field) and fills it with SQL. When that SQL reads a table that holds
// rows of tenants (tenant-owned or shared, Registry), the cache must name
// the tenant (tenant.Of or tenant.From in the same function, so its key or
// its query includes it), or be listed in platformCaches with the reason
// it is safe. A cache of platform tables is fine either way; it is read as
// the platform (tenant.AsPlatform) so that a confined request never fills
// it with what the application role may see.
func TestCachesKeyedByTenant(t *testing.T) {
	root := filepath.Join("..")
	tables := regexp.MustCompile(`(?i)\b(?:FROM|JOIN|UPDATE|INTO)\s+([a-z_][a-z0-9_]*)`)
	found := map[string]bool{}
	var problems []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "testdata" || d.Name() == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			// Only a value remembered on the receiver (m.policyAt) is a
			// process-wide cache; a freshness check on a local value is not.
			recv := ""
			if fn.Recv != nil && len(fn.Recv.List) == 1 && len(fn.Recv.List[0].Names) == 1 {
				recv = fn.Recv.List[0].Names[0].Name
			}
			cached, tenantAware, platformRead := false, false, false
			var read []string
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				switch x := n.(type) {
				case *ast.CallExpr:
					if sel, ok := x.Fun.(*ast.SelectorExpr); ok {
						if id, ok := sel.X.(*ast.Ident); ok {
							switch {
							case id.Name == "time" && sel.Sel.Name == "Since" && len(x.Args) == 1:
								if f, ok := x.Args[0].(*ast.SelectorExpr); ok && recv != "" {
									if base, ok := f.X.(*ast.Ident); ok && base.Name == recv {
										cached = true
									}
								}
							case id.Name == "tenant" && (sel.Sel.Name == "Of" || sel.Sel.Name == "From"):
								tenantAware = true
							case id.Name == "tenant" && sel.Sel.Name == "AsPlatform":
								platformRead = true
							}
						}
					}
				case *ast.BasicLit:
					if x.Kind == token.STRING {
						s, _ := strconv.Unquote(x.Value)
						for _, m := range tables.FindAllStringSubmatch(s, -1) {
							read = append(read, strings.ToLower(m[1]))
						}
					}
				}
				return true
			})
			if !cached || len(read) == 0 {
				continue
			}
			rel, _ := filepath.Rel(root, path)
			name := filepath.ToSlash(rel) + ":" + fn.Name.Name
			found[name] = true
			var tenantTables []string
			for _, tb := range read {
				if e, ok := Registry[tb]; ok && (e.Class == Tenant || e.Class == Shared) && !slices.Contains(tenantTables, tb) {
					tenantTables = append(tenantTables, tb)
				}
			}
			switch {
			case len(tenantTables) > 0 && !tenantAware && platformCaches[name] == "":
				problems = append(problems, name+" caches "+strings.Join(tenantTables, ", ")+" without the tenant in its key")
			case len(tenantTables) == 0 && !platformRead && !tenantAware:
				problems = append(problems, name+" fills a process-wide cache with the caller's context: read as tenant.AsPlatform so a confined request never fills it")
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for name := range platformCaches {
		if !found[name] {
			t.Errorf("platformCaches names %s, which is no longer a cache: remove it", name)
		}
	}
	slices.Sort(problems)
	for _, p := range problems {
		t.Error(p)
	}
	if len(found) == 0 {
		t.Fatal("found no caches at all: the check no longer reads the code")
	}
	t.Logf("%d process-wide caches checked", len(found))
}
