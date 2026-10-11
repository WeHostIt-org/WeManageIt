package actions

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
)

// Dep is one requirement: a package and an optional version constraint.
type Dep struct {
	Name    string `json:"name"`
	Version string `json:"version,omitempty"`
	// From says where it came from: "script" (an import), "declared" (the
	// requirements block) or the name of a workspace dependency set.
	From string `json:"from,omitempty"`
}

// Manifest is what an Action needs installed before it runs.
type Manifest struct {
	// Ecosystem is the package ecosystem (and the dependency set kind):
	// python, npm, composer, rubygems, go, cargo, nuget, powershell, cran or
	// ansible. Installer is the tool that resolves and installs.
	Ecosystem string `json:"ecosystem"`
	Installer string `json:"installer"`
	Deps      []Dep  `json:"deps"`
	// Image is the image dependencies resolve and install for.
	Image string `json:"image,omitempty"`
	// Key identifies the manifest: the same key resolves to the same lock.
	Key string `json:"key"`
	// Registry fingerprints the private registry used, without credentials.
	Registry string `json:"registry,omitempty"`
}

// Lock pins a manifest's dependencies: the lockfiles its installer wrote and
// the packages they list.
type Lock struct {
	Key        string            `json:"key"`
	Ecosystem  string            `json:"ecosystem"`
	Installer  string            `json:"installer"`
	Files      map[string]string `json:"files"`
	Packages   []Dep             `json:"packages"`
	ResolvedAt time.Time         `json:"resolvedAt"`
}

// Ecosystem describes a package ecosystem for the editor and settings.
type Ecosystem struct {
	ID       string   `json:"id"`
	Label    string   `json:"label"`
	Runtimes []string `json:"runtimes"`
	// Syntax shows one requirement line.
	Syntax string `json:"syntax"`
	// Infers reports whether imports are read from scripts.
	Infers bool `json:"infers"`
}

// Ecosystems lists what dependency sets and registries can be defined for.
var Ecosystems = []Ecosystem{
	{ID: "python", Label: "Python (pip)", Runtimes: []string{"python", "browser"}, Syntax: "requests==2.32.3", Infers: true},
	{ID: "npm", Label: "JavaScript and TypeScript (npm)", Runtimes: []string{"deno", "bun", "node"}, Syntax: "lodash@^4.17.21", Infers: true},
	{ID: "composer", Label: "PHP (Composer)", Runtimes: []string{"php"}, Syntax: "guzzlehttp/guzzle@^7.9"},
	{ID: "rubygems", Label: "Ruby (Bundler)", Runtimes: []string{"ruby"}, Syntax: "faraday@~> 2.12", Infers: true},
	{ID: "go", Label: "Go modules", Runtimes: []string{"go"}, Syntax: "github.com/google/uuid@v1.6.0", Infers: true},
	{ID: "cargo", Label: "Rust (Cargo)", Runtimes: []string{"rust"}, Syntax: "serde_json@1", Infers: true},
	{ID: "nuget", Label: "C# (NuGet)", Runtimes: []string{"csharp"}, Syntax: "Humanizer@2.14.1", Infers: true},
	{ID: "powershell", Label: "PowerShell (PowerShell Gallery)", Runtimes: []string{"powershell"}, Syntax: "PSScriptAnalyzer@1.23.0", Infers: true},
	{ID: "cran", Label: "R (CRAN)", Runtimes: []string{"r"}, Syntax: "jsonlite", Infers: true},
	{ID: "ansible", Label: "Ansible collections (Galaxy)", Runtimes: []string{"ansible"}, Syntax: "community.general@>=9", Infers: true},
}

// EcosystemFor names a runtime's ecosystem, or "" when it has none.
func EcosystemFor(runtime string) string {
	for _, e := range Ecosystems {
		if slices.Contains(e.Runtimes, runtime) {
			return e.ID
		}
	}
	return ""
}

// installers maps runtimes to the tool that resolves and installs.
var installers = map[string]string{
	"python": "pip", "browser": "pip", "deno": "deno", "bun": "bun", "node": "npm", "php": "composer",
	"ruby": "bundler", "go": "go", "rust": "cargo", "csharp": "nuget", "powershell": "psresource", "r": "cran", "ansible": "galaxy",
}

