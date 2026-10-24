package fleets

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"wemanageit/internal/modules/environments"
	"wemanageit/internal/platform"
)

const policySchema = `CREATE TABLE fleet_policies(id uuid PRIMARY KEY,name text NOT NULL UNIQUE,description text NOT NULL DEFAULT '',
 group_ids uuid[] NOT NULL DEFAULT '{}',enforce boolean NOT NULL DEFAULT false,auto_remediate boolean NOT NULL DEFAULT false,
 rules jsonb NOT NULL DEFAULT '{}',report jsonb,checked_at timestamptz,
 version integer NOT NULL DEFAULT 1,updated_at timestamptz NOT NULL DEFAULT now(),updated_by text NOT NULL DEFAULT '');`

// Policy is a governance policy: rules for every environment in its groups.
// Enforced policies block deployments that break them; others only report.
// Drift detection compares what fleet deployments should have put on the
// groups' environments with what is saved there, and remediation deploys
// the expected definitions again.
type Policy struct {
	ID            string     `json:"id"`
	Name          string     `json:"name"`
	Description   string     `json:"description"`
	GroupIDs      []string   `json:"groupIds"`
	Enforce       bool       `json:"enforce"`
	AutoRemediate bool       `json:"autoRemediate"`
	Rules         Rules      `json:"rules"`
	Report        *Report    `json:"report"`
	CheckedAt     *time.Time `json:"checkedAt"`
	Version       int        `json:"version"`
	UpdatedAt     time.Time  `json:"updatedAt"`
	UpdatedBy     string     `json:"updatedBy"`
}

// Report is the outcome of checking a policy against its environments.
type Report struct {
	Environments int          `json:"environments"`
	Compliant    int          `json:"compliant"`
	Findings     []EnvFinding `json:"findings"`
	Drift        []Drift      `json:"drift"`
	Problems     []string     `json:"problems"`
}

// EnvFinding is a finding on one environment.
type EnvFinding struct {
	EnvironmentID string `json:"environmentId"`
	Environment   string `json:"environment"`
	Source        string `json:"source"`
	Finding
}

// Drift is a fleet deployment target that no longer matches its definition.
type Drift struct {
	DeploymentID  string `json:"deploymentId"`
	Deployment    string `json:"deployment"`
	EnvironmentID string `json:"environmentId"`
	Environment   string `json:"environment"`
	// State is changed (the saved stack differs), missing (it was
	// removed) or pending (never deployed there).
	State string `json:"state"`
}

func (m *Module) registerPolicies(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/fleets/policies", m.listPolicies)
	mux.HandleFunc("POST /api/fleets/policies", m.savePolicy)
	mux.HandleFunc("PUT /api/fleets/policies/{id}", m.savePolicy)
	mux.HandleFunc("DELETE /api/fleets/policies/{id}", m.removePolicy)
	mux.HandleFunc("POST /api/fleets/policies/{id}/check", m.checkPolicy)
	mux.HandleFunc("POST /api/fleets/policies/{id}/remediate", m.remediatePolicy)
	mux.HandleFunc("POST /api/fleets/policies/test", m.testRules)
}

