package iac

import (
	"archive/tar"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

// Policies check a plan before it may be applied. They are written in Rego
// (Open Policy Agent's language) and evaluated by Core's own bounded
// evaluator in a short-lived child process (policyeval.go): only pure
// builtins, a time and memory limit per policy, a size limit on each policy
// and on what it reports. A policy sees the plan's masked changes (never a
// sensitive value), the project and the environment.
//
// Administrators keep the policies, each for every environment or for
// some environments, chosen by ID (policy sets per environment, such as
// production; names are shown but never decide), enforced (deny: a failure blocks the apply) or advisory
// (warn). A project's repository may bring its own policies (Rego files
// in the folder policy/ of the project's folder): they can only add
// failures, never take one away, and are never waived. A failure of an
// administrator's policy can be waived for one environment until a date,
// by an administrator, with a reason; waivers are audited.

// Bounds of policy evaluation.
const (
	maxPolicyBytes    = 64 << 10
	maxPolicies       = 50
	maxRepoPolicies   = 20
	maxPolicyMessages = 20
	maxWaiverDays     = 90
)

// policyTimeout bounds one policy's evaluation.
var policyTimeout = 2 * time.Second

// maxPolicyTimeout is the longest limit an evaluation process accepts.
const maxPolicyTimeout = 30 * time.Second

// SetPolicyTimeout changes policyTimeout for tests on slow machines, gives
// the evaluator at least as long to start, and returns what puts both back.
// Core itself never calls it.
func SetPolicyTimeout(d time.Duration) (restore func()) {
	old, oldStart := policyTimeout, policyStart
	policyTimeout = min(d, maxPolicyTimeout)
	policyStart = max(policyStart, policyTimeout)
	return func() { policyTimeout, policyStart = old, oldStart }
}

// Policy is an administrator's Rego policy.
type Policy struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	// Rego is the policy's module: package wmi, with deny (and optionally
	// warn) rules that produce messages.
	Rego string `json:"rego"`
	// Enforcement is deny (a failure blocks the apply) or warn.
	Enforcement string `json:"enforcement"`
	// Environments are the IDs of the environments it applies to; none:
	// all. EnvironmentNames name the ones the reader may see, as
	// project / environment.
	Environments     []string  `json:"environments"`
	EnvironmentNames []string  `json:"environmentNames"`
	Enabled          bool      `json:"enabled"`
	UpdatedBy        string    `json:"updatedBy"`
	UpdatedAt        time.Time `json:"updatedAt"`
	Version          int       `json:"version"`
}

// PolicyInput creates or changes a policy.
type PolicyInput struct {
	Name         string   `json:"name"`
	Description  string   `json:"description"`
	Rego         string   `json:"rego"`
	Enforcement  string   `json:"enforcement"`
	Environments []string `json:"environments"`
	Enabled      bool     `json:"enabled"`
	Version      int      `json:"version"`
}

// PolicyResult is one policy's verdict on a plan.
type PolicyResult struct {
	PolicyID string `json:"policyId,omitempty"`
	Name     string `json:"name"`
	// Source is admin or repository.
	Source string `json:"source"`
	// Outcome is pass, fail, warn, error or waived.
	Outcome  string   `json:"outcome"`
	Enforced bool     `json:"enforced"`
	Messages []string `json:"messages"`
	// WaiverID is the waiver that covers a failure, until WaivedUntil.
	WaiverID    string     `json:"waiverId,omitempty"`
	WaivedUntil *time.Time `json:"waivedUntil,omitempty"`
}

// Waiver lets an administrator's policy fail in one environment until a
// date.
type Waiver struct {
	ID            string     `json:"id"`
	PolicyID      string     `json:"policyId"`
	Policy        string     `json:"policy"`
	EnvironmentID string     `json:"environmentId"`
	Environment   string     `json:"environment"`
	Project       string     `json:"project"`
	Reason        string     `json:"reason"`
	ExpiresAt     time.Time  `json:"expiresAt"`
	CreatedBy     string     `json:"createdBy"`
	CreatedAt     time.Time  `json:"createdAt"`
	RevokedAt     *time.Time `json:"revokedAt,omitempty"`
}

// WaiverInput asks for a waiver.
type WaiverInput struct {
	PolicyID      string    `json:"policyId"`
	EnvironmentID string    `json:"environmentId"`
	Reason        string    `json:"reason"`
	ExpiresAt     time.Time `json:"expiresAt"`
}

