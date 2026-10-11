package actions

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"reflect"
	"strings"
	"testing"
)

func names(deps []Dep) string {
	var out []string
	for _, d := range deps {
		s := d.Name
		if d.Version != "" {
			s += "@" + d.Version
		}
		if d.From != "" && d.From != "script" {
			s += "(" + d.From + ")"
		}
		out = append(out, s)
	}
	return strings.Join(out, " ")
}

func TestInferImports(t *testing.T) {
	for _, c := range []struct{ runtime, script, want string }{
		{"python", "import os, json\nimport requests as r\nfrom yaml import safe_load\nfrom . import local\nimport numpy.linalg\nfrom PIL import Image\nimport helpers\n", "requests numpy PyYAML Pillow"},
		{"browser", "from playwright.sync_api import sync_playwright\nimport httpx\n", "httpx"},
		{"node", `import fs from "node:fs";
import path from "path";
import _ from "lodash";
import { z } from "zod/v4";
import type { X } from "@scope/pkg/sub";
const dayjs = require("dayjs");
const lazy = await import("chalk");
import "./helpers.ts";`, "lodash zod @scope/pkg dayjs chalk"},
		{"deno", `import { join } from "jsr:@std/path";
import _ from "npm:lodash@4.17.21";
import axios from "axios";
import x from "https://deno.land/x/mod.ts";`, "lodash axios"},
		{"ruby", "require 'json'\nrequire \"faraday\"\nrequire 'net/http'\nrequire 'net/ssh'\nrequire 'active_support/core_ext'\nrequire_relative 'helpers'\n", "faraday net-ssh activesupport"},
		{"go", "package main\n\nimport (\n\t\"fmt\"\n\tuuid \"github.com/google/uuid\"\n\t\"golang.org/x/text/language\"\n)\n", "github.com/google/uuid golang.org/x/text/language"},
		{"go", "package main\nimport \"github.com/fatih/color\"\n", "github.com/fatih/color"},
		{"rust", "use std::env;\nuse serde_json::json;\nextern crate rand;\nfn main() { let _ = regex::Regex::new(\"x\"); }\n", "serde_json rand"},
		{"csharp", "#:package Humanizer@2.14.1\n#:package Newtonsoft.Json\nConsole.WriteLine(1);\n", "Humanizer Newtonsoft.Json"},
		{"powershell", "#Requires -Modules Pester, @{ModuleName='PSScriptAnalyzer'; RequiredVersion='1.23.0'}\nImport-Module Microsoft.PowerShell.Utility\nImport-Module powershell-yaml\n", "PSScriptAnalyzer Pester powershell-yaml"},
		{"r", "library(jsonlite)\nsuppressMessages(require(\"httr\"))\nx <- dplyr::filter(df)\nlibrary(stats)\n", "jsonlite httr dplyr"},
		{"ansible", "- hosts: all\n  tasks:\n    - community.general.timezone:\n        name: UTC\n    - ansible.builtin.debug:\n        msg: hi\n    - ansible.posix.sysctl:\n        name: x\n", "community.general ansible.posix"},
		{"bash", "echo hi", ""},
	} {
		got := strings.Join(inferImports(c.runtime, c.script, []string{"helpers"}), " ")
		if got != c.want {
			t.Errorf("%s: got %q want %q", c.runtime, got, c.want)
		}
	}
}

