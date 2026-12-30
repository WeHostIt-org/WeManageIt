package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/modules/auth"
	"wemanageit/internal/modules/containers"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/flows"
	"wemanageit/internal/modules/inventory"
	"wemanageit/internal/modules/kubernetes"
	"wemanageit/internal/modules/live"
	"wemanageit/internal/modules/moves"
	"wemanageit/internal/modules/readiness"
	"wemanageit/internal/modules/recovery"
	"wemanageit/internal/modules/stacks"
	"wemanageit/internal/modules/swarm"
	"wemanageit/internal/modules/vulnerabilities"
	"wemanageit/internal/platform"
)

// readinessSources is what Readiness (docs/READINESS.md) reads: the
// service catalog, and what every other module knows about a service's
// parts. It reads as the system and passes on counts and times only.
type readinessSources struct {
	db         *pgxpool.Pool
	auth       *auth.Module
	inventory  *inventory.Module
	recovery   *recovery.Module
	vulns      *vulnerabilities.Module
	flows      *flows.Module
	alerts     *alerts.Module
	stacks     *stacks.Module
	containers *containers.Module
	swarm      *swarm.Module
	kubernetes *kubernetes.Module
	moves      *moves.Module
	has        func(string) bool
}

func (s readinessSources) wire(m *readiness.Module) {
	m.HasRight = s.auth.HasRight
	m.Gather = s.gather
	m.Viewer = s.viewer
	m.Raise, m.Resolve, m.OpenAlerts = s.alerts.Raise, s.alerts.Resolve, s.alerts.OpenKeys
	m.Publish = func(ctx context.Context, path string) { _ = live.Publish(ctx, s.db, path) }
	if s.has("flows") {
		m.StartFlow, m.FlowAnswer, m.FlowName = s.startFlow, s.flowAnswer, s.flowName
	}
	s.gate(m)
}

// viewer is what a person may see: the services the inventory shows them,
// and the checks whose source they may read. Vulnerabilities and exposure
// are about Servers, so someone limited to some of them sees neither.
func (s readinessSources) viewer(ctx context.Context, u platform.User) readiness.Viewer {
	v := readiness.Viewer{Service: s.inventory.ReadableBy(ctx, u)}
	h := s.auth.AccessFor(ctx, u)
	v.Everything = h.Admin || !h.Resources || h.Transparent
	if h.Admin {
		return v
	}
	known := map[string]bool{}
	v.Source = func(check string) bool {
		if check != "vulnerabilities" && check != "exposure" {
			return true
		}
		ok, seen := known[check]
		if seen {
			return ok
		}
		if v.Everything {
			switch check {
			case "vulnerabilities":
				if s.auth.UserCan(ctx, u.ID, "GET", "/api/vulnerabilities/findings", nil) {
					all, _, err := s.vulns.ServerScope(ctx, u)
					ok = err == nil && all
				}
			case "exposure":
				ok = s.auth.UserCan(ctx, u.ID, "GET", "/api/firewall/exposure", nil)
			}
		}
		known[check] = ok
		return ok
	}
	return v
}

func (s readinessSources) startFlow(ctx context.Context, userID, flowID string, input map[string]any) (string, error) {
	// The person is read again each time: someone who left, or is no
	// longer an administrator, runs nothing.
	u, ok := s.auth.ActiveUser(ctx, userID)
	if !ok || u.Role != "admin" {
		return "", errors.New("Whoever saved this check may no longer run Flows; an administrator needs to save it again")
	}
	return s.flows.RunFlowWith(ctx, u, flowID, input)
}

func (s readinessSources) flowAnswer(ctx context.Context, run string) (bool, json.RawMessage, error) {
	r, err := s.flows.Started(ctx, run)
	if err != nil {
		return true, nil, errors.New("The Flow's run is gone")
	}
	switch r.State {
	case "succeeded":
		raw, err := json.Marshal(r.Result)
		return true, raw, err
	case "failed", "cancelled":
		return true, nil, errors.New("The Flow's run " + r.State)
	}
	return false, nil, nil
}

