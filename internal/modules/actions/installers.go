package actions

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"
)

// Registry is a private package registry for one ecosystem.
type Registry struct {
	// URL is the index: a pip simple index, an npm or Composer registry, a
	// RubyGems source, a GOPROXY, a Cargo sparse index, a NuGet v3 feed, a
	// PowerShell repository, a CRAN-like repository or a Galaxy server.
	URL string `json:"url"`
	// Credential names a Shared configuration secret holding user:password
	// or a token.
	Credential string `json:"credential,omitempty"`
	// Scope is the npm scope (@acme) the registry serves, or the Go module
	// patterns (GOPRIVATE) that bypass the checksum database.
	Scope string `json:"scope,omitempty"`
	// Exclusive replaces the public registry instead of adding to it.
	Exclusive bool `json:"exclusive,omitempty"`
}

// registryAccess is a registry with its credential resolved for one run.
type registryAccess struct {
	Registry
	User, Password, Token string
}

func (r *registryAccess) host() string {
	u, err := url.Parse(r.URL)
	if err != nil {
		return ""
	}
	return u.Host
}

// withUserinfo puts the credential in a URL, for tools that only read it
// there (pip).
func (r *registryAccess) withUserinfo() string {
	u, err := url.Parse(r.URL)
	if err != nil {
		return r.URL
	}
	switch {
	case r.User != "":
		u.User = url.UserPassword(r.User, r.Password)
	case r.Token != "":
		u.User = url.UserPassword("__token__", r.Token)
	}
	return u.String()
}

// fingerprint identifies a registry configuration without its credential,
// so locks resolved against another registry are not reused.
func (r *Registry) fingerprint() string {
	if r == nil || r.URL == "" {
		return ""
	}
	return fmt.Sprintf("%s|%s|%t", r.URL, r.Scope, r.Exclusive)
}

// installer resolves and installs one ecosystem's packages in containers.
type installer struct {
	// Tool is the image that resolves and installs; empty uses the
	// Action's image.
	Tool string
	// Lockfiles are written by Resolve under $WORK.
	Lockfiles []string
	// Resolve writes the lockfiles from the manifest files; Install fills
	// $DEPS from the lockfiles. Both are sh scripts run in $WORK with
	// $WORK, $DEPS and $CACHE set.
	Resolve, Install string
	// Helpers are extra files the scripts use.
	Helpers map[string]string
	// Env is the tool containers' environment; RunEnv is added to runs.
	Env, RunEnv []string
	// RunFiles are lockfiles and manifests runs need in /work.
	RunFiles []string
	// Writable mounts /deps read-write in runs, for compilers that keep
	// build state with the packages (Cargo, Go, NuGet).
	Writable bool
}

