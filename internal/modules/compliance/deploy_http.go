package compliance

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"wemanageit/internal/deploypolicy"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// RightDeploy lets a person who is not an administrator write deploy
// policies and exceptions. Overriding a held change stays with
// administrators.
const RightDeploy = "deploypolicy.manage"

func (m *Module) registerDeploy(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/deploy-policies", m.listDeploy)
	mux.HandleFunc("POST /api/deploy-policies", m.manageDeploy(m.saveDeploy))
	mux.HandleFunc("GET /api/deploy-policies/rules", m.deployRules)
	mux.HandleFunc("POST /api/deploy-policies/check", m.checkDeploy)
	mux.HandleFunc("POST /api/deploy-policies/run", m.runDeploy)
	mux.HandleFunc("GET /api/deploy-policies/violations", m.deployViolations)
	mux.HandleFunc("GET /api/deploy-policies/decisions", m.deployDecisions)
	mux.HandleFunc("POST /api/deploy-policies/decisions/{id}/override", m.overrideDecision)
	mux.HandleFunc("GET /api/deploy-policies/exceptions", m.deployExceptions)
	mux.HandleFunc("POST /api/deploy-policies/exceptions", m.manageDeploy(m.createException))
	mux.HandleFunc("DELETE /api/deploy-policies/exceptions/{id}", m.manageDeploy(m.endException))
	mux.HandleFunc("GET /api/deploy-policies/{id}", m.getDeploy)
	mux.HandleFunc("PUT /api/deploy-policies/{id}", m.manageDeploy(m.saveDeploy))
	mux.HandleFunc("DELETE /api/deploy-policies/{id}", m.manageDeploy(m.removeDeploy))
}

// deployPerson is the request's person with their own role: a right that
// raised it for this request does not make them an administrator.
func deployPerson(r *http.Request) platform.User {
	u := platform.CurrentUser(r)
	if d, ok := platform.DelegationFrom(r.Context()); ok {
		u.Role = d.Role
	}
	return u
}

// manageDeploy lets administrators and holders of the right through, and
// never AI: a model must not loosen the rules its own changes are held to.
func (m *Module) manageDeploy(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, ai := platform.AIPrincipalFrom(r.Context()); ai {
			platform.Error(w, 403, "AI cannot change deploy policies or exceptions")
			return
		}
		if !m.mayManageDeploy(r) {
			platform.Error(w, 403, "This needs the right to manage deploy policies")
			return
		}
		h(w, r)
	}
}

// DeployRules is what forms offer: every rule and the ready-made packs.
type DeployRules struct {
	Rules []deploypolicy.RuleInfo `json:"rules"`
	Packs []deploypolicy.Pack     `json:"packs"`
	// Manage and Override say what the caller may do.
	Manage   bool `json:"manage"`
	Override bool `json:"override"`
}

func (m *Module) deployRules(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	platform.JSON(w, 200, DeployRules{Rules: deploypolicy.Rules, Packs: deploypolicy.Packs(), Manage: m.mayManageDeploy(r), Override: deployPerson(r).Role == "admin"})
}

func (m *Module) mayManageDeploy(r *http.Request) bool {
	u := deployPerson(r)
	return u.Role == "admin" || m.HasRight != nil && m.HasRight(r.Context(), u.ID, RightDeploy)
}

func (m *Module) listDeploy(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	list, err := m.deployPolicies(r.Context(), false)
	if err != nil {
		platform.Error(w, 500, "Could not load deploy policies")
		return
	}
	counts := map[string]int{}
	found, err := m.violationsFor(r)
	if err != nil {
		platform.Error(w, 500, "Could not load violations")
		return
	}
	for _, v := range found {
		if v.State == "open" {
			counts[v.PolicyID]++
		}
	}
	for i := range list {
		list[i].Open = counts[list[i].ID]
	}
	platform.JSON(w, 200, list)
}

func (m *Module) getDeploy(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	p, err := m.loadDeploy(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Deploy policy not found")
		return
	}
	platform.JSON(w, 200, p)
}

