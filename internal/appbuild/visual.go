package appbuild

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/evanw/esbuild/pkg/api"
)

// Drag-and-drop apps keep their screen in page.json: components on a grid,
// the queries behind them and their styles. Core bundles that with its own
// runtime (visual/) and the app's own React components (components/*.tsx).
// The runtime and its React are part of Core, so an app without packages
// of its own builds without installing anything.

//go:embed visual/*.ts visual/*.tsx visual/*.css visual/components.json visual/vendor
var visualFiles embed.FS

const (
	// VisualFile holds a drag-and-drop app's definition, VisualCSS the CSS
	// for the whole app.
	VisualFile = "page.json"
	VisualCSS  = "app.css"
	// maxVisual bounds an app's components and its queries.
	maxVisual = 500
)

var (
	componentFile = regexp.MustCompile(`^components/([A-Z][A-Za-z0-9]{0,63})\.(tsx|jsx)$`)
	visualName    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}$`)
	visualKinds   = []string{"script", "flow", "backend", "table", "code"}
	// visualReserved are the names formulas already use.
	visualReserved = []string{"state", "user", "workspace", "url", "today", "now", "message", "app"}
)

// VisualQuery is one query of a drag-and-drop app: what it runs, for Core.
type VisualQuery struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"`
	Target string `json:"target,omitempty"`
}

// VisualQueries reads the queries of an app's page.json.
func VisualQueries(files map[string]string) ([]VisualQuery, error) {
	var def struct {
		Queries []VisualQuery `json:"queries"`
	}
	raw, ok := files[VisualFile]
	if !ok {
		return nil, nil
	}
	if err := json.Unmarshal([]byte(raw), &def); err != nil {
		return nil, errors.New("page.json is not valid JSON")
	}
	return def.Queries, nil
}

// Components is the catalog of built-in components, for the editor.
func Components() json.RawMessage {
	raw, _ := visualFiles.ReadFile("visual/components.json")
	return raw
}

// ValidateVisual checks a drag-and-drop app's definition.
func ValidateVisual(files map[string]string) error {
	raw, ok := files[VisualFile]
	if !ok {
		return errors.New("a drag-and-drop app keeps its screen in page.json, which is missing")
	}
	var def struct {
		Version    int `json:"version"`
		Components []struct {
			ID     string `json:"id"`
			Type   string `json:"type"`
			Parent string `json:"parent"`
			X      int    `json:"x"`
			Y      int    `json:"y"`
			W      int    `json:"w"`
			H      int    `json:"h"`
		} `json:"components"`
		Queries []VisualQuery              `json:"queries"`
		State   map[string]json.RawMessage `json:"state"`
	}
	if err := json.Unmarshal([]byte(raw), &def); err != nil {
		return fmt.Errorf("page.json is not a valid app: %w", err)
	}
	if def.Version != 1 {
		return errors.New("page.json: this WeManageIt reads version 1")
	}
	if len(def.Components) > maxVisual || len(def.Queries) > maxVisual {
		return fmt.Errorf("an app has at most %d components and %d queries", maxVisual, maxVisual)
	}
	names := map[string]bool{}
	take := func(name string) error {
		if !visualName.MatchString(name) || slices.Contains(visualReserved, name) {
			return fmt.Errorf("page.json: %q cannot be a name; use letters, digits and underscores", name)
		}
		if names[name] {
			return fmt.Errorf("page.json: two things are named %s", name)
		}
		names[name] = true
		return nil
	}
	parents := map[string]string{}
	for _, c := range def.Components {
		if err := take(c.ID); err != nil {
			return err
		}
		if c.X < 0 || c.Y < 0 || c.W < 1 || c.H < 1 || c.X+c.W > 12 || c.Y > 10000 || c.H > 60 {
			return fmt.Errorf("page.json: %s is outside the 12 columns of the page", c.ID)
		}
		parents[c.ID] = c.Parent
	}
	for id := range parents {
		seen := 0
		for at := parents[id]; at != ""; at = parents[at] {
			if _, ok := parents[at]; !ok {
				return fmt.Errorf("page.json: %s is in %s, which does not exist", id, at)
			}
			if seen++; seen > len(parents) {
				return fmt.Errorf("page.json: %s is inside itself", id)
			}
		}
	}
	for _, q := range def.Queries {
		if err := take(q.ID); err != nil {
			return err
		}
		if !slices.Contains(visualKinds, q.Kind) {
			return fmt.Errorf("page.json: %s runs a script, flow, backend, table or code", q.ID)
		}
		if q.Kind != "code" && len(q.Target) > 200 {
			return fmt.Errorf("page.json: %s does not say what it runs", q.ID)
		}
	}
	return nil
}

