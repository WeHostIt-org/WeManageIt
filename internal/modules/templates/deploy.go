package templates

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"wemanageit/internal/modules/fleets"
	"wemanageit/internal/modules/stacks"
	"wemanageit/internal/platform"
)

// Deployment is an application deployed from a template.
type Deployment struct {
	ID            string `json:"id"`
	TemplateID    string `json:"templateId"`
	TemplateTitle string `json:"templateTitle"`
	Kind          string `json:"kind"`
	CatalogID     string `json:"catalogId,omitempty"`
	EnvironmentID string `json:"environmentId"`
	Environment   string `json:"environment"`
	Name          string `json:"name"`
	Namespace     string `json:"namespace,omitempty"`
	// State is pending (awaiting approval), active, rejected or removed;
	// Execution is the state of its latest execution.
	State       string    `json:"state"`
	JobID       string    `json:"jobId,omitempty"`
	Execution   string    `json:"execution,omitempty"`
	RequestedBy string    `json:"requestedBy"`
	DecidedBy   string    `json:"decidedBy,omitempty"`
	Note        string    `json:"note,omitempty"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

// DeployInput asks for a deployment of a template.
type DeployInput struct {
	TemplateID    string `json:"templateId"`
	CatalogID     string `json:"catalogId"`
	EnvironmentID string `json:"environmentId"`
	// Name is the Compose project, or the Kubernetes application name.
	Name string `json:"name"`
	// Namespace is where Kubernetes objects without one go (default: name).
	Namespace string            `json:"namespace"`
	Values    map[string]string `json:"values"`
}

var dnsLabel = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$`)

func (m *Module) registerDeployments(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/templates/deploy", m.deploy)
	mux.HandleFunc("GET /api/templates/deployments", m.listDeployments)
	mux.HandleFunc("DELETE /api/templates/deployments/{id}", m.removeDeployment)
	mux.HandleFunc("POST /api/templates/deployments/{id}/approve", m.approve)
	mux.HandleFunc("POST /api/templates/deployments/{id}/reject", m.reject)
}

// stored is what a deployment keeps to run, approve and remove it.
type stored struct {
	Values   map[string]string `json:"values"`
	Rendered string            `json:"rendered"`
}

// kubeJob is a template.kubernetes execution.
type kubeJob struct {
	Action        string           `json:"action"` // apply or delete
	EnvironmentID string           `json:"environmentId"`
	Objects       []map[string]any `json:"objects"`
}

func (m *Module) deploy(w http.ResponseWriter, r *http.Request) {
	u := platform.CurrentUser(r)
	if u.Role == "viewer" {
		platform.Error(w, 403, "Viewers cannot deploy applications")
		return
	}
	var in DeployInput
	if !platform.Decode(w, r, &in) {
		return
	}
	d, err := m.prepare(r.Context(), u, in)
	if err != nil {
		var p *problem
		if errors.As(err, &p) {
			platform.Error(w, p.status, p.Error())
			return
		}
		platform.Error(w, 400, err.Error())
		return
	}
	platform.Audit(m.DB, r, "template.deploy", d.ID, d.State)
	platform.JSON(w, 202, d)
}

type problem struct {
	status int
	msg    string
}

func (p *problem) Error() string { return p.msg }

// prepare checks a request, renders the template and records the
// deployment: pending when guardrails ask for approval, otherwise queued.
func (m *Module) prepare(ctx context.Context, u platform.User, in DeployInput) (Deployment, error) {
	t, err := m.template(ctx, in.TemplateID)
	if err != nil {
		return Deployment{}, &problem{404, "Template not found"}
	}
	return m.prepareTemplate(ctx, u, in, t)
}

// DeployAddon deploys a Core add-on ("addon:<id>", resolved by Addon) as
// an administrator, through the same checks, governance policies and
// execution as a template. Errors carry an HTTP status (ErrorStatus).
func (m *Module) DeployAddon(ctx context.Context, u platform.User, in DeployInput) (Deployment, error) {
	if u.Role != "admin" {
		return Deployment{}, &problem{403, "Only administrators install add-ons"}
	}
	t, ok := Template{}, false
	if m.Addon != nil && strings.HasPrefix(in.TemplateID, "addon:") {
		t, ok = m.Addon(strings.TrimPrefix(in.TemplateID, "addon:"))
	}
	if !ok {
		return Deployment{}, &problem{404, "Add-on not found"}
	}
	in.CatalogID = ""
	return m.prepareTemplate(ctx, u, in, t)
}

