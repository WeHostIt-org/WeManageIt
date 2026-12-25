package addons

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/stacks"
	"wemanageit/internal/modules/templates"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/valkey"
)

// Generated secrets and entered passwords are request values: the audit
// trail's copy of an install request never shows them.
var _ = platform.AuditSecrets("POST /api/addons/{id}/install", "values.*")
var _ = platform.AuditSecrets("PUT /api/addons/{id}/installations/{installation}", "values.*")

// Module serves the add-on catalog and installs add-ons.
type Module struct {
	DB        *pgxpool.Pool
	Templates *templates.Module
	Stacks    *stacks.Module
	// Containers lists an environment's containers (containers.Module.List
	// rows), for the health of installed add-ons.
	Containers func(ctx context.Context, environmentID string) ([]map[string]any, error)
	// CoreID names this Core (replicas.Module.ID) to Valkey.
	CoreID func() string
	// Provide fills in an add-on's provided parameters at install, by
	// add-on ID; Removed is told when an installation is removed.
	Provide map[string]func(ctx context.Context, in Provision) (Provided, error)
	Removed map[string]func(ctx context.Context, deployment string)
	// Superseded is told when an in-place update replaced an installation's
	// provided settings: what the old ones held should stop soon, not at
	// once, since the running installation holds them until the redeploy.
	// Without one, Removed is told.
	Superseded map[string]func(ctx context.Context, deployment string)
	// Vault seals what the OpenBao lifecycle keeps: its unseal keys, TLS
	// key, snapshot token and Core's AppRole secret ID (openbao.go).
	Vault *platform.Vault
	// BaoClient, when set, reaches OpenBao installations instead of a
	// client pinned to their certificate (tests).
	BaoClient *http.Client
	// Alert opens (open) or resolves the alert for an OpenBao
	// installation that stays sealed or unreachable; nil raises none.
	Alert func(ctx context.Context, open bool, key, environmentID, name, message string) error
	// StepUp asks for a fresh sign-in before a privileged add-on is
	// installed; it writes the error itself. Nil skips the check.
	StepUp  func(w http.ResponseWriter, r *http.Request) bool
	catalog Catalog
	link    valkeyLink
	// CoreValkey is the Valkey in Core's configuration (VALKEY_ADDR). When
	// set, every Core shares its state through it and the add-on's Use for
	// Core setting does not apply.
	CoreValkey *valkey.Options
	valkeyKick chan struct{}
	bao        baoWatch
}

// Provision is an install request, for the feature that provides an
// add-on's values. Values hold the defaults and what was entered.
type Provision struct {
	Addon         string
	EnvironmentID string
	Name          string
	Values        map[string]string
}

// Provided are the values a feature filled in. Installed is called with
// the deployment once it exists; Failed when it could not be made.
type Provided struct {
	Values    map[string]string
	Installed func(ctx context.Context, deployment string)
	Failed    func(ctx context.Context)
}

// New loads the catalog, creates the add-ons' own settings and lets the
// templates module resolve add-ons.
func New(ctx context.Context, db *pgxpool.Pool, t *templates.Module, s *stacks.Module) (*Module, error) {
	c, err := Load()
	if err != nil {
		return nil, err
	}
	m := &Module{DB: db, Templates: t, Stacks: s, catalog: c, valkeyKick: make(chan struct{}, 1)}
	var schema string
	if err = db.QueryRow(ctx, `SELECT current_schema()`).Scan(&schema); err != nil {
		return nil, err
	}
	// Keys and channels carry the schema, so instances can share a server.
	m.link.prefix = "wmi:" + schema + ":"
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.addons.schema'))`); err != nil {
		return nil, err
	}
	if _, err = tx.Exec(ctx, valkeySchema); err != nil {
		return nil, err
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	t.Addon = func(id string) (templates.Template, bool) {
		a, ok := m.find(id)
		if !ok {
			return templates.Template{}, false
		}
		return a.Template(), true
	}
	return m, nil
}