func (s readinessSources) flowName(ctx context.Context, id string) (string, bool) {
	f, err := s.flows.LoadFlow(ctx, id)
	return f.Name, err == nil
}

// gate refuses to deploy, create or start a stack, to create or replace a
// container, to move either, and to deploy to a Swarm or a Kubernetes
// cluster, when it belongs to a service that falls
// short of a rule that blocks (off until an operator turns one on).
// It runs with the deployment, whatever started it, before anything
// changes. The message does not name the service: who may deploy the stack
// may not be allowed to see it.
func (s readinessSources) gate(m *readiness.Module) {
	check := func(ctx context.Context, key func() (kind, id string, err error)) error {
		if on, err := m.Blocks(ctx); err != nil || !on {
			return err
		}
		kind, id, err := key()
		if err != nil {
			return fmt.Errorf("Could not tell whether a readiness rule holds this deployment back: %w", err)
		}
		if id == "" {
			return nil
		}
		services, err := s.inventory.ServicesFor(ctx, kind, id)
		if err != nil {
			return err
		}
		blocked, err := m.Blocked(ctx, services)
		if err != nil {
			return err
		}
		for _, c := range blocked {
			for _, x := range c.Shortfalls {
				if x.Blocks {
					return fmt.Errorf("The readiness rule \"%s\" holds this deployment back: a service it belongs to is below %s. Close its gaps in Readiness, exempt it from a check, or change the rule", x.Rule, x.Level)
				}
			}
		}
		return nil
	}
	s.stacks.Ready = func(ctx context.Context, e environments.Environment, project string) error {
		return check(ctx, func() (string, string, error) {
			var id string
			err := s.db.QueryRow(ctx, `SELECT id::text FROM stacks WHERE environment_id::text=$1 AND name=$2`, e.ID, project).Scan(&id)
			if errors.Is(err, pgx.ErrNoRows) {
				// Not a saved stack: the inventory knows no such part.
				err = nil
			}
			return "stack", id, err
		})
	}
	if s.moves != nil {
		s.moves.Ready = func(ctx context.Context, kind, id string) error {
			return check(ctx, func() (string, string, error) { return kind, id, nil })
		}
	}
	if s.swarm != nil {
		next := s.swarm.Admit
		s.swarm.Admit = func(ctx context.Context, d swarm.Deployment, out io.Writer) error {
			for _, part := range [][2]string{{"swarm-service", d.Service}, {"swarm-stack", d.Stack}} {
				if part[1] == "" {
					continue
				}
				if err := check(ctx, func() (string, string, error) { return part[0], d.Swarm.ID + "/" + part[1], nil }); err != nil {
					return err
				}
			}
			if next != nil {
				return next(ctx, d, out)
			}
			return nil
		}
	}
	if s.kubernetes != nil {
		next, gated := s.kubernetes.Admit, s.kubernetes.Gated
		s.kubernetes.Gated = func(ctx context.Context) bool {
			on, err := m.Blocks(ctx)
			return on || err != nil || gated != nil && gated(ctx)
		}
		s.kubernetes.Admit = func(ctx context.Context, env string, objects []map[string]any, out io.Writer) error {
			for _, w := range kubernetes.Workloads(objects) {
				if err := check(ctx, func() (string, string, error) { return "k8s-object", env + "/" + w[1] + "/" + w[0] + "/" + w[2], nil }); err != nil {
					return err
				}
			}
			if next != nil {
				return next(ctx, env, objects, out)
			}
			return nil
		}
	}
	containerGate := s.containers.Gate
	s.containers.Gate = func(ctx context.Context, e environments.Environment, container, image string, out io.Writer) error {
		if err := check(ctx, func() (string, string, error) {
			if container == "" {
				return "", "", nil
			}
			return "container", e.ID + "/" + container, nil
		}); err != nil {
			return err
		}
		if containerGate != nil {
			return containerGate(ctx, e, container, image, out)
		}
		return nil
	}
}

