package compliance

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"wemanageit/internal/deploypolicy"
	"wemanageit/internal/platform/tenant"
)

// Deploy policies on clusters: Swarm stacks and services, and Kubernetes
// workloads, are held to the same rules, approvals, exceptions and override
// as Compose stacks.

// ClusterChange is a stack, service or workload about to be deployed.
type ClusterChange struct {
	// Environments are the servers it goes through: a Swarm's managers in
	// order, or the cluster. A policy that covers one of them applies, so
	// that losing a manager changes nothing. Decisions, approvals and
	// exceptions belong to the first.
	Environments []string
	// Asset is its inventory key, Subject what exceptions and decisions
	// call it, such as "swarm-stack shop".
	Asset, Subject string
	// Digest is its content, for approvals.
	Digest []string
	// Items reads what it runs.
	Items func() ([]deploypolicy.Item, []string, error)
}

// DeployPoliciesOn reports whether any deploy policy is switched on. Not
// knowing counts as yes, so that the check itself says what is wrong.
func (m *Module) DeployPoliciesOn(ctx context.Context) bool {
	list, err := m.deployPolicies(tenant.With(ctx, tenant.Platform), true)
	return err != nil || len(list) > 0
}

// ClusterAdmission checks one change on a cluster before it is made. A
// refusal says what to do, and an approval lets this content through.
func (m *Module) ClusterAdmission(ctx context.Context, c ClusterChange, out io.Writer) error {
	if len(c.Environments) == 0 {
		return errors.New("The deploy policies cannot be checked: no server is known for this change")
	}
	t := tenant.Of(ctx)
	ctx = tenant.With(ctx, tenant.Platform)
	policies, err := m.deployPolicies(ctx, true)
	if err != nil {
		return errors.New("Could not read deploy policies")
	}
	if len(policies) == 0 {
		return nil
	}
	groups := m.clusterGroups(ctx, c, t, policies)
	if len(groups) == 0 {
		return nil
	}
	items, missing, err := c.Items()
	if err != nil {
		return fmt.Errorf("The deploy policies cannot be checked: %w", err)
	}
	env := c.Environments[0]
	return m.settle(ctx, "deploy", env, c.Subject, m.contentDigest(append([]string{c.Subject}, c.Digest...)...), breachesIn(groups, t, items, missing), m.envVar(ctx, env), out)
}

// clusterGroup is the policies that cover a change through one server.
type clusterGroup struct {
	asset    AssetInfo
	policies []DeployPolicy
}

// clusterGroups finds the policies that cover a change through any of its
// servers. Each policy is asked once, for the first server it covers.
func (m *Module) clusterGroups(ctx context.Context, c ClusterChange, t tenant.ID, policies []DeployPolicy) []clusterGroup {
	left, groups := slices.Clone(policies), []clusterGroup{}
	for _, env := range c.Environments {
		if len(left) == 0 {
			break
		}
		a := m.clusterSubject(ctx, env, c)
		mine := []DeployPolicy{}
		left = slices.DeleteFunc(left, func(p DeployPolicy) bool {
			ok := p.Scope.covers(a, t)
			if ok {
				mine = append(mine, p)
			}
			return ok
		})
		if len(mine) > 0 {
			groups = append(groups, clusterGroup{a, mine})
		}
	}
	return groups
}

// breachesIn is what items break of the policies found, strictest first.
func breachesIn(groups []clusterGroup, t tenant.ID, items []deploypolicy.Item, missing []string) []Breach {
	out := []Breach{}
	for _, g := range groups {
		out = append(out, breachesOf(g.policies, g.asset, t, items, missing)...)
	}
	strictestFirst(out)
	return out
}

// clusterSubject describes a change for a policy's scope: the stack,
// service or workload as the inventory knows it, on one server.
func (m *Module) clusterSubject(ctx context.Context, env string, c ClusterChange) AssetInfo {
	server := m.describe(ctx, ServerKey(env))
	a := m.describe(ctx, c.Asset)
	_, a.Name, _ = strings.Cut(c.Subject, " ")
	a.Environment, a.Groups = env, server.Groups
	a.Tags = append(slices.Clone(a.Tags), server.Tags...)
	a.Project, a.Stage = firstNonEmpty(a.Project, server.Project), firstNonEmpty(a.Stage, server.Stage)
	return a
}

// SwarmStackAdmission checks a stack before docker stack deploy.
func (m *Module) SwarmStackAdmission(ctx context.Context, managers []string, swarm string, d Deployment, out io.Writer) error {
	d.Swarm = true
	return m.ClusterAdmission(ctx, ClusterChange{Environments: managers, Asset: "swarm-stack:" + swarm + "/" + d.Project, Subject: "swarm-stack " + d.Project,
		Digest: []string{swarm, m.deployDigest(d)}, Items: func() ([]deploypolicy.Item, []string, error) { return deploypolicy.FromCompose(d.Source) }}, out)
}

// SwarmServiceAdmission checks a service before it is created or changed.
// networks are the shared networks it joins, by name.
func (m *Module) SwarmServiceAdmission(ctx context.Context, managers []string, swarm, name string, spec map[string]any, networks []string, out io.Writer) error {
	spec = deploypolicy.Plain(spec)
	if task, ok := spec["TaskTemplate"].(map[string]any); ok {
		if c, ok := task["ContainerSpec"].(map[string]any); ok {
			// The environment decides nothing here and may hold secrets.
			delete(c, "Env")
		}
	}
	b, _ := json.Marshal(spec)
	return m.ClusterAdmission(ctx, ClusterChange{Environments: managers, Asset: "swarm-service:" + swarm + "/" + name, Subject: "swarm-service " + name,
		Digest: []string{swarm, string(b)}, Items: func() ([]deploypolicy.Item, []string, error) {
			return []deploypolicy.Item{deploypolicy.FromService(name, spec, networks)}, nil, nil
		}}, out)
}

// WorkloadAdmission checks Kubernetes objects before they are sent to a
// cluster. All of them are looked at before it answers, so one refusal
// names everything there is to fix.
func (m *Module) WorkloadAdmission(ctx context.Context, envID string, objects []map[string]any, out io.Writer) error {
	refused := []string{}
	for _, o := range objects {
		o = deploypolicy.Plain(o)
		w := deploypolicy.ReadWorkload(o)
		if len(w.Items) == 0 {
			continue
		}
		meta, _ := o["metadata"].(map[string]any)
		// What the cluster writes itself is not the content.
		delete(o, "status")
		for _, f := range []string{"resourceVersion", "uid", "creationTimestamp", "managedFields", "generation", "selfLink"} {
			delete(meta, f)
		}
		b, _ := json.Marshal(o)
		err := m.ClusterAdmission(ctx, ClusterChange{Environments: []string{envID}, Asset: WorkloadKey(envID, w.Namespace, w.Kind, w.Name), Subject: w.Subject(),
			Digest: []string{string(b)}, Items: func() ([]deploypolicy.Item, []string, error) { return w.Items, nil, nil }}, out)
		if err != nil {
			refused = append(refused, err.Error())
		}
	}
	if len(refused) > 5 {
		refused = append(refused[:5], fmt.Sprintf("and %d more", len(refused)-5))
	}
	if len(refused) > 0 {
		return errors.New(strings.Join(refused, "; "))
	}
	return nil
}