var installerSpecs = map[string]installer{
	"pip": {
		Lockfiles: []string{"requirements.lock"},
		Resolve:   `python -m pip install -q --dry-run --ignore-installed --report "$WORK/.report.json" -r "$WORK/requirements.in" && python "$WORK/.pylock.py"`,
		Install:   `python -m pip install -q --no-deps --target "$DEPS/python" -r "$WORK/requirements.lock"`,
		Helpers: map[string]string{".pylock.py": `import json, os
work = os.environ["WORK"]
with open(os.path.join(work, ".report.json"), encoding="utf-8") as f:
    report = json.load(f)
pins = sorted({i["metadata"]["name"] + "==" + i["metadata"]["version"] for i in report.get("install", [])}, key=str.lower)
with open(os.path.join(work, "requirements.lock"), "w", encoding="utf-8") as f:
    f.write("\n".join(pins) + "\n")
`},
		Env:    []string{"PIP_CACHE_DIR=/cache/pip", "PIP_DISABLE_PIP_VERSION_CHECK=1", "PIP_NO_INPUT=1", "PIP_ROOT_USER_ACTION=ignore"},
		RunEnv: []string{"PYTHONPATH=/deps/python"},
	},
	"npm": {
		Lockfiles: []string{"package-lock.json"},
		Resolve:   `npm install --package-lock-only --ignore-scripts --no-audit --no-fund --loglevel=error`,
		Install:   `mkdir -p "$DEPS" && cp "$WORK/package.json" "$WORK/package-lock.json" "$DEPS/" && { [ ! -f "$WORK/.npmrc" ] || cp "$WORK/.npmrc" "$DEPS/"; } && cd "$DEPS" && npm ci --omit=dev --no-audit --no-fund --loglevel=error; s=$?; rm -f "$DEPS/.npmrc"; exit $s`,
		Env:       []string{"npm_config_cache=/cache/npm", "npm_config_update_notifier=false"},
	},
	"bun": {
		Lockfiles: []string{"bun.lock"},
		Resolve:   `mkdir -p "$WORK/.resolve" && cp "$WORK/package.json" "$WORK/.resolve/" && { [ ! -f "$WORK/.npmrc" ] || cp "$WORK/.npmrc" "$WORK/.resolve/"; } && cd "$WORK/.resolve" && bun install --ignore-scripts --no-progress >/dev/null && cp bun.lock "$WORK/bun.lock"`,
		Install:   `mkdir -p "$DEPS" && cp "$WORK/package.json" "$WORK/bun.lock" "$DEPS/" && { [ ! -f "$WORK/.npmrc" ] || cp "$WORK/.npmrc" "$DEPS/"; } && cd "$DEPS" && bun install --frozen-lockfile --production --no-progress; s=$?; rm -f "$DEPS/.npmrc"; exit $s`,
		Env:       []string{"BUN_INSTALL_CACHE_DIR=/cache/bun"},
	},
	"composer": {
		Tool:      "composer:2",
		Lockfiles: []string{"composer.lock"},
		Resolve:   `composer update --no-install --no-scripts --no-plugins --ignore-platform-reqs --no-progress -q`,
		Install:   `mkdir -p "$DEPS" && cp "$WORK/composer.json" "$WORK/composer.lock" "$DEPS/" && composer install -d "$DEPS" --no-dev --no-scripts --no-plugins --ignore-platform-reqs --no-progress --optimize-autoloader -q`,
		Env:       []string{"COMPOSER_CACHE_DIR=/cache/composer", "COMPOSER_ALLOW_SUPERUSER=1", "COMPOSER_NO_INTERACTION=1"},
	},
	"bundler": {
		Lockfiles: []string{"Gemfile.lock"},
		Resolve:   `BUNDLE_GEMFILE="$WORK/Gemfile" bundle lock`,
		Install:   `BUNDLE_GEMFILE="$WORK/Gemfile" BUNDLE_PATH="$DEPS/bundle" BUNDLE_FROZEN=true bundle install --quiet`,
		RunEnv:    []string{"BUNDLE_GEMFILE=/work/Gemfile", "BUNDLE_PATH=/deps/bundle", "BUNDLE_FROZEN=true", "RUBYOPT=-rbundler/setup"},
		RunFiles:  []string{"Gemfile", "Gemfile.lock"},
	},
	"go": {
		Lockfiles: []string{"go.mod", "go.sum"},
		Resolve:   `go mod tidy`,
		Install:   `GOMODCACHE="$DEPS/gomod" go mod download`,
		Env:       []string{"GOMODCACHE=/cache/gomod", "GOCACHE=/cache/gobuild", "GOFLAGS=-mod=mod", "GOTOOLCHAIN=local"},
		RunEnv:    []string{"GOMODCACHE=/deps/gomod", "GOPROXY=off", "GOFLAGS=-mod=mod -buildvcs=false"},
		RunFiles:  []string{"go.mod", "go.sum"},
		Writable:  true,
	},
	"cargo": {
		Lockfiles: []string{"Cargo.lock"},
		Resolve:   `cargo generate-lockfile -q`,
		Install:   `CARGO_HOME="$DEPS/cargo" CARGO_TARGET_DIR="$DEPS/target" cargo build --release --locked -q`,
		Env:       []string{"CARGO_HOME=/cache/cargo", "CARGO_TERM_COLOR=never"},
		RunEnv:    []string{"CARGO_HOME=/deps/cargo", "CARGO_TARGET_DIR=/deps/target", "CARGO_TERM_COLOR=never"},
		RunFiles:  []string{"Cargo.lock", ".cargo/config.toml"},
		Writable:  true,
	},
	"nuget": {
		Lockfiles: []string{"packages.lock.json"},
		Resolve:   `. "$WORK/.project.sh" && project "$WORK/.resolve" && cd "$WORK/.resolve" && dotnet restore -v q && cp packages.lock.json "$WORK/"`,
		Install:   `. "$WORK/.project.sh" && project "$DEPS/project" && cp "$WORK/packages.lock.json" "$DEPS/project/" && cd "$DEPS/project" && NUGET_PACKAGES="$DEPS/nuget" dotnet restore --locked-mode -v q; s=$?; rm -f "$DEPS/project/nuget.config"; exit $s`,
		Helpers: map[string]string{".project.sh": `# project writes a project that references the packages, so NuGet can
# resolve and lock them; the target framework follows the image's SDK.
project() {
  tfm="net$(dotnet --version | cut -d. -f1).0"
  mkdir -p "$1"
  {
    printf '<Project Sdk="Microsoft.NET.Sdk"><PropertyGroup><TargetFramework>%s</TargetFramework><RestorePackagesWithLockFile>true</RestorePackagesWithLockFile></PropertyGroup><ItemGroup>\n' "$tfm"
    while IFS='@' read -r n v; do
      [ -n "$n" ] && printf '<PackageReference Include="%s" Version="%s" />\n' "$n" "${v:-*}"
    done < "$WORK/packages.txt"
    printf '</ItemGroup></Project>\n'
  } > "$1/wmi.csproj"
  [ ! -f "$WORK/nuget.config" ] || cp "$WORK/nuget.config" "$1/"
}
`},
		Env:      []string{"NUGET_PACKAGES=/cache/nuget", "DOTNET_CLI_HOME=/tmp", "DOTNET_NOLOGO=1", "DOTNET_CLI_TELEMETRY_OPTOUT=1", "DOTNET_SKIP_FIRST_TIME_EXPERIENCE=1"},
		RunEnv:   []string{"NUGET_PACKAGES=/deps/nuget"},
		Writable: true,
	},
	"psresource": {
		Lockfiles: []string{"modules.lock"},
		Resolve:   `exec "$(command -v pwsh || command -v pwsh-preview)" -NoLogo -NoProfile -NonInteractive -File "$WORK/.resolve.ps1"`,
		Install:   `exec "$(command -v pwsh || command -v pwsh-preview)" -NoLogo -NoProfile -NonInteractive -File "$WORK/.install.ps1"`,
		Helpers: map[string]string{".repository.ps1": `$ErrorActionPreference = "Stop"
$ProgressPreference = "SilentlyContinue"
$common = @{ Repository = @("PSGallery") }
if ($env:WMI_PS_REPOSITORY) {
    Register-PSResourceRepository -Name WMI -Uri $env:WMI_PS_REPOSITORY -Trusted -Force
    $common.Repository = if ($env:WMI_PS_EXCLUSIVE -eq "1") { @("WMI") } else { @("WMI", "PSGallery") }
}
if ($env:WMI_PS_USER) {
    $common.Credential = [pscredential]::new($env:WMI_PS_USER, (ConvertTo-SecureString $env:WMI_PS_PASSWORD -AsPlainText -Force))
}
`, ".resolve.ps1": `. (Join-Path $env:WORK ".repository.ps1")
$pins = [ordered]@{}
foreach ($line in Get-Content (Join-Path $env:WORK "modules.txt")) {
    if (-not $line) { continue }
    $name, $version = $line.Split("@", 2)
    $find = @{ Name = $name; IncludeDependencies = $true } + $common
    if ($version) { $find.Version = $version }
    $found = @(Find-PSResource @find)
    if ($found.Count -eq 0) { throw "Module $name was not found" }
    foreach ($r in $found) {
        if (-not $pins.Contains($r.Name)) {
            $v = $r.Version.ToString()
            if ($r.Prerelease) { $v += "-" + $r.Prerelease }
            $pins[$r.Name] = $v
        }
    }
}
$pins.GetEnumerator() | ForEach-Object { "$($_.Key)==$($_.Value)" } | Set-Content (Join-Path $env:WORK "modules.lock")
`, ".install.ps1": `. (Join-Path $env:WORK ".repository.ps1")
$path = Join-Path $env:DEPS "ps"
New-Item -ItemType Directory -Force -Path $path | Out-Null
foreach ($line in Get-Content (Join-Path $env:WORK "modules.lock")) {
    if (-not $line) { continue }
    $name, $version = $line -split "==", 2
    Save-PSResource -Name $name -Version $version -Path $path -TrustRepository -SkipDependencyCheck -Quiet @common
}
`},
		RunEnv: []string{"PSModulePath=/deps/ps"},
	},
	"cran": {
		Lockfiles: []string{"packages.lock"},
		Resolve:   `Rscript "$WORK/.resolve.R"`,
		Install:   `Rscript "$WORK/.install.R"`,
		Helpers: map[string]string{".repos.R": `repos <- getOption("repos")
if (nzchar(Sys.getenv("WMI_CRAN_URL"))) {
  repos <- if (Sys.getenv("WMI_CRAN_EXCLUSIVE") == "1") c(WMI = Sys.getenv("WMI_CRAN_URL")) else c(WMI = Sys.getenv("WMI_CRAN_URL"), repos)
}
options(repos = repos)
`, ".resolve.R": `source(file.path(Sys.getenv("WORK"), ".repos.R"))
pkgs <- readLines(file.path(Sys.getenv("WORK"), "packages.txt"))
pkgs <- pkgs[nzchar(pkgs)]
ap <- available.packages()
missing <- setdiff(pkgs, rownames(ap))
if (length(missing)) stop("Not in the repository: ", paste(missing, collapse = ", "))
deps <- tools::package_dependencies(pkgs, db = ap, which = c("Depends", "Imports", "LinkingTo"), recursive = TRUE)
all <- sort(unique(c(pkgs, unlist(deps))))
all <- setdiff(all, c(rownames(installed.packages(priority = c("base", "recommended"))), "R"))
writeLines(paste0(all, "==", ap[all, "Version"]), file.path(Sys.getenv("WORK"), "packages.lock"))
`, ".install.R": `source(file.path(Sys.getenv("WORK"), ".repos.R"))
lock <- readLines(file.path(Sys.getenv("WORK"), "packages.lock"))
lock <- lock[nzchar(lock)]
name <- sub("==.*", "", lock)
version <- sub(".*==", "", lock)
lib <- file.path(Sys.getenv("DEPS"), "R")
dir.create(lib, recursive = TRUE, showWarnings = FALSE)
install.packages(name, lib = lib, dependencies = FALSE)
got <- vapply(name, function(n) as.character(packageVersion(n, lib.loc = lib)), "")
bad <- name[got != version]
if (length(bad)) stop("The repository now has other versions of ", paste(bad, collapse = ", "), "; resolve the dependencies again")
`},
		RunEnv: []string{"R_LIBS=/deps/R"},
	},
	"galaxy": {
		Lockfiles: []string{"requirements.lock.yml"},
		Resolve:   `. "$WORK/.galaxy.sh" && ansible-galaxy collection install -r "$WORK/requirements.yml" -p "$WORK/.resolve" "$@" >/dev/null && ansible-galaxy collection list -p "$WORK/.resolve" --format json > "$WORK/.list.json" && python3 "$WORK/.lock.py"`,
		Install:   `. "$WORK/.galaxy.sh" && ansible-galaxy collection install -r "$WORK/requirements.lock.yml" -p "$DEPS/ansible" --no-deps "$@"`,
		Helpers: map[string]string{".galaxy.sh": `set --
[ -z "$WMI_GALAXY_SERVER" ] || set -- --server "$WMI_GALAXY_SERVER"
[ -z "$WMI_GALAXY_TOKEN" ] || set -- "$@" --token "$WMI_GALAXY_TOKEN"
`, ".lock.py": `import json, os
work = os.environ["WORK"]
with open(os.path.join(work, ".list.json")) as f:
    listing = json.load(f)
pins = {}
for collections in listing.values():
    for name, info in collections.items():
        pins[name] = info["version"]
with open(os.path.join(work, "requirements.lock.yml"), "w") as f:
    f.write("collections:\n")
    for name in sorted(pins):
        f.write('  - name: %s\n    version: "%s"\n' % (name, pins[name]))
`},
		RunEnv: []string{"ANSIBLE_COLLECTIONS_PATH=/deps/ansible:/usr/share/ansible/collections"},
	},
}

