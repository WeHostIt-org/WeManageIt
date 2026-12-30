package flows

import (
	"math"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"wemanageit/internal/modules/flows/llm"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

// The AI Usage API (Artificial Intelligence → AI Usage): a workspace's usage by
// provider and model, its limits, and the prices usage is costed at.
// Members of a workspace see its usage; instance administrators set the
// instance's limit for a workspace, and the workspace's Admins may set a
// lower one of their own. Instance administrators price models.

func (m *Module) registerAI(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/flows/ai/usage", m.aiUsage)
	mux.HandleFunc("PUT /api/flows/ai/limits", m.putAILimit)
	mux.HandleFunc("GET /api/flows/ai/prices", m.aiPrices)
	mux.HandleFunc("PUT /api/flows/ai/prices", m.putAIPrice)
	mux.HandleFunc("GET /api/flows/ai/prices/source", m.aiPriceSource)
	mux.HandleFunc("PUT /api/flows/ai/prices/source", m.putAIPriceSource)
	mux.HandleFunc("POST /api/flows/ai/prices/fetch", m.fetchAIPrices)
	mux.HandleFunc("GET /api/flows/{id}/ai-sessions", m.sessions)
	mux.HandleFunc("POST /api/flows/{id}/ai-sessions/clear", m.clearSession)
}

// AIUsageRow is a month's use of one model.
type AIUsageRow struct {
	Provider         string  `json:"provider"`
	Model            string  `json:"model"`
	Calls            int64   `json:"calls"`
	UnpricedCalls    int64   `json:"unpricedCalls"`
	InputTokens      int64   `json:"inputTokens"`
	OutputTokens     int64   `json:"outputTokens"`
	CacheReadTokens  int64   `json:"cacheReadTokens"`
	CacheWriteTokens int64   `json:"cacheWriteTokens"`
	CostUSD          float64 `json:"costUsd"`
}

// AIProviderUsage is a month's use of a provider against its limits.
type AIProviderUsage struct {
	Provider string  `json:"provider"`
	Title    string  `json:"title"`
	SpentUSD float64 `json:"spentUsd"`
	Tokens   int64   `json:"tokens"`
	// Instance and Workspace are the limits each sets; Effective is the
	// lower, which calls stop at.
	Instance  AILimit `json:"instance"`
	Workspace AILimit `json:"workspace"`
	Effective AILimit `json:"effective"`
}

// AIFlowUsage is a month's AI use by one Flow.
type AIFlowUsage struct {
	FlowID  string  `json:"flowId"`
	Name    string  `json:"name"`
	Calls   int64   `json:"calls"`
	Tokens  int64   `json:"tokens"`
	CostUSD float64 `json:"costUsd"`
}

// AIUsage is a workspace's AI usage for a month.
type AIUsage struct {
	WorkspaceID string            `json:"workspaceId"`
	Month       string            `json:"month"`
	Models      []AIUsageRow      `json:"models"`
	Providers   []AIProviderUsage `json:"providers"`
	Flows       []AIFlowUsage     `json:"flows"`
	// CanSetInstance and CanSetWorkspace say which limits the caller may set.
	CanSetInstance  bool `json:"canSetInstance"`
	CanSetWorkspace bool `json:"canSetWorkspace"`
}

func usd(micros int64) float64 { return float64(micros) / 1e6 }

func limitOf(provider string, micros, tokens *int64) AILimit {
	l := AILimit{Provider: provider, MonthlyTokens: tokens}
	if micros != nil {
		v := usd(*micros)
		l.MonthlyUSD = &v
	}
	return l
}

func instanceAdmin(r *http.Request) bool { return workspaces.Caller(r.Context()).Role == "admin" }

// aiWorkspace is the workspace a request names, for a member of it.
func (m *Module) aiWorkspace(w http.ResponseWriter, r *http.Request, id string) (string, string, bool) {
	if !platform.RequireRole(w, r, "admin") {
		return "", "", false
	}
	if id == "" {
		platform.Error(w, 400, "Name the workspace: workspaceId")
		return "", "", false
	}
	role := workspaces.CallerRole(r.Context(), m.DB, id)
	if role == "" {
		platform.Error(w, 403, "You are not a member of this workspace")
		return "", "", false
	}
	return id, role, true
}

// aiUsage answers GET /api/flows/ai/usage?workspaceId=&month=YYYY-MM.
func (m *Module) aiUsage(w http.ResponseWriter, r *http.Request) {
	ws, role, ok := m.aiWorkspace(w, r, r.URL.Query().Get("workspaceId"))
	if !ok {
		return
	}
	at := time.Now()
	if v := r.URL.Query().Get("month"); v != "" {
		t, err := time.Parse("2006-01", v)
		if err != nil {
			platform.Error(w, 400, "Give the month as YYYY-MM")
			return
		}
		at = t
	}
	mo := month(at)
	out := AIUsage{WorkspaceID: ws, Month: mo.Format("2006-01"), Models: []AIUsageRow{}, Providers: []AIProviderUsage{}, Flows: []AIFlowUsage{},
		CanSetInstance: instanceAdmin(r), CanSetWorkspace: role == "owner" || role == "admin"}
	rows, err := m.DB.Query(r.Context(), `SELECT provider,model,sum(calls),sum(unpriced_calls),sum(input_tokens),sum(output_tokens),sum(cache_read_tokens),sum(cache_write_tokens),sum(cost_micros)
 FROM ai_usage WHERE workspace_id::text=$1 AND month=$2 GROUP BY provider,model ORDER BY sum(cost_micros) DESC,provider,model`, ws, mo)
	if err != nil {
		platform.Error(w, 500, "Could not read AI usage")
		return
	}
	spent := map[string]aiSpend{}
	for rows.Next() {
		var u AIUsageRow
		var micros int64
		if rows.Scan(&u.Provider, &u.Model, &u.Calls, &u.UnpricedCalls, &u.InputTokens, &u.OutputTokens, &u.CacheReadTokens, &u.CacheWriteTokens, &micros) == nil {
			u.CostUSD = usd(micros)
			out.Models = append(out.Models, u)
			s := spent[u.Provider]
			s.micros += micros
			s.tokens += u.InputTokens + u.OutputTokens + u.CacheReadTokens + u.CacheWriteTokens
			spent[u.Provider] = s
		}
	}
	rows.Close()
	fr, err := m.DB.Query(r.Context(), `SELECT u.flow_id,COALESCE(f.name,''),sum(u.calls),sum(u.input_tokens+u.output_tokens+u.cache_read_tokens+u.cache_write_tokens),sum(u.cost_micros)
 FROM ai_usage u LEFT JOIN flows f ON f.id::text=u.flow_id WHERE u.workspace_id::text=$1 AND u.month=$2 AND u.flow_id<>''
 GROUP BY u.flow_id,f.name ORDER BY sum(u.cost_micros) DESC,sum(u.input_tokens+u.output_tokens) DESC LIMIT 100`, ws, mo)
	if err == nil {
		for fr.Next() {
			var f AIFlowUsage
			var micros int64
			if fr.Scan(&f.FlowID, &f.Name, &f.Calls, &f.Tokens, &micros) == nil {
				f.CostUSD = usd(micros)
				if lvl, _ := workspaces.CallerItemLevel(r.Context(), m.DB, "flow", f.FlowID); lvl < 1 {
					f.Name = ""
				}
				out.Flows = append(out.Flows, f)
			}
		}
		fr.Close()
	}
	limits := map[string]map[string][2]*int64{}
	lr, err := m.DB.Query(r.Context(), `SELECT provider,scope,monthly_micros,monthly_tokens FROM ai_limits WHERE workspace_id::text=$1`, ws)
	if err == nil {
		for lr.Next() {
			var provider, scope string
			var mi, to *int64
			if lr.Scan(&provider, &scope, &mi, &to) == nil {
				if limits[provider] == nil {
					limits[provider] = map[string][2]*int64{}
				}
				limits[provider][scope] = [2]*int64{mi, to}
			}
		}
		lr.Close()
	}
	for _, p := range llm.Providers {
		s, l := spent[p.Name], limits[p.Name]
		em, et := m.effectiveLimit(r.Context(), ws, p.Name)
		out.Providers = append(out.Providers, AIProviderUsage{Provider: p.Name, Title: p.Title, SpentUSD: usd(s.micros), Tokens: s.tokens,
			Instance: limitOf(p.Name, l["instance"][0], l["instance"][1]), Workspace: limitOf(p.Name, l["workspace"][0], l["workspace"][1]),
			Effective: limitOf(p.Name, em, et)})
	}
	platform.JSON(w, 200, out)
}

// AILimitInput sets a workspace's limit for a provider: scope instance
// (instance administrators) or workspace (its Admins); a nil value
// removes that limit.
type AILimitInput struct {
	WorkspaceID   string   `json:"workspaceId"`
	Provider      string   `json:"provider"`
	Scope         string   `json:"scope"`
	MonthlyUSD    *float64 `json:"monthlyUsd"`
	MonthlyTokens *int64   `json:"monthlyTokens"`
}

func (m *Module) putAILimit(w http.ResponseWriter, r *http.Request) {
	var in AILimitInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ws, role, ok := m.aiWorkspace(w, r, in.WorkspaceID)
	if !ok {
		return
	}
	if _, ok := llm.ProviderOf(in.Provider); !ok {
		platform.Error(w, 400, "Name a provider: "+strings.Join(llm.ProviderNames(), ", "))
		return
	}
	switch in.Scope {
	case "instance":
		if !instanceAdmin(r) {
			platform.Error(w, 403, "Only instance administrators set the instance's limits")
			return
		}
	case "workspace":
		if role != "owner" && role != "admin" {
			platform.Error(w, 403, "You need the Admin role in this workspace")
			return
		}
	default:
		platform.Error(w, 400, "The scope is instance or workspace")
		return
	}
	var micros *int64
	if in.MonthlyUSD != nil {
		if *in.MonthlyUSD < 0 || *in.MonthlyUSD > 1e7 || math.IsNaN(*in.MonthlyUSD) {
			platform.Error(w, 400, "Give a monthly cap of $0 to $10,000,000")
			return
		}
		v := int64(math.Round(*in.MonthlyUSD * 1e6))
		micros = &v
	}
	if in.MonthlyTokens != nil && *in.MonthlyTokens < 0 {
		platform.Error(w, 400, "Give a token budget of 0 or more")
		return
	}
	actor := platform.CurrentUser(r).Username
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not save the limit")
		return
	}
	defer tx.Rollback(r.Context())
	_, err = tx.Exec(r.Context(), `INSERT INTO ai_limits(workspace_id,provider,scope,monthly_micros,monthly_tokens,updated_by) VALUES($1,$2,$3,$4,$5,$6)
 ON CONFLICT (workspace_id,provider,scope) DO UPDATE SET monthly_micros=EXCLUDED.monthly_micros,monthly_tokens=EXCLUDED.monthly_tokens,updated_at=now(),updated_by=EXCLUDED.updated_by`,
		ws, in.Provider, in.Scope, micros, in.MonthlyTokens, actor)
	if err == nil {
		err = platform.AuditTx(r.Context(), tx, r, "ai.limits.update", ws+"/"+in.Provider, "success", nil,
			map[string]any{"scope": in.Scope, "monthlyUsd": in.MonthlyUSD, "monthlyTokens": in.MonthlyTokens})
	}
	if err == nil {
		err = tx.Commit(r.Context())
	}
	if err != nil {
		platform.Error(w, 500, "Could not save the limit")
		return
	}
	platform.JSON(w, 200, map[string]any{"saved": true})
}