// facts read once for the whole collection.
type readinessLookups struct {
	groups map[string]string
	// monitors by ID: whether each is on, and whether its alerts reach
	// someone.
	active, routed map[string]bool
	slos           map[string]int // by service
	alerting       map[string]int
	sloRunbooks    map[string]int
	runbooks       map[string]int // by asset
	linked         map[string]int // by asset ID or key
	escalations    map[string]bool
	schedules      map[string]int // by team
	docs           map[string]int
	backups        map[string]time.Time // by policy
	tests          map[string]time.Time
	images         map[string]int // open critical findings by server/container; present means scanned
	checked        map[string]bool
	exposures      map[string]int
	standings      map[string]recovery.Judged
}

func (s readinessSources) lookups(ctx context.Context) (readinessLookups, error) {
	l := readinessLookups{groups: map[string]string{}, active: map[string]bool{}, routed: map[string]bool{}, slos: map[string]int{}, alerting: map[string]int{}, sloRunbooks: map[string]int{},
		runbooks: map[string]int{}, linked: map[string]int{}, escalations: map[string]bool{}, schedules: map[string]int{}, docs: map[string]int{}, backups: map[string]time.Time{}, tests: map[string]time.Time{},
		images: map[string]int{}, checked: map[string]bool{}, exposures: map[string]int{}, standings: map[string]recovery.Judged{}}
	each := func(module, query string, scan func(row func(...any) error) error) error {
		if !s.has(module) {
			return nil
		}
		rows, err := s.db.Query(ctx, query)
		if err != nil {
			return fmt.Errorf("readiness: reading %s: %w", module, err)
		}
		defer rows.Close()
		for rows.Next() {
			if err := scan(rows.Scan); err != nil {
				return err
			}
		}
		return rows.Err()
	}
	count := func(into map[string]int) func(func(...any) error) error {
		return func(row func(...any) error) error {
			var id string
			var n int
			err := row(&id, &n)
			into[id] += n
			return err
		}
	}
	times := func(into map[string]time.Time) func(func(...any) error) error {
		return func(row func(...any) error) error {
			var id string
			var at *time.Time
			err := row(&id, &at)
			if at != nil {
				into[id] = *at
			}
			return err
		}
	}
	for _, q := range []struct {
		module, query string
		scan          func(func(...any) error) error
	}{
		{"auth", `SELECT id::text,name FROM iam_groups`, func(row func(...any) error) error {
			var id, name string
			err := row(&id, &name)
			l.groups[id] = name
			return err
		}},
		// A monitor without alerters of its own follows the alerters' own
		// choice of types.
		{"uptime", `SELECT m.id::text,m.active,CASE WHEN cardinality(m.alerters)>0 THEN EXISTS(SELECT 1 FROM alerters a WHERE a.enabled AND a.id=ANY(m.alerters))
 ELSE EXISTS(SELECT 1 FROM alerters a WHERE a.enabled AND (a.uptime_default OR cardinality(a.types)=0 OR '` + alerts.UptimeMonitor + `'=ANY(a.types))) END FROM uptime_monitors m WHERE m.tenant_id=1`, func(row func(...any) error) error {
			var id string
			var active, routed bool
			err := row(&id, &active, &routed)
			l.active[id], l.routed[id] = active, active && routed
			return err
		}},
		{"observability", `SELECT s.spec->>'serviceId',1 FROM obs_slos s WHERE COALESCE(s.spec->>'serviceId','')<>''`, count(l.slos)},
		{"observability", `SELECT s.spec->>'serviceId',1 FROM obs_slos s WHERE COALESCE(s.spec->>'serviceId','')<>'' AND EXISTS(SELECT 1 FROM obs_rules r WHERE r.slo_id=s.id AND NOT r.paused AND r.kind='alert')
 AND EXISTS(SELECT 1 FROM alerters a WHERE a.enabled)`, count(l.alerting)},
		{"observability", `SELECT s.spec->>'serviceId',1 FROM obs_slos s WHERE COALESCE(s.spec->>'serviceId','')<>'' AND COALESCE(s.spec->>'runbookUrl','')<>''`, count(l.sloRunbooks)},
		{"incidents", `SELECT asset_id::text,count(*)::int FROM asset_runbooks GROUP BY 1`, count(l.runbooks)},
		{"incidents", `SELECT asset_id::text FROM incident_asset_settings WHERE escalation_policy_id IS NOT NULL`, func(row func(...any) error) error {
			var id string
			err := row(&id)
			l.escalations[id] = true
			return err
		}},
		{"incidents", `SELECT s.team_id::text,count(*)::int FROM oncall_schedules s WHERE s.team_id IS NOT NULL AND EXISTS(SELECT 1 FROM oncall_layers y WHERE y.schedule_id=s.id AND cardinality(y.participants)>0) GROUP BY 1`, count(l.schedules)},
		{"runbooks", `SELECT ref,count(*)::int FROM runbook_links GROUP BY 1`, count(l.linked)},
		{"docs", `SELECT x.asset_id,count(*)::int FROM docs_page_services x JOIN docs_pages p ON p.tenant_id=x.tenant_id AND p.id=x.page_id WHERE p.deleted_at IS NULL GROUP BY 1`, count(l.docs)},
		{"backuppolicies", `SELECT r.policy_id::text,max(r.finished_at) FROM backup_runs r JOIN backup_policies p ON p.id=r.policy_id WHERE r.status='succeeded' AND p.enabled GROUP BY 1`, times(l.backups)},
		{"backuppolicies", `SELECT policy_id::text,max(finished_at) FROM backup_restore_tests WHERE status='passed' AND policy_id IS NOT NULL GROUP BY 1`, times(l.tests)},
		// Accepted, suppressed and mitigated findings carry their exception.
		{"vulnerabilities", `SELECT k.environment_id::text||'/'||k.resource,count(DISTINCT f.id)::int FROM vuln_links k LEFT JOIN vuln_findings f ON f.artifact_id=k.artifact_id AND f.severity='critical' AND f.resolved_at IS NULL
 AND f.exception_id IS NULL AND NOT f.disputed AND f.workflow NOT IN ('mitigated','verified') WHERE k.kind<>'host' GROUP BY 1`, count(l.images)},
		{"firewall", `SELECT environment_id::text FROM fw_exposure_hosts WHERE ok_at IS NOT NULL`, func(row func(...any) error) error {
			var id string
			err := row(&id)
			l.checked[id] = true
			return err
		}},
		// An expiring certificate has a check of its own.
		{"firewall", `SELECT environment_id::text,count(*)::int FROM sec_exposure_findings WHERE status IN ('open','acknowledged') AND kind<>'cert_expiring' GROUP BY 1`, count(l.exposures)},
	} {
		if err := each(q.module, q.query, q.scan); err != nil {
			return l, err
		}
	}
	if s.recovery != nil && s.has("recovery") {
		var err error
		if l.standings, err = s.recovery.Standings(ctx); err != nil {
			return l, err
		}
	}
	return l, nil
}