// manifestFiles are the files resolving and installing start from, with
// the tools' environment for the registry.
func manifestFiles(m *Manifest, script string, reg *registryAccess) (map[string]string, []string) {
	files := map[string]string{}
	var env []string
	quote := func(s string) string {
		var b strings.Builder
		enc := json.NewEncoder(&b)
		enc.SetEscapeHTML(false)
		_ = enc.Encode(s)
		return strings.TrimSpace(b.String())
	}
	switch m.Installer {
	case "pip":
		var lines []string
		for _, d := range m.Deps {
			lines = append(lines, d.Name+d.Version)
		}
		files["requirements.in"] = strings.Join(lines, "\n") + "\n"
		if reg != nil {
			if reg.Exclusive {
				env = append(env, "PIP_INDEX_URL="+reg.withUserinfo())
			} else {
				env = append(env, "PIP_EXTRA_INDEX_URL="+reg.withUserinfo())
			}
		}
	case "npm", "bun":
		deps := map[string]string{}
		for _, d := range m.Deps {
			v := d.Version
			if v == "" {
				v = "*"
			}
			deps[d.Name] = v
		}
		b, _ := json.MarshalIndent(map[string]any{"name": "wmi-action", "private": true, "type": "module", "dependencies": deps}, "", "  ")
		files["package.json"] = string(b) + "\n"
		if reg != nil {
			files[".npmrc"] = npmrc(reg)
		}
	case "composer":
		require := map[string]string{}
		for _, d := range m.Deps {
			v := d.Version
			if v == "" {
				v = "*"
			}
			require[d.Name] = v
		}
		doc := map[string]any{"require": require, "minimum-stability": "stable", "prefer-stable": true, "config": map[string]any{"platform-check": false}}
		if reg != nil {
			repos := []any{map[string]string{"type": "composer", "url": reg.URL}}
			if reg.Exclusive {
				repos = append(repos, map[string]bool{"packagist.org": false})
			}
			doc["repositories"] = repos
			auth := map[string]any{}
			switch {
			case reg.User != "":
				auth["http-basic"] = map[string]any{reg.host(): map[string]string{"username": reg.User, "password": reg.Password}}
			case reg.Token != "":
				auth["bearer"] = map[string]string{reg.host(): reg.Token}
			}
			if len(auth) > 0 {
				b, _ := json.Marshal(auth)
				env = append(env, "COMPOSER_AUTH="+string(b))
			}
		}
		b, _ := json.MarshalIndent(doc, "", "  ")
		files["composer.json"] = string(b) + "\n"
	case "bundler":
		source := "https://rubygems.org"
		if reg != nil {
			source = reg.URL
			if cred := reg.userPass(); cred != "" {
				key := strings.ToUpper(strings.NewReplacer(".", "__", "-", "___").Replace(reg.host()))
				env = append(env, "BUNDLE_"+key+"="+cred)
			}
		}
		var b strings.Builder
		b.WriteString("source " + quote(source) + "\n\n")
		for _, d := range m.Deps {
			b.WriteString("gem " + quote(d.Name))
			for _, c := range strings.Split(d.Version, ",") {
				if c = strings.TrimSpace(c); c != "" {
					b.WriteString(", " + quote(c))
				}
			}
			b.WriteString("\n")
		}
		files["Gemfile"] = b.String()
	case "go":
		var b strings.Builder
		b.WriteString("module wmiaction\n\ngo 1.22\n")
		for _, d := range m.Deps {
			if d.Version != "" {
				b.WriteString("\nrequire " + d.Name + " " + d.Version + "\n")
			}
		}
		files["go.mod"] = b.String()
		files["main.go"] = script
		if reg != nil {
			proxy := reg.URL
			if !reg.Exclusive {
				proxy += ",https://proxy.golang.org,direct"
			}
			env = append(env, "GOPROXY="+proxy)
			if reg.Scope != "" {
				env = append(env, "GOPRIVATE="+reg.Scope, "GONOSUMDB="+reg.Scope)
			}
			if user, pass := reg.loginPassword(); pass != "" {
				files[".netrc"] = fmt.Sprintf("machine %s login %s password %s\n", reg.host(), user, pass)
				env = append(env, "NETRC=/work/.netrc")
			}
		}
	case "cargo":
		var b strings.Builder
		b.WriteString("[package]\nname = \"wmi-action\"\nversion = \"0.1.0\"\nedition = \"2021\"\n\n[[bin]]\nname = \"main\"\npath = \"main.rs\"\n\n[dependencies]\n")
		for _, d := range m.Deps {
			v := d.Version
			if v == "" {
				v = "*"
			}
			b.WriteString(d.Name + " = " + quote(v) + "\n")
		}
		files["Cargo.toml"] = b.String()
		files["main.rs"] = script
		files[".cargo/config.toml"] = cargoConfig(reg)
		if reg != nil {
			if _, pass := reg.loginPassword(); pass != "" {
				env = append(env, "CARGO_REGISTRIES_WMI_TOKEN="+pass)
			}
		}
	case "nuget":
		var lines []string
		for _, d := range m.Deps {
			lines = append(lines, d.Name+"@"+d.Version)
		}
		files["packages.txt"] = strings.Join(lines, "\n") + "\n"
		if reg != nil {
			files["nuget.config"] = nugetConfig(reg)
		}
	case "psresource":
		var lines []string
		for _, d := range m.Deps {
			lines = append(lines, strings.TrimSuffix(d.Name+"@"+d.Version, "@"))
		}
		files["modules.txt"] = strings.Join(lines, "\n") + "\n"
		if reg != nil {
			env = append(env, "WMI_PS_REPOSITORY="+reg.URL)
			if reg.Exclusive {
				env = append(env, "WMI_PS_EXCLUSIVE=1")
			}
			if user, pass := reg.loginPassword(); pass != "" {
				env = append(env, "WMI_PS_USER="+user, "WMI_PS_PASSWORD="+pass)
			}
		}
	case "cran":
		var lines []string
		for _, d := range m.Deps {
			lines = append(lines, d.Name)
		}
		files["packages.txt"] = strings.Join(lines, "\n") + "\n"
		if reg != nil {
			env = append(env, "WMI_CRAN_URL="+reg.withUserinfo())
			if reg.Exclusive {
				env = append(env, "WMI_CRAN_EXCLUSIVE=1")
			}
		}
	case "galaxy":
		var b strings.Builder
		b.WriteString("collections:\n")
		for _, d := range m.Deps {
			b.WriteString("  - name: " + d.Name + "\n")
			if d.Version != "" {
				b.WriteString("    version: " + quote(d.Version) + "\n")
			}
		}
		files["requirements.yml"] = b.String()
		if reg != nil {
			env = append(env, "WMI_GALAXY_SERVER="+reg.URL)
			if _, pass := reg.loginPassword(); pass != "" {
				env = append(env, "WMI_GALAXY_TOKEN="+pass)
			}
		}
	}
	return files, env
}

