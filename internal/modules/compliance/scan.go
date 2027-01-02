package compliance

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

// ScanRequest starts a scan: one asset, one assignment, or everything due.
type ScanRequest struct {
	Asset      string   `json:"asset,omitempty"`
	Assignment string   `json:"assignmentId,omitempty"`
	Benchmarks []string `json:"benchmarks,omitempty"`
	// Checks limits the scan to some checks (remediation verification).
	Checks []string `json:"checks,omitempty"`
}

// Scan is one benchmark run on one asset.
type Scan struct {
	ID          string     `json:"id"`
	Assignment  string     `json:"assignmentId,omitempty"`
	Benchmark   string     `json:"benchmarkId"`
	Asset       string     `json:"asset"`
	Environment string     `json:"environmentId,omitempty"`
	Job         string     `json:"jobId,omitempty"`
	Source      string     `json:"source"`
	Tool        string     `json:"tool,omitempty"`
	ToolVersion string     `json:"toolVersion,omitempty"`
	Status      string     `json:"status"`
	Error       string     `json:"error,omitempty"`
	Digest      string     `json:"factsDigest,omitempty"`
	HasRaw      bool       `json:"hasRaw"`
	StartedAt   time.Time  `json:"startedAt"`
	FinishedAt  *time.Time `json:"finishedAt"`
	Passed      int        `json:"passed"`
	Failed      int        `json:"failed"`
	Other       int        `json:"other"`
	Results     []Result   `json:"results,omitempty"`
}

// defaultBenchmarks run on an asset kind when no assignment selects it.
var defaultBenchmarks = map[string][]string{
	"server":      {"linux-l1", "docker-host", "windows-l1"},
	"container":   {"docker-containers"},
	"k8s-cluster": {"kubernetes-api"},
	"endpoint":    {"tls-endpoints"},
}

// actor is the administrator automatic executions run as.
func (m *Module) actor(ctx context.Context) (platform.User, error) {
	var u platform.User
	err := m.DB.QueryRow(ctx, `SELECT id::text,username,role FROM users WHERE role='admin' AND status='active' ORDER BY created_at,id LIMIT 1`).Scan(&u.ID, &u.Username, &u.Role)
	return u, err
}

// enqueue runs a job as the caller when an administrator, or as the first
// administrator for operators (the routes already checked the caller).
func (m *Module) enqueue(ctx context.Context, u platform.User, kind, resource, label string, payload any) (jobs.Job, error) {
	runner := u
	if u.Role != "admin" {
		var err error
		if runner, err = m.actor(ctx); err != nil {
			return jobs.Job{}, errors.New("No active administrator to run it")
		}
	}
	return m.Jobs.Enqueue(ctx, runner, kind, resource, label, payload)
}

// benchmarksFor returns the benchmarks (with params) that apply to an asset
// kind and asset: enabled assignments that select it, else the defaults.
func (m *Module) benchmarksFor(ctx context.Context, a AssetInfo, only []string) ([]Benchmark, map[string]string, error) {
	assigned, err := m.loadAssignments(ctx)
	if err != nil {
		return nil, nil, err
	}
	out := []Benchmark{}
	from := map[string]string{}
	any := false
	for _, as := range assigned {
		b, err := m.benchmark(ctx, as.Benchmark)
		if err != nil || b.Asset != a.Kind {
			continue
		}
		any = true
		if !as.Enabled || !as.Selector.matches(a) || (len(only) > 0 && !slices.Contains(only, b.ID)) {
			continue
		}
		for k, v := range as.Params {
			b.Params[k] = v
		}
		out = append(out, b)
		from[b.ID] = as.ID
	}
	if !any {
		for _, id := range defaultBenchmarks[a.Kind] {
			if len(only) > 0 && !slices.Contains(only, id) {
				continue
			}
			if b, err := m.benchmark(ctx, id); err == nil {
				out = append(out, b)
			}
		}
	}
	for _, id := range only {
		if !slices.ContainsFunc(out, func(b Benchmark) bool { return b.ID == id }) {
			if b, err := m.benchmark(ctx, id); err == nil && b.Asset == a.Kind {
				out = append(out, b)
			}
		}
	}
	if a.Kind == "server" {
		out = m.forSystem(ctx, a.Environment, out)
	}
	return out, from, nil
}