// readinessNeeds are the modules a check reads.
var readinessNeeds = map[string]string{"monitoring": "uptime", "alerts": "uptime", "slo": "observability", "runbook": "incidents", "on-call": "incidents", "documentation": "docs",
	"backup": "backuppolicies", "restore-test": "backuppolicies", "vulnerabilities": "vulnerabilities", "exposure": "firewall", "tls": "uptime"}

func (s readinessSources) gather(ctx context.Context) (readiness.Collected, error) {
	list, complete, err := s.inventory.ReadinessServices(ctx)
	if err != nil || !complete {
		return readiness.Collected{}, err
	}
	l, err := s.lookups(ctx)
	if err != nil {
		return readiness.Collected{}, err
	}
	off := []string{}
	for check, module := range readinessNeeds {
		if !s.has(module) {
			off = append(off, check)
		}
	}
	out := readiness.Collected{Complete: true, Services: make([]readiness.Service, 0, len(list))}
	for _, x := range list {
		f := readinessFacts(x, l)
		f.Off = off
		out.Services = append(out.Services, readiness.Service{Facts: f, Asset: readinessAsset(x, l.groups), Parts: readinessParts(x, l.groups)})
	}
	return out, nil
}

// readinessFacts counts what is known about one service.
func readinessFacts(x inventory.ReadinessService, l readinessLookups) readiness.Facts {
	f := readiness.Facts{ID: x.ID, Key: x.Key, Name: x.Name, OwnerID: x.OwnerGroup, OwnerName: l.groups[x.OwnerGroup], Tier: x.Tier, Stage: x.Stage, Project: x.Project,
		SLOs: l.slos[x.ID], AlertingSLOs: l.alerting[x.ID], Runbooks: l.sloRunbooks[x.ID], Docs: x.Links, OnCall: l.schedules[x.OwnerGroup], Data: []readiness.DataFacts{}, Off: []string{}}
	monitors, servers := map[string]bool{}, map[string]bool{}
	byID := map[string]*inventory.ReadinessPart{}
	inside := map[string][]*inventory.ReadinessPart{}
	for i := range x.Parts {
		p := &x.Parts[i]
		byID[p.ID] = p
		for _, in := range p.In {
			inside[in] = append(inside[in], p)
		}
	}
	volumes := map[string]bool{}
	for i := range x.Parts {
		p := &x.Parts[i]
		if p.Kind == "server" {
			servers[p.Ref] = true
		}
		if p.Host {
			continue
		}
		if p.ID != x.ID {
			f.Parts++
		}
		for _, id := range p.Monitors {
			monitors[id] = true
		}
		f.Runbooks += l.runbooks[p.ID] + l.linked[p.ID] + l.linked[p.Key]
		f.Docs += l.docs[p.ID]
		if l.escalations[p.ID] {
			f.Escalations++
		}
		if j, ok := l.standings[p.ID]; ok {
			if d, ok := readinessData(j); ok {
				f.Data = append(f.Data, d)
			}
		}
		switch p.Kind {
		case "stack-service":
			readinessUnit(&f, p, inside[p.ID])
		case "k8s-object":
			if _, ok := p.Facts["limits"]; ok {
				readinessUnit(&f, p, nil)
			}
		case "container":
			inStack, judged := false, false
			for _, in := range p.In {
				if o := byID[in]; o != nil {
					inStack = inStack || o.Kind == "stack-service"
				}
				if _, ok := l.standings[in]; ok {
					judged = true
				}
			}
			if !inStack {
				readinessUnit(&f, nil, []*inventory.ReadinessPart{p})
			}
			// Recovery judges stacks and Servers; a container outside of
			// them has its volumes' own policies.
			if !judged {
				for _, v := range p.Volumes {
					volumes[v] = true
				}
			}
			if p.Facts["state"] == "running" {
				f.Images++
				if n, ok := l.images[p.Ref]; ok {
					f.Scanned++
					f.Critical += n
				}
			}
		}
	}
	for id := range monitors {
		if l.active[id] {
			f.Monitors++
		} else if _, ok := l.active[id]; ok {
			f.PausedMonitors++
		}
		if l.routed[id] {
			f.RoutedMonitors++
		}
	}
	for id := range volumes {
		v := byID[id]
		if v == nil {
			continue
		}
		d := readiness.DataFacts{State: "none"}
		for _, policy := range v.Policies {
			d.State = "known"
			if at, ok := l.backups[policy]; ok && (d.LastCopy == nil || at.After(*d.LastCopy)) {
				d.LastCopy = &at
			}
			if at, ok := l.tests[policy]; ok && (d.LastTested == nil || at.After(*d.LastTested)) {
				d.LastTested = &at
			}
		}
		f.Data = append(f.Data, d)
	}
	for id := range servers {
		f.Servers++
		if l.checked[id] {
			f.ServersChecked++
		}
		f.Exposures += l.exposures[id]
	}
	for _, c := range x.Certificates {
		f.Certificates++
		if c.Valid != nil && !*c.Valid {
			f.InvalidCertificates++
		}
		if f.FirstExpiry == nil || c.NotAfter.Before(*f.FirstExpiry) {
			at := c.NotAfter
			f.FirstExpiry = &at
		}
	}
	return f
}

