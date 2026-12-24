package compliance

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/deploypolicy"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/tenancy/workload"
)

// Deploy policies are rule sets (internal/deploypolicy) that stacks and
// containers, and what clusters run (cluster.go), are checked against before they are deployed, and that what
// already runs is reported on. They share the admission record, approvals,
// waivers and alerts with the policies written in CEL, which are the way to
// write a rule the sets do not have.
//
// A tenant's work passes the tenant workload policy first
// (internal/tenancy/workload). A deploy policy can only refuse more; there
// is no rule here that allows anything.

// deployPrefix marks a deploy policy in waivers and breaches, and
// deployCheck its findings (deploy.<policy>.<rule>).
const (
	deployPrefix = "deploy:"
	deployCheck  = "deploy."
)

// overrideValidity is how long an administrator's override lets a held
// change through.
const overrideValidity = time.Hour

// DeployScope says what a deploy policy applies to; empty is every
// deployment of the platform itself.
type DeployScope struct {
	Selector
	// Labels narrow the policy to services with one of these labels, as
	// name or name=value.
	Labels []string `json:"labels,omitempty"`
	// Tenants is "" (the platform's own work only), "all" (tenants' work
	// too) or "chosen" (only the tenants in TenantIDs).
	Tenants   string  `json:"tenants,omitempty"`
	TenantIDs []int64 `json:"tenantIds,omitempty"`
}

func (s DeployScope) covers(a AssetInfo, t tenant.ID) bool {
	switch s.Tenants {
	case "all":
	case "chosen":
		if !slices.Contains(s.TenantIDs, int64(t)) {
			return false
		}
	default:
		if t != tenant.Platform {
			return false
		}
	}
	return s.Selector.matches(a)
}

// DeployPolicy is a stored rule set.
type DeployPolicy struct {
	ID          string              `json:"id"`
	Name        string              `json:"name"`
	Description string              `json:"description"`
	Rules       []deploypolicy.Rule `json:"rules"`
	Scope       DeployScope         `json:"scope"`
	Enabled     bool                `json:"enabled"`
	Pack        string              `json:"pack,omitempty"`
	Version     int                 `json:"version"`
	UpdatedAt   time.Time           `json:"updatedAt"`
	UpdatedBy   string              `json:"updatedBy"`
	Open        int                 `json:"openViolations"`
}

const deployColumns = `id::text,name,description,rules,scope,enabled,pack,version,updated_at,updated_by`

func scanDeploy(row pgx.Row) (DeployPolicy, error) {
	var p DeployPolicy
	var rules, scope []byte
	err := row.Scan(&p.ID, &p.Name, &p.Description, &rules, &scope, &p.Enabled, &p.Pack, &p.Version, &p.UpdatedAt, &p.UpdatedBy)
	if err != nil {
		return p, err
	}
	if err = json.Unmarshal(rules, &p.Rules); err != nil {
		return p, err
	}
	return p, json.Unmarshal(scope, &p.Scope)
}

func (m *Module) loadDeploy(ctx context.Context, id string) (DeployPolicy, error) {
	return scanDeploy(m.DB.QueryRow(ctx, `SELECT `+deployColumns+` FROM compliance_deploy_policies WHERE id::text=$1`, id))
}

