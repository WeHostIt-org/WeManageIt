package actions

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// TestInstallers runs each installer's resolve and install scripts with the
// real package managers, outside containers: $WORK, $DEPS and $CACHE are
// temporary directories, and the tools come from these variables. A
// program then imports the installed packages the way a run would.
//
//	WMI_TEST_BASH      sh to run the scripts with
//	WMI_TEST_PIP       a Python with pip
//	WMI_TEST_NODE      node, with npm next to it
//	WMI_TEST_BUN       bun
//	WMI_TEST_GO        go
//	WMI_TEST_PHP, WMI_TEST_COMPOSER   php and composer.phar
//	WMI_TEST_RUBY      ruby, with bundle next to it
//	WMI_TEST_PWSH      pwsh
//
// They need network access to the public registries.
func TestInstallers(t *testing.T) {
	sh := os.Getenv("WMI_TEST_BASH")
	if sh == "" {
		t.Skip("set WMI_TEST_BASH and the tools' variables")
	}
	dir := func(env string) string { return filepath.Dir(os.Getenv(env)) }
	for _, c := range []struct {
		installer string
		need      []string
		deps      []Dep
		script    string
		// path adds directories; shims are commands written as scripts.
		path   func() []string
		shims  func() map[string]string
		locked []string
		check  func(t *testing.T, run, deps string) (string, string)
	}{
		{
			installer: "pip", need: []string{"WMI_TEST_PIP"},
			deps: []Dep{{Name: "idna", Version: "==3.10"}, {Name: "six"}},
			path: func() []string { return []string{dir("WMI_TEST_PIP")} }, locked: []string{"idna", "six"},
			check: func(t *testing.T, run, deps string) (string, string) {
				cmd := exec.Command(os.Getenv("WMI_TEST_PIP"), "-c", "import idna, six; print(idna.__version__, six.__name__)")
				cmd.Env = append(os.Environ(), "PYTHONPATH="+filepath.Join(deps, "python"))
				return output(t, cmd), "3.10 six"
			},
		},
		{
			installer: "npm", need: []string{"WMI_TEST_NODE"},
			deps: []Dep{{Name: "ms", Version: "2.1.3"}, {Name: "is-number"}},
			path: func() []string { return []string{dir("WMI_TEST_NODE")} }, locked: []string{"ms", "is-number"},
			check: func(t *testing.T, run, deps string) (string, string) {
				link(t, filepath.Join(deps, "node_modules"), filepath.Join(run, "node_modules"))
				os.WriteFile(filepath.Join(run, "test.mjs"), []byte(`import ms from "ms"; import isNumber from "is-number"; console.log(ms("2h"), isNumber(5));`), 0o644)
				cmd := exec.Command(os.Getenv("WMI_TEST_NODE"), "test.mjs")
				cmd.Dir = run
				return output(t, cmd), "7200000 true"
			},
		},
		{
			installer: "bun", need: []string{"WMI_TEST_BUN"},
			deps: []Dep{{Name: "ms", Version: "2.1.3"}},
			path: func() []string { return []string{dir("WMI_TEST_BUN")} }, locked: []string{"ms"},
			check: func(t *testing.T, run, deps string) (string, string) {
				link(t, filepath.Join(deps, "node_modules"), filepath.Join(run, "node_modules"))
				os.WriteFile(filepath.Join(run, "test.ts"), []byte(`import ms from "ms"; console.log(ms("1m"));`), 0o644)
				cmd := exec.Command(os.Getenv("WMI_TEST_BUN"), "run", "test.ts")
				cmd.Dir = run
				return output(t, cmd), "60000"
			},
		},
		{
			installer: "go", need: []string{"WMI_TEST_GO"},
			deps:   []Dep{{Name: "github.com/google/uuid", Version: "v1.6.0"}},
			script: "package main\n\nimport (\n\t\"fmt\"\n\n\t\"github.com/google/uuid\"\n)\n\nfunc main() { fmt.Println(uuid.NewSHA1(uuid.NameSpaceDNS, []byte(\"wemanageit\")).Version()) }\n",
			path:   func() []string { return []string{dir("WMI_TEST_GO")} }, locked: []string{"github.com/google/uuid"},
			check: func(t *testing.T, run, deps string) (string, string) {
				cmd := exec.Command(os.Getenv("WMI_TEST_GO"), "run", "main.go")
				cmd.Dir = run
				cmd.Env = append(os.Environ(), "GOMODCACHE="+filepath.Join(deps, "gomod"), "GOPROXY=off", "GOFLAGS=-mod=mod", "GOTOOLCHAIN=local", "GOWORK=off")
				return output(t, cmd), "VERSION_5"
			},
		},
		{
			installer: "composer", need: []string{"WMI_TEST_PHP", "WMI_TEST_COMPOSER"},
			deps: []Dep{{Name: "psr/log", Version: "^3.0"}}, locked: []string{"psr/log"},
			shims: func() map[string]string {
				php, ext := os.Getenv("WMI_TEST_PHP"), filepath.Join(filepath.Dir(os.Getenv("WMI_TEST_PHP")), "ext")
				return map[string]string{"composer": "#!/bin/sh\nexec \"" + filepath.ToSlash(php) + "\" -d extension_dir=\"" + filepath.ToSlash(ext) + "\" -d extension=openssl -d extension=zip -d extension=curl -d extension=mbstring \"" + filepath.ToSlash(os.Getenv("WMI_TEST_COMPOSER")) + "\" \"$@\"\n"}
			},
			check: func(t *testing.T, run, deps string) (string, string) {
				cmd := exec.Command(os.Getenv("WMI_TEST_PHP"), "-r", `require getenv("DEPS") . "/vendor/autoload.php"; echo class_exists("Psr\\Log\\NullLogger") ? "psr ok" : "missing";`)
				cmd.Env = append(os.Environ(), "DEPS="+deps)
				return output(t, cmd), "psr ok"
			},
		},
		{
			installer: "bundler", need: []string{"WMI_TEST_RUBY"},
			deps: []Dep{{Name: "rainbow", Version: "~> 3.1"}}, locked: []string{"rainbow"},
			path: func() []string { return []string{dir("WMI_TEST_RUBY")} },
			check: func(t *testing.T, run, deps string) (string, string) {
				cmd := exec.Command(os.Getenv("WMI_TEST_RUBY"), "-e", `require "rainbow/version"; puts Gem.loaded_specs["rainbow"].full_gem_path.tr("\\", "/").downcase.start_with?(ENV["BUNDLE_PATH"].tr("\\", "/").downcase) ? "rainbow " + Rainbow::VERSION.split(".").first : "not from the bundle"`)
				cmd.Env = append(os.Environ(), "BUNDLE_GEMFILE="+filepath.Join(run, "Gemfile"), "BUNDLE_PATH="+filepath.Join(deps, "bundle"), "BUNDLE_FROZEN=true", "RUBYOPT=-rbundler/setup -rrainbow")
				return output(t, cmd), "rainbow 3"
			},
		},
		{
			installer: "psresource", need: []string{"WMI_TEST_PWSH"},
			deps: []Dep{{Name: "PSWriteColor", Version: "1.0.3"}}, locked: []string{"PSWriteColor"},
			path: func() []string { return []string{dir("WMI_TEST_PWSH")} },
			check: func(t *testing.T, run, deps string) (string, string) {
				cmd := exec.Command(os.Getenv("WMI_TEST_PWSH"), "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", "Import-Module PSWriteColor; (Get-Module PSWriteColor).Version.ToString()")
				cmd.Env = append(os.Environ(), "PSModulePath="+filepath.Join(deps, "ps"))
				return output(t, cmd), "1.0.3"
			},
		},
	} {
		t.Run(c.installer, func(t *testing.T) {
			for _, env := range c.need {
				if os.Getenv(env) == "" {
					t.Skip("set " + env)
				}
			}
			root := t.TempDir()
			work, deps, cache, bin := filepath.Join(root, "work"), filepath.Join(root, "deps"), filepath.Join(root, "cache"), filepath.Join(root, "bin")
			for _, d := range []string{work, cache, bin} {
				os.MkdirAll(d, 0o755)
			}
			var path []string
			if c.path != nil {
				path = c.path()
			}
			if c.shims != nil {
				for name, body := range c.shims() {
					os.WriteFile(filepath.Join(bin, name), []byte(body), 0o755)
				}
				path = append(path, bin)
			}
			man := &Manifest{Installer: c.installer, Deps: c.deps}
			spec := installerSpecs[c.installer]
			files, _ := manifestFiles(man, c.script, nil)
			for name, body := range spec.Helpers {
				files[name] = body
			}
			write(t, work, files)
			script := func(body, work string) {
				t.Helper()
				cmd := exec.Command(sh, "-c", "cd \"$WORK\" || exit 1\n"+body)
				cmd.Env = toolEnv(path, spec.Env, work, deps, cache)
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("%v\n%s", err, out)
				}
			}
			script(spec.Resolve, work)
			lock := map[string]string{}
			for _, name := range spec.Lockfiles {
				b, err := os.ReadFile(filepath.Join(work, name))
				if err != nil {
					t.Fatalf("%s not written", name)
				}
				lock[name] = string(b)
			}
			var found []string
			for _, d := range lockPackages(c.installer, lock) {
				found = append(found, d.Name)
			}
			for _, want := range c.locked {
				if !slices.ContainsFunc(found, func(n string) bool { return strings.EqualFold(n, want) }) {
					t.Fatalf("lock lacks %s: %v\n%v", want, found, lock)
				}
			}
			// Install from the lock in a fresh working directory, as the install
			// container does.
			work2 := filepath.Join(root, "work2")
			os.MkdirAll(work2, 0o755)
			write(t, work2, files)
			write(t, work2, lock)
			script(spec.Install, work2)
			// Run with only the run files and the installed packages.
			run := filepath.Join(root, "run")
			os.MkdirAll(run, 0o755)
			runFiles := map[string]string{}
			for _, name := range spec.RunFiles {
				if body, ok := lock[name]; ok {
					runFiles[name] = body
				} else if body, ok := files[name]; ok {
					runFiles[name] = body
				}
			}
			if c.installer == "go" {
				runFiles["main.go"] = c.script
			}
			write(t, run, runFiles)
			if got, want := c.check(t, run, deps); got != want {
				t.Fatalf("got %q want %q", got, want)
			}
		})
	}
}

