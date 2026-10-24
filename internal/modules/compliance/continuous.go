package compliance

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

// inputItem is one subject input with its asset and environment.
type inputItem struct {
	asset AssetInfo
	input map[string]any
	env   map[string]any
}

func yamlUnmarshal(s string, v any) error { return yaml.Unmarshal([]byte(s), v) }

// envVar is the env variable of an expression.
func (m *Module) envVar(ctx context.Context, envID string) map[string]any {
	out := map[string]any{"id": envID, "name": "", "tags": []any{}, "groups": []any{}}
	if envID == "" {
		return out
	}
	var name string
	var tags []string
	if m.DB.QueryRow(ctx, `SELECT name,tags FROM environments WHERE id::text=$1`, envID).Scan(&name, &tags) == nil {
		out["name"] = name
		out["tags"] = integers(tags)
	}
	if m.Fleets != nil {
		if groups, err := m.Fleets.GroupsOf(ctx, envID); err == nil {
			out["groups"] = integers(groups)
		}
	}
	return out
}

// storedFacts reads kept facts whose asset key starts with prefix.
func (m *Module) storedFacts(ctx context.Context, prefix string) (map[string]map[string]any, error) {
	rows, err := m.DB.Query(ctx, `SELECT asset,facts FROM compliance_facts WHERE asset LIKE $1`, likeEscape(prefix)+"%")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]map[string]any{}
	for rows.Next() {
		var key string
		var raw []byte
		if err = rows.Scan(&key, &raw); err != nil {
			return nil, err
		}
		var v map[string]any
		if json.Unmarshal(raw, &v) == nil {
			out[key] = integers(v).(map[string]any)
		}
	}
	return out, rows.Err()
}

// inputsFor builds every continuous input of a subject.
func (m *Module) inputsFor(ctx context.Context, subject string) ([]inputItem, error) {
	out := []inputItem{}
	envs := map[string]map[string]any{}
	envOf := func(id string) map[string]any {
		if e, ok := envs[id]; ok {
			return e
		}
		e := m.envVar(ctx, id)
		envs[id] = e
		return e
	}
	switch subject {
	case "compose":
		if m.Stacks == nil {
			return out, nil
		}
		stacks, err := m.Stacks.Saved(ctx)
		if err != nil {
			return nil, err
		}
		for _, s := range stacks {
			in, err := ComposeInput(s.Name, s.Definition)
			if err != nil {
				continue
			}
			a := m.describe(ctx, StackKey(s.ID))
			a.Environment = s.Environment
			out = append(out, inputItem{asset: a, input: in, env: envOf(s.Environment)})
		}
	case "container", "image":
		facts, err := m.storedFacts(ctx, "container:")
		if err != nil {
			return nil, err
		}
		for key, c := range facts {
			a := m.describe(ctx, key)
			var in map[string]any
			if subject == "container" {
				in = ContainerInput(c)
			} else {
				image, _ := c["image"].(string)
				var vulns map[string]any
				if m.ImageVulns != nil {
					vulns, _ = m.ImageVulns(ctx, a.Environment, image)
				}
				in = ImageInput(image, vulns)
			}
			out = append(out, inputItem{asset: a, input: in, env: envOf(a.Environment)})
		}
	case "server", "endpoint":
		prefix := "server:"
		if subject == "endpoint" {
			prefix = "endpoint:"
		}
		facts, err := m.storedFacts(ctx, prefix)
		if err != nil {
			return nil, err
		}
		for key, f := range facts {
			a := m.describe(ctx, key)
			in := map[string]any{}
			if subject == "endpoint" {
				if tls, ok := f["tls"].(map[string]any); ok {
					in = tls
				}
				host, port, _ := strings.Cut(strings.TrimPrefix(key, "endpoint:"), ":")
				in["host"], in["port"] = host, port
			} else {
				for k, v := range f {
					in[k] = v
				}
			}
			in["subject"] = subject
			out = append(out, inputItem{asset: a, input: in, env: envOf(a.Environment)})
		}
	case "manifest":
		if m.Cluster == nil {
			return out, nil
		}
		servers, err := m.servers(ctx)
		if err != nil {
			return nil, err
		}
		for _, s := range servers {
			if s.Kind != "kubernetes" {
				continue
			}
			objects, err := m.Cluster.Objects(ctx, s.ID)
			if err != nil {
				continue
			}
			for _, o := range objects {
				in := ManifestInput(o)
				ns, _ := in["namespace"].(string)
				kind, _ := in["kind"].(string)
				name, _ := in["name"].(string)
				a := m.describe(ctx, WorkloadKey(s.ID, ns, kind, name))
				a.Environment, a.Tags = s.ID, append(a.Tags, s.Tags...)
				out = append(out, inputItem{asset: a, input: in, env: envOf(s.ID)})
			}
		}
	case "asset":
		keys := []string{}
		for _, kind := range []string{"server", "k8s-cluster"} {
			list, err := m.assetsOfKind(ctx, kind)
			if err != nil {
				return nil, err
			}
			keys = append(keys, list...)
		}
		if m.Stacks != nil {
			if stacks, err := m.Stacks.Saved(ctx); err == nil {
				for _, s := range stacks {
					keys = append(keys, StackKey(s.ID))
				}
			}
		}
		for _, key := range keys {
			a := m.describe(ctx, key)
			in := plain(a).(map[string]any)
			in["subject"] = "asset"
			in["tags"] = integers(a.Tags)
			backup, stateless := "unknown", false
			if m.Backups != nil {
				kind, id := "server", a.Environment
				if a.Kind == "stack" {
					kind, id = "stack", strings.TrimPrefix(key, "stack:")
				}
				if b, err := m.Backups(ctx, a.Environment, kind, id); err == nil {
					backup = b
					stateless = b == "stateless"
				}
			}
			in["backup"], in["stateless"] = backup, stateless
			in["vulnerabilities"] = map[string]any{}
			if m.AssetVulns != nil {
				if v, err := m.AssetVulns(ctx, a.Environment); err == nil {
					in["vulnerabilities"] = v
				}
			}
			out = append(out, inputItem{asset: a, input: in, env: envOf(a.Environment)})
		}
	}
	return out, nil
}

