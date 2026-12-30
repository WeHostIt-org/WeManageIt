package flows

import (
	"context"
	"errors"
	"fmt"
	"time"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/modules/credentials"
	"wemanageit/internal/modules/flows/llm"
	"wemanageit/internal/modules/live"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// AI usage (docs/FLOWS-AI.md): every model call of an AI node is counted
// for its workspace, provider and model by month, in tokens and in
// micro-dollars where the model has a price. Each workspace may have a
// monthly spending cap and token budget per provider: instance
// administrators set one, and the workspace's Admins may set a lower one.
// A call is refused once either is used up; Alerters hear at 80% and at
// 100%.

const schemaAI = `
CREATE TABLE IF NOT EXISTS ai_usage (
 workspace_id uuid NOT NULL, provider text NOT NULL, model text NOT NULL, flow_id text NOT NULL DEFAULT '', month date NOT NULL,
 calls bigint NOT NULL DEFAULT 0, unpriced_calls bigint NOT NULL DEFAULT 0,
 input_tokens bigint NOT NULL DEFAULT 0, output_tokens bigint NOT NULL DEFAULT 0,
 cache_read_tokens bigint NOT NULL DEFAULT 0, cache_write_tokens bigint NOT NULL DEFAULT 0,
 cost_micros bigint NOT NULL DEFAULT 0, updated_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(workspace_id, provider, model, flow_id, month)
);
CREATE TABLE IF NOT EXISTS ai_limits (
 workspace_id uuid NOT NULL, provider text NOT NULL, scope text NOT NULL CHECK(scope IN ('instance','workspace')),
 monthly_micros bigint CHECK(monthly_micros >= 0), monthly_tokens bigint CHECK(monthly_tokens >= 0),
 updated_at timestamptz NOT NULL DEFAULT now(), updated_by text NOT NULL DEFAULT '',
 PRIMARY KEY(workspace_id, provider, scope)
);
CREATE TABLE IF NOT EXISTS ai_prices (
 model text PRIMARY KEY, input double precision NOT NULL, output double precision NOT NULL,
 cache_read double precision NOT NULL DEFAULT 0, cache_write double precision NOT NULL DEFAULT 0,
 updated_at timestamptz NOT NULL DEFAULT now(), updated_by text NOT NULL DEFAULT '', archived_at timestamptz
);
CREATE TABLE IF NOT EXISTS ai_usage_alerts (
 workspace_id uuid NOT NULL, provider text NOT NULL, month date NOT NULL, level integer NOT NULL,
 PRIMARY KEY(workspace_id, provider, month, level)
);
CREATE TABLE IF NOT EXISTS flow_ai_messages (
 id bigserial PRIMARY KEY, flow_id uuid NOT NULL, node_id text NOT NULL, session_id text NOT NULL,
 job_id uuid, content text NOT NULL, created_at timestamptz NOT NULL DEFAULT now(), archived_at timestamptz
);
CREATE INDEX IF NOT EXISTS flow_ai_messages_session ON flow_ai_messages(flow_id, node_id, session_id, id) WHERE archived_at IS NULL;
CREATE TABLE IF NOT EXISTS flow_agent_state (
 job_id uuid NOT NULL REFERENCES jobs(id) ON DELETE CASCADE, path text NOT NULL, state text NOT NULL,
 updated_at timestamptz NOT NULL DEFAULT now(), PRIMARY KEY(job_id, path)
);
`

// AIGate is the Artificial Intelligence workspace's policy (docs/AI.md):
// every model call of a Flow, a RAG node, an evaluation or the Flow
// builder asks it first, and is counted against the person it is made for.
// Without one (a Core built without the AI module) calls go as before.
type AIGate interface {
	// Allow decides a call by userID to provider at endpoint with model,
	// through a workspace Credential. Its error names the policy that
	// refused; privateOnly says the call was allowed as a local one and
	// must dial private addresses only.
	Allow(ctx context.Context, userID, provider, endpoint, model string) (privateOnly bool, err error)
	// Charge refuses a call once the person used up a limit; priced says
	// the model has a price. release ends the call's hold on the person's
	// limits, after its use is recorded.
	Charge(ctx context.Context, userID, provider string, priced bool) (release func(), err error)
	// Record counts a call against the person, never its content.
	Record(ctx context.Context, userID, provider, model string, u llm.Usage, micros int64, priced bool)
}

// aiAllowed asks the AI policy whether a call may go, before every attempt
// (retries included). It returns the context to make the call with (local
// calls stay on the private network) and the release of the person's
// limits, to call once the attempt's use is recorded.
func (m *Module) aiAllowed(ctx context.Context, userID, provider, endpoint, model string) (context.Context, func(), error) {
	none := func() {}
	if m.AIGate == nil {
		return ctx, none, nil
	}
	privateOnly, err := m.AIGate.Allow(ctx, userID, provider, endpoint, model)
	if err != nil {
		return ctx, none, err
	}
	if privateOnly {
		ctx = credentials.WithPrivateOnly(ctx)
	}
	_, priced := m.price(ctx, provider, model)
	release, err := m.AIGate.Charge(ctx, userID, provider, priced)
	if err != nil {
		return ctx, none, err
	}
	return ctx, release, nil
}

// AILimit is a workspace's monthly limit for a provider: nil is none.
type AILimit struct {
	Provider string `json:"provider"`
	// MonthlyUSD is in dollars; MonthlyTokens counts every token.
	MonthlyUSD    *float64 `json:"monthlyUsd"`
	MonthlyTokens *int64   `json:"monthlyTokens"`
}

// aiSpend is a workspace's use of a provider this month.
type aiSpend struct {
	micros, tokens int64
}

// month is the usage month of t, in UTC.
func month(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC)
}