// DeployInput creates or changes a deploy policy.
type DeployInput struct {
	Name        string              `json:"name"`
	Description string              `json:"description"`
	Rules       []deploypolicy.Rule `json:"rules"`
	Scope       DeployScope         `json:"scope"`
	Enabled     *bool               `json:"enabled,omitempty"`
	Pack        string              `json:"pack,omitempty"`
	Version     int                 `json:"version,omitempty"`
}

var scopeLabel = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,127}(=[^\x00-\x1f]{0,255})?$`)

func (in *DeployInput) normalize() error {
	in.Name = strings.TrimSpace(in.Name)
	if !policyName.MatchString(in.Name) {
		return errors.New("Use a name of 2–100 letters, digits and simple punctuation")
	}
	set := deploypolicy.Set{Name: in.Name, Description: in.Description, Rules: in.Rules}
	if err := set.Normalize(); err != nil {
		return err
	}
	in.Description, in.Rules = set.Description, set.Rules
	s := &in.Scope
	for _, list := range [][]string{s.Kinds, s.Environments, s.Tags, s.Projects, s.Assets, s.Groups, s.Namespaces, s.Labels} {
		if len(list) > 200 || slices.ContainsFunc(list, func(v string) bool { return v == "" || len(v) > 512 }) {
			return errors.New("A scope lists at most 200 entries of each kind")
		}
	}
	for _, l := range s.Labels {
		if !scopeLabel.MatchString(l) {
			return fmt.Errorf("%q is not a label or label=value", truncate(l, 80))
		}
	}
	switch s.Tenants {
	case "", "all":
		s.TenantIDs = nil
	case "chosen":
		if len(s.TenantIDs) == 0 || len(s.TenantIDs) > 200 || slices.ContainsFunc(s.TenantIDs, func(id int64) bool { return id <= int64(tenant.Platform) }) {
			return errors.New("Choose the tenants the policy applies to")
		}
	default:
		return errors.New("Tenants is empty, all or chosen")
	}
	if in.Pack != "" && !slices.ContainsFunc(deploypolicy.Packs(), func(p deploypolicy.Pack) bool { return p.ID == in.Pack }) {
		return errors.New("Unknown policy pack")
	}
	return nil
}

func (m *Module) saveDeploy(w http.ResponseWriter, r *http.Request) {
	var in DeployInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := in.normalize(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	ctx, u, id, status := r.Context(), platform.CurrentUser(r), r.PathValue("id"), 200
	enabled := in.Enabled == nil || *in.Enabled
	var p DeployPolicy
	var err error
	if id == "" {
		status = 201
		p, err = scanDeploy(m.DB.QueryRow(ctx, `INSERT INTO compliance_deploy_policies(id,name,description,rules,scope,enabled,pack,updated_by) VALUES($1,$2,$3,$4,$5,$6,$7,$8) RETURNING `+deployColumns,
			platform.ID(), in.Name, in.Description, jsonb(in.Rules), jsonb(in.Scope), enabled, in.Pack, u.Username))
	} else {
		if _, err = m.loadDeploy(ctx, id); err != nil {
			platform.Error(w, 404, "Deploy policy not found")
			return
		}
		p, err = scanDeploy(m.DB.QueryRow(ctx, `UPDATE compliance_deploy_policies SET name=$2,description=$3,rules=$4,scope=$5,enabled=$6,version=version+1,updated_at=now(),updated_by=$7
 WHERE id::text=$1 AND version=$8 RETURNING `+deployColumns, id, in.Name, in.Description, jsonb(in.Rules), jsonb(in.Scope), enabled, u.Username, in.Version))
	}
	switch {
	case err != nil && strings.Contains(err.Error(), "duplicate"):
		platform.Error(w, 409, "A deploy policy with this name exists")
		return
	case err != nil && id != "" && strings.Contains(err.Error(), "no rows"):
		platform.Error(w, 409, "The deploy policy changed since it was loaded")
		return
	case err != nil:
		platform.Error(w, 500, "Could not save the deploy policy")
		return
	}
	modes := map[string]string{}
	for _, x := range p.Rules {
		modes[x.Rule] = x.Mode
	}
	m.auditDeploy(r, "deploypolicy.save", p.ID, map[string]any{"name": p.Name, "enabled": p.Enabled, "version": p.Version, "rules": modes, "tenants": p.Scope.Tenants})
	if !p.Enabled {
		m.dropFindings(ctx, p.ID, "policy turned off")
	}
	_ = m.queueDeploy(ctx, u, "")
	platform.JSON(w, status, p)
}

func (m *Module) auditDeploy(r *http.Request, action, resource string, details map[string]any) {
	_ = platform.WriteAudit(r.Context(), m.DB, platform.Entry(r, action, resource, "success", details))
}

func (m *Module) dropFindings(ctx context.Context, id, why string) {
	assets, _ := m.resolveDeploy(ctx, `check_id LIKE $1`, why, deployCheck+id+".%")
	slices.Sort(assets)
	for _, a := range slices.Compact(assets) {
		m.syncAlert(ctx, a)
	}
}

func (m *Module) removeDeploy(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p, err := m.loadDeploy(ctx, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Deploy policy not found")
		return
	}
	if _, err = m.DB.Exec(ctx, `DELETE FROM compliance_deploy_policies WHERE id::text=$1`, p.ID); err != nil {
		platform.Error(w, 500, "Could not delete the deploy policy")
		return
	}
	m.dropFindings(ctx, p.ID, "policy deleted")
	m.auditDeploy(r, "deploypolicy.delete", p.ID, map[string]any{"name": p.Name})
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// DeployCheckInput is a file to check without deploying it.
type DeployCheckInput struct {
	// Type is what the files are: compose, which is also the default, swarm
	// (a stack file for a Swarm) or kubernetes (manifests).
	Type string `json:"type,omitempty"`
	// Name is the stack's name, for exceptions that name it. Manifests name
	// their own workloads.
	Name    string   `json:"name"`
	Files   []string `json:"files"`
	EnvFile string   `json:"envFile,omitempty"`
	// Namespace is where objects of a manifest go that name none.
	Namespace string `json:"namespace,omitempty"`
	// Environment is the server or cluster it would run on, for a Swarm any
	// of its managers; without one the scopes that name servers, groups or
	// tags do not match.
	Environment string `json:"environmentId,omitempty"`
	// Policy checks one stored policy whatever its scope; Draft one that is
	// not saved.
	Policy string            `json:"policyId,omitempty"`
	Draft  *deploypolicy.Set `json:"draft,omitempty"`
}

// DeployCheckResult says what a deployment would run into.
type DeployCheckResult struct {
	// Outcome is pass, warn, approve or block.
	Outcome    string   `json:"outcome"`
	Policies   []string `json:"policies"`
	Violations []Breach `json:"violations"`
	// NotChecked says what of the deployment could not be read.
	NotChecked []string `json:"notChecked"`
}

func (m *Module) checkDeploy(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	var in DeployCheckInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	total := len(in.EnvFile)
	for _, f := range in.Files {
		total += len(f)
	}
	if len(in.Files) == 0 || len(in.Files) > 16 || total > 1<<20 {
		platform.Error(w, 400, "Send 1–16 files of up to 1 MiB together")
		return
	}
	if !slices.Contains([]string{"", deploypolicy.TypeCompose, deploypolicy.TypeSwarm, deploypolicy.TypeKubernetes}, in.Type) {
		platform.Error(w, 400, "The type is compose, swarm or kubernetes")
		return
	}
	if in.Environment != "" {
		var kind string
		if m.DB.QueryRow(ctx, `SELECT kind FROM environments WHERE id::text=$1`, in.Environment).Scan(&kind) != nil || !visible(reachOf(r), ServerKey(in.Environment), in.Environment) {
			platform.Error(w, 404, "Server not found")
			return
		}
		if (kind == "kubernetes") != (in.Type == deploypolicy.TypeKubernetes) {
			platform.Error(w, 400, "Kubernetes manifests are checked for a cluster, and Compose and Swarm files for a server")
			return
		}
	}
	var policies []DeployPolicy
	var err error
	switch {
	case in.Draft != nil:
		if err = in.Draft.Normalize(); err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
		policies = []DeployPolicy{{Name: firstNonEmpty(in.Draft.Name, "Draft"), Rules: in.Draft.Rules}}
	case in.Policy != "":
		p, err := m.loadDeploy(ctx, in.Policy)
		if err != nil {
			platform.Error(w, 404, "Deploy policy not found")
			return
		}
		p.Scope = DeployScope{}
		policies = []DeployPolicy{p}
	default:
		if policies, err = m.deployPolicies(ctx, true); err != nil {
			platform.Error(w, 500, "Could not load deploy policies")
			return
		}
	}
	out, err := m.checkFiles(ctx, in, policies)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	platform.JSON(w, 200, out)
}

// checkFiles says what files would run into, as deploying them would.
func (m *Module) checkFiles(ctx context.Context, in DeployCheckInput, policies []DeployPolicy) (DeployCheckResult, error) {
	out := DeployCheckResult{Outcome: "pass", Policies: []string{}, Violations: []Breach{}, NotChecked: []string{}}
	order := []string{"pass", "warn", "approve", "block"}
	covered := map[string]bool{}
	// one adds what one subject breaks.
	one := func(groups []clusterGroup, env, subject string, items []deploypolicy.Item, missing []string) {
		for _, g := range groups {
			for _, p := range g.policies {
				covered[p.ID] = true
			}
		}
		outcome, left := m.preview(ctx, env, subject, "", breachesIn(groups, tenant.Platform, items, missing))
		if slices.Index(order, outcome) > slices.Index(order, out.Outcome) {
			out.Outcome = outcome
		}
		out.Violations = append(out.Violations, left...)
	}
	// anywhere is what covers a subject when no server is named.
	anywhere := func(kind, name string) []clusterGroup {
		a := AssetInfo{Kind: kind, Name: name}
		mine := slices.DeleteFunc(slices.Clone(policies), func(p DeployPolicy) bool { return !p.Scope.covers(a, tenant.Platform) })
		return []clusterGroup{{a, mine}}
	}
	if in.Type == deploypolicy.TypeKubernetes {
		list, err := deploypolicy.FromManifests(in.Files, in.Namespace)
		if err != nil {
			return out, err
		}
		if len(list) == 0 {
			out.NotChecked = append(out.NotChecked, "the manifest runs nothing, so there is nothing to check")
		}
		for _, x := range list {
			groups := anywhere("k8s-workload", x.Namespace+"/"+x.Name)
			if in.Environment != "" {
				groups = m.clusterGroups(ctx, ClusterChange{Environments: []string{in.Environment}, Asset: WorkloadKey(in.Environment, x.Namespace, x.Kind, x.Name), Subject: x.Subject()}, tenant.Platform, policies)
			}
			one(groups, in.Environment, x.Subject(), x.Items, nil)
		}
	} else {
		source := deploypolicy.Source{Files: in.Files, Variables: deploypolicy.EnvFile(in.EnvFile), Swarm: in.Type == deploypolicy.TypeSwarm}
		items, missing, err := deploypolicy.FromCompose(source)
		if err != nil {
			return out, err
		}
		out.NotChecked = append(out.NotChecked, missing...)
		label, env := "stack "+in.Name, in.Environment
		groups := anywhere("stack", in.Name)
		if source.Swarm {
			label, groups = "swarm-stack "+in.Name, anywhere("swarm-stack", in.Name)
			if env != "" {
				swarm, managers := m.swarmOf(ctx, env)
				env = managers[0]
				groups = m.clusterGroups(ctx, ClusterChange{Environments: managers, Asset: "swarm-stack:" + swarm + "/" + in.Name, Subject: label}, tenant.Platform, policies)
			}
		} else if env != "" {
			groups = []clusterGroup{{asset: m.deploySubject(ctx, env, label)}}
			for _, p := range policies {
				if p.Scope.covers(groups[0].asset, tenant.Platform) {
					groups[0].policies = append(groups[0].policies, p)
				}
			}
		}
		one(groups, env, label, items, missing)
	}
	for _, p := range policies {
		if covered[p.ID] {
			out.Policies = append(out.Policies, p.Name)
		}
	}
	strictestFirst(out.Violations)
	out.Violations = shown(out.Violations)
	return out, nil
}

// swarmOf is the connected Swarm a server manages, with all its managers in
// order; just the server when it manages none.
func (m *Module) swarmOf(ctx context.Context, env string) (string, []string) {
	var id string
	var managers []string
	if m.DB.QueryRow(ctx, `SELECT swarm_id::text,array_agg(environment_id::text ORDER BY position) FROM swarm_managers
 WHERE swarm_id=(SELECT swarm_id FROM swarm_managers WHERE environment_id::text=$1 LIMIT 1) GROUP BY swarm_id`, env).Scan(&id, &managers) != nil || len(managers) == 0 {
		return "", []string{env}
	}
	return id, managers
}

func (m *Module) runDeploy(w http.ResponseWriter, r *http.Request) {
	if !operator(w, r) {
		return
	}
	if err := m.queueDeploy(r.Context(), platform.CurrentUser(r), ""); err != nil && !errors.Is(err, jobs.ErrBusy) {
		platform.Error(w, 500, "Could not start the check")
		return
	}
	platform.Audit(m.DB, r, "deploypolicy.run", "", "success")
	platform.JSON(w, 202, map[string]bool{"ok": true})
}

// DeployViolation is a rule that something already running breaks.
type DeployViolation struct {
	ID       string `json:"id"`
	PolicyID string `json:"policyId"`
	Policy   string `json:"policy"`
	Rule     string `json:"rule"`
	RuleName string `json:"ruleName"`
	Mode     string `json:"mode"`
	Severity string `json:"severity"`
	Message  string `json:"message"`
	Fix      string `json:"fix"`
	State    string `json:"state"`
	// Kind is what breaks the rule: container, swarm-service or workload.
	Kind string `json:"kind"`
	// Container is its name: the container, the Swarm service, or the
	// workload as NAMESPACE/NAME.
	Container string `json:"container"`
	// WorkloadKind is a workload's kind, such as Deployment, and SwarmID the
	// Swarm of a service.
	WorkloadKind string `json:"workloadKind,omitempty"`
	SwarmID      string `json:"swarmId,omitempty"`
	// Environment is the server or cluster, for a Swarm its first manager.
	Environment     string    `json:"environmentId"`
	EnvironmentName string    `json:"environmentName"`
	Stack           string    `json:"stack,omitempty"`
	StackID         string    `json:"stackId,omitempty"`
	FirstSeen       time.Time `json:"firstSeen"`
	LastSeen        time.Time `json:"lastSeen"`
}

// violationsFor lists the violations the person may see.
func (m *Module) violationsFor(r *http.Request) ([]DeployViolation, error) {
	rows, err := m.DB.Query(r.Context(), `SELECT f.id::text,f.check_id,f.asset,f.severity,f.state,COALESCE(f.evidence->>'policy',''),COALESCE(f.evidence->>'mode',''),COALESCE(f.evidence->>'message',''),COALESCE(f.evidence->>'fix',''),
 COALESCE(f.evidence->>'stack',''),COALESCE(f.environment_id::text,''),COALESCE(e.name,''),COALESCE(s.id::text,''),f.first_seen,f.last_seen
 FROM compliance_findings f LEFT JOIN environments e ON e.id=f.environment_id LEFT JOIN stacks s ON s.environment_id=f.environment_id AND s.name=f.evidence->>'stack' AND f.asset LIKE 'container:%'
 WHERE f.check_id LIKE 'deploy.%' AND f.state IN ('open','waived','muted') ORDER BY f.first_seen DESC,f.id LIMIT 5000`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	reach := reachOf(r)
	out := []DeployViolation{}
	for rows.Next() {
		var v DeployViolation
		var check, asset string
		if err = rows.Scan(&v.ID, &check, &asset, &v.Severity, &v.State, &v.Policy, &v.Mode, &v.Message, &v.Fix, &v.Stack, &v.Environment, &v.EnvironmentName, &v.StackID, &v.FirstSeen, &v.LastSeen); err != nil {
			return nil, err
		}
		if !visible(reach, asset, v.Environment) {
			continue
		}
		v.PolicyID, v.Rule, _ = strings.Cut(strings.TrimPrefix(check, deployCheck), ".")
		info, _ := deploypolicy.Info(v.Rule)
		v.RuleName = info.Name
		if v.Mode == "enforce" {
			v.Mode = deploypolicy.Block
		}
		kind, rest, _ := strings.Cut(asset, ":")
		where, name, _ := strings.Cut(rest, "/")
		v.Kind, v.Container = kind, name
		switch kind {
		case "swarm-service":
			v.SwarmID = where
		case "k8s-object":
			v.Kind = "workload"
			if parts := strings.SplitN(name, "/", 3); len(parts) == 3 {
				v.WorkloadKind, v.Container = parts[1], parts[0]+"/"+parts[2]
			}
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (m *Module) deployViolations(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	list, err := m.violationsFor(r)
	if err != nil {
		platform.Error(w, 500, "Could not load violations")
		return
	}
	q := r.URL.Query()
	list = slices.DeleteFunc(list, func(v DeployViolation) bool {
		return q.Get("policy") != "" && v.PolicyID != q.Get("policy") || q.Get("environment") != "" && v.Environment != q.Get("environment") || q.Get("rule") != "" && v.Rule != q.Get("rule")
	})
	platform.JSON(w, 200, list)
}

func (m *Module) deployDecisions(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT `+admissionColumns+` FROM compliance_admissions WHERE hook='deploy' ORDER BY at DESC LIMIT 2000`)
	if err != nil {
		platform.Error(w, 500, "Could not load decisions")
		return
	}
	defer rows.Close()
	reach := reachOf(r)
	out := []Admission{}
	for rows.Next() && len(out) < 200 {
		a, err := scanAdmission(rows)
		if err != nil {
			platform.Error(w, 500, "Could not load decisions")
			return
		}
		if platform.Everything(reach) || a.Environment != "" && reach("server", a.Environment) {
			out = append(out, a)
		}
	}
	platform.JSON(w, 200, out)
}