// evaluateContinuous evaluates the enabled continuous policies of some
// subjects over every input that keep selects, recording results per asset
// (one scan per asset and subject) and findings.
func (m *Module) evaluateContinuous(ctx context.Context, subjects []string, keep func(AssetInfo) bool, jobID string, out io.Writer) error {
	policies, err := m.loadPolicies(ctx, true)
	if err != nil {
		return err
	}
	for _, subject := range subjects {
		applicable := []Policy{}
		for _, p := range policies {
			if p.Continuous && slices.Contains(p.Subjects, subject) && p.Workspace == "" {
				applicable = append(applicable, p)
			}
		}
		items, err := m.inputsFor(ctx, subject)
		if err != nil {
			return err
		}
		evaluated := 0
		for _, item := range items {
			if keep != nil && !keep(item.asset) {
				continue
			}
			results := []Result{}
			for _, p := range applicable {
				if !p.Selector.matches(item.asset) {
					results = append(results, Result{Check: p.checkID(), Title: p.Name, Severity: p.Severity, Status: "na"})
					continue
				}
				results = append(results, m.evaluatePolicy(ctx, p, item))
			}
			if len(results) == 0 {
				continue
			}
			b := Benchmark{ID: "policies:" + subject, Name: "Policies (" + subject + ")", Source: "policy"}
			if _, err := m.storeScan(ctx, "", jobID, b, item.asset, "cel", "", digestOf(item.input), nil, results, nil); err != nil {
				return err
			}
			evaluated++
		}
		if out != nil && len(applicable) > 0 {
			fmt.Fprintf(out, "Evaluated %d %s policies on %d assets.\n", len(applicable), subject, evaluated)
		}
	}
	return nil
}

// evaluatePolicy runs one policy on one input.
func (m *Module) evaluatePolicy(ctx context.Context, p Policy, item inputItem) Result {
	r := Result{Check: p.checkID(), Title: p.Name, Severity: p.Severity}
	vars := Vars{Input: item.input, Params: p.Params, Env: item.env, Asset: item.asset, Now: m.now()}
	ok, err := m.EvalBool(ctx, p.Expr, vars)
	switch {
	case err != nil:
		r.Status, r.Evidence = "error", map[string]any{"error": err.Error(), "policyVersion": p.Version}
	case ok:
		r.Status = "pass"
	default:
		r.Status = "fail"
		r.Evidence = capEvidence(map[string]any{"message": m.EvalString(ctx, p.Message, vars), "policyVersion": p.Version})
	}
	return r
}

// queueEvaluation evaluates a saved policy on the inventory.
func (m *Module) queueEvaluation(ctx context.Context, u platform.User, p Policy) {
	if !p.Continuous || !p.Enabled {
		return
	}
	_, _ = m.enqueue(ctx, u, "compliance.evaluate", "compliance-evaluate", "Evaluate compliance policies", struct{ Subjects []string }{p.Subjects})
}

// executeEvaluate is the compliance.evaluate job.
func (m *Module) executeEvaluate(ctx context.Context, raw json.RawMessage, out io.Writer) error {
	var in struct{ Subjects []string }
	_ = json.Unmarshal(raw, &in)
	if len(in.Subjects) == 0 {
		in.Subjects = []string{"compose", "container", "image", "manifest", "server", "endpoint", "asset"}
	}
	return m.evaluateContinuous(ctx, in.Subjects, nil, jobs.Current(ctx), out)
}