func (r *registryAccess) userPass() string {
	if r.User != "" {
		return r.User + ":" + r.Password
	}
	return r.Token
}

// loginPassword gives a login for tools that always want one; tokens use
// "token" as the login.
func (r *registryAccess) loginPassword() (string, string) {
	if r.User != "" {
		return r.User, r.Password
	}
	return "token", r.Token
}

func npmrc(reg *registryAccess) string {
	var b strings.Builder
	switch {
	case reg.Scope != "":
		b.WriteString(reg.Scope + ":registry=" + reg.URL + "\n")
	default:
		b.WriteString("registry=" + reg.URL + "\n")
	}
	u, err := url.Parse(reg.URL)
	if err == nil {
		prefix := "//" + u.Host + strings.TrimRight(u.Path, "/") + "/:"
		switch {
		case reg.Token != "":
			b.WriteString(prefix + "_authToken=" + reg.Token + "\n")
		case reg.User != "":
			b.WriteString(prefix + "_auth=" + base64.StdEncoding.EncodeToString([]byte(reg.User+":"+reg.Password)) + "\n")
		}
	}
	return b.String()
}

func cargoConfig(reg *registryAccess) string {
	if reg == nil {
		return "[net]\ngit-fetch-with-cli = false\n"
	}
	index := strings.TrimSuffix(reg.URL, "/") + "/"
	if !strings.HasPrefix(index, "sparse+") {
		index = "sparse+" + index
	}
	return fmt.Sprintf("[registries.wmi]\nindex = %q\n\n[source.crates-io]\nreplace-with = \"wmi\"\n\n[source.wmi]\nregistry = %q\n", index, index)
}