const policySchema = `
CREATE TABLE IF NOT EXISTS iac_policies(id uuid PRIMARY KEY DEFAULT gen_random_uuid(),name text NOT NULL,description text NOT NULL DEFAULT '',
 rego text NOT NULL,enforcement text NOT NULL DEFAULT 'deny' CHECK(enforcement IN ('deny','warn')),environments text[] NOT NULL DEFAULT '{}',
 enabled boolean NOT NULL DEFAULT true,updated_by text NOT NULL DEFAULT '',updated_at timestamptz NOT NULL DEFAULT now(),version integer NOT NULL DEFAULT 1);
CREATE TABLE IF NOT EXISTS iac_policy_results(id bigserial PRIMARY KEY,run_id uuid NOT NULL REFERENCES iac_runs(id) ON DELETE CASCADE,
 policy_id text NOT NULL DEFAULT '',policy_name text NOT NULL,source text NOT NULL CHECK(source IN ('admin','repository')),
 outcome text NOT NULL CHECK(outcome IN ('pass','fail','warn','error')),enforced boolean NOT NULL DEFAULT true,messages text[] NOT NULL DEFAULT '{}',
 created_at timestamptz NOT NULL DEFAULT now());
CREATE INDEX IF NOT EXISTS iac_policy_results_run ON iac_policy_results(run_id);
ALTER TABLE iac_policy_results DROP CONSTRAINT IF EXISTS iac_policy_results_source_check;
DO $$ BEGIN
 IF NOT EXISTS(SELECT 1 FROM pg_constraint WHERE conname='iac_policy_results_source_v2' AND conrelid='iac_policy_results'::regclass) THEN
  ALTER TABLE iac_policy_results ADD CONSTRAINT iac_policy_results_source_v2 CHECK(source IN ('admin','repository','scanner'));
 END IF;
END $$;
CREATE TABLE IF NOT EXISTS iac_policy_waivers(id uuid PRIMARY KEY DEFAULT gen_random_uuid(),policy_id uuid NOT NULL REFERENCES iac_policies(id) ON DELETE CASCADE,
 environment_id uuid NOT NULL REFERENCES iac_environments(id) ON DELETE CASCADE,reason text NOT NULL,expires_at timestamptz NOT NULL,
 created_by text NOT NULL DEFAULT '',created_by_id text NOT NULL DEFAULT '',created_at timestamptz NOT NULL DEFAULT now(),revoked_at timestamptz,revoked_by text NOT NULL DEFAULT '');
`

const policyKeys = `
CREATE UNIQUE INDEX IF NOT EXISTS iac_policies_name ON iac_policies(tenant_id,lower(name));
ALTER TABLE iac_policies ADD COLUMN IF NOT EXISTS environment_ids text[] NOT NULL DEFAULT '{}';
ALTER TABLE iac_policies ADD COLUMN IF NOT EXISTS scoped boolean NOT NULL DEFAULT false;
UPDATE iac_policies p SET scoped=true,environment_ids=ARRAY(SELECT e.id::text FROM iac_environments e WHERE e.tenant_id=p.tenant_id
 AND lower(e.name)=ANY(SELECT lower(x) FROM unnest(p.environments) x) ORDER BY 1),environments='{}' WHERE cardinality(p.environments)>0;
`

// messages reads a rule's value as messages: a set or array of strings or
// objects with msg, at most maxPolicyMessages, each clipped.
func messages(v any) []string {
	var list []any
	switch t := v.(type) {
	case []any:
		list = t
	case map[string]any:
		for k := range t {
			list = append(list, k)
		}
	case string:
		list = []any{t}
	case bool:
		if t {
			list = []any{"Denied"}
		}
	}
	out := []string{}
	for _, item := range list {
		if len(out) >= maxPolicyMessages {
			out = append(out, "(more messages left out)")
			break
		}
		switch m := item.(type) {
		case string:
			out = append(out, clip(m, 300))
		case map[string]any:
			if s, ok := m["msg"].(string); ok {
				out = append(out, clip(s, 300))
			} else {
				b, _ := json.Marshal(m)
				out = append(out, clip(string(b), 300))
			}
		default:
			b, _ := json.Marshal(m)
			out = append(out, clip(string(b), 300))
		}
	}
	sort.Strings(out)
	return out
}

