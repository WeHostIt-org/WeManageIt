// Package appbuild builds full-code apps: a React, Svelte or plain
// TypeScript frontend bundled with esbuild, with the "wmi" module that
// calls the app's backends and tables. Core builds deployed apps with it,
// and the CLI's dev server builds local ones.
package appbuild

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/evanw/esbuild/pkg/api"
	"wemanageit/internal/sandbox"
)

const (
	// MaxFiles and MaxSource limit an app's source.
	MaxFiles  = 500
	MaxSource = 5 << 20
)

var (
	backendName = regexp.MustCompile(`^backend/([A-Za-z_][A-Za-z0-9_]{0,63})\.(ts|js|py)$`)
	safePath    = regexp.MustCompile(`^[A-Za-z0-9._@+-]+(/[A-Za-z0-9._@+-]+)*$`)
	moduleTag   = regexp.MustCompile(`(?is)<script\b[^>]*\btype=["']module["'][^>]*\bsrc=["']([^"']+)["'][^>]*>\s*</script>`)
)

// configFiles configure Deno or a package manager. Core builds apps with
// its own settings, so app sources cannot carry them: they could point
// imports or packages anywhere, or change how the build runs.
var configFiles = map[string]bool{"deno.json": true, "deno.jsonc": true, "import_map.json": true, ".npmrc": true, ".yarnrc": true,
	".yarnrc.yml": true, ".pnpmfile.cjs": true, "pnpm-workspace.yaml": true, "bunfig.toml": true}

// packageOverrides are package.json fields that replace or redirect
// packages; app sources cannot use them.
var packageOverrides = []string{"overrides", "resolutions", "pnpm", "workspaces", "bundleDependencies", "bundledDependencies"}

// Validate checks an app's source files: relative paths, sizes and counts,
// no package manager or Deno configuration, and a package.json whose
// dependencies come from the registry.
func Validate(files map[string]string) error {
	if len(files) > MaxFiles {
		return fmt.Errorf("an app has at most %d files", MaxFiles)
	}
	total := 0
	for p, content := range files {
		if !safePath.MatchString(p) || strings.Contains(p, "..") || len(p) > 300 {
			return fmt.Errorf("%q: use relative paths of letters, digits and . _ @ + -", p)
		}
		if strings.HasPrefix(p, "node_modules/") || strings.HasPrefix(p, "dist/") {
			return fmt.Errorf("%q: node_modules and dist are not part of the source", p)
		}
		if configFiles[path.Base(p)] {
			return fmt.Errorf("%q: apps cannot carry Deno or package manager configuration; list packages in package.json", p)
		}
		if path.Base(p) == "package.json" {
			if err := checkPackage(p, content); err != nil {
				return err
			}
		}
		total += len(content)
	}
	if total > MaxSource {
		return errors.New("an app's source is at most 5 MiB")
	}
	return nil
}

// checkPackage refuses package.json overrides and dependencies from
// anywhere but the registry: local paths, links, Git and URLs.
func checkPackage(name, content string) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal([]byte(content), &raw); err != nil {
		return fmt.Errorf("%s is not valid JSON", name)
	}
	for _, k := range packageOverrides {
		if _, ok := raw[k]; ok {
			return fmt.Errorf("%s: %q is not available in apps", name, k)
		}
	}
	for _, field := range []string{"dependencies", "devDependencies", "optionalDependencies", "peerDependencies"} {
		var deps map[string]string
		if raw[field] == nil {
			continue
		}
		if err := json.Unmarshal(raw[field], &deps); err != nil {
			return fmt.Errorf("%s: %s maps package names to versions", name, field)
		}
		for pkg, spec := range deps {
			if !registrySpec(spec) {
				return fmt.Errorf("%s: %s %q: use a version from the registry, not a path, link, Git repository or URL", name, pkg, spec)
			}
		}
	}
	return nil
}

// registrySpec reports whether a dependency is a registry version or
// range, or an npm: or jsr: alias.
func registrySpec(spec string) bool {
	spec = strings.TrimSpace(spec)
	if strings.HasPrefix(spec, "npm:") || strings.HasPrefix(spec, "jsr:") {
		rest := spec[4:]
		return rest != "" && !strings.ContainsAny(rest, ":\\") && !strings.HasPrefix(rest, ".") && !strings.HasPrefix(rest, "/")
	}
	return !strings.ContainsAny(spec, ":/\\")
}

