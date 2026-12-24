package compliance

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"

	"wemanageit/internal/deploypolicy"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/tenancy/workload"
)

// What already runs, held against the deploy policies: containers on
// servers with an agent (reportRunning), the services of connected Swarms
// and the workloads of Kubernetes clusters. All of it only reports.

// RunningSwarm is a connected Swarm and its services. Err says why they
// could not be read.
type RunningSwarm struct {
	ID, Name string
	// Managers are the servers of its managers, in order.
	Managers []string
	Services []RunningService
	Err      error
}

// RunningService is a Swarm service: its Docker specification and the
// shared networks it joins, by name.
type RunningService struct {
	ID, Name, Stack string
	Spec            map[string]any
	Networks        []string
}

// subjectResults turns what one subject breaks into results, one for each
// rule of each policy. excepted leaves out what an exception covers.
func subjectResults(breaches []Breach, name, stack string, excepted func(Breach) bool) []Result {
	out, at := []Result{}, map[string]int{}
	for _, b := range breaches {
		if excepted(b) {
			continue
		}
		// The subject is named beside the message. Of a workload, the
		// container stays: "Deployment shop/web (app): ..." is "app: ...".
		message := b.Message
		if rest, ok := strings.CutPrefix(message, name+": "); ok {
			message = rest
		} else if rest, ok := strings.CutPrefix(message, name+" ("); ok {
			message = strings.Replace(rest, "): ", ": ", 1)
		}
		check := deployCheck + strings.TrimPrefix(b.Policy, deployPrefix) + "." + b.Rule
		if i, ok := at[check]; ok {
			ev := out[i].Evidence.(map[string]any)
			ev["message"] = ev["message"].(string) + "; " + message
			continue
		}
		info, _ := deploypolicy.Info(b.Rule)
		at[check] = len(out)
		out = append(out, Result{Check: check, Title: b.Name + ": " + info.Name, Severity: b.Severity, Status: "fail",
			Evidence: map[string]any{"message": message, "policy": b.Name, "rule": b.Rule, "mode": b.Mode, "fix": b.Fix, "stack": stack}})
	}
	return out
}

// runningReport records the violations of a group of assets and resolves
// the group's findings that are gone.
type runningReport struct {
	m      *Module
	seen   []string
	alerts map[string]bool
	total  int
}

func (m *Module) newReport() *runningReport {
	return &runningReport{m: m, seen: []string{}, alerts: map[string]bool{}}
}

func (r *runningReport) add(ctx context.Context, a AssetInfo, results []Result) error {
	if len(results) == 0 {
		return nil
	}
	for _, x := range results {
		r.seen = append(r.seen, x.Check+"|"+a.Key)
	}
	r.total += len(results)
	opened, err := r.m.record(ctx, "", "policy", a, "", results)
	if err == nil && len(opened) > 0 {
		r.alerts[a.Key] = true
	}
	return err
}

// close resolves what was not seen among the assets whose key starts with
// prefix, except the assets in keep, of which nothing is known now.
func (r *runningReport) close(ctx context.Context, prefix string, keep []string) error {
	if keep == nil {
		keep = []string{}
	}
	gone, err := r.m.resolveDeploy(ctx, `starts_with(asset,$1) AND NOT (check_id || '|' || asset)=ANY($2) AND NOT asset=ANY($3)`, "no longer broken", prefix, r.seen, keep)
	for _, a := range gone {
		r.alerts[a] = true
	}
	for a := range r.alerts {
		r.m.syncAlert(ctx, a)
	}
	return err
}

