package pangolin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"wemanageit/internal/platform"
)

const adapterSchema = `ALTER TABLE pangolin_connections ADD COLUMN IF NOT EXISTS profile jsonb;
CREATE TABLE IF NOT EXISTS pangolin_operations(id uuid PRIMARY KEY,connection_id uuid NOT NULL REFERENCES pangolin_connections(id) ON DELETE CASCADE,kind text NOT NULL,
 subject text NOT NULL DEFAULT '',state text NOT NULL DEFAULT 'running',steps jsonb NOT NULL DEFAULT '[]',error text NOT NULL DEFAULT '',actor text NOT NULL DEFAULT '',
 started_at timestamptz NOT NULL DEFAULT now(),finished_at timestamptz);
CREATE INDEX IF NOT EXISTS pangolin_operations_connection ON pangolin_operations(connection_id,started_at DESC);`

// The Integration API versions WeManageIt speaks. Pangolin serves one API
// version, v1; releases differ in which routes exist, so the adapter checks
// routes instead of assuming a release.
const (
	APIVersion = "v1"
	// RoutesPublic names public resources /public-resource (with
	// /resource kept as an alias); RoutesLegacy has only /resource.
	RoutesPublic = "public-resource"
	RoutesLegacy = "resource"
)

// Profile is what a connection's API offers: its route family, the edition
// it appears to be, and each capability's state.
type Profile struct {
	API          string       `json:"api"`
	Routes       string       `json:"routes"`
	Edition      string       `json:"edition"`
	EditionBasis string       `json:"editionBasis"`
	Capabilities []Capability `json:"capabilities"`
	At           time.Time    `json:"at"`
}

// Capability is one thing WeManageIt may do through the API: available,
// denied (the key lacks the permission), unsupported (this release has no
// such route), edition (the edition or license does not include it) or
// unchecked (only a change would tell, so it is checked when used).
type Capability struct {
	Name   string `json:"name"`
	Label  string `json:"label"`
	State  string `json:"state"`
	Detail string `json:"detail"`
}

// UnsupportedError explains why an operation cannot run and what to do.
type UnsupportedError struct {
	Operation string
	State     string
	Detail    string
}

func (e *UnsupportedError) Error() string {
	switch e.State {
	case "denied":
		return e.Operation + " needs a permission the API key lacks: " + e.Detail + ". Edit the key in Pangolin under Organization → API Keys."
	case "edition":
		return e.Operation + " is not part of this Pangolin edition or license: " + e.Detail
	case "unsupported":
		return e.Operation + " needs a newer Pangolin release: " + e.Detail
	}
	return e.Operation + " is not available: " + e.Detail
}

// probes are the reads that tell what a key may do. Each is read-only.
var probes = []struct{ name, label, path string }{
	{"sites", "Read sites", "/org/{org}/sites?pageSize=1"},
	{"resources", "Read public resources", "/org/{org}/{resources}?pageSize=1"},
	{"privateResources", "Read private resources", "/org/{org}/private-resources?pageSize=1"},
	{"domains", "Read domains", "/org/{org}/domains?limit=1"},
	{"roles", "Read roles", "/org/{org}/roles?pageSize=1"},
	{"healthChecks", "Read health checks", "/org/{org}/health-checks?limit=1"},
	{"actionLogs", "Read the action audit log", "/org/{org}/logs/action?limit=1"},
	{"blueprints", "Read and apply blueprints", "/org/{org}/blueprints?limit=1"},
	// Generates site credentials without creating a site: it tells whether
	// the key may create sites.
	{"createSites", "Create sites", "/org/{org}/pick-site-defaults"},
}

// changes cannot be probed without changing something.
var changes = []struct{ name, label string }{
	{"publish", "Create and update public resources and targets"},
	{"accessPolicy", "Change resource access (SSO, roles, blocking)"},
}