// forSystem leaves out the checks that are about another system than the
// server's: those of Linux and its Docker daemon on Windows, and those of
// Windows elsewhere. A benchmark without any left does not run.
func (m *Module) forSystem(ctx context.Context, environment string, benches []Benchmark) []Benchmark {
	var windows bool
	_ = m.DB.QueryRow(ctx, `SELECT a.install=$2 FROM environments e JOIN agents a ON a.id::text=substr(e.endpoint,9) WHERE e.id::text=$1 AND e.endpoint LIKE 'agent://%'`, environment, agentprotocol.InstallWindows).Scan(&windows)
	out := []Benchmark{}
	for _, b := range benches {
		had := len(b.Checks)
		b.Checks = slices.DeleteFunc(slices.Clone(b.Checks), func(id string) bool {
			if windows {
				return strings.HasPrefix(id, "linux.") || strings.HasPrefix(id, "docker.")
			}
			return strings.HasPrefix(id, "windows.")
		})
		if windows && (b.Source == "lynis" || b.Source == "openscap") || had > 0 && len(b.Checks) == 0 {
			continue
		}
		out = append(out, b)
	}
	return out
}

// families lists the fact families a set of benchmarks needs.
func families(benches []Benchmark) []string {
	out := []string{}
	for _, b := range benches {
		for _, id := range b.Checks {
			ch, _ := lookupCheck(id)
			for _, f := range ch.Facts {
				if f != "cluster" && f != "tls" && !slices.Contains(out, f) {
					out = append(out, f)
				}
			}
		}
	}
	slices.Sort(out)
	return out
}