// effectiveLimit is the lower of the instance's and the workspace's
// limits for a provider.
func (m *Module) effectiveLimit(ctx context.Context, workspace, provider string) (micros, tokens *int64) {
	rows, err := m.DB.Query(ctx, `SELECT monthly_micros,monthly_tokens FROM ai_limits WHERE workspace_id::text=$1 AND provider=$2`, workspace, provider)
	if err != nil {
		return nil, nil
	}
	defer rows.Close()
	for rows.Next() {
		var mi, to *int64
		if rows.Scan(&mi, &to) != nil {
			continue
		}
		if mi != nil && (micros == nil || *mi < *micros) {
			micros = mi
		}
		if to != nil && (tokens == nil || *to < *tokens) {
			tokens = to
		}
	}
	return micros, tokens
}

func (m *Module) spend(ctx context.Context, workspace, provider string, at time.Time) aiSpend {
	var s aiSpend
	_ = m.DB.QueryRow(ctx, `SELECT COALESCE(sum(cost_micros),0),COALESCE(sum(input_tokens+output_tokens+cache_read_tokens+cache_write_tokens),0)
 FROM ai_usage WHERE workspace_id::text=$1 AND provider=$2 AND month=$3`, workspace, provider, month(at)).Scan(&s.micros, &s.tokens)
	return s
}

// errAILimit is a call refused for a used-up limit.
var errAILimit = errors.New("AI usage limit reached")

// checkAILimit refuses a call once the workspace has used up its spending
// cap or token budget for the provider this month.
func (m *Module) checkAILimit(ctx context.Context, workspace, provider string) error {
	if m.DB == nil {
		return nil
	}
	if t := tenant.Of(ctx); t != tenant.Platform && m.TenantTokens != nil {
		if most := m.TenantTokens(ctx, t); most != nil {
			var used int64
			if err := m.DB.QueryRow(tenant.AsPlatform(ctx), `SELECT COALESCE(sum(input_tokens+output_tokens),0) FROM ai_usage WHERE tenant_id=$1 AND month=$2`, int64(t), month(time.Now())).Scan(&used); err != nil {
				return fmt.Errorf("could not check the tenant's AI usage: %w", err)
			}
			if used >= *most {
				return fmt.Errorf("%w: this tenant has used its %d AI tokens for this month", errAILimit, *most)
			}
		}
	}
	micros, tokens := m.effectiveLimit(ctx, workspace, provider)
	if micros == nil && tokens == nil {
		return nil
	}
	s := m.spend(ctx, workspace, provider, time.Now())
	title := providerTitle(provider)
	if micros != nil && s.micros >= *micros {
		return fmt.Errorf("%w: this workspace has spent its $%.2f for %s this month; an administrator can raise the cap in Artificial Intelligence → AI Usage", errAILimit, float64(*micros)/1e6, title)
	}
	if tokens != nil && s.tokens >= *tokens {
		return fmt.Errorf("%w: this workspace has used its %d tokens for %s this month; an administrator can raise the budget in Artificial Intelligence → AI Usage", errAILimit, *tokens, title)
	}
	return nil
}

func providerTitle(name string) string {
	if p, ok := llm.ProviderOf(name); ok {
		return p.Title
	}
	return name
}

// price is a provider's price for a model (llm.PriceOf).
func (m *Module) price(ctx context.Context, provider, model string) (llm.Price, bool) {
	if m.DB == nil {
		return llm.BuiltinPrice(model)
	}
	return llm.PriceOf(ctx, m.DB, provider, model)
}

