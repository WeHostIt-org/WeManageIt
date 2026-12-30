package actions

import (
	"errors"
	"regexp"
	"slices"
	"strings"

	"wemanageit/internal/sandbox"
)

// Runtime describes how an Action's script runs. Deno runs on Core; SQL
// runs on Core through database drivers; every other runtime starts a
// short-lived container from an image on a Docker server the Action names.
type Runtime struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	// Kind is deno, container, sql or ssh.
	Kind string `json:"kind"`
	// Image is the default image for container runtimes.
	Image string `json:"image,omitempty"`
	// File is the script's name under /work.
	File string `json:"file,omitempty"`
	// Command runs the script; the first element replaces the image's
	// entrypoint. Empty keeps the image's own (the container runtime).
	Command []string `json:"command,omitempty"`
	// Language is the editor's syntax highlighting.
	Language string `json:"language"`
	Template string `json:"template"`
	env      []string
}

// Dialects are the SQL databases an Action can query.
var Dialects = []string{"postgresql", "mysql", "mssql", "oracle", "bigquery", "snowflake"}

const apiNote = "WMI_API_URL and WMI_TOKEN call the WeManageIt API as you; WMI_ARGS (and /work/args.json) holds the arguments."

// Runtimes lists every runtime, Deno first.
var Runtimes = []Runtime{
	{ID: "deno", Label: "TypeScript (Deno, on Core)", Kind: "deno", Language: "typescript"},
	{ID: "bun", Label: "TypeScript (Bun)", Kind: "container", Image: "oven/bun:1-alpine", File: "main.ts", Command: []string{"bun", "run", "/work/main.ts"}, Language: "typescript", Template: `// ` + apiNote + `
const args = JSON.parse(process.env.WMI_ARGS ?? "{}");
const res = await fetch(process.env.WMI_API_URL + "/api/environments", {
  headers: { Authorization: "Bearer " + process.env.WMI_TOKEN },
});
console.log("Found", (await res.json()).length, "environments; target", args.target ?? "none");
`},
	{ID: "node", Label: "TypeScript (Node.js)", Kind: "container", Image: "node:24-alpine", File: "main.ts", Command: []string{"node", "/work/main.ts"}, Language: "typescript", Template: `// ` + apiNote + `
// Node.js runs TypeScript by removing its types.
const args = JSON.parse(process.env.WMI_ARGS ?? "{}");
const res = await fetch(process.env.WMI_API_URL + "/api/environments", {
  headers: { Authorization: "Bearer " + process.env.WMI_TOKEN },
});
console.log("Found", (await res.json()).length, "environments; target", args.target ?? "none");
`},
	{ID: "python", Label: "Python", Kind: "container", Image: "python:3.13-slim", File: "main.py", Command: []string{"python", "-u", "/work/main.py"}, Language: "python", Template: `# ` + apiNote + `
import json, os, urllib.request

args = json.loads(os.environ.get("WMI_ARGS", "{}"))
request = urllib.request.Request(
    os.environ["WMI_API_URL"] + "/api/environments",
    headers={"Authorization": "Bearer " + os.environ["WMI_TOKEN"]},
)
with urllib.request.urlopen(request) as response:
    print("Found", len(json.load(response)), "environments; target", args.get("target", "none"))
`},
	{ID: "go", Label: "Go", Kind: "container", Image: "golang:1.26-alpine", File: "main.go", Command: []string{"sh", "-c", "cd /work && go run main.go"}, Language: "go", env: []string{"GOCACHE=/tmp/go-build", "GOFLAGS=-buildvcs=false", "GOTOOLCHAIN=local", "CGO_ENABLED=0"}, Template: `// ` + apiNote + `
package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
)

func main() {
	var args map[string]any
	json.Unmarshal([]byte(os.Getenv("WMI_ARGS")), &args)
	req, _ := http.NewRequest("GET", os.Getenv("WMI_API_URL")+"/api/environments", nil)
	req.Header.Set("Authorization", "Bearer "+os.Getenv("WMI_TOKEN"))
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
	defer res.Body.Close()
	var environments []any
	json.NewDecoder(res.Body).Decode(&environments)
	fmt.Println("Found", len(environments), "environments; target", args["target"])
}
`},
	{ID: "rust", Label: "Rust", Kind: "container", Image: "rust:1-slim", File: "main.rs", Command: []string{"sh", "-c", "rustc -O -o /tmp/main /work/main.rs && exec /tmp/main"}, Language: "rust", Template: `// ` + apiNote + `
// The standard library only; crates arrive with dependency support.
fn main() {
    let args = std::env::var("WMI_ARGS").unwrap_or_default();
    println!("Arguments: {}", args);
}
`},
	{ID: "php", Label: "PHP", Kind: "container", Image: "php:8.4-cli-alpine", File: "main.php", Command: []string{"php", "/work/main.php"}, Language: "php", Template: `<?php
// ` + apiNote + `
$args = json_decode(getenv("WMI_ARGS") ?: "{}", true);
$context = stream_context_create(["http" => ["header" => "Authorization: Bearer " . getenv("WMI_TOKEN")]]);
$environments = json_decode(file_get_contents(getenv("WMI_API_URL") . "/api/environments", false, $context), true);
echo "Found " . count($environments) . " environments; target " . ($args["target"] ?? "none") . "\n";
`},
	{ID: "csharp", Label: "C# (.NET)", Kind: "container", Image: "mcr.microsoft.com/dotnet/sdk:10.0", File: "main.cs", Command: []string{"dotnet", "run", "/work/main.cs"}, Language: "csharp", env: []string{"DOTNET_CLI_HOME=/tmp", "DOTNET_NOLOGO=1", "DOTNET_CLI_TELEMETRY_OPTOUT=1", "DOTNET_SKIP_FIRST_TIME_EXPERIENCE=1"}, Template: `// ` + apiNote + `
using System.Net.Http.Headers;
using System.Text.Json;

var args = JsonDocument.Parse(Environment.GetEnvironmentVariable("WMI_ARGS") ?? "{}").RootElement;
using var http = new HttpClient();
http.DefaultRequestHeaders.Authorization = new AuthenticationHeaderValue("Bearer", Environment.GetEnvironmentVariable("WMI_TOKEN"));
var environments = JsonDocument.Parse(await http.GetStringAsync(Environment.GetEnvironmentVariable("WMI_API_URL") + "/api/environments")).RootElement;
Console.WriteLine($"Found {environments.GetArrayLength()} environments; arguments {args}");
`},
	{ID: "java", Label: "Java", Kind: "container", Image: "eclipse-temurin:25-jdk", File: "Main.java", Command: []string{"java", "/work/Main.java"}, Language: "java", Template: `// ` + apiNote + `
import java.net.URI;
import java.net.http.HttpClient;
import java.net.http.HttpRequest;
import java.net.http.HttpResponse;

public class Main {
    public static void main(String[] args) throws Exception {
        var request = HttpRequest.newBuilder(URI.create(System.getenv("WMI_API_URL") + "/api/environments"))
            .header("Authorization", "Bearer " + System.getenv("WMI_TOKEN")).build();
        var body = HttpClient.newHttpClient().send(request, HttpResponse.BodyHandlers.ofString()).body();
        System.out.println("Environments: " + body.length() + " bytes; arguments " + System.getenv("WMI_ARGS"));
    }
}
`},
	{ID: "ruby", Label: "Ruby", Kind: "container", Image: "ruby:3.4-alpine", File: "main.rb", Command: []string{"ruby", "/work/main.rb"}, Language: "ruby", Template: `# ` + apiNote + `
require "json"
require "net/http"

args = JSON.parse(ENV.fetch("WMI_ARGS", "{}"))
uri = URI(ENV["WMI_API_URL"] + "/api/environments")
request = Net::HTTP::Get.new(uri, "Authorization" => "Bearer #{ENV["WMI_TOKEN"]}")
response = Net::HTTP.start(uri.host, uri.port, use_ssl: uri.scheme == "https") { |http| http.request(request) }
puts "Found #{JSON.parse(response.body).length} environments; target #{args.fetch("target", "none")}"
`},
	{ID: "r", Label: "R", Kind: "container", Image: "rocker/r-ver:4", File: "main.R", Command: []string{"Rscript", "/work/main.R"}, Language: "r", Template: `# ` + apiNote + `
connection <- url(paste0(Sys.getenv("WMI_API_URL"), "/api/environments"),
                  headers = c(Authorization = paste("Bearer", Sys.getenv("WMI_TOKEN"))))
body <- paste(readLines(connection, warn = FALSE), collapse = "")
close(connection)
cat("Environments:", nchar(body), "bytes; arguments", Sys.getenv("WMI_ARGS"), "\n")
`},
	{ID: "bash", Label: "Bash", Kind: "container", Image: "bash:5", File: "main.sh", Command: []string{"bash", "/work/main.sh"}, Language: "shell", Template: `# ` + apiNote + `
set -euo pipefail
echo "Arguments: $WMI_ARGS"
wget -qO- --header "Authorization: Bearer $WMI_TOKEN" "$WMI_API_URL/api/environments" | head -c 200
echo
`},
	{ID: "powershell", Label: "PowerShell", Kind: "container", Image: "mcr.microsoft.com/powershell:7.5-ubuntu-noble", File: "main.ps1", Command: []string{"sh", "-c", "exec \"$(command -v pwsh || command -v pwsh-preview)\" -NoLogo -NonInteractive -File /work/main.ps1"}, Language: "powershell", env: []string{"POWERSHELL_TELEMETRY_OPTOUT=1"}, Template: `# ` + apiNote + `
$arguments = $env:WMI_ARGS | ConvertFrom-Json
$environments = Invoke-RestMethod -Uri "$env:WMI_API_URL/api/environments" -Headers @{ Authorization = "Bearer $env:WMI_TOKEN" }
Write-Output "Found $($environments.Count) environments; target $($arguments.target)"
`},
	{ID: "nushell", Label: "Nushell", Kind: "container", Image: "ghcr.io/nushell/nushell:0.116.1-alpine", File: "main.nu", Command: []string{"nu", "/work/main.nu"}, Language: "shell", Template: `# ` + apiNote + `
let args = ($env.WMI_ARGS | from json)
let environments = (http get --headers [Authorization $"Bearer ($env.WMI_TOKEN)"] $"($env.WMI_API_URL)/api/environments")
print $"Found ($environments | length) environments; arguments ($args | to json -r)"
`},
	{ID: "sh", Label: "POSIX Shell", Kind: "container", Image: "alpine:3.24@sha256:294b683cb724975bec92580e1e685676bd4b50bda910ddb8c51d4cabeaec77e6", File: "main.sh", Command: []string{"sh", "/work/main.sh"}, Language: "shell", Template: `# ` + apiNote + `
# POSIX sh (BusyBox ash on Alpine); inputs also arrive as $1, $2, …
set -eu
target="${1:-none}"
echo "Arguments: $WMI_ARGS; target $target"
wget -qO- --header "Authorization: Bearer $WMI_TOKEN" "$WMI_API_URL/api/environments" | head -c 200
echo
`},
	{ID: "perl", Label: "Perl", Kind: "container", Image: "perl:5.42-slim", File: "main.pl", Command: []string{"perl", "/work/main.pl"}, Language: "perl", Template: `# ` + apiNote + `
use strict;
use warnings;
use JSON::PP;
use HTTP::Tiny;

my $args = decode_json($ENV{WMI_ARGS} || "{}");
my $response = HTTP::Tiny->new->get("$ENV{WMI_API_URL}/api/environments",
    { headers => { Authorization => "Bearer $ENV{WMI_TOKEN}" } });
my $environments = $response->{success} ? decode_json($response->{content}) : [];
printf "Found %d environments; target %s\n", scalar @$environments, $args->{target} // "none";

# Write JSON to the file in WMI_RESULT to return a result.
open my $result, ">", $ENV{WMI_RESULT} || "/work/result.json" or die $!;
print $result encode_json({ environments => scalar @$environments });
close $result;
`},
	{ID: "lua", Label: "Lua", Kind: "container", Image: "nickblah/lua:5.4-alpine", File: "main.lua", Command: []string{"lua", "/work/main.lua"}, Language: "lua", Template: `-- ` + apiNote + `
-- Lua 5.4 with its standard library only: WMI_ARGS is JSON text.
local args = os.getenv("WMI_ARGS") or "{}"
print("Arguments: " .. args)
-- Write JSON to the file in WMI_RESULT to return a result.
local result = io.open(os.getenv("WMI_RESULT") or "/work/result.json", "w")
result:write('{"ok": true}')
result:close()
`},
	{ID: "ssh", Label: "Shell over SSH", Kind: "ssh", Language: "shell", Template: `# Runs with bash on the host in the SSH secret. WMI_ARGS holds the
# arguments as JSON; print "WMI_RESULT <json>" last to return a result.
echo "Running on $(hostname) as $(whoami)"
uptime
echo 'WMI_RESULT {"ok": true}'
`},
	{ID: "sql", Label: "SQL (on Core)", Kind: "sql", Language: "sql", Template: `-- Runs against the database in the connection's shared secret.
-- Arguments: {"params": [...]} binds positional parameters.
SELECT 1 AS answer;
`},
	{ID: "duckdb", Label: "DuckDB SQL", Kind: "container", Image: "duckdb/duckdb:1.5.6", File: "main.sql", Command: []string{"/duckdb", "-box", "-f", "/work/main.sql"}, Language: "sql", env: []string{"HOME=/tmp"}, Template: `-- Analytical SQL in an in-memory DuckDB; read files and URLs directly.
SELECT 42 AS answer, current_date AS today;
`},
	{ID: "ansible", Label: "Ansible playbook", Kind: "container", Image: "alpine/ansible:2.21.0", File: "playbook.yml", Command: []string{"ansible-playbook", "-i", "/work/inventory", "/work/playbook.yml", "-e", "@/work/args.json"}, Language: "yaml", env: []string{"ANSIBLE_HOST_KEY_CHECKING=False", "ANSIBLE_NOCOLOR=1", "ANSIBLE_LOCAL_TEMP=/tmp/ansible"}, Template: `# Arguments are extra variables; the inventory is set below the editor.
- hosts: all
  gather_facts: false
  tasks:
    - name: Show the target
      ansible.builtin.debug:
        msg: "Target {{ target | default('none') }}"
`},
	{ID: "browser", Label: "Browser automation (Chromium, Python Playwright)", Kind: "container", Image: "mcr.microsoft.com/playwright/python:v1.63.0-noble", File: "main.py", Command: []string{"python", "-u", "/work/main.py"}, Language: "python", Template: `# Chromium with Playwright. ` + apiNote + `
import json, os
from playwright.sync_api import sync_playwright

args = json.loads(os.environ.get("WMI_ARGS", "{}"))
with sync_playwright() as p:
    browser = p.chromium.launch()
    page = browser.new_page()
    page.goto(args.get("url", "https://example.com"))
    print("Title:", page.title())
    browser.close()
`},
	{ID: "container", Label: "Container image", Kind: "container", File: "script", Language: "shell", Template: `# Saved as /work/script. Choose an image and a command below, for example
# sh /work/script; with no command the image's own command runs.
echo "Arguments: $WMI_ARGS"
`},
}