func nugetConfig(reg *registryAccess) string {
	esc := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;")
	var b strings.Builder
	b.WriteString("<?xml version=\"1.0\" encoding=\"utf-8\"?>\n<configuration>\n  <packageSources>\n")
	if reg.Exclusive {
		b.WriteString("    <clear />\n")
	}
	b.WriteString("    <add key=\"wmi\" value=\"" + esc.Replace(reg.URL) + "\" />\n  </packageSources>\n")
	if user, pass := reg.loginPassword(); pass != "" {
		b.WriteString("  <packageSourceCredentials>\n    <wmi>\n      <add key=\"Username\" value=\"" + esc.Replace(user) + "\" />\n      <add key=\"ClearTextPassword\" value=\"" + esc.Replace(pass) + "\" />\n    </wmi>\n  </packageSourceCredentials>\n")
	}
	b.WriteString("</configuration>\n")
	return b.String()
}

var (
	gemSpec     = regexp.MustCompile(`(?m)^    ([A-Za-z0-9_.-]+) \(([^)]+)\)$`)
	goRequire   = regexp.MustCompile(`(?m)^\s*(?:require\s+)?([a-z0-9][\w.~/-]*\.[\w.~/-]+)\s+(v[^\s]+)`)
	cargoPkg    = regexp.MustCompile(`(?m)^name = "([^"]+)"\nversion = "([^"]+)"`)
	bunPkg      = regexp.MustCompile(`\[\s*"(@?[^"@]+)@([^"]+)"`)
	galaxyEntry = regexp.MustCompile(`(?m)^  - name: (\S+)\n    version: "([^"]+)"`)
	pinLine     = regexp.MustCompile(`(?m)^([^=\s]+)==(\S+)$`)
)