func TestManifest(t *testing.T) {
	sets := []DependencySet{
		{Name: "base", Ecosystem: "python", Default: true, Content: "# shared pins\nrequests==2.32.3\nrich>=13\n"},
		{Name: "data", Ecosystem: "python", Content: "pandas==2.2.3\nnumpy<2.3\n"},
		{Name: "web", Ecosystem: "npm", Content: "lodash@4.17.21"},
	}
	// Without a block: the default set, plus imports pinned by it.
	m, err := manifestFor(depInput{Runtime: "python", Image: "python:3.13-slim", Script: "import requests\nimport httpx\n", Sets: sets})
	if err != nil || names(m.Deps) != "requests@==2.32.3(base) rich@>=13(base) httpx" || m.Installer != "pip" || m.Ecosystem != "python" {
		t.Fatalf("default set %+v %v", m, err)
	}
	// A block replaces inference and the default set; @sets expand.
	block := "# requirements:\n#   @data\n#   httpx[http2]==0.28.1\n#\nimport requests\n"
	m2, err := manifestFor(depInput{Runtime: "python", Image: "python:3.13-slim", Script: block, Sets: sets})
	if err != nil || names(m2.Deps) != "pandas@==2.2.3(data) numpy@<2.3(data) httpx[http2]@==0.28.1(declared)" {
		t.Fatalf("block %+v %v", m2, err)
	}
	// The key depends on the requirements and image, not on their order or
	// the rest of the script.
	m3, _ := manifestFor(depInput{Runtime: "python", Image: "python:3.13-slim", Script: "# requirements:\n# httpx[http2]==0.28.1\n# @data\nprint(1)\n", Sets: sets})
	m4, _ := manifestFor(depInput{Runtime: "python", Image: "python:3.12-slim", Script: block, Sets: sets})
	if m3.Key != m2.Key || m4.Key == m2.Key {
		t.Fatal("manifest keys")
	}
	// Registries take part in the key.
	m5, _ := manifestFor(depInput{Runtime: "python", Image: "python:3.13-slim", Script: block, Sets: sets, Registry: "https://pypi.example|"})
	if m5.Key == m2.Key {
		t.Fatal("registry not in the key")
	}
	if _, err = manifestFor(depInput{Runtime: "python", Script: "# requirements:\n# @nope\n", Sets: sets}); err == nil || !strings.Contains(err.Error(), "No python dependency set named nope") {
		t.Fatalf("unknown set: %v", err)
	}
	if _, err = manifestFor(depInput{Runtime: "python", Script: "# requirements:\n# not a $requirement\n"}); err == nil {
		t.Fatal("bad requirement accepted")
	}
	// Shared modules add their imports and are not packages themselves.
	m6, _ := manifestFor(depInput{Runtime: "node", Script: `import { slug } from "./helpers.ts"; import _ from "lodash";`, Shared: map[string]string{"helpers.ts": `import dayjs from "dayjs";`}, Sets: sets})
	if names(m6.Deps) != "lodash dayjs" {
		t.Fatalf("shared %s", names(m6.Deps))
	}
	// Codebase files are local modules.
	m7, _ := manifestFor(depInput{Runtime: "python", Script: "import mylib\nimport rich\n", Local: []string{"mylib"}})
	if names(m7.Deps) != "rich" {
		t.Fatalf("codebase %s", names(m7.Deps))
	}
	// C# and PowerShell versions next to the imports are kept.
	m8, _ := manifestFor(depInput{Runtime: "csharp", Script: "#:package Humanizer@2.14.1\n"})
	if names(m8.Deps) != "Humanizer@2.14.1" {
		t.Fatalf("csharp %s", names(m8.Deps))
	}
	if m9, err := manifestFor(depInput{Runtime: "bash", Script: "# requirements:\n# x\n"}); m9 != nil || err != nil {
		t.Fatal("bash has no ecosystem")
	}
	if m10, _ := manifestFor(depInput{Runtime: "python", Script: "import os\n"}); m10 != nil {
		t.Fatal("standard library needs nothing")
	}
	if _, err := ParseRequirement("cran", "jsonlite@1.8"); err == nil {
		t.Fatal("R takes no versions")
	}
	if d, err := ParseRequirement("npm", "@scope/pkg@^1.2.0"); err != nil || d.Name != "@scope/pkg" || d.Version != "^1.2.0" {
		t.Fatalf("scoped %+v %v", d, err)
	}
	if d, err := ParseRequirement("rubygems", "faraday ~> 2.12"); err != nil || d.Name != "faraday" || d.Version != "~> 2.12" {
		t.Fatalf("gem %+v %v", d, err)
	}
	if lines, ok := requirementsBlock("rust", "//! requirements:\n//! serde@1\nfn main() {}"); !ok || !reflect.DeepEqual(lines, []string{"serde@1"}) {
		t.Fatalf("rust block %v", lines)
	}
}

