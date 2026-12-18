package auth

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// accessTables are the tables people's kept permissions and kept pages
// are computed from: groups and their members, resource permissions, role
// templates and their assignments, access settings, and the members of
// tenants, workspaces and websites.
var accessWrite = regexp.MustCompile(`(?is)\b(INSERT\s+INTO|UPDATE|DELETE\s+FROM)\s+(iam_groups|iam_group_members|iam_permissions|iam_role_assignments|iam_roles|iam_settings|tenant_members|workspace_members|website_members)\b`)

// accessWriterDirs are the packages that write those tables.
var accessWriterDirs = []string{".", "../../tenancy", "../workspaces", "../websites"}

// accessWriteExempt are writers that need no bump, and why.
var accessWriteExempt = map[string]string{
	"module.go:New": "runs as Core starts, before it serves; every generation is replaced when it starts (perfcache BumpAll)",
}

// accessFunc is what the guard learns about one function.
type accessFunc struct {
	where, dir      string
	writes, txParam bool
	commit          token.Pos
	bumps           []token.Pos
	deferred        bool
	calls           map[string]bool
}

// TestEveryAccessWriteEndsKeptCopies walks every function that writes the
// access tables and fails when it does not end the kept copies (calls
// accessChanged or perfcache.AccessChanged, deferred or after its last
// commit). A function that writes inside its caller's transaction (it takes
// a pgx.Tx and commits nothing) passes the duty to every function that
// calls it. A new writer cannot forget it.
func TestEveryAccessWriteEndsKeptCopies(t *testing.T) {
	fset := token.NewFileSet()
	var funcs []*accessFunc
	for _, dir := range accessWriterDirs {
		files, err := filepath.Glob(filepath.Join(dir, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		if len(files) == 0 {
			t.Fatalf("no sources in %s", dir)
		}
		for _, name := range files {
			if strings.HasSuffix(name, "_test.go") {
				continue
			}
			src, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			f, err := parser.ParseFile(fset, name, src, 0)
			if err != nil {
				t.Fatal(err)
			}
			for _, d := range f.Decls {
				fn, ok := d.(*ast.FuncDecl)
				if !ok || fn.Body == nil {
					continue
				}
				a := &accessFunc{where: filepath.ToSlash(filepath.Join(dir, filepath.Base(name))) + ":" + fn.Name.Name, dir: dir, calls: map[string]bool{}}
				for _, field := range fn.Type.Params.List {
					if sel, ok := field.Type.(*ast.SelectorExpr); ok && sel.Sel.Name == "Tx" {
						a.txParam = true
					}
				}
				ast.Inspect(fn.Body, func(n ast.Node) bool {
					switch x := n.(type) {
					case *ast.BasicLit:
						if x.Kind == token.STRING && accessWrite.MatchString(x.Value) {
							a.writes = true
						}
					case *ast.DeferStmt:
						if sel, ok := x.Call.Fun.(*ast.SelectorExpr); ok && (sel.Sel.Name == "accessChanged" || sel.Sel.Name == "AccessChanged") {
							a.deferred = true
						}
					case *ast.CallExpr:
						switch fun := x.Fun.(type) {
						case *ast.SelectorExpr:
							switch fun.Sel.Name {
							case "Commit":
								if x.Pos() > a.commit {
									a.commit = x.Pos()
								}
							case "accessChanged", "AccessChanged":
								a.bumps = append(a.bumps, x.Pos())
							}
							a.calls[fun.Sel.Name] = true
						case *ast.Ident:
							a.calls[fun.Name] = true
						}
					}
					return true
				})
				funcs = append(funcs, a)
			}
		}
	}
	// Delegates write in their caller's transaction; their callers write.
	delegates := map[string]bool{}
	for changed := true; changed; {
		changed = false
		for _, a := range funcs {
			if !a.writes {
				for name := range a.calls {
					if delegates[a.dir+"|"+name] {
						a.writes, changed = true, true
						break
					}
				}
			}
			name := a.where[strings.LastIndex(a.where, ":")+1:]
			if a.writes && a.txParam && a.commit == token.NoPos && !delegates[a.dir+"|"+name] {
				delegates[a.dir+"|"+name], changed = true, true
			}
		}
	}
	// The writers reviews found missing must be seen as writers.
	found := map[string]bool{}
	for _, a := range funcs {
		if a.writes {
			found[a.where] = true
		}
	}
	for _, w := range []string{"providers.go:completeSSO", "mappings.go:expireEntitlements", "mappings.go:reconcileMappings", "scim.go:scimWriteGroup", "permissions.go:grantPermission", "../../tenancy/members.go:memberChange", "../workspaces/members.go:setMember", "../websites/websites.go:saveMembers"} {
		if !found[w] {
			t.Errorf("%s is not seen as changing access", w)
		}
	}
	var missing []string
	for _, a := range funcs {
		name := a.where[strings.LastIndex(a.where, ":")+1:]
		if !a.writes || delegates[a.dir+"|"+name] || a.deferred || accessWriteExempt[a.where] != "" {
			continue
		}
		after := false
		for _, b := range a.bumps {
			if b > a.commit {
				after = true
			}
		}
		switch {
		case len(a.bumps) == 0:
			missing = append(missing, a.where+" (no bump)")
		case !after:
			missing = append(missing, a.where+" (bumps only before its commit)")
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Fatalf("functions that change access without ending kept copies:\n%s", strings.Join(missing, "\n"))
	}
}
