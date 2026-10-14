package kubernetes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"wemanageit/internal/modules/environments"
	"wemanageit/internal/platform"
)

// Policy definitions WeManageIt keeps in the cluster. Each is a rule from
// the catalog with its parameters, or custom YAML, enforced by one of two
// engines:
//
//	vap         Kubernetes ValidatingAdmissionPolicy and binding (1.30+),
//	            named wemanageit-<policy>
//	gatekeeper  a Gatekeeper ConstraintTemplate per rule (wmi<rule>) and a
//	            constraint per policy
//
// Objects carry wemanageit.io/purpose=policy and wemanageit.io/policy, so
// reconciling can find and remove the ones no longer wanted.

// Policy is a policy definition and its state in the cluster.
type Policy struct {
	ID         string              `json:"id"`
	Name       string              `json:"name"`
	Template   string              `json:"template"`
	Engine     string              `json:"engine"`
	Params     map[string][]string `json:"params"`
	Action     string              `json:"action"`
	Namespaces []string            `json:"namespaces"`
	Custom     string              `json:"custom,omitempty"`
	Enabled    bool                `json:"enabled"`
	// State is pending, applied, waiting, error or disabled.
	State      string     `json:"state"`
	Message    string     `json:"message"`
	Violations *int       `json:"violations"`
	AppliedAt  *time.Time `json:"appliedAt"`
	CreatedBy  string     `json:"createdBy"`
	CreatedAt  time.Time  `json:"createdAt"`
}

// PolicyInput creates or changes a policy; dryRun returns the objects.
type PolicyInput struct {
	Name       string              `json:"name"`
	Template   string              `json:"template"`
	Engine     string              `json:"engine"`
	Params     map[string][]string `json:"params"`
	Action     string              `json:"action"`
	Namespaces []string            `json:"namespaces"`
	Custom     string              `json:"custom"`
	Enabled    *bool               `json:"enabled"`
	DryRun     bool                `json:"dryRun"`
}

// PolicyTemplate is a rule in the catalog.
type PolicyTemplate struct {
	ID          string        `json:"id"`
	Name        string        `json:"name"`
	Description string        `json:"description"`
	Params      []PolicyParam `json:"params"`
}

type PolicyParam struct {
	Name  string `json:"name"`
	Label string `json:"label"`
	Help  string `json:"help"`
}

// EngineState says whether an engine can enforce policies in the cluster.
type EngineState struct {
	Available bool   `json:"available"`
	Reason    string `json:"reason,omitempty"`
}

type PoliciesView struct {
	Policies  []Policy               `json:"policies"`
	Templates []PolicyTemplate       `json:"templates"`
	Engines   map[string]EngineState `json:"engines"`
	CheckedAt *time.Time             `json:"checkedAt"`
	Manage    bool                   `json:"manage"`
}

// PolicyPreview is what a policy puts in the cluster.
type PolicyPreview struct {
	YAML string `json:"yaml"`
}

var policyTemplates = []PolicyTemplate{
	{"require-limits", "Containers set CPU and memory limits", "Refuses pods and workloads with a container that has no CPU or memory limit.", []PolicyParam{}},
	{"allowed-registries", "Images come from allowed registries", "Refuses images from registries not on the list.", []PolicyParam{{"registries", "Registries", "Such as registry.example.com or ghcr.io/team, one per line"}}},
	{"no-latest", "Images are pinned", "Refuses images without a tag, or tagged latest; digests are always accepted.", []PolicyParam{}},
	{"no-privileged", "No privileged containers", "Refuses containers that run privileged.", []PolicyParam{}},
	{"required-labels", "Workloads carry labels", "Refuses workloads missing any of the labels.", []PolicyParam{{"labels", "Labels", "Label keys, one per line, such as team"}}},
	{"custom", "Custom", "Your own ValidatingAdmissionPolicy and binding, or Gatekeeper ConstraintTemplate and constraint, as YAML.", []PolicyParam{}},
}

