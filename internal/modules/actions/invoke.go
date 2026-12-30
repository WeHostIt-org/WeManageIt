package actions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
	"wemanageit/internal/sandbox"
	"wemanageit/internal/sharedvalues"
)

// maxResult bounds a stored run result.
const maxResult = 1 << 20

// Wrappers call a script's main function with its inputs, in the order of
// its parameters, and save what it returns as the run's result. Without a
// main function the script runs as it is and may write its own result to
// WMI_RESULT.
const (
	denoWrapper = `import "./wmi.js";
const action = await import("./action.ts");
if (Deno.env.get("WMI_MAIN") === "1") {
  const main = action.main ?? action.default;
  // The wmi runtime has read WMI_ARGS into args and removed it.
  const input = globalThis.args ?? {};
  const order = JSON.parse(Deno.env.get("WMI_ORDER") ?? "[]");
  const result = await main(...order.map((k) => input[k]));
  if (result !== undefined) await Deno.writeTextFile("result.json", JSON.stringify(result));
}
`
	nodeWrapper = `import * as action from "./action.ts";
if (process.env.WMI_MAIN === "1") {
  const main = (action as any).main ?? (action as any).default;
  const input = JSON.parse(process.env.WMI_ARGS ?? "{}");
  const order: string[] = JSON.parse(process.env.WMI_ORDER ?? "[]");
  const result = await main(...order.map((k) => input[k]));
  if (result !== undefined) {
    const fs = await import("node:fs");
    fs.writeFileSync("/work/result.json", JSON.stringify(result));
  }
}
`
	pythonWrapper = `import json, os, runpy

if os.environ.get("WMI_MAIN") == "1":
    namespace = runpy.run_path("/work/action.py", run_name="wmi_action")
    inputs = json.loads(os.environ.get("WMI_ARGS", "{}"))
    order = json.loads(os.environ.get("WMI_ORDER", "[]"))
    result = namespace["main"](**{k: inputs[k] for k in order if k in inputs})
    if result is not None:
        with open("/work/result.json", "w") as f:
            json.dump(result, f, default=str)
else:
    runpy.run_path("/work/action.py", run_name="__main__")
`
	phpWrapper = `<?php
if (is_file("/deps/vendor/autoload.php")) require "/deps/vendor/autoload.php";
require "/work/action.php";
if (getenv("WMI_MAIN") === "1") {
    $inputs = json_decode(getenv("WMI_ARGS") ?: "{}", true);
    $order = json_decode(getenv("WMI_ORDER") ?: "[]", true);
    $result = main(...array_map(fn($k) => $inputs[$k] ?? null, $order));
    if ($result !== null) file_put_contents("/work/result.json", json_encode($result));
}
`
	rubyWrapper = `require "json"
load "/work/action.rb"
if ENV["WMI_MAIN"] == "1"
  inputs = JSON.parse(ENV.fetch("WMI_ARGS", "{}"))
  order = JSON.parse(ENV.fetch("WMI_ORDER", "[]"))
  result = main(*order.map { |k| inputs[k] })
  File.write("/work/result.json", JSON.generate(result)) unless result.nil?
end
`
	powershellWrapper = `$inputs = if ($env:WMI_ARGS) { $env:WMI_ARGS | ConvertFrom-Json -AsHashtable } else { @{} }
$order = if ($env:WMI_ORDER) { $env:WMI_ORDER | ConvertFrom-Json } else { @() }
$bound = @{}
foreach ($k in $order) { if ($inputs.ContainsKey($k) -and $null -ne $inputs[$k]) { $bound[$k] = $inputs[$k] } }
& /work/main.ps1 @bound
`
)

// positional renders inputs as command-line arguments, in order; trailing
// missing ones are left out.
func positional(order []string, inputs map[string]any) []string {
	out := []string{}
	for _, k := range order {
		switch v := inputs[k].(type) {
		case nil:
			out = append(out, "")
		case string:
			out = append(out, v)
		case float64:
			out = append(out, fmt.Sprint(v))
		default:
			b, _ := json.Marshal(v)
			out = append(out, string(b))
		}
	}
	for len(out) > 0 && out[len(out)-1] == "" {
		out = out[:len(out)-1]
	}
	return out
}

