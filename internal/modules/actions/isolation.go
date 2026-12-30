package actions

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"

	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
	"wemanageit/internal/sandbox"
)

// Isolation is the instance's script isolation: the sandbox Actions get
// when they choose none, and whether every run must be sandboxed. Runs by
// someone who is not an instance administrator (a delegated workspace
// developer or operator) are always sandboxed, whatever Required says:
// without a sandbox their script would run with Core's own reach.
type Isolation struct {
	Required bool            `json:"required"`
	Default  sandbox.Profile `json:"default"`
	// AllowRun lets unsandboxed Deno runs by instance administrators start
	// subprocesses (--allow-run), as they always could. On unless an
	// administrator turns it off; delegated runs never get it, since they
	// are never unsandboxed.
	AllowRun bool `json:"allowRun"`
	// Process reports whether Core can run process sandboxes, and why not
	// (read only).
	Process string `json:"process,omitempty"`
}

// denoImage runs Deno Actions in container sandboxes unless the Action
// names another image.
const denoImage = "denoland/deno:2.5.4"

// denoPermissions are the variables the Deno wrapper reads.
const denoPermissions = "WMI_API_URL,WMI_TOKEN,WMI_WORKSPACE_ID,WMI_ARGS,WMI_ORDER,WMI_MAIN,WMI_RESULT,WMI_WORKFLOW,WMI_WORKFLOW_STATE,WMI_WORKFLOW_OUT,WMI_TASK,WMI_TASK_ARGS,WMI_WORKFLOW_RUN,WMI_WORKFLOW_RESUME_SECRET,WMI_WORKFLOW_RESUME_BASE,WMI_ARTIFACTS"

func (m *Module) registerIsolation(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/actions/isolation", m.getIsolation)
	mux.HandleFunc("PUT /api/actions/isolation", m.saveIsolation)
}

func (m *Module) isolationSettings(ctx context.Context) (Isolation, error) {
	var raw []byte
	// Settings never saved, or saved before allowRun existed, keep
	// subprocesses for administrators' unsandboxed runs.
	out := Isolation{AllowRun: true}
	err := m.DB.QueryRow(ctx, `SELECT value FROM settings WHERE key='scriptIsolation'`).Scan(&raw)
	if err != nil {
		return out, nil // never configured: no sandbox, not required
	}
	if err = json.Unmarshal(raw, &out); err != nil {
		return out, errors.New("Could not read the script isolation settings")
	}
	return out, nil
}

func (m *Module) getIsolation(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	s, err := m.isolationSettings(r.Context())
	if err != nil {
		platform.Error(w, 500, err.Error())
		return
	}
	if err := sandbox.Available(); err != nil {
		s.Process = err.Error()
	} else {
		s.Process = "available"
	}
	platform.JSON(w, 200, s)
}