// DeployOverride lets one held change through.
type DeployOverride struct {
	Reason string `json:"reason"`
}

// overrideDecision is the emergency way past the deploy policies: exactly
// the change that was held, on that server, for an hour. It needs an
// administrator, a recent sign-in and a reason, is audited and always
// raises an alert. It does not reach what the tenant workload policy, a
// server's own restrictions or the CEL policies refuse.
func (m *Module) overrideDecision(w http.ResponseWriter, r *http.Request) {
	if _, ai := platform.AIPrincipalFrom(r.Context()); ai || deployPerson(r).Role != "admin" {
		platform.Error(w, 403, "Only an administrator can override a deploy policy")
		return
	}
	if m.StepUp != nil && !m.StepUp(w, r) {
		return
	}
	var in DeployOverride
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.Reason = strings.TrimSpace(in.Reason); len(in.Reason) < 10 || len(in.Reason) > 1000 {
		platform.Error(w, 400, "Say why in 10–1000 characters")
		return
	}
	ctx := r.Context()
	a, err := scanAdmission(m.DB.QueryRow(ctx, `SELECT `+admissionColumns+` FROM compliance_admissions WHERE id::text=$1 AND hook='deploy'`, r.PathValue("id")))
	if err != nil {
		platform.Error(w, 404, "Decision not found")
		return
	}
	if a.Environment == "" || a.Outcome != "blocked" && a.Outcome != "approval" || m.now().Sub(a.At) > 24*time.Hour {
		platform.Error(w, 409, "Only a change held in the last 24 hours can be overridden; deploy it again first")
		return
	}
	u, id, until := platform.CurrentUser(r), platform.ID(), m.now().Add(overrideValidity)
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not override the decision")
		return
	}
	defer tx.Rollback(ctx)
	_, err = tx.Exec(ctx, `INSERT INTO compliance_admissions(id,hook,environment_id,subject,subject_digest,actor,outcome,breaches,approved_until,reason) VALUES($1,'deploy',$2,$3,$4,$5,'overridden',$6,$7,$8)`,
		id, a.Environment, a.Subject, a.Digest, u.Username, jsonb(a.Breaches), until, in.Reason)
	if err == nil {
		err = platform.WriteAudit(ctx, tx, platform.Entry(r, "deploypolicy.override", a.Subject, "success", map[string]any{"decision": a.ID, "environment": a.Environment, "reason": in.Reason, "until": until, "breaches": len(a.Breaches)}))
	}
	if err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		platform.Error(w, 500, "Could not override the decision")
		return
	}
	if m.AlertEvent != nil {
		_ = m.AlertEvent(ctx, "deploy-policy-override:"+id, "critical", a.Environment, "Deploy policies were overridden for "+a.Subject,
			u.Username+" let this change through until "+until.UTC().Format("15:04 MST")+": "+in.Reason, map[string]string{"source": "override", "subject": a.Subject})
	}
	a, err = scanAdmission(m.DB.QueryRow(ctx, `SELECT `+admissionColumns+` FROM compliance_admissions WHERE id=$1`, id))
	if err != nil {
		platform.Error(w, 500, "The decision was overridden but could not be read back")
		return
	}
	platform.JSON(w, 201, a)
}