var (
	policyKinds  = []string{"Pod", "Deployment", "StatefulSet", "DaemonSet", "ReplicaSet", "Job", "CronJob"}
	workloadKind = []string{"Deployment", "StatefulSet", "DaemonSet", "Job", "CronJob"}
)

func templateByID(id string) (PolicyTemplate, bool) {
	for _, t := range policyTemplates {
		if t.ID == id {
			return t, true
		}
	}
	return PolicyTemplate{}, false
}

func (in *PolicyInput) validate() error {
	if !dnsLabel.MatchString(in.Name) || len(in.Name) > 50 {
		return errors.New("Name the policy with lowercase letters, digits and dashes, up to 50 characters")
	}
	if _, ok := templateByID(in.Template); !ok {
		return errors.New("Choose a rule from the catalog, or custom")
	}
	if in.Engine != "vap" && in.Engine != "gatekeeper" {
		return errors.New("The engine is vap (Kubernetes admission policies) or gatekeeper")
	}
	if in.Action == "" {
		in.Action = "deny"
	}
	if !slices.Contains([]string{"deny", "warn", "audit"}, in.Action) {
		return errors.New("The action is deny, warn or audit")
	}
	if in.Params == nil {
		in.Params = map[string][]string{}
	}
	if in.Namespaces == nil {
		in.Namespaces = []string{}
	}
	for _, ns := range in.Namespaces {
		if !dnsLabel.MatchString(ns) {
			return errors.New("Invalid namespace " + ns)
		}
	}
	clean := func(key string, re *regexp.Regexp, what string) error {
		vals := []string{}
		for _, v := range in.Params[key] {
			if v = strings.TrimSpace(v); v == "" {
				continue
			}
			if !re.MatchString(v) || len(v) > 200 {
				return fmt.Errorf("%s is not %s", v, what)
			}
			vals = append(vals, v)
		}
		if len(vals) == 0 || len(vals) > 50 {
			return fmt.Errorf("List 1 to 50 %ss", strings.SplitN(what, " ", 2)[1])
		}
		in.Params = map[string][]string{key: vals}
		return nil
	}
	switch in.Template {
	case "allowed-registries":
		return clean("registries", registryPrefix, "a registry")
	case "required-labels":
		return clean("labels", labelKey, "a label")
	case "custom":
		in.Params = map[string][]string{}
		if strings.TrimSpace(in.Custom) == "" || len(in.Custom) > 256<<10 {
			return errors.New("Paste the policy's YAML (up to 256 KiB)")
		}
	default:
		in.Params = map[string][]string{}
	}
	if in.Template != "custom" {
		in.Custom = ""
	}
	return nil
}

func policyLabels(p Policy) map[string]any {
	return map[string]any{managedLabel: managedValue, purposeLabel: purposePolicy, policyLabel: p.Name}
}

func quoteList(vals []string) string {
	q := make([]string, len(vals))
	for i, v := range vals {
		q[i] = "'" + strings.ReplaceAll(v, "'", "") + "'"
	}
	return "[" + strings.Join(q, ", ") + "]"
}

// celImage spells an image the way fullImage does, in CEL.
const celFull = `(c.image.split('/').size() == 1 ? 'docker.io/library/' + c.image : (c.image.split('/')[0].contains('.') || c.image.split('/')[0].contains(':') || c.image.split('/')[0] == 'localhost') ? c.image : 'docker.io/' + c.image)`

// vapRule is a rule's CEL expression and message.
func vapRule(p Policy) (expr, msg string, workloadsOnly bool) {
	switch p.Template {
	case "require-limits":
		return "variables.containers.all(c, has(c.resources) && has(c.resources.limits) && 'cpu' in c.resources.limits && 'memory' in c.resources.limits)",
			"Every container needs CPU and memory limits", false
	case "allowed-registries":
		return "variables.containers.all(c, " + quoteList(p.Params["registries"]) + ".exists(r, " + celFull + ".startsWith(r.endsWith('/') ? r : r + '/') || c.image.startsWith(r.endsWith('/') ? r : r + '/')))",
			"Images must come from " + strings.Join(p.Params["registries"], ", "), false
	case "no-latest":
		return "variables.containers.all(c, c.image.contains('@') || (c.image.split('/')[c.image.split('/').size() - 1].contains(':') && !c.image.endsWith(':latest')))",
			"Images need a version tag other than latest, or a digest", false
	case "no-privileged":
		return "variables.containers.all(c, !has(c.securityContext) || !has(c.securityContext.privileged) || !c.securityContext.privileged)",
			"Containers may not run privileged", false
	case "required-labels":
		return quoteList(p.Params["labels"]) + ".all(l, has(object.metadata.labels) && l in object.metadata.labels)",
			"Workloads need the labels " + strings.Join(p.Params["labels"], ", "), true
	}
	return "", "", false
}