// RuntimeByID finds a runtime.
func RuntimeByID(id string) (Runtime, bool) {
	i := slices.IndexFunc(Runtimes, func(r Runtime) bool { return r.ID == id })
	if i < 0 {
		return Runtime{}, false
	}
	return Runtimes[i], true
}

// Placements say where a script runs (Settings.Placement).
const (
	// PlacementCore runs it from WeManageIt itself with no Server: Deno, SQL
	// and SSH on Core; container runtimes on the bundled runner (or a tagged
	// worker), else on the Default Docker Server for Container Runtimes.
	PlacementCore = "core"
	// PlacementContainer runs it in a short-lived container on the Docker
	// server in EnvironmentID.
	PlacementContainer = "container"
	// PlacementHost runs it on each target Server itself through the agent
	// (Host Scripts, hostrun.go); host-capable runtimes only.
	PlacementHost = "host"
)

// RunnerTag is the reserved worker tag of the bundled runner (the
// wmi-runner service in compose.yaml), which runs container runtimes'
// interpreters in a process sandbox for scripts placed on WeManageIt.
const RunnerTag = "wmi-runner"

// Where is the placement a script runs with. Settings saved before
// placements existed keep their behaviour: a Docker server means a
// container on it; otherwise (a worker tag, or Deno, SQL and SSH) it runs
// from WeManageIt. Only container runtimes have a choice.
func (s Settings) Where(rt Runtime) string {
	if rt.Kind != "container" {
		return PlacementCore
	}
	switch s.Placement {
	case PlacementCore, PlacementContainer, PlacementHost:
		return s.Placement
	}
	if s.EnvironmentID != "" {
		return PlacementContainer
	}
	return PlacementCore
}