// DependencySet is a workspace's shared requirement list for one ecosystem.
// Default sets apply to every Action of their ecosystem in the workspace
// that has no requirements block; others are named from one.
type DependencySet struct {
	ID          string    `json:"id"`
	WorkspaceID string    `json:"workspaceId"`
	Name        string    `json:"name"`
	Ecosystem   string    `json:"ecosystem"`
	Content     string    `json:"content"`
	Default     bool      `json:"default"`
	UpdatedAt   time.Time `json:"updatedAt"`
	UpdatedBy   string    `json:"updatedBy"`
}

var (
	pipName  = regexp.MustCompile(`^([A-Za-z0-9][A-Za-z0-9._-]*)(\[[A-Za-z0-9,._ -]*\])?\s*(.*)$`)
	pkgName  = regexp.MustCompile(`^@?[A-Za-z0-9][A-Za-z0-9._~/-]*$`)
	setName  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	versions = regexp.MustCompile(`^[A-Za-z0-9 .*^~<>=!,|+_:-]{0,100}$`)
)

// normalize gives the name packages are compared by.
func normalize(ecosystem, name string) string {
	switch ecosystem {
	case "python":
		name = regexp.MustCompile(`[-_.]+`).ReplaceAllString(strings.ToLower(name), "-")
		if i := strings.Index(name, "["); i >= 0 {
			name = name[:i]
		}
		return name
	case "nuget", "powershell", "cran":
		return strings.ToLower(name)
	}
	return name
}

// ParseRequirement reads one requirement line in an ecosystem's syntax:
// pip's specifiers for Python, name@version elsewhere.
func ParseRequirement(ecosystem, line string) (Dep, error) {
	line = strings.TrimSpace(line)
	if ecosystem == "python" {
		m := pipName.FindStringSubmatch(line)
		if m == nil || !versions.MatchString(strings.TrimSpace(m[3])) {
			return Dep{}, fmt.Errorf("%q is not a pip requirement such as requests==2.32.3", line)
		}
		return Dep{Name: m[1] + m[2], Version: strings.TrimSpace(m[3])}, nil
	}
	name, version := line, ""
	if i := strings.LastIndex(line, "@"); i > 0 {
		name, version = strings.TrimSpace(line[:i]), strings.TrimSpace(line[i+1:])
	} else if f := strings.Fields(line); len(f) > 1 {
		name, version = f[0], strings.Join(f[1:], " ")
	}
	if !pkgName.MatchString(name) || len(name) > 214 || !versions.MatchString(version) {
		return Dep{}, fmt.Errorf("%q is not a requirement such as name@version", line)
	}
	if ecosystem == "cran" && version != "" {
		return Dep{}, fmt.Errorf("%s: R packages come from the image's CRAN snapshot, so they take no version", name)
	}
	return Dep{Name: name, Version: version}, nil
}

// ParseSet reads a dependency set's lines: requirements, blank lines and
// # comments.
func ParseSet(ecosystem, content string) ([]Dep, error) {
	var out []Dep
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "//") {
			continue
		}
		d, err := ParseRequirement(ecosystem, line)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	if len(out) > 200 {
		return nil, errors.New("Keep a dependency set to 200 packages")
	}
	return out, nil
}

// commentMarkers are the line comments a requirements block may use.
var commentMarkers = map[string][]string{
	"python": {"#"}, "browser": {"#"}, "ruby": {"#"}, "r": {"#"}, "powershell": {"#"}, "ansible": {"#"},
	"deno": {"//"}, "bun": {"//"}, "node": {"//"}, "go": {"//"}, "rust": {"//", "//!"}, "csharp": {"//"}, "php": {"//", "#"},
}

// requirementsBlock finds a script's requirements block:
//
//	# requirements:
//	# requests==2.32.3
//	# @data-science
//
// It returns the lines after the header, up to the first line that is not
// a comment. found is false when there is no block.
func requirementsBlock(runtime, script string) (lines []string, found bool) {
	markers := commentMarkers[runtime]
	text := func(line string) (string, bool) {
		t := strings.TrimSpace(line)
		// The longest marker first, so //! is not read as // and "!".
		best := ""
		for _, m := range markers {
			if strings.HasPrefix(t, m) && len(m) > len(best) {
				best = m
			}
		}
		if best == "" {
			return "", false
		}
		return strings.TrimSpace(strings.TrimPrefix(t, best)), true
	}
	all := strings.Split(script, "\n")
	for i, line := range all {
		t, ok := text(line)
		if !ok || (!strings.EqualFold(t, "requirements:") && !strings.EqualFold(t, "require:")) {
			continue
		}
		for _, next := range all[i+1:] {
			t, ok := text(next)
			if !ok {
				break
			}
			if t != "" {
				lines = append(lines, t)
			}
		}
		return lines, true
	}
	return nil, false
}