// readinessData is what Recovery says about a part's data; ok is false
// when it was taken out of scope there.
func readinessData(j recovery.Judged) (readiness.DataFacts, bool) {
	d := readiness.DataFacts{State: "known", LastCopy: j.LastCopy, LastTested: j.LastTested}
	switch j.Protection {
	case recovery.Excluded:
		return d, false
	case recovery.Stateless, recovery.Unknown, "none", "partial":
		d.State = j.Protection
	}
	return d, true
}

// readinessUnit counts one thing that runs: a Compose service with its
// containers, a workload, or a container on its own.
func readinessUnit(f *readiness.Facts, p *inventory.ReadinessPart, running []*inventory.ReadinessPart) {
	f.Units++
	health := ""
	if p != nil {
		if list, ok := p.Facts["limits"].([]any); ok {
			limited := false
			for _, x := range list {
				limited = limited || x == "memory"
			}
			if limited {
				f.Limited++
			} else {
				f.NoLimit++
			}
		}
		health, _ = p.Facts["healthcheck"].(string)
		if p.Facts["objectKind"] == "CronJob" {
			// A job that ends has nothing to probe.
			health = "on"
		}
	}
	if health == "" {
		// The image may bring its own: the engine then reports a health.
		for _, c := range running {
			status, _ := c.Facts["status"].(string)
			switch {
			case c.Facts["health"] != nil || strings.Contains(status, "(health"):
				health = "on"
			case c.Facts["state"] == "running" && health == "":
				health = "off"
			}
		}
	}
	switch health {
	case "on":
		f.Healthy++
	case "off":
		f.Unhealthy++
	}
}