// needsContainer reports runtimes that only run in a real container: any
// image, and the browser with its Chromium. Placed on WeManageIt, they run
// on the Default Docker Server for Container Runtimes.
func needsContainer(rt Runtime) bool {
	return rt.ID == "container" || rt.ID == "browser"
}

// Route is where one run goes: a worker tag (the runner's, or the
// Action's own) or, on Core, the Docker server its container starts on.
type Route struct {
	Tag           string
	EnvironmentID string
	// Runner is true when the bundled runner takes the run.
	Runner bool
}

// errHostPlacement refuses to route a script placed on Server hosts to a
// worker or a container: it runs as a host run (hostrun.go) instead.
var errHostPlacement = errors.New("This script runs on Server hosts through their agents, not in a container")

// noRunnerError explains why a script placed on WeManageIt has nowhere to
// run, and what fixes it.
func noRunnerError(rt Runtime) error {
	why := "No runner offers " + rt.Label
	if needsContainer(rt) {
		why = rt.Label + " needs a real container"
	}
	return errors.New(why + ", and no Default Docker Server for Container Runtimes is set. " +
		"Start the wmi-runner service from compose.yaml, set a Default Docker Server for Container Runtimes in Script Isolation (Instance Defaults and Requirement… in a Script's Settings), " +
		"or choose Container on a Server in this Script's Settings")
}