func (m *Module) loadPolicies(ctx context.Context, where string, args ...any) ([]Policy, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,name,description,group_ids::text[],enforce,auto_remediate,rules,report,checked_at,version,updated_at,updated_by FROM fleet_policies `+where+` ORDER BY name`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Policy{}
	for rows.Next() {
		var p Policy
		var rules, report []byte
		if err = rows.Scan(&p.ID, &p.Name, &p.Description, &p.GroupIDs, &p.Enforce, &p.AutoRemediate, &rules, &report, &p.CheckedAt, &p.Version, &p.UpdatedAt, &p.UpdatedBy); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(rules, &p.Rules); err != nil {
			return nil, err
		}
		if len(report) > 0 {
			p.Report = &Report{}
			if err = json.Unmarshal(report, p.Report); err != nil {
				return nil, err
			}
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (m *Module) listPolicies(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	list, err := m.loadPolicies(r.Context(), "")
	if err != nil {
		platform.Error(w, 500, "Could not load policies")
		return
	}
	platform.JSON(w, 200, list)
}

func (m *Module) savePolicy(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in Policy
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Name, in.Description, in.GroupIDs = strings.TrimSpace(in.Name), strings.TrimSpace(in.Description), unique(in.GroupIDs)
	switch {
	case !deploymentName.MatchString(in.Name):
		platform.Error(w, 400, "Use a name of 1–80 letters, digits, spaces, dots, dashes or underscores")
		return
	case len(in.GroupIDs) == 0 || len(in.GroupIDs) > 50:
		platform.Error(w, 400, "Target 1–50 groups")
		return
	case len(in.Description) > 500:
		platform.Error(w, 400, "Keep the description under 500 characters")
		return
	}
	if err := in.Rules.normalize(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if err := m.checkTargets(r.Context(), in.GroupIDs, nil); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	rules, _ := json.Marshal(in.Rules)
	id, u := r.PathValue("id"), platform.CurrentUser(r).Username
	var err error
	if id == "" {
		id = platform.ID()
		_, err = m.DB.Exec(r.Context(), `INSERT INTO fleet_policies(id,name,description,group_ids,enforce,auto_remediate,rules,updated_by) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`,
			id, in.Name, in.Description, in.GroupIDs, in.Enforce, in.AutoRemediate, rules, u)
	} else {
		tag, e := m.DB.Exec(r.Context(), `UPDATE fleet_policies SET name=$2,description=$3,group_ids=$4,enforce=$5,auto_remediate=$6,rules=$7,updated_by=$8,updated_at=now(),version=version+1,report=NULL,checked_at=NULL
 WHERE id::text=$1 AND version=$9`, id, in.Name, in.Description, in.GroupIDs, in.Enforce, in.AutoRemediate, rules, u, in.Version)
		err = e
		if e == nil && tag.RowsAffected() == 0 {
			platform.Error(w, 409, "The policy changed since you opened it; reload and try again")
			return
		}
	}
	if err != nil {
		platform.Error(w, 409, "Could not save the policy. Check that its name is unique.")
		return
	}
	platform.Audit(m.DB, r, "fleet.policy.save", id, "success")
	list, err := m.loadPolicies(r.Context(), "WHERE id::text=$1", id)
	if err != nil || len(list) == 0 {
		platform.Error(w, 500, "Could not load the policy")
		return
	}
	platform.JSON(w, 200, list[0])
}

func (m *Module) removePolicy(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM fleet_policies WHERE id::text=$1`, r.PathValue("id"))
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Policy not found")
		return
	}
	platform.Audit(m.DB, r, "fleet.policy.remove", r.PathValue("id"), "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// testRules checks a pasted Compose file or manifest against draft rules.
func (m *Module) testRules(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct {
		Rules Rules  `json:"rules"`
		Kind  string `json:"kind"`
		Text  string `json:"text"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := in.Rules.normalize(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	switch in.Kind {
	case "compose":
		platform.JSON(w, 200, in.Rules.CheckCompose(in.Text))
	case "kubernetes":
		objects, err := ParseManifests(in.Text, "")
		if err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
		platform.JSON(w, 200, in.Rules.CheckManifests(objects))
	default:
		platform.Error(w, 400, "Test a Compose file or a Kubernetes manifest")
	}
}

// rulesFor merges the rules of the policies covering an environment.
// enforced limits them to enforced policies.
func (m *Module) rulesFor(ctx context.Context, environmentID string, enforced bool) (Rules, bool, error) {
	list, err := m.loadPolicies(ctx, `WHERE ($2 OR enforce) AND group_ids && (SELECT coalesce(array_agg(group_id),'{}') FROM `+MemberRows+` members WHERE environment_id::text=$1)`, environmentID, !enforced)
	if err != nil || len(list) == 0 {
		return Rules{}, false, err
	}
	all := make([]Rules, len(list))
	for i, p := range list {
		all[i] = p.Rules
	}
	return merge(all), true, nil
}

// Check applies the enforced policies of an environment's groups to a
// Compose file (kind compose) or Kubernetes manifest (kind kubernetes).
func (m *Module) Check(ctx context.Context, environmentID, kind, text string) ([]Finding, error) {
	rules, any, err := m.rulesFor(ctx, environmentID, true)
	if err != nil || !any {
		return []Finding{}, err
	}
	if kind == "kubernetes" {
		objects, err := ParseManifests(text, "")
		if err != nil {
			return []Finding{{Rule: "kubernetes", Message: err.Error()}}, nil
		}
		return rules.CheckManifests(objects), nil
	}
	return rules.CheckCompose(text), nil
}

// CheckManifests applies enforced policies to parsed Kubernetes objects.
func (m *Module) CheckManifests(ctx context.Context, environmentID string, objects []Manifest) ([]Finding, error) {
	rules, any, err := m.rulesFor(ctx, environmentID, true)
	if err != nil || !any {
		return []Finding{}, err
	}
	return rules.CheckManifests(objects), nil
}

// SelfService returns the self-service guardrails of an environment: the
// strictest of every policy (enforced or not) covering it.
func (m *Module) SelfService(ctx context.Context, environmentID string) (SelfServiceRules, error) {
	rules, _, err := m.rulesFor(ctx, environmentID, false)
	return rules.SelfService, err
}

// policyError formats findings that block a deployment.
func policyError(findings []Finding) error {
	lines := []string{}
	for i, f := range findings {
		if i == 5 {
			lines = append(lines, fmt.Sprintf("and %d more", len(findings)-5))
			break
		}
		where := ""
		if f.Resource != "" {
			where = f.Resource + ": "
		}
		lines = append(lines, where+f.Message)
	}
	return errors.New("Blocked by governance policy: " + strings.Join(lines, "; "))
}

// ComposePolicy is the stacks module's deployment hook: it refuses Compose
// deployments that break an enforced policy of the environment's groups.
func (m *Module) ComposePolicy(ctx context.Context, env environments.Environment, project string, files []string, out io.Writer) error {
	rules, any, err := m.rulesFor(ctx, env.ID, true)
	if err != nil {
		return errors.New("Could not read governance policies")
	}
	if !any {
		return nil
	}
	if findings := rules.CheckCompose(files...); len(findings) > 0 {
		return policyError(findings)
	}
	fmt.Fprintln(out, "Governance policies allow this deployment.")
	return nil
}

// ImagePolicy is the containers module's hook: registry rules for one
// image.
func (m *Module) ImagePolicy(ctx context.Context, env environments.Environment, container, image string, out io.Writer) error {
	rules, any, err := m.rulesFor(ctx, env.ID, true)
	if err != nil {
		return errors.New("Could not read governance policies")
	}
	if !any {
		return nil
	}
	if findings := rules.Registries.CheckImage("container "+container, image); len(findings) > 0 {
		return policyError(findings)
	}
	return nil
}

// evaluate checks a policy against its environments now.
func (m *Module) evaluate(ctx context.Context, p Policy, drift map[string][]Drift) Report {
	rep := Report{Findings: []EnvFinding{}, Drift: []Drift{}, Problems: []string{}}
	members, err := m.Members(ctx, p.GroupIDs, nil)
	if err != nil {
		rep.Problems = append(rep.Problems, "Could not resolve the groups' environments")
		return rep
	}
	rep.Environments = len(members)
	saved, err := m.Stacks.All(ctx)
	if err != nil {
		rep.Problems = append(rep.Problems, "Could not read saved stacks")
	}
	byEnv := map[string][]int{}
	for i, s := range saved {
		byEnv[s.EnvironmentID] = append(byEnv[s.EnvironmentID], i)
	}
	for _, env := range members {
		bad := false
		add := func(source string, findings []Finding) {
			for _, f := range findings {
				rep.Findings = append(rep.Findings, EnvFinding{env.ID, env.Name, source, f})
				bad = true
			}
		}
		if env.Kind == "kubernetes" {
			if m.Workloads != nil {
				objects, err := m.Workloads(ctx, env.ID)
				if err != nil {
					rep.Problems = append(rep.Problems, env.Name+": "+err.Error())
					bad = true
				} else {
					add("cluster", p.Rules.CheckManifests(objects))
				}
			}
		} else {
			for _, i := range byEnv[env.ID] {
				add("stack "+saved[i].Name, p.Rules.CheckCompose(saved[i].Definition))
			}
		}
		for _, d := range drift[env.ID] {
			rep.Drift = append(rep.Drift, d)
			bad = true
		}
		if !bad {
			rep.Compliant++
		}
	}
	return rep
}

// drift plans every fleet deployment at its deployed commit and lists the
// targets that would change, by environment.
func (m *Module) drift(ctx context.Context) (map[string][]Drift, []string) {
	out := map[string][]Drift{}
	problems := []string{}
	list, err := m.loadDeployments(ctx, "")
	if err != nil {
		return out, []string{"Could not load fleet deployments"}
	}
	for _, d := range list {
		plan, err := m.plan(ctx, d, d.Commit)
		if err != nil {
			problems = append(problems, d.Name+": "+err.Error())
			continue
		}
		deployed := map[string]bool{}
		for _, t := range d.Targets {
			deployed[t.EnvironmentID] = true
		}
		for _, t := range plan.Targets {
			state := ""
			switch {
			case t.Action == "create" && deployed[t.EnvironmentID]:
				state = "missing"
			case t.Action == "update":
				state = "changed"
			case t.Action == "create":
				state = "pending"
			}
			if state != "" {
				out[t.EnvironmentID] = append(out[t.EnvironmentID], Drift{d.ID, d.Name, t.EnvironmentID, t.Environment, state})
			}
		}
	}
	return out, problems
}

func (m *Module) saveReport(ctx context.Context, id string, rep Report) {
	b, _ := json.Marshal(rep)
	_, _ = m.DB.Exec(ctx, `UPDATE fleet_policies SET report=$2,checked_at=now() WHERE id::text=$1`, id, b)
}

func (m *Module) checkPolicy(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	list, err := m.loadPolicies(r.Context(), "WHERE id::text=$1", r.PathValue("id"))
	if err != nil || len(list) == 0 {
		platform.Error(w, 404, "Policy not found")
		return
	}
	drift, problems := m.drift(r.Context())
	rep := m.evaluate(r.Context(), list[0], drift)
	rep.Problems = append(rep.Problems, problems...)
	m.saveReport(r.Context(), list[0].ID, rep)
	platform.JSON(w, 200, rep)
}

// remediate deploys the expected definitions again wherever the policy's
// environments drifted from their fleet deployments.
func (m *Module) remediate(ctx context.Context, u platform.User, p Policy, drift map[string][]Drift) ([]Target, error) {
	members, err := m.Members(ctx, p.GroupIDs, nil)
	if err != nil {
		return nil, err
	}
	byDeployment := map[string][]string{}
	for _, env := range members {
		for _, d := range drift[env.ID] {
			byDeployment[d.DeploymentID] = append(byDeployment[d.DeploymentID], env.ID)
		}
	}
	ids := make([]string, 0, len(byDeployment))
	for id := range byDeployment {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := []Target{}
	for _, id := range ids {
		list, err := m.loadDeployments(ctx, "WHERE id::text=$1", id)
		if err != nil || len(list) == 0 || m.busy(ctx, list[0]) {
			continue
		}
		started, err := m.deploy(ctx, u, list[0], list[0].Commit, byDeployment[id], false)
		if err != nil {
			return out, fmt.Errorf("%s: %w", list[0].Name, err)
		}
		out = append(out, started.Jobs...)
	}
	return out, nil
}

func (m *Module) remediatePolicy(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	list, err := m.loadPolicies(r.Context(), "WHERE id::text=$1", r.PathValue("id"))
	if err != nil || len(list) == 0 {
		platform.Error(w, 404, "Policy not found")
		return
	}
	drift, _ := m.drift(r.Context())
	jobs, err := m.remediate(r.Context(), platform.CurrentUser(r), list[0], drift)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	platform.Audit(m.DB, r, "fleet.policy.remediate", list[0].ID, "success")
	platform.JSON(w, 202, map[string]any{"jobs": jobs})
}

// checkPolicies refreshes every policy's report, remediating drift where a
// policy asks for it.
func (m *Module) checkPolicies(ctx context.Context) {
	list, err := m.loadPolicies(ctx, "")
	if err != nil || len(list) == 0 {
		return
	}
	drift, problems := m.drift(ctx)
	system := platform.User{Username: "policy remediation", Role: "admin"}
	for _, p := range list {
		rep := m.evaluate(ctx, p, drift)
		rep.Problems = append(rep.Problems, problems...)
		if p.AutoRemediate && len(rep.Drift) > 0 {
			if _, err := m.remediate(ctx, system, p, drift); err != nil {
				rep.Problems = append(rep.Problems, "Remediation: "+err.Error())
			}
		}
		m.saveReport(ctx, p.ID, rep)
	}
}

// ListPolicies lists every governance policy (for compliance, which shows
// them as read-only sources and converts them to CEL policies).
func (m *Module) ListPolicies(ctx context.Context) ([]Policy, error) {
	return m.loadPolicies(ctx, "")
}

// MemberEnvironments lists the environment IDs in groups.
func (m *Module) MemberEnvironments(ctx context.Context, groupIDs []string) ([]string, error) {
	members, err := m.Members(ctx, groupIDs, nil)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(members))
	for _, mem := range members {
		out = append(out, mem.ID)
	}
	return out, nil
}

// ReportOnly stops a policy from enforcing, once compliance policies
// converted from it enforce instead.
func (m *Module) ReportOnly(ctx context.Context, id, actor string) error {
	tag, err := m.DB.Exec(ctx, `UPDATE fleet_policies SET enforce=false,version=version+1,updated_at=now(),updated_by=$2 WHERE id::text=$1`, id, actor)
	if err == nil && tag.RowsAffected() == 0 {
		err = errors.New("Policy not found")
	}
	if err == nil {
		err = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: actor, Action: "fleet.policy.report-only", Resource: id, Outcome: "success"})
	}
	return err
}