func (m *Module) deployPolicies(ctx context.Context, enabledOnly bool) ([]DeployPolicy, error) {
	rows, err := m.DB.Query(ctx, `SELECT `+deployColumns+` FROM compliance_deploy_policies WHERE (NOT $1 OR enabled) ORDER BY name`, enabledOnly)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []DeployPolicy{}
	for rows.Next() {
		p, err := scanDeploy(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// deploySeverity is the highest severity a waiver of a deploy policy, or
// of one of its rules, covers.
func (m *Module) deploySeverity(ctx context.Context, ref string) (string, error) {
	id, rule, one := strings.Cut(strings.TrimPrefix(ref, deployPrefix), "/")
	p, err := m.loadDeploy(ctx, id)
	if err != nil {
		return "", errors.New("Unknown deploy policy")
	}
	worst := ""
	for _, r := range p.Rules {
		if info, ok := deploypolicy.Info(r.Rule); ok && (!one || r.Rule == rule) && (worst == "" || severityRank[info.Severity] > severityRank[worst]) {
			worst = info.Severity
		}
	}
	if worst == "" {
		return "", errors.New("The deploy policy has no such rule")
	}
	return worst, nil
}

// Deployment is what a stack is about to run.
type Deployment struct {
	Project string
	deploypolicy.Source
}

var modeNames = map[string]string{deploypolicy.Warn: "warn", deploypolicy.Approve: "approve", deploypolicy.Block: "enforce"}

// maxBreaches bounds what one decision records and shows. It never bounds
// what is decided on: exceptions apply first, and what an excepted policy
// breaks must not crowd out another policy's block.
const maxBreaches = 100

func shown(list []Breach) []Breach { return list[:min(len(list), maxBreaches)] }

// breachesOf runs policies on items, strictest first.
func breachesOf(policies []DeployPolicy, a AssetInfo, t tenant.ID, items []deploypolicy.Item, missing []string) []Breach {
	out := []Breach{}
	for _, p := range policies {
		if !p.Scope.covers(a, t) {
			continue
		}
		mine := items
		if len(p.Scope.Labels) > 0 {
			mine = slices.DeleteFunc(slices.Clone(items), func(it deploypolicy.Item) bool { return !it.HasLabel(p.Scope.Labels) })
			if len(mine) == 0 && len(missing) == 0 {
				continue
			}
		}
		for _, v := range deploypolicy.Check(p.Rules, mine, missing) {
			out = append(out, Breach{Policy: deployPrefix + p.ID, Name: p.Name, Version: p.Version, Mode: modeNames[v.Mode], Severity: v.Severity, Message: v.String(), Rule: v.Rule, Item: v.Item, Fix: v.Fix})
		}
	}
	strictestFirst(out)
	return out
}

func strictestFirst(list []Breach) {
	strict := map[string]int{"enforce": 0, "approve": 1, "warn": 2}
	sort.SliceStable(list, func(i, j int) bool { return strict[list[i].Mode] < strict[list[j].Mode] })
}

// deploySubject describes what a deployment changes, for a policy's scope:
// the stack or container with its own tags and project where it is known,
// and its server.
func (m *Module) deploySubject(ctx context.Context, envID, label string) AssetInfo {
	if keys := m.assetsOfSubject(ctx, envID, label); len(keys) > 0 {
		a := m.describe(ctx, keys[0])
		if a.Environment == "" {
			a.Environment = envID
		}
		return a
	}
	a := m.describe(ctx, ServerKey(envID))
	a.Kind, a.Name, _ = strings.Cut(label, " ")
	a.Key = ""
	return a
}

// contentDigest names a deployment's exact content. It is keyed, because
// the content may hold secrets and the digest is shown.
func (m *Module) contentDigest(parts ...string) string {
	h := hmac.New(sha256.New, m.Vault.Derive("deploy-policy-digest"))
	for _, p := range parts {
		fmt.Fprintf(h, "%d:%s\n", len(p), p)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func (m *Module) deployDigest(d Deployment) string {
	parts := append([]string{"stack", d.Project, strconv.FormatBool(d.Partial), strings.Join(d.Missing, "\n"), strings.Join(d.Services, "\n")}, d.Files...)
	keys := make([]string, 0, len(d.Variables))
	for k := range d.Variables {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		parts = append(parts, k, d.Variables[k])
	}
	return m.contentDigest(parts...)
}

// DeployAdmission checks a stack before it is deployed (the stacks
// module's Rules hook). A file that cannot be read is refused when there
// is a policy for it: what cannot be checked is not let through.
func (m *Module) DeployAdmission(ctx context.Context, env environments.Environment, d Deployment, out io.Writer) error {
	if tenant.Of(ctx) != tenant.Platform {
		// Checked where it is sent to the server (TenantAdmission).
		return nil
	}
	return m.admitStack(ctx, env.ID, tenant.Platform, d, out)
}

func (m *Module) admitStack(ctx context.Context, envID string, t tenant.ID, d Deployment, out io.Writer) error {
	policies, err := m.deployPolicies(ctx, true)
	if err != nil {
		return errors.New("Could not read deploy policies")
	}
	if len(policies) == 0 {
		return nil
	}
	label := "stack " + d.Project
	a := m.deploySubject(ctx, envID, label)
	policies = slices.DeleteFunc(policies, func(p DeployPolicy) bool { return !p.Scope.covers(a, t) })
	if len(policies) == 0 {
		return nil
	}
	items, missing, err := deploypolicy.FromCompose(d.Source)
	if err != nil {
		return fmt.Errorf("The deploy policies cannot be checked: %w", err)
	}
	return m.settle(ctx, "deploy", envID, label, m.deployDigest(d), breachesOf(policies, a, t, items, missing), m.envVar(ctx, envID), out)
}

// ContainerAdmission checks a container before it is created (the
// containers and moves modules' Rules hook). config is Docker's create
// request.
func (m *Module) ContainerAdmission(ctx context.Context, env environments.Environment, name string, config map[string]any, out io.Writer) error {
	if tenant.Of(ctx) != tenant.Platform {
		return nil
	}
	return m.admitContainer(ctx, env.ID, tenant.Platform, name, config, out)
}

func (m *Module) admitContainer(ctx context.Context, envID string, t tenant.ID, name string, config map[string]any, out io.Writer) error {
	policies, err := m.deployPolicies(ctx, true)
	if err != nil {
		return errors.New("Could not read deploy policies")
	}
	if len(policies) == 0 {
		return nil
	}
	label := "container " + name
	config = deploypolicy.Plain(config)
	// The environment decides nothing here and may hold secrets.
	delete(config, "Env")
	b, _ := json.Marshal(config)
	return m.settle(ctx, "deploy", envID, label, m.contentDigest("container", name, string(b)),
		breachesOf(policies, m.deploySubject(ctx, envID, label), t, []deploypolicy.Item{deploypolicy.FromCreate(name, config)}, nil), m.envVar(ctx, envID), out)
}

// TenantAdmission checks a tenant's prepared task on top of the tenant
// workload policy (agents.Module.TenantRules). The tenant learns which
// rule its work breaks, never the platform's policies' names.
func (m *Module) TenantAdmission(ctx context.Context, envID string, t tenant.ID, task agentprotocol.Task) error {
	ctx = tenant.With(ctx, tenant.Platform)
	var err error
	switch {
	case task.Kind == "compose" && (task.Action == "deploy" || task.Action == "create"):
		err = m.admitStack(ctx, envID, t, Deployment{Project: task.Project, Source: deploypolicy.Source{Files: []string{task.Definition}}}, io.Discard)
	case task.Kind == "docker" && task.Method == "POST":
		path, query, _ := strings.Cut(task.Path, "?")
		if !strings.HasSuffix(path, "/containers/create") {
			return nil
		}
		var config map[string]any
		if json.Unmarshal(task.Body, &config) != nil {
			return errors.New("Invalid container settings")
		}
		err = m.admitContainer(ctx, envID, t, queryValue(query, "name"), config, io.Discard)
	default:
		return nil
	}
	var held *refusal
	if !errors.As(err, &held) {
		if err != nil {
			return errors.New("Your provider's deployment rules could not be checked; try again later")
		}
		return nil
	}
	prefix := "t" + strconv.FormatInt(int64(t), 10) + "-"
	what := []string{}
	for _, b := range held.breaches {
		if s := strings.TrimPrefix(b.Message, prefix); !slices.Contains(what, s) && len(what) < 10 {
			what = append(what, s)
		}
	}
	if held.waiting {
		return &workload.Refused{What: "work your provider has to approve first (" + strings.Join(what, "; ") + ")"}
	}
	return &workload.Refused{What: strings.Join(what, "; ") + " (your provider's deployment rules)"}
}

// DeployNote is what a deployment would run into, in words, for plans.
type DeployNote struct {
	Mode    string `json:"mode"`
	Message string `json:"message"`
}

// preview decides without recording: what a deployment breaks and what
// would come of it (pass, warn, approve or block).
func (m *Module) preview(ctx context.Context, envID, label, digest string, breaches []Breach) (string, []Breach) {
	waivers, _ := m.activeWaivers(ctx)
	outcome, left := "pass", []Breach{}
	rank := map[string]string{"warn": "warn", "approve": "approve", "enforce": "block"}
	order := []string{"pass", "warn", "approve", "block"}
	for _, b := range breaches {
		if envID != "" && admissionWaiver(waivers, b, envID, label, digest) != "" {
			continue
		}
		left = append(left, b)
		if slices.Index(order, rank[b.Mode]) > slices.Index(order, outcome) {
			outcome = rank[b.Mode]
		}
	}
	return outcome, left
}

// StackNotes and ContainerNotes say what a planned deployment breaks,
// without recording anything (Resource Sync plans).
func (m *Module) StackNotes(ctx context.Context, envID string, d Deployment) []DeployNote {
	policies, err := m.deployPolicies(ctx, true)
	if err != nil || len(policies) == 0 {
		return nil
	}
	items, missing, err := deploypolicy.FromCompose(d.Source)
	if err != nil {
		return []DeployNote{{Mode: deploypolicy.Block, Message: "The deploy policies cannot be checked: " + err.Error()}}
	}
	label := "stack " + d.Project
	return m.notes(ctx, envID, label, m.deployDigest(d), breachesOf(policies, m.deploySubject(ctx, envID, label), tenant.Platform, items, missing))
}

func (m *Module) ContainerNotes(ctx context.Context, envID, name string, config map[string]any) []DeployNote {
	policies, err := m.deployPolicies(ctx, true)
	if err != nil || len(policies) == 0 {
		return nil
	}
	label := "container " + name
	return m.notes(ctx, envID, label, "", breachesOf(policies, m.deploySubject(ctx, envID, label), tenant.Platform, []deploypolicy.Item{deploypolicy.FromCreate(name, deploypolicy.Plain(config))}, nil))
}

func (m *Module) notes(ctx context.Context, envID, label, digest string, breaches []Breach) []DeployNote {
	_, left := m.preview(ctx, envID, label, digest, breaches)
	out := []DeployNote{}
	for _, b := range shown(left) {
		mode := b.Mode
		if mode == "enforce" {
			mode = deploypolicy.Block
		}
		out = append(out, DeployNote{Mode: mode, Message: b.Name + ": " + b.Message})
	}
	return out
}

// queueDeploy checks what runs, on one server or all of them, when there
// is a policy to check it against.
func (m *Module) queueDeploy(ctx context.Context, u platform.User, envID string) error {
	var any bool
	if err := m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM compliance_deploy_policies WHERE enabled)`).Scan(&any); err != nil || !any {
		return err
	}
	_, err := m.Jobs.Enqueue(ctx, u, "compliance.deploy", "compliance-deploy:"+envID, "Check what runs against the deploy policies", struct{ Environment string }{envID})
	return err
}

// executeDeploy is the compliance.deploy job. It only reports: nothing
// that runs is changed or stopped.
func (m *Module) executeDeploy(ctx context.Context, raw json.RawMessage, out io.Writer) error {
	var in struct{ Environment string }
	_ = json.Unmarshal(raw, &in)
	policies, err := m.deployPolicies(ctx, true)
	if err != nil {
		return err
	}
	return m.reportServers(ctx, in.Environment, policies, out)
}

// ReportRunning checks what one server runs now.
func (m *Module) ReportRunning(ctx context.Context, envID string, out io.Writer) error {
	policies, err := m.deployPolicies(ctx, true)
	if err != nil {
		return err
	}
	return m.reportServers(ctx, envID, policies, out)
}

func (m *Module) reportServers(ctx context.Context, envID string, policies []DeployPolicy, out io.Writer) error {
	servers, err := m.servers(ctx)
	if err != nil {
		return err
	}
	waivers, err := m.activeWaivers(ctx)
	if err != nil {
		return err
	}
	for _, s := range servers {
		if envID != "" && s.ID != envID || s.Agent == "" || s.Kind == "kubernetes" || m.Stacks == nil {
			continue
		}
		list, err := m.Stacks.Containers(ctx, s.ID)
		if err != nil {
			fmt.Fprintf(out, "%s: not checked, its containers could not be read.\n", s.Name)
			continue
		}
		n, err := m.reportRunning(ctx, s.ID, policies, waivers, list, jobs.Current(ctx))
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "%s: %d containers checked, %d violations.\n", s.Name, len(list), n)
	}
	return nil
}

// reportRunning records what a server's containers break as findings and
// resolves those that are gone.
func (m *Module) reportRunning(ctx context.Context, envID string, policies []DeployPolicy, waivers waiverSet, containers []map[string]any, jobID string) (int, error) {
	seen, assets, total := []string{}, map[string]bool{}, 0
	for _, c := range containers {
		if c["running"] != true {
			continue
		}
		name, _ := c["name"].(string)
		labels, _ := c["labels"].(map[string]any)
		text := func(k string) string { s, _ := labels[k].(string); return s }
		a := m.describe(ctx, ContainerKey(envID, name))
		a.Environment = envID
		owner := tenant.Platform
		if id := workload.OwnerOf(text(workload.Label), "/"+name); id > 0 {
			owner = tenant.ID(id)
		}
		byCheck := map[string]*Result{}
		order := []string{}
		for _, b := range breachesOf(policies, a, owner, []deploypolicy.Item{deploypolicy.FromFacts(c)}, nil) {
			// An exception for the container, or for the stack it is part of.
			if admissionWaiver(waivers, b, envID, "container "+name, "") != "" {
				continue
			}
			if project := text("com.docker.compose.project"); project != "" && admissionWaiver(waivers, b, envID, "stack "+project, "") != "" {
				continue
			}
			// Or for the Swarm service or stack whose task it is.
			if service := text("com.docker.swarm.service.name"); service != "" && admissionWaiver(waivers, b, envID, "swarm-service "+service, "") != "" {
				continue
			}
			if stack := text("com.docker.stack.namespace"); stack != "" && admissionWaiver(waivers, b, envID, "swarm-stack "+stack, "") != "" {
				continue
			}
			check := deployCheck + strings.TrimPrefix(b.Policy, deployPrefix) + "." + b.Rule
			if r := byCheck[check]; r != nil {
				ev := r.Evidence.(map[string]any)
				ev["message"] = ev["message"].(string) + "; " + strings.TrimPrefix(b.Message, name+": ")
				continue
			}
			info, _ := deploypolicy.Info(b.Rule)
			byCheck[check] = &Result{Check: check, Title: b.Name + ": " + info.Name, Severity: b.Severity, Status: "fail",
				Evidence: map[string]any{"message": strings.TrimPrefix(b.Message, name+": "), "policy": b.Name, "rule": b.Rule, "mode": b.Mode, "fix": b.Fix, "stack": text("com.docker.compose.project")}}
			order = append(order, check)
		}
		results := []Result{}
		for _, check := range order {
			results = append(results, *byCheck[check])
			seen = append(seen, check+"|"+a.Key)
		}
		total += len(results)
		if len(results) == 0 {
			continue
		}
		opened, err := m.record(ctx, "", "policy", a, "", results)
		if err != nil {
			return total, err
		}
		if len(opened) > 0 {
			assets[a.Key] = true
		}
	}
	gone, err := m.resolveDeploy(ctx, `environment_id::text=$1 AND NOT (check_id || '|' || asset)=ANY($2)`, "no longer broken", envID, seen)
	for _, a := range gone {
		assets[a] = true
	}
	for a := range assets {
		m.syncAlert(ctx, a)
	}
	return total, err
}

// resolveDeploy resolves deploy policies' findings that match where, and
// returns their assets.
func (m *Module) resolveDeploy(ctx context.Context, where, why string, args ...any) ([]string, error) {
	rows, err := m.DB.Query(ctx, `UPDATE compliance_findings SET state='resolved',resolved_at=now() WHERE check_id LIKE 'deploy.%' AND state<>'resolved' AND `+where+` RETURNING id::text,asset`, args...)
	if err != nil {
		return nil, err
	}
	ids, assets := []string{}, []string{}
	for rows.Next() {
		var id, a string
		if rows.Scan(&id, &a) == nil {
			ids, assets = append(ids, id), append(assets, a)
		}
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return nil, err
	}
	for _, id := range ids {
		if err = event(ctx, m.DB, id, "resolved", "", map[string]any{"why": why}); err != nil {
			return nil, err
		}
	}
	return assets, nil
}