func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/addons", m.list)
	mux.HandleFunc("GET /api/addons/{id}", m.get)
	mux.HandleFunc("POST /api/addons/{id}/install", m.install)
	mux.HandleFunc("PUT /api/addons/{id}/installations/{installation}", m.update)
	mux.HandleFunc("DELETE /api/addons/{id}/installations/{installation}", m.uninstall)
	mux.HandleFunc("GET /api/addons/valkey/core", m.getValkey)
	mux.HandleFunc("PUT /api/addons/valkey/core", m.putValkey)
	mux.HandleFunc("GET /api/addons/openbao/installations/{installation}/status", m.baoStatusHandler)
	mux.HandleFunc("POST /api/addons/openbao/installations/{installation}/init", m.baoInit)
	mux.HandleFunc("POST /api/addons/openbao/installations/{installation}/unseal", m.baoUnsealHandler)
}

func (m *Module) find(id string) (Addon, bool) {
	for _, a := range m.catalog.Addons {
		if a.ID == id {
			return a, true
		}
	}
	return Addon{}, false
}

// Installation is an add-on deployed to a server.
type Installation struct {
	// ID is the application deployment's ID.
	ID            string `json:"id"`
	EnvironmentID string `json:"environmentId"`
	Environment   string `json:"environment"`
	// Name is the Compose project.
	Name string `json:"name"`
	// Status is pending (awaiting approval), installing, running,
	// unhealthy or installed (deployed, not running or not readable);
	// Detail says why.
	Status      string    `json:"status"`
	Detail      string    `json:"detail,omitempty"`
	Running     int       `json:"running"`
	Containers  int       `json:"containers"`
	JobID       string    `json:"jobId,omitempty"`
	Execution   string    `json:"execution,omitempty"`
	RequestedBy string    `json:"requestedBy"`
	CreatedAt   time.Time `json:"createdAt"`
}

// View is a catalog entry with its installations. Status is
// not-installed, or the most pressing status of its installations.
type View struct {
	Addon
	Status        string         `json:"status"`
	Installations []Installation `json:"installations"`
}

// List is the catalog with installations.
type List struct {
	Version int    `json:"version"`
	Addons  []View `json:"addons"`
}

// InstallInput installs an add-on on a Docker environment. Name is the
// Compose project (default wmi-<id>); values fill parameters, and empty
// generated secrets are generated.
type InstallInput struct {
	EnvironmentID string            `json:"environmentId"`
	Name          string            `json:"name"`
	Values        map[string]string `json:"values"`
}

func (m *Module) list(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	installs, err := m.installations(r.Context(), "")
	if err != nil {
		platform.Error(w, 500, "Could not load add-on installations")
		return
	}
	out := List{Version: m.catalog.Version, Addons: []View{}}
	for _, a := range m.catalog.Addons {
		if listed(a, installs[a.ID]) {
			out.Addons = append(out.Addons, m.view(a, installs[a.ID]))
		}
	}
	platform.JSON(w, 200, out)
}

// listed says whether the catalog shows an add-on: always, unless it is
// retired and nothing is installed (then there is nothing left to manage).
func listed(a Addon, installs []Installation) bool {
	return a.Retired == "" || len(installs) > 0
}

func (m *Module) get(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	a, ok := m.find(r.PathValue("id"))
	if !ok {
		platform.Error(w, 404, "Add-on not found")
		return
	}
	installs, err := m.installations(r.Context(), a.ID)
	if err != nil {
		platform.Error(w, 500, "Could not load add-on installations")
		return
	}
	platform.JSON(w, 200, m.view(a, installs[a.ID]))
}

func (m *Module) view(a Addon, installs []Installation) View {
	a.Note = a.display(a.Note)
	a.Footprint.Note = a.display(a.Footprint.Note)
	connect := make([]string, len(a.Connect))
	for i, c := range a.Connect {
		connect[i] = a.display(c)
	}
	a.Connect = connect
	// Parameters Core fills in (provided at install, or managed by a
	// lifecycle) are neither shown nor entered.
	a.Parameters = slices.DeleteFunc(slices.Clone(a.Parameters), func(p templates.Parameter) bool { return slices.Contains(a.Provided, p.Name) })
	if len(a.Managed) > 0 {
		shown := []templates.Parameter{}
		for _, p := range a.Parameters {
			if !slices.Contains(a.Managed, p.Name) {
				shown = append(shown, p)
			}
		}
		generated := []string{}
		for _, g := range a.Generated {
			if !slices.Contains(a.Managed, g) {
				generated = append(generated, g)
			}
		}
		a.Parameters, a.Generated = shown, generated
	}
	if installs == nil {
		installs = []Installation{}
	}
	return View{Addon: a, Status: overall(installs), Installations: installs}
}