// lockPackages lists the packages a lock pins.
func lockPackages(installer string, files map[string]string) []Dep {
	var out []Dep
	add := func(name, version string) {
		if name != "" && name != "wmi-action" && name != "wmiaction" {
			out = append(out, Dep{Name: name, Version: version})
		}
	}
	switch installer {
	case "pip", "psresource", "cran":
		for _, name := range []string{"requirements.lock", "modules.lock", "packages.lock"} {
			for _, m := range pinLine.FindAllStringSubmatch(strings.ReplaceAll(files[name], "\r", ""), -1) {
				add(m[1], m[2])
			}
		}
	case "npm":
		var lock struct {
			Packages map[string]struct{ Version string } `json:"packages"`
		}
		_ = json.Unmarshal([]byte(files["package-lock.json"]), &lock)
		for path, p := range lock.Packages {
			if i := strings.LastIndex(path, "node_modules/"); i >= 0 {
				add(path[i+len("node_modules/"):], p.Version)
			}
		}
	case "bun":
		for _, m := range bunPkg.FindAllStringSubmatch(files["bun.lock"], -1) {
			add(m[1], m[2])
		}
	case "composer":
		var lock struct {
			Packages []struct{ Name, Version string } `json:"packages"`
		}
		_ = json.Unmarshal([]byte(files["composer.lock"]), &lock)
		for _, p := range lock.Packages {
			add(p.Name, p.Version)
		}
	case "bundler":
		for _, m := range gemSpec.FindAllStringSubmatch(strings.ReplaceAll(files["Gemfile.lock"], "\r", ""), -1) {
			add(m[1], m[2])
		}
	case "go":
		for _, m := range goRequire.FindAllStringSubmatch(files["go.mod"], -1) {
			add(m[1], m[2])
		}
	case "cargo":
		for _, m := range cargoPkg.FindAllStringSubmatch(strings.ReplaceAll(files["Cargo.lock"], "\r", ""), -1) {
			add(m[1], m[2])
		}
	case "nuget":
		for name, d := range nugetResolved(files["packages.lock.json"], false) {
			add(name, d)
		}
	case "galaxy":
		for _, m := range galaxyEntry.FindAllStringSubmatch(strings.ReplaceAll(files["requirements.lock.yml"], "\r", ""), -1) {
			add(m[1], m[2])
		}
	case "deno":
		for name, v := range denoLocked(files["deno.lock"]) {
			add(name, v)
		}
	}
	// Map order varies; list packages alphabetically and once each.
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	dedup := out[:0]
	for i, d := range out {
		if i == 0 || d.Name != out[i-1].Name {
			dedup = append(dedup, d)
		}
	}
	return dedup
}

