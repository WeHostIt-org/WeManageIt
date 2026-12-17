package ai

import (
	"context"
	"fmt"
	"net/http"
	"sync"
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

// limitRow is one personal limit that applies to a call: Provider ” is
// every provider together.
type limitRow struct {
	provider       string
	micros, tokens *int64
}

// Charge refuses a person's call once they used up a limit this month, and
// fails closed when the limits or the use cannot be read. Each limit is
// checked against its own scope: a limit for every provider against the
// use of every provider, one for a provider against that provider's.
//
// While a limit applies, the person's calls go one at a time (per Core):
// the hold is released by release once the call's use is recorded, so
// calls running together cannot all pass a check and overrun the limit
// between them. priced says the model has a price: with a dollar cap and
// no price, the call is refused, since its cost could not be counted.
func (m *Module) Charge(ctx context.Context, userID, provider string, priced bool) (release func(), err error) {
	release = func() {}
	if userID == "" {
		return release, nil
	}
	unavailable := refuse("policy unavailable", "the AI limits could not be read, so nothing is sent")
	rows, err := m.DB.Query(ctx, `SELECT provider,monthly_micros,monthly_tokens FROM ai_user_limits WHERE tenant_id=$1 AND user_id IN ('',$2) AND provider IN ('',$3)`, tid(ctx), userID, provider)
	if err != nil {
		return release, unavailable
	}
	limits := []limitRow{}
	for rows.Next() {
		var l limitRow
		if err := rows.Scan(&l.provider, &l.micros, &l.tokens); err != nil {
			rows.Close()
			return release, unavailable
		}
		if l.micros != nil || l.tokens != nil {
			limits = append(limits, l)
		}
	}
	rows.Close()
	if rows.Err() != nil {
		return release, unavailable
	}
	if len(limits) == 0 {
		return release, nil
	}
	title := provider
	if p, ok := llm.ProviderOf(provider); ok {
		title = p.Title
	}
	for _, l := range limits {
		if l.micros != nil && !priced {
			return release, refuse("personal limit", "a personal spending cap applies, and this model has no price, so its cost could not be counted; an administrator can price it in Artificial Intelligence → Usage, or use a priced model")
		}
	}
	release, err = m.hold(ctx, tid(ctx), userID)
	if err != nil {
		return func() {}, err
	}
	for _, l := range limits {
		var spent, used int64
		q := `SELECT COALESCE(sum(cost_micros),0),COALESCE(sum(input_tokens+output_tokens+cache_read_tokens+cache_write_tokens),0) FROM ai_user_usage WHERE tenant_id=$1 AND user_id=$2 AND month=$3`
		args := []any{tid(ctx), userID, monthOf(m.now())}
		scope := title
		if l.provider != "" {
			q += ` AND provider=$4`
			args = append(args, l.provider)
		} else {
			scope = "all providers"
		}
		if err := m.DB.QueryRow(ctx, q, args...).Scan(&spent, &used); err != nil {
			release()
			return func() {}, unavailable
		}
		if l.micros != nil && spent >= *l.micros {
			release()
			return func() {}, refuse("personal limit", "you have spent your $%.2f for %s this month; an administrator can raise it in Artificial Intelligence → Usage", float64(*l.micros)/1e6, scope)
		}
		if l.tokens != nil && used >= *l.tokens {
			release()
			return func() {}, refuse("personal limit", "you have used your %d tokens for %s this month; an administrator can raise it in Artificial Intelligence → Usage", *l.tokens, scope)
		}
	}
	return release, nil
}

// holdWait is how long a call waits for the person's earlier call that
// counts against the same limits.
var holdWait = 2 * time.Minute

// hold takes the person's turn for calls under a limit, waiting for an
// earlier one to be recorded. The returned release is safe to call twice.
func (m *Module) hold(ctx context.Context, tenant int64, userID string) (func(), error) {
	v, _ := m.holds.LoadOrStore(fmt.Sprintf("%d/%s", tenant, userID), make(chan struct{}, 1))
	ch := v.(chan struct{})
	t := time.NewTimer(holdWait)
	defer t.Stop()
	select {
	case ch <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-t.C:
		return nil, refuse("personal limit", "another AI call of yours is still counting against your limit; try again when it ends")
	}
	var once sync.Once
	return func() { once.Do(func() { <-ch }) }, nil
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
