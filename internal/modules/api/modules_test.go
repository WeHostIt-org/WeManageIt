package api

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"

	"wemanageit/internal/edition"
)

// registeringPackages maps each "METHOD /api/..." pattern registered in
// internal/modules to the packages whose source registers it.
func registeringPackages(t *testing.T) map[string]map[string]bool {
	t.Helper()
	out := map[string]map[string]bool{}
	err := filepath.WalkDir("..", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		rel, _ := filepath.Rel("..", path)
		pkg := strings.Split(filepath.ToSlash(rel), "/")[0]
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
				out[p] = map[string]bool{pkg: true}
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
				if out[pattern] == nil {
					out[pattern] = map[string]bool{}
				}
				out[pattern][pkg] = true
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// TestEveryRouteHasAModule: every catalog route maps to exactly one module,
// the one whose package registers its handler, so a new route without a
// rule in moduleRules (or with the wrong one) fails here.
func TestEveryRouteHasAModule(t *testing.T) {
	registered := registeringPackages(t)
	for _, r := range catalog {
		key := r.method + " " + r.path
		got := ModuleOf(r.method, r.path)
		if got == "" {
			t.Errorf("%s: no module (add a rule to moduleRules in modules.go)", key)
			continue
		}
		if !edition.Known(got) {
			t.Errorf("%s: %q is not a module", key, got)
		}
		pkgs := registered[key]
		if len(pkgs) != 1 {
			t.Errorf("%s: registered by %v, want exactly one package", key, pkgs)
			continue
		}
		if !pkgs[got] {
			t.Errorf("%s: mapped to %s, registered by %v", key, got, pkgs)
		}
	}
	for k, m := range moduleRules {
		if !edition.Known(m) {
			t.Errorf("rule %s: %q is not a module", k, m)
		}
	}
}

// backgroundOnly are modules with no routes of their own; none today.
var backgroundOnly = map[string]bool{}

// TestEveryModuleIsServed: every module an edition names serves routes,
// or is known to work only in the background.
func TestEveryModuleIsServed(t *testing.T) {
	served := map[string]bool{}
	for _, r := range catalog {
		served[ModuleOf(r.method, r.path)] = true
	}
	for _, m := range edition.Modules {
		if !served[m] && !backgroundOnly[m] {
			t.Errorf("module %s has no catalog route and is not marked background-only", m)
		}
	}
}

// TestRecoveryServesProxmoxBackups: WeRecoverIt serves Proxmox Backup
// Server and the clusters' vzdump backups without the Proxmox area, so its
// contract, API key scopes and CLI name them.
func TestRecoveryServesProxmoxBackups(t *testing.T) {
	e := edition.MustGet(edition.Backup)
	paths := SpecificationFor(e)["paths"].(schema)
	for _, p := range []string{"/api/proxmox-pbs", "/api/proxmox-pbs/{id}/call/{handler}", "/api/proxmox-pbs-handlers", "/api/proxmox-pbs-migration",
		"/api/proxmox", "/api/proxmox/{id}/inventory", "/api/proxmox/{id}/backups", "/api/proxmox/{id}/backups/restore", "/api/proxmox/{id}/pbs-protection"} {
		if _, ok := paths[p]; !ok {
			t.Errorf("WeRecoverIt lacks %s", p)
		}
	}
	for _, p := range []string{"/api/proxmox/{id}/discover", "/api/proxmox/{id}/guests/{vmid}/power", "/api/proxmox/{id}/status"} {
		if _, ok := paths[p]; ok {
			t.Errorf("WeRecoverIt serves %s", p)
		}
	}
	if servedBy(e, "POST", "/api/proxmox") || servedBy(e, "PUT", "/api/proxmox/{id}") {
		t.Error("WeRecoverIt adds or changes clusters")
	}
	found := false
	for _, op := range OperationsFor(e) {
		if op.Path == "/api/proxmox-pbs/{id}/call/{handler}" {
			found = true
		}
	}
	if !found {
		t.Error("WeRecoverIt's client operations lack the backup server call")
	}
	if !ValidScopeFor(e)(ScopeOf("POST", "/api/proxmox-pbs/{id}/call/{handler}")) {
		t.Error("WeRecoverIt's keys cannot be scoped to Proxmox Backup Server")
	}
}

func TestEditionContracts(t *testing.T) {
	full := edition.MustGet(edition.Full)
	// The full edition's contract is the catalog's, unchanged.
	a, _ := json.Marshal(SpecificationFor(full))
	b, _ := json.Marshal(Specification())
	if string(a) != string(b) {
		t.Fatal("the full edition's specification differs from Specification()")
	}
	if !reflect.DeepEqual(AuthOperationsFor(full), AuthOperations()) || !reflect.DeepEqual(OperationsFor(full), Operations()) ||
		!reflect.DeepEqual(ScopesFor(full), Scopes()) || !reflect.DeepEqual(SpecificationFor(edition.Edition{}), Specification()) {
		t.Fatal("the full edition's operations or scopes differ from the catalog's")
	}
	for _, id := range edition.IDs()[1:] {
		e := edition.MustGet(id)
		doc := SpecificationFor(e)
		paths := doc["paths"].(schema)
		if len(paths) == 0 || len(paths) >= len(Specification()["paths"].(schema)) {
			t.Errorf("%s: %d paths", id, len(paths))
		}
		for p := range paths {
			if strings.HasPrefix(p, "/api/flows") || strings.HasPrefix(p, "/api/kubernetes") {
				t.Errorf("%s serves %s", id, p)
			}
		}
		if _, ok := paths["/api/auth/status"]; !ok {
			t.Errorf("%s lacks /api/auth/status", id)
		}
		for _, op := range AuthOperationsFor(e) {
			if !servedBy(e, op.Method, op.Path) {
				t.Errorf("%s: operation %s %s", id, op.Method, op.Path)
			}
		}
		for _, op := range OperationsFor(e) {
			if !servedBy(e, op.Method, op.Path) {
				t.Errorf("%s: client operation %s %s", id, op.Method, op.Path)
			}
		}
		scopes := []string{}
		for _, s := range ScopesFor(e) {
			scopes = append(scopes, s.Scope)
		}
		if !sort.StringsAreSorted(scopes) || len(scopes) == 0 {
			t.Errorf("%s scopes %v", id, scopes)
		}
		valid := ValidScopeFor(e)
		if valid("flows:read") || !valid("audit:read") || !valid("*:read") {
			t.Errorf("%s: scope validation", id)
		}
	}
	status := edition.MustGet(edition.Status)
	if _, ok := SpecificationFor(status)["paths"].(schema)["/api/uptime/monitors"]; !ok {
		t.Error("the status edition's contract lacks uptime monitors")
	}
}

// shelved is what Advertising's shelf[T] registers under one path.
func shelved(call *ast.CallExpr) []string {
	x, ok := call.Fun.(*ast.IndexExpr)
	if !ok || len(call.Args) < 3 {
		return nil
	}
	name, ok := x.X.(*ast.Ident)
	lit, ok2 := call.Args[2].(*ast.BasicLit)
	if !ok || !ok2 || name.Name != "shelf" {
		return nil
	}
	path, _ := strconv.Unquote(lit.Value)
	path = "/api/advertising/" + path
	return []string{"GET " + path, "POST " + path, "PUT " + path + "/{id}", "DELETE " + path + "/{id}"}
}
