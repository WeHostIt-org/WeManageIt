package ai

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"wemanageit/internal/modules/flows/llm"
	"wemanageit/internal/platform"
)

// People's AI usage and limits. Flows keep counting per workspace (the AI
// Usage page's workspace view); every call made for a person is also
// counted against that person, so the workspace can show who used what
// and cap one person's spending or tokens per provider each month. A
// limit row with no person is everyone's default; a row with no provider
// covers all providers. The lowest limit that applies wins.

func monthOf(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC)
}

// UserUsageRow is one person's use of one model in a month.
type UserUsageRow struct {
	UserID        string  `json:"userId"`
	Username      string  `json:"username,omitempty"`
	Provider      string  `json:"provider"`
	Model         string  `json:"model"`
	Feature       string  `json:"feature"`
	Calls         int64   `json:"calls"`
	UnpricedCalls int64   `json:"unpricedCalls"`
	InputTokens   int64   `json:"inputTokens"`
	OutputTokens  int64   `json:"outputTokens"`
	CostUSD       float64 `json:"costUsd"`
}

// UserLimit is a monthly cap for a person (empty is everyone) and a
// provider (empty is all).
type UserLimit struct {
	UserID   string   `json:"userId"`
	Username string   `json:"username,omitempty"`
	Provider string   `json:"provider"`
	CapUSD   *float64 `json:"capUsd"`
	Tokens   *int64   `json:"tokens"`
}

func (m *Module) userUsage(ctx context.Context, userID string, mo time.Time) ([]UserUsageRow, error) {
	where, args := `u.tenant_id=$1 AND u.month=$2`, []any{tid(ctx), mo}
	if userID != "" {
		where += ` AND u.user_id=$3`
		args = append(args, userID)
	}
	rows, err := m.DB.Query(ctx, `SELECT u.user_id,COALESCE(p.username,''),u.provider,u.model,u.feature,u.calls,u.unpriced_calls,u.input_tokens,u.output_tokens,u.cost_micros
 FROM ai_user_usage u LEFT JOIN users p ON p.id::text=u.user_id WHERE `+where+` ORDER BY u.cost_micros DESC,u.calls DESC LIMIT 1000`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []UserUsageRow{}
	for rows.Next() {
		var x UserUsageRow
		var micros int64
		if err := rows.Scan(&x.UserID, &x.Username, &x.Provider, &x.Model, &x.Feature, &x.Calls, &x.UnpricedCalls, &x.InputTokens, &x.OutputTokens, &micros); err != nil {
			return nil, err
		}
		x.CostUSD = float64(micros) / 1e6
		out = append(out, x)
	}
	return out, rows.Err()
}

func (m *Module) userTotals(ctx context.Context, userID string, mo time.Time) UsageTotals {
	var t UsageTotals
	var micros int64
	_ = m.DB.QueryRow(ctx, `SELECT COALESCE(sum(calls),0),COALESCE(sum(input_tokens+output_tokens+cache_read_tokens+cache_write_tokens),0),COALESCE(sum(cost_micros),0)
 FROM ai_user_usage WHERE tenant_id=$1 AND user_id=$2 AND month=$3`, tid(ctx), userID, mo).Scan(&t.Calls, &t.Tokens, &micros)
	t.CostUSD = float64(micros) / 1e6
	return t
}

func (m *Module) instanceTotals(ctx context.Context, mo time.Time) UsageTotals {
	var t UsageTotals
	var micros int64
	_ = m.DB.QueryRow(ctx, `SELECT COALESCE(sum(calls),0),COALESCE(sum(input_tokens+output_tokens+cache_read_tokens+cache_write_tokens),0),COALESCE(sum(cost_micros),0)
 FROM ai_user_usage WHERE tenant_id=$1 AND month=$2`, tid(ctx), mo).Scan(&t.Calls, &t.Tokens, &micros)
	t.CostUSD = float64(micros) / 1e6
	return t
}

// limitsFor lists the limits that apply to a person (theirs and
// everyone's); userID empty lists every limit.
func (m *Module) limitsFor(ctx context.Context, userID string) []UserLimit {
	where, args := `l.tenant_id=$1`, []any{tid(ctx)}
	if userID != "" {
		where += ` AND l.user_id IN ('',$2)`
		args = append(args, userID)
	}
	out := []UserLimit{}
	rows, err := m.DB.Query(ctx, `SELECT l.user_id,COALESCE(p.username,''),l.provider,l.monthly_micros,l.monthly_tokens FROM ai_user_limits l
 LEFT JOIN users p ON p.id::text=l.user_id WHERE `+where+` ORDER BY l.user_id,l.provider`, args...)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var x UserLimit
		var micros *int64
		if rows.Scan(&x.UserID, &x.Username, &x.Provider, &micros, &x.Tokens) != nil {
			continue
		}
		if micros != nil {
			usd := float64(*micros) / 1e6
			x.CapUSD = &usd
		}
		out = append(out, x)
	}
	return out
}

