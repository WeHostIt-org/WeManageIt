package tenancy

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// labelReaders are every place Core or the agent reads one of WeManageIt's
// own Docker labels ("wemanageit." or "io.wemanageit.") from an object on
// a node, and what each does with a tenant's container. A tenant's labels
// are tenant input: Compose services inherit their images' labels, which
// nobody checks before Compose pulls (docs/TENANCY.md, "Labels from
// images"). Every reader must ignore them on a tenant's container
// (workload.LabelsUntrusted) or be Core's own mark, read with the name.
var labelReaders = map[string]string{
	"agent/crowdsecmanage.go:crowdsecImage":                     "CrowdSec management: a tenant's container is never taken for CrowdSec (the agent refuses before reading wemanageit.crowdsec)",
	"agent/drillsandbox.go:ours":                                "Recovery drill sandboxes: a tenant's network or container is never taken for a drill's, so a drill never removes it",
	"agent/preview.go:previewRequest":                           "Website previews: a container with untrusted labels is never a preview (the agent refuses before reading the port)",
	"modules/containers/record.go:sharedBindings":               "Secrets Management's usage map: what Core recorded counts by ID; by its label alone a tenant's container is left out, so it never claims a use of a shared value",
	"modules/containers/record.go:RecordDeployed":               "The upgrade: only containers Core's own platform executions made, by ID; a label there only ever keeps one from being confirmed",
	"modules/containers/record.go:unconfirmed":                  "Shared bindings nobody confirmed, only shown to a person who edits the container: none for a tenant's container",
	"modules/iac/reap.go:reapByLabel":                           "IaC run containers left behind: a tenant's container is never removed as a run's, whatever its labels",
	"modules/containers/runargs.go:readRunArgs":                 "Extra docker run options and the build link: ignored and dropped on a tenant's container",
	"modules/observability/profiles.go:containerProfileTargets": "Profile scraping: a tenant's container is never scraped, whatever its labels",
	"modules/webviews/discover.go:discover":                     "Web addresses and names: WeManageIt's own labels are ignored on a tenant's container (other projects' labels, such as Homepage's, are shown as found and are the container's own claim)",
	"modules/plugins/host.go:checkContainer":                    "What a plugin asks for, not a container's label: a container with shared bindings in its labels is refused, for everybody",
	"modules/search/types_core.go:label":                        "The tenant label itself, Core's mark: read only with the container's name (workload.OwnerOf)",
	"modules/appcatalog/owner.go:owns":                          "Whose the containers under an installed app's name are: a tenant's container is never the app's, whatever its labels, so nothing is done to it",
	"modules/swarm/objects.go:baseName":                         "Swarm config and secret rotation: Swarm is refused inside tenants (workload policy), so no tenant object carries it",
	"agent/tenantpolicy.go:othersPorts":                         "The tenant label, Core's mark, read with the name: whose running containers hold a host port",
	"agent/tenantpolicy.go:tenantOwns":                          "The tenant label, Core's mark, read with the name: whether an object is the tenant's",
	"agent/tenantpolicy.go:tenantProjectOwned":                  "The tenant label, Core's mark, read with the name: whether every container of a Compose project is the tenant's",
	"agent/tenantnet.go:tenantNetworks":                         "The tenant label, Core's mark, read with the name (workload.OwnerOf): which networks the tenant network fence covers as a tenant's (every network's subnet is fenced off from tenants whatever its labels). A platform network that claims the label is not fenced as a tenant's, which leaves the platform's own network as it was",
	"modules/agents/tenantwork.go:TenantDisk":                   "The tenant label, Core's mark, read with the name (workload.OwnerOf): whose containers and volumes count against a tenant's disk cap",
	"modules/agents/tenantwork.go:othersPorts":                  "The tenant label, Core's mark, read with the name: Core's port clash check",
	"modules/agents/tenantwork.go:TenantContainers":             "The tenant label, Core's mark, read with the name (workload.OwnerOf): a tenant's own containers, filtered again after the agent's list",
	"agent/observe_containers.go:owner":                         "The tenant label, Core's mark, read with the name (workload.OwnerOf): the owner stamped on a container's logs and metrics",
	"tenancy/archive.go:StopArchivedWork":                       "The tenant label, Core's mark, read with the name (workload.OwnerOf): which running containers belong to an archived tenant and are stopped",
	"tenancy/nodes.go:nodeTenants":                              "The tenant label: which tenants have containers on a server before an offer changes. The label alone counts here, which errs toward refusing a dedication or asking for confirmation, never toward allowing one",
	"tenancy/workloads.go:ownContainers":                        "The tenant label, Core's mark, read with the name (workload.OwnerOf): which containers a tenant may start, stop, remove and count against its caps",
	"tenancy/workloads.go:ownNetworks":                          "The tenant label, Core's mark, read with the name (workload.OwnerOf): which networks count against a tenant's eight on a server",
	"tenancy/workloads.go:removeVolumes":                        "The tenant label, Core's mark, read with the name (workload.OwnerOf): which named volumes a tenant's removal may take (the agent checks again)",
	"tenancy/workload/compose.go:labels":                        "The workload policy refusing reserved labels a tenant sets in Compose",
	"tenancy/workload/docker.go:checkLabels":                    "The workload policy refusing reserved labels a tenant sets on Docker objects",
	"tenancy/workload/workload.go:LabelsUntrusted":              "The check itself",
}