// DeployException lets a stack or container break a policy, or one of its
// rules, until a date.
type DeployException struct {
	ID       string `json:"id"`
	PolicyID string `json:"policyId"`
	Policy   string `json:"policy"`
	Rule     string `json:"rule,omitempty"`
	RuleName string `json:"ruleName,omitempty"`
	// Environments and Subjects ("stack shop", "container web") limit it;
	// empty is every one.
	Environments []string  `json:"environmentIds"`
	Subjects     []string  `json:"subjects"`
	Reason       string    `json:"reason"`
	Owner        string    `json:"ownerId"`
	OwnerName    string    `json:"ownerName"`
	ExpiresAt    time.Time `json:"expiresAt"`
	Status       string    `json:"status"`
	CreatedBy    string    `json:"createdBy"`
	CreatedAt    time.Time `json:"createdAt"`
}

// DeployExceptionInput creates an exception.
type DeployExceptionInput struct {
	PolicyID     string    `json:"policyId"`
	Rule         string    `json:"rule,omitempty"`
	Environments []string  `json:"environmentIds"`
	Subjects     []string  `json:"subjects"`
	Reason       string    `json:"reason"`
	Owner        string    `json:"ownerId,omitempty"`
	ExpiresAt    time.Time `json:"expiresAt"`
}