// visual reports whether the app's directory holds a drag-and-drop app: it
// has page.json, and no page of its own.
func (o Options) visual() bool {
	if _, err := os.Stat(filepath.Join(o.Dir, VisualFile)); err != nil {
		return false
	}
	for _, own := range append([]string{"index.html"}, entries...) {
		if _, err := os.Stat(filepath.Join(o.Dir, own)); err == nil {
			return false
		}
	}
	return true
}

// visualEntry is the generated module that starts a drag-and-drop app.
func (o Options) visualEntry() (string, error) {
	files, err := os.ReadDir(filepath.Join(o.Dir, "components"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	var names []string
	for _, f := range files {
		if m := componentFile.FindStringSubmatch("components/" + f.Name()); m != nil && !f.IsDir() {
			names = append(names, f.Name())
		}
	}
	sort.Strings(names)
	var b, own strings.Builder
	b.WriteString("import { start } from \"wmi:visual\";\nimport def from \"./page.json\";\nimport css from \"wmi:app-css\";\n")
	for i, n := range names {
		fmt.Fprintf(&b, "import * as C%d from %q;\n", i, "./components/"+n)
		fmt.Fprintf(&own, "%q: C%d, ", strings.TrimSuffix(strings.TrimSuffix(n, ".tsx"), ".jsx"), i)
	}
	fmt.Fprintf(&b, "start({ def, css, custom: { %s} });\n", own.String())
	return b.String(), nil
}

// visualPlugin serves the generated entry, the runtime and the runtime's
// React, which the app's components and packages share.
func visualPlugin(dir, entry string) api.Plugin {
	vendored := map[string]string{"react": "react", "react/jsx-runtime": "react-jsx-runtime", "react/jsx-dev-runtime": "react-jsx-runtime",
		"react-dom": "react-dom", "react-dom/client": "react-dom-client", "scheduler": "scheduler"}
	return api.Plugin{Name: "visual", Setup: func(b api.PluginBuild) {
		b.OnResolve(api.OnResolveOptions{Filter: `^(wmi:entry|wmi:visual|wmi:app-css)$`}, func(a api.OnResolveArgs) (api.OnResolveResult, error) {
			return api.OnResolveResult{Path: a.Path, Namespace: "visual"}, nil
		})
		b.OnResolve(api.OnResolveOptions{Filter: `^(react|react-dom|scheduler)(/.*)?$`}, func(a api.OnResolveArgs) (api.OnResolveResult, error) {
			name, ok := vendored[a.Path]
			if !ok {
				return api.OnResolveResult{Errors: []api.Message{{Text: a.Path + " is not available in drag-and-drop apps"}}}, nil
			}
			return api.OnResolveResult{Path: "vendor/" + name + ".js", Namespace: "visual"}, nil
		})
		b.OnResolve(api.OnResolveOptions{Filter: `^\./`, Namespace: "visual"}, func(a api.OnResolveArgs) (api.OnResolveResult, error) {
			if a.Importer == "wmi:entry" {
				return api.OnResolveResult{}, nil
			}
			name := strings.TrimPrefix(a.Path, "./")
			for _, ext := range []string{"", ".tsx", ".ts"} {
				if _, err := visualFiles.Open("visual/" + name + ext); err == nil {
					return api.OnResolveResult{Path: name + ext, Namespace: "visual"}, nil
				}
			}
			return api.OnResolveResult{}, fmt.Errorf("the app runtime has no %s", a.Path)
		})
		b.OnLoad(api.OnLoadOptions{Filter: `.*`, Namespace: "visual"}, func(a api.OnLoadArgs) (api.OnLoadResult, error) {
			var text string
			loader := api.LoaderTSX
			switch a.Path {
			case "wmi:entry":
				return api.OnLoadResult{Contents: &entry, Loader: api.LoaderJS, ResolveDir: dir}, nil
			case "wmi:app-css":
				raw, _ := os.ReadFile(filepath.Join(dir, VisualCSS))
				text, loader = string(raw), api.LoaderText
			default:
				name := a.Path
				if name == "wmi:visual" {
					name = "runtime.tsx"
				}
				raw, err := visualFiles.ReadFile("visual/" + name)
				if err != nil {
					return api.OnLoadResult{}, err
				}
				text = string(raw)
				switch filepath.Ext(name) {
				case ".css":
					loader = api.LoaderText
				case ".json":
					loader = api.LoaderJSON
				case ".js":
					loader = api.LoaderJS
				case ".ts":
					loader = api.LoaderTS
				}
			}
			return api.OnLoadResult{Contents: &text, Loader: loader}, nil
		})
	}}
}