// entry lays out a container run: the files under /work and the command.
func entry(rt Runtime, p payload) (map[string]string, []string) {
	files := map[string]string{}
	command := append([]string(nil), rt.Command...)
	var order []string
	if p.Schema != nil && p.Schema.Main {
		order = p.Schema.Order
	}
	switch rt.ID {
	case "bun", "node":
		files["action.ts"], files["main.ts"] = p.Script, nodeWrapper
	case "python", "browser":
		files["action.py"], files["main.py"] = p.Script, pythonWrapper
	case "php":
		files["action.php"], files["main.php"] = p.Script, phpWrapper
	case "ruby":
		files["action.rb"], files["main.rb"] = p.Script, rubyWrapper
	case "powershell":
		files["main.ps1"], files["wrapper.ps1"] = p.Script, powershellWrapper
		command = []string{"sh", "-c", `exec "$(command -v pwsh || command -v pwsh-preview)" -NoLogo -NonInteractive -File /work/wrapper.ps1`}
	case "bash", "sh", "nushell":
		files[rt.File] = p.Script
		command = append(command, positional(order, p.Arguments)...)
	default:
		files[rt.File] = p.Script
	}
	for name, body := range p.Shared {
		files[name] = body
	}
	if p.Workflow != nil {
		for name, body := range workflowFiles(rt.ID, p.Workflow) {
			files[name] = body
		}
	}
	return files, command
}

// runEnv is the environment every run gets.
func runEnv(p payload, apiURL, token string) []string {
	args, _ := json.Marshal(p.Arguments)
	order := []string{}
	main := "0"
	if p.Schema != nil && p.Schema.Main {
		main = "1"
		// A main without parameters still gets a list.
		order = append(order, p.Schema.Order...)
	}
	o, _ := json.Marshal(order)
	return []string{"WMI_API_URL=" + apiURL, "WMI_TOKEN=" + token, "WMI_ARGS=" + string(args), "WMI_ORDER=" + string(o), "WMI_MAIN=" + main, "WMI_WORKSPACE_ID=" + p.Workspace}
}

// containerEnv is runEnv plus a workflow's variables, for containers.
func containerEnv(p payload, apiURL, token string) []string {
	env := runEnv(p, apiURL, token)
	if a := p.Settings.Artifacts; a != nil {
		env = append(env, "WMI_ARTIFACTS=/work/"+a.folder())
	}
	if p.Workflow != nil {
		env = append(env, workflowEnv(p.Workflow, "/work")...)
	}
	return env
}

// inputs resolves secret inputs to their values for this run only; the
// stored run keeps the names.
func (m *Module) inputs(ctx context.Context, p payload) (map[string]any, error) {
	out := map[string]any{}
	for k, v := range p.Arguments {
		out[k] = v
	}
	if p.Schema == nil {
		return out, nil
	}
	bindings := map[string]string{}
	for _, name := range p.Schema.Secrets() {
		if ref, ok := out[name].(string); ok && ref != "" {
			bindings["V_"+strings.ToUpper(strings.ReplaceAll(name, "-", "_"))] = ref
		}
	}
	if len(bindings) > 0 {
		if err := m.secretInputsAllowed(ctx, p, bindings); err != nil {
			return nil, err
		}
		values, err := m.shared(ctx, p.Job, bindings)
		if err != nil {
			return nil, err
		}
		for _, name := range p.Schema.Secrets() {
			if v, ok := values["V_"+strings.ToUpper(strings.ReplaceAll(name, "-", "_"))]; ok {
				out[name] = v
			}
		}
	}
	return m.resources(ctx, p, out)
}

// resources resolves the connection resources an Action's arguments name
// ($res:name strings, and inputs that pick a resource), as the run's user,
// for this run only; the stored run keeps the references.
func (m *Module) resources(ctx context.Context, p payload, args map[string]any) (map[string]any, error) {
	if m.Resources == nil {
		return args, nil
	}
	var picked []string
	if p.Schema != nil {
		picked = p.Schema.ResourcePickers()
	}
	return m.Resources(ctx, m.runWorkspace(ctx, p), p.UserID, p.Job, args, picked)
}