func readinessValues(kind, name, key, stage, owner, project string, tier int, facts map[string]any) map[string][]string {
	v := map[string][]string{"kind": readiness.Values(kind), "name": readiness.Values(name), "key": readiness.Values(key), "stage": readiness.Values(stage),
		"owner": readiness.Values(owner), "project": readiness.Values(project)}
	if tier > 0 {
		v["tier"] = readiness.Values(tier)
	}
	for k, x := range facts {
		v["facts."+k] = readiness.Values(x)
	}
	return v
}

func readinessAsset(x inventory.ReadinessService, groups map[string]string) readiness.Asset {
	v := readinessValues("service", x.Name, x.Key, x.Stage, groups[x.OwnerGroup], x.Project, x.Tier, x.Facts)
	v["source"], v["description"], v["tags"] = readiness.Values(x.Source), readiness.Values(x.Description), x.Tags
	return readiness.Asset{Kind: "service", Values: v}
}

func readinessParts(x inventory.ReadinessService, groups map[string]string) []readiness.Asset {
	out := []readiness.Asset{}
	for _, p := range x.Parts {
		if p.Host || p.ID == x.ID {
			continue
		}
		out = append(out, readiness.Asset{Kind: p.Kind, Values: readinessValues(p.Kind, p.Name, p.Key, p.Stage, groups[p.Owner], p.Project, p.Tier, p.Facts)})
	}
	return out
}
