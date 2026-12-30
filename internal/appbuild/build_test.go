package appbuild

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestBuildTemplates builds each template with real packages: React and
// Svelte installed from npm by Deno, Svelte compiled by its own compiler,
// and the wmi module bundled in.
func TestBuildTemplates(t *testing.T) {
	deno := os.Getenv("DENO_BIN")
	if deno == "" {
		t.Skip("DENO_BIN required")
	}
	cache := t.TempDir()
	for _, framework := range Frameworks {
		// A drag-and-drop app starts without a backend and with nothing to
		// bundle from npm: TestVisualBuild builds it.
		if framework == "visual" {
			continue
		}
		t.Run(framework, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
			defer cancel()
			files, err := Template(framework, "Sales <Board>")
			if err != nil {
				t.Fatal(err)
			}
			if err = Validate(files); err != nil {
				t.Fatal(err)
			}
			backends := Backends(files)
			if len(backends) != 1 || backends[0].Name != "hello" || backends[0].Runtime != "deno" {
				t.Fatalf("backends %+v", backends)
			}
			dir := t.TempDir()
			if err = Write(dir, files); err != nil {
				t.Fatal(err)
			}
			var log strings.Builder
			out, err := Build(ctx, Options{Dir: dir, Name: "Sales", Client: Client([]string{"hello"}), Deno: deno, DenoDir: cache, Log: &log})
			if err != nil {
				t.Fatalf("%v\n%s", err, log.String())
			}
			page := string(out.Files["index.html"])
			if !strings.Contains(page, `<script type="module" src="./assets/main-`) || !strings.Contains(page, "<title>Sales &lt;Board&gt;</title>") {
				t.Fatalf("index.html %s", page)
			}
			var script, style string
			for p, f := range out.Files {
				if strings.HasSuffix(p, ".js") {
					script = string(f)
				}
				if strings.HasSuffix(p, ".css") {
					style = string(f)
				}
			}
			if !strings.Contains(script, `"hello"`) || !strings.Contains(script, "postMessage") {
				t.Fatalf("the wmi module is not bundled")
			}
			switch framework {
			case "react":
				if !strings.Contains(script, "createRoot") && !strings.Contains(script, "react") {
					t.Fatal("React is not bundled")
				}
			case "svelte":
				// Svelte injects component styles from its compiled code.
				if !strings.Contains(script, "margin-top") {
					t.Fatal("the Svelte component is not compiled in")
				}
			}
			if !strings.Contains(style, "system-ui") || !strings.Contains(page, `<link rel="stylesheet" href="./assets/`) {
				t.Fatalf("app.css is not linked: %s", page)
			}
		})
	}

	// Errors name the file.
	dir := t.TempDir()
	Write(dir, map[string]string{"src/main.ts": "import { x } from './missing';\nconsole.log(x);\n"})
	if _, err := Build(context.Background(), Options{Dir: dir, Client: Client(nil)}); err == nil || !strings.Contains(err.Error(), "missing") {
		t.Fatalf("missing import: %v", err)
	}
	if err := Validate(map[string]string{"../x": ""}); err == nil {
		t.Fatal("paths outside the app are refused")
	}
	if err := Validate(map[string]string{"node_modules/a.js": ""}); err == nil {
		t.Fatal("node_modules is refused")
	}
	types := Types([]Typed{{Name: "hello", Params: []Param{{Name: "name", Type: "string", Optional: true}}}, {Name: "save", Params: []Param{{Name: "id", Type: "number"}}}}, []string{"orders"})
	for _, want := range []string{"hello<T = unknown>(args?: {name?: string}): Promise<T>;", "save<T = unknown>(args: {id: number}): Promise<T>;", `table<T = Row>(name: "orders")`} {
		if !strings.Contains(types, want) {
			t.Fatalf("types lack %q:\n%s", want, types)
		}
	}
	read, err := Read(filepath.Join(dir))
	if err != nil || len(read) != 1 {
		t.Fatalf("read %v %v", read, err)
	}
}