func digestOf(v any) string {
	b, _ := json.Marshal(v)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// limitChecks keeps only some checks of a benchmark (verification scans).
func limitChecks(b Benchmark, only []string) Benchmark {
	if len(only) == 0 {
		return b
	}
	kept := []string{}
	for _, id := range b.Checks {
		if slices.Contains(only, id) {
			kept = append(kept, id)
		}
	}
	b.Checks = kept
	return b
}

// storeScan records a scan, its results and findings.
func (m *Module) storeScan(ctx context.Context, assignment, jobID string, b Benchmark, asset AssetInfo, tool, toolVersion, digest string, raw []byte, results []Result, scanErr error) (string, error) {
	id := platform.ID()
	status, msg := "done", ""
	if scanErr != nil {
		status, msg = "failed", scanErr.Error()
	}
	passed, failed, other := 0, 0, 0
	for _, r := range collapse(results) {
		switch r.Status {
		case "pass":
			passed++
		case "fail", "warn":
			failed++
		default:
			other++
		}
		if r.Status == "error" && status == "done" {
			status = "partial"
		}
	}
	var sealed any
	if len(raw) > 0 && m.Vault != nil {
		sealed = []byte(m.Vault.SealFor("compliance.raw", id, string(raw)))
	}
	source := b.Source
	if source == "" {
		source = "builtin"
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `INSERT INTO compliance_scans(id,assignment_id,benchmark_id,asset,environment_id,job_id,source,tool,tool_version,status,error,facts_digest,raw,finished_at,passed,failed,other)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,now(),$14,$15,$16)`, id, nullable(assignment), b.ID, asset.Key, nullable(asset.Environment), nullable(jobID), source, tool, toolVersion,
		status, msg, digest, sealed, passed, failed, other); err != nil {
		return "", err
	}
	batch := &pgx.Batch{}
	for _, r := range collapse(results) {
		batch.Queue(`INSERT INTO compliance_results(scan_id,check_id,status,evidence) VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING`, id, r.Check, r.Status, jsonb(r.Evidence))
	}
	if err = tx.SendBatch(ctx, batch).Close(); err != nil {
		return "", err
	}
	if err = tx.Commit(ctx); err != nil {
		return "", err
	}
	if scanErr != nil {
		return id, nil
	}
	if _, err = m.record(ctx, id, source, asset, "", results); err != nil {
		return id, err
	}
	m.syncAlert(ctx, asset.Key)
	return id, nil
}

// executeScan is the compliance.scan job.
func (m *Module) executeScan(ctx context.Context, raw json.RawMessage, out io.Writer) error {
	var in ScanRequest
	if err := json.Unmarshal(raw, &in); err != nil {
		return err
	}
	// Installed plugins' checks and benchmarks are read before each scan.
	if err := m.SyncPlugins(ctx); err != nil {
		fmt.Fprintf(out, "Plugin checks: %v\n", err)
	}
	jobID := jobs.Current(ctx)
	targets := []string{}
	if in.Asset != "" {
		targets = append(targets, in.Asset)
	}
	if in.Assignment != "" {
		as, err := m.loadAssignment(ctx, in.Assignment)
		if err != nil {
			return err
		}
		b, err := m.benchmark(ctx, as.Benchmark)
		if err != nil {
			return err
		}
		keys, err := m.assetsOfKind(ctx, b.Asset)
		if err != nil {
			return err
		}
		for _, k := range keys {
			if as.Selector.matches(m.describe(ctx, k)) {
				targets = append(targets, k)
			}
		}
		in.Benchmarks = append(in.Benchmarks, b.ID)
		_, _ = m.DB.Exec(ctx, `UPDATE compliance_assignments SET last_run=now() WHERE id::text=$1`, as.ID)
	}
	if len(targets) == 0 {
		fmt.Fprintln(out, "Nothing to scan.")
		return nil
	}
	failures := 0
	for _, key := range targets {
		if err := m.scanAsset(ctx, key, in.Benchmarks, in.Checks, jobID, out); err != nil {
			failures++
			fmt.Fprintf(out, "%s: %v\n", key, err)
		}
	}
	if failures == len(targets) {
		return errors.New("Every scan failed")
	}
	return nil
}

// assetsOfKind lists the asset keys of a kind that scans cover.
func (m *Module) assetsOfKind(ctx context.Context, kind string) ([]string, error) {
	out := []string{}
	switch kind {
	case "server", "container":
		servers, err := m.servers(ctx)
		if err != nil {
			return nil, err
		}
		for _, s := range servers {
			if s.Agent != "" && s.Kind == "docker" {
				out = append(out, ServerKey(s.ID))
			}
		}
	case "k8s-cluster":
		servers, err := m.servers(ctx)
		if err != nil {
			return nil, err
		}
		for _, s := range servers {
			if s.Kind == "kubernetes" {
				out = append(out, ClusterKey(s.ID))
			}
		}
	case "endpoint":
		list, err := m.endpointList(ctx, true)
		if err != nil {
			return nil, err
		}
		for _, e := range list {
			if !e.Excluded {
				out = append(out, EndpointKey(e.Host, e.Port))
			}
		}
	}
	return out, nil
}

// scanAsset runs the benchmarks that apply to one asset (for a server,
// also its containers' benchmarks, from the same facts).
func (m *Module) scanAsset(ctx context.Context, key string, only, checks []string, jobID string, out io.Writer) error {
	asset := m.describe(ctx, key)
	switch asset.Kind {
	case "server":
		return m.scanServer(ctx, asset, only, checks, jobID, out)
	case "container":
		// A container is scanned with its server's facts.
		server := m.describe(ctx, ServerKey(asset.Environment))
		return m.scanServer(ctx, server, append(slices.Clone(only), "containers-only"), checks, jobID, out)
	case "k8s-cluster":
		return m.scanCluster(ctx, asset, only, checks, jobID, out)
	case "endpoint":
		return m.scanEndpoint(ctx, asset, only, checks, jobID, out)
	}
	return fmt.Errorf("%s assets are not scanned", asset.Kind)
}

func (m *Module) agentOf(ctx context.Context, envID string) (string, error) {
	var endpoint string
	if err := m.DB.QueryRow(ctx, `SELECT endpoint FROM environments WHERE id::text=$1`, envID).Scan(&endpoint); err != nil {
		return "", errors.New("Server not found")
	}
	agent, ok := strings.CutPrefix(endpoint, "agent://")
	if !ok {
		return "", errors.New("This server has no agent; compliance checks need one")
	}
	return agent, nil
}

func (m *Module) scanServer(ctx context.Context, server AssetInfo, only, checks []string, jobID string, out io.Writer) error {
	if m.Facts == nil {
		return errors.New("Server agents are unavailable")
	}
	agent, err := m.agentOf(ctx, server.Environment)
	if err != nil {
		return err
	}
	containersOnly := slices.Contains(only, "containers-only")
	only = slices.DeleteFunc(slices.Clone(only), func(s string) bool { return s == "containers-only" })
	serverBenches, from, err := m.benchmarksFor(ctx, server, only)
	if err != nil {
		return err
	}
	if containersOnly {
		serverBenches = nil
	}
	containerBenches, cfrom, err := m.benchmarksFor(ctx, AssetInfo{Key: "container:" + server.Environment + "/*", Kind: "container", Environment: server.Environment, Tags: server.Tags, Project: server.Project, Stage: server.Stage}, only)
	if err != nil {
		return err
	}
	for k, v := range cfrom {
		from[k] = v
	}
	tools := []Benchmark{}
	builtinBenches := []Benchmark{}
	for _, b := range serverBenches {
		if b.Source == "lynis" || b.Source == "openscap" {
			tools = append(tools, b)
		} else {
			builtinBenches = append(builtinBenches, limitChecks(b, checks))
		}
	}
	for i := range containerBenches {
		containerBenches[i] = limitChecks(containerBenches[i], checks)
	}
	need := families(append(slices.Clone(builtinBenches), containerBenches...))
	if len(containerBenches) > 0 && !slices.Contains(need, "docker") {
		need = append(need, "docker")
	}
	need, fromPlugins := splitFamilies(need)
	if len(need) > 0 || len(fromPlugins) > 0 {
		fmt.Fprintf(out, "Collecting %s from %s.\n", strings.Join(append(slices.Clone(need), fromPlugins...), ", "), server.Name)
		var facts agentprotocol.Facts
		if len(need) > 0 {
			facts, err = m.Facts(ctx, agent, agentprotocol.FactsRequest{Families: need})
			if err != nil {
				for _, b := range builtinBenches {
					_, _ = m.storeScan(ctx, from[b.ID], jobID, b, server, "", "", "", nil, nil, err)
				}
				return err
			}
		}
		if facts.Facts == nil {
			facts.Facts = map[string]any{}
		}
		if facts.Errors == nil {
			facts.Errors = map[string]string{}
		}
		m.addPluginFacts(ctx, server.Key, fromPlugins, facts.Facts, facts.Errors)
		if d, ok := facts.Facts["docker"]; ok {
			facts.Facts["docker"] = redactConfig(d)
		}
		values := integers(redactValue(facts.Facts)).(map[string]any)
		digest := digestOf(values)
		m.keepFacts(ctx, server.Key, server.Environment, values, append(slices.Clone(need), fromPlugins...)...)
		for _, b := range builtinBenches {
			results := m.runBenchmark(ctx, b, values, facts.Errors, nil, server)
			if _, err := m.storeScan(ctx, from[b.ID], jobID, b, server, "wemanageit-agent", facts.AgentVersion, digest, nil, results, nil); err != nil {
				return err
			}
			fmt.Fprintf(out, "%s on %s: %s\n", b.Name, server.Name, summarize(results))
		}
		if len(containerBenches) > 0 {
			m.scanContainers(ctx, server, values, facts.Errors, containerBenches, from, jobID, digest, facts.AgentVersion, out)
		}
		if err := m.compareBaseline(ctx, server, values, jobID, out); err != nil {
			fmt.Fprintf(out, "Baseline: %v\n", err)
		}
	}
	for _, b := range tools {
		if err := m.runTool(ctx, server, agent, b, from[b.ID], jobID, out); err != nil {
			fmt.Fprintf(out, "%s on %s: %v\n", b.Name, server.Name, err)
		}
	}
	if len(checks) == 0 {
		env := server.Environment
		if err := m.evaluateContinuous(ctx, []string{"server", "container", "image"}, func(a AssetInfo) bool { return a.Environment == env }, jobID, out); err != nil {
			fmt.Fprintf(out, "Policies: %v\n", err)
		}
	}
	return nil
}

func (m *Module) scanContainers(ctx context.Context, server AssetInfo, facts map[string]any, errs map[string]string, benches []Benchmark, from map[string]string, jobID, digest, version string, out io.Writer) {
	docker, _ := facts["docker"].(map[string]any)
	list, _ := docker["containers"].([]any)
	seen := []string{}
	for _, raw := range list {
		c, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		name, _ := c["name"].(string)
		if name == "" {
			continue
		}
		key := ContainerKey(server.Environment, name)
		seen = append(seen, key)
		m.keepFacts(ctx, key, server.Environment, c)
		asset := m.describe(ctx, key)
		if len(asset.Tags) == 0 {
			asset.Tags = server.Tags
		}
		values := map[string]any{}
		for k, v := range facts {
			values[k] = v
		}
		values["container"] = c
		for _, b := range benches {
			results := m.runBenchmark(ctx, b, values, errs, nil, asset)
			if _, err := m.storeScan(ctx, from[b.ID], jobID, b, asset, "wemanageit-agent", version, digest, nil, results, nil); err != nil {
				fmt.Fprintf(out, "%s: %v\n", key, err)
			}
		}
	}
	// Containers that are gone resolve their findings.
	rows, err := m.DB.Query(ctx, `SELECT DISTINCT asset FROM compliance_findings WHERE asset LIKE $1 AND state<>'resolved' AND source IN ('builtin')`, "container:"+server.Environment+"/%")
	if err == nil {
		gone := []string{}
		for rows.Next() {
			var a string
			if rows.Scan(&a) == nil && !slices.Contains(seen, a) {
				gone = append(gone, a)
			}
		}
		rows.Close()
		for _, a := range gone {
			ids := []string{}
			for _, b := range benches {
				ids = append(ids, b.Checks...)
			}
			_ = m.resolveMissing(ctx, a, ids, []string{}, "")
			m.syncAlert(ctx, a)
		}
	}
	fmt.Fprintf(out, "Checked %d containers on %s.\n", len(seen), server.Name)
}

// statusRank orders statuses for collapsing several keys of one check.
var statusRank = map[string]int{"fail": 5, "warn": 4, "error": 3, "manual": 2, "pass": 1, "na": 0}

// collapse keeps one result per check, the worst, for the results table
// (findings keep every key).
func collapse(results []Result) []Result {
	out := []Result{}
	at := map[string]int{}
	for _, r := range results {
		i, ok := at[r.Check]
		if !ok {
			at[r.Check] = len(out)
			out = append(out, r)
			continue
		}
		if statusRank[r.Status] > statusRank[out[i].Status] {
			out[i] = r
		}
	}
	return out
}

// keepFacts keeps an asset's latest facts for continuous policy
// evaluation, previews and drift (already redacted). With the families that
// were asked for, the others keep what an earlier scan read.
func (m *Module) keepFacts(ctx context.Context, asset, env string, facts any, asked ...string) {
	_, _ = m.DB.Exec(ctx, `INSERT INTO compliance_facts(asset,environment_id,facts,collected_at) VALUES($1,$2,$3,now())
 ON CONFLICT(asset) DO UPDATE SET environment_id=excluded.environment_id,collected_at=now(),
 facts=CASE WHEN cardinality($4::text[])>0 THEN (compliance_facts.facts-$4::text[])||excluded.facts ELSE excluded.facts END`, asset, nullable(env), jsonb(facts), append([]string{}, asked...))
}

func summarize(results []Result) string {
	counts := map[string]int{}
	for _, r := range results {
		counts[r.Status]++
	}
	return fmt.Sprintf("%d passed, %d failed, %d not applicable, %d errors", counts["pass"], counts["fail"]+counts["warn"], counts["na"], counts["error"])
}

func (m *Module) scanCluster(ctx context.Context, cluster AssetInfo, only, checks []string, jobID string, out io.Writer) error {
	benches, from, err := m.benchmarksFor(ctx, cluster, only)
	if err != nil {
		return err
	}
	var facts map[string]any
	var factsErr error
	for _, b := range benches {
		switch b.Source {
		case "kube-bench":
			if err := m.runKubeBench(ctx, cluster, b, from[b.ID], jobID, out); err != nil {
				fmt.Fprintf(out, "kube-bench on %s: %v\n", cluster.Name, err)
			}
			continue
		}
		if facts == nil && factsErr == nil {
			if m.Cluster == nil {
				factsErr = errors.New("Cluster checks are unavailable")
			} else {
				fmt.Fprintf(out, "Reading the cluster %s.\n", cluster.Name)
				var cf map[string]any
				cf, factsErr = m.Cluster.Facts(ctx, cluster.Environment)
				facts = map[string]any{"cluster": integers(redactValue(cf))}
				if factsErr == nil {
					m.keepFacts(ctx, cluster.Key, cluster.Environment, facts)
				}
			}
		}
		b = limitChecks(b, checks)
		if factsErr != nil {
			_, _ = m.storeScan(ctx, from[b.ID], jobID, b, cluster, "", "", "", nil, nil, factsErr)
			return factsErr
		}
		results := m.runBenchmark(ctx, b, facts, nil, nil, cluster)
		if _, err := m.storeScan(ctx, from[b.ID], jobID, b, cluster, "kubernetes-api", "", digestOf(facts), nil, results, nil); err != nil {
			return err
		}
		fmt.Fprintf(out, "%s on %s: %s\n", b.Name, cluster.Name, summarize(results))
	}
	if len(checks) == 0 {
		env := cluster.Environment
		if err := m.evaluateContinuous(ctx, []string{"manifest"}, func(a AssetInfo) bool { return a.Environment == env }, jobID, out); err != nil {
			fmt.Fprintf(out, "Policies: %v\n", err)
		}
	}
	return nil
}