func resourcesFor(kinds []string) []any {
	plural := map[string]string{"Pod": "pods", "Deployment": "deployments", "StatefulSet": "statefulsets", "DaemonSet": "daemonsets", "ReplicaSet": "replicasets", "Job": "jobs", "CronJob": "cronjobs"}
	out := []any{}
	for _, k := range kinds {
		out = append(out, plural[k])
	}
	return out
}

// regoContainers collects the containers of a pod or workload.
const regoContainers = `containers[c] { c := input.review.object.spec.containers[_] }
containers[c] { c := input.review.object.spec.initContainers[_] }
containers[c] { c := input.review.object.spec.template.spec.containers[_] }
containers[c] { c := input.review.object.spec.template.spec.initContainers[_] }
containers[c] { c := input.review.object.spec.jobTemplate.spec.template.spec.containers[_] }
containers[c] { c := input.review.object.spec.jobTemplate.spec.template.spec.initContainers[_] }
`

var regoRules = map[string]string{
	"require-limits": regoContainers + `violation[{"msg": msg}] {
  c := containers[_]
  not c.resources.limits.cpu
  msg := sprintf("Container %v needs a CPU limit", [c.name])
}
violation[{"msg": msg}] {
  c := containers[_]
  not c.resources.limits.memory
  msg := sprintf("Container %v needs a memory limit", [c.name])
}
`,
	"allowed-registries": regoContainers + `full(image) = out {
  not contains(image, "/")
  out := concat("", ["docker.io/library/", image])
}
full(image) = out {
  parts := split(image, "/")
  count(parts) > 1
  not contains(parts[0], ".")
  not contains(parts[0], ":")
  parts[0] != "localhost"
  out := concat("", ["docker.io/", image])
}
full(image) = image {
  parts := split(image, "/")
  count(parts) > 1
  contains(parts[0], ".")
}
full(image) = image {
  parts := split(image, "/")
  count(parts) > 1
  contains(parts[0], ":")
}
full(image) = image {
  startswith(image, "localhost/")
}
allowed(image) {
  r := input.parameters.registries[_]
  prefix := concat("", [trim_suffix(r, "/"), "/"])
  startswith(full(image), prefix)
}
violation[{"msg": msg}] {
  c := containers[_]
  not allowed(c.image)
  msg := sprintf("Image %v is not from an allowed registry", [c.image])
}
`,
	"no-latest": regoContainers + `violation[{"msg": msg}] {
  c := containers[_]
  not contains(c.image, "@")
  endswith(c.image, ":latest")
  msg := sprintf("Image %v is tagged latest", [c.image])
}
violation[{"msg": msg}] {
  c := containers[_]
  not contains(c.image, "@")
  parts := split(c.image, "/")
  not contains(parts[count(parts) - 1], ":")
  msg := sprintf("Image %v has no tag", [c.image])
}
`,
	"no-privileged": regoContainers + `violation[{"msg": msg}] {
  c := containers[_]
  c.securityContext.privileged == true
  msg := sprintf("Container %v runs privileged", [c.name])
}
`,
	"required-labels": `violation[{"msg": msg}] {
  l := input.parameters.labels[_]
  not input.review.object.metadata.labels[l]
  msg := sprintf("Label %v is required", [l])
}
`,
}