func TestManifestFiles(t *testing.T) {
	reg := &registryAccess{Registry: Registry{URL: "https://pkgs.example.com/api/npm/", Scope: "@acme"}, Token: "tok"}
	files, _ := manifestFiles(&Manifest{Installer: "npm", Deps: []Dep{{Name: "lodash"}, {Name: "@acme/lib", Version: "^2"}}}, "", reg)
	if !strings.Contains(files["package.json"], `"lodash": "*"`) || !strings.Contains(files["package.json"], `"@acme/lib": "^2"`) ||
		files[".npmrc"] != "@acme:registry=https://pkgs.example.com/api/npm/\n//pkgs.example.com/api/npm/:_authToken=tok\n" {
		t.Fatalf("npm %v", files)
	}
	_, env := manifestFiles(&Manifest{Installer: "pip", Deps: []Dep{{Name: "x", Version: "==1"}}}, "", &registryAccess{Registry: Registry{URL: "https://pypi.example.com/simple", Exclusive: true}, User: "ci", Password: "p@ss"})
	if !reflect.DeepEqual(env, []string{"PIP_INDEX_URL=https://ci:p%40ss@pypi.example.com/simple"}) {
		t.Fatalf("pip %v", env)
	}
	files, env = manifestFiles(&Manifest{Installer: "composer", Deps: []Dep{{Name: "guzzlehttp/guzzle", Version: "^7.9"}}}, "", &registryAccess{Registry: Registry{URL: "https://repo.example.com", Exclusive: true}, User: "u", Password: "p"})
	if !strings.Contains(files["composer.json"], `"packagist.org": false`) || !strings.Contains(env[0], `"http-basic":{"repo.example.com":{"password":"p","username":"u"}}`) {
		t.Fatalf("composer %v %v", files, env)
	}
	files, env = manifestFiles(&Manifest{Installer: "bundler", Deps: []Dep{{Name: "faraday", Version: "~> 2.12, >= 2.12.1"}}}, "", &registryAccess{Registry: Registry{URL: "https://gems.my-corp.example"}, Token: "t"})
	if files["Gemfile"] != "source \"https://gems.my-corp.example\"\n\ngem \"faraday\", \"~> 2.12\", \">= 2.12.1\"\n" || env[0] != "BUNDLE_GEMS__MY___CORP__EXAMPLE=t" {
		t.Fatalf("bundler %q %v", files["Gemfile"], env)
	}
	files, env = manifestFiles(&Manifest{Installer: "go", Deps: []Dep{{Name: "github.com/google/uuid", Version: "v1.6.0"}, {Name: "golang.org/x/text/language"}}}, "package main", &registryAccess{Registry: Registry{URL: "https://goproxy.example", Scope: "git.example/*"}, User: "u", Password: "p"})
	if !strings.Contains(files["go.mod"], "require github.com/google/uuid v1.6.0") || strings.Contains(files["go.mod"], "golang.org") || files[".netrc"] != "machine goproxy.example login u password p\n" ||
		!reflect.DeepEqual(env, []string{"GOPROXY=https://goproxy.example,https://proxy.golang.org,direct", "GOPRIVATE=git.example/*", "GONOSUMDB=git.example/*", "NETRC=/work/.netrc"}) {
		t.Fatalf("go %v %v", files, env)
	}
	files, _ = manifestFiles(&Manifest{Installer: "nuget", Deps: []Dep{{Name: "Humanizer", Version: "2.14.1"}}}, "", &registryAccess{Registry: Registry{URL: "https://nuget.example/v3/index.json", Exclusive: true}, Token: "t&k"})
	if !strings.Contains(files["nuget.config"], "<clear />") || !strings.Contains(files["nuget.config"], `value="t&amp;k"`) || files["packages.txt"] != "Humanizer@2.14.1\n" {
		t.Fatalf("nuget %v", files)
	}
	files, _ = manifestFiles(&Manifest{Installer: "cargo", Deps: []Dep{{Name: "serde_json", Version: "1"}}}, "fn main(){}", &registryAccess{Registry: Registry{URL: "https://cargo.example/index", Exclusive: true}})
	if !strings.Contains(files["Cargo.toml"], `serde_json = "1"`) || !strings.Contains(files[".cargo/config.toml"], `replace-with = "wmi"`) || files["main.rs"] != "fn main(){}" {
		t.Fatalf("cargo %v", files)
	}
}

func TestLockPackages(t *testing.T) {
	for _, c := range []struct {
		installer string
		files     map[string]string
		want      string
	}{
		{"pip", map[string]string{"requirements.lock": "certifi==2025.1.31\nrequests==2.32.3\n"}, "certifi@2025.1.31 requests@2.32.3"},
		{"npm", map[string]string{"package-lock.json": `{"packages":{"":{"name":"wmi-action"},"node_modules/lodash":{"version":"4.17.21"},"node_modules/a/node_modules/b":{"version":"1.0.0"}}}`}, "b@1.0.0 lodash@4.17.21"},
		{"bun", map[string]string{"bun.lock": `{"packages": {"lodash": ["lodash@4.17.21", "", {}, "sha512-x"], "@s/p": ["@s/p@1.2.3", "", {}, "x"]}}`}, "@s/p@1.2.3 lodash@4.17.21"},
		{"composer", map[string]string{"composer.lock": `{"packages":[{"name":"guzzlehttp/guzzle","version":"7.9.2"}]}`}, "guzzlehttp/guzzle@7.9.2"},
		{"bundler", map[string]string{"Gemfile.lock": "GEM\n  remote: https://rubygems.org/\n  specs:\n    faraday (2.12.2)\n      faraday-net_http (>= 2.0)\n    faraday-net_http (3.4.0)\n\nPLATFORMS\n"}, "faraday@2.12.2 faraday-net_http@3.4.0"},
		{"go", map[string]string{"go.mod": "module wmiaction\n\ngo 1.22\n\nrequire github.com/google/uuid v1.6.0\n\nrequire (\n\tgolang.org/x/text v0.21.0 // indirect\n)\n"}, "github.com/google/uuid@v1.6.0 golang.org/x/text@v0.21.0"},
		{"cargo", map[string]string{"Cargo.lock": "[[package]]\nname = \"itoa\"\nversion = \"1.0.14\"\n\n[[package]]\nname = \"wmi-action\"\nversion = \"0.1.0\"\n"}, "itoa@1.0.14"},
		{"nuget", map[string]string{"packages.lock.json": `{"version":1,"dependencies":{"net10.0":{"Humanizer":{"type":"Direct","resolved":"2.14.1"},"Humanizer.Core":{"type":"Transitive","resolved":"2.14.1"}}}}`}, "Humanizer@2.14.1 Humanizer.Core@2.14.1"},
		{"galaxy", map[string]string{"requirements.lock.yml": "collections:\n  - name: community.general\n    version: \"10.1.0\"\n"}, "community.general@10.1.0"},
		{"deno", map[string]string{"deno.lock": `{"version":"5","specifiers":{"npm:lodash@*":"4.17.21","jsr:@std/path@1":"1.0.8","npm:@types/x@1":"1.0.0_peer@2"}}`}, "@std/path@1.0.8 @types/x@1.0.0 lodash@4.17.21"},
	} {
		if got := names(lockPackages(c.installer, c.files)); got != c.want {
			t.Errorf("%s: got %q want %q", c.installer, got, c.want)
		}
	}
	l := &Lock{Files: map[string]string{"packages.lock.json": `{"dependencies":{"net10.0":{"Humanizer":{"type":"Direct","resolved":"2.14.1"},"Humanizer.Core":{"type":"Transitive","resolved":"2.14.1"}}}}`}}
	if got := pinCSharp("#!/usr/bin/env dotnet\n#:package Humanizer\nConsole.WriteLine(1);\n", l); got != "#!/usr/bin/env dotnet\n#:package Humanizer@2.14.1\n\nConsole.WriteLine(1);\n" {
		t.Fatalf("pinned %q", got)
	}
}