func (m *Module) saveIsolation(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	// A request without allowRun keeps the current setting.
	current, err := m.isolationSettings(r.Context())
	if err != nil {
		platform.Error(w, 500, err.Error())
		return
	}
	in := Isolation{AllowRun: current.AllowRun}
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := in.Default.Normalize(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	// Required without a default is allowed: every Action must then choose
	// its own sandbox.
	in.Process = ""
	b, _ := json.Marshal(in)
	if _, err := m.DB.Exec(r.Context(), `INSERT INTO settings(key,value) VALUES('scriptIsolation',$1) ON CONFLICT(key) DO UPDATE SET value=$1`, b); err != nil {
		platform.Error(w, 500, "Could not save the script isolation settings")
		return
	}
	platform.Audit(m.DB, r, "actions.isolation.save", "scriptIsolation", "success")
	m.getIsolation(w, r)
}

// errSandboxPaths refuses host paths chosen by someone who is not an
// instance administrator.
var errSandboxPaths = errors.New("Only instance administrators can give a sandbox host paths to read or write; " +
	"remove the paths, or ask an administrator to add them to this Action")

// mayIsolate checks a sandbox chosen by a delegated editor (a workspace
// developer, not an instance administrator): its host paths must be ones
// an administrator already gave this Action (id), since a host path
// reaches past the sandbox. A new Action or a Flow's inline step gets
// none. Administrators acting as themselves choose any.
func (m *Module) mayIsolate(ctx context.Context, id string, p sandbox.Profile) error {
	if !workspaces.Delegated(ctx) || platform.ContextUser(ctx).ID == "" {
		return nil
	}
	if len(p.ReadPaths)+len(p.WritePaths) == 0 {
		return nil
	}
	var stored Settings
	if id != "" {
		var raw []byte
		if err := m.DB.QueryRow(ctx, `SELECT settings FROM actions WHERE id::text=$1`, id).Scan(&raw); err == nil {
			_ = json.Unmarshal(raw, &stored)
		}
	}
	if stored.Sandbox == nil {
		return errSandboxPaths
	}
	read, write := map[string]bool{}, map[string]bool{}
	for _, d := range stored.Sandbox.ReadPaths {
		read[d] = true
	}
	for _, d := range stored.Sandbox.WritePaths {
		write[d], read[d] = true, true
	}
	for _, d := range p.ReadPaths {
		if !read[d] {
			return errSandboxPaths
		}
	}
	for _, d := range p.WritePaths {
		if !write[d] {
			return errSandboxPaths
		}
	}
	return nil
}

// checkSandbox validates an Action's sandbox for its runtime and routing.
func checkSandbox(p sandbox.Profile, rt Runtime, s Settings) error {
	if err := p.Normalize(); err != nil {
		return err
	}
	switch {
	case rt.Kind == "sql" || rt.Kind == "ssh":
		return errors.New("SQL and SSH Actions run their statements and commands elsewhere; they take no sandbox")
	case p.Mode == "container" && s.Tag != "":
		return errors.New("Container sandboxes run on a Docker server from Core; remove the worker tag, or use a process sandbox on the worker")
	case p.Network == "allowlist" && rt.Kind != "deno":
		return errors.New("Network allowlists are enforced by Deno; use full or no network for " + rt.Label)
	}
	return nil
}

// isolation is the sandbox job's run gets (see chooseIsolation), and
// whether an unsandboxed Deno run may start subprocesses. SQL and SSH runs
// are never sandboxed: their work happens on the database or the remote
// host.
func (m *Module) isolation(ctx context.Context, s Settings, rt Runtime, job string) (sandbox.Profile, bool, error) {
	if rt.Kind == "sql" || rt.Kind == "ssh" {
		return sandbox.Profile{}, false, nil
	}
	cfg, err := m.isolationSettings(ctx)
	if err != nil {
		return sandbox.Profile{}, false, err
	}
	delegated := m.delegated(ctx, job)
	p, err := chooseIsolation(cfg, s, rt, delegated)
	return p, err == nil && runAccess(cfg, p, delegated), err
}

// runAccess reports whether a run may start subprocesses: only an
// administrator's unsandboxed run, while the instance allows it. A sandbox
// never has run access, and delegated runs are always sandboxed.
func runAccess(cfg Isolation, p sandbox.Profile, delegated bool) bool {
	return !p.Active() && !delegated && cfg.AllowRun
}

// delegated reports whether a run's actor is not an instance
// administrator: someone acting through a delegation (a workspace role,
// rights or permissions). A run whose actor cannot be read counts as
// delegated.
func (m *Module) delegated(ctx context.Context, job string) bool {
	var delegated bool
	err := m.DB.QueryRow(ctx, `SELECT j.delegation<>'' OR u.role IS DISTINCT FROM 'admin' FROM jobs j LEFT JOIN users u ON u.id=j.actor_id WHERE j.id::text=$1`, job).Scan(&delegated)
	return err != nil || delegated
}

// errDelegatedIsolation refuses an unsandboxed run by someone who is not an
// instance administrator.
var errDelegatedIsolation = errors.New("Script isolation is required for runs by people who are not instance administrators, and this Action has no sandbox. " +
	"An instance administrator can give this Action a sandbox (Settings → Isolation), or set a default sandbox for every Action under Actions → Isolation → Instance defaults (PUT /api/actions/isolation)")

// chooseIsolation is the sandbox a run gets: the Action's own, else the
// instance default. A run without either is refused when the instance
// requires isolation, and always when it is delegated.
func chooseIsolation(cfg Isolation, s Settings, rt Runtime, delegated bool) (sandbox.Profile, error) {
	p := cfg.Default
	if s.Sandbox != nil && s.Sandbox.Active() {
		p = *s.Sandbox
	}
	if !p.Active() {
		if delegated {
			return p, errDelegatedIsolation
		}
		if cfg.Required {
			return p, errors.New("Script isolation is required: give this Action a sandbox, or set a default under Actions → Isolation")
		}
		return p, nil
	}
	// A default chosen for every runtime adapts to the ones it cannot
	// serve as it is.
	if p.Network == "allowlist" && rt.Kind != "deno" {
		return p, errors.New("Network allowlists are enforced by Deno; " + rt.Label + " needs full or no network in its sandbox")
	}
	if err := p.Normalize(); err != nil {
		return p, err
	}
	return p, nil
}

// apiHost is the host:port of a WeManageIt API URL, for Deno allowlists.
func apiHost(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return u.Host
}

// denoFiles are the files a Deno run needs: the client, the script, the
// wrapper, shared modules and workflow helpers.
func (m *Module) denoFiles(p payload) map[string]string {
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
	return files
}