// gatekeeperKind is a rule's constraint kind: WmiRequireLimits.
func gatekeeperKind(template string) string {
	out := "Wmi"
	for _, part := range strings.Split(template, "-") {
		out += strings.ToUpper(part[:1]) + part[1:]
	}
	return out
}

// renderPolicy is what a policy puts in the cluster.
func renderPolicy(p Policy) ([]map[string]any, error) {
	if p.Template == "custom" {
		objects, err := ParseManifests(p.Custom, "")
		if err != nil {
			return nil, err
		}
		if len(objects) > 20 {
			return nil, errors.New("A custom policy has at most 20 objects")
		}
		for _, o := range objects {
			api, kind, _, name := identity(o)
			group, _, _ := strings.Cut(api, "/")
			ok := p.Engine == "vap" && group == "admissionregistration.k8s.io" && (kind == "ValidatingAdmissionPolicy" || kind == "ValidatingAdmissionPolicyBinding") ||
				p.Engine == "gatekeeper" && (group == "templates.gatekeeper.sh" && kind == "ConstraintTemplate" || group == "constraints.gatekeeper.sh")
			if !ok {
				return nil, fmt.Errorf("%s %s is not an admission policy for the %s engine", kind, name, p.Engine)
			}
			md := obj(o["metadata"])
			l := obj(md["labels"])
			if l == nil {
				l = map[string]any{}
				md["labels"] = l
			}
			for k, v := range policyLabels(p) {
				l[k] = v
			}
		}
		return objects, nil
	}
	kinds := policyKinds
	if p.Template == "required-labels" {
		kinds = workloadKind
	}
	if p.Engine == "vap" {
		expr, msg, _ := vapRule(p)
		name := "wemanageit-" + p.Name
		selector := map[string]any{"matchExpressions": []any{map[string]any{"key": "kubernetes.io/metadata.name", "operator": "NotIn", "values": []any{"kube-system"}}}}
		if len(p.Namespaces) > 0 {
			selector = map[string]any{"matchExpressions": []any{map[string]any{"key": "kubernetes.io/metadata.name", "operator": "In", "values": anyList(p.Namespaces)}}}
		}
		action := map[string]string{"deny": "Deny", "warn": "Warn", "audit": "Audit"}[p.Action]
		return []map[string]any{
			{"apiVersion": "admissionregistration.k8s.io/v1", "kind": "ValidatingAdmissionPolicy", "metadata": map[string]any{"name": name, "labels": policyLabels(p)},
				"spec": map[string]any{
					"failurePolicy": "Fail",
					"matchConstraints": map[string]any{"resourceRules": []any{map[string]any{"apiGroups": []any{"", "apps", "batch"}, "apiVersions": []any{"*"},
						"operations": []any{"CREATE", "UPDATE"}, "resources": resourcesFor(kinds)}}},
					"variables": []any{
						map[string]any{"name": "spec", "expression": "object.kind == 'Pod' ? object.spec : object.kind == 'CronJob' ? object.spec.jobTemplate.spec.template.spec : object.spec.template.spec"},
						map[string]any{"name": "containers", "expression": "variables.spec.containers + (has(variables.spec.initContainers) ? variables.spec.initContainers : [])"},
					},
					"validations": []any{map[string]any{"expression": expr, "message": msg}},
				}},
			{"apiVersion": "admissionregistration.k8s.io/v1", "kind": "ValidatingAdmissionPolicyBinding", "metadata": map[string]any{"name": name, "labels": policyLabels(p)},
				"spec": map[string]any{"policyName": name, "validationActions": []any{action}, "matchResources": map[string]any{"namespaceSelector": selector}}},
		}, nil
	}
	kind := gatekeeperKind(p.Template)
	props := map[string]any{}
	params := map[string]any{}
	for key, vals := range p.Params {
		props[key] = map[string]any{"type": "array", "items": map[string]any{"type": "string"}}
		params[key] = anyList(vals)
	}
	tl := map[string]any{managedLabel: managedValue, purposeLabel: purposePolicy, policyTemplLabel: p.Template}
	template := map[string]any{"apiVersion": "templates.gatekeeper.sh/v1", "kind": "ConstraintTemplate", "metadata": map[string]any{"name": strings.ToLower(kind), "labels": tl},
		"spec": map[string]any{
			"crd":     map[string]any{"spec": map[string]any{"names": map[string]any{"kind": kind}, "validation": map[string]any{"openAPIV3Schema": map[string]any{"type": "object", "properties": props}}}},
			"targets": []any{map[string]any{"target": "admission.k8s.gatekeeper.sh", "rego": "package " + strings.ToLower(kind) + "\n\n" + regoRules[p.Template]}},
		}}
	match := map[string]any{"kinds": []any{map[string]any{"apiGroups": []any{"", "apps", "batch"}, "kinds": anyList(kinds)}}}
	if len(p.Namespaces) > 0 {
		match["namespaces"] = anyList(p.Namespaces)
	} else {
		match["excludedNamespaces"] = []any{"kube-system", gatekeeperNS}
	}
	spec := map[string]any{"enforcementAction": map[string]string{"deny": "deny", "warn": "warn", "audit": "dryrun"}[p.Action], "match": match}
	if len(params) > 0 {
		spec["parameters"] = params
	}
	constraint := map[string]any{"apiVersion": "constraints.gatekeeper.sh/v1beta1", "kind": kind, "metadata": map[string]any{"name": p.Name, "labels": policyLabels(p)}, "spec": spec}
	return []map[string]any{template, constraint}, nil
}