// rank orders statuses by how much they need attention.
var rank = map[string]int{"unhealthy": 5, "installing": 4, "pending": 3, "installed": 2, "running": 1}

func overall(list []Installation) string {
	out := "not-installed"
	for _, i := range list {
		if rank[i.Status] > rank[out] {
			out = i.Status
		}
	}
	return out
}

func (m *Module) install(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	a, ok := m.find(r.PathValue("id"))
	if !ok {
		platform.Error(w, 404, "Add-on not found")
		return
	}
	if a.Retired != "" {
		platform.Error(w, 410, a.Name+" is retired ("+a.Retired+") and can no longer be installed")
		return
	}
	var in InstallInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.Name = strings.TrimSpace(in.Name); in.Name == "" {
		in.Name = "wmi-" + a.ID
	}
	values, err := a.values(in.Values)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if a.Privileged && m.StepUp != nil && !m.StepUp(w, r) {
		return
	}
	installed, failed := func(context.Context, string) {}, func(context.Context) {}
	if len(a.Provided) > 0 {
		provide := m.Provide[a.ID]
		if provide == nil {
			platform.Error(w, 503, "WeManageIt cannot set up this add-on: the feature that uses it is not available")
			return
		}
		req := Provision{Addon: a.ID, EnvironmentID: in.EnvironmentID, Name: in.Name, Values: map[string]string{}}
		for _, p := range a.Parameters {
			req.Values[p.Name] = p.Default
		}
		for k, v := range values {
			req.Values[k] = v
		}
		p, err := provide(r.Context(), req)
		if err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
		for _, name := range a.Provided {
			values[name] = p.Values[name]
		}
		if p.Installed != nil {
			installed = p.Installed
		}
		if p.Failed != nil {
			failed = p.Failed
		}
	}
	if a.Lifecycle == "openbao" {
		if err := m.baoPrepare(r.Context(), a, in.EnvironmentID, in.Name, values); err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
	}
	u := platform.CurrentUser(r)
	d, err := m.Templates.DeployAddon(r.Context(), u, templates.DeployInput{TemplateID: "addon:" + a.ID, EnvironmentID: in.EnvironmentID, Name: in.Name, Values: values})
	if err != nil {
		failed(context.WithoutCancel(r.Context()))
		platform.Error(w, templates.ErrorStatus(err), err.Error())
		return
	}
	installed(context.WithoutCancel(r.Context()), d.ID)
	if a.Lifecycle == "openbao" {
		m.baoDeployed(r.Context(), d.EnvironmentID, d.Name, d.ID)
	}
	platform.Audit(m.DB, r, "addon.install", a.ID+"/"+d.ID, d.State)
	installs, _ := m.installations(r.Context(), a.ID)
	for _, i := range installs[a.ID] {
		if i.ID == d.ID {
			platform.JSON(w, 202, i)
			return
		}
	}
	platform.JSON(w, 202, Installation{ID: d.ID, EnvironmentID: d.EnvironmentID, Environment: d.Environment, Name: d.Name, Status: "installing", JobID: d.JobID, RequestedBy: d.RequestedBy, CreatedAt: d.CreatedAt})
}

// values checks entered values and generates empty secrets as hex, which
// never needs escaping in Compose or configuration files.
func (a Addon) values(entered map[string]string) (map[string]string, error) {
	out := map[string]string{}
	for k, v := range entered {
		if slices.Contains(a.Provided, k) || (slices.Contains(a.Managed, k) && v != "") {
			return nil, &inputError{k + " is set by WeManageIt"}
		}
		out[k] = v
	}
	if a.Limits != nil {
		if v := out["MEMORY_LIMIT"]; v != "" && !memRe.MatchString(v) {
			return nil, &inputError{"Memory limit: enter a size such as 512m or 1g"}
		}
		if v := out["CPU_LIMIT"]; v != "" {
			if cpus, err := strconv.ParseFloat(v, 64); err != nil || cpus < 0.1 || cpus > 64 {
				return nil, &inputError{"CPU limit: enter 0.1–64"}
			}
		}
	}
	for _, name := range a.Generated {
		v := out[name]
		if v == "" {
			b := make([]byte, a.secrets[name])
			if _, err := rand.Read(b); err != nil {
				return nil, err
			}
			out[name] = hex.EncodeToString(b)
			continue
		}
		if len(v) < 16 || strings.ContainsAny(v, "$\"'\\\n") {
			return nil, &inputError{name + ": enter at least 16 characters without $, quotes, backslashes or line breaks, or leave it empty to generate one"}
		}
	}
	return out, nil
}