// nugetResolved reads a packages.lock.json: every package, or only the
// direct ones.
func nugetResolved(raw string, direct bool) map[string]string {
	var lock struct {
		Dependencies map[string]map[string]struct {
			Type     string `json:"type"`
			Resolved string `json:"resolved"`
		} `json:"dependencies"`
	}
	out := map[string]string{}
	_ = json.Unmarshal([]byte(raw), &lock)
	for _, framework := range lock.Dependencies {
		for name, d := range framework {
			if !direct || d.Type == "Direct" {
				out[name] = d.Resolved
			}
		}
	}
	return out
}

// denoLocked reads the npm and jsr packages a deno.lock pins.
func denoLocked(raw string) map[string]string {
	var lock struct {
		Specifiers map[string]string `json:"specifiers"`
	}
	out := map[string]string{}
	_ = json.Unmarshal([]byte(raw), &lock)
	for spec, version := range lock.Specifiers {
		_, name, ok := strings.Cut(spec, ":")
		if !ok {
			continue
		}
		if i := strings.LastIndex(name, "@"); i > 0 {
			name = name[:i]
		}
		if i := strings.Index(version, "_"); i > 0 {
			version = version[:i]
		}
		out[name] = version
	}
	return out
}

// pinCSharp rewrites a C# script's #:package directives to the versions the
// lock resolved.
func pinCSharp(script string, lock *Lock) string {
	pins := nugetResolved(lock.Files["packages.lock.json"], true)
	kept := csPackage.ReplaceAllString(script, "")
	var head []string
	for _, name := range sortedKeys(pins) {
		head = append(head, "#:package "+name+"@"+pins[name])
	}
	// Directives must come before code; a shebang stays first.
	if strings.HasPrefix(kept, "#!") {
		first, rest, _ := strings.Cut(kept, "\n")
		return first + "\n" + strings.Join(head, "\n") + "\n" + rest
	}
	return strings.Join(head, "\n") + "\n" + kept
}