// Packages reports whether an app's package.json lists dependencies, which
// a build installs and runs.
func Packages(files map[string]string) bool {
	var p pkg
	raw, ok := files["package.json"]
	if !ok {
		return false
	}
	if json.Unmarshal([]byte(raw), &p) != nil {
		return true
	}
	return len(p.Dependencies)+len(p.DevDependencies) > 0
}

// Backend is a script in backend/: its file name is its name.
type Backend struct {
	Name    string `json:"name"`
	File    string `json:"file"`
	Runtime string `json:"runtime"`
	Script  string `json:"-"`
}

// Backends lists an app's backend scripts, by name.
func Backends(files map[string]string) []Backend {
	out := []Backend{}
	for p, content := range files {
		m := backendName.FindStringSubmatch(p)
		if m == nil {
			continue
		}
		runtime := "deno"
		if m[2] == "py" {
			runtime = "python"
		}
		out = append(out, Backend{Name: m[1], File: p, Runtime: runtime, Script: content})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Param is one input of a backend, for the generated types.
type Param struct {
	Name     string
	Type     string
	Optional bool
}

// Typed is a backend with its inputs.
type Typed struct {
	Name   string
	Params []Param
}

// Client is the "wmi" module apps import. Inside the app's sandboxed frame
// it asks the page around it, which calls Core for the viewer.
func Client(backends []string) string {
	var b strings.Builder
	b.WriteString(`const pending = new Map();
let seq = 0;
addEventListener("message", (e) => {
  const d = e.data;
  if (e.source !== window.parent || !d || d.wmi !== 1 || !pending.has(d.id)) return;
  const p = pending.get(d.id);
  pending.delete(d.id);
  if (d.ok) p.resolve(d.result);
  else p.reject(new Error(d.error));
});
function call(message) {
  if (window.parent === window)
    return Promise.reject(new Error("Open this app through WeManageIt to reach its backends"));
  return new Promise((resolve, reject) => {
    const id = ++seq;
    pending.set(id, { resolve, reject });
    window.parent.postMessage({ wmi: 1, id, ...message }, "*");
  });
}
export const callHost = call;
export function runBackend(name, args = {}) {
  return call({ op: "backend", name, args });
}
export const backend = {
`)
	for _, n := range backends {
		fmt.Fprintf(&b, "  %s: (args = {}) => runBackend(%q, args),\n", n, n)
	}
	b.WriteString(`};
export function table(name) {
  const q = (action, query = {}) => call({ op: "table", table: name, action, query });
  return {
    select: (query = {}) => q("select", query),
    insert: (values) => q("insert", { values }),
    update: (values, where) => q("update", { values, where }),
    delete: (where) => q("delete", { where }),
  };
}
export function user() {
  return call({ op: "user" });
}
`)
	return b.String()
}

// Types are the declarations of the "wmi" module for an app's backends
// and tables, written to wmi.d.ts for editors.
func Types(backends []Typed, tables []string) string {
	var b strings.Builder
	b.WriteString(`// Generated by WeManageIt: the app's backends and tables. Do not edit.
declare module "wmi" {
  type Row = Record<string, unknown>;
  type Where = Record<string, unknown>;
  interface Table<T = Row> {
    select(query?: { columns?: string[]; where?: Where; orderBy?: string; descending?: boolean; limit?: number; offset?: number }): Promise<T[]>;
    insert(values: Partial<T> | Partial<T>[]): Promise<{ affected: number }>;
    update(values: Partial<T>, where: Where): Promise<{ affected: number }>;
    delete(where: Where): Promise<{ affected: number }>;
  }
  export const backend: {
`)
	for _, t := range backends {
		fields := []string{}
		required := false
		for _, p := range t.Params {
			opt := "?"
			if !p.Optional {
				opt, required = "", true
			}
			fields = append(fields, fmt.Sprintf("%s%s: %s", p.Name, opt, p.Type))
		}
		arg := "args?: {" + strings.Join(fields, "; ") + "}"
		if required {
			arg = "args: {" + strings.Join(fields, "; ") + "}"
		}
		fmt.Fprintf(&b, "    %s<T = unknown>(%s): Promise<T>;\n", t.Name, arg)
	}
	names := `string`
	if len(tables) > 0 {
		quoted := make([]string, len(tables))
		for i, t := range tables {
			quoted[i] = fmt.Sprintf("%q", t)
		}
		names = strings.Join(quoted, " | ")
	}
	fmt.Fprintf(&b, `  };
  export function runBackend<T = unknown>(name: string, args?: Record<string, unknown>): Promise<T>;
  export function table<T = Row>(name: %s): Table<T>;
  export function user(): Promise<{ username: string; anonymous: boolean }>;
}
`, names)
	return b.String()
}

// Options build one app.
type Options struct {
	// Dir holds the app's source files.
	Dir  string
	Name string
	// Client is the "wmi" module (see Client).
	Client string
	// Deno or Node installs npm packages (Deno) and compiles Svelte.
	Deno, Node string
	// DenoDir is Deno's cache directory, shared between builds.
	DenoDir string
	// Development keeps the output readable, with inline source maps.
	Development bool
	// Isolated builds someone else's source, as Core does: package code
	// gets no environment but PATH, the locale and proxies, runs in a
	// process sandbox where one is available, and the bundle reads no file
	// outside Dir and DenoDir. Local builds (the CLI) are the person's own.
	Isolated bool
	Log      io.Writer

	// sandboxed is set when an Isolated build runs its commands in a
	// process sandbox.
	sandboxed bool
}

// Output is a built app: files by path; index.html loads the rest.
type Output struct {
	Files map[string][]byte
}

func (o Options) logf(format string, args ...any) {
	if o.Log != nil {
		fmt.Fprintf(o.Log, format+"\n", args...)
	}
}

type pkg struct {
	Dependencies    map[string]string `json:"dependencies"`
	DevDependencies map[string]string `json:"devDependencies"`
}

// Build installs the app's packages when it has a package.json and no
// node_modules, compiles its Svelte components, and bundles it.
func Build(ctx context.Context, o Options) (Output, error) {
	if dir, err := filepath.Abs(o.Dir); err == nil {
		o.Dir = dir
	}
	if o.Isolated {
		if err := sandbox.Available(); err != nil {
			o.logf("Building without a process sandbox: %s.", strings.TrimSuffix(err.Error(), "."))
		} else {
			o.sandboxed = true
		}
	}
	var p pkg
	if raw, err := os.ReadFile(filepath.Join(o.Dir, "package.json")); err == nil {
		if err := json.Unmarshal(raw, &p); err != nil {
			return Output{}, errors.New("package.json is not valid JSON")
		}
	}
	if len(p.Dependencies)+len(p.DevDependencies) > 0 {
		if _, err := os.Stat(filepath.Join(o.Dir, "node_modules")); err != nil {
			if err := o.install(ctx); err != nil {
				return Output{}, err
			}
		}
	}
	svelte, err := o.svelte(ctx)
	if err != nil {
		return Output{}, err
	}
	_, react := p.Dependencies["react"]
	var html, entry string
	var visual []api.Plugin
	if o.visual() {
		source, err := o.visualEntry()
		if err != nil {
			return Output{}, err
		}
		html, entry, react = o.shell("wmi:entry"), "wmi:entry", true
		visual = []api.Plugin{visualPlugin(o.Dir, source)}
	} else if html, entry, err = o.page(); err != nil {
		return Output{}, err
	}
	mode := "production"
	if o.Development {
		mode = "development"
	}
	nodePaths := []string{filepath.Join(o.Dir, "node_modules", ".deno", "node_modules")}
	opts := api.BuildOptions{
		EntryPoints:   []string{entry},
		AbsWorkingDir: o.Dir,
		Bundle:        true,
		Write:         false,
		Outdir:        filepath.Join(o.Dir, ".wmi-out"),
		EntryNames:    "assets/[name]-[hash]",
		AssetNames:    "assets/[name]-[hash]",
		Format:        api.FormatESModule,
		Platform:      api.PlatformBrowser,
		Target:        api.ES2020,
		Conditions:    []string{"svelte", "browser", mode},
		MainFields:    []string{"svelte", "browser", "module", "main"},
		// Deno installs packages one level down and hoists them here.
		NodePaths: nodePaths,
		Define:    map[string]string{"process.env.NODE_ENV": fmt.Sprintf("%q", mode)},
		Loader: map[string]api.Loader{
			".png": api.LoaderFile, ".jpg": api.LoaderFile, ".jpeg": api.LoaderFile, ".gif": api.LoaderFile, ".svg": api.LoaderFile,
			".webp": api.LoaderFile, ".woff": api.LoaderFile, ".woff2": api.LoaderFile, ".ttf": api.LoaderFile,
		},
		LogLevel: api.LogLevelSilent,
		Plugins:  append(visual, wmiPlugin(o.Client), sveltePlugin(svelte), packagePlugin(nodePaths)),
	}
	if o.Isolated {
		opts.Plugins = append([]api.Plugin{confinePlugin(o.Dir, o.DenoDir)}, opts.Plugins...)
	}
	if react {
		opts.JSX, opts.JSXImportSource = api.JSXAutomatic, "react"
		if o.Development {
			opts.JSXDev = true
		}
	}
	if o.Development {
		opts.Sourcemap = api.SourceMapInline
	} else {
		opts.MinifyWhitespace, opts.MinifyIdentifiers, opts.MinifySyntax = true, true, true
	}
	result := api.Build(opts)
	for _, w := range api.FormatMessages(result.Warnings, api.FormatMessagesOptions{Kind: api.WarningMessage}) {
		o.logf("%s", strings.TrimSpace(w))
	}
	if len(result.Errors) > 0 {
		msgs := api.FormatMessages(result.Errors, api.FormatMessagesOptions{Kind: api.ErrorMessage})
		return Output{}, fmt.Errorf("the build failed:\n%s", strings.TrimSpace(strings.Join(msgs, "\n")))
	}
	out := Output{Files: map[string][]byte{}}
	var script, style string
	for _, f := range result.OutputFiles {
		rel, err := filepath.Rel(opts.Outdir, f.Path)
		if err != nil {
			continue
		}
		rel = filepath.ToSlash(rel)
		out.Files[rel] = f.Contents
		if strings.HasSuffix(rel, ".js") && script == "" {
			script = rel
		}
		if strings.HasSuffix(rel, ".css") && style == "" {
			style = rel
		}
	}
	// Files in public/ are copied as they are.
	_ = filepath.WalkDir(filepath.Join(o.Dir, "public"), func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		rel, _ := filepath.Rel(filepath.Join(o.Dir, "public"), p)
		if data, err := os.ReadFile(p); err == nil {
			out.Files[filepath.ToSlash(rel)] = data
		}
		return nil
	})
	tags := ""
	if style != "" {
		tags = `<link rel="stylesheet" href="./` + style + `">`
	}
	page := moduleTag.ReplaceAllString(html, `<script type="module" src="./`+script+`"></script>`)
	if i := strings.Index(strings.ToLower(page), "</head>"); i >= 0 && tags != "" {
		page = page[:i] + tags + page[i:]
	}
	out.Files["index.html"] = []byte(page)
	size := 0
	for _, f := range out.Files {
		size += len(f)
	}
	o.logf("Built %d files, %d KiB.", len(out.Files), size/1024)
	return out, nil
}

// entries are where an app without its own index.html starts.
var entries = []string{"src/main.tsx", "src/main.ts", "src/main.jsx", "src/main.js", "main.tsx", "main.ts", "main.js"}

// page returns the app's index.html and its entry module: the module
// script index.html loads, or src/main.* with a default page.
func (o Options) page() (string, string, error) {
	if raw, err := os.ReadFile(filepath.Join(o.Dir, "index.html")); err == nil {
		m := moduleTag.FindStringSubmatch(string(raw))
		if m == nil {
			return "", "", errors.New(`index.html loads the app with <script type="module" src="/src/main.tsx"></script>`)
		}
		entry := strings.TrimPrefix(path.Clean("/"+m[1]), "/")
		if _, err := os.Stat(filepath.Join(o.Dir, entry)); err != nil {
			return "", "", fmt.Errorf("index.html loads %s, which is missing", entry)
		}
		return string(raw), "./" + entry, nil
	}
	for _, e := range entries {
		if _, err := os.Stat(filepath.Join(o.Dir, e)); err == nil {
			return o.shell("/" + e), "./" + e, nil
		}
	}
	return "", "", errors.New("add index.html or src/main.tsx (or .ts, .jsx, .js) as the app's entry")
}

// shell is the page of an app without its own.
func (o Options) shell(entry string) string {
	name := o.Name
	if name == "" {
		name = "App"
	}
	return fmt.Sprintf(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>%s</title>
</head>
<body>
<div id="app"></div>
<script type="module" src="%s"></script>
</body>
</html>
`, escape(name), entry)
}

func escape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;").Replace(s)
}

// install installs package.json's dependencies into node_modules with
// Deno. It runs no package scripts (Deno runs lifecycle scripts only with
// --allow-scripts). It reads package.json, which --no-config would turn
// off; Validate keeps Deno's own configuration out of app sources.
func (o Options) install(ctx context.Context) error {
	if o.Deno == "" {
		return errors.New("install the packages first (npm install, or deno install)")
	}
	o.logf("Installing packages from package.json.")
	cmd, err := o.command(ctx, true, "install", "--quiet")
	if err != nil {
		return err
	}
	var buf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &buf, &buf
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("installing packages failed: %s", strings.TrimSpace(tail(buf.String(), 2000)))
	}
	return nil
}

func tail(s string, n int) string {
	if len(s) > n {
		return s[len(s)-n:]
	}
	return s
}

// svelteArgs run the Svelte compiler under Deno without configuration
// files, reading only the app (and Deno's cache) and writing only the app.
func svelteArgs(dir, denoDir, script, list, out string) []string {
	read := dir
	if denoDir != "" {
		read += "," + denoDir
	}
	return []string{"run", "--quiet", "--no-config", "--no-prompt", "--allow-read=" + read, "--allow-write=" + dir, "--allow-env",
		"--node-modules-dir=manual", script, list, out}
}

// command is a Deno command in the app's directory, in a process sandbox
// for sandboxed builds (with the network for installs).
func (o Options) command(ctx context.Context, network bool, args ...string) (*exec.Cmd, error) {
	command := append([]string{o.Deno}, args...)
	if o.sandboxed {
		deno, err := exec.LookPath(o.Deno)
		if err == nil {
			deno, err = filepath.Abs(deno)
		}
		if err != nil {
			return nil, errors.New("Deno is not installed on Core")
		}
		prof := sandbox.Profile{Mode: "process", Network: "none"}
		if network {
			prof.Network = "full"
		}
		extra := map[string]bool{filepath.Dir(deno): false}
		if o.DenoDir != "" {
			extra[o.DenoDir] = true
		}
		command = sandbox.Wrap(prof, o.Dir, extra, append([]string{deno}, args...), false)
	}
	cmd := exec.CommandContext(ctx, command[0], command[1:]...)
	cmd.Dir, cmd.Env = o.Dir, o.env()
	return cmd, nil
}

// buildVars are the variables an isolated build keeps from Core's
// environment besides PATH and the locale: proxies and the npm registry.
// (SYSTEMROOT lets Deno reach the network on Windows.)
var buildVars = map[string]bool{"HTTP_PROXY": true, "HTTPS_PROXY": true, "NO_PROXY": true, "NPM_CONFIG_REGISTRY": true, "SYSTEMROOT": true}

// env is a build command's environment. An isolated build inherits
// nothing that could hold Core's secrets.
func (o Options) env() []string {
	own := []string{"NO_COLOR=1", "DENO_NO_UPDATE_CHECK=1"}
	if o.DenoDir != "" {
		own = append(own, "DENO_DIR="+o.DenoDir)
	}
	if !o.Isolated {
		return append(os.Environ(), own...)
	}
	host := os.Environ()
	for _, e := range host {
		if k, _, _ := strings.Cut(e, "="); buildVars[strings.ToUpper(k)] {
			own = append(own, e)
		}
	}
	return sandbox.Env(host, o.Dir, own)
}

// confinePlugin refuses to bundle files outside the app's directory and
// Deno's cache, such as an absolute import of a file on Core.
func confinePlugin(dirs ...string) api.Plugin {
	var roots []string
	for _, d := range dirs {
		if d == "" {
			continue
		}
		roots = append(roots, d)
		if real, err := filepath.EvalSymlinks(d); err == nil && real != d {
			roots = append(roots, real)
		}
	}
	return api.Plugin{Name: "confine", Setup: func(b api.PluginBuild) {
		b.OnLoad(api.OnLoadOptions{Filter: `.*`, Namespace: "file"}, func(a api.OnLoadArgs) (api.OnLoadResult, error) {
			if !within(roots, a.Path) {
				return api.OnLoadResult{}, fmt.Errorf("%s is outside the app", a.Path)
			}
			return api.OnLoadResult{}, nil
		})
	}}
}

func within(roots []string, p string) bool {
	for _, r := range roots {
		if rel, err := filepath.Rel(r, p); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel) {
			return true
		}
	}
	return false
}

// compileSvelte runs under Deno or Node in the app's directory, where it
// finds the app's own Svelte.
const compileSvelte = `import { compile } from "svelte/compiler";
import fs from "node:fs";
import process from "node:process";
const [list, out] = process.argv.slice(2);
const result = {};
for (const file of JSON.parse(fs.readFileSync(list, "utf8"))) {
  try {
    result[file] = { code: compile(fs.readFileSync(file, "utf8"), { filename: file, css: "injected", generate: "client" }).js.code };
  } catch (e) {
    result[file] = { error: (e.filename ? e.filename + ": " : "") + e.message };
  }
}
fs.writeFileSync(out, JSON.stringify(result));
`

// svelte compiles the app's .svelte files to JavaScript, by path.
func (o Options) svelte(ctx context.Context) (map[string]string, error) {
	var files []string
	_ = filepath.WalkDir(o.Dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() && (d.Name() == "node_modules" || strings.HasPrefix(d.Name(), ".")) {
			return filepath.SkipDir
		}
		if !d.IsDir() && strings.HasSuffix(p, ".svelte") {
			files = append(files, p)
		}
		return nil
	})
	if len(files) == 0 {
		return nil, nil
	}
	o.logf("Compiling %d Svelte components.", len(files))
	script, list, out := filepath.Join(o.Dir, ".wmi-svelte.mjs"), filepath.Join(o.Dir, ".wmi-svelte.json"), filepath.Join(o.Dir, ".wmi-svelte-out.json")
	defer os.Remove(script)
	defer os.Remove(list)
	defer os.Remove(out)
	raw, _ := json.Marshal(files)
	if err := os.WriteFile(script, []byte(compileSvelte), 0o600); err != nil {
		return nil, err
	}
	if err := os.WriteFile(list, raw, 0o600); err != nil {
		return nil, err
	}
	var cmd *exec.Cmd
	switch {
	case o.Node != "" && !o.Isolated:
		cmd = exec.CommandContext(ctx, o.Node, script, list, out)
		cmd.Dir, cmd.Env = o.Dir, o.env()
	case o.Deno != "":
		var err error
		if cmd, err = o.command(ctx, false, svelteArgs(o.Dir, o.DenoDir, script, list, out)...); err != nil {
			return nil, err
		}
	default:
		return nil, errors.New("compiling Svelte needs Deno or Node.js")
	}
	var buf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &buf, &buf
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("compiling Svelte failed (is svelte in package.json?): %s", strings.TrimSpace(tail(buf.String(), 2000)))
	}
	data, err := os.ReadFile(out)
	if err != nil {
		return nil, err
	}
	var compiled map[string]struct{ Code, Error string }
	if err = json.Unmarshal(data, &compiled); err != nil {
		return nil, err
	}
	result := map[string]string{}
	var problems []string
	for f, c := range compiled {
		if c.Error != "" {
			problems = append(problems, c.Error)
			continue
		}
		result[filepath.Clean(f)] = c.Code
	}
	if len(problems) > 0 {
		sort.Strings(problems)
		return nil, errors.New("Svelte: " + strings.Join(problems, "\n"))
	}
	return result, nil
}

// wmiPlugin serves the "wmi" module.
func wmiPlugin(client string) api.Plugin {
	return api.Plugin{Name: "wmi", Setup: func(b api.PluginBuild) {
		b.OnResolve(api.OnResolveOptions{Filter: `^wmi$`}, func(api.OnResolveArgs) (api.OnResolveResult, error) {
			return api.OnResolveResult{Path: "wmi", Namespace: "wmi"}, nil
		})
		b.OnLoad(api.OnLoadOptions{Filter: `.*`, Namespace: "wmi"}, func(api.OnLoadArgs) (api.OnLoadResult, error) {
			return api.OnLoadResult{Contents: &client, Loader: api.LoaderJS}, nil
		})
	}}
}

// sveltePlugin loads .svelte files as their compiled JavaScript.
func sveltePlugin(compiled map[string]string) api.Plugin {
	return api.Plugin{Name: "svelte", Setup: func(b api.PluginBuild) {
		b.OnLoad(api.OnLoadOptions{Filter: `\.svelte$`}, func(a api.OnLoadArgs) (api.OnLoadResult, error) {
			code, ok := compiled[filepath.Clean(a.Path)]
			if !ok {
				return api.OnLoadResult{}, fmt.Errorf("%s was not compiled", a.Path)
			}
			return api.OnLoadResult{Contents: &code, Loader: api.LoaderJS, ResolveDir: filepath.Dir(a.Path)}, nil
		})
	}}
}

// Write writes source files under dir.
func Write(dir string, files map[string]string) error {
	for p, content := range files {
		full := filepath.Join(dir, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
			return err
		}
	}
	return nil
}

// Read reads an app's source files under dir, without node_modules, dist
// and hidden files.
func Read(dir string) (map[string]string, error) {
	files := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := d.Name()
		if d.IsDir() {
			if p != dir && (name == "node_modules" || name == "dist" || strings.HasPrefix(name, ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasPrefix(name, ".") || name == "deno.lock" || name == "package-lock.json" {
			return nil
		}
		rel, _ := filepath.Rel(dir, p)
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		files[filepath.ToSlash(rel)] = string(data)
		return nil
	})
	return files, err
}

// packagePlugin resolves bare package names (without a subpath) of
// packages without "exports" to their entry file. esbuild otherwise tries
// the package's directory as a file first, which fails on the directory
// junctions Deno installs on Windows.
func packagePlugin(nodePaths []string) api.Plugin {
	return api.Plugin{Name: "packages", Setup: func(b api.PluginBuild) {
		b.OnResolve(api.OnResolveOptions{Filter: `^(@[^/]+/)?[^./@][^/]*$`}, func(a api.OnResolveArgs) (api.OnResolveResult, error) {
			if a.Path == "wmi" || a.ResolveDir == "" {
				return api.OnResolveResult{}, nil
			}
			var candidates []string
			for dir := a.ResolveDir; ; dir = filepath.Dir(dir) {
				if filepath.Base(dir) != "node_modules" {
					candidates = append(candidates, filepath.Join(dir, "node_modules", a.Path))
				}
				if filepath.Dir(dir) == dir {
					break
				}
			}
			for _, p := range nodePaths {
				candidates = append(candidates, filepath.Join(p, a.Path))
			}
			for _, c := range candidates {
				if fi, err := os.Stat(c); err != nil || !fi.IsDir() {
					continue
				}
				raw, err := os.ReadFile(filepath.Join(c, "package.json"))
				if err != nil {
					return api.OnResolveResult{}, nil
				}
				var p struct {
					Exports json.RawMessage `json:"exports"`
					Browser json.RawMessage `json:"browser"`
					Module  string          `json:"module"`
					Main    string          `json:"main"`
				}
				if json.Unmarshal(raw, &p) != nil || p.Exports != nil {
					return api.OnResolveResult{}, nil
				}
				entry := p.Main
				var browser string
				if json.Unmarshal(p.Browser, &browser) == nil && browser != "" {
					entry = browser
				} else if p.Module != "" {
					entry = p.Module
				}
				if entry == "" {
					entry = "index.js"
				}
				r := b.Resolve("./"+strings.TrimPrefix(entry, "./"), api.ResolveOptions{ResolveDir: c, Kind: a.Kind})
				if len(r.Errors) > 0 {
					return api.OnResolveResult{}, nil
				}
				return api.OnResolveResult{Path: r.Path, Namespace: r.Namespace}, nil
			}
			return api.OnResolveResult{}, nil
		})
	}}
}