func tarGz(t *testing.T, entries map[string]string, link bool) []byte {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, name := range sortedKeys(entries) {
		tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(entries[name]))})
		tw.Write([]byte(entries[name]))
	}
	if link {
		tw.WriteHeader(&tar.Header{Name: "evil", Typeflag: tar.TypeSymlink, Linkname: "/etc/passwd"})
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

func TestCodebase(t *testing.T) {
	entries, err := readCodebase(tarGz(t, map[string]string{"./mylib/__init__.py": "x = 1", "util.py": "", "src/a.ts": "export {}"}, false))
	if err != nil || len(entries) != 3 || !reflect.DeepEqual(topLevel(entries), []string{"mylib", "src", "util"}) {
		t.Fatalf("%+v %v", entries, err)
	}
	for _, bad := range [][]byte{tarGz(t, map[string]string{"../escape": "x"}, false), tarGz(t, map[string]string{"/abs": "x"}, false), tarGz(t, map[string]string{"a": "x"}, true), []byte("not gzip")} {
		if _, err := readCodebase(bad); err == nil {
			t.Error("accepted an unsafe archive")
		}
	}
	archive, err := workArchive(map[string]string{"main.py": "wrapper", ".cargo/config.toml": "x"}, map[string]string{"node_modules": "/deps/node_modules"}, entries)
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(bytes.NewReader(archive))
	var got []string
	for {
		h, err := tr.Next()
		if err != nil {
			break
		}
		got = append(got, h.Name+map[byte]string{tar.TypeDir: "/d", tar.TypeSymlink: "->" + h.Linkname}[h.Typeflag])
	}
	want := "work//d work/mylib//d work/mylib/__init__.py work/src//d work/src/a.ts work/util.py work/.cargo//d work/.cargo/config.toml work/main.py work/node_modules->/deps/node_modules"
	if strings.Join(got, " ") != want {
		t.Fatalf("archive %v", got)
	}
}

func TestSharedReferences(t *testing.T) {
	for _, c := range []struct{ runtime, script, want string }{
		{"python", "import os, helpers\nfrom common import x\nimport main\n", "common os helpers"},
		{"node", `import { a } from "./helpers.ts"; const b = await import("./lib-two.ts"); import c from "./sub/x.ts";`, "helpers lib-two"},
		{"php", `<?php require_once __DIR__ . "/helpers.php"; include "util.php";`, "helpers util"},
		{"ruby", "require_relative 'helpers'\nrequire_relative \"./util.rb\"\n", "helpers util"},
		{"bash", "source ./helpers.sh\n. /work/util.sh && echo hi\n", "helpers util"},
		{"powershell", ". ./helpers.ps1\n. $PSScriptRoot/util.ps1\n", "helpers util"},
		{"r", "source(\"helpers.R\")\n", "helpers"},
		{"go", "package main", ""},
	} {
		if got := strings.Join(referencedModules(c.runtime, c.script), " "); got != c.want {
			t.Errorf("%s: got %q want %q", c.runtime, got, c.want)
		}
	}
}