// ErrorStatus is the HTTP status for an error from DeployAddon or
// RemoveDeployment: 400 unless the error says otherwise.
func ErrorStatus(err error) int {
	var p *problem
	if errors.As(err, &p) {
		return p.status
	}
	return 400
}

func (m *Module) prepareTemplate(ctx context.Context, u platform.User, in DeployInput, t Template) (Deployment, error) {
	admin := u.Role == "admin"
	var err error
	var env struct{ name, kind string }
	if err = m.DB.QueryRow(ctx, `SELECT name,kind FROM environments WHERE id::text=$1`, in.EnvironmentID).Scan(&env.name, &env.kind); err != nil {
		return Deployment{}, &problem{400, "Environment unavailable"}
	}
	if (t.Kind == "kubernetes") != (env.kind == "kubernetes") {
		return Deployment{}, fmt.Errorf("%s templates deploy to %s environments", map[string]string{"compose": "Compose", "kubernetes": "Kubernetes"}[t.Kind], map[string]string{"compose": "Docker", "kubernetes": "Kubernetes"}[t.Kind])
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Namespace = strings.TrimSpace(in.Namespace); in.Namespace == "" && t.Kind == "kubernetes" {
		in.Namespace = in.Name
	}
	if t.Kind == "kubernetes" && m.KubeGate != nil {
		if err := m.KubeGate(ctx, in.EnvironmentID, in.Namespace, u, t.Source); err != nil {
			return Deployment{}, &problem{409, err.Error()}
		}
	}
	if t.Kind == "compose" {
		in.Namespace = ""
		if !stacks.ValidProject(in.Name) {
			return Deployment{}, errors.New("Use a lowercase project name: letters, digits, dashes and underscores")
		}
	} else if !dnsLabel.MatchString(in.Name) || !dnsLabel.MatchString(in.Namespace) {
		return Deployment{}, errors.New("Use lowercase names and namespaces of letters, digits and dashes")
	}
	var presets map[string]string
	var catalogName string
	if in.CatalogID != "" {
		list, err := m.catalogs(ctx, "WHERE id::text=$1", in.CatalogID)
		if err != nil || len(list) == 0 || (!list[0].Published && !admin) {
			return Deployment{}, &problem{404, "Catalog not found"}
		}
		c := list[0]
		catalogName = c.Name
		found := false
		for _, e := range c.Entries {
			if e.TemplateID == t.ID {
				found, presets = true, e.Presets
			}
		}
		if !found {
			return Deployment{}, &problem{400, "The template is not in this catalog"}
		}
		if len(c.GroupIDs) > 0 {
			var ok bool
			_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM `+fleets.MemberRows+` members WHERE environment_id::text=$1 AND group_id::text=ANY($2))`, in.EnvironmentID, c.GroupIDs).Scan(&ok)
			if !ok {
				return Deployment{}, &problem{403, "This catalog does not deploy to " + env.name}
			}
		}
	} else if !admin {
		return Deployment{}, &problem{403, "Choose the catalog to deploy from"}
	}
	// Self-service: operators of the environment through group access,
	// within the guardrails of its groups' policies.
	approval := false
	if !admin {
		envs, _, err := m.Fleets.Accessible(ctx, u, "operator")
		if err != nil || !envs[in.EnvironmentID] {
			return Deployment{}, &problem{403, "You need operator access to " + env.name + " through an environment group"}
		}
		rules, err := m.Fleets.SelfService(ctx, in.EnvironmentID)
		if err != nil {
			return Deployment{}, errors.New("Could not read the guardrails")
		}
		switch {
		case rules.Disabled:
			return Deployment{}, &problem{403, "Self-service deployments are turned off for " + env.name}
		case len(rules.AllowedCatalogs) > 0 && !contains(rules.AllowedCatalogs, catalogName):
			return Deployment{}, &problem{403, "The " + catalogName + " catalog is not allowed on " + env.name}
		case rules.NamePrefix != "" && !strings.HasPrefix(in.Name, rules.NamePrefix):
			return Deployment{}, fmt.Errorf("Names on %s must start with %s", env.name, rules.NamePrefix)
		}
		if rules.MaxPerUser > 0 {
			var n int
			_ = m.DB.QueryRow(ctx, `SELECT count(*) FROM app_deployments WHERE requested_by::text=$1 AND state IN ('pending','active') AND environment_id IN
 (SELECT environment_id FROM `+fleets.MemberRows+` members WHERE group_id IN (SELECT group_id FROM `+fleets.MemberRows+` members WHERE environment_id::text=$2))`, u.ID, in.EnvironmentID).Scan(&n)
			if n >= rules.MaxPerUser {
				return Deployment{}, &problem{403, fmt.Sprintf("You already have %d deployments here, the most allowed", n)}
			}
		}
		approval = rules.RequireApproval
	}
	values, err := resolve(t, presets, in.Values, admin)
	if err != nil {
		return Deployment{}, err
	}
	rendered, err := Render(t.Definition, values)
	if err != nil {
		return Deployment{}, err
	}
	var findings []fleets.Finding
	if t.Kind == "kubernetes" {
		objects, err := fleets.ParseManifests(rendered, in.Namespace)
		if err != nil {
			return Deployment{}, err
		}
		findings, err = m.Fleets.CheckManifests(ctx, in.EnvironmentID, objects)
		if err != nil {
			return Deployment{}, err
		}
	} else if findings, err = m.Fleets.Check(ctx, in.EnvironmentID, "compose", rendered); err != nil {
		return Deployment{}, err
	}
	if len(findings) > 0 {
		msgs := []string{}
		for _, f := range findings {
			msgs = append(msgs, strings.TrimSpace(f.Resource+": "+f.Message))
		}
		return Deployment{}, errors.New("Blocked by governance policy: " + strings.Join(msgs, "; "))
	}
	if t.Kind == "compose" {
		if _, found, err := m.Stacks.Saved(ctx, in.EnvironmentID, in.Name); err != nil || found {
			return Deployment{}, &problem{409, "A stack named " + in.Name + " already exists on " + env.name}
		}
	}
	b, _ := json.Marshal(stored{values, rendered})
	state := "active"
	if approval {
		state = "pending"
	}
	id := platform.ID()
	var catalog any
	if in.CatalogID != "" {
		catalog = in.CatalogID
	}
	if _, err = m.DB.Exec(ctx, `INSERT INTO app_deployments(id,template_id,template_title,kind,catalog_id,environment_id,name,namespace,parameters,rendered,state,requested_by,requested_by_name)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,'',$10,$11,$12)`, id, t.ID, t.Title, t.Kind, catalog, in.EnvironmentID, in.Name, in.Namespace, m.Vault.Seal(string(b)), state, u.ID, u.Username); err != nil {
		return Deployment{}, &problem{409, "An application named " + in.Name + " is already deployed or waiting there"}
	}
	if !approval {
		if err = m.start(ctx, id, u); err != nil {
			_, _ = m.DB.Exec(ctx, `UPDATE app_deployments SET state='removed',note=$2,updated_at=now() WHERE id::text=$1`, id, err.Error())
			return Deployment{}, err
		}
	}
	return m.get(ctx, id)
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// executor is who an execution runs as: administrators themselves; for
// self-service, the administrator who published the catalog.
func (m *Module) executor(ctx context.Context, requester platform.User, catalogID string) (platform.User, error) {
	if requester.Role == "admin" {
		return requester, nil
	}
	return m.publisher(ctx, catalogID)
}

func (m *Module) open(ctx context.Context, id string) (Deployment, stored, error) {
	d, err := m.get(ctx, id)
	if err != nil {
		return d, stored{}, err
	}
	var sealed string
	if err = m.DB.QueryRow(ctx, `SELECT parameters FROM app_deployments WHERE id::text=$1`, id).Scan(&sealed); err != nil {
		return d, stored{}, err
	}
	raw, err := m.Vault.Open(sealed)
	if err != nil {
		return d, stored{}, errors.New("Could not decrypt the deployment")
	}
	var s stored
	return d, s, json.Unmarshal([]byte(raw), &s)
}

// start deploys: a Compose stack through the stacks module, or the
// manifest's objects through a template.kubernetes execution.
func (m *Module) start(ctx context.Context, id string, requester platform.User) error {
	d, s, err := m.open(ctx, id)
	if err != nil {
		return err
	}
	runAs, err := m.executor(ctx, requester, d.CatalogID)
	if err != nil {
		return err
	}
	label := d.TemplateTitle + " · " + d.Name + " on " + d.Environment
	if runAs.Username != d.RequestedBy {
		label += " · requested by " + d.RequestedBy
	}
	var jobID string
	if d.Kind == "compose" {
		if err = m.Stacks.SaveDefinition(ctx, d.EnvironmentID, d.Name, s.Rendered, requester); err != nil {
			return err
		}
		var stackID string
		if err = m.DB.QueryRow(ctx, `SELECT id::text FROM stacks WHERE environment_id::text=$1 AND name=$2`, d.EnvironmentID, d.Name).Scan(&stackID); err != nil {
			return err
		}
		prepared, err := m.Stacks.PrepareProcedure(ctx, stackID, "deploy")
		if err != nil {
			return err
		}
		job, err := m.Jobs.Enqueue(ctx, runAs, prepared.Kind, prepared.Resource, label, prepared.Payload)
		if err != nil {
			return err
		}
		jobID = job.ID
	} else {
		objects, err := fleets.ParseManifests(s.Rendered, d.Namespace)
		if err != nil {
			return err
		}
		payload := kubeJob{Action: "apply", EnvironmentID: d.EnvironmentID}
		if !hasNamespace(objects, d.Namespace) {
			payload.Objects = append(payload.Objects, map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": d.Namespace}})
		}
		for _, o := range objects {
			payload.Objects = append(payload.Objects, o.Object)
		}
		job, err := m.Jobs.Enqueue(ctx, runAs, "template.kubernetes", "kubernetes:"+d.EnvironmentID+":"+d.Namespace+"/"+d.Name, label, payload)
		if err != nil {
			return err
		}
		jobID = job.ID
	}
	_, err = m.DB.Exec(ctx, `UPDATE app_deployments SET state='active',job_id=$2,rendered=$3,updated_at=now() WHERE id::text=$1`, id, jobID, m.Vault.Seal(s.Rendered))
	return err
}

func hasNamespace(objects []fleets.Manifest, ns string) bool {
	for _, o := range objects {
		if o.Kind == "Namespace" && o.Name == ns {
			return true
		}
	}
	return ns == "default"
}

func (m *Module) executeKubernetes(ctx context.Context, raw json.RawMessage, out io.Writer) error {
	var in kubeJob
	if err := json.Unmarshal(raw, &in); err != nil || in.EnvironmentID == "" {
		return errors.New("Invalid Kubernetes execution")
	}
	if m.Apply == nil || m.Delete == nil {
		return errors.New("Kubernetes deployments are unavailable")
	}
	if in.Action == "delete" {
		return m.Delete(ctx, in.EnvironmentID, in.Objects, out)
	}
	return m.Apply(ctx, in.EnvironmentID, in.Objects, out)
}

const deploymentColumns = `d.id::text,d.template_id,d.template_title,d.kind,coalesce(d.catalog_id::text,''),d.environment_id::text,e.name,d.name,d.namespace,d.state,
 coalesce(d.job_id::text,''),coalesce(j.state,''),d.requested_by_name,d.decided_by,d.note,d.created_at,d.updated_at
 FROM app_deployments d JOIN environments e ON e.id=d.environment_id LEFT JOIN jobs j ON j.id=d.job_id`

func scanDeployment(row interface{ Scan(...any) error }) (Deployment, error) {
	var d Deployment
	err := row.Scan(&d.ID, &d.TemplateID, &d.TemplateTitle, &d.Kind, &d.CatalogID, &d.EnvironmentID, &d.Environment, &d.Name, &d.Namespace, &d.State,
		&d.JobID, &d.Execution, &d.RequestedBy, &d.DecidedBy, &d.Note, &d.CreatedAt, &d.UpdatedAt)
	return d, err
}

func (m *Module) get(ctx context.Context, id string) (Deployment, error) {
	return scanDeployment(m.DB.QueryRow(ctx, `SELECT `+deploymentColumns+` WHERE d.id::text=$1`, id))
}

// listDeployments shows people their own deployments; administrators see
// everyone's.
func (m *Module) listDeployments(w http.ResponseWriter, r *http.Request) {
	u := platform.CurrentUser(r)
	where, args := ` WHERE d.state<>'removed' OR d.updated_at>now()-interval '7 days' ORDER BY d.created_at DESC LIMIT 500`, []any{}
	if u.Role != "admin" {
		where, args = ` WHERE d.requested_by::text=$1 AND (d.state<>'removed' OR d.updated_at>now()-interval '7 days') ORDER BY d.created_at DESC LIMIT 500`, []any{u.ID}
	}
	rows, err := m.DB.Query(r.Context(), `SELECT `+deploymentColumns+where, args...)
	if err != nil {
		platform.Error(w, 500, "Could not load deployments")
		return
	}
	defer rows.Close()
	out := []Deployment{}
	for rows.Next() {
		d, err := scanDeployment(rows)
		if err != nil {
			platform.Error(w, 500, "Could not read deployments")
			return
		}
		out = append(out, d)
	}
	platform.JSON(w, 200, out)
}

// owned loads a deployment its requester or an administrator may change.
func (m *Module) owned(w http.ResponseWriter, r *http.Request) (Deployment, bool) {
	u := platform.CurrentUser(r)
	d, err := m.get(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Deployment not found")
		return d, false
	}
	var requester string
	_ = m.DB.QueryRow(r.Context(), `SELECT coalesce(requested_by::text,'') FROM app_deployments WHERE id::text=$1`, d.ID).Scan(&requester)
	if u.Role != "admin" && requester != u.ID {
		platform.Error(w, 404, "Deployment not found")
		return d, false
	}
	return d, true
}

// removeDeployment withdraws a pending request, or takes an application
// down: Compose down (volumes are kept) and forgetting the stack, or
// deleting the Kubernetes objects it applied.
func (m *Module) removeDeployment(w http.ResponseWriter, r *http.Request) {
	d, ok := m.owned(w, r)
	if !ok {
		return
	}
	d, err := m.RemoveDeployment(r.Context(), platform.CurrentUser(r), d)
	if err != nil {
		platform.Error(w, ErrorStatus(err), err.Error())
		return
	}
	platform.Audit(m.DB, r, "template.remove-deployment", d.ID, "success")
	platform.JSON(w, 200, d)
}

// AddonValues returns the values an add-on deployment was made with, for
// an in-place update to start from. Callers never show them: some are
// secrets.
func (m *Module) AddonValues(ctx context.Context, id string) (map[string]string, error) {
	_, s, err := m.open(ctx, id)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for k, v := range s.Values {
		out[k] = v
	}
	return out, nil
}

// UpdateAddon redeploys an active Core add-on deployment in place with new
// values and the add-on's current definition: the same Stack, name and
// volumes, through the same governance checks as an install. Errors carry
// an HTTP status (ErrorStatus).
func (m *Module) UpdateAddon(ctx context.Context, u platform.User, id string, values map[string]string) (Deployment, error) {
	if u.Role != "admin" {
		return Deployment{}, &problem{403, "Only administrators update add-ons"}
	}
	d, err := m.get(ctx, id)
	if err != nil || !strings.HasPrefix(d.TemplateID, "addon:") {
		return Deployment{}, &problem{404, "Installation not found"}
	}
	if d.State != "active" {
		return Deployment{}, &problem{409, "Only a running installation can be updated"}
	}
	if d.Kind != "compose" {
		return Deployment{}, &problem{400, "Only Compose add-ons update in place"}
	}
	t, ok := Template{}, false
	if m.Addon != nil {
		t, ok = m.Addon(strings.TrimPrefix(d.TemplateID, "addon:"))
	}
	if !ok {
		return Deployment{}, &problem{404, "Add-on not found"}
	}
	resolved, err := resolve(t, nil, values, true)
	if err != nil {
		return Deployment{}, err
	}
	rendered, err := Render(t.Definition, resolved)
	if err != nil {
		return Deployment{}, err
	}
	findings, err := m.Fleets.Check(ctx, d.EnvironmentID, "compose", rendered)
	if err != nil {
		return Deployment{}, err
	}
	if len(findings) > 0 {
		msgs := []string{}
		for _, f := range findings {
			msgs = append(msgs, strings.TrimSpace(f.Resource+": "+f.Message))
		}
		return Deployment{}, errors.New("Blocked by governance policy: " + strings.Join(msgs, "; "))
	}
	b, _ := json.Marshal(stored{resolved, rendered})
	if _, err := m.DB.Exec(ctx, `UPDATE app_deployments SET parameters=$2, template_title=$3, updated_at=now() WHERE id::text=$1`, id, m.Vault.Seal(string(b)), t.Title); err != nil {
		return Deployment{}, err
	}
	if err := m.start(ctx, id, u); err != nil {
		return Deployment{}, err
	}
	return m.get(ctx, id)
}

// Deployment loads one deployment.
func (m *Module) Deployment(ctx context.Context, id string) (Deployment, error) {
	return m.get(ctx, id)
}

// RemoveDeployment withdraws or takes down a deployment; the caller checks
// that u is its requester or an administrator, and audits.
func (m *Module) RemoveDeployment(ctx context.Context, u platform.User, d Deployment) (Deployment, error) {
	switch d.State {
	case "pending":
		_, _ = m.DB.Exec(ctx, `UPDATE app_deployments SET state='removed',note='Withdrawn',updated_at=now() WHERE id::text=$1`, d.ID)
	case "active":
		if u.Role != "admin" {
			// The person must still operate the environment.
			envs, _, err := m.Fleets.Accessible(ctx, u, "operator")
			if err != nil || !envs[d.EnvironmentID] {
				return d, &problem{403, "You no longer have operator access to " + d.Environment}
			}
		}
		runAs, err := m.executor(ctx, u, d.CatalogID)
		if err != nil {
			return d, &problem{400, err.Error()}
		}
		label := d.TemplateTitle + " · remove " + d.Name + " from " + d.Environment
		var jobID string
		if d.Kind == "compose" {
			var stackID string
			if err = m.DB.QueryRow(ctx, `SELECT id::text FROM stacks WHERE environment_id::text=$1 AND name=$2`, d.EnvironmentID, d.Name).Scan(&stackID); err == nil {
				prepared, err := m.Stacks.PrepareProcedure(ctx, stackID, "down")
				if err != nil {
					return d, &problem{400, err.Error()}
				}
				job, err := m.Jobs.Enqueue(ctx, runAs, prepared.Kind, prepared.Resource, label, prepared.Payload)
				if err != nil {
					return d, &problem{409, err.Error()}
				}
				jobID = job.ID
				_ = m.Stacks.Forget(ctx, d.EnvironmentID, d.Name, u)
			}
		} else {
			_, s, err := m.open(ctx, d.ID)
			if err != nil {
				return d, &problem{500, err.Error()}
			}
			objects, err := fleets.ParseManifests(s.Rendered, d.Namespace)
			if err != nil {
				return d, &problem{500, err.Error()}
			}
			payload := kubeJob{Action: "delete", EnvironmentID: d.EnvironmentID}
			for _, o := range objects {
				payload.Objects = append(payload.Objects, o.Object)
			}
			job, err := m.Jobs.Enqueue(ctx, runAs, "template.kubernetes", "kubernetes:"+d.EnvironmentID+":"+d.Namespace+"/"+d.Name, label, payload)
			if err != nil {
				return d, &problem{409, err.Error()}
			}
			jobID = job.ID
		}
		var job any
		if jobID != "" {
			job = jobID
		}
		_, _ = m.DB.Exec(ctx, `UPDATE app_deployments SET state='removed',job_id=coalesce($2,job_id),note='Removed by '||$3,updated_at=now() WHERE id::text=$1`, d.ID, job, u.Username)
	default:
		return d, &problem{409, "This deployment is already " + d.State}
	}
	return m.get(ctx, d.ID)
}

func (m *Module) approve(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	d, err := m.get(r.Context(), r.PathValue("id"))
	if err != nil || d.State != "pending" {
		platform.Error(w, 409, "Only pending deployments can be approved")
		return
	}
	u := platform.CurrentUser(r)
	if err = m.start(r.Context(), d.ID, u); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	_, _ = m.DB.Exec(r.Context(), `UPDATE app_deployments SET decided_by=$2 WHERE id::text=$1`, d.ID, u.Username)
	platform.Audit(m.DB, r, "template.approve", d.ID, "success")
	d, _ = m.get(r.Context(), d.ID)
	platform.JSON(w, 202, d)
}

func (m *Module) reject(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct {
		Note string `json:"note"`
	}
	if r.ContentLength != 0 && !platform.Decode(w, r, &in) {
		return
	}
	u := platform.CurrentUser(r)
	tag, err := m.DB.Exec(r.Context(), `UPDATE app_deployments SET state='rejected',decided_by=$2,note=$3,updated_at=now() WHERE id::text=$1 AND state='pending'`, r.PathValue("id"), u.Username, strings.TrimSpace(in.Note))
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 409, "Only pending deployments can be rejected")
		return
	}
	platform.Audit(m.DB, r, "template.reject", r.PathValue("id"), "success")
	d, _ := m.get(r.Context(), r.PathValue("id"))
	platform.JSON(w, 200, d)
}