// Charge refuses a person's call once they used up a limit for the
// provider this month. It fails open on a read error only for the count
// (the policy gate already decided whether the call may happen at all).
func (m *Module) Charge(ctx context.Context, userID, provider string) error {
	if userID == "" {
		return nil
	}
	var micros, tokens *int64
	rows, err := m.DB.Query(ctx, `SELECT monthly_micros,monthly_tokens FROM ai_user_limits WHERE tenant_id=$1 AND user_id IN ('',$2) AND provider IN ('',$3)`, tid(ctx), userID, provider)
	if err != nil {
		return refuse("policy unavailable", "the AI limits could not be read, so nothing is sent")
	}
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
	rows.Close()
	if micros == nil && tokens == nil {
		return nil
	}
	var spent, used int64
	where := `tenant_id=$1 AND user_id=$2 AND month=$3`
	args := []any{tid(ctx), userID, monthOf(m.now())}
	_ = m.DB.QueryRow(ctx, `SELECT COALESCE(sum(cost_micros),0),COALESCE(sum(input_tokens+output_tokens+cache_read_tokens+cache_write_tokens),0) FROM ai_user_usage WHERE `+where+` AND provider=$4`,
		append(args, provider)...).Scan(&spent, &used)
	title := provider
	if p, ok := llm.ProviderOf(provider); ok {
		title = p.Title
	}
	if micros != nil && spent >= *micros {
		return refuse("personal limit", "you have spent your $%.2f for %s this month; an administrator can raise it in Artificial Intelligence → AI Usage", float64(*micros)/1e6, title)
	}
	if tokens != nil && used >= *tokens {
		return refuse("personal limit", "you have used your %d tokens for %s this month; an administrator can raise it in Artificial Intelligence → AI Usage", *tokens, title)
	}
	return nil
}

// Record counts a call against a person. Never the content.
func (m *Module) Record(ctx context.Context, userID, provider, model, feature string, u llm.Usage, micros int64, priced bool) {
	if userID == "" {
		return
	}
	unpriced := 0
	if !priced {
		unpriced = 1
	}
	_, _ = m.DB.Exec(context.WithoutCancel(ctx), `INSERT INTO ai_user_usage(tenant_id,user_id,provider,model,feature,month,calls,unpriced_calls,input_tokens,output_tokens,cache_read_tokens,cache_write_tokens,cost_micros)
 VALUES($1,$2,$3,$4,$5,$6,1,$7,$8,$9,$10,$11,$12) ON CONFLICT(tenant_id,user_id,provider,model,feature,month) DO UPDATE SET calls=ai_user_usage.calls+1,
 unpriced_calls=ai_user_usage.unpriced_calls+EXCLUDED.unpriced_calls,input_tokens=ai_user_usage.input_tokens+EXCLUDED.input_tokens,output_tokens=ai_user_usage.output_tokens+EXCLUDED.output_tokens,
 cache_read_tokens=ai_user_usage.cache_read_tokens+EXCLUDED.cache_read_tokens,cache_write_tokens=ai_user_usage.cache_write_tokens+EXCLUDED.cache_write_tokens,
 cost_micros=ai_user_usage.cost_micros+EXCLUDED.cost_micros,updated_at=now()`,
		tid(ctx), userID, provider, clip(model, 200), feature, monthOf(m.now()), unpriced, u.Input, u.Output, u.CacheRead, u.CacheWrite, micros)
}