// TestLabelReaders lists every reader of WeManageIt's Docker labels and
// fails when one is added (or removed) without updating labelReaders, so a
// new feature that trusts a label is reviewed for tenant containers.
func TestLabelReaders(t *testing.T) {
	root := filepath.Join("..")
	// Constants whose value is one of WeManageIt's label keys. Kubernetes
	// keys ("wemanageit.io/…") are on Kubernetes objects, which tenants
	// cannot reach (refused by the workload policy).
	ours := func(s string) bool {
		return (strings.HasPrefix(s, "wemanageit.") || strings.HasPrefix(s, "io.wemanageit.")) && !strings.Contains(s, "/") && strings.Count(s, ".") >= 1 && s != "wemanageit.sql"
	}
	consts := map[string]bool{}
	var files []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (d.Name() == "testdata" || d.Name() == "node_modules") {
			return filepath.SkipDir
		}
		if !d.IsDir() && strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, "_test.go") {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	parsed := map[string]*ast.File{}
	for _, path := range files {
		f, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		parsed[path] = f
		for _, decl := range f.Decls {
			g, ok := decl.(*ast.GenDecl)
			if !ok || g.Tok != token.CONST {
				continue
			}
			for _, spec := range g.Specs {
				vs := spec.(*ast.ValueSpec)
				for i, name := range vs.Names {
					if i < len(vs.Values) {
						if lit, ok := vs.Values[i].(*ast.BasicLit); ok && lit.Kind == token.STRING {
							if s, _ := strconv.Unquote(lit.Value); ours(s) {
								consts[f.Name.Name+"."+name.Name] = true
							}
						}
					}
				}
			}
		}
	}
	// A constant is named by its package: its own in its package, the
	// import's name elsewhere.
	isKey := func(pkg string, e ast.Expr) bool {
		switch k := e.(type) {
		case *ast.BasicLit:
			s, _ := strconv.Unquote(k.Value)
			return k.Kind == token.STRING && ours(s)
		case *ast.Ident:
			return consts[pkg+"."+k.Name]
		case *ast.SelectorExpr:
			if x, ok := k.X.(*ast.Ident); ok {
				return consts[x.Name+"."+k.Sel.Name]
			}
		}
		return false
	}
	found := map[string]bool{}
	for path, f := range parsed {
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			// Index expressions written to (labels[k] = v) set a label.
			written := map[ast.Expr]bool{}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				if as, ok := n.(*ast.AssignStmt); ok {
					for _, l := range as.Lhs {
						written[l] = true
					}
				}
				return true
			})
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				ix, ok := n.(*ast.IndexExpr)
				if ok && !written[ix] && isKey(f.Name.Name, ix.Index) {
					found[rel+":"+fn.Name.Name] = true
				}
				return true
			})
		}
	}
	// The tenant label is read through a helper with the key as an argument.
	found["modules/search/types_core.go:label"] = true
	var names []string
	for n := range found {
		names = append(names, n)
	}
	slices.Sort(names)
	for _, n := range names {
		if labelReaders[n] == "" {
			t.Errorf("%s reads a WeManageIt label: make it ignore tenant containers (workload.LabelsUntrusted) and list it in labelReaders", n)
		}
	}
	for n := range labelReaders {
		if !found[n] {
			t.Errorf("labelReaders names %s, which no longer reads a label: update the list", n)
		}
	}
	for _, n := range names {
		t.Logf("%s: %s", n, labelReaders[n])
	}
}
