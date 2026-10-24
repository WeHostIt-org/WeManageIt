package compliance

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

// Policy is a rule in CEL, evaluated at admission and continuously.
type Policy struct {
	ID          string          `json:"id"`
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Workspace   string          `json:"workspaceId,omitempty"`
	Subjects    []string        `json:"subjects"`
	Selector    Selector        `json:"selector"`
	Expr        string          `json:"expr"`
	Message     string          `json:"message"`
	Params      map[string]any  `json:"params"`
	Severity    string          `json:"severity"`
	Admission   string          `json:"admission"`
	Continuous  bool            `json:"continuous"`
	Enabled     bool            `json:"enabled"`
	Origin      string          `json:"origin"`
	Template    string          `json:"template,omitempty"`
	Approval    PolicyApproval  `json:"approval"`
	Controls    []ControlRef    `json:"controls"`
	Version     int             `json:"version"`
	UpdatedAt   time.Time       `json:"updatedAt"`
	UpdatedBy   string          `json:"updatedBy"`
	Open        int             `json:"openFindings"`
	Versions    []PolicyVersion `json:"versions,omitempty"`
	// ReadOnly marks Fleets and Kubernetes rules shown as sources, and
	// policies a Resource Sync owns.
	ReadOnly bool   `json:"readOnly"`
	Owner    string `json:"owner,omitempty"`
}

// PolicyApproval says who approves changes an approve-mode policy holds.
type PolicyApproval struct {
	Groups       []string `json:"groups,omitempty"`
	Roles        []string `json:"roles,omitempty"`
	DisallowSelf *bool    `json:"disallowSelf,omitempty"`
	WaiverDays   int      `json:"waiverDays,omitempty"`
	Workspace    string   `json:"workspaceId,omitempty"`
}

// PolicyVersion is a saved version of a policy.
type PolicyVersion struct {
	Version int             `json:"version"`
	At      time.Time       `json:"at"`
	Actor   string          `json:"actor"`
	Body    json.RawMessage `json:"body"`
}

// PolicyInput creates or changes a policy; Template fills what is empty.
type PolicyInput struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Workspace   string         `json:"workspaceId"`
	Template    string         `json:"template"`
	Subjects    []string       `json:"subjects"`
	Selector    Selector       `json:"selector"`
	Expr        string         `json:"expr"`
	Message     string         `json:"message"`
	Params      map[string]any `json:"params"`
	Severity    string         `json:"severity"`
	Admission   string         `json:"admission"`
	Continuous  *bool          `json:"continuous"`
	Enabled     *bool          `json:"enabled"`
	Approval    PolicyApproval `json:"approval"`
	Controls    []ControlRef   `json:"controls"`
	Version     int            `json:"version"`
}

const policyColumns = `id::text,name,description,COALESCE(workspace_id::text,''),subjects,selector,expr,message,params,severity,admission,continuous,enabled,origin,template,approval,controls,version,updated_at,updated_by`

func scanPolicy(row pgx.Row) (Policy, error) {
	var p Policy
	var sel, params, approval, controls []byte
	err := row.Scan(&p.ID, &p.Name, &p.Description, &p.Workspace, &p.Subjects, &sel, &p.Expr, &p.Message, &params, &p.Severity, &p.Admission, &p.Continuous, &p.Enabled,
		&p.Origin, &p.Template, &approval, &controls, &p.Version, &p.UpdatedAt, &p.UpdatedBy)
	if err != nil {
		return p, err
	}
	_ = json.Unmarshal(sel, &p.Selector)
	p.Params = map[string]any{}
	_ = json.Unmarshal(params, &p.Params)
	_ = json.Unmarshal(approval, &p.Approval)
	p.Controls = []ControlRef{}
	_ = json.Unmarshal(controls, &p.Controls)
	p.ReadOnly = p.Origin == "gitops"
	return p, nil
}

func (m *Module) loadPolicy(ctx context.Context, id string) (Policy, error) {
	return scanPolicy(m.DB.QueryRow(ctx, `SELECT `+policyColumns+` FROM compliance_policies WHERE id::text=$1`, id))
}

