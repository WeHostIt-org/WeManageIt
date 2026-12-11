package compliance

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

// Result is one check evaluated on one asset.
type Result struct {
	Check    string `json:"checkId"`
	Title    string `json:"title,omitempty"`
	Severity string `json:"severity,omitempty"`
	Status   string `json:"status"`
	Evidence any    `json:"evidence,omitempty"`
	// Key distinguishes several findings of one check on one asset (a
	// port, a drift item); empty for ordinary checks.
	Key string `json:"key,omitempty"`
}

// maxEvidence caps one result's evidence (design §11.3).
const maxEvidence = 8 << 10

// capEvidence redacts and caps evidence.
func capEvidence(v any) any {
	v = redactValue(v)
	b, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	if len(b) <= maxEvidence {
		return v
	}
	return map[string]any{"truncated": true, "excerpt": string(b[:maxEvidence-256])}
}

// evaluateCheck runs one built-in check over facts.
func (m *Module) evaluateCheck(ctx context.Context, ch Check, facts map[string]any, errs map[string]string, params map[string]any, asset AssetInfo) Result {
	r := Result{Check: ch.ID, Title: ch.Title, Severity: ch.Severity}
	for _, f := range ch.Facts {
		if msg, failed := errs[f]; failed {
			if msg == "unknown fact family" {
				// An agent from before the family existed.
				r.Status, r.Evidence = "error", map[string]any{"error": "The agent is too old to collect " + f + "; upgrade it"}
				return r
			}
			r.Status, r.Evidence = "error", map[string]any{"error": "Could not collect " + f + ": " + msg}
			return r
		}
	}
	var view any = facts
	if ch.Source == "plugin" {
		// A plugin check reads its family's value as facts (all of its
		// families by name when it reads several); none means no
		// connection of the plugin knows the asset.
		v, ok := pluginView(ch.Facts, facts)
		if !ok {
			r.Status = "na"
			return r
		}
		view = v
	}
	vars := Vars{Facts: view, Params: params, Asset: asset, Now: m.now()}
	if ch.Applies != "" {
		ok, err := m.EvalBool(ctx, ch.Applies, vars)
		if err != nil {
			// A fact family the agent did not send makes the check not
			// applicable rather than an error, unless the agent reported
			// an error for it (handled above).
			if missingFacts(ch.Facts, facts) {
				r.Status = "na"
				return r
			}
			r.Status, r.Evidence = "error", map[string]any{"error": err.Error()}
			return r
		}
		if !ok {
			r.Status = "na"
			return r
		}
	}
	ok, err := m.EvalBool(ctx, ch.Expr, vars)
	if err != nil {
		if missingFacts(ch.Facts, facts) {
			r.Status, r.Evidence = "error", map[string]any{"error": "The agent is too old to collect " + strings.Join(ch.Facts, ", ") + "; upgrade it"}
			return r
		}
		r.Status, r.Evidence = "error", map[string]any{"error": err.Error()}
		return r
	}
	r.Status = "pass"
	if !ok {
		r.Status = "fail"
	}
	if ch.Evidence != "" {
		if ev, err := m.EvalValue(ctx, ch.Evidence, vars); err == nil {
			r.Evidence = capEvidence(ev)
		}
	}
	return r
}

func missingFacts(need []string, facts map[string]any) bool {
	for _, f := range need {
		if _, ok := facts[f]; !ok {
			return true
		}
	}
	return false
}

// runBenchmark evaluates a benchmark's checks over facts.
func (m *Module) runBenchmark(ctx context.Context, b Benchmark, facts map[string]any, errs map[string]string, params map[string]any, asset AssetInfo) []Result {
	merged := map[string]any{}
	for k, v := range b.Params {
		merged[k] = v
	}
	for k, v := range params {
		merged[k] = v
	}
	out := []Result{}
	for _, id := range b.Checks {
		ch, ok := lookupCheck(id)
		if !ok {
			continue
		}
		out = append(out, m.evaluateCheck(ctx, ch, facts, errs, merged, asset))
	}
	return out
}

// benchmark reads a benchmark (built-in or stored).
func (m *Module) benchmark(ctx context.Context, id string) (Benchmark, error) {
	var b Benchmark
	var params []byte
	err := m.DB.QueryRow(ctx, `SELECT id,name,asset_kind,source,origin,checks,params FROM compliance_benchmarks WHERE id=$1`, id).Scan(&b.ID, &b.Name, &b.Asset, &b.Source, &b.Origin, &b.Checks, &params)
	if err != nil {
		return b, fmt.Errorf("unknown benchmark %s", id)
	}
	b.Params = map[string]any{}
	_ = json.Unmarshal(params, &b.Params)
	return b, nil
}