// Imports that never need installing.
var (
	pythonStdlib = strings.Fields(`__future__ abc antigravity argparse array ast asyncio atexit base64 bdb binascii bisect builtins bz2 cProfile calendar cmath cmd code codecs codeop collections
colorsys compileall concurrent configparser contextlib contextvars copy copyreg csv ctypes curses dataclasses datetime dbm decimal difflib dis
doctest email encodings ensurepip enum errno faulthandler fcntl filecmp fileinput fnmatch fractions ftplib functools gc genericpath getopt getpass
gettext glob graphlib grp gzip hashlib heapq hmac html http idlelib imaplib importlib inspect io ipaddress itertools json keyword linecache locale
logging lzma mailbox marshal math mimetypes mmap modulefinder msvcrt multiprocessing netrc nt ntpath nturl2path numbers opcode operator optparse os
pathlib pdb pickle pickletools pkgutil platform plistlib poplib posix posixpath pprint profile pstats pty pwd py_compile pyclbr pydoc pydoc_data
pyexpat queue quopri random re readline reprlib resource rlcompleter runpy sched secrets select selectors shelve shlex shutil signal site smtplib
socket socketserver sqlite3 sre_compile sre_constants sre_parse ssl stat statistics string stringprep struct subprocess symtable sys sysconfig syslog
tabnanny tarfile tempfile termios textwrap this threading time timeit tkinter token tokenize tomllib trace traceback tracemalloc tty turtle
turtledemo types typing unicodedata unittest urllib uuid venv warnings wave weakref webbrowser winreg winsound wsgiref xml xmlrpc zipapp zipfile
zipimport zlib zoneinfo`)
	// pythonPackages maps import names to the distributions that provide them.
	pythonPackages = map[string]string{
		"yaml": "PyYAML", "cv2": "opencv-python", "PIL": "Pillow", "sklearn": "scikit-learn", "bs4": "beautifulsoup4",
		"dateutil": "python-dateutil", "dotenv": "python-dotenv", "jwt": "PyJWT", "magic": "python-magic", "MySQLdb": "mysqlclient",
		"psycopg2": "psycopg2-binary", "OpenSSL": "pyOpenSSL", "Crypto": "pycryptodome", "google": "", "attr": "attrs", "docx": "python-docx",
		"pptx": "python-pptx", "serial": "pyserial", "usb": "pyusb", "git": "GitPython", "ldap": "python-ldap", "kafka": "kafka-python",
		"slugify": "python-slugify", "fitz": "PyMuPDF", "skimage": "scikit-image", "zmq": "pyzmq", "telegram": "python-telegram-bot",
		"hvac": "hvac", "nacl": "PyNaCl", "jose": "python-jose", "multipart": "python-multipart", "wmi": "", "wmi_workflow": "",
	}
	nodeBuiltins = strings.Fields(`assert async_hooks buffer child_process cluster console constants crypto dgram diagnostics_channel dns domain events fs http http2 https inspector
module net os path perf_hooks process punycode querystring readline repl stream string_decoder sys timers tls trace_events tty url util v8 vm wasi
worker_threads zlib`)
	rubyStdlib = strings.Fields(`benchmark bigdecimal bundler cgi coverage date delegate did_you_mean digest english erb error_highlight etc fcntl fiddle fileutils find
forwardable io ipaddr irb json logger mkmf monitor net nkf objspace open-uri open3 openssl optionparser optparse ostruct pathname pp prettyprint prism pstore psych pty random rdoc readline reline resolv ripper ruby2_keywords
rubygems securerandom set shellwords singleton socket stringio strscan syntax_suggest tempfile time timeout tmpdir tsort un unicode_normalize uri weakref yaml zlib English`)
	rubyGems = map[string]string{
		"active_support": "activesupport", "active_record": "activerecord", "action_view": "actionview", "action_mailer": "actionmailer",
		"net/ssh": "net-ssh", "net/sftp": "net-sftp", "net/scp": "net-scp", "net/ldap": "net-ldap", "google/cloud/storage": "google-cloud-storage",
	}
	rustStd   = []string{"std", "core", "alloc", "crate", "self", "super", "proc_macro", "test"}
	psBuiltin = []string{"microsoft.powershell.management", "microsoft.powershell.utility", "microsoft.powershell.security", "microsoft.powershell.archive",
		"microsoft.powershell.host", "microsoft.powershell.core", "microsoft.powershell.diagnostics", "psreadline", "packagemanagement", "powershellget",
		"microsoft.powershell.psresourceget", "threadjob", "cimcmdlets", "microsoft.wsman.management", "psdiagnostics", "microsoft.powershell.threadjob"}
	rBase = []string{"base", "compiler", "datasets", "graphics", "grDevices", "grid", "methods", "parallel", "splines", "stats", "stats4", "tcltk", "tools", "utils"}
	// preinstalled are packages a runtime's default image already has.
	preinstalled = map[string][]string{"browser": {"playwright"}}
)