// runWorkspace is the workspace a run is in: a preview names its own.
func (m *Module) runWorkspace(ctx context.Context, p payload) string {
	if p.InWorkspace != "" {
		return p.InWorkspace
	}
	return m.WorkspaceOf(ctx, p.ActionID)
}

// WorkspaceOf is the workspace of an Action, or of the Flow or app an
// inline script belongs to; the default workspace otherwise.
func (m *Module) WorkspaceOf(ctx context.Context, owner string) string {
	var workspace string
	if m.DB.QueryRow(ctx, `SELECT workspace_id::text FROM actions WHERE id::text=$1
 UNION ALL SELECT workspace_id::text FROM flows WHERE id::text=$1
 UNION ALL SELECT workspace_id::text FROM apps WHERE id::text=$1 LIMIT 1`, owner).Scan(&workspace) != nil {
		return workspaces.DefaultID
	}
	return workspace
}

// shared resolves Shared configuration bindings for a run and hides their
// values in its output.
func (m *Module) shared(ctx context.Context, job string, bindings map[string]string) (map[string]string, error) {
	values, err := sharedvalues.Resolve(ctx, m.DB, m.Vault, bindings)
	if err != nil {
		return nil, err
	}
	if m.Jobs != nil {
		for _, v := range values {
			m.Jobs.Mask(ctx, job, SecretParts(v)...)
		}
	}
	return values, nil
}

// SecretParts are the pieces of a secret worth hiding on their own: the
// value, as it is and without the space around it, which is how a
// connection is used, and the password of a connection URL.
func SecretParts(v string) []string {
	out := []string{v}
	if t := strings.TrimSpace(v); t != v && t != "" {
		out = append(out, t)
	}
	if u, err := url.Parse(strings.TrimSpace(v)); err == nil && u.User != nil {
		if pw, ok := u.User.Password(); ok {
			out = append(out, pw, url.QueryEscape(pw))
		}
	}
	return out
}

// saveResult stores what a run returned, when it is JSON of a usable size.
func (m *Module) saveResult(ctx context.Context, p payload, raw []byte, out io.Writer) {
	raw = []byte(strings.TrimSpace(string(raw)))
	if len(raw) == 0 {
		return
	}
	if len(raw) > maxResult {
		fmt.Fprintf(out, "The result is %d bytes; results over 1 MiB are not kept.\n", len(raw))
		return
	}
	if !json.Valid(raw) {
		fmt.Fprintln(out, "The result is not valid JSON and was not kept.")
		return
	}
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if m.Jobs != nil && sharedvalues.Guarded(cleanup, p.Job) {
		// People read results, so one cannot carry a secret that needs a
		// second administrator.
		raw = []byte(m.Jobs.MaskText(cleanup, p.Job, string(raw)))
	}
	_, _ = m.DB.Exec(cleanup, `UPDATE action_results SET result=$2::json WHERE job_id::text=$1`, p.Job, string(raw))
}