// toolEnv is a tool container's environment for local runs: the paths in
// its variables point at the temporary directories.
func toolEnv(path, env []string, work, deps, cache string) []string {
	out := []string{}
	for _, e := range os.Environ() {
		if k, _, _ := strings.Cut(e, "="); !strings.EqualFold(k, "PATH") {
			out = append(out, e)
		}
	}
	out = append(out, "PATH="+strings.Join(append(path, os.Getenv("PATH")), string(os.PathListSeparator)),
		"WORK="+filepath.ToSlash(work), "DEPS="+filepath.ToSlash(deps), "CACHE="+filepath.ToSlash(cache))
	r := strings.NewReplacer("=/cache", "="+filepath.ToSlash(cache), "=/deps", "="+filepath.ToSlash(deps), "=/work", "="+filepath.ToSlash(work))
	for _, e := range env {
		out = append(out, r.Replace(e))
	}
	return out
}

func write(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func output(t *testing.T, cmd *exec.Cmd) string {
	t.Helper()
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	return strings.TrimSpace(string(out))
}

// link makes the node_modules link a run gets; Windows uses a junction.
func link(t *testing.T, target, name string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		if out, err := exec.Command("cmd", "/c", "mklink", "/J", name, target).CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
		return
	}
	if err := os.Symlink(target, name); err != nil {
		t.Fatal(err)
	}
}