type inputError struct{ msg string }

func (e *inputError) Error() string { return e.msg }

// UpdateInput changes an installation's settings in place.
type UpdateInput struct {
	Values map[string]string `json:"values"`
}

// update redeploys an installation in place: the same Stack, name and
// volumes, with changed settings and the add-on's current definition and
// image. Values left out keep what they were; secrets it generated stay.
// Add-ons whose settings WeManageIt provides (the Alloy Gateway) get them
// made again, and what the old ones held (tokens) is revoked once the new
// ones are in place.
func (m *Module) update(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	a, ok := m.find(r.PathValue("id"))
	if !ok {
		platform.Error(w, 404, "Add-on not found")
		return
	}
	if a.Lifecycle != "" {
		platform.Error(w, 409, "This add-on is not updated in place; reinstall it")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 256<<10)
	var in UpdateInput
	if !platform.Decode(w, r, &in) {
		return
	}
	d, err := m.Templates.Deployment(r.Context(), r.PathValue("installation"))
	if err != nil || d.TemplateID != "addon:"+a.ID {
		platform.Error(w, 404, "Installation not found")
		return
	}
	for k, v := range in.Values {
		if slices.Contains(a.Provided, k) || slices.Contains(a.Managed, k) || slices.Contains(a.Generated, k) {
			platform.Error(w, 400, k+" is set by WeManageIt")
			return
		}
		if !slices.ContainsFunc(a.Parameters, func(p templates.Parameter) bool { return p.Name == k }) {
			platform.Error(w, 400, k+" is not a setting of this add-on")
			return
		}
		_ = v
	}
	if a.Privileged && m.StepUp != nil && !m.StepUp(w, r) {
		return
	}
	values, err := m.Templates.AddonValues(r.Context(), d.ID)
	if err != nil {
		platform.Error(w, 500, "The installation's settings could not be read")
		return
	}
	for _, p := range a.Parameters {
		if _, ok := values[p.Name]; !ok {
			values[p.Name] = p.Default
		}
	}
	for k, v := range in.Values {
		values[k] = v
	}
	if checked, err := a.values(withoutProvided(a, values)); err != nil {
		platform.Error(w, 400, err.Error())
		return
	} else {
		for k, v := range checked {
			values[k] = v
		}
	}
	installed, failed := func(context.Context, string) {}, func(context.Context) {}
	if len(a.Provided) > 0 {
		provide := m.Provide[a.ID]
		if provide == nil {
			platform.Error(w, 503, "WeManageIt cannot set up this add-on: the feature that uses it is not available")
			return
		}
		req := Provision{Addon: a.ID, EnvironmentID: d.EnvironmentID, Name: d.Name, Values: map[string]string{}}
		for k, v := range values {
			if !slices.Contains(a.Provided, k) {
				req.Values[k] = v
			}
		}
		p, err := provide(r.Context(), req)
		if err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
		for _, name := range a.Provided {
			values[name] = p.Values[name]
		}
		if p.Installed != nil {
			installed = p.Installed
		}
		if p.Failed != nil {
			failed = p.Failed
		}
	}
	u := platform.CurrentUser(r)
	nd, err := m.Templates.UpdateAddon(r.Context(), u, d.ID, values)
	if err != nil {
		failed(context.WithoutCancel(r.Context()))
		platform.Error(w, templates.ErrorStatus(err), err.Error())
		return
	}
	if len(a.Provided) > 0 {
		// What the old provided settings held goes, after a grace that lets
		// the running installation keep working until the redeploy replaces
		// it; the new ones take over.
		if superseded := m.Superseded[a.ID]; superseded != nil {
			superseded(context.WithoutCancel(r.Context()), d.ID)
		} else if removed := m.Removed[a.ID]; removed != nil {
			removed(context.WithoutCancel(r.Context()), d.ID)
		}
		installed(context.WithoutCancel(r.Context()), d.ID)
	}
	changed := []string{}
	for k := range in.Values {
		changed = append(changed, k)
	}
	slices.Sort(changed)
	platform.Audit(m.DB, r, "addon.update", a.ID+"/"+d.ID, strings.Join(changed, ","))
	platform.JSON(w, 202, map[string]any{"id": nd.ID, "state": nd.State, "jobId": nd.JobID})
}

