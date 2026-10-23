package compliance

import (
	"context"
	"net/http"
	"slices"
	"strings"

	"wemanageit/internal/modules/fleets"
	"wemanageit/internal/platform"
)

// PolicyConvert asks for the CEL equivalents of a Fleets policy's rules;
// Apply creates them and switches the Fleets policy to report only.
type PolicyConvert struct {
	FleetPolicy string `json:"fleetPolicyId"`
	Apply       bool   `json:"apply"`
}

// PolicyConversion is the proposed policies with a side-by-side check on
// the current saved stacks: what Fleets reports against what the CEL
// policies report. They must agree before Apply is allowed.
type PolicyConversion struct {
	Policies   []PolicyInput    `json:"policies"`
	Comparison []ConvertCompare `json:"comparison"`
	Agree      bool             `json:"agree"`
	Applied    []string         `json:"applied,omitempty"`
}

// ConvertCompare is one stack's verdict under Fleets and under CEL.
type ConvertCompare struct {
	Subject string   `json:"subject"`
	Fleets  []string `json:"fleets"`
	CEL     []string `json:"cel"`
	Agree   bool     `json:"agree"`
}

// equivalents builds CEL policies for a Fleets policy's rules.
func equivalents(p fleets.Policy) []PolicyInput {
	r := p.Rules
	admission := "audit"
	if p.Enforce {
		admission = "enforce"
	}
	selector := Selector{Groups: p.GroupIDs}
	out := []PolicyInput{}
	add := func(template string, params map[string]any) {
		t, ok := templateByID(template)
		if !ok {
			return
		}
		out = append(out, PolicyInput{Name: p.Name + ": " + t.Name, Template: template, Admission: admission, Selector: selector, Params: params,
			Description: "Converted from the Fleets governance policy " + p.Name + "."})
	}
	if len(r.Registries.Allowed) > 0 {
		list := []any{}
		for _, h := range r.Registries.Allowed {
			list = append(list, h)
		}
		add("approved-registries", map[string]any{"registries": list})
	}
	if r.Registries.RequireDigest {
		add("images-by-digest", nil)
	}
	if r.Registries.ForbidLatest {
		add("no-latest", nil)
	}
	d := r.Docker
	if d.ForbidPrivileged {
		// Fleets refuses privileged services outright: enforce, not approve.
		add("no-privileged-without-approval", nil)
		out[len(out)-1].Admission = admission
		out[len(out)-1].Subjects = []string{"compose"}
	}
	if d.ForbidHostNamespaces {
		add("no-host-namespaces", nil)
	}
	if d.ForbidBindMounts {
		paths := []any{}
		for _, p := range d.AllowedBindPaths {
			paths = append(paths, p)
		}
		add("no-bind-mounts", map[string]any{"allowedPaths": paths})
	}
	if d.ForbidDevices {
		add("no-devices", nil)
	}
	if d.ForbidCapabilities {
		add("no-added-capabilities", nil)
	}
	if d.ForbidSysctls {
		add("no-sysctls", nil)
	}
	if d.RequireRestartPolicy {
		add("restart-policy", nil)
	}
	if d.RequireMemoryLimit {
		add("memory-limit", nil)
	}
	if len(d.RequiredLabels) > 0 {
		labels := []any{}
		for _, l := range d.RequiredLabels {
			labels = append(labels, l)
		}
		add("required-labels", map[string]any{"labels": labels})
	}
	k := r.Kubernetes
	if k.ForbidDefaultNamespace {
		add("k8s-no-default-namespace", nil)
	}
	if len(k.AllowedNamespaces) > 0 {
		ns := []any{}
		for _, n := range k.AllowedNamespaces {
			ns = append(ns, n)
		}
		add("k8s-allowed-namespaces", map[string]any{"namespaces": ns})
	}
	if k.ForbidPrivileged {
		add("k8s-no-privilege-escalation", nil)
	}
	if k.ForbidHostNamespaces {
		add("k8s-no-host-namespaces", nil)
	}
	if k.ForbidHostPath {
		add("k8s-no-host-path", nil)
	}
	if k.RequireResourceLimits {
		add("k8s-resource-limits", nil)
	}
	if k.RequireNonRoot {
		add("k8s-non-root", nil)
	}
	if len(k.AllowedServiceTypes) > 0 {
		types := []any{}
		for _, t := range k.AllowedServiceTypes {
			types = append(types, t)
		}
		add("k8s-service-types", map[string]any{"types": types})
	}
	if len(k.RequiredLabels) > 0 {
		labels := []any{}
		for _, l := range k.RequiredLabels {
			labels = append(labels, l)
		}
		add("k8s-required-labels", map[string]any{"labels": labels})
	}
	return out
}