// AIPrice is a model's price, in dollars per million tokens.
type AIPrice struct {
	Model string `json:"model"`
	// Provider is set for a price from the price list, which holds for
	// that provider's calls only.
	Provider string `json:"provider,omitempty"`
	llm.Price
	// BuiltIn is a model WeManageIt ships a price for; Custom a price an
	// administrator set, which wins.
	BuiltIn bool `json:"builtIn"`
	Custom  bool `json:"custom"`
	// Source is where this price came from: custom, list or builtin. From
	// names the list.
	Source string `json:"source"`
	From   string `json:"from,omitempty"`
	// UpdatedAt is when the price last changed; CheckedAt when the list
	// was last seen to have it.
	UpdatedAt *time.Time `json:"updatedAt,omitempty"`
	UpdatedBy string     `json:"updatedBy,omitempty"`
	CheckedAt *time.Time `json:"checkedAt,omitempty"`
}

func (m *Module) aiPrices(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	out, err := m.listedPrices(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not read prices")
		return
	}
	covered := map[string]bool{}
	for _, p := range out {
		covered[p.Model] = covered[p.Model] || p.Provider == "ai_anthropic"
	}
	for k, p := range llm.BuiltinPrices() {
		if !covered[k] {
			out = append(out, AIPrice{Model: k, Price: p, BuiltIn: true, Source: "builtin"})
		}
	}
	rows, err := m.DB.Query(r.Context(), `SELECT model,input,output,cache_read,cache_write,updated_at,updated_by FROM ai_prices WHERE archived_at IS NULL`)
	if err != nil {
		platform.Error(w, 500, "Could not read prices")
		return
	}
	custom := map[string]AIPrice{}
	for rows.Next() {
		p := AIPrice{Custom: true, Source: "custom"}
		var at time.Time
		if rows.Scan(&p.Model, &p.Input, &p.Output, &p.CacheRead, &p.CacheWrite, &at, &p.UpdatedBy) == nil {
			_, p.BuiltIn = llm.BuiltinPrice(p.Model)
			p.UpdatedAt = &at
			custom[p.Model] = p
		}
	}
	rows.Close()
	// A custom price replaces every other for its model.
	out = slices.DeleteFunc(out, func(p AIPrice) bool { _, ok := custom[p.Model]; return ok })
	for _, p := range custom {
		out = append(out, p)
	}
	if out == nil {
		out = []AIPrice{}
	}
	sortPrices(out)
	platform.JSON(w, 200, out)
}