// reportServers checks what runs on one server or cluster, or on all of
// them and on every connected Swarm.
func (m *Module) reportServers(ctx context.Context, envID string, policies []DeployPolicy, out io.Writer) error {
	servers, err := m.servers(ctx)
	if err != nil {
		return err
	}
	waivers, err := m.activeWaivers(ctx)
	if err != nil {
		return err
	}
	// The containers of a connected Swarm's services are reported once, as
	// the service, so a server's report needs to know the Swarms too.
	swarms := sync.OnceValues(func() ([]RunningSwarm, error) {
		if m.Swarms == nil {
			return nil, nil
		}
		return m.Swarms(ctx)
	})
	for _, s := range servers {
		if envID != "" && s.ID != envID {
			continue
		}
		if s.Kind == "kubernetes" {
			if err = m.reportCluster(ctx, s, policies, waivers, out); err != nil {
				return err
			}
			continue
		}
		if s.Agent == "" || m.Stacks == nil {
			continue
		}
		list, err := m.Stacks.Containers(ctx, s.ID)
		if err != nil {
			fmt.Fprintf(out, "%s: not checked, its containers could not be read.\n", s.Name)
			continue
		}
		n, err := m.reportRunning(ctx, s.ID, policies, waivers, list, swarms)
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "%s: %d containers checked, %d violations.\n", s.Name, len(list), n)
	}
	if envID != "" {
		return nil
	}
	list, err := swarms()
	if err != nil {
		fmt.Fprintln(out, "Swarms: not checked, they could not be read.")
		return nil
	}
	return m.reportSwarms(ctx, list, policies, waivers, out)
}

// reportCluster checks the workloads of a Kubernetes cluster, and the
// Services that open ports on its nodes.
func (m *Module) reportCluster(ctx context.Context, s server, policies []DeployPolicy, waivers waiverSet, out io.Writer) error {
	if m.Cluster == nil {
		return nil
	}
	objects, err := m.Cluster.Running(ctx, s.ID)
	if err != nil {
		// Not knowing what runs changes nothing that was found before.
		fmt.Fprintf(out, "%s: not checked, its workloads could not be read.\n", s.Name)
		return nil
	}
	r, n := m.newReport(), 0
	for _, o := range objects {
		w := deploypolicy.ReadWorkload(o)
		if len(w.Items) == 0 {
			continue
		}
		n++
		c := ClusterChange{Environments: []string{s.ID}, Asset: WorkloadKey(s.ID, w.Namespace, w.Kind, w.Name), Subject: w.Subject()}
		breaches := breachesIn(m.clusterGroups(ctx, c, tenant.Platform, policies), tenant.Platform, w.Items, nil)
		if len(breaches) == 0 {
			continue
		}
		a := m.clusterSubject(ctx, s.ID, c)
		if err = r.add(ctx, a, subjectResults(breaches, w.Items[0].Name, "", func(b Breach) bool {
			return admissionWaiver(waivers, b, s.ID, c.Subject, "") != ""
		})); err != nil {
			return err
		}
	}
	if err = r.close(ctx, "k8s-object:"+s.ID+"/", nil); err != nil {
		return err
	}
	fmt.Fprintf(out, "%s: %d workloads checked, %d violations.\n", s.Name, n, r.total)
	return nil
}

