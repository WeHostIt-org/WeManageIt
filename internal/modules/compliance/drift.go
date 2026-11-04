package compliance

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"

	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

// Drift is one drifted item: what differs between the desired state and
// what runs.
type Drift struct {
	ID          string     `json:"id"`
	Detector    string     `json:"detector"`
	Asset       string     `json:"asset"`
	AssetName   string     `json:"assetName,omitempty"`
	Key         string     `json:"key"`
	Kind        string     `json:"kind"`
	Environment string     `json:"environmentId,omitempty"`
	Desired     string     `json:"desired"`
	Actual      string     `json:"actual"`
	Diff        string     `json:"diff"`
	FirstSeen   time.Time  `json:"firstSeen"`
	LastSeen    time.Time  `json:"lastSeen"`
	ResolvedAt  *time.Time `json:"resolvedAt"`
	// Fixes are what can be done about it: reapply, propose (to Git) or
	// accept (into the baseline).
	Fixes []string `json:"fixes"`
}

// DriftItem is what a detector reports.
type DriftItem struct {
	Key, Kind, Desired, Actual, Diff string
	// Severity overrides the detector's for this item.
	Severity string
}

const maxDiff = 64 << 10

var driftFixes = map[string][]string{"stack": {"reapply"}, "git-stack": {"reapply"}, "gitops": {"reapply", "propose"}, "kube-git": {"reapply"}, "helm": {"reapply"}, "fleet": {"reapply"}, "host": {"accept"}, "policy-object": {}}

// recordDrift writes a detector's current items for one asset, resolving
// the ones it no longer reports, and turns them into findings and a scan
// result (pass when nothing drifted).
func (m *Module) recordDrift(ctx context.Context, detector string, asset AssetInfo, items []DriftItem, jobID string) error {
	keys := []string{}
	for _, it := range items {
		diff := redactString(it.Diff)
		if len(diff) > maxDiff {
			diff = diff[:maxDiff] + "\n… (truncated)"
		}
		keys = append(keys, it.Key)
		if _, err := m.DB.Exec(ctx, `INSERT INTO compliance_drift(id,detector,asset,key,kind,environment_id,desired,actual,diff) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)
 ON CONFLICT(detector,asset,key) DO UPDATE SET kind=excluded.kind,desired=excluded.desired,actual=excluded.actual,diff=excluded.diff,last_seen=now(),resolved_at=NULL,
 first_seen=CASE WHEN compliance_drift.resolved_at IS NULL THEN compliance_drift.first_seen ELSE now() END`,
			platform.ID(), detector, asset.Key, it.Key, it.Kind, nullable(asset.Environment), truncate(redactString(it.Desired), 500), truncate(redactString(it.Actual), 500), diff); err != nil {
			return err
		}
	}
	if _, err := m.DB.Exec(ctx, `UPDATE compliance_drift SET resolved_at=now() WHERE detector=$1 AND asset=$2 AND resolved_at IS NULL AND NOT key=ANY($3)`, detector, asset.Key, keys); err != nil {
		return err
	}
	s, _ := m.Settings(ctx)
	severity := s.DriftSeverity[detector]
	check := "drift." + detector
	if severity == "" {
		severity = builtin.Checks[check].Severity
	}
	if severity == "" {
		severity = "medium"
	}
	title := builtin.Checks[check].Title
	// Git Stack drift opens findings only once it outlasts the grace period.
	ripe := map[string]bool{}
	if detector == "git-stack" {
		rows, err := m.DB.Query(ctx, `SELECT key FROM compliance_drift WHERE detector=$1 AND asset=$2 AND resolved_at IS NULL AND first_seen<=now()-make_interval(mins=>$3)`,
			detector, asset.Key, s.GitStacks.GraceMinutes)
		if err != nil {
			return err
		}
		for rows.Next() {
			var k string
			if rows.Scan(&k) == nil {
				ripe[k] = true
			}
		}
		rows.Close()
	}
	results := []Result{}
	for _, it := range items {
		if detector == "git-stack" && !ripe[it.Key] {
			continue
		}
		severity := severity
		if it.Severity != "" {
			severity = it.Severity
		}
		results = append(results, Result{Check: check, Title: title + ": " + it.Key, Severity: severity, Status: "fail", Key: it.Key,
			Evidence: capEvidence(map[string]any{"kind": it.Kind, "desired": truncate(it.Desired, 300), "actual": truncate(it.Actual, 300)})})
	}
	if len(results) == 0 {
		results = append(results, Result{Check: check, Title: title, Severity: severity, Status: "pass"})
	}
	b := Benchmark{ID: "drift:" + detector, Name: "Drift (" + detector + ")", Source: "drift"}
	scanID, err := m.storeScan(ctx, "", jobID, b, asset, detector, "", digestOf(items), nil, results, nil)
	if err != nil {
		return err
	}
	return m.resolveMissing(ctx, asset.Key, []string{check}, append(keys, ""), scanID)
}