// execute runs one Action: Deno and SQL on Core, other runtimes in a
// container. Its main function's return value, or the file at
// WMI_RESULT, becomes the run's result.
func (m *Module) execute(ctx context.Context, raw json.RawMessage, out io.Writer) error {
	var p payload
	if err := json.Unmarshal(raw, &p); err != nil {
		return errors.New("Invalid Action payload")
	}
	p.Job = jobs.Current(ctx)
	p.Workspace = m.runWorkspace(ctx, p)
	if p.UserID == "" {
		// Procedure steps run as the Procedure's actor.
		_ = m.DB.QueryRow(ctx, `SELECT actor_id::text FROM jobs WHERE id::text=$1`, p.Job).Scan(&p.UserID)
	}
	if err := m.applyTemplate(ctx, &p, out); err != nil {
		return err
	}
	if p.TimeoutSeconds > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(p.TimeoutSeconds)*time.Second)
		defer cancel()
		fmt.Fprintf(out, "Step timeout: %d seconds.\n", p.TimeoutSeconds)
	}
	rt, ok := RuntimeByID(p.Runtime)
	if p.Runtime == "" {
		rt, ok = Runtimes[0], true
	}
	if !ok {
		return errors.New("Unknown Action runtime " + p.Runtime)
	}
	if onHosts(p.Runtime, p.Settings) {
		// A Procedure step or Flow node: a host run it waits for.
		return m.runHostStep(ctx, p, out)
	}
	_, _ = m.DB.Exec(ctx, `INSERT INTO action_results(job_id,action_id,test,version) VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING`, p.Job, p.ActionID, p.Test, p.Version)
	if p.Test {
		fmt.Fprintln(out, "Test run of the draft.")
	}
	ctx, err := m.begin(ctx, p)
	if err != nil {
		return err
	}
	inputs, err := m.inputs(ctx, p)
	if err != nil {
		return err
	}
	p.Arguments = inputs
	prof, allowRun, err := m.isolation(ctx, p.Settings, rt, p.Job)
	if err != nil {
		return err
	}
	if prof.Active() {
		fmt.Fprintln(out, prof.Describe())
	}
	// A container sandbox runs a Deno Action in a container instead.
	if rt.Kind == "deno" && prof.Mode == "container" {
		if p.Manifest != nil {
			return errors.New("Locked Deno dependencies install on Core; use a process sandbox for this Action")
		}
		rt = Runtime{ID: "deno", Label: "TypeScript (Deno, in a container sandbox)", Kind: "container", Image: denoImage, Language: "typescript"}
	}
	switch rt.Kind {
	case "ssh":
		result, err := m.runSSH(ctx, p, out)
		m.saveResult(ctx, p, result, out)
		return err
	case "sql":
		result, err := m.runSQL(ctx, p, out)
		m.saveResult(ctx, p, result, out)
		return err
	case "container":
		// Placed on WeManageIt and run on Core: the default Docker server
		// takes it, or the run says what to set up.
		if p.Settings.EnvironmentID == "" && rt.ID != "deno" {
			r, err := chooseRoute(rt, Settings{Placement: p.Settings.Where(rt), Sandbox: p.Settings.Sandbox}, false, m.defaultServer(ctx))
			if err != nil && hasDependencies(p.Manifest) {
				err = errDependenciesNeedServer
			}
			if err != nil {
				return err
			}
			if err = m.defaultServerAllowed(ctx, p.Job, p.UserID, r.EnvironmentID); err != nil {
				return err
			}
			p.Settings.EnvironmentID = r.EnvironmentID
			fmt.Fprintln(out, "No runner took this run; it runs on the Default Docker Server for Container Runtimes.")
		}
		token, done, err := m.credentials(ctx, p)
		if err != nil {
			return err
		}
		defer done()
		if err = m.duckdb(ctx, &p, token, "/work"); err != nil {
			return err
		}
		env, err := m.shared(ctx, p.Job, p.Settings.Env)
		if err != nil {
			return err
		}
		vars := append(containerEnv(p, m.PublicURL(ctx), token), "WMI_RESULT=/work/result.json")
		for k, v := range env {
			vars = append(vars, k+"="+v)
		}
		fmt.Fprintf(out, "Running Action %q with %s\n", p.Name, rt.Label)
		result, err := m.runContainer(ctx, rt, p, vars, prof, out)
		m.saveResult(ctx, p, result, out)
		return err
	}
	return m.runDeno(ctx, p, prof, allowRun, out)
}