// withoutProvided is values without the ones WeManageIt provides, which
// values() refuses as entered.
func withoutProvided(a Addon, values map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range values {
		if !slices.Contains(a.Provided, k) && !slices.Contains(a.Managed, k) {
			out[k] = v
		}
	}
	return out
}

func (m *Module) uninstall(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	a, ok := m.find(r.PathValue("id"))
	if !ok {
		platform.Error(w, 404, "Add-on not found")
		return
	}
	d, err := m.Templates.Deployment(r.Context(), r.PathValue("installation"))
	if err != nil || d.TemplateID != "addon:"+a.ID {
		platform.Error(w, 404, "Installation not found")
		return
	}
	if err = m.baoInUse(r.Context(), d.ID); err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	if d, err = m.Templates.RemoveDeployment(r.Context(), platform.CurrentUser(r), d); err != nil {
		platform.Error(w, templates.ErrorStatus(err), err.Error())
		return
	}
	if removed := m.Removed[a.ID]; removed != nil {
		removed(context.WithoutCancel(r.Context()), d.ID)
	}
	if a.Lifecycle == "openbao" {
		m.baoRemoved(r.Context(), d.ID)
	}
	platform.Audit(m.DB, r, "addon.uninstall", a.ID+"/"+d.ID, "success")
	platform.JSON(w, 200, map[string]any{"id": d.ID, "state": d.State, "jobId": d.JobID})
}