var (
	pyImport     = regexp.MustCompile(`(?m)^[ \t]*import[ \t]+([A-Za-z_][\w.]*(?:[ \t]+as[ \t]+\w+)?(?:[ \t]*,[ \t]*[A-Za-z_][\w.]*(?:[ \t]+as[ \t]+\w+)?)*)`)
	pyFrom       = regexp.MustCompile(`(?m)^[ \t]*from[ \t]+([A-Za-z_][\w.]*)[ \t]+import\b`)
	tsImports    = regexp.MustCompile(`(?:\bfrom\s*|\bimport\s*\(?\s*|\brequire\s*\(\s*)["']([^"'\n]+)["']`)
	rubyRequire  = regexp.MustCompile(`(?m)^[ \t]*require[ \t(]+["']([^"']+)["']`)
	goImportLine = regexp.MustCompile(`(?m)^\s*(?:import\s+)?(?:[\w.]+\s+)?"([^"\s]+)"\s*$`)
	goImportOne  = regexp.MustCompile(`(?m)^\s*import\s+(?:[\w.]+\s+)?"([^"]+)"`)
	goBlock      = regexp.MustCompile(`(?s)\bimport\s*\((.*?)\)`)
	rustUse      = regexp.MustCompile(`(?m)^\s*(?:pub\s+)?use\s+:?:?([a-z_][a-z0-9_]*)::|\bextern\s+crate\s+([a-z_][a-z0-9_]*)|\b([a-z_][a-z0-9_]*)::[a-z_A-Z]`)
	csPackage    = regexp.MustCompile(`(?m)^\s*#:package\s+([A-Za-z0-9_.-]+)(?:@(\S+))?\s*$`)
	psRequires   = regexp.MustCompile(`(?mi)^\s*#requires\s+-modules?\s+(.+)$`)
	psHashtable  = regexp.MustCompile(`(?i)@\{([^}]*)\}`)
	psField      = regexp.MustCompile(`(?i)(ModuleName|ModuleVersion|RequiredVersion)\s*=\s*['"]([^'"]+)['"]`)
	psImport     = regexp.MustCompile(`(?mi)^\s*Import-Module\s+(?:-Name\s+)?['"]?([A-Za-z][\w.-]*)`)
	rLibrary     = regexp.MustCompile(`\b(?:library|require|requireNamespace)\s*\(\s*["']?([A-Za-z][\w.]*)["']?|\b([A-Za-z][\w.]*):::?[A-Za-z_.]`)
	ansibleFQCN  = regexp.MustCompile(`(?m)^\s*-?\s*([a-z0-9_]+)\.([a-z0-9_]+)\.[a-z0-9_]+\s*:`)
)