// DriftRequest starts a drift check of one asset or one detector.
type DriftRequest struct {
	Asset    string `json:"asset,omitempty"`
	Detector string `json:"detector,omitempty"`
}

// executeDrift is the compliance.drift job.
func (m *Module) executeDrift(ctx context.Context, raw json.RawMessage, out io.Writer) error {
	var in DriftRequest
	_ = json.Unmarshal(raw, &in)
	return m.checkDrift(ctx, in, jobs.Current(ctx), out)
}

func (m *Module) checkDrift(ctx context.Context, in DriftRequest, jobID string, out io.Writer) error {
	want := func(d string) bool { return in.Detector == "" || in.Detector == d }
	env := environmentOf(in.Asset)
	var errs []string
	if want("stack") && m.Stacks != nil {
		if err := m.stackDrift(ctx, in.Asset, env, jobID, out); err != nil {
			errs = append(errs, "stacks: "+err.Error())
		}
	}
	if want("git-stack") && m.GitStacks != nil && (in.Asset == "" || strings.HasPrefix(in.Asset, "stack:")) {
		if err := m.gitStackDrift(ctx, in.Asset, jobID, out); err != nil {
			errs = append(errs, "Git Stacks: "+err.Error())
		}
	}
	if want("gitops") && m.GitOps != nil && (in.Asset == "" || strings.HasPrefix(in.Asset, "sync:")) {
		if err := m.gitopsDrift(ctx, strings.TrimPrefix(in.Asset, "sync:"), jobID, out); err != nil {
			errs = append(errs, "GitOps: "+err.Error())
		}
	}
	if (want("kube-git") || want("helm") || want("policy-object")) && m.GitOps != nil && (in.Asset == "" || strings.HasPrefix(in.Asset, "cluster:")) {
		if err := m.kubeDrift(ctx, env, in.Detector, jobID, out); err != nil {
			errs = append(errs, "Kubernetes: "+err.Error())
		}
	}
	if want("fleet") && m.Fleets != nil && (in.Asset == "" || strings.HasPrefix(in.Asset, "server:")) {
		if err := m.fleetDrift(ctx, env, jobID, out); err != nil {
			errs = append(errs, "Fleets: "+err.Error())
		}
	}
	if len(errs) > 0 {
		return errors.New(strings.Join(errs, "; "))
	}
	return nil
}

