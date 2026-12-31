package tenancy

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

// openedSource is the source of each opened module. A module that opens
// must be added here, so the test below reads it.
var openedSource = map[string][]string{
	"tenant": {".", "../modules/tenancy"}, "notifications": {"../modules/alerts", "../modules/notify"}, "push": {"../modules/push", "../webpush"},
	"api-keys": {"../modules/auth"}, "mcp": {"../modules/mcp"}, "web-analytics": {"../modules/webanalytics"}, "errors": {"../modules/errortracking"}, "advertising": {"../modules/advertising"},
	"chatops": {"../modules/chatops"}, "live": {"../modules/live"}, "network": {"../modules/ipam"}, "docs": {"../modules/docs"},
	"runbooks": {"../modules/runbooks"}, "incidents": {"../modules/incidents"}, "status-page": {"../modules/uptime"}, "knowledge": {"../modules/ai"},
	"flows":   {"../modules/flows", "../modules/schedules", "../modules/routes"},
	"plugins": {"../modules/plugins"},
}

// platformFiles are the files (by name, or folder and name) of opened modules that write what only the
// platform keeps, with why no tenant's work gets there.
var platformFiles = map[string]string{
	"binstore.go":           "a tenant's run gets errTenantFiles from writeBinary (flows/tenanted.go)",
	"binrekey.go":           "the platform's key rotation rewrites the platform's files",
	"filenodes.go":          "no file node is on flows.tenantNodes",
	"advertising/create.go": "ads are made on the platform; a tenant only reads what is written for it",

	"plugins/bundles.go":       "a plugin's own code, the same for everyone",
	"plugins/denoprobe.go":     "a probe of Deno with nothing in it",
	"plugins/runtime.go":       "one run's own empty directory, removed when it ends",
	"plugins/runtime_linux.go": "the sandbox's root, with nobody's data",
	"plugins/host.go":          "one run's certificate file, in that run's directory",
}

// TestOpenedModulesKeepNoFiles reads the code of every module open inside
// tenants and fails when one writes a file or an object to storage: what a
// tenant keeps (uploads, source maps, events, telemetry) is rows of
// PostgreSQL with its tenant_id, so there is no path or object key to
// keep apart. A module that needs one must put the tenant in it and say so
// in docs/TENANCY.md first.
func TestOpenedModulesKeepNoFiles(t *testing.T) {
	writes := map[string]bool{"WriteFile": true, "Create": true, "CreateTemp": true, "OpenFile": true, "Mkdir": true, "MkdirAll": true, "MkdirTemp": true, "Rename": true, "Symlink": true}
	for _, o := range opened {
		dirs := openedSource[o.Key]
		if len(dirs) == 0 {
			t.Errorf("opened module %s has no source here", o.Key)
		}
		for _, dir := range dirs {
			files := 0
			err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
				if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
					return err
				}
				files++
				fset := token.NewFileSet()
				file, err := parser.ParseFile(fset, path, nil, 0)
				if err != nil {
					return err
				}
				for _, i := range file.Imports {
					if strings.HasSuffix(strings.Trim(i.Path.Value, `"`), "/objectstore") {
						t.Errorf("%s uses object storage", path)
					}
				}
				ast.Inspect(file, func(n ast.Node) bool {
					if sel, ok := n.(*ast.SelectorExpr); ok && writes[sel.Sel.Name] {
						if id, ok := sel.X.(*ast.Ident); ok && id.Name == "os" && platformFiles[d.Name()] == "" && platformFiles[filepath.Base(dir)+"/"+d.Name()] == "" {
							t.Errorf("%s writes a file (os.%s)", fset.Position(n.Pos()), sel.Sel.Name)
						}
					}
					return true
				})
				return nil
			})
			if err != nil || files == 0 {
				t.Errorf("%s: %d files, %v", dir, files, err)
			}
		}
	}
}