// Discover checks which route family and capabilities a connection has.
func (c *Client) Discover(ctx context.Context, conn Connection) (Profile, error) {
	p := Profile{API: APIVersion, Capabilities: []Capability{}, At: time.Now().UTC()}
	org := url.PathEscape(conn.OrgID)
	switch err := c.Get(ctx, "/org/"+org+"/public-resources?pageSize=1", nil); {
	case err == nil || isStatus(err, 403):
		p.Routes = RoutesPublic
	case isStatus(err, 404):
		if err := c.Get(ctx, "/org/"+org+"/resources?pageSize=1", nil); err != nil && !isStatus(err, 403) {
			return p, fmt.Errorf("This Pangolin has neither /public-resources nor /resources; WeManageIt supports the %s Integration API with either: %w", APIVersion, err)
		}
		p.Routes = RoutesLegacy
	default:
		return p, err
	}
	licensed := ""
	for _, probe := range probes {
		path := strings.NewReplacer("{org}", org, "{resources}", p.Routes+"s").Replace(probe.path)
		capability := Capability{Name: probe.name, Label: probe.label, State: "available", Detail: "Allowed"}
		if err := c.Get(ctx, path, nil); err != nil {
			capability.State, capability.Detail = classify(err)
		}
		if probe.name == "actionLogs" {
			licensed = capability.State
		}
		p.Capabilities = append(p.Capabilities, capability)
	}
	for _, change := range changes {
		p.Capabilities = append(p.Capabilities, Capability{Name: change.name, Label: change.label, State: "unchecked", Detail: "Checked when first used, since only a change would tell"})
	}
	// Editions are told apart by what they serve, not assumed: Cloud by
	// its address, Enterprise by the audit log only licensed editions keep.
	host := ""
	if u, err := url.Parse(conn.URL); err == nil {
		host = u.Hostname()
	}
	switch {
	case host == "api.pangolin.net":
		p.Edition, p.EditionBasis = "Cloud", "The Integration API is Pangolin Cloud's"
	case licensed == "available":
		p.Edition, p.EditionBasis = "Enterprise", "The action audit log, a licensed feature, is available"
	case licensed == "edition":
		p.Edition, p.EditionBasis = "Community", "The action audit log needs a license this installation lacks"
	default:
		p.Edition, p.EditionBasis = "Unknown", "Could not tell: the key may not read the action audit log"
	}
	return p, nil
}

// classify reads why a probe failed.
func classify(err error) (string, string) {
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		lower := strings.ToLower(apiErr.Message)
		switch {
		case apiErr.Status == 403 && (strings.Contains(lower, "license") || strings.Contains(lower, "subscription") || strings.Contains(lower, "tier") || strings.Contains(lower, "plan")):
			return "edition", apiErr.Message
		case apiErr.Status == 403:
			return "denied", "The key may not use " + apiErr.Path
		case apiErr.Status == 404 || apiErr.Status == 405:
			return "unsupported", "This release has no " + apiErr.Path
		}
	}
	return "failed", err.Error()
}

func isStatus(err error, status int) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.Status == status
}

// Require returns an error explaining why a capability cannot be used,
// or nil when it is available or not yet checked.
func (p *Profile) Require(name, operation string) error {
	for _, capability := range p.Capabilities {
		if capability.Name == name && capability.State != "available" && capability.State != "unchecked" {
			return &UnsupportedError{Operation: operation, State: capability.State, Detail: capability.Detail}
		}
	}
	return nil
}

// Resources is the path segment for public resources on this release.
func (p *Profile) Resources() string {
	if p.Routes == RoutesLegacy {
		return RoutesLegacy
	}
	return RoutesPublic
}

// Explain turns a refused change into an actionable error.
func Explain(operation string, err error) error {
	state, detail := classify(err)
	if state == "failed" {
		return err
	}
	return &UnsupportedError{Operation: operation, State: state, Detail: detail}
}

// Profile reads a connection's last profile, discovering it when there is
// none.
func (m *Module) Profile(ctx context.Context, c *Client, conn Connection) (Profile, error) {
	var raw []byte
	_ = m.DB.QueryRow(ctx, `SELECT profile FROM pangolin_connections WHERE id::text=$1`, conn.ID).Scan(&raw)
	var p Profile
	if raw != nil && json.Unmarshal(raw, &p) == nil && p.Routes != "" {
		return p, nil
	}
	return m.discover(ctx, c, conn)
}

func (m *Module) discover(ctx context.Context, c *Client, conn Connection) (Profile, error) {
	p, err := c.Discover(ctx, conn)
	if err != nil {
		return p, err
	}
	raw, _ := json.Marshal(p)
	_, err = m.DB.Exec(ctx, `UPDATE pangolin_connections SET profile=$2 WHERE id::text=$1`, conn.ID, raw)
	return p, err
}