// ---- Storage ----

const policyColumns = `id::text,name,template,engine,params,action,namespaces,custom,enabled,state,message,violations,applied_at,created_by,created_at`

func scanPolicy(row interface{ Scan(...any) error }) (Policy, error) {
	var p Policy
	var params []byte
	err := row.Scan(&p.ID, &p.Name, &p.Template, &p.Engine, &params, &p.Action, &p.Namespaces, &p.Custom, &p.Enabled, &p.State, &p.Message, &p.Violations, &p.AppliedAt, &p.CreatedBy, &p.CreatedAt)
	_ = json.Unmarshal(params, &p.Params)
	if p.Params == nil {
		p.Params = map[string][]string{}
	}
	return p, err
}

func (m *Module) loadPolicies(ctx context.Context, env string) []Policy {
	out := []Policy{}
	rows, err := m.DB.Query(ctx, `SELECT `+policyColumns+` FROM kube_policies WHERE environment_id::text=$1 ORDER BY name`, env)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		if p, err := scanPolicy(rows); err == nil {
			out = append(out, p)
		}
	}
	return out
}

func (m *Module) engines(ctx context.Context, e environments.Environment, c *environments.TLSCredentials) map[string]EngineState {
	out := map[string]EngineState{"vap": {Available: true}, "gatekeeper": {Available: true}}
	var probe struct{}
	if _, err := m.get(ctx, e, c, "/apis/admissionregistration.k8s.io/v1/validatingadmissionpolicies?limit=1", &probe); err != nil {
		out["vap"] = EngineState{Reason: "This cluster has no ValidatingAdmissionPolicy API (Kubernetes 1.30 and later)"}
	}
	if _, err := m.get(ctx, e, c, "/apis/templates.gatekeeper.sh/v1/constrainttemplates?limit=1", &probe); err != nil {
		out["gatekeeper"] = EngineState{Reason: "Gatekeeper is not installed in this cluster"}
	}
	return out
}

func (m *Module) listPolicies(w http.ResponseWriter, r *http.Request) {
	e, c, ok := m.kubeCluster(w, r)
	if !ok {
		return
	}
	a, ok := m.allow(w, r, e.ID, VerbRead, "")
	if !ok {
		return
	}
	out := PoliciesView{Policies: m.loadPolicies(r.Context(), e.ID), Templates: policyTemplates, Engines: m.engines(r.Context(), e, c), Manage: a.Can(VerbManage, "")}
	var at time.Time
	if m.DB.QueryRow(r.Context(), `SELECT checked_at FROM kube_policy_runs WHERE environment_id::text=$1`, e.ID).Scan(&at) == nil {
		out.CheckedAt = &at
	}
	platform.JSON(w, 200, out)
}