// policyInput is what a policy sees of a plan: every masked change (never
// a sensitive value), with what was cut said per value (cut) and for the
// plan (complete is false when changes or outputs were left out, and
// valuesCut counts the changes with a cut value). complete reports the
// same: an incomplete plan fails enforced policies.
func policyInput(l loaded, d Diff, cost *CostEstimate) (map[string]any, bool) {
	changes, complete := d.all, !d.allCut && !d.outputsCut
	if changes == nil && !d.allCut {
		// A diff read back from storage keeps at most maxChanges.
		changes, complete = d.Changes, complete && !d.Truncated
	}
	if changes == nil {
		changes = []ResourceChange{}
	}
	valuesCut := 0
	for _, c := range changes {
		if len(c.Cut) > 0 {
			valuesCut++
		}
	}
	return map[string]any{
		"complete":    complete,
		"truncated":   !complete,
		"valuesCut":   valuesCut,
		"cost":        cost,
		"project":     map[string]any{"id": l.Project.ID, "name": l.Project.Name, "tool": l.Tool, "path": l.Project.Path},
		"environment": map[string]any{"id": l.Environment.ID, "name": l.Environment.Name},
		"run":         map[string]any{"id": l.Run.ID, "trigger": l.Run.Trigger, "commit": l.Run.Commit, "untrusted": l.Run.Untrusted},
		"summary":     d.Summary,
		"changes":     changes,
		"outputs":     d.Outputs,
		"hosts":       d.Hosts,
		"tasks":       d.Tasks,
	}, complete
}

// repoPolicies reads the Rego files in the folder policy/ of the project's
// folder from a run's checked source: at most maxRepoPolicies files, each
// within the size limit.
func repoPolicies(sourceFile, projectPath string) (map[string]string, error) {
	f, err := os.Open(sourceFile)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	dir := "work/policy/"
	if projectPath != "." && projectPath != "" {
		dir = "work/" + strings.Trim(projectPath, "/") + "/policy/"
	}
	out := map[string]string{}
	tr := tar.NewReader(f)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return out, nil
		}
		if err != nil {
			return nil, err
		}
		if h.Typeflag != tar.TypeReg || !strings.HasPrefix(h.Name, dir) || path.Dir(h.Name)+"/" != dir || !strings.HasSuffix(h.Name, ".rego") ||
			strings.HasSuffix(h.Name, "_test.rego") {
			continue
		}
		if len(out) >= maxRepoPolicies {
			return nil, fmt.Errorf("The repository brings more than %d policies", maxRepoPolicies)
		}
		if h.Size > maxPolicyBytes {
			return nil, fmt.Errorf("The repository policy %s is longer than %d KB", path.Base(h.Name), maxPolicyBytes>>10)
		}
		b, err := io.ReadAll(io.LimitReader(tr, maxPolicyBytes+1))
		if err != nil {
			return nil, err
		}
		out[path.Base(h.Name)] = string(b)
	}
}

// errTooManyPolicies fails a plan with more enabled policies than are
// evaluated: none is ever skipped.
var errTooManyPolicies = fmt.Errorf("More than %d enabled policies apply to this environment, so the plan is not checked; an administrator turns some off", maxPolicies)

// policiesFor are the enabled administrator policies for an environment,
// by its ID.
func (m *Module) policiesFor(ctx context.Context, envID string) ([]Policy, error) {
	rows, err := m.DB.Query(ctx, `SELECT `+policyColumns+` FROM iac_policies p WHERE p.tenant_id=$1 AND p.enabled AND (NOT p.scoped OR $2=ANY(p.environment_ids))
 ORDER BY lower(p.name) LIMIT `+itoa(maxPolicies+1), tenantArg(ctx), envID)
	if err != nil {
		return nil, err
	}
	list, err := scanPolicies(rows)
	if err == nil && len(list) > maxPolicies {
		return nil, errTooManyPolicies
	}
	return list, err
}

const policyColumns = `p.id::text,p.name,p.description,p.rego,p.enforcement,p.environment_ids,p.enabled,p.updated_by,p.updated_at,p.version`

func scanPolicies(rows pgx.Rows) ([]Policy, error) {
	defer rows.Close()
	out := []Policy{}
	for rows.Next() {
		var p Policy
		if err := rows.Scan(&p.ID, &p.Name, &p.Description, &p.Rego, &p.Enforcement, &p.Environments, &p.Enabled, &p.UpdatedBy, &p.UpdatedAt, &p.Version); err != nil {
			return nil, err
		}
		if p.Environments == nil {
			p.Environments = []string{}
		}
		p.EnvironmentNames = []string{}
		out = append(out, p)
	}
	return out, rows.Err()
}