// exceptionOf reads a waiver as an exception of a deploy policy.
func exceptionOf(w Waiver, names map[string]string) (DeployException, bool) {
	a := w.Scope.Admission
	if w.Kind != "admission" || a == nil || len(a.Policies) != 1 || !strings.HasPrefix(a.Policies[0], deployPrefix) {
		return DeployException{}, false
	}
	id, rule, _ := strings.Cut(strings.TrimPrefix(a.Policies[0], deployPrefix), "/")
	info, _ := deploypolicy.Info(rule)
	e := DeployException{ID: w.ID, PolicyID: id, Policy: firstNonEmpty(names[id], "A deleted policy"), Rule: rule, RuleName: info.Name, Environments: a.Environments, Subjects: a.Subjects,
		Reason: w.Reason, Owner: w.Owner, OwnerName: w.OwnerName, ExpiresAt: w.ExpiresAt, Status: w.Status, CreatedBy: w.CreatedBy, CreatedAt: w.CreatedAt}
	if e.Environments == nil {
		e.Environments = []string{}
	}
	if e.Subjects == nil {
		e.Subjects = []string{}
	}
	return e, true
}

func (m *Module) deployNames(ctx context.Context) map[string]string {
	out := map[string]string{}
	list, _ := m.deployPolicies(ctx, false)
	for _, p := range list {
		out[p.ID] = p.Name
	}
	return out
}