func (m *Module) loadPolicies(ctx context.Context, enabledOnly bool) ([]Policy, error) {
	rows, err := m.DB.Query(ctx, `SELECT `+policyColumns+` FROM compliance_policies WHERE ($1=false OR enabled) ORDER BY name`, enabledOnly)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Policy{}
	for rows.Next() {
		p, err := scanPolicy(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// checkID is a policy's check ID in findings and results.
func (p Policy) checkID() string { return "policy." + p.ID }

var policyName = regexp.MustCompile(`^[\pL\pN][\pL\pN .,:()/'_-]{1,99}$`)

// normalizePolicy applies a template and validates a policy: the CEL
// compiles and runs against a sample input of every subject.
func (m *Module) normalizePolicy(ctx context.Context, in *PolicyInput) error {
	if in.Template != "" {
		t, ok := templateByID(in.Template)
		if !ok {
			return errors.New("Unknown template")
		}
		if in.Expr == "" {
			in.Expr = t.Expr
		}
		if in.Message == "" {
			in.Message = t.Message
		}
		if len(in.Subjects) == 0 {
			in.Subjects = t.Subjects
		}
		if in.Severity == "" {
			in.Severity = t.Severity
		}
		if in.Admission == "" {
			in.Admission = t.Admission
		}
		if in.Description == "" {
			in.Description = t.Description
		}
		if in.Name == "" {
			in.Name = t.Name
		}
		if in.Controls == nil {
			in.Controls = t.Controls
		}
		params := map[string]any{}
		for k, v := range t.Params {
			params[k] = v
		}
		for k, v := range in.Params {
			params[k] = v
		}
		in.Params = params
	}
	in.Name = strings.TrimSpace(in.Name)
	if !policyName.MatchString(in.Name) {
		return errors.New("Use a name of 2–100 letters, digits and simple punctuation")
	}
	if len(in.Description) > 4000 {
		return errors.New("The description is limited to 4000 characters")
	}
	if len(in.Subjects) == 0 {
		return errors.New("Choose what the policy applies to")
	}
	for _, s := range in.Subjects {
		if !slices.Contains(Subjects, s) {
			return fmt.Errorf("Unknown subject %s", s)
		}
	}
	if in.Severity == "" {
		in.Severity = "medium"
	}
	if !slices.Contains(severities, in.Severity) {
		return errors.New("Unknown severity")
	}
	if in.Admission == "" {
		in.Admission = "audit"
	}
	if !slices.Contains([]string{"off", "audit", "warn", "approve", "enforce"}, in.Admission) {
		return errors.New("Admission is off, audit, warn, approve or enforce")
	}
	if in.Params == nil {
		in.Params = map[string]any{}
	}
	if len(jsonb(in.Params)) > 16<<10 {
		return errors.New("Parameters are limited to 16 KiB")
	}
	if in.Controls == nil {
		in.Controls = []ControlRef{}
	}
	for _, c := range in.Controls {
		var ok bool
		_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM compliance_controls WHERE framework_id=$1 AND control=$2)`, c.Framework, c.Control).Scan(&ok)
		if !ok || (c.Strength != "direct" && c.Strength != "partial") {
			return fmt.Errorf("Unknown control %s %s", c.Framework, c.Control)
		}
	}
	if _, err := Compile(in.Expr, "bool"); err != nil {
		return err
	}
	if in.Message != "" {
		if _, err := Compile(in.Message, "string"); err != nil {
			return fmt.Errorf("Message: %w", err)
		}
	}
	for _, s := range in.Subjects {
		sample := samples[s]
		if _, err := m.EvalBool(ctx, in.Expr, Vars{Input: sample, Params: in.Params, Env: map[string]any{"id": "", "name": "sample", "tags": []any{}}, Actor: map[string]any{"role": "operator"}, Asset: sample}); err != nil {
			return fmt.Errorf("On a sample %s input: %w", s, err)
		}
	}
	if in.Admission == "approve" && in.Approval.WaiverDays == 0 {
		in.Approval.WaiverDays = 30
	}
	if in.Approval.WaiverDays < 0 || in.Approval.WaiverDays > 365 {
		return errors.New("Approved changes are waived for 1–365 days")
	}
	return nil
}

// canWrite: administrators write any policy; workspace administrators
// write their workspace's policies, limited to workspace subjects.
func (m *Module) canWrite(ctx context.Context, u platform.User, workspace string, subjects []string) bool {
	if u.Role == "admin" {
		return true
	}
	if workspace == "" || u.Role != "operator" {
		return false
	}
	for _, s := range subjects {
		if s != "flow" && s != "action" && s != "promotion" {
			return false
		}
	}
	return workspaces.Role(ctx, m.DB, workspace, u) == "admin"
}

func (m *Module) policies(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	ctx := r.Context()
	list, err := m.loadPolicies(ctx, false)
	if err != nil {
		platform.Error(w, 500, "Could not load policies")
		return
	}
	counts := map[string]int{}
	rows, err := m.DB.Query(ctx, `SELECT check_id,count(*) FROM compliance_findings WHERE state='open' AND source='policy' GROUP BY 1`)
	if err == nil {
		for rows.Next() {
			var c string
			var n int
			if rows.Scan(&c, &n) == nil {
				counts[c] = n
			}
		}
		rows.Close()
	}
	for i := range list {
		list[i].Open = counts[list[i].checkID()]
	}
	// Fleets governance policies and Kubernetes admission policies are
	// shown read-only as sources (design §6.6).
	if m.Fleets != nil {
		if sources, err := m.Fleets.Sources(ctx); err == nil {
			list = append(list, sources...)
		}
	}
	platform.JSON(w, 200, list)
}

func (m *Module) policy(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	ctx := r.Context()
	p, err := m.loadPolicy(ctx, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Policy not found")
		return
	}
	_ = m.DB.QueryRow(ctx, `SELECT count(*) FROM compliance_findings WHERE check_id=$1 AND state='open'`, p.checkID()).Scan(&p.Open)
	p.Versions = []PolicyVersion{}
	rows, err := m.DB.Query(ctx, `SELECT version,at,actor,body FROM compliance_policy_versions WHERE policy_id::text=$1 ORDER BY version DESC`, p.ID)
	if err == nil {
		for rows.Next() {
			var v PolicyVersion
			if rows.Scan(&v.Version, &v.At, &v.Actor, &v.Body) == nil {
				p.Versions = append(p.Versions, v)
			}
		}
		rows.Close()
	}
	platform.JSON(w, 200, p)
}

func (m *Module) createPolicy(w http.ResponseWriter, r *http.Request) {
	if !operator(w, r) {
		return
	}
	var in PolicyInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	u := platform.CurrentUser(r)
	if err := m.normalizePolicy(ctx, &in); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if !m.canWrite(ctx, u, in.Workspace, in.Subjects) {
		platform.Error(w, 403, "Administrators write instance policies; workspace administrators write their workspace's Flow, Action and promotion policies")
		return
	}
	p, err := m.savePolicy(ctx, "", in, u.Username, "custom")
	if err != nil {
		if strings.Contains(err.Error(), "duplicate") {
			platform.Error(w, 409, "A policy with this name exists")
			return
		}
		platform.Error(w, 500, "Could not save the policy")
		return
	}
	platform.Audit(m.DB, r, "compliance.policy.save", p.ID, "success")
	m.queueEvaluation(ctx, u, p)
	platform.JSON(w, 201, p)
}

// savePolicy inserts or updates a policy and keeps the version.
func (m *Module) savePolicy(ctx context.Context, id string, in PolicyInput, actor, origin string) (Policy, error) {
	continuous := in.Continuous == nil || *in.Continuous
	enabled := in.Enabled == nil || *in.Enabled
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return Policy{}, err
	}
	defer tx.Rollback(ctx)
	if id == "" {
		id = platform.ID()
		_, err = tx.Exec(ctx, `INSERT INTO compliance_policies(id,name,description,workspace_id,subjects,selector,expr,message,params,severity,admission,continuous,enabled,origin,template,approval,controls,updated_by)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18)`, id, in.Name, in.Description, nullable(in.Workspace), in.Subjects, jsonb(in.Selector), in.Expr, in.Message,
			jsonb(in.Params), in.Severity, in.Admission, continuous, enabled, origin, in.Template, jsonb(in.Approval), jsonb(in.Controls), actor)
	} else {
		var tag interface{ RowsAffected() int64 }
		tag, err = tx.Exec(ctx, `UPDATE compliance_policies SET name=$2,description=$3,subjects=$4,selector=$5,expr=$6,message=$7,params=$8,severity=$9,admission=$10,continuous=$11,
 enabled=$12,approval=$13,controls=$14,template=$15,version=version+1,updated_at=now(),updated_by=$16 WHERE id::text=$1 AND version=$17`, id, in.Name, in.Description, in.Subjects,
			jsonb(in.Selector), in.Expr, in.Message, jsonb(in.Params), in.Severity, in.Admission, continuous, enabled, jsonb(in.Approval), jsonb(in.Controls), in.Template, actor, in.Version)
		if err == nil && tag.RowsAffected() == 0 {
			return Policy{}, errStale
		}
	}
	if err != nil {
		return Policy{}, err
	}
	p, err := scanPolicy(tx.QueryRow(ctx, `SELECT `+policyColumns+` FROM compliance_policies WHERE id=$1`, id))
	if err != nil {
		return p, err
	}
	body, _ := json.Marshal(p)
	if _, err = tx.Exec(ctx, `INSERT INTO compliance_policy_versions(policy_id,version,body,actor) VALUES($1,$2,$3,$4)`, id, p.Version, body, actor); err != nil {
		return p, err
	}
	return p, tx.Commit(ctx)
}

var errStale = errors.New("stale")

func (m *Module) updatePolicy(w http.ResponseWriter, r *http.Request) {
	if !operator(w, r) {
		return
	}
	ctx := r.Context()
	old, err := m.loadPolicy(ctx, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Policy not found")
		return
	}
	if old.ReadOnly {
		platform.Error(w, 409, "A Resource Sync owns this policy; change its file in Git")
		return
	}
	var in PolicyInput
	if !platform.Decode(w, r, &in) {
		return
	}
	u := platform.CurrentUser(r)
	in.Workspace = old.Workspace
	if err := m.normalizePolicy(ctx, &in); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if !m.canWrite(ctx, u, old.Workspace, append(slices.Clone(old.Subjects), in.Subjects...)) {
		platform.Error(w, 403, "You may not change this policy")
		return
	}
	p, err := m.savePolicy(ctx, old.ID, in, u.Username, old.Origin)
	if errors.Is(err, errStale) {
		platform.Error(w, 409, "The policy changed since it was loaded")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not save the policy")
		return
	}
	platform.Audit(m.DB, r, "compliance.policy.save", p.ID, "success")
	m.queueEvaluation(ctx, u, p)
	platform.JSON(w, 200, p)
}

func (m *Module) removePolicy(w http.ResponseWriter, r *http.Request) {
	if !operator(w, r) {
		return
	}
	ctx := r.Context()
	p, err := m.loadPolicy(ctx, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Policy not found")
		return
	}
	u := platform.CurrentUser(r)
	if !m.canWrite(ctx, u, p.Workspace, p.Subjects) {
		platform.Error(w, 403, "You may not delete this policy")
		return
	}
	if p.ReadOnly {
		platform.Error(w, 409, "A Resource Sync owns this policy; remove it from Git")
		return
	}
	if _, err = m.DB.Exec(ctx, `DELETE FROM compliance_policies WHERE id=$1`, p.ID); err != nil {
		platform.Error(w, 500, "Could not delete the policy")
		return
	}
	rows, err := m.DB.Query(ctx, `UPDATE compliance_findings SET state='resolved',resolved_at=now() WHERE check_id=$1 AND state<>'resolved' RETURNING id::text,asset`, p.checkID())
	if err == nil {
		type resolved struct{ id, asset string }
		list := []resolved{}
		for rows.Next() {
			var x resolved
			if rows.Scan(&x.id, &x.asset) == nil {
				list = append(list, x)
			}
		}
		rows.Close()
		for _, x := range list {
			_ = event(ctx, m.DB, x.id, "resolved", u.Username, map[string]any{"why": "policy deleted"})
			m.syncAlert(ctx, x.asset)
		}
	}
	platform.Audit(m.DB, r, "compliance.policy.delete", p.ID, "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func (m *Module) templatesList(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	platform.JSON(w, 200, Templates)
}

// PolicyTest evaluates a draft against a pasted input or the inventory.
type PolicyTest struct {
	Expr      string         `json:"expr"`
	Message   string         `json:"message"`
	Params    map[string]any `json:"params"`
	Subject   string         `json:"subject"`
	Input     any            `json:"input"`
	Compose   string         `json:"compose"`
	Manifest  string         `json:"manifest"`
	Inventory bool           `json:"inventory"`
	Selector  Selector       `json:"selector"`
}

// PolicyTestResult is a test's outcome: for a pasted input, pass or fail
// and the message; against the inventory, the assets that would fail.
type PolicyTestResult struct {
	Pass    *bool         `json:"pass,omitempty"`
	Message string        `json:"message,omitempty"`
	Error   string        `json:"error,omitempty"`
	Checked int           `json:"checked"`
	Failing []TestFailure `json:"failing"`
}

// TestFailure is one asset a draft policy would fail.
type TestFailure struct {
	Asset   string `json:"asset"`
	Name    string `json:"name"`
	Message string `json:"message"`
}

func (m *Module) testPolicy(w http.ResponseWriter, r *http.Request) {
	if !operator(w, r) {
		return
	}
	var in PolicyTest
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	if !slices.Contains(Subjects, in.Subject) {
		platform.Error(w, 400, "Choose a subject")
		return
	}
	if _, err := Compile(in.Expr, "bool"); err != nil {
		platform.JSON(w, 200, PolicyTestResult{Error: err.Error(), Failing: []TestFailure{}})
		return
	}
	out := PolicyTestResult{Failing: []TestFailure{}}
	if in.Inventory {
		reach := reachOf(r)
		inputs, err := m.inputsFor(ctx, in.Subject)
		if err != nil {
			platform.Error(w, 500, "Could not read the inventory")
			return
		}
		for _, item := range inputs {
			if !visible(reach, item.asset.Key, item.asset.Environment) || !in.Selector.matches(item.asset) {
				continue
			}
			out.Checked++
			ok, err := m.EvalBool(ctx, in.Expr, Vars{Input: item.input, Params: in.Params, Env: item.env, Asset: item.asset, Now: m.now()})
			if err != nil {
				out.Failing = append(out.Failing, TestFailure{Asset: item.asset.Key, Name: item.asset.Name, Message: err.Error()})
			} else if !ok {
				msg := m.EvalString(ctx, in.Message, Vars{Input: item.input, Params: in.Params, Env: item.env, Asset: item.asset})
				out.Failing = append(out.Failing, TestFailure{Asset: item.asset.Key, Name: item.asset.Name, Message: msg})
			}
			if len(out.Failing) >= 500 {
				break
			}
		}
		platform.JSON(w, 200, out)
		return
	}
	var input any = in.Input
	var err error
	switch {
	case in.Compose != "":
		input, err = ComposeInput("test", in.Compose)
	case in.Manifest != "":
		var obj map[string]any
		if err = yamlUnmarshal(in.Manifest, &obj); err == nil {
			input = ManifestInput(obj)
		}
	}
	if err != nil {
		platform.JSON(w, 200, PolicyTestResult{Error: err.Error(), Failing: []TestFailure{}})
		return
	}
	if mm, ok := input.(map[string]any); ok && mm["subject"] == nil {
		mm["subject"] = in.Subject
	}
	vars := Vars{Input: input, Params: in.Params, Env: map[string]any{"tags": []any{}}, Asset: input, Now: m.now()}
	pass, err := m.EvalBool(ctx, in.Expr, vars)
	out.Checked = 1
	if err != nil {
		out.Error = err.Error()
	} else {
		out.Pass = &pass
		if !pass {
			out.Message = m.EvalString(ctx, in.Message, vars)
		}
	}
	platform.JSON(w, 200, out)
}