// checkPolicies evaluates the environment's policies and the repository's
// on a recorded plan and keeps their verdicts with the run. It runs after
// the plan is recorded, outside any transaction.
func (m *Module) checkPolicies(ctx context.Context, l loaded, d Diff, cost *CostEstimate, repo map[string]string, repoErr error, scans []PolicyResult, out io.Writer) error {
	list, err := m.policiesFor(ctx, l.Environment.ID)
	if err != nil {
		return err
	}
	if len(list) == 0 && len(repo) == 0 && repoErr == nil && len(scans) == 0 {
		return nil
	}
	input, complete := policyInput(l, d, cost)
	var results []PolicyResult
	if !complete {
		fmt.Fprintln(out, "The plan is too large to give policies in full: enforced policies fail.")
	}
	if repoErr != nil {
		// Repository policies that cannot be read block, as a failing one would.
		results = append(results, PolicyResult{Name: "repository policies", Source: "repository", Enforced: true, Outcome: "error", Messages: []string{clip(repoErr.Error(), 300)}})
	}
	for _, p := range list {
		r := PolicyResult{PolicyID: p.ID, Name: p.Name, Source: "admin", Enforced: p.Enforcement == "deny"}
		deny, warn, err := evalComplete(ctx, complete, "policy-"+p.ID+".rego", p.Rego, input)
		r.Outcome, r.Messages = verdict(deny, warn, err, r.Enforced)
		results = append(results, r)
	}
	names := make([]string, 0, len(repo))
	for n := range repo {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		// A repository's policy only adds failures: its warnings stay
		// warnings and nothing it says lets a plan through.
		r := PolicyResult{Name: n, Source: "repository", Enforced: true}
		deny, warn, err := evalComplete(ctx, complete, "repo-"+n, repo[n], input)
		r.Outcome, r.Messages = verdict(deny, warn, err, true)
		results = append(results, r)
	}
	// Configuration scans: their findings are results like the policies'.
	results = append(results, scans...)
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `DELETE FROM iac_policy_results WHERE run_id=$1`, l.Run.ID); err != nil {
		return err
	}
	failed := 0
	for _, r := range results {
		if _, err = tx.Exec(ctx, `INSERT INTO iac_policy_results(run_id,policy_id,policy_name,source,outcome,enforced,messages,tenant_id) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`,
			l.Run.ID, r.PolicyID, r.Name, r.Source, r.Outcome, r.Enforced, r.Messages, tenantArg(ctx)); err != nil {
			return err
		}
		if r.Outcome == "fail" || r.Outcome == "error" {
			failed++
		}
		fmt.Fprintf(out, "Policy %s (%s): %s.\n", r.Name, r.Source, r.Outcome)
	}
	if err = tx.Commit(ctx); err != nil {
		return err
	}
	if failed > 0 {
		fmt.Fprintf(out, "%d policies fail: the plan is not applied unless each failure of an administrator's policy is waived.\n", failed)
	}
	return nil
}

// errIncomplete is a plan given to policies in part.
var errIncomplete = errors.New("The plan was too large to give this policy in full (changes or outputs were left out), so it fails closed")

// evalComplete evaluates a policy only on a complete plan.
func evalComplete(ctx context.Context, complete bool, name, src string, input any) ([]string, []string, error) {
	if !complete {
		return nil, nil, errIncomplete
	}
	return evalRego(ctx, name, src, input)
}

// verdict is a policy's outcome: fail (or warn for an advisory policy)
// when its deny rules say so, warn when its warn rules do, error when it
// could not run (which blocks like a failure when enforced), else pass.
func verdict(deny, warn []string, err error, enforced bool) (string, []string) {
	switch {
	case err != nil:
		return "error", []string{err.Error()}
	case len(deny) > 0 && enforced:
		return "fail", deny
	case len(deny) > 0 || len(warn) > 0:
		return "warn", append(deny, warn...)
	}
	return "pass", []string{}
}

// beforeRecord keeps a plan's cost estimate, checks its policies and, for
// a drift check, records what drifted. Policy results that cannot be kept
// fail the run, so a plan is never applied without them.
func (m *Module) beforeRecord(ctx context.Context, l loaded, d Diff, cost *CostEstimate, sourceFile string, scans []PolicyResult, out io.Writer) error {
	if cost != nil {
		if b, err := json.Marshal(cost); err == nil {
			_, _ = m.DB.Exec(ctx, `UPDATE iac_runs SET cost=$2 WHERE id=$1`, l.Run.ID, string(b))
			fmt.Fprintf(out, "Estimated monthly cost: %s %s (change %s).\n", cost.Monthly, cost.Currency, cost.Diff)
		}
	}
	repo, err := repoPolicies(sourceFile, l.Project.Path)
	if err = m.checkPolicies(ctx, l, d, cost, repo, err, scans, out); errors.Is(err, errTooManyPolicies) {
		return err
	} else if err != nil {
		return errors.New("The plan's policy results could not be kept")
	}
	if driftRun(l) {
		if err := m.recordDrift(ctx, l, d); err != nil {
			fmt.Fprintf(out, "Could not record drift: %s\n", clip(err.Error(), 200))
		}
	}
	return nil
}

