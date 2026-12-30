package server

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/deploypolicy"
	"wemanageit/internal/modules/agents"
	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/modules/backuppolicies"
	"wemanageit/internal/modules/builds"
	"wemanageit/internal/modules/certificates"
	"wemanageit/internal/modules/compliance"
	"wemanageit/internal/modules/containers"
	"wemanageit/internal/modules/delivery"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/fleets"
	gitmodule "wemanageit/internal/modules/git"
	"wemanageit/internal/modules/gitops"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/kubernetes"
	"wemanageit/internal/modules/procedures"
	"wemanageit/internal/modules/stacks"
	"wemanageit/internal/modules/swarm"
	"wemanageit/internal/probe"
)

// complianceSources are the modules compliance reads and acts through.
type complianceSources struct {
	db           *pgxpool.Pool
	queue        *jobs.Module
	env          *environments.Module
	agents       *agents.Module
	kubernetes   *kubernetes.Module
	swarm        *swarm.Module
	stacks       *stacks.Module
	containers   *containers.Module
	builds       *builds.Module
	gitops       *gitops.Module
	git          *gitmodule.Module
	fleets       *fleets.Module
	alerts       *alerts.Module
	approvals    *approvals.Module
	procedures   *procedures.Module
	policies     **backuppolicies.Module
	certificates *certificates.Module
	delivery     *delivery.Module
}

