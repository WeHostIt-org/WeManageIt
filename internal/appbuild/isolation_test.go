package appbuild

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestValidateConfiguration covers audit H4: app sources carry no Deno or
// package manager configuration, and package.json only names registry
// packages.
func TestValidateConfiguration(t *testing.T) {
	ok := []map[string]string{
		{"index.html": "x", "package.json": `{"dependencies":{"react":"^19.0.0","alias":"npm:@scope/pkg@^1"},"devDependencies":{"std":"jsr:@std/path@1"}}`},
		{"src/main.ts": "x", "tsconfig.json": "{}"},
	}
	for _, files := range ok {
		if err := Validate(files); err != nil {
			t.Errorf("%v refused: %v", files, err)
		}
	}
	bad := []map[string]string{
		{"deno.json": "{}"}, {"deno.jsonc": "{}"}, {"src/deno.json": "{}"}, {"import_map.json": "{}"}, {".npmrc": "registry=x"},
		{"sub/.npmrc": "x"}, {".yarnrc.yml": "x"}, {"bunfig.toml": "x"},
		{"package.json": `{"overrides":{"react":"npm:evil@1"}}`},
		{"package.json": `{"resolutions":{"react":"1"}}`},
		{"package.json": `{"workspaces":["x"]}`},
		{"package.json": `{"dependencies":{"x":"file:/etc"}}`},
		{"package.json": `{"dependencies":{"x":"link:../x"}}`},
		{"package.json": `{"dependencies":{"x":"./x.tgz"}}`},
		{"package.json": `{"dependencies":{"x":"git+https://example.org/x.git"}}`},
		{"package.json": `{"dependencies":{"x":"https://example.org/x.tgz"}}`},
		{"package.json": `{"dependencies":{"x":"user/repo"}}`},
		{"package.json": `{"devDependencies":{"x":"npm:file:/etc"}}`},
		{"package.json": `{"dependencies":["x"]}`},
		{"package.json": `not json`},
	}
	for _, files := range bad {
		if err := Validate(files); err == nil {
			t.Errorf("%v allowed", files)
		}
	}
}

// TestIsolatedBuild covers audit H4: an isolated build bundles no file
// outside the app, and its commands get no secrets from the environment.
func TestIsolatedBuild(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "secret.json")
	if err := os.WriteFile(outside, []byte(`{"key":"core-secret"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	src := `import s from ` + strings.ReplaceAll(`"`+filepath.ToSlash(outside)+`"`, `\`, `/`) + `; console.log(s);`
	if err := Write(dir, map[string]string{"src/main.ts": src}); err != nil {
		t.Fatal(err)
	}
	if out, err := Build(context.Background(), Options{Dir: dir, Isolated: true}); err == nil || !strings.Contains(err.Error(), "outside the app") {
		t.Fatalf("isolated build of an outside file: %v %v", err, out.Files)
	}
	// The same source builds locally, where the files are the person's own.
	if out, err := Build(context.Background(), Options{Dir: dir}); err != nil || !strings.Contains(string(firstJS(out)), "core-secret") {
		t.Fatalf("local build: %v", err)
	}
	// Inside the app, imports still work.
	if err := Write(dir, map[string]string{"src/main.ts": `import { v } from "./lib/v"; console.log(v);`, "src/lib/v.ts": `export const v = "inside";`}); err != nil {
		t.Fatal(err)
	}
	if out, err := Build(context.Background(), Options{Dir: dir, Isolated: true}); err != nil || !strings.Contains(string(firstJS(out)), "inside") {
		t.Fatalf("isolated build inside: %v", err)
	}

	t.Setenv("WMI_TEST_SECRET", "core-secret")
	t.Setenv("HTTPS_PROXY", "http://proxy:3128")
	env := strings.Join(Options{Dir: dir, DenoDir: "/cache", Isolated: true}.env(), "\n")
	if strings.Contains(env, "core-secret") || !strings.Contains(env, "HTTPS_PROXY=http://proxy:3128") || !strings.Contains(env, "DENO_DIR=/cache") || !strings.Contains(env, "HOME="+dir) {
		t.Fatalf("isolated env:\n%s", env)
	}
	if env = strings.Join(Options{Dir: dir}.env(), "\n"); !strings.Contains(env, "core-secret") {
		t.Fatal("a local build keeps the person's environment")
	}
	args := strings.Join(svelteArgs("/app", "/cache", "s.mjs", "l.json", "o.json"), " ")
	if !strings.Contains(args, "--no-config") || !strings.Contains(args, "--allow-read=/app,/cache ") || !strings.Contains(args, "--allow-write=/app ") ||
		strings.Contains(args, "--allow-run") || strings.Contains(args, "--allow-net") || strings.Contains(args, "--allow-read ") {
		t.Fatalf("svelte args %s", args)
	}
}

func firstJS(o Output) []byte {
	for p, b := range o.Files {
		if strings.HasSuffix(p, ".js") {
			return b
		}
	}
	return nil
}

// TestPackages reports apps whose builds install packages.
func TestPackages(t *testing.T) {
	if Packages(map[string]string{"index.html": "x"}) || Packages(map[string]string{"package.json": `{"name":"x"}`}) {
		t.Fatal("no packages")
	}
	if !Packages(map[string]string{"package.json": `{"devDependencies":{"svelte":"^5"}}`}) || !Packages(map[string]string{"package.json": `nope`}) {
		t.Fatal("packages")
	}
}