// inferImports reads the packages a script imports, by ecosystem. skip
// holds local module names (shared modules, codebase files).
func inferImports(runtime, script string, skip []string) []string {
	var out []string
	add := func(name string) {
		if name != "" && !slices.Contains(out, name) && !slices.Contains(skip, name) && !slices.Contains(preinstalled[runtime], name) {
			out = append(out, name)
		}
	}
	switch EcosystemFor(runtime) {
	case "python":
		var modules []string
		for _, m := range pyImport.FindAllStringSubmatch(script, -1) {
			for _, part := range strings.Split(m[1], ",") {
				modules = append(modules, strings.Fields(part)[0])
			}
		}
		for _, m := range pyFrom.FindAllStringSubmatch(script, -1) {
			modules = append(modules, m[1])
		}
		for _, mod := range modules {
			top := strings.Split(mod, ".")[0]
			if slices.Contains(pythonStdlib, top) || slices.Contains(skip, top) {
				continue
			}
			if dist, ok := pythonPackages[top]; ok {
				add(dist)
			} else {
				add(top)
			}
		}
	case "npm":
		for _, m := range tsImports.FindAllStringSubmatch(script, -1) {
			spec := m[1]
			if runtime == "deno" && !strings.HasPrefix(spec, "npm:") && strings.Contains(spec, ":") {
				continue
			}
			spec = strings.TrimPrefix(spec, "npm:")
			if spec == "" || strings.HasPrefix(spec, ".") || strings.HasPrefix(spec, "/") || strings.Contains(spec, ":") {
				continue
			}
			parts := strings.Split(spec, "/")
			name := parts[0]
			if strings.HasPrefix(name, "@") && len(parts) > 1 {
				name += "/" + parts[1]
			}
			// npm:name@version keeps its version out of the name.
			if i := strings.LastIndex(name, "@"); i > 0 {
				name = name[:i]
			}
			if slices.Contains(nodeBuiltins, name) {
				continue
			}
			add(name)
		}
	case "rubygems":
		for _, m := range rubyRequire.FindAllStringSubmatch(script, -1) {
			path := m[1]
			if gem, ok := rubyGems[path]; ok {
				add(gem)
				continue
			}
			top := strings.Split(path, "/")[0]
			if slices.Contains(rubyStdlib, top) || strings.HasPrefix(path, ".") {
				continue
			}
			if gem, ok := rubyGems[top]; ok {
				top = gem
			}
			add(top)
		}
	case "go":
		var paths []string
		for _, m := range goImportOne.FindAllStringSubmatch(script, -1) {
			paths = append(paths, m[1])
		}
		for _, block := range goBlock.FindAllStringSubmatch(script, -1) {
			for _, m := range goImportLine.FindAllStringSubmatch(block[1], -1) {
				paths = append(paths, m[1])
			}
		}
		for _, p := range paths {
			if strings.Contains(strings.Split(p, "/")[0], ".") {
				add(p)
			}
		}
	case "cargo":
		for _, m := range rustUse.FindAllStringSubmatch(script, -1) {
			name := m[1] + m[2] + m[3]
			if !slices.Contains(rustStd, name) && (m[1] != "" || m[2] != "") {
				add(name)
			}
		}
	case "nuget":
		for _, m := range csPackage.FindAllStringSubmatch(script, -1) {
			add(m[1])
		}
	case "powershell":
		for _, name := range psModules(script) {
			add(name.Name)
		}
		for _, m := range psImport.FindAllStringSubmatch(script, -1) {
			if !slices.Contains(psBuiltin, strings.ToLower(m[1])) {
				add(m[1])
			}
		}
	case "cran":
		for _, m := range rLibrary.FindAllStringSubmatch(script, -1) {
			name := m[1] + m[2]
			if !slices.Contains(rBase, name) {
				add(name)
			}
		}
	case "ansible":
		for _, m := range ansibleFQCN.FindAllStringSubmatch(script, -1) {
			if m[1] != "ansible" || (m[2] != "builtin" && m[2] != "legacy") {
				add(m[1] + "." + m[2])
			}
		}
	}
	return out
}

// psModules reads #Requires -Modules, with versions from hashtables.
func psModules(script string) []Dep {
	var out []Dep
	for _, m := range psRequires.FindAllStringSubmatch(script, -1) {
		rest := m[1]
		for _, h := range psHashtable.FindAllStringSubmatch(rest, -1) {
			d := Dep{From: "script"}
			for _, f := range psField.FindAllStringSubmatch(h[1], -1) {
				switch strings.ToLower(f[1]) {
				case "modulename":
					d.Name = f[2]
				case "requiredversion":
					d.Version = f[2]
				case "moduleversion":
					if d.Version == "" {
						d.Version = "[" + f[2] + ",)"
					}
				}
			}
			if d.Name != "" && !slices.Contains(psBuiltin, strings.ToLower(d.Name)) {
				out = append(out, d)
			}
		}
		rest = psHashtable.ReplaceAllString(rest, "")
		for _, part := range strings.Split(rest, ",") {
			name := strings.Trim(strings.TrimSpace(part), `'"`)
			if name != "" && !slices.Contains(psBuiltin, strings.ToLower(name)) {
				out = append(out, Dep{Name: name, From: "script"})
			}
		}
	}
	return out
}