func (m *Module) capabilities(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	c, conn, err := m.Connect(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
	defer cancel()
	p, err := m.discover(ctx, c, conn)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	platform.Audit(m.DB, r, "pangolin.connection.capabilities", conn.ID, "success")
	platform.JSON(w, 200, p)
}

// Operation is a change of several steps recorded as it happens, so an
// interrupted or failed one can be undone: each object it created is
// removed in reverse order.
type Operation struct {
	ID           string     `json:"id"`
	ConnectionID string     `json:"connectionId"`
	Kind         string     `json:"kind"`
	Subject      string     `json:"subject"`
	State        string     `json:"state"`
	Steps        []Step     `json:"steps"`
	Error        string     `json:"error"`
	Actor        string     `json:"actor"`
	StartedAt    time.Time  `json:"startedAt"`
	FinishedAt   *time.Time `json:"finishedAt"`
	m            *Module
}

// Step is one change: what it did, and how to undo it (a DELETE path), if
// it created something.
type Step struct {
	Action string    `json:"action"`
	Object string    `json:"object"`
	ID     string    `json:"id"`
	Undo   string    `json:"undo"`
	At     time.Time `json:"at"`
	Undone bool      `json:"undone"`
}

// Begin records a new operation.
func (m *Module) Begin(ctx context.Context, connectionID, kind, subject, actor string) (*Operation, error) {
	op := &Operation{ID: platform.ID(), ConnectionID: connectionID, Kind: kind, Subject: subject, State: "running", Steps: []Step{}, Actor: actor, StartedAt: time.Now().UTC(), m: m}
	_, err := m.DB.Exec(ctx, `INSERT INTO pangolin_operations(id,connection_id,kind,subject,actor,started_at) VALUES($1,$2,$3,$4,$5,$6)`, op.ID, connectionID, kind, subject, actor, op.StartedAt)
	return op, err
}

// Record keeps a step as soon as it happened.
func (op *Operation) Record(ctx context.Context, step Step) error {
	step.At = time.Now().UTC()
	op.Steps = append(op.Steps, step)
	raw, _ := json.Marshal(op.Steps)
	_, err := op.m.DB.Exec(context.WithoutCancel(ctx), `UPDATE pangolin_operations SET steps=$2 WHERE id=$1`, op.ID, raw)
	return err
}

// Finish ends the operation: done, or failed with its error.
func (op *Operation) Finish(ctx context.Context, err error) {
	op.State = "done"
	if err != nil {
		op.State, op.Error = "failed", err.Error()
	}
	_, _ = op.m.DB.Exec(context.WithoutCancel(ctx), `UPDATE pangolin_operations SET state=$2,error=$3,finished_at=now() WHERE id=$1`, op.ID, op.State, op.Error)
}

// Interrupted marks operations a restart cut short, so they can be undone.
func (m *Module) Interrupted(ctx context.Context) error {
	_, err := m.DB.Exec(ctx, `UPDATE pangolin_operations SET state='interrupted',error='Core stopped before the operation finished',finished_at=now() WHERE state='running'`)
	return err
}

// Undo removes what a failed or interrupted operation created, newest
// first; objects already gone count as removed.
func (m *Module) Undo(ctx context.Context, id string) (Operation, error) {
	op, err := m.operation(ctx, id)
	if err != nil {
		return op, err
	}
	if op.State != "failed" && op.State != "interrupted" {
		return op, errors.New("Only failed or interrupted operations are undone")
	}
	c, _, err := m.Connect(ctx, op.ConnectionID)
	if err != nil {
		return op, err
	}
	var problems []string
	for i := len(op.Steps) - 1; i >= 0; i-- {
		step := &op.Steps[i]
		if step.Undo == "" || step.Undone {
			continue
		}
		if err := c.Do(ctx, "DELETE", step.Undo, nil, nil); err != nil && !isStatus(err, 404) {
			problems = append(problems, step.Object+" "+step.ID+": "+err.Error())
			continue
		}
		step.Undone = true
		// What is gone is no longer managed.
		_, _ = m.DB.Exec(ctx, `DELETE FROM pangolin_managed WHERE connection_id::text=$1 AND kind=$2 AND external_id=$3`, op.ConnectionID, step.Object, step.ID)
	}
	raw, _ := json.Marshal(op.Steps)
	op.State = "undone"
	if len(problems) > 0 {
		op.State, op.Error = "failed", "Could not undo: "+strings.Join(problems, "; ")
	}
	_, err = m.DB.Exec(ctx, `UPDATE pangolin_operations SET steps=$2,state=$3,error=$4 WHERE id=$1`, op.ID, raw, op.State, op.Error)
	if len(problems) > 0 {
		return op, errors.New(op.Error)
	}
	return op, err
}

func (m *Module) operation(ctx context.Context, id string) (Operation, error) {
	var op Operation
	var steps []byte
	err := m.DB.QueryRow(ctx, `SELECT id::text,connection_id::text,kind,subject,state,steps,error,actor,started_at,finished_at FROM pangolin_operations WHERE id::text=$1`, id).
		Scan(&op.ID, &op.ConnectionID, &op.Kind, &op.Subject, &op.State, &steps, &op.Error, &op.Actor, &op.StartedAt, &op.FinishedAt)
	if err != nil {
		return op, errors.New("Operation not found")
	}
	_ = json.Unmarshal(steps, &op.Steps)
	return op, nil
}

func (m *Module) operations(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT id::text FROM pangolin_operations WHERE connection_id::text=$1 ORDER BY started_at DESC LIMIT 50`, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 500, "Could not load operations")
		return
	}
	ids := []string{}
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	out := []Operation{}
	for _, id := range ids {
		if op, err := m.operation(r.Context(), id); err == nil {
			out = append(out, op)
		}
	}
	platform.JSON(w, 200, out)
}

func (m *Module) undo(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	op, err := m.Undo(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Audit(m.DB, r, "pangolin.operation.undo", r.PathValue("id"), "failure")
		platform.Error(w, 409, err.Error())
		return
	}
	platform.Audit(m.DB, r, "pangolin.operation.undo", op.ID, "success")
	platform.JSON(w, 200, op)
}