func (m *Module) savePolicy(w http.ResponseWriter, r *http.Request) {
	e, c, ok := m.kubeCluster(w, r)
	if !ok {
		return
	}
	if _, ok := m.allow(w, r, e.ID, VerbManage, ""); !ok {
		return
	}
	if strings.HasPrefix(e.Endpoint, "agent://") {
		platform.Error(w, 400, "Clusters connected through an agent are read-only")
		return
	}
	var in PolicyInput
	if !platform.Decode(w, r, &in) {
		return
	}
	id := r.PathValue("policy")
	if id != "" {
		var name string
		if m.DB.QueryRow(r.Context(), `SELECT name FROM kube_policies WHERE id::text=$1 AND environment_id::text=$2`, id, e.ID).Scan(&name) != nil {
			platform.Error(w, 404, "Policy not found")
			return
		}
		in.Name = name
	}
	if err := in.validate(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	enabled := in.Enabled == nil || *in.Enabled
	p := Policy{ID: id, Name: in.Name, Template: in.Template, Engine: in.Engine, Params: in.Params, Action: in.Action, Namespaces: in.Namespaces, Custom: in.Custom, Enabled: enabled}
	objects, err := renderPolicy(p)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if in.DryRun {
		docs := []string{}
		for _, o := range objects {
			docs = append(docs, toYAML(o))
		}
		platform.JSON(w, 200, PolicyPreview{YAML: strings.Join(docs, "---\n")})
		return
	}
	if engine := m.engines(r.Context(), e, c)[in.Engine]; !engine.Available && enabled {
		platform.Error(w, 409, engine.Reason)
		return
	}
	params, _ := json.Marshal(in.Params)
	if id == "" {
		p.ID = platform.ID()
		_, err = m.DB.Exec(r.Context(), `INSERT INTO kube_policies(id,environment_id,name,template,engine,params,action,namespaces,custom,enabled,created_by) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`,
			p.ID, e.ID, p.Name, p.Template, p.Engine, params, p.Action, p.Namespaces, p.Custom, enabled, platform.CurrentUser(r).Username)
		if err != nil && strings.Contains(err.Error(), "unique") {
			platform.Error(w, 409, "A policy named "+p.Name+" already exists")
			return
		}
	} else {
		_, err = m.DB.Exec(r.Context(), `UPDATE kube_policies SET template=$2,engine=$3,params=$4,action=$5,namespaces=$6,custom=$7,enabled=$8,state='pending',message='' WHERE id::text=$1`,
			id, p.Template, p.Engine, params, p.Action, p.Namespaces, p.Custom, enabled)
	}
	if err != nil {
		platform.Error(w, 500, "Could not save the policy")
		return
	}
	action := "kubernetes.policy.update"
	if id == "" {
		action = "kubernetes.policy.create"
	}
	m.auditDetails(r, action, e.ID, map[string]any{"policy": p.Name, "template": p.Template, "engine": p.Engine, "action": p.Action, "enabled": enabled})
	_ = m.reconcilePolicies(r.Context(), e.ID)
	saved, err := scanPolicy(m.DB.QueryRow(r.Context(), `SELECT `+policyColumns+` FROM kube_policies WHERE id::text=$1`, p.ID))
	if err != nil {
		platform.Error(w, 500, "Could not read the policy")
		return
	}
	platform.JSON(w, 200, saved)
}

func (m *Module) deletePolicy(w http.ResponseWriter, r *http.Request) {
	e, _, ok := m.kubeCluster(w, r)
	if !ok {
		return
	}
	if _, ok := m.allow(w, r, e.ID, VerbManage, ""); !ok {
		return
	}
	var name string
	if m.DB.QueryRow(r.Context(), `DELETE FROM kube_policies WHERE id::text=$1 AND environment_id::text=$2 RETURNING name`, r.PathValue("policy"), e.ID).Scan(&name) != nil {
		platform.Error(w, 404, "Policy not found")
		return
	}
	m.auditDetails(r, "kubernetes.policy.delete", e.ID, map[string]any{"policy": name})
	if err := m.reconcilePolicies(r.Context(), e.ID); err != nil {
		platform.Error(w, 502, "The policy was deleted, but removing it from the cluster failed: "+err.Error())
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func (m *Module) reconcileNow(w http.ResponseWriter, r *http.Request) {
	e, _, ok := m.kubeCluster(w, r)
	if !ok {
		return
	}
	if _, ok := m.allow(w, r, e.ID, VerbManage, ""); !ok {
		return
	}
	if err := m.reconcilePolicies(r.Context(), e.ID); err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	m.listPolicies(w, r)
}

// ---- Reconciling ----

func (m *Module) setPolicyState(ctx context.Context, id, state, message string, violations *int, applied bool) {
	if applied {
		_, _ = m.DB.Exec(ctx, `UPDATE kube_policies SET state=$2,message=$3,violations=$4,applied_at=now() WHERE id::text=$1`, id, state, message, violations)
		return
	}
	_, _ = m.DB.Exec(ctx, `UPDATE kube_policies SET state=$2,message=$3,violations=$4 WHERE id::text=$1`, id, state, message, violations)
}

// reconcilePolicies applies a cluster's policies, restores ones changed in
// the cluster and removes the ones no longer wanted.
func (m *Module) reconcilePolicies(ctx context.Context, env string) error {
	e, c, err := m.Environments.Get(ctx, env)
	if err != nil {
		return errors.New("Environment unavailable")
	}
	if strings.HasPrefix(e.Endpoint, "agent://") {
		return errors.New("Clusters connected through an agent are read-only")
	}
	_, _ = m.DB.Exec(ctx, `INSERT INTO kube_policy_runs(environment_id,checked_at) VALUES($1,now()) ON CONFLICT(environment_id) DO UPDATE SET checked_at=now()`, env)
	policies := m.loadPolicies(ctx, env)
	engines := m.engines(ctx, e, c)
	wanted := map[string]bool{} // kind/name of every object a policy keeps
	templates := map[string]bool{}
	for _, p := range policies {
		if !p.Enabled {
			m.setPolicyState(ctx, p.ID, "disabled", "", nil, false)
			continue
		}
		objects, err := renderPolicy(p)
		if err != nil {
			m.setPolicyState(ctx, p.ID, "error", err.Error(), nil, false)
			continue
		}
		for _, o := range objects {
			_, kind, _, name := identity(o)
			wanted[kind+"/"+name] = true
			if kind == "ConstraintTemplate" {
				templates[name] = true
			}
		}
		if !engines[p.Engine].Available {
			m.setPolicyState(ctx, p.ID, "error", engines[p.Engine].Reason, nil, false)
			continue
		}
		changes, err := m.ApplyObjects(ctx, env, objects, ApplyOptions{Show: true}, nil)
		if err != nil {
			if p.Engine == "gatekeeper" && len(changes) > 0 {
				m.setPolicyState(ctx, p.ID, "waiting", "Gatekeeper is creating the constraint kind; the constraint is applied on the next check", nil, false)
			} else {
				m.setPolicyState(ctx, p.ID, "error", err.Error(), nil, false)
			}
			continue
		}
		msg := ""
		if p.State == "applied" {
			for _, ch := range changes {
				if ch.Action == "update" {
					msg = "Changed in the cluster; restored " + m.now().UTC().Format("2006-01-02 15:04") + " UTC"
					m.systemAudit(ctx, "kubernetes.policy.restore", env, "success", map[string]any{"policy": p.Name, "kind": ch.Kind, "name": ch.Name})
					break
				}
			}
			if msg == "" && strings.HasPrefix(p.Message, "Changed in the cluster") {
				msg = p.Message
			}
		}
		var violations *int
		if p.Engine == "gatekeeper" {
			for _, o := range objects {
				if api, kind, _, name := identity(o); strings.HasPrefix(api, "constraints.gatekeeper.sh/") {
					var st struct {
						Status struct {
							TotalViolations *int `json:"totalViolations"`
						} `json:"status"`
					}
					if _, err := m.get(ctx, e, c, "/apis/"+api+"/"+strings.ToLower(kind)+"/"+name, &st); err == nil && st.Status.TotalViolations != nil {
						n := *st.Status.TotalViolations
						if violations != nil {
							n += *violations
						}
						violations = &n
					}
				}
			}
		}
		m.setPolicyState(ctx, p.ID, "applied", msg, violations, true)
	}
	// Remove what WeManageIt put there and no policy wants any more.
	stale := []map[string]any{}
	collect := func(path, apiVersion, kind string) {
		var l struct {
			Items []struct {
				Metadata struct{ Name string } `json:"metadata"`
			} `json:"items"`
		}
		if _, err := m.get(ctx, e, c, path+"?labelSelector="+purposeLabel+"%3D"+purposePolicy, &l); err != nil {
			return
		}
		for _, it := range l.Items {
			if !wanted[kind+"/"+it.Metadata.Name] && !(kind == "ConstraintTemplate" && templates[it.Metadata.Name]) {
				stale = append(stale, map[string]any{"apiVersion": apiVersion, "kind": kind, "metadata": map[string]any{"name": it.Metadata.Name}})
			}
		}
	}
	if engines["vap"].Available {
		// Delete runs in reverse: bindings go before their policies.
		collect("/apis/admissionregistration.k8s.io/v1/validatingadmissionpolicies", "admissionregistration.k8s.io/v1", "ValidatingAdmissionPolicy")
		collect("/apis/admissionregistration.k8s.io/v1/validatingadmissionpolicybindings", "admissionregistration.k8s.io/v1", "ValidatingAdmissionPolicyBinding")
	}
	if engines["gatekeeper"].Available {
		var tl struct {
			Items []struct {
				Metadata struct{ Name string } `json:"metadata"`
				Spec     struct {
					CRD struct {
						Spec struct {
							Names struct{ Kind string } `json:"names"`
						} `json:"spec"`
					} `json:"crd"`
				} `json:"spec"`
			} `json:"items"`
		}
		// Constraints go before their templates.
		collect("/apis/templates.gatekeeper.sh/v1/constrainttemplates", "templates.gatekeeper.sh/v1", "ConstraintTemplate")
		if _, err := m.get(ctx, e, c, "/apis/templates.gatekeeper.sh/v1/constrainttemplates?labelSelector="+purposeLabel+"%3D"+purposePolicy, &tl); err == nil {
			for _, t := range tl.Items {
				if kind := t.Spec.CRD.Spec.Names.Kind; kind != "" {
					collect("/apis/constraints.gatekeeper.sh/v1beta1/"+strings.ToLower(kind), "constraints.gatekeeper.sh/v1beta1", kind)
				}
			}
		}
	}
	if len(stale) > 0 {
		if err := m.Delete(ctx, env, stale, io.Discard); err != nil {
			return err
		}
		names := []string{}
		for _, s := range stale {
			names = append(names, str(s["kind"])+" "+str(obj(s["metadata"])["name"]))
		}
		m.systemAudit(ctx, "kubernetes.policy.remove", env, "success", map[string]any{"objects": names})
	}
	return nil
}

// reconcilePoliciesDue reconciles the clusters whose policies were last
// checked longer ago than the check interval.
func (m *Module) reconcilePoliciesDue(ctx context.Context) {
	rows, err := m.DB.Query(ctx, `SELECT DISTINCT p.environment_id::text FROM kube_policies p LEFT JOIN kube_policy_runs r ON r.environment_id=p.environment_id
 WHERE r.checked_at IS NULL OR r.checked_at < now() - make_interval(secs => $1) LIMIT 20`, m.checkEvery().Seconds())
	if err != nil {
		return
	}
	envs := []string{}
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			envs = append(envs, id)
		}
	}
	rows.Close()
	for _, env := range envs {
		if ctx.Err() != nil {
			return
		}
		_ = m.reconcilePolicies(ctx, env)
	}
}