func (m *Module) deployExceptions(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	ctx := r.Context()
	names := m.deployNames(ctx)
	rows, err := m.DB.Query(ctx, `SELECT `+waiverColumns+` FROM compliance_waivers w LEFT JOIN users u ON u.id=w.owner_id WHERE w.kind='admission' ORDER BY w.expires_at DESC`)
	if err != nil {
		platform.Error(w, 500, "Could not load exceptions")
		return
	}
	defer rows.Close()
	reach := reachOf(r)
	out := []DeployException{}
	for rows.Next() {
		wv, err := scanWaiver(rows)
		if err != nil {
			platform.Error(w, 500, "Could not load exceptions")
			return
		}
		if e, ok := exceptionOf(wv, names); ok && waiverVisible(reach, wv) {
			out = append(out, e)
		}
	}
	platform.JSON(w, 200, out)
}

var exceptionSubject = regexp.MustCompile(`^((stack|container|swarm-stack|swarm-service) [A-Za-z0-9][A-Za-z0-9_.-]{0,254}|workload [a-z0-9][a-z0-9-]{0,62}/[a-z0-9][a-z0-9.-]{0,252})$`)

func (m *Module) createException(w http.ResponseWriter, r *http.Request) {
	var in DeployExceptionInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx, u := r.Context(), platform.CurrentUser(r)
	if len(in.Environments) > 200 || len(in.Subjects) == 0 || len(in.Subjects) > 200 {
		platform.Error(w, 400, "Name what the exception is for")
		return
	}
	for _, s := range in.Subjects {
		if !exceptionSubject.MatchString(s) {
			platform.Error(w, 400, `Name each as "stack NAME", "container NAME", "swarm-stack NAME", "swarm-service NAME" or "workload NAMESPACE/NAME"`)
			return
		}
	}
	reach := reachOf(r)
	for _, e := range in.Environments {
		var ok bool
		if m.DB.QueryRow(ctx, `SELECT true FROM environments WHERE id::text=$1`, e).Scan(&ok) != nil || !visible(reach, ServerKey(e), e) {
			platform.Error(w, 400, "Unknown server")
			return
		}
	}
	ref := deployPrefix + in.PolicyID
	if in.Rule != "" {
		ref += "/" + in.Rule
	}
	s, err := m.Settings(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not load compliance settings")
		return
	}
	wi := WaiverInput{Kind: "admission", Reason: in.Reason, Owner: firstNonEmpty(in.Owner, u.ID), ExpiresAt: in.ExpiresAt,
		Scope: WaiverScope{Admission: &AdmissionScope{Policies: []string{ref}, Environments: in.Environments, Subjects: in.Subjects}}}
	severity, err := m.validateWaiver(ctx, &wi, s, reach)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	wv, err := m.createWaiver(ctx, wi, severity, u, "", "")
	if err != nil {
		platform.Error(w, 500, "Could not save the exception")
		return
	}
	m.auditDeploy(r, "deploypolicy.exception.create", wv.ID, map[string]any{"policy": in.PolicyID, "rule": in.Rule, "subjects": in.Subjects, "expiresAt": in.ExpiresAt})
	_ = m.queueDeploy(ctx, u, "")
	e, _ := exceptionOf(wv, m.deployNames(ctx))
	platform.JSON(w, 201, e)
}

func (m *Module) endException(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	wv, err := m.loadWaiver(ctx, r.PathValue("id"))
	if err == nil {
		if _, ok := exceptionOf(wv, nil); !ok || !waiverVisible(reachOf(r), wv) {
			err = errNotFound
		}
	}
	if err != nil {
		platform.Error(w, 404, "Exception not found")
		return
	}
	if wv.Status != "active" {
		platform.Error(w, 409, "This exception is "+wv.Status)
		return
	}
	if _, err = m.DB.Exec(ctx, `UPDATE compliance_waivers SET status='revoked',decided_by=$2,decided_at=now() WHERE id::text=$1`, wv.ID, u.Username); err != nil {
		platform.Error(w, 500, "Could not end the exception")
		return
	}
	m.auditDeploy(r, "deploypolicy.exception.end", wv.ID, nil)
	_ = m.queueDeploy(ctx, u, "")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func queryValue(query, key string) string {
	q, _ := url.ParseQuery(query)
	return q.Get(key)
}