// declaredVersions are versions a script states next to its imports: C#
// #:package directives and PowerShell #Requires hashtables.
func declaredVersions(runtime, script string) map[string]string {
	out := map[string]string{}
	switch runtime {
	case "csharp":
		for _, m := range csPackage.FindAllStringSubmatch(script, -1) {
			if m[2] != "" {
				out[strings.ToLower(m[1])] = m[2]
			}
		}
	case "powershell":
		for _, d := range psModules(script) {
			if d.Version != "" {
				out[strings.ToLower(d.Name)] = d.Version
			}
		}
	}
	return out
}

// depInput is everything a manifest depends on.
type depInput struct {
	Runtime string
	Image   string
	Script  string
	// Shared are the shared modules a run includes, by file name.
	Shared map[string]string
	// Sets are the workspace's dependency sets.
	Sets []DependencySet
	// Local are top-level names in the codebase, which are not packages.
	Local []string
	// Registry fingerprints the configured private registry.
	Registry string
}

// manifestFor works out what an Action needs installed: its requirements
// block when it has one (with @set lines expanded), otherwise the
// workspace's default set for its ecosystem plus the packages its imports
// name, pinned by the default set where it lists them. nil means nothing.
func manifestFor(in depInput) (*Manifest, error) {
	ecosystem, installer := EcosystemFor(in.Runtime), installers[in.Runtime]
	if ecosystem == "" {
		return nil, nil
	}
	sets := map[string]DependencySet{}
	var def *DependencySet
	for _, s := range in.Sets {
		if s.Ecosystem == ecosystem {
			sets[s.Name] = s
			if s.Default {
				s := s
				def = &s
			}
		}
	}
	var deps []Dep
	seen := map[string]int{}
	put := func(d Dep, override bool) {
		k := normalize(ecosystem, d.Name)
		if i, ok := seen[k]; ok {
			if override || (deps[i].Version == "" && d.Version != "") {
				deps[i] = d
			}
			return
		}
		seen[k] = len(deps)
		deps = append(deps, d)
	}
	expand := func(name string) error {
		s, ok := sets[name]
		if !ok {
			return fmt.Errorf("No %s dependency set named %s in this workspace", ecosystem, name)
		}
		parsed, err := ParseSet(ecosystem, s.Content)
		if err != nil {
			return fmt.Errorf("Dependency set %s: %w", name, err)
		}
		for _, d := range parsed {
			d.From = s.Name
			put(d, true)
		}
		return nil
	}
	if lines, ok := requirementsBlock(in.Runtime, in.Script); ok {
		for _, line := range lines {
			if strings.HasPrefix(line, "@") && setName.MatchString(line[1:]) && !strings.Contains(line[1:], "/") {
				if err := expand(line[1:]); err != nil {
					return nil, err
				}
				continue
			}
			d, err := ParseRequirement(ecosystem, line)
			if err != nil {
				return nil, err
			}
			d.From = "declared"
			put(d, true)
		}
	} else {
		if def != nil {
			if err := expand(def.Name); err != nil {
				return nil, err
			}
		}
		var skip []string
		for name := range in.Shared {
			skip = append(skip, strings.TrimSuffix(name, sharedExt(in.Runtime)))
		}
		skip = append(skip, in.Local...)
		sources := []string{in.Script}
		for _, name := range sortedKeys(in.Shared) {
			sources = append(sources, in.Shared[name])
		}
		pinned := map[string]string{}
		for _, src := range sources {
			for k, v := range declaredVersions(in.Runtime, src) {
				pinned[k] = v
			}
		}
		for _, src := range sources {
			for _, name := range inferImports(in.Runtime, src, skip) {
				put(Dep{Name: name, Version: pinned[normalize(ecosystem, name)], From: "script"}, false)
			}
		}
	}
	if len(deps) == 0 {
		return nil, nil
	}
	if len(deps) > 200 {
		return nil, errors.New("An Action can need at most 200 packages")
	}
	m := &Manifest{Ecosystem: ecosystem, Installer: installer, Deps: deps, Image: in.Image, Registry: in.Registry}
	// Go resolves against the script's imports, so they are part of the key
	// like any other requirement; other installers only see the list.
	lines := make([]string, 0, len(deps))
	for _, d := range deps {
		lines = append(lines, normalize(ecosystem, d.Name)+" "+d.Name+" "+d.Version)
	}
	sort.Strings(lines)
	key, _ := json.Marshal([]any{installer, in.Image, lines, in.Registry})
	sum := sha256.Sum256(key)
	m.Key = hex.EncodeToString(sum[:])
	return m, nil
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