func (m *Module) convertPolicies(w http.ResponseWriter, r *http.Request) {
	if !admin(w, r) {
		return
	}
	var in PolicyConvert
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	if m.Fleets == nil {
		platform.Error(w, 409, "Fleets are unavailable")
		return
	}
	list, err := m.Fleets.Policies(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not load Fleets policies")
		return
	}
	i := slices.IndexFunc(list, func(p fleets.Policy) bool { return p.ID == in.FleetPolicy })
	if i < 0 {
		platform.Error(w, 404, "Fleets policy not found")
		return
	}
	fp := list[i]
	out := PolicyConversion{Policies: equivalents(fp), Comparison: []ConvertCompare{}, Agree: true}
	for j := range out.Policies {
		if err := m.normalizePolicy(ctx, &out.Policies[j]); err != nil {
			platform.Error(w, 500, "A converted policy is invalid: "+err.Error())
			return
		}
	}
	out.Comparison, out.Agree = m.compareConversion(ctx, fp, out.Policies)
	if in.Apply {
		if !out.Agree {
			platform.Error(w, 409, "The converted policies do not report the same as the Fleets policy on current stacks; see the comparison")
			return
		}
		u := platform.CurrentUser(r)
		for _, p := range out.Policies {
			saved, err := m.savePolicy(ctx, "", p, u.Username, "fleets")
			if err != nil {
				platform.Error(w, 409, "Could not create "+p.Name+": "+err.Error())
				return
			}
			out.Applied = append(out.Applied, saved.ID)
		}
		if err := m.Fleets.ReportOnly(ctx, fp.ID, u.Username); err != nil {
			platform.Error(w, 500, "Policies were created, but the Fleets policy could not be switched to report only")
			return
		}
		platform.Audit(m.DB, r, "compliance.policy.convert", fp.ID, "success")
	}
	platform.JSON(w, 200, out)
}

// compareConversion checks each saved stack of the policy's groups under
// the Fleets rules and under the converted CEL policies.
func (m *Module) compareConversion(ctx context.Context, fp fleets.Policy, policies []PolicyInput) ([]ConvertCompare, bool) {
	out := []ConvertCompare{}
	agree := true
	if m.Stacks == nil {
		return out, true
	}
	members, _ := m.Fleets.Members(ctx, fp.GroupIDs)
	stacks, err := m.Stacks.Saved(ctx)
	if err != nil {
		return out, false
	}
	for _, s := range stacks {
		if !slices.Contains(members, s.Environment) {
			continue
		}
		c := ConvertCompare{Subject: "stack " + s.Name, Fleets: []string{}, CEL: []string{}}
		for _, f := range fp.Rules.CheckCompose(s.Definition) {
			c.Fleets = append(c.Fleets, f.Rule)
		}
		input, err := ComposeInput(s.Name, s.Definition)
		if err != nil {
			continue
		}
		for _, p := range policies {
			if !slices.Contains(p.Subjects, "compose") {
				continue
			}
			ok, err := m.EvalBool(ctx, p.Expr, Vars{Input: input, Params: p.Params, Env: m.envVar(ctx, s.Environment)})
			if err != nil || !ok {
				c.CEL = append(c.CEL, p.Template)
			}
		}
		c.Agree = (len(c.Fleets) == 0) == (len(c.CEL) == 0)
		if !c.Agree {
			agree = false
		}
		out = append(out, c)
	}
	return out, agree
}

// fleetSource adapts the fleets module for compliance.
type fleetSource struct{ m *fleets.Module }

// FleetsSource adapts the fleets module.
func FleetsSource(m *fleets.Module) FleetSource { return fleetSource{m} }

func (f fleetSource) Policies(ctx context.Context) ([]fleets.Policy, error) {
	return f.m.ListPolicies(ctx)
}

func (f fleetSource) GroupsOf(ctx context.Context, environmentID string) ([]string, error) {
	return f.m.GroupsOf(ctx, environmentID)
}

func (f fleetSource) Members(ctx context.Context, groupIDs []string) ([]string, error) {
	return f.m.MemberEnvironments(ctx, groupIDs)
}

func (f fleetSource) ReportOnly(ctx context.Context, policyID, actor string) error {
	return f.m.ReportOnly(ctx, policyID, actor)
}

// Sources shows Fleets policies read-only among compliance policies.
func (f fleetSource) Sources(ctx context.Context) ([]Policy, error) {
	list, err := f.m.ListPolicies(ctx)
	if err != nil {
		return nil, err
	}
	out := []Policy{}
	for _, p := range list {
		admission := "audit"
		if p.Enforce {
			admission = "enforce"
		}
		open := 0
		if p.Report != nil {
			open = len(p.Report.Findings)
		}
		rules := []string{}
		for _, e := range equivalents(p) {
			rules = append(rules, e.Template)
		}
		out = append(out, Policy{ID: "fleets:" + p.ID, Name: p.Name, Description: strings.TrimSpace(p.Description + " Rules: " + strings.Join(rules, ", ")),
			Subjects: []string{"compose", "manifest", "image"}, Selector: Selector{Groups: p.GroupIDs}, Severity: "medium", Admission: admission, Continuous: true, Enabled: true,
			Origin: "fleets", ReadOnly: true, Open: open, Params: map[string]any{}, Controls: []ControlRef{}, Version: p.Version, UpdatedAt: p.UpdatedAt, UpdatedBy: p.UpdatedBy})
	}
	return out, nil
}