// recordAIUsage counts a call's usage and alerts at 80% and 100% of the
// workspace's limits. It returns the call's cost in micro-dollars, and
// whether the model has a price.
func (m *Module) recordAIUsage(ctx context.Context, workspace, flowID, provider, model string, u llm.Usage) (int64, bool) {
	p, priced := m.price(ctx, provider, model)
	// A provider that counted no tokens, as image models billed by the
	// picture do, leaves the cost unknown.
	priced = priced && u.Total() > 0
	cost := int64(0)
	if priced {
		cost = p.Cost(u)
	}
	if u.WebSearches > 0 {
		// A provider whose search price is unknown leaves the call without
		// a cost, never with one that is too low.
		search, known := llm.SearchCost(provider, u.WebSearches)
		if priced = priced && known; priced {
			cost += search
		} else {
			cost = 0
		}
	}
	if m.DB == nil {
		return cost, priced
	}
	ctx = context.WithoutCancel(ctx)
	unpriced := 0
	if !priced {
		unpriced = 1
	}
	now := time.Now()
	_, _ = m.DB.Exec(ctx, `INSERT INTO ai_usage(workspace_id,provider,model,flow_id,month,calls,unpriced_calls,input_tokens,output_tokens,cache_read_tokens,cache_write_tokens,cost_micros)
 VALUES($1,$2,$3,$11,$4,1,$5,$6,$7,$8,$9,$10) ON CONFLICT (workspace_id,provider,model,flow_id,month) DO UPDATE SET calls=ai_usage.calls+1,unpriced_calls=ai_usage.unpriced_calls+EXCLUDED.unpriced_calls,
 input_tokens=ai_usage.input_tokens+EXCLUDED.input_tokens,output_tokens=ai_usage.output_tokens+EXCLUDED.output_tokens,cache_read_tokens=ai_usage.cache_read_tokens+EXCLUDED.cache_read_tokens,
 cache_write_tokens=ai_usage.cache_write_tokens+EXCLUDED.cache_write_tokens,cost_micros=ai_usage.cost_micros+EXCLUDED.cost_micros,updated_at=now()`,
		workspace, provider, model, month(now), unpriced, u.Input, u.Output, u.CacheRead, u.CacheWrite, cost, flowID)
	m.alertAIUsage(ctx, workspace, provider, now)
	m.publishUsage(ctx, workspace, now)
	return cost, priced
}

// publishUsage tells open AI Usage pages that a workspace's usage changed,
// at most every 5 seconds per workspace.
func (m *Module) publishUsage(ctx context.Context, workspace string, now time.Time) {
	m.mem.mu.Lock()
	if m.mem.published == nil {
		m.mem.published = map[string]time.Time{}
	}
	due := now.Sub(m.mem.published[workspace]) >= 5*time.Second
	if due {
		m.mem.published[workspace] = now
	}
	m.mem.mu.Unlock()
	if due {
		_ = live.Publish(ctx, m.DB, "/flows/ai/usage")
	}
}

// alertAIUsage raises the workspace's AI usage alert once it passes 80%
// of a limit, and again at 100%.
func (m *Module) alertAIUsage(ctx context.Context, workspace, provider string, now time.Time) {
	if m.Alert == nil {
		return
	}
	micros, tokens := m.effectiveLimit(ctx, workspace, provider)
	if micros == nil && tokens == nil {
		return
	}
	s := m.spend(ctx, workspace, provider, now)
	pct := 0.0
	if micros != nil && *micros > 0 {
		pct = max(pct, float64(s.micros)/float64(*micros)*100)
	} else if micros != nil {
		pct = 100
	}
	if tokens != nil && *tokens > 0 {
		pct = max(pct, float64(s.tokens)/float64(*tokens)*100)
	} else if tokens != nil {
		pct = 100
	}
	level := 0
	switch {
	case pct >= 100:
		level = 100
	case pct >= 80:
		level = 80
	default:
		return
	}
	mo := month(now)
	tag, err := m.DB.Exec(ctx, `INSERT INTO ai_usage_alerts(workspace_id,provider,month,level) VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING`, workspace, provider, mo, level)
	if err != nil || tag.RowsAffected() == 0 {
		return
	}
	var ws string
	_ = m.DB.QueryRow(ctx, `SELECT name FROM workspaces WHERE id::text=$1`, workspace).Scan(&ws)
	if ws == "" {
		ws = workspace
	}
	title := providerTitle(provider)
	e := alerts.Event{Key: fmt.Sprintf("ai_usage:%s:%s:%s", workspace, provider, mo.Format("2006-01")), Type: alerts.AIUsage, Level: "warning",
		ResourceKind: "workspace", ResourceID: workspace, ResourceName: ws,
		Title:   fmt.Sprintf("%s AI usage at 80%% of its limit in %s", title, ws),
		Message: "Flows' AI nodes in this workspace have used 80% of this month's limit for " + title + ". Calls stop at 100%.",
		Details: map[string]string{"workspace": ws, "provider": title, "month": mo.Format("2006-01"), "spentUsd": fmt.Sprintf("%.2f", float64(s.micros)/1e6), "tokens": fmt.Sprint(s.tokens)}}
	if level == 100 {
		e.Level = "critical"
		e.Title = fmt.Sprintf("%s AI usage limit reached in %s", title, ws)
		e.Message = "Flows' AI nodes in this workspace have used this month's limit for " + title + ". Further calls fail until the limit is raised or the month ends."
	}
	if err := m.Alert(ctx, e); err != nil {
		_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: "system", Action: "ai.limits.alert", Resource: workspace, Outcome: "failure",
			Details: map[string]any{"provider": provider, "error": err.Error()}})
	}
}