// reportSwarms checks the services of every connected Swarm.
func (m *Module) reportSwarms(ctx context.Context, list []RunningSwarm, policies []DeployPolicy, waivers waiverSet, out io.Writer) error {
	ids := []string{}
	for _, s := range list {
		ids = append(ids, s.ID)
		if s.Err != nil || len(s.Managers) == 0 {
			fmt.Fprintf(out, "%s: not checked, its services could not be read.\n", s.Name)
			continue
		}
		prefix, first, r := "swarm-service:"+s.ID+"/", s.Managers[0], m.newReport()
		for _, service := range s.Services {
			c := ClusterChange{Environments: s.Managers, Asset: prefix + service.Name, Subject: "swarm-service " + service.Name}
			items := []deploypolicy.Item{deploypolicy.FromService(service.Name, deploypolicy.Plain(service.Spec), service.Networks)}
			breaches := breachesIn(m.clusterGroups(ctx, c, tenant.Platform, policies), tenant.Platform, items, nil)
			if len(breaches) == 0 {
				continue
			}
			a := m.clusterSubject(ctx, first, c)
			if err := r.add(ctx, a, subjectResults(breaches, service.Name, service.Stack, func(b Breach) bool {
				return admissionWaiver(waivers, b, first, c.Subject, "") != "" ||
					service.Stack != "" && admissionWaiver(waivers, b, first, "swarm-stack "+service.Stack, "") != ""
			})); err != nil {
				return err
			}
		}
		// Findings follow the first manager, who decides who may see them.
		if _, err := m.DB.Exec(ctx, `UPDATE compliance_findings SET environment_id=$2 WHERE check_id LIKE 'deploy.%' AND starts_with(asset,$1) AND environment_id IS DISTINCT FROM $2::uuid`, prefix, first); err != nil {
			return err
		}
		if err := r.close(ctx, prefix, nil); err != nil {
			return err
		}
		fmt.Fprintf(out, "%s: %d Swarm services checked, %d violations.\n", s.Name, len(s.Services), r.total)
	}
	// Swarms that are not connected any more.
	gone, err := m.resolveDeploy(ctx, `starts_with(asset,'swarm-service:') AND NOT split_part(substr(asset,15),'/',1)=ANY($1)`, "the Swarm is no longer connected", ids)
	for _, a := range gone {
		m.syncAlert(ctx, a)
	}
	return err
}

// swarmTask says what a server's report does with a container of a Swarm
// service: "service" when the service itself is reported, "unknown" when a
// Swarm that could not be read may hold it, and "" to report it here.
func swarmTask(serviceID string, swarms func() ([]RunningSwarm, error)) string {
	if serviceID == "" {
		return ""
	}
	list, err := swarms()
	if err != nil {
		return "unknown"
	}
	unread := false
	for _, s := range list {
		unread = unread || s.Err != nil
		if slices.ContainsFunc(s.Services, func(x RunningService) bool { return x.ID == serviceID }) {
			return "service"
		}
	}
	if unread {
		return "unknown"
	}
	return ""
}

// reportRunning records what a server's containers break as findings and
// resolves those that are gone.
func (m *Module) reportRunning(ctx context.Context, envID string, policies []DeployPolicy, waivers waiverSet, containers []map[string]any, swarms func() ([]RunningSwarm, error)) (int, error) {
	r, keep := m.newReport(), []string{}
	for _, c := range containers {
		if c["running"] != true {
			continue
		}
		name, _ := c["name"].(string)
		labels, _ := c["labels"].(map[string]any)
		text := func(k string) string { s, _ := labels[k].(string); return s }
		switch swarmTask(text("com.docker.swarm.service.id"), swarms) {
		case "service":
			continue
		case "unknown":
			keep = append(keep, ContainerKey(envID, name))
			continue
		}
		a := m.describe(ctx, ContainerKey(envID, name))
		a.Environment = envID
		// An exception for the container, for the stack it is part of, or
		// for the Swarm service or stack whose task it is.
		subjects := []string{"container " + name}
		for _, l := range [][2]string{{"stack ", "com.docker.compose.project"}, {"swarm-service ", "com.docker.swarm.service.name"}, {"swarm-stack ", "com.docker.stack.namespace"}} {
			if v := text(l[1]); v != "" {
				subjects = append(subjects, l[0]+v)
			}
		}
		owner := tenant.Platform
		if id := workload.OwnerOf(text(workload.Label), "/"+name); id > 0 {
			owner = tenant.ID(id)
		}
		breaches := breachesOf(policies, a, owner, []deploypolicy.Item{deploypolicy.FromFacts(c)}, nil)
		if err := r.add(ctx, a, subjectResults(breaches, name, text("com.docker.compose.project"), func(b Breach) bool {
			return slices.ContainsFunc(subjects, func(s string) bool { return admissionWaiver(waivers, b, envID, s, "") != "" })
		})); err != nil {
			return r.total, err
		}
	}
	return r.total, r.close(ctx, "container:"+envID+"/", keep)
}