// installations reads pending and active add-on deployments (of one
// add-on, or all), by add-on ID, with their status.
func (m *Module) installations(ctx context.Context, id string) (map[string][]Installation, error) {
	pattern := "addon:%"
	if id != "" {
		pattern = "addon:" + id
	}
	rows, err := m.DB.Query(ctx, `SELECT d.template_id,d.id::text,d.environment_id::text,e.name,d.name,d.state,coalesce(d.job_id::text,''),coalesce(j.state,''),d.requested_by_name,d.created_at
 FROM app_deployments d JOIN environments e ON e.id=d.environment_id LEFT JOIN jobs j ON j.id=d.job_id
 WHERE d.template_id LIKE $1 AND d.state IN ('pending','active') ORDER BY e.name,d.name`, pattern)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type row struct {
		addon, state string
		Installation
	}
	list := []row{}
	for rows.Next() {
		var x row
		if err = rows.Scan(&x.addon, &x.ID, &x.EnvironmentID, &x.Environment, &x.Name, &x.state, &x.JobID, &x.Execution, &x.RequestedBy, &x.CreatedAt); err != nil {
			return nil, err
		}
		x.addon = strings.TrimPrefix(x.addon, "addon:")
		list = append(list, x)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	// Read each server's containers once, in parallel, briefly.
	need := map[string]bool{}
	for _, x := range list {
		if x.state == "active" && (x.Execution == "succeeded" || x.Execution == "") {
			need[x.EnvironmentID] = true
		}
	}
	health := m.health(ctx, need)
	out := map[string][]Installation{}
	for _, x := range list {
		i := x.Installation
		switch {
		case x.state == "pending":
			i.Status, i.Detail = "pending", "Waiting for an administrator to approve the deployment"
		case x.Execution == "pending" || x.Execution == "running":
			i.Status, i.Detail = "installing", "The deployment is running"
		case x.Execution == "failed" || x.Execution == "cancelled":
			i.Status, i.Detail = "unhealthy", "The deployment "+x.Execution+"; open its execution for the output"
		default:
			i.Status, i.Detail, i.Running, i.Containers = health[x.EnvironmentID].status(x.Name)
		}
		out[x.addon] = append(out[x.addon], i)
	}
	return out, nil
}

// serverHealth is one environment's stack health, or why it is unknown.
type serverHealth struct {
	stacks map[string]stacks.StackHealth
	err    error
}

func (h serverHealth) status(project string) (string, string, int, int) {
	if h.err != nil {
		return "installed", "Could not read the server's containers: " + h.err.Error(), 0, 0
	}
	s, ok := h.stacks[project]
	switch {
	case !ok || s.Containers == 0:
		return "installed", "No containers: the stack is stopped or was removed outside WeManageIt", 0, 0
	case s.Health == "healthy":
		return "running", "", s.Running, s.Containers
	case s.Health == "starting":
		return "installing", "Containers are starting", s.Running, s.Containers
	case s.Health == "unhealthy":
		return "unhealthy", "A container is stopped, restarting or failing its health check", s.Running, s.Containers
	}
	return "installed", "", s.Running, s.Containers
}

func (m *Module) health(ctx context.Context, envs map[string]bool) map[string]serverHealth {
	out := map[string]serverHealth{}
	if len(envs) == 0 {
		return out
	}
	if m.Containers == nil || m.Stacks == nil {
		for id := range envs {
			out[id] = serverHealth{err: errUnavailable}
		}
		return out
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for id := range envs {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			c, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			h := serverHealth{stacks: map[string]stacks.StackHealth{}}
			rows, err := m.Containers(c, id)
			if err == nil {
				var list []stacks.StackHealth
				if list, err = m.Stacks.Health(c, id, rows); err == nil {
					for _, s := range list {
						h.stacks[s.Name] = s
					}
				}
			}
			h.err = err
			mu.Lock()
			out[id] = h
			mu.Unlock()
		}(id)
	}
	wg.Wait()
	return out
}

var errUnavailable = &inputError{"container listing is unavailable"}

// InstallFor installs a plain add-on (no Core-provided values, lifecycle
// or privileges) for another module as the request's administrator, with
// the same checks and audit as the Add-ons page, and answers the
// installation's ID. AI Local Models deploys Ollama with it.
func (m *Module) InstallFor(r *http.Request, id, environmentID, name string, entered map[string]string) (string, error) {
	if platform.CurrentUser(r).Role != "admin" {
		return "", &inputError{"Only administrators install add-ons"}
	}
	a, ok := m.find(id)
	if !ok || a.Retired != "" || len(a.Provided) > 0 || a.Lifecycle != "" || a.Privileged {
		return "", &inputError{"That add-on cannot be installed here"}
	}
	values, err := a.values(entered)
	if err != nil {
		return "", err
	}
	d, err := m.Templates.DeployAddon(r.Context(), platform.CurrentUser(r), templates.DeployInput{TemplateID: "addon:" + a.ID, EnvironmentID: environmentID, Name: name, Values: values})
	if err != nil {
		return "", err
	}
	platform.Audit(m.DB, r, "addon.install", a.ID+"/"+d.ID, d.State)
	return d.ID, nil
}

// UninstallFor removes an installation InstallFor made, as the request's
// administrator, with the same audit as the Add-ons page: AI Local Models
// takes back an Ollama it installed when it could not register it. It
// returns the removal's job: removal runs in the background.
func (m *Module) UninstallFor(r *http.Request, id, installation string) (string, error) {
	if platform.CurrentUser(r).Role != "admin" {
		return "", &inputError{"Only administrators remove add-ons"}
	}
	a, ok := m.find(id)
	if !ok {
		return "", &inputError{"Add-on not found"}
	}
	ctx := context.WithoutCancel(r.Context())
	d, err := m.Templates.Deployment(ctx, installation)
	if err != nil || d.TemplateID != "addon:"+a.ID {
		return "", &inputError{"Installation not found"}
	}
	if err = m.baoInUse(ctx, d.ID); err != nil {
		return "", &inputError{err.Error()}
	}
	if d, err = m.Templates.RemoveDeployment(ctx, platform.CurrentUser(r), d); err != nil {
		return "", err
	}
	if removed := m.Removed[a.ID]; removed != nil {
		removed(ctx, d.ID)
	}
	platform.Audit(m.DB, r, "addon.uninstall", a.ID+"/"+d.ID, "success")
	return d.JobID, nil
}