// stackDrift compares each saved stack with its running containers.
func (m *Module) stackDrift(ctx context.Context, asset, env, jobID string, out io.Writer) error {
	stacks, err := m.Stacks.Saved(ctx)
	if err != nil {
		return err
	}
	byEnv := map[string][]map[string]any{}
	failed := map[string]error{}
	checked := 0
	for _, s := range stacks {
		if asset != "" && asset != StackKey(s.ID) && env != s.Environment {
			continue
		}
		containers, ok := byEnv[s.Environment]
		if _, bad := failed[s.Environment]; bad {
			continue
		}
		if !ok {
			containers, err = m.Stacks.Containers(ctx, s.Environment)
			if err != nil {
				failed[s.Environment] = err
				fmt.Fprintf(out, "Could not list the containers of server %s: %v\n", s.Environment, err)
				continue
			}
			byEnv[s.Environment] = containers
		}
		items, err := StackDrift(s, containers)
		if err != nil {
			fmt.Fprintf(out, "%s: %v\n", s.Name, err)
			continue
		}
		a := m.describe(ctx, StackKey(s.ID))
		a.Environment = s.Environment
		if err := m.recordDrift(ctx, "stack", a, items, jobID); err != nil {
			return err
		}
		checked++
		if len(items) > 0 {
			fmt.Fprintf(out, "Stack %s: %d drifted item(s).\n", s.Name, len(items))
		}
	}
	fmt.Fprintf(out, "Checked %d stacks for drift.\n", checked)
	return nil
}

func normalizeImage(ref string) string {
	r := ParseImage(ref)
	tag := r.Tag
	if tag == "" && r.Digest == "" {
		tag = "latest"
	}
	s := r.Registry + "/" + r.Repository
	if tag != "" {
		s += ":" + tag
	}
	if r.Digest != "" {
		s += "@" + r.Digest
	}
	return s
}

func asStrings(v any) []string {
	out := []string{}
	switch t := v.(type) {
	case []any:
		for _, x := range t {
			out = append(out, fmt.Sprint(x))
		}
	case []string:
		out = append(out, t...)
	}
	return out
}

