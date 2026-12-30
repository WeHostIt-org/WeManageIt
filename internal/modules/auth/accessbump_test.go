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

// dynamicWrite matches a write whose table is built at run time: the
// keyword ends a string that is joined to something else, or is followed
// by a format verb.
var dynamicWrite = regexp.MustCompile(`(?s)\b(INSERT\s+INTO|UPDATE|DELETE\s+FROM)\s+(%[sv]|$)`)

// accessDynamicExempt are writes to a table named at run time that cannot
// be an access table, and why.
var accessDynamicExempt = map[string]string{
	"directory.go:applyDirectorySnapshot": "sessions, auth_api_keys and auth_challenges, from a fixed list",
	"inspect.go:expireAccounts":           "sessions, auth_api_keys and auth_challenges, from a fixed list",
	"mfareset.go:resetMFA":                "auth_totp, auth_passkeys and auth_recovery, from a fixed list",
	"lifecycle.go:offboardOne":            "moves owner_id and owner columns to the new owner; the access tables it writes are named, so it is checked as a writer",
	"../../tenancy/erase.go:eraseRows":    "every table of a tenant that is erased; it ends the kept copies itself",
	"../../tenancy/imports.go:row":        "every table of a tenant that is imported, for ImportTenant, which ends the kept copies",
	"rename.go:carryUsername":             "only columns that name a person by username (usernameColumns), such as added_by; none of them gives access",
	"../workspaces/items.go:assign":       "a workspace item's own table (kinds)",
	"../workspaces/items.go:move":         "a workspace item's own table (kinds)",
	"../workspaces/trash.go:restore":      "a workspace item's own table, from its trash snapshot",
}

// TestEveryAccessWriteEndsKeptCopies walks every function that writes the
// access tables and fails when it does not end the kept copies (calls
// accessChanged or perfcache.AccessChanged, deferred or after its last
// commit, in the function itself: a bump inside a function literal may
// never run, so it does not count). A function that writes inside its
// caller's transaction (it takes a pgx.Tx and commits nothing) passes the
// duty to every function that calls it. A write whose table is named at
// run time cannot be checked and fails too. A new writer cannot forget it.
func TestEveryAccessWriteEndsKeptCopies(t *testing.T) {
	funcs, dynamic := scanAccessWriters(t, accessWriterDirs)
	missing := accessMissing(funcs) // also marks callers of delegates as writers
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
	var unchecked []string
	for _, d := range dynamic {
		if accessDynamicExempt[d] == "" {
			unchecked = append(unchecked, d)
		}
	}
	if len(unchecked) > 0 {
		t.Errorf("writes to a table named at run time, which this guard cannot check (name the table in the statement, or exempt it with a reason):\n%s", strings.Join(unchecked, "\n"))
	}
	if len(missing) > 0 {
		t.Fatalf("functions that change access without ending kept copies:\n%s", strings.Join(missing, "\n"))
	}
}

// TestAccessGuardSeesThroughClosures: the guard itself flags a bump made
// only inside a function literal and a table named at run time.
func TestAccessGuardSeesThroughClosures(t *testing.T) {
	dir := t.TempDir()
	src := "package x\n\n" +
		"func inClosure(tx pgx.Tx) {\n\ttx.Exec(nil, `DELETE FROM iam_group_members WHERE id=$1`)\n\ttx.Commit(nil)\n\tgo func() { m.accessChanged(nil) }()\n}\n\n" +
		"func deferredInClosure(tx pgx.Tx) {\n\tfunc() { defer m.accessChanged(nil) }()\n\ttx.Exec(nil, `UPDATE iam_roles SET name=$1`)\n\ttx.Commit(nil)\n}\n\n" +
		"func good(tx pgx.Tx) {\n\tdefer m.accessChanged(nil)\n\ttx.Exec(nil, `INSERT INTO iam_roles(name) VALUES($1)`)\n\ttx.Commit(nil)\n}\n\n" +
		"func dynamic(tx pgx.Tx, table string) {\n\ttx.Exec(nil, `DELETE FROM `+table)\n\ttx.Exec(nil, fmt.Sprintf(`UPDATE %s SET a=1`, table))\n}\n"
	if err := os.WriteFile(filepath.Join(dir, "x.go"), []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	funcs, dynamic := scanAccessWriters(t, []string{dir})
	missing := strings.Join(accessMissing(funcs), "\n")
	for _, want := range []string{":inClosure", ":deferredInClosure"} {
		if !strings.Contains(missing, want) {
			t.Errorf("a bump only inside a function literal was counted (%s): %s", want, missing)
		}
	}
	if strings.Contains(missing, ":good") {
		t.Errorf("a deferred bump was not counted: %s", missing)
	}
	if len(dynamic) != 2 {
		t.Errorf("tables named at run time: %v, want 2", dynamic)
	}
}

// scanAccessWriters reads the functions of dirs: whether each writes the
// access tables, commits, and bumps; and the writes whose table is named
// at run time.
func scanAccessWriters(t *testing.T, dirs []string) ([]*accessFunc, []string) {
	t.Helper()
	fset := token.NewFileSet()
	var funcs []*accessFunc
	var dynamic []string
	for _, dir := range dirs {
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
				var visit func(n ast.Node, inLiteral bool) bool
				visit = func(n ast.Node, inLiteral bool) bool {
					switch x := n.(type) {
					case *ast.FuncLit:
						// Writes and commits inside a literal count; its
						// bumps do not (it may run before, or never).
						ast.Inspect(x.Body, func(n ast.Node) bool { return visit(n, true) })
						return false
					case *ast.BasicLit:
						if x.Kind == token.STRING && accessWrite.MatchString(x.Value) {
							a.writes = true
						}
						if x.Kind == token.STRING && dynamicWrite.MatchString(strings.Trim(x.Value, "`\"")) {
							pos := fset.Position(x.Pos())
							dynamic = append(dynamic, filepath.ToSlash(filepath.Join(dir, filepath.Base(pos.Filename)))+":"+fn.Name.Name)
						}
					case *ast.DeferStmt:
						if sel, ok := x.Call.Fun.(*ast.SelectorExpr); ok && !inLiteral && (sel.Sel.Name == "accessChanged" || sel.Sel.Name == "AccessChanged") {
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
								if !inLiteral {
									a.bumps = append(a.bumps, x.Pos())
								}
							}
							a.calls[fun.Sel.Name] = true
						case *ast.Ident:
							a.calls[fun.Name] = true
						}
					}
					return true
				}
				ast.Inspect(fn.Body, func(n ast.Node) bool { return visit(n, false) })
				funcs = append(funcs, a)
			}
		}
	}
	return funcs, dynamic
}

// accessMissing are the writers that do not end kept copies.
func accessMissing(funcs []*accessFunc) []string {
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
	return missing
}