// chooseRoute decides where a run goes: runner says whether a live bundled
// runner offers the runtime, fallback is the Default Docker Server for
// Container Runtimes ("" when none).
func chooseRoute(rt Runtime, s Settings, runner bool, fallback string) (Route, error) {
	if rt.Kind != "container" {
		return Route{Tag: s.Tag}, nil
	}
	switch s.Where(rt) {
	case PlacementHost:
		return Route{}, errHostPlacement
	case PlacementContainer:
		return Route{Tag: s.Tag, EnvironmentID: s.EnvironmentID}, nil
	}
	switch {
	case s.Tag != "":
		return Route{Tag: s.Tag}, nil
	case runner && !needsContainer(rt) && (s.Sandbox == nil || s.Sandbox.Mode != "container"):
		// The runner runs process sandboxes; a container sandbox needs a
		// Docker server.
		return Route{Tag: RunnerTag, Runner: true}, nil
	case fallback != "":
		return Route{EnvironmentID: fallback}, nil
	}
	return Route{}, noRunnerError(rt)
}

// Settings configure how a runtime runs an Action.
type Settings struct {
	// Placement is core, container or host (see Where); empty is decided
	// from the other settings, as before placements existed.
	Placement string `json:"placement,omitempty"`
	// EnvironmentID is the Docker server container runtimes run on.
	EnvironmentID string `json:"environmentId,omitempty"`
	// Image overrides the runtime's image; the container runtime needs one.
	Image string `json:"image,omitempty"`
	// Command runs in the container runtime with sh -c; empty keeps the
	// image's own command.
	Command string `json:"command,omitempty"`
	// Env binds environment variables to Shared configuration values.
	Env map[string]string `json:"env,omitempty"`
	// Inventory is the Ansible inventory (INI).
	Inventory string `json:"inventory,omitempty"`
	// Connection names the Shared configuration secret SQL connects with.
	Connection string `json:"connection,omitempty"`
	// Dialect is the SQL database.
	Dialect string `json:"dialect,omitempty"`
	// Tag routes runs to workers with this tag (GPU, high memory, …); empty
	// runs on Core.
	Tag string `json:"tag,omitempty"`
	// Priority orders pending runs: higher first, -100 to 100.
	Priority int `json:"priority,omitempty"`
	// DebounceSeconds lets a newer run replace a pending one, and wait
	// this long before it starts.
	DebounceSeconds int `json:"debounceSeconds,omitempty"`
	// SSH names the Shared configuration secret the ssh runtime connects
	// with (user@host:port, then a private key or password).
	SSH string `json:"ssh,omitempty"`
	// Sandbox isolates the run; nil uses the default isolation.
	Sandbox *sandbox.Profile `json:"sandbox,omitempty"`
	// Volumes are named folders of the workspace's storage that persist
	// between runs: copied into the run's directory before it starts and
	// saved back after it succeeds (Deno on Core). In a container they are
	// the Agent Library's volumes.
	Volumes []Volume `json:"volumes,omitempty"`
	// Template is the Agent Library's sandbox template the run gets as it
	// is when the run starts: a container on its server, with its image,
	// limits and network. It takes the place of Sandbox and EnvironmentID.
	Template string `json:"sandboxTemplate,omitempty"`
	// Artifacts copies the run's files to storage when it ends.
	Artifacts *Artifacts `json:"artifacts,omitempty"`
	// Host are the settings of a script placed on Server hosts.
	Host *HostSettings `json:"host,omitempty"`
}

