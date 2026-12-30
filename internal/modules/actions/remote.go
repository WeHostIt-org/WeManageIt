package actions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"wemanageit/internal/sandbox"
)

// Package is an Action execution for a worker: the files to write in an
// empty directory, the command and environment ({dir} stands for that
// directory), and the files the run leaves its result and workflow output
// in.
type Package struct {
	Name     string            `json:"name"`
	Runtime  string            `json:"runtime"`
	Files    map[string][]byte `json:"files"`
	Command  []string          `json:"command"`
	Env      []string          `json:"env"`
	Result   string            `json:"result"`
	Workflow string            `json:"workflow,omitempty"`
	// Templates are generated files whose {dir} the worker fills in.
	Templates []string `json:"templates,omitempty"`
	// TimeoutSeconds stops a Flow step sooner than the execution timeout.
	TimeoutSeconds int `json:"timeoutSeconds,omitempty"`
	// Sandbox runs the package in a process sandbox. Sandboxed packages
	// carry their command in SandboxedCommand and leave Command empty, so a
	// worker that predates sandboxes refuses them instead of running them
	// without one.
	Sandbox          *sandbox.Profile `json:"sandbox,omitempty"`
	SandboxedCommand []string         `json:"sandboxedCommand,omitempty"`
}

// Remote reports whether a runtime can run on a worker: Deno and the
// interpreter runtimes, natively on the worker's host. SQL and SSH run on
// Core.
func Remote(runtime string) bool {
	rt, ok := RuntimeByID(runtime)
	if runtime == "" {
		return true
	}
	return ok && (rt.Kind == "deno" || rt.Kind == "container")
}

// RemotePackage prepares an execution for a worker. It issues the run's
// API token, which RemoteFinish revokes.
func (m *Module) RemotePackage(ctx context.Context, raw []byte, job string) (Package, error) {
	var p payload
	if err := json.Unmarshal(raw, &p); err != nil {
		return Package{}, errors.New("Invalid Action payload")
	}
	p.Job = job
	p.Workspace = m.runWorkspace(ctx, p)
	if p.UserID == "" {
		_ = m.DB.QueryRow(ctx, `SELECT actor_id::text FROM jobs WHERE id::text=$1`, job).Scan(&p.UserID)
	}
	rt, ok := RuntimeByID(p.Runtime)
	if p.Runtime == "" {
		rt, ok = Runtimes[0], true
	}
	if !ok || !Remote(rt.ID) {
		return Package{}, fmt.Errorf("The %s runtime runs on Core, not on workers", p.Runtime)
	}
	prof, allowRun, err := m.isolation(ctx, p.Settings, rt, job)
	if err != nil {
		return Package{}, err
	}
	if prof.Mode == "container" {
		return Package{}, errors.New("Container sandboxes run on a Docker server from Core; workers run process sandboxes")
	}
	_, _ = m.DB.Exec(ctx, `INSERT INTO action_results(job_id,action_id,test,version) VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING`, p.Job, p.ActionID, p.Test, p.Version)
	if ctx, err = m.begin(ctx, p); err != nil {
		return Package{}, err
	}
	inputs, err := m.inputs(ctx, p)
	if err != nil {
		return Package{}, err
	}
	p.Arguments = inputs
	token, _, err := m.credentials(ctx, p)
	if err != nil {
		return Package{}, err
	}
	api := m.PublicURL(ctx)
	pkg := Package{Name: p.Name, Runtime: rt.ID, Files: map[string][]byte{}, Result: "result.json", TimeoutSeconds: p.TimeoutSeconds}
	if p.Codebase != "" {
		entries, err := m.openCodebase(p.Codebase)
		if err != nil {
			return Package{}, err
		}
		for _, e := range entries {
			if !e.Dir {
				pkg.Files[e.Name] = e.Body
			}
		}
	}
	if rt.Kind == "deno" {
		_, client := m.Client()
		files := map[string]string{"wmi.js": client, "action.ts": p.Script, "main.ts": denoWrapper}
		for name, body := range p.Shared {
			files[name] = body
		}
		if p.Workflow != nil {
			for name, body := range workflowFiles("deno", p.Workflow) {
				files[name] = body
			}
			files["main.ts"] = denoWorkflowWrapper
		}
		for name, body := range files {
			pkg.Files[name] = []byte(body)
		}
		pkg.Command = append([]string{"deno", "run", "--quiet", "--no-prompt", "--no-config"}, sandbox.DenoFlags(prof, "{dir}", apiHost(api), denoPermissions)...)
		if allowRun {
			pkg.Command = append(pkg.Command, sandbox.RunFlag)
		}
		pkg.Command = append(pkg.Command, "{dir}/main.ts")
		pkg.Env = append(runEnv(p, api, token), "WMI_RESULT={dir}/result.json")
		if p.Workflow != nil {
			pkg.Env = append(pkg.Env, workflowEnv(p.Workflow, "{dir}")...)
		}
	} else {
		script := p.Script
		if err = m.duckdb(ctx, &p, token, "{dir}"); err != nil {
			return Package{}, err
		}
		files, command := entry(rt, p)
		if p.Script != script && rt.File != "" {
			pkg.Templates = append(pkg.Templates, rt.File)
		}
		for name, body := range files {
			// Wrappers name /work; the script and shared modules are the
			// user's own and stay as they are.
			if _, shared := p.Shared[name]; body != p.Script && !shared && strings.Contains(body, "/work/") {
				body = strings.ReplaceAll(body, "/work/", "{dir}/")
				pkg.Templates = append(pkg.Templates, name)
			}
			pkg.Files[name] = []byte(body)
		}
		for name, body := range p.Files {
			pkg.Files[name] = []byte(body)
		}
		// The image keeps DuckDB in its root; a worker has it on its PATH.
		if rt.ID == "duckdb" && command[0] == "/duckdb" {
			command[0] = "duckdb"
		}
		// Natively, PowerShell runs directly; the worker picks pwsh or
		// powershell.
		if rt.ID == "powershell" {
			command = []string{"pwsh", "-NoLogo", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", "/work/wrapper.ps1"}
		}
		env, err := m.shared(ctx, p.Job, p.Settings.Env)
		if err != nil {
			return Package{}, err
		}
		vars := append(containerEnv(p, api, token), "WMI_RESULT=/work/result.json")
		vars = append(vars, rt.env...)
		for k, v := range env {
			vars = append(vars, k+"="+v)
		}
		for i, c := range command {
			command[i] = strings.ReplaceAll(c, "/work", "{dir}")
		}
		for i, v := range vars {
			vars[i] = strings.ReplaceAll(v, "/work/", "{dir}/")
		}
		pkg.Command, pkg.Env = command, vars
	}
	if p.Workflow != nil && p.Workflow.Mode == "orchestrate" {
		pkg.Workflow = "workflow.json"
	}
	if prof.Active() {
		pkg.Sandbox, pkg.SandboxedCommand, pkg.Command = &prof, pkg.Command, nil
	}
	return pkg, nil
}

// RemoteFinish records what a worker's run left: its result and workflow
// output. It revokes the run's token.
func (m *Module) RemoteFinish(ctx context.Context, raw []byte, job string, result, workflow []byte, out io.Writer) {
	var p payload
	_ = json.Unmarshal(raw, &p)
	p.Job = job
	if len(result) > 0 {
		m.saveResult(ctx, p, result, out)
	}
	if len(workflow) > 0 {
		m.saveWorkflowOutput(ctx, job, workflow)
	}
	_, _ = m.DB.Exec(context.WithoutCancel(ctx), `DELETE FROM action_tokens WHERE job_id::text=$1`, job)
}