// StackDrift compares a saved stack's services with the containers that
// run them (Compose project and service labels): missing and extra
// services, and per service the image, privileged mode, restart policy,
// declared environment variable names and published ports.
func StackDrift(s SavedStack, containers []map[string]any) ([]DriftItem, error) {
	input, err := ComposeInput(s.Name, s.Definition)
	if err != nil {
		return nil, err
	}
	services, _ := input["services"].(map[string]any)
	running := map[string][]map[string]any{}
	for _, c := range containers {
		labels, _ := c["labels"].(map[string]any)
		if fmt.Sprint(labels["com.docker.compose.project"]) != s.Name {
			continue
		}
		svc := fmt.Sprint(labels["com.docker.compose.service"])
		running[svc] = append(running[svc], c)
	}
	items := []DriftItem{}
	names := make([]string, 0, len(services))
	for n := range services {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, name := range names {
		svc, _ := services[name].(map[string]any)
		if _, profiled := svc["profiles"]; profiled {
			continue
		}
		if deploy, ok := svc["deploy"].(map[string]any); ok && fmt.Sprint(deploy["replicas"]) == "0" {
			continue
		}
		list := running[name]
		if len(list) == 0 {
			items = append(items, DriftItem{Key: "service " + name, Kind: "missing", Desired: "running", Actual: "no container"})
			continue
		}
		c := list[0]
		if declared, ok := svc["image"].(string); ok && declared != "" {
			actual := fmt.Sprint(c["image"])
			if normalizeImage(declared) != normalizeImage(actual) && !strings.HasPrefix(normalizeImage(actual), normalizeImage(declared)+"@") {
				items = append(items, DriftItem{Key: "service " + name + ": image", Kind: "changed", Desired: declared, Actual: actual,
					Diff: "- image: " + declared + "\n+ image: " + actual})
			}
		}
		wantPriv := fmt.Sprint(svc["privileged"]) == "true"
		if got, _ := c["privileged"].(bool); got != wantPriv {
			items = append(items, DriftItem{Key: "service " + name + ": privileged", Kind: "changed", Desired: fmt.Sprint(wantPriv), Actual: fmt.Sprint(got)})
		}
		wantRestart := "no"
		if r, ok := svc["restart"].(string); ok && r != "" {
			wantRestart = r
		}
		if got := fmt.Sprint(c["restart"]); got != "" && got != "<nil>" && got != wantRestart && !(wantRestart == "no" && got == "") {
			items = append(items, DriftItem{Key: "service " + name + ": restart", Kind: "changed", Desired: wantRestart, Actual: got,
				Diff: "- restart: " + wantRestart + "\n+ restart: " + got})
		}
		envNames := asStrings(c["envNames"])
		declaredEnv := []string{}
		switch e := svc["environment"].(type) {
		case map[string]any:
			for k := range e {
				declaredEnv = append(declaredEnv, k)
			}
		case []any:
			for _, x := range e {
				k, _, _ := strings.Cut(fmt.Sprint(x), "=")
				declaredEnv = append(declaredEnv, k)
			}
		}
		sort.Strings(declaredEnv)
		missingEnv := []string{}
		for _, k := range declaredEnv {
			if len(envNames) > 0 && !slices.Contains(envNames, k) {
				missingEnv = append(missingEnv, k)
			}
		}
		if len(missingEnv) > 0 {
			items = append(items, DriftItem{Key: "service " + name + ": environment", Kind: "changed", Desired: strings.Join(declaredEnv, ","), Actual: "missing " + strings.Join(missingEnv, ",")})
		}
		declaredPorts := []string{}
		for _, p := range asStrings(svc["ports"]) {
			declaredPorts = append(declaredPorts, publishedPort(p))
		}
		sort.Strings(declaredPorts)
		actualPorts := asStrings(c["publishedPorts"])
		sort.Strings(actualPorts)
		if len(declaredPorts) > 0 || len(actualPorts) > 0 {
			if strings.Join(declaredPorts, ",") != strings.Join(actualPorts, ",") && c["publishedPorts"] != nil {
				items = append(items, DriftItem{Key: "service " + name + ": ports", Kind: "changed", Desired: strings.Join(declaredPorts, ","), Actual: strings.Join(actualPorts, ",")})
			}
		}
	}
	extra := []string{}
	for svc := range running {
		if _, ok := services[svc]; !ok {
			extra = append(extra, svc)
		}
	}
	sort.Strings(extra)
	for _, svc := range extra {
		items = append(items, DriftItem{Key: "service " + svc, Kind: "extra", Desired: "not declared", Actual: fmt.Sprintf("%d container(s)", len(running[svc]))})
	}
	return items, nil
}

// publishedPort normalizes a Compose short port ("8080:80", "127.0.0.1:8080:80/udp")
// to "<host port>/<proto>".
func publishedPort(p string) string {
	proto := "tcp"
	if before, after, ok := strings.Cut(p, "/"); ok {
		p, proto = before, after
	}
	parts := strings.Split(p, ":")
	host := parts[0]
	if len(parts) >= 2 {
		host = parts[len(parts)-2]
	}
	return host + "/" + proto
}

func (m *Module) gitopsDrift(ctx context.Context, only, jobID string, out io.Writer) error {
	syncs, err := m.GitOps.Syncs(ctx)
	if err != nil {
		return err
	}
	for _, s := range syncs {
		if only != "" && s.ID != only {
			continue
		}
		steps, err := m.GitOps.Plan(ctx, s.ID)
		if err != nil {
			fmt.Fprintf(out, "Sync %s: %v\n", s.Name, err)
			continue
		}
		items := []DriftItem{}
		for _, st := range steps {
			if st.Action == "unchanged" || st.Action == "retain" {
				continue
			}
			kind := "ahead"
			if st.Action == "delete" {
				kind = "extra"
			}
			items = append(items, DriftItem{Key: st.Kind + " " + st.Name, Kind: kind, Desired: "Git: " + st.Action, Actual: "applied", Diff: st.Diff})
		}
		a := m.describe(ctx, "sync:"+s.ID)
		a.Name = s.Name
		if err := m.recordDrift(ctx, "gitops", a, items, jobID); err != nil {
			return err
		}
		fmt.Fprintf(out, "Sync %s: %d change(s) not applied.\n", s.Name, len(items))
	}
	return nil
}

func (m *Module) kubeDrift(ctx context.Context, env, detector, jobID string, out io.Writer) error {
	byCluster := map[string][]DriftItem{}
	clusters := map[string]bool{}
	if detector == "" || detector == "kube-git" {
		syncs, err := m.GitOps.KubeSyncs(ctx)
		if err != nil {
			return err
		}
		for _, s := range syncs {
			if (env != "" && s.Environment != env) || s.Heal {
				continue
			}
			clusters[s.Environment] = true
			changes, err := m.GitOps.KubeDiff(ctx, s.ID)
			if err != nil {
				fmt.Fprintf(out, "Git deployment %s: %v\n", s.Name, err)
				continue
			}
			for _, c := range changes {
				kind := map[string]string{"update": "changed", "create": "missing", "prune": "extra", "delete": "extra"}[c.Action]
				if kind == "" {
					continue
				}
				byCluster[s.Environment] = append(byCluster[s.Environment], DriftItem{Key: s.Name + ": " + c.Kind + " " + c.Namespace + "/" + c.Name, Kind: kind, Desired: "Git", Actual: c.Action, Diff: c.Diff})
			}
		}
		for cluster := range clusters {
			a := m.describe(ctx, ClusterKey(cluster))
			if err := m.recordDrift(ctx, "kube-git", a, byCluster[cluster], jobID); err != nil {
				return err
			}
		}
	}
	if detector == "" || detector == "helm" {
		servers, err := m.servers(ctx)
		if err != nil {
			return err
		}
		for _, s := range servers {
			if s.Kind != "kubernetes" || (env != "" && s.ID != env) {
				continue
			}
			list, err := m.GitOps.Helm(ctx, s.ID)
			if err != nil {
				continue
			}
			items := []DriftItem{}
			for _, h := range list {
				items = append(items, DriftItem{Key: "release " + h.Namespace + "/" + h.Release, Kind: h.Kind, Desired: "deployed revision", Actual: h.Detail})
			}
			if err := m.recordDrift(ctx, "helm", m.describe(ctx, ClusterKey(s.ID)), items, jobID); err != nil {
				return err
			}
		}
	}
	if detector == "" || detector == "policy-object" {
		var since time.Time
		_ = m.DB.QueryRow(ctx, `SELECT COALESCE(max(first_seen),now()-interval '1 day') FROM compliance_drift WHERE detector='policy-object'`).Scan(&since)
		restores, err := m.GitOps.PolicyRestores(ctx, since)
		if err == nil {
			for _, r := range restores {
				// Restores are already undone: recorded as resolved drift, so
				// the history shows that someone changed them.
				_, _ = m.DB.Exec(ctx, `INSERT INTO compliance_drift(id,detector,asset,key,kind,environment_id,desired,actual,resolved_at) VALUES($1,'policy-object',$2,$3,'changed',$4,'WeManageIt policy','changed in the cluster; restored',now())
 ON CONFLICT(detector,asset,key) DO UPDATE SET last_seen=now(),resolved_at=now()`, platform.ID(), ClusterKey(r.Namespace), r.Kind+" "+r.Name+" at "+r.Diff, nullable(r.Namespace))
			}
		}
	}
	return nil
}

func (m *Module) fleetDrift(ctx context.Context, env, jobID string, out io.Writer) error {
	list, err := m.Fleets.Policies(ctx)
	if err != nil {
		return err
	}
	byEnv := map[string][]DriftItem{}
	envs := map[string]bool{}
	for _, p := range list {
		if p.Report == nil {
			continue
		}
		for _, d := range p.Report.Drift {
			if env != "" && d.EnvironmentID != env {
				continue
			}
			envs[d.EnvironmentID] = true
			kind := map[string]string{"changed": "changed", "missing": "missing", "pending": "behind"}[d.State]
			byEnv[d.EnvironmentID] = append(byEnv[d.EnvironmentID], DriftItem{Key: "fleet deployment " + d.Deployment, Kind: kind, Desired: "deployment " + d.Deployment, Actual: d.State})
		}
	}
	// Servers that drifted before and are clean now resolve too.
	rows, err := m.DB.Query(ctx, `SELECT DISTINCT asset FROM compliance_drift WHERE detector='fleet' AND resolved_at IS NULL`)
	if err == nil {
		for rows.Next() {
			var a string
			if rows.Scan(&a) == nil {
				if e := environmentOf(a); env == "" || e == env {
					envs[e] = true
				}
			}
		}
		rows.Close()
	}
	for e := range envs {
		if err := m.recordDrift(ctx, "fleet", m.describe(ctx, ServerKey(e)), byEnv[e], jobID); err != nil {
			return err
		}
	}
	fmt.Fprintf(out, "Fleet drift on %d server(s).\n", len(byEnv))
	return nil
}

type driftFilter struct {
	asset, detector, state string
}

func (m *Module) loadDrift(ctx context.Context, f driftFilter, reach platform.Reach) ([]Drift, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,detector,asset,key,kind,COALESCE(environment_id::text,''),desired,actual,diff,first_seen,last_seen,resolved_at FROM compliance_drift
 WHERE ($1='' OR asset=$1) AND ($2='' OR detector=$2) AND (($3='' OR $3='open') AND resolved_at IS NULL OR $3='all' OR $3='resolved' AND resolved_at IS NOT NULL)
 ORDER BY last_seen DESC LIMIT 5000`, f.asset, f.detector, f.state)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Drift{}
	for rows.Next() {
		var d Drift
		if err = rows.Scan(&d.ID, &d.Detector, &d.Asset, &d.Key, &d.Kind, &d.Environment, &d.Desired, &d.Actual, &d.Diff, &d.FirstSeen, &d.LastSeen, &d.ResolvedAt); err != nil {
			return nil, err
		}
		if !visible(reach, d.Asset, d.Environment) {
			continue
		}
		d.Fixes = driftFixes[d.Detector]
		if d.Fixes == nil {
			d.Fixes = []string{}
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (m *Module) driftList(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	q := r.URL.Query()
	list, err := m.loadDrift(r.Context(), driftFilter{asset: q.Get("asset"), detector: q.Get("detector"), state: q.Get("state")}, reachOf(r))
	if err != nil {
		platform.Error(w, 500, "Could not load drift")
		return
	}
	for i := range list {
		list[i].AssetName = m.describe(r.Context(), list[i].Asset).Name
	}
	platform.JSON(w, 200, list)
}

func (m *Module) driftCheck(w http.ResponseWriter, r *http.Request) {
	if !operator(w, r) {
		return
	}
	var in DriftRequest
	if !platform.Decode(w, r, &in) {
		return
	}
	reach := reachOf(r)
	if in.Asset != "" && (!validKey(in.Asset) || !visible(reach, in.Asset, "")) {
		platform.Error(w, 404, "Asset not found")
		return
	}
	if in.Asset == "" && !platform.Everything(reach) {
		platform.Error(w, 403, "Name one of your assets")
		return
	}
	if in.Detector != "" && !slices.Contains(detectors, in.Detector) {
		platform.Error(w, 400, "Unknown detector")
		return
	}
	j, err := m.enqueue(r.Context(), platform.CurrentUser(r), "compliance.drift", "compliance-drift:"+in.Asset+":"+in.Detector, "Check for configuration drift", in)
	if err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	platform.Audit(m.DB, r, "compliance.drift.check", firstNonEmpty(in.Asset, "all"), "success")
	w.Header().Set("Location", "/api/jobs/"+j.ID)
	platform.JSON(w, 202, j)
}