// policyResults reads a run's policy verdicts, with the waivers that
// cover failures of administrators' policies now.
func (m *Module) policyResults(ctx context.Context, runID, envID string) ([]PolicyResult, error) {
	rows, err := m.DB.Query(ctx, `SELECT r.policy_id,r.policy_name,r.source,r.outcome,r.enforced,r.messages,COALESCE(w.id::text,''),w.expires_at
 FROM iac_policy_results r LEFT JOIN LATERAL (SELECT id,expires_at FROM iac_policy_waivers w WHERE r.source='admin' AND w.policy_id::text=r.policy_id
  AND w.environment_id::text=$2 AND w.revoked_at IS NULL AND w.expires_at>now() ORDER BY w.expires_at DESC LIMIT 1) w ON true
 WHERE r.run_id::text=$1 AND r.tenant_id=$3 ORDER BY r.id LIMIT 200`, runID, envID, tenantArg(ctx))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PolicyResult{}
	for rows.Next() {
		var r PolicyResult
		var until *time.Time
		if err := rows.Scan(&r.PolicyID, &r.Name, &r.Source, &r.Outcome, &r.Enforced, &r.Messages, &r.WaiverID, &until); err != nil {
			return nil, err
		}
		if r.Messages == nil {
			r.Messages = []string{}
		}
		if r.WaiverID != "" && (r.Outcome == "fail" || r.Outcome == "error") {
			r.Outcome, r.WaivedUntil = "waived", until
		} else {
			r.WaiverID = ""
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// policyBlock says why a plan may not be applied because of its policies:
// a failing (or erroring) enforced policy that no waiver covers now.
func (m *Module) policyBlock(ctx context.Context, planID, envID string) error {
	results, err := m.policyResults(ctx, planID, envID)
	if err != nil {
		return errors.New("The plan's policy results could not be read, so nothing is applied")
	}
	var names []string
	for _, r := range results {
		if r.Enforced && (r.Outcome == "fail" || r.Outcome == "error") {
			names = append(names, r.Name)
		}
	}
	if len(names) == 0 {
		return nil
	}
	return fmt.Errorf("Policies fail for this plan: %s. Change the configuration and plan again, or have an administrator waive a failing policy of theirs for this environment",
		strings.Join(names[:min(5, len(names))], ", "))
}

// HTTP: administrators keep policies and waivers; people who read IaC see
// them.

func (m *Module) listPolicies(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT `+policyColumns+` FROM iac_policies p WHERE p.tenant_id=$1 ORDER BY lower(p.name) LIMIT 500`, tenantArg(r.Context()))
	if err != nil {
		platform.Error(w, 500, "Could not load policies")
		return
	}
	list, err := scanPolicies(rows)
	if err != nil {
		platform.Error(w, 500, "Could not load policies")
		return
	}
	for i := range list {
		list[i].EnvironmentNames = m.environmentNames(r.Context(), list[i].Environments)
	}
	platform.JSON(w, 200, list)
}

func (in *PolicyInput) check() error {
	var ok bool
	if in.Name, ok = cleanText(in.Name, 100, false); !ok || in.Name == "" {
		return errors.New("Give the policy a name of up to 100 characters")
	}
	if in.Description, ok = cleanText(in.Description, 500, false); !ok {
		return errors.New("Keep the description to 500 characters")
	}
	if in.Enforcement != "deny" && in.Enforcement != "warn" {
		return errors.New("Enforcement is deny or warn")
	}
	if len(in.Environments) > 20 {
		return errors.New("Choose at most 20 environments")
	}
	seen := map[string]bool{}
	ids := []string{}
	for _, id := range in.Environments {
		id = strings.ToLower(strings.TrimSpace(id))
		if !uuidPattern.MatchString(id) {
			return errors.New("Choose environments from the list")
		}
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	in.Environments = ids
	return checkRego("policy.rego", in.Rego)
}

// environmentNames names the environments of ids that the caller may see,
// as project / environment; hidden ones are left out.
func (m *Module) environmentNames(ctx context.Context, ids []string) []string {
	out := []string{}
	if len(ids) == 0 {
		return out
	}
	filter, fargs := m.visibleFilter(ctx, 3)
	rows, err := m.DB.Query(ctx, `SELECT p.name || ' / ' || e.name FROM iac_environments e JOIN iac_projects p ON p.id=e.project_id
 WHERE e.tenant_id=$1 AND e.id::text=ANY($2)`+filter+` ORDER BY 1`, append([]any{tenantArg(ctx), ids}, fargs...)...)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var n string
		if rows.Scan(&n) == nil {
			out = append(out, n)
		}
	}
	return out
}

// savePolicy creates (POST /api/iac/policies) or changes
// (PUT /api/iac/policies/{id}) a policy. Administrators only.
func (m *Module) savePolicy(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	if !jobs.InstanceAdmin(ctx) {
		platform.Error(w, 403, "Only an administrator keeps IaC policies")
		return
	}
	if _, ai := platform.AIPrincipalFrom(ctx); ai {
		platform.Error(w, 403, "AI clients cannot change policies")
		return
	}
	var in PolicyInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := in.check(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	u := caller(ctx)
	id := r.PathValue("id")
	var before any
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 503, "Policies unavailable")
		return
	}
	defer tx.Rollback(ctx)
	// One save at a time per tenant: the count of enabled policies holds.
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('wmi.iac.policies:' || $1))`, itoa(int(tenantArg(ctx)))); err != nil {
		platform.Error(w, 503, "Policies unavailable")
		return
	}
	var known int
	if err = tx.QueryRow(ctx, `SELECT count(*) FROM iac_environments WHERE tenant_id=$1 AND id::text=ANY($2)`, tenantArg(ctx), in.Environments).Scan(&known); err != nil || known != len(in.Environments) {
		platform.Error(w, 400, "Choose environments from the list")
		return
	}
	if in.Enabled {
		var enabled int
		if err = tx.QueryRow(ctx, `SELECT count(*) FROM iac_policies WHERE tenant_id=$1 AND enabled AND id::text<>$2`, tenantArg(ctx), id).Scan(&enabled); err != nil {
			platform.Error(w, 503, "Policies unavailable")
			return
		}
		if enabled >= maxPolicies {
			platform.Error(w, 400, fmt.Sprintf("At most %d policies are enabled; turn one off first", maxPolicies))
			return
		}
	}
	scoped := len(in.Environments) > 0
	if id == "" {
		id = platform.ID()
		_, err = tx.Exec(ctx, `INSERT INTO iac_policies(id,name,description,rego,enforcement,environment_ids,scoped,enabled,updated_by,tenant_id) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
			id, in.Name, in.Description, in.Rego, in.Enforcement, in.Environments, scoped, in.Enabled, u.Username, tenantArg(ctx))
	} else {
		if !uuidPattern.MatchString(id) {
			platform.Error(w, 404, "Policy not found")
			return
		}
		old, lerr := getPolicy(ctx, tx, id)
		if lerr != nil {
			platform.Error(w, 404, "Policy not found")
			return
		}
		before = old
		tag, uerr := tx.Exec(ctx, `UPDATE iac_policies SET name=$3,description=$4,rego=$5,enforcement=$6,environment_ids=$7,scoped=$11,enabled=$8,updated_by=$9,updated_at=now(),version=version+1
 WHERE id::text=$1 AND version=$2 AND tenant_id=$10`, id, in.Version, in.Name, in.Description, in.Rego, in.Enforcement, in.Environments, in.Enabled, u.Username, tenantArg(ctx), scoped)
		err = uerr
		if err == nil && tag.RowsAffected() == 0 {
			platform.Error(w, 409, "The policy changed since you opened it; reload it and try again")
			return
		}
	}
	if err != nil {
		platform.Error(w, conflictOr(err, 500), conflictMessage(err, "A policy with this name exists", "Could not save the policy"))
		return
	}
	action := "iac.policy.create"
	if before != nil {
		action = "iac.policy.update"
	}
	if err = platform.AuditTx(ctx, tx, r, action, "iac-policy:"+id, "success", before, in); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the policy")
		return
	}
	code := 200
	if before == nil {
		code = 201
	}
	saved, err := getPolicy(ctx, m.DB, id)
	if err != nil {
		platform.JSON(w, code, map[string]string{"id": id})
		return
	}
	saved.EnvironmentNames = m.environmentNames(ctx, saved.Environments)
	platform.JSON(w, code, saved)
}

// getPolicy reads one policy of the caller's tenant.
func getPolicy(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, id string) (Policy, error) {
	var p Policy
	err := q.QueryRow(ctx, `SELECT `+policyColumns+` FROM iac_policies p WHERE p.id::text=$1 AND p.tenant_id=$2`, id, tenantArg(ctx)).
		Scan(&p.ID, &p.Name, &p.Description, &p.Rego, &p.Enforcement, &p.Environments, &p.Enabled, &p.UpdatedBy, &p.UpdatedAt, &p.Version)
	if p.Environments == nil {
		p.Environments = []string{}
	}
	p.EnvironmentNames = []string{}
	return p, err
}

// runDiff reads a run's masked diff.
func (m *Module) runDiff(ctx context.Context, run Run) (Diff, error) {
	var d Diff
	var sealed string
	if err := m.DB.QueryRow(ctx, `SELECT diff FROM iac_runs WHERE id=$1`, run.ID).Scan(&sealed); err != nil || sealed == "" {
		return d, err
	}
	plain, _, err := m.Vault.OpenFor("iac.diff", run.ID, sealed)
	if err != nil {
		return d, err
	}
	err = json.Unmarshal([]byte(plain), &d)
	return d, err
}

func (m *Module) removePolicy(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	if !jobs.InstanceAdmin(ctx) {
		platform.Error(w, 403, "Only an administrator keeps IaC policies")
		return
	}
	if _, ai := platform.AIPrincipalFrom(ctx); ai {
		platform.Error(w, 403, "AI clients cannot change policies")
		return
	}
	id := r.PathValue("id")
	if !uuidPattern.MatchString(id) {
		platform.Error(w, 404, "Policy not found")
		return
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 503, "Policies unavailable")
		return
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `DELETE FROM iac_policies WHERE id::text=$1 AND tenant_id=$2`, id, tenantArg(ctx))
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Policy not found")
		return
	}
	if err = platform.AuditTx(ctx, tx, r, "iac.policy.delete", "iac-policy:"+id, "success", nil, nil); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not remove the policy")
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// Try Policy: at most tryPerMinute evaluations per person a minute.
const tryPerMinute = 10

var tries = struct {
	sync.Mutex
	at map[string][]time.Time
}{at: map[string][]time.Time{}}

// tryAllowed counts one Try Policy for a person, or refuses it.
func tryAllowed(userID string, now time.Time) bool {
	tries.Lock()
	defer tries.Unlock()
	keep := tries.at[userID][:0]
	for _, t := range tries.at[userID] {
		if now.Sub(t) < time.Minute {
			keep = append(keep, t)
		}
	}
	if len(keep) >= tryPerMinute {
		tries.at[userID] = keep
		return false
	}
	tries.at[userID] = append(keep, now)
	if len(tries.at) > 10000 {
		// Forget people who have not tried for a minute.
		for id, list := range tries.at {
			if len(list) == 0 || now.Sub(list[len(list)-1]) >= time.Minute {
				delete(tries.at, id)
			}
		}
	}
	return true
}

// testPolicy evaluates a policy draft on a run's masked changes
// (POST /api/iac/policies/test), so administrators see what it says.
// Administrators only, never AI clients, and rate limited per person.
func (m *Module) testPolicy(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	if !jobs.InstanceAdmin(ctx) {
		platform.Error(w, 403, "Only an administrator tries IaC policies")
		return
	}
	if _, ai := platform.AIPrincipalFrom(ctx); ai {
		platform.Error(w, 403, "AI clients cannot try policies")
		return
	}
	if !tryAllowed(caller(ctx).ID, time.Now()) {
		platform.Error(w, 429, fmt.Sprintf("Try a policy at most %d times a minute", tryPerMinute))
		return
	}
	var in struct {
		Rego  string `json:"rego"`
		RunID string `json:"runId"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	run, err := m.visibleRun(ctx, in.RunID)
	if err != nil {
		platform.Error(w, 404, "Run not found")
		return
	}
	l, err := m.load(ctx, run.ID)
	if err != nil {
		platform.Error(w, 404, "Run not found")
		return
	}
	d, _ := m.runDiff(ctx, run)
	input, _ := policyInput(l, d, run.Cost)
	deny, warn, err := evalRego(ctx, "draft.rego", in.Rego, input)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if deny == nil {
		deny = []string{}
	}
	if warn == nil {
		warn = []string{}
	}
	platform.JSON(w, 200, map[string]any{"deny": deny, "warn": warn})
}

func (m *Module) listWaivers(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	rows, err := m.DB.Query(ctx, `SELECT w.id::text,w.policy_id::text,p.name,w.environment_id::text,e.name,pr.name,w.reason,w.expires_at,w.created_by,w.created_at,w.revoked_at
 FROM iac_policy_waivers w JOIN iac_policies p ON p.id=w.policy_id JOIN iac_environments e ON e.id=w.environment_id JOIN iac_projects pr ON pr.id=e.project_id
 WHERE w.tenant_id=$1 ORDER BY w.created_at DESC LIMIT 200`, tenantArg(ctx))
	if err != nil {
		platform.Error(w, 500, "Could not load waivers")
		return
	}
	defer rows.Close()
	out := []Waiver{}
	for rows.Next() {
		var x Waiver
		if rows.Scan(&x.ID, &x.PolicyID, &x.Policy, &x.EnvironmentID, &x.Environment, &x.Project, &x.Reason, &x.ExpiresAt, &x.CreatedBy, &x.CreatedAt, &x.RevokedAt) == nil {
			if _, err := m.project(ctx, projectOfEnvironment(ctx, m, x.EnvironmentID)); err == nil {
				out = append(out, x)
			}
		}
	}
	platform.JSON(w, 200, out)
}

func projectOfEnvironment(ctx context.Context, m *Module, envID string) string {
	var id string
	_ = m.DB.QueryRow(ctx, `SELECT project_id::text FROM iac_environments WHERE id::text=$1`, envID).Scan(&id)
	return id
}

// createWaiver lets a failing administrator policy pass in one environment
// until a date at most 90 days ahead (POST /api/iac/waivers). Audited.
func (m *Module) createWaiver(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	if !jobs.InstanceAdmin(ctx) {
		platform.Error(w, 403, "Only an administrator waives IaC policies")
		return
	}
	if _, ai := platform.AIPrincipalFrom(ctx); ai {
		platform.Error(w, 403, "AI clients cannot waive policies")
		return
	}
	var in WaiverInput
	if !platform.Decode(w, r, &in) {
		return
	}
	var ok bool
	if in.Reason, ok = cleanText(in.Reason, 500, false); !ok || len(in.Reason) < 5 {
		return400(w, "Give the reason for the waiver (5 to 500 characters)")
		return
	}
	now := m.scheduleNow()
	if !in.ExpiresAt.After(now) || in.ExpiresAt.After(now.Add(maxWaiverDays*24*time.Hour)) {
		return400(w, fmt.Sprintf("A waiver ends within %d days", maxWaiverDays))
		return
	}
	var exists bool
	if !uuidPattern.MatchString(in.PolicyID) || m.DB.QueryRow(ctx, `SELECT true FROM iac_policies WHERE id::text=$1 AND tenant_id=$2`, in.PolicyID, tenantArg(ctx)).Scan(&exists) != nil {
		return400(w, "Choose a policy")
		return
	}
	if _, _, err := m.environment(ctx, in.EnvironmentID); err != nil {
		return400(w, "Choose an environment")
		return
	}
	u := caller(ctx)
	id := platform.ID()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 503, "Waivers unavailable")
		return
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `INSERT INTO iac_policy_waivers(id,policy_id,environment_id,reason,expires_at,created_by,created_by_id,tenant_id) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`,
		id, in.PolicyID, in.EnvironmentID, in.Reason, in.ExpiresAt, u.Username, u.ID, tenantArg(ctx)); err != nil {
		platform.Error(w, 500, "Could not save the waiver")
		return
	}
	if err = platform.AuditTx(ctx, tx, r, "iac.policy.waive", "iac-waiver:"+id, "success", nil, in); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the waiver")
		return
	}
	platform.JSON(w, 201, map[string]string{"id": id})
}

func return400(w http.ResponseWriter, msg string) { platform.Error(w, 400, msg) }

// revokeWaiver ends a waiver now (POST /api/iac/waivers/{id}/revoke).
func (m *Module) revokeWaiver(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	if !jobs.InstanceAdmin(ctx) {
		platform.Error(w, 403, "Only an administrator revokes waivers")
		return
	}
	if _, ai := platform.AIPrincipalFrom(ctx); ai {
		platform.Error(w, 403, "AI clients cannot revoke waivers")
		return
	}
	id := r.PathValue("id")
	if !uuidPattern.MatchString(id) {
		platform.Error(w, 404, "Waiver not found")
		return
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 503, "Waivers unavailable")
		return
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `UPDATE iac_policy_waivers SET revoked_at=now(),revoked_by=$2 WHERE id::text=$1 AND revoked_at IS NULL AND tenant_id=$3`, id, caller(ctx).Username, tenantArg(ctx))
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Waiver not found")
		return
	}
	if err = platform.AuditTx(ctx, tx, r, "iac.policy.waiver_revoke", "iac-waiver:"+id, "success", nil, nil); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not revoke the waiver")
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// runPolicies lists a plan's policy verdicts, with the waivers that cover
// them now (GET /api/iac/runs/{id}/policies).
func (m *Module) runPolicies(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	run, err := m.visibleRun(ctx, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Run not found")
		return
	}
	id := run.ID
	if run.Kind == "apply" && run.PlanRunID != "" {
		id = run.PlanRunID
	}
	out, err := m.policyResults(ctx, id, run.EnvironmentID)
	if err != nil {
		platform.Error(w, 500, "Could not load the policy results")
		return
	}
	platform.JSON(w, 200, out)
}