// UsersUsage is everyone's use in a month and the limits.
type UsersUsage struct {
	Month  string         `json:"month"`
	Rows   []UserUsageRow `json:"rows"`
	Limits []UserLimit    `json:"limits"`
}

func (m *Module) usageByUser(w http.ResponseWriter, r *http.Request) {
	if !m.managerOnly(w, r) {
		return
	}
	mo := monthOf(m.now())
	if q := r.URL.Query().Get("month"); q != "" {
		t, err := time.Parse("2006-01", q)
		if err != nil {
			platform.Error(w, 400, "Give the month as YYYY-MM")
			return
		}
		mo = t
	}
	rows, err := m.userUsage(r.Context(), "", mo)
	if err != nil {
		platform.Error(w, 500, "Could not read the usage")
		return
	}
	platform.JSON(w, 200, UsersUsage{Month: mo.Format("2006-01"), Rows: rows, Limits: m.limitsFor(r.Context(), "")})
}

// UserLimitInput sets or clears (both empty) a person's or everyone's cap.
type UserLimitInput struct {
	UserID   string   `json:"userId"`
	Provider string   `json:"provider"`
	CapUSD   *float64 `json:"capUsd"`
	Tokens   *int64   `json:"tokens"`
}

func (m *Module) putUserLimit(w http.ResponseWriter, r *http.Request) {
	if !m.admin(w, r) {
		return
	}
	var in UserLimitInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	if in.Provider != "" {
		if _, ok := llm.ProviderOf(in.Provider); !ok {
			platform.Error(w, 400, "Name providers by their type, such as ai_anthropic")
			return
		}
	}
	if in.UserID != "" {
		var exists bool
		if m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE id::text=$1)`, in.UserID).Scan(&exists) != nil || !exists {
			platform.Error(w, 400, "Choose a person who exists")
			return
		}
	}
	if (in.CapUSD != nil && (*in.CapUSD < 0 || *in.CapUSD > 1e7)) || (in.Tokens != nil && *in.Tokens < 0) {
		platform.Error(w, 400, "A cap is between $0 and $10,000,000 and a token budget is 0 or more")
		return
	}
	u := platform.CurrentUser(r)
	var err error
	if in.CapUSD == nil && in.Tokens == nil {
		_, err = m.DB.Exec(ctx, `DELETE FROM ai_user_limits WHERE tenant_id=$1 AND user_id=$2 AND provider=$3`, tid(ctx), in.UserID, in.Provider)
	} else {
		var micros *int64
		if in.CapUSD != nil {
			v := int64(*in.CapUSD*1e6 + 0.5)
			micros = &v
		}
		_, err = m.DB.Exec(ctx, `INSERT INTO ai_user_limits(tenant_id,user_id,provider,monthly_micros,monthly_tokens,updated_by) VALUES($1,$2,$3,$4,$5,$6)
 ON CONFLICT(tenant_id,user_id,provider) DO UPDATE SET monthly_micros=EXCLUDED.monthly_micros,monthly_tokens=EXCLUDED.monthly_tokens,updated_by=EXCLUDED.updated_by,updated_at=now()`,
			tid(ctx), in.UserID, in.Provider, micros, in.Tokens, u.Username)
	}
	if err != nil {
		platform.Error(w, 500, "Could not save the limit")
		return
	}
	_ = platform.AuditTx(ctx, m.DB, r, "ai.limits.update", fmt.Sprintf("ai/limits/%s/%s", orName(in.UserID, "everyone"), orName(in.Provider, "all")), "success", nil, map[string]any{"user": in.UserID, "provider": in.Provider, "capUsd": in.CapUSD, "tokens": in.Tokens})
	platform.JSON(w, 200, m.limitsFor(ctx, ""))
}

// managerOnly answers 403 unless the caller is an administrator or holds
// Manage AI.
func (m *Module) managerOnly(w http.ResponseWriter, r *http.Request) bool {
	if !m.manager(r) {
		platform.Error(w, 403, "This needs the Manage AI right")
		return false
	}
	return true
}