// runDeno runs a TypeScript Action on Core with Deno; allowRun lets an
// unsandboxed run start subprocesses.
func (m *Module) runDeno(ctx context.Context, p payload, prof sandbox.Profile, allowRun bool, out io.Writer) error {
	if prof.Mode == "process" {
		if err := sandbox.Available(); err != nil {
			return err
		}
	}
	deno, err := exec.LookPath(m.Deno)
	if err != nil {
		return errors.New("Deno is not installed on Core. Install Deno 2 or set DENO_BIN.")
	}
	if deno, err = filepath.Abs(deno); err != nil {
		return err
	}
	dir, err := os.MkdirTemp("", "wmi-action-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	if p.Codebase != "" {
		entries, err := m.openCodebase(p.Codebase)
		if err != nil {
			return err
		}
		if err = writeCodebase(dir, entries); err != nil {
			return err
		}
	}
	_, runtime := m.Client()
	files := map[string]string{"wmi.js": runtime, "action.ts": p.Script, "main.ts": denoWrapper}
	for name, body := range p.Shared {
		files[name] = body
	}
	if p.Workflow != nil {
		for name, body := range workflowFiles("deno", p.Workflow) {
			files[name] = body
		}
		files["main.ts"] = denoWorkflowWrapper
	}
	for name, content := range files {
		if err = os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); err != nil {
			return err
		}
	}
	if err = os.MkdirAll(m.DenoDir, 0700); err != nil {
		return err
	}
	saveVolumes, err := m.mountVolumes(ctx, p, dir, out)
	if err != nil {
		return err
	}
	lockFlags, err := m.denoDeps(ctx, deno, dir, p, out)
	if err != nil {
		return err
	}
	secret, done, err := m.credentials(ctx, p)
	if err != nil {
		return err
	}
	defer done()
	result := filepath.Join(dir, "result.json")
	args := append(append([]string{"run", "--quiet", "--no-prompt", "--no-config"}, lockFlags...),
		sandbox.DenoFlags(prof, dir, apiHost(m.APIBase), denoPermissions)...)
	if allowRun {
		args = append(args, sandbox.RunFlag)
	}
	args = append(args, "main.ts")
	command := append([]string{deno}, args...)
	if prof.Mode == "process" {
		// The sandbox sees Deno's own directory and its module cache.
		command = sandbox.Wrap(prof, dir, map[string]bool{filepath.Dir(deno): false, m.DenoDir: true}, command, false)
	}
	cmd := exec.CommandContext(ctx, command[0], command[1:]...)
	cmd.Dir = dir
	if a := p.Settings.Artifacts; a != nil {
		if err = os.MkdirAll(filepath.Join(dir, a.folder()), 0700); err != nil {
			return err
		}
	}
	cmd.Env = append(append(denoEnv(dir, m.DenoDir), "WMI_RESULT="+result), runEnv(p, strings.TrimRight(m.APIBase, "/"), secret)...)
	if a := p.Settings.Artifacts; a != nil {
		cmd.Env = append(cmd.Env, "WMI_ARTIFACTS="+filepath.Join(dir, a.folder()))
	}
	if p.Workflow != nil {
		cmd.Env = append(cmd.Env, workflowEnv(p.Workflow, filepath.ToSlash(dir))...)
	}
	if reg, _ := m.registryFor(ctx, "npm"); reg != nil && p.Manifest != nil {
		cmd.Env = append(cmd.Env, "NPM_CONFIG_REGISTRY="+reg.URL)
	}
	cmd.Stdout = out
	cmd.Stderr = out
	cmd.WaitDelay = 5 * time.Second
	platform.IsolateCommand(cmd)
	fmt.Fprintf(out, "Running Action %q with %s\n", p.Name, m.DenoVersion())
	err = cmd.Start()
	if err == nil {
		peak := platform.TrackMemory(cmd)
		err = cmd.Wait()
		m.Jobs.ReportMemory(ctx, peak())
	}
	if b, readErr := os.ReadFile(result); readErr == nil {
		m.saveResult(ctx, p, b, out)
	}
	if a := p.Settings.Artifacts; a != nil {
		if keepErr := m.keepArtifacts(ctx, p, filepath.Join(dir, a.folder()), out); keepErr != nil {
			fmt.Fprintln(out, keepErr)
			if err == nil {
				err = keepErr
			}
		}
	}
	if p.Workflow != nil && p.Workflow.Mode == "orchestrate" {
		if b, readErr := os.ReadFile(filepath.Join(dir, "workflow.json")); readErr == nil {
			m.saveWorkflowOutput(ctx, p.Job, b)
		}
	}
	if ctx.Err() != nil {
		return errors.New("Action stopped")
	}
	// Volumes keep what a successful run left; a failed run changes nothing.
	if err == nil {
		if err = saveVolumes(); err != nil {
			return err
		}
	} else if len(p.Settings.Volumes) > 0 {
		fmt.Fprintln(out, "The run failed, so its volumes were not saved.")
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return fmt.Errorf("Action exited with status %d", exit.ExitCode())
	}
	return err
}