// Volume mounts a named volume at a folder of the run's directory.
type Volume struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

// volumeName is a volume's name and folder.
var volumeName = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]{0,63}$`)

// checkVolumes validates an Action's volumes.
func (s Settings) checkVolumes() error {
	if len(s.Volumes) > 4 {
		return errors.New("Mount at most 4 volumes")
	}
	paths := map[string]bool{}
	for _, v := range s.Volumes {
		if !volumeName.MatchString(v.Name) || !volumeName.MatchString(v.Path) {
			return errors.New("Volume names and folders are lower case letters, digits, dots, dashes and underscores")
		}
		if paths[v.Path] || v.Path == "node_modules" {
			return errors.New("Mount each volume at its own folder")
		}
		paths[v.Path] = true
	}
	return nil
}

func (s *Settings) normalize() {
	s.EnvironmentID, s.Image, s.Command = strings.TrimSpace(s.EnvironmentID), strings.TrimSpace(s.Image), strings.TrimSpace(s.Command)
	s.Connection, s.Dialect = strings.TrimSpace(s.Connection), strings.TrimSpace(s.Dialect)
	s.Tag, s.SSH = strings.TrimSpace(s.Tag), strings.TrimSpace(s.SSH)
	s.Placement, s.Template = strings.TrimSpace(s.Placement), strings.TrimSpace(s.Template)
}

// checkControls validates the routing settings every runtime shares.
func (s Settings) checkControls() error {
	switch {
	case len(s.Tag) > 50 || strings.ContainsAny(s.Tag, " ,"):
		return errors.New("Use a worker tag of up to 50 characters without spaces or commas")
	case s.Priority < -100 || s.Priority > 100:
		return errors.New("Priority is -100 to 100")
	case s.DebounceSeconds < 0 || s.DebounceSeconds > 3600:
		return errors.New("Debounce for 0 to 3600 seconds")
	}
	return nil
}