var modelName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/@-]{0,199}$`)

// AIPriceInput prices a model; Reset goes back to the built-in price, or
// to none, keeping the custom price archived.
type AIPriceInput struct {
	Model      string  `json:"model"`
	Input      float64 `json:"input"`
	Output     float64 `json:"output"`
	CacheRead  float64 `json:"cacheRead"`
	CacheWrite float64 `json:"cacheWrite"`
	Reset      bool    `json:"reset"`
}

func (m *Module) putAIPrice(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	if !instanceAdmin(r) {
		platform.Error(w, 403, "Only instance administrators price models")
		return
	}
	var in AIPriceInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if !modelName.MatchString(in.Model) {
		platform.Error(w, 400, "Name the model as its provider does, such as claude-opus-5-5")
		return
	}
	for _, v := range []float64{in.Input, in.Output, in.CacheRead, in.CacheWrite} {
		if v < 0 || v > 10000 || math.IsNaN(v) {
			platform.Error(w, 400, "Give prices of $0 to $10,000 per million tokens")
			return
		}
	}
	actor := platform.CurrentUser(r).Username
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not save the price")
		return
	}
	defer tx.Rollback(r.Context())
	if in.Reset {
		_, err = tx.Exec(r.Context(), `UPDATE ai_prices SET archived_at=now(),updated_by=$2 WHERE model=$1 AND archived_at IS NULL`, in.Model, actor)
	} else {
		_, err = tx.Exec(r.Context(), `INSERT INTO ai_prices(model,input,output,cache_read,cache_write,updated_by) VALUES($1,$2,$3,$4,$5,$6)
 ON CONFLICT (model) DO UPDATE SET input=EXCLUDED.input,output=EXCLUDED.output,cache_read=EXCLUDED.cache_read,cache_write=EXCLUDED.cache_write,
 updated_at=now(),updated_by=EXCLUDED.updated_by,archived_at=NULL`, in.Model, in.Input, in.Output, in.CacheRead, in.CacheWrite, actor)
	}
	if err == nil {
		err = platform.AuditTx(r.Context(), tx, r, "ai.prices.update", in.Model, "success", nil,
			map[string]any{"input": in.Input, "output": in.Output, "cacheRead": in.CacheRead, "cacheWrite": in.CacheWrite, "reset": in.Reset})
	}
	if err == nil {
		err = tx.Commit(r.Context())
	}
	if err != nil {
		platform.Error(w, 500, "Could not save the price")
		return
	}
	platform.JSON(w, 200, map[string]any{"saved": true})
}