// wire connects the compliance module to the rest of Core: its sources,
// the admission hooks (chained after Fleets and the vulnerability gate),
// approvals and alerts.
func (s complianceSources) wire(c *compliance.Module) {
	c.Environments = s.env
	c.Facts = s.agents.Facts
	c.Tool = s.agents.ComplianceTool
	c.Cluster = clusterSource{s.kubernetes, s.db}
	c.Stacks = stackSource{s.stacks, s.agents, s.db}
	c.Swarms = func(ctx context.Context) ([]compliance.RunningSwarm, error) {
		list, err := s.swarm.Running(ctx)
		if err != nil {
			return nil, err
		}
		out := []compliance.RunningSwarm{}
		for _, r := range list {
			x := compliance.RunningSwarm{ID: r.Swarm.ID, Name: r.Swarm.Name, Managers: r.Swarm.ManagerIDs(), Err: r.Err}
			for _, v := range r.Services {
				x.Services = append(x.Services, compliance.RunningService(v))
			}
			out = append(out, x)
		}
		return out, nil
	}
	c.GitOps = gitopsSource{s.gitops, s.kubernetes, s.db}
	c.GitStacks = gitStackSource{s.git}
	c.Fleets = compliance.FleetsSource(s.fleets)
	c.OpenApproval = s.approvals.Open
	s.approvals.RegisterKind("compliance", approvals.Kind{Resolved: c.ApprovalResolved})
	c.Raise = func(ctx context.Context, key, level, envID, kind, id, name, title, message string, details map[string]string) error {
		return s.alerts.Raise(ctx, alerts.Event{Key: key, Type: alerts.Compliance, Level: level, EnvironmentID: envID, ResourceKind: kind, ResourceID: id, ResourceName: name,
			Title: title, Message: message, Details: details})
	}
	c.Resolve = s.alerts.Resolve
	c.AlertEvent = func(ctx context.Context, key, level, envID, title, message string, details map[string]string) error {
		e := alerts.Event{Key: key, Type: alerts.Compliance, Level: level, EnvironmentID: envID, Title: title, Message: message, Details: details}
		if envID != "" {
			e.ResourceKind, e.ResourceID = "environment", envID
		}
		return s.alerts.Notify(ctx, e)
	}
	c.Notify = func(ctx context.Context, key, title, message string) error {
		return s.alerts.Notify(ctx, alerts.Event{Key: key, Type: alerts.Compliance, Level: "info", Title: title, Message: message})
	}
	c.Procedure = func(ctx context.Context, id string) (jobs.Prepared, error) {
		p, _, err := s.procedures.PrepareSchedule(ctx, id)
		return p, err
	}
	c.FindProcedure = func(ctx context.Context, name string) (string, string, bool) {
		var id, display string
		label := "Compliance: " + strings.TrimPrefix(name, "builtin/")
		if s.db.QueryRow(ctx, `SELECT id::text,name FROM procedures WHERE id::text=$1 OR name=$2 OR name=$3 ORDER BY name=$2 DESC LIMIT 1`, name, label, name).Scan(&id, &display) != nil {
			return "", "", false
		}
		return id, display, true
	}
	c.Reconcile = func(ctx context.Context, _, target string, out io.Writer) error {
		kind, id, _ := strings.Cut(target, ":")
		switch kind {
		case "stack":
			p, err := s.stacks.PrepareProcedure(ctx, id, "deploy")
			if err != nil {
				return err
			}
			return s.queue.RunNow(ctx, p, out)
		case "kube-git":
			refs, err := s.kubernetes.GitSyncRefs(ctx)
			if err != nil {
				return err
			}
			for _, r := range refs {
				if r.Environment == id {
					if err := s.kubernetes.SyncGitNow(ctx, r.Environment, r.ID); err != nil {
						return fmt.Errorf("%s: %w", r.Name, err)
					}
				}
			}
			return nil
		}
		return errors.New("Apply this change from its own page (Resource syncs or Fleets): it has no unattended reconcile")
	}
	c.Backups = func(ctx context.Context, environmentID, kind, target string) (string, error) {
		if *s.policies == nil {
			return "unknown", nil
		}
		_, _, _, at, _, err := (*s.policies).Recent(ctx, environmentID, 7*24*time.Hour, false, io.Discard)
		switch {
		case err != nil:
			return "unprotected", nil
		case time.Since(at) > 48*time.Hour:
			return "stale", nil
		}
		return "protected", nil
	}
	c.AssetVulns = func(ctx context.Context, environmentID string) (map[string]any, error) {
		var overdue, critical int64
		err := s.db.QueryRow(ctx, `SELECT count(*) FILTER (WHERE f.due_at<now()),count(*) FILTER (WHERE f.severity='CRITICAL') FROM vuln_findings f
 JOIN vuln_links l ON l.artifact_id=f.artifact_id WHERE l.environment_id::text=$1 AND f.resolved_at IS NULL`, environmentID).Scan(&overdue, &critical)
		return map[string]any{"overdue": overdue, "critical": critical}, err
	}
	c.ImageVulns = func(ctx context.Context, environmentID, image string) (map[string]any, error) {
		var critical, high, kev int64
		err := s.db.QueryRow(ctx, `SELECT count(*) FILTER (WHERE f.severity='CRITICAL'),count(*) FILTER (WHERE f.severity='HIGH'),count(*) FILTER (WHERE f.kev) FROM vuln_findings f
 JOIN vuln_links l ON l.artifact_id=f.artifact_id WHERE l.environment_id::text=$1 AND l.reference=$2 AND f.resolved_at IS NULL`, environmentID, image).Scan(&critical, &high, &kev)
		return map[string]any{"critical": critical, "high": high, "kev": kev}, err
	}
	c.Endpoints = s.endpoints
	roots, _ := x509.SystemCertPool()
	if roots == nil {
		roots = x509.NewCertPool()
	}
	c.Probe = func(ctx context.Context, host string, port int, internal bool) (compliance.TLSObservation, error) {
		return compliance.ProbeTLS(ctx, func(ctx context.Context, network, address string) (net.Conn, error) {
			return probe.GuardedDial(ctx, network, address, internal)
		}, host, port, roots, time.Now())
	}

	// Deploy policies: every stack and container Core creates, what it
	// deploys to Swarms and Kubernetes clusters, a tenant's work where it is
	// sent to a server, and Resource Sync plans.
	deployment := func(d stacks.Deployment) compliance.Deployment {
		return compliance.Deployment{Project: d.Project, Source: deploypolicy.Source{Files: d.Files, Variables: d.Variables, Partial: d.Partial, Services: d.Services, Missing: d.Missing}}
	}
	s.stacks.Rules = func(ctx context.Context, e environments.Environment, d stacks.Deployment, out io.Writer) error {
		return c.DeployAdmission(ctx, e, deployment(d), out)
	}
	s.containers.Rules = c.ContainerAdmission
	s.agents.TenantRules = c.TenantAdmission
	s.swarm.Admit = func(ctx context.Context, d swarm.Deployment, out io.Writer) error {
		if d.Service == "" {
			return c.SwarmStackAdmission(ctx, d.Swarm.ManagerIDs(), d.Swarm.ID, compliance.Deployment{Project: d.Stack, Source: deploypolicy.Source{Files: []string{d.Compose}, Variables: d.Variables}}, out)
		}
		return c.SwarmServiceAdmission(ctx, d.Swarm.ManagerIDs(), d.Swarm.ID, d.Service, d.Spec, d.Networks, out)
	}
	s.kubernetes.Admit, s.kubernetes.Gated = c.WorkloadAdmission, c.DeployPoliciesOn
	s.gitops.Rules = gitopsRules{c, deployment}

	// Admission: after Fleets' rules and the vulnerability gate.
	composePolicy := s.stacks.Policy
	s.stacks.Policy = func(ctx context.Context, e environments.Environment, project string, files []string, out io.Writer) error {
		if composePolicy != nil {
			if err := composePolicy(ctx, e, project, files, out); err != nil {
				return err
			}
		}
		return c.ComposeAdmission(ctx, e, project, files, out)
	}
	imageGate := s.containers.Gate
	s.containers.Gate = func(ctx context.Context, e environments.Environment, container, image string, out io.Writer) error {
		if imageGate != nil {
			if err := imageGate(ctx, e, container, image, out); err != nil {
				return err
			}
		}
		return c.ImageAdmission(ctx, e, container, image, out)
	}
	buildGate := s.builds.Gate
	s.builds.Gate = func(ctx context.Context, e environments.Environment, build string, images []string, out io.Writer) error {
		if buildGate != nil {
			if err := buildGate(ctx, e, build, images, out); err != nil {
				return err
			}
		}
		return c.BuildAdmission(ctx, e, build, images, out)
	}
	manifestPolicy := s.kubernetes.Policy
	s.kubernetes.Policy = func(ctx context.Context, id string, objects []map[string]any) ([]string, error) {
		out := []string{}
		if manifestPolicy != nil {
			list, err := manifestPolicy(ctx, id, objects)
			if err != nil {
				return list, err
			}
			out = append(out, list...)
		}
		list, err := c.ManifestAdmission(ctx, id, objects)
		return append(out, list...), err
	}
	s.delivery.Compliance = func(ctx context.Context, p delivery.Promotion) []string {
		items := []any{}
		for _, it := range p.Items {
			items = append(items, map[string]any{"kind": it.Kind, "name": it.Name})
		}
		approved := 0
		for _, r := range p.Reviews {
			if r.Approve {
				approved++
			}
		}
		tests := true
		for _, t := range p.Tests {
			if t.State != "passed" && t.State != "none" {
				tests = false
			}
		}
		return c.PromotionAdmission(ctx, map[string]any{"source": p.SourceName, "target": p.TargetName, "items": items, "approvals": approved, "tests": tests, "createdBy": p.CreatedBy})
	}
	finished := s.queue.Finished
	s.queue.Finished = func(kind, state string) {
		if finished != nil {
			finished(kind, state)
		}
		c.JobFinished(kind, "", state)
	}
	// A Stack's Compose executions are named by their compose: resource;
	// a deploy checks the Stack for drift again at once.
	ended := s.queue.Ended
	s.queue.Ended = func(id, kind, state string) {
		if ended != nil {
			ended(id, kind, state)
		}
		if !strings.HasPrefix(kind, "compose.") || state != "succeeded" {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if stack := s.stackOfJob(ctx, id); stack != "" {
			c.StackJobEnded(ctx, stack, kind, state)
		}
	}
}

// gitopsRules lets a Resource Sync show and check deploy policies.
type gitopsRules struct {
	c          *compliance.Module
	deployment func(stacks.Deployment) compliance.Deployment
}

func (g gitopsRules) StackNotes(ctx context.Context, env string, d stacks.Deployment) []gitops.PolicyNote {
	return policyNotes(g.c.StackNotes(ctx, env, g.deployment(d)))
}

func (g gitopsRules) ContainerNotes(ctx context.Context, env, name string, config map[string]any) []gitops.PolicyNote {
	return policyNotes(g.c.ContainerNotes(ctx, env, name, config))
}

func (g gitopsRules) CheckStack(ctx context.Context, e environments.Environment, d stacks.Deployment, out io.Writer) error {
	return g.c.DeployAdmission(ctx, e, g.deployment(d), out)
}

func (g gitopsRules) CheckContainer(ctx context.Context, e environments.Environment, name string, config map[string]any, out io.Writer) error {
	return g.c.ContainerAdmission(ctx, e, name, config, out)
}

func policyNotes(list []compliance.DeployNote) []gitops.PolicyNote {
	out := make([]gitops.PolicyNote, 0, len(list))
	for _, n := range list {
		out = append(out, gitops.PolicyNote(n))
	}
	return out
}

// stackOfJob is the saved Stack a Compose execution ran for, from its
// resource compose:<endpoint>:<project>, or "".
func (s complianceSources) stackOfJob(ctx context.Context, id string) string {
	var resource string
	if s.db.QueryRow(ctx, `SELECT resource FROM jobs WHERE id::text=$1`, id).Scan(&resource) != nil {
		return ""
	}
	rest, ok := strings.CutPrefix(resource, "compose:")
	i := strings.LastIndex(rest, ":")
	if !ok || i < 0 {
		return ""
	}
	var stack string
	_ = s.db.QueryRow(ctx, `SELECT s.id::text FROM stacks s JOIN environments e ON e.id=s.environment_id
 WHERE rtrim(e.endpoint,'/')=$1 AND s.name=$2 LIMIT 1`, rest[:i], rest[i+1:]).Scan(&stack)
	return stack
}

// endpoints discovers TLS endpoints: Core's own names, HTTPS uptime
// monitors and website domains.
func (s complianceSources) endpoints(ctx context.Context) ([]compliance.DiscoveredEndpoint, error) {
	out := []compliance.DiscoveredEndpoint{}
	if st, err := s.certificates.Status(ctx); err == nil && st.Serving {
		for _, h := range st.Hostnames {
			if h != "localhost" && net.ParseIP(h) == nil {
				out = append(out, compliance.DiscoveredEndpoint{Host: h, Port: 443, Source: "core"})
			}
		}
	}
	rows, err := s.db.Query(ctx, `SELECT spec->>'url' FROM uptime_monitors WHERE tenant_id=1 AND active AND spec->>'url' LIKE 'https://%'`)
	if err == nil {
		for rows.Next() {
			var raw string
			if rows.Scan(&raw) != nil {
				continue
			}
			u, err := url.Parse(raw)
			if err != nil || u.Hostname() == "" {
				continue
			}
			port := 443
			if p, err := strconv.Atoi(u.Port()); err == nil {
				port = p
			}
			out = append(out, compliance.DiscoveredEndpoint{Host: u.Hostname(), Port: port, Source: "uptime"})
		}
		rows.Close()
	}
	rows, err = s.db.Query(ctx, `SELECT DISTINCT unnest(domains) FROM website_sites`)
	if err == nil {
		for rows.Next() {
			var d string
			if rows.Scan(&d) == nil && d != "" {
				out = append(out, compliance.DiscoveredEndpoint{Host: d, Port: 443, Source: "websites"})
			}
		}
		rows.Close()
	}
	return out, nil
}

// clusterSource reads clusters for compliance.
type clusterSource struct {
	k  *kubernetes.Module
	db *pgxpool.Pool
}

func (c clusterSource) Facts(ctx context.Context, environmentID string) (map[string]any, error) {
	return c.k.ComplianceFacts(ctx, environmentID)
}

func (c clusterSource) Objects(ctx context.Context, environmentID string) ([]map[string]any, error) {
	return c.k.Objects(ctx, environmentID)
}

func (c clusterSource) Running(ctx context.Context, environmentID string) ([]map[string]any, error) {
	return c.k.Running(ctx, environmentID)
}

func (c clusterSource) KubeBench(ctx context.Context, environmentID, image string, out io.Writer) ([]byte, error) {
	b, err := c.k.KubeBench(ctx, environmentID, image, out)
	if errors.Is(err, kubernetes.ErrReadOnlyCluster) {
		return nil, compliance.ErrNoJobs
	}
	return b, err
}

// Agent is the agent of a cluster reached through one: kube-bench then
// runs on that agent's node.
func (c clusterSource) Agent(ctx context.Context, environmentID string) string {
	var endpoint string
	_ = c.db.QueryRow(ctx, `SELECT endpoint FROM environments WHERE id::text=$1`, environmentID).Scan(&endpoint)
	agent, _ := strings.CutPrefix(endpoint, "agent://")
	if agent == endpoint {
		return ""
	}
	return agent
}

// stackSource reads saved stacks and what runs.
type stackSource struct {
	stacks *stacks.Module
	agents *agents.Module
	db     *pgxpool.Pool
}

func (s stackSource) Saved(ctx context.Context) ([]compliance.SavedStack, error) {
	list, err := s.stacks.All(ctx)
	if err != nil {
		return nil, err
	}
	out := []compliance.SavedStack{}
	for _, st := range list {
		d, err := s.stacks.Desired(ctx, st.ID)
		if err != nil {
			return nil, err
		}
		saved := compliance.SavedStack{ID: st.ID, Name: st.Name, Environment: st.EnvironmentID, Rendered: d.Rendered, Env: d.Env, OpenEnv: !d.Complete}
		if len(d.Files) > 0 {
			saved.Definition, saved.Overrides = d.Files[0], d.Files[1:]
		}
		out = append(out, saved)
	}
	return out, nil
}

// Containers lists a server's containers through its agent's docker facts.
func (s stackSource) Containers(ctx context.Context, environmentID string) ([]map[string]any, error) {
	var endpoint string
	if err := s.db.QueryRow(ctx, `SELECT endpoint FROM environments WHERE id::text=$1`, environmentID).Scan(&endpoint); err != nil {
		return nil, errors.New("Server not found")
	}
	agent, ok := strings.CutPrefix(endpoint, "agent://")
	if !ok {
		return nil, errors.New("Drift of stacks needs the server's agent")
	}
	facts, err := s.agents.Facts(ctx, agent, agentprotocol.FactsRequest{Families: []string{"docker"}})
	if err != nil {
		return nil, err
	}
	if msg, failed := facts.Errors["docker"]; failed {
		return nil, errors.New(msg)
	}
	docker, _ := facts.Facts["docker"].(map[string]any)
	list, _ := docker["containers"].([]any)
	out := []map[string]any{}
	for _, raw := range list {
		if c, ok := raw.(map[string]any); ok {
			out = append(out, c)
		}
	}
	return out, nil
}

// gitopsSource plans GitOps read-only.
type gitopsSource struct {
	g  *gitops.Module
	k  *kubernetes.Module
	db *pgxpool.Pool
}

func (g gitopsSource) Syncs(ctx context.Context) ([]compliance.GitOpsSync, error) {
	refs, err := g.g.SyncRefs(ctx)
	if err != nil {
		return nil, err
	}
	out := []compliance.GitOpsSync{}
	for _, r := range refs {
		out = append(out, compliance.GitOpsSync{ID: r.ID, Name: r.Name})
	}
	return out, nil
}

func (g gitopsSource) Plan(ctx context.Context, syncID string) ([]compliance.GitOpsStep, error) {
	p, err := g.g.DriftPlan(ctx, syncID)
	if err != nil {
		return nil, err
	}
	out := []compliance.GitOpsStep{}
	for _, st := range p.Steps {
		out = append(out, compliance.GitOpsStep{Kind: st.Kind, Name: st.Name, Environment: st.Environment, Action: st.Action, Diff: st.Diff})
	}
	return out, nil
}

func (g gitopsSource) KubeSyncs(ctx context.Context) ([]compliance.GitOpsSync, error) {
	refs, err := g.k.GitSyncRefs(ctx)
	if err != nil {
		return nil, err
	}
	out := []compliance.GitOpsSync{}
	for _, r := range refs {
		out = append(out, compliance.GitOpsSync{ID: r.ID, Name: r.Name, Environment: r.Environment, Heal: r.Heal})
	}
	return out, nil
}

func (g gitopsSource) KubeDiff(ctx context.Context, syncID string) ([]compliance.KubeChange, error) {
	var env string
	if err := g.db.QueryRow(ctx, `SELECT environment_id::text FROM kube_git_syncs WHERE id::text=$1`, syncID).Scan(&env); err != nil {
		return nil, errors.New("GitOps deployment not found")
	}
	changes, err := g.k.GitSyncDiff(ctx, env, syncID)
	if err != nil {
		return nil, err
	}
	out := []compliance.KubeChange{}
	for _, c := range changes {
		diff := ""
		if c.Action == "update" {
			diff = "- " + strings.ReplaceAll(strings.TrimSpace(c.Before), "\n", "\n- ") + "\n+ " + strings.ReplaceAll(strings.TrimSpace(c.After), "\n", "\n+ ")
		}
		out = append(out, compliance.KubeChange{Kind: c.Kind, Namespace: c.Namespace, Name: c.Name, Action: c.Action, Diff: diff})
	}
	return out, nil
}

func (g gitopsSource) Helm(ctx context.Context, environmentID string) ([]compliance.HelmDrift, error) {
	list, err := g.k.HelmDrifts(ctx, environmentID)
	if err != nil {
		return nil, err
	}
	out := []compliance.HelmDrift{}
	for _, h := range list {
		out = append(out, compliance.HelmDrift{Environment: environmentID, Namespace: h.Namespace, Release: h.Release, Kind: h.Kind, Detail: h.Detail})
	}
	return out, nil
}

// PolicyRestores reads the audit trail's restores of in-cluster policies.
func (g gitopsSource) PolicyRestores(ctx context.Context, since time.Time) ([]compliance.KubeChange, error) {
	rows, err := g.db.Query(ctx, `SELECT resource,created_at FROM audit WHERE action='kubernetes.policy.restore' AND created_at>$1 ORDER BY created_at LIMIT 500`, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []compliance.KubeChange{}
	for rows.Next() {
		var resource string
		var at time.Time
		if rows.Scan(&resource, &at) == nil {
			out = append(out, compliance.KubeChange{Kind: "policy", Namespace: resource, Name: resource, Diff: at.UTC().Format(time.RFC3339)})
		}
	}
	return out, rows.Err()
}

// gitStackSource checks Git Stacks against their repository for the
// git-stack drift detector.
type gitStackSource struct{ git *gitmodule.Module }

func (s gitStackSource) GitStackList(ctx context.Context) ([]compliance.GitStackRef, error) {
	list, err := s.git.GitStacks(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]compliance.GitStackRef, 0, len(list))
	for _, st := range list {
		out = append(out, compliance.GitStackRef{ID: st.ID, Name: st.Name, Environment: st.EnvironmentID})
	}
	return out, nil
}

func (s gitStackSource) CheckGitStack(ctx context.Context, id string) (compliance.GitStackCheck, error) {
	d, err := s.git.CheckStackDrift(ctx, id)
	if errors.Is(err, gitmodule.ErrDeploying) {
		return compliance.GitStackCheck{}, compliance.ErrDriftBusy
	}
	if err != nil {
		return compliance.GitStackCheck{}, err
	}
	c := compliance.GitStackCheck{Head: d.Head, Deployed: d.Deployed, Pinned: d.Pinned, Compared: d.Compared, DiskCommit: d.DiskCommit, DiskSource: d.DiskSource,
		Directory: d.Directory, Behind: d.Behind, BehindUnknown: d.BehindUnknown, FilesChecked: d.FilesChecked, Note: d.Note, Items: []compliance.DriftItem{}}
	for _, it := range d.Items {
		c.Items = append(c.Items, compliance.DriftItem{Key: it.Key, Kind: it.Kind, Desired: it.Desired, Actual: it.Actual, Diff: it.Diff})
	}
	return c, nil
}
