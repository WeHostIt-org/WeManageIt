package ai

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"time"

	"wemanageit/internal/modules/flows/llm"
	"wemanageit/internal/platform"
)

// ProviderView is a provider as the pages show it.
type ProviderView struct {
	Name  string `json:"name"`
	Title string `json:"title"`
	// Adapter is the API WeManageIt speaks to it: anthropic, openai
	// (Chat Completions), gemini or voyage (embeddings).
	Adapter    string `json:"adapter"`
	Chat       bool   `json:"chat"`
	Embeddings bool   `json:"embeddings"`
	// Locality is local or cloud, which pages show in text.
	Locality     string   `json:"locality"`
	LocalCapable bool     `json:"localCapable"`
	Endpoint     string   `json:"endpoint"`
	Suggested    []string `json:"suggestedModels"`
	// EnabledForMe says the caller may use it now (policy, right, kill
	// switch); Why says why not.
	EnabledForMe bool   `json:"enabledForMe"`
	Why          string `json:"why,omitempty"`
	// Policy is the provider's policy, for managers.
	Policy *ProviderPolicy `json:"policy,omitempty"`
	// Keys are the global and group keys (managers only), never values.
	Keys []KeyInfo `json:"keys,omitempty"`
	// UserKeys counts people's own keys (managers only).
	UserKeys int `json:"userKeys"`
	// MyKey is the caller's own key, when they saved one.
	MyKey *KeyInfo `json:"myKey,omitempty"`
}

// providerViews lists providers for a person; full adds policies and
// keys for managers.
func (m *Module) providerViews(ctx context.Context, u platform.User, full bool) ([]ProviderView, error) {
	pps, err := m.providerPolicies(ctx)
	if err != nil {
		return nil, err
	}
	var shared []KeyInfo
	userKeys := map[string]int{}
	if full {
		if shared, err = m.keyInfos(ctx, `k.tenant_id=$1 AND k.scope IN ('global','group')`, tid(ctx)); err != nil {
			return nil, err
		}
		rows, err := m.DB.Query(ctx, `SELECT provider,count(*) FROM ai_keys WHERE tenant_id=$1 AND scope='user' AND archived_at IS NULL GROUP BY provider`, tid(ctx))
		if err == nil {
			for rows.Next() {
				var p string
				var n int
				if rows.Scan(&p, &n) == nil {
					userKeys[p] = n
				}
			}
			rows.Close()
		}
	}
	mine, err := m.keyInfos(ctx, `k.tenant_id=$1 AND k.scope='user' AND k.owner=$2`, tid(ctx), u.ID)
	if err != nil {
		return nil, err
	}
	out := make([]ProviderView, 0, len(pps))
	for _, pp := range pps {
		prov, _ := llm.ProviderOf(pp.Provider)
		v := ProviderView{Name: prov.Name, Title: prov.Title, Adapter: prov.API, Chat: prov.Chat, Embeddings: prov.Embeddings,
			Locality: locality(pp), LocalCapable: LocalCapable(prov.Name), Suggested: slices.Concat(prov.Models, prov.EmbeddingModels)}
		if v.Suggested == nil {
			v.Suggested = []string{}
		}
		if isLocal(pp) || (LocalCapable(prov.Name) && pp.Endpoint != "") {
			// A local provider's address is internal: only managers see it.
			if full || !isLocal(pp) {
				v.Endpoint = pp.Endpoint
			}
		} else if !LocalCapable(prov.Name) {
			v.Endpoint = prov.BaseURL
		}
		if err := m.Authorize(ctx, Call{UserID: u.ID, Provider: prov.Name, Feature: "workspace"}); err != nil {
			v.Why = err.Error()
		} else {
			v.EnabledForMe = true
		}
		if full {
			p := pp
			v.Policy = &p
			v.Keys = []KeyInfo{}
			for _, k := range shared {
				if k.Provider == prov.Name {
					v.Keys = append(v.Keys, k)
				}
			}
			v.UserKeys = userKeys[prov.Name]
		}
		for _, k := range mine {
			if k.Provider == prov.Name {
				k := k
				v.MyKey = &k
			}
		}
		out = append(out, v)
	}
	return out, nil
}

func (m *Module) listProviders(w http.ResponseWriter, r *http.Request) {
	u, ok := m.user(w, r)
	if !ok {
		return
	}
	views, err := m.providerViews(r.Context(), u, m.manager(r))
	if err != nil {
		platform.Error(w, 500, "Could not read the providers")
		return
	}
	platform.JSON(w, 200, views)
}

// TestInput names the key a connection test or model list uses: mine (the
// caller's own), global, or group with its ID. Administrators test global
// and group keys; anyone with Use AI tests their own.
type TestInput struct {
	Source  string `json:"source"`
	GroupID string `json:"groupId,omitempty"`
}

func (m *Module) sourceKey(w http.ResponseWriter, r *http.Request, provider string, in TestInput) (id, scope, owner, sealed, endpoint string, ok bool) {
	u := platform.CurrentUser(r)
	ctx := r.Context()
	switch in.Source {
	case "mine", "":
		if _, ok := m.userWithUse(w, r); !ok {
			return "", "", "", "", "", false
		}
		if err := m.Authorize(ctx, Call{UserID: u.ID, Provider: provider, Feature: "test"}); err != nil {
			platform.Error(w, 403, err.Error())
			return "", "", "", "", "", false
		}
		scope, owner = "user", u.ID
	case "global", "group":
		if !m.admin(w, r) {
			return "", "", "", "", "", false
		}
		// An administrator may test a shared key before enabling cloud use,
		// but never while the kill switch is on.
		if err := m.Stopped(ctx); err != nil {
			platform.Error(w, 403, err.Error())
			return "", "", "", "", "", false
		}
		scope = in.Source
		if scope == "group" {
			owner = in.GroupID
		}
	case "none":
		// A local provider that takes no key.
		pp, err := m.providerPolicy(ctx, provider)
		if err != nil || !isLocal(pp) {
			platform.Error(w, 400, "Only a local provider is tested without a key")
			return "", "", "", "", "", false
		}
		if !m.manager(r) {
			if err := m.Authorize(ctx, Call{UserID: u.ID, Provider: provider, Feature: "test"}); err != nil {
				platform.Error(w, 403, err.Error())
				return "", "", "", "", "", false
			}
		}
		return "", "none", "", "", endpointOf(pp), true
	default:
		platform.Error(w, 400, "The source is mine, global, group or none")
		return "", "", "", "", "", false
	}
	if m.DB.QueryRow(ctx, `SELECT id::text,sealed,endpoint FROM ai_keys WHERE tenant_id=$1 AND scope=$2 AND owner=$3 AND provider=$4 AND archived_at IS NULL`,
		tid(ctx), scope, owner, provider).Scan(&id, &sealed, &endpoint) != nil {
		platform.Error(w, 404, "No key is saved for this")
		return "", "", "", "", "", false
	}
	return id, scope, owner, sealed, endpoint, true
}

func (m *Module) testProvider(w http.ResponseWriter, r *http.Request) {
	provider := r.PathValue("provider")
	if _, known := llm.ProviderOf(provider); !known {
		platform.Error(w, 404, "AI provider not found")
		return
	}
	var in TestInput
	if !platform.Decode(w, r, &in) {
		return
	}
	id, scope, owner, sealed, endpoint, ok := m.sourceKey(w, r, provider, in)
	if !ok {
		return
	}
	if scope == "none" {
		pp, _ := m.providerPolicy(r.Context(), provider)
		prov, _ := llm.ProviderOf(provider)
		res := TestResult{Models: []ModelInfo{}, Locality: locality(pp), Adapter: prov.API}
		if models, err := m.listModels(r.Context(), pp, ""); err != nil {
			res.Message = err.Error()
		} else {
			res.OK, res.Models, res.Message = true, models, prov.Title+" answered and lists its models"
		}
		platform.JSON(w, 200, res)
		return
	}
	platform.JSON(w, 200, m.runTest(r.Context(), id, scope, owner, provider, sealed, endpoint))
}

func (m *Module) providerModels(w http.ResponseWriter, r *http.Request) {
	provider := r.PathValue("provider")
	if _, known := llm.ProviderOf(provider); !known {
		platform.Error(w, 404, "AI provider not found")
		return
	}
	in := TestInput{Source: r.URL.Query().Get("source"), GroupID: r.URL.Query().Get("groupId")}
	id, scope, owner, sealed, endpoint, ok := m.sourceKey(w, r, provider, in)
	if !ok {
		return
	}
	res := m.runTest(r.Context(), id, scope, owner, provider, sealed, endpoint)
	if scope == "none" {
		pp, _ := m.providerPolicy(r.Context(), provider)
		models, err := m.listModels(r.Context(), pp, "")
		if err != nil {
			platform.Error(w, 502, err.Error())
			return
		}
		platform.JSON(w, 200, models)
		return
	}
	if !res.OK {
		platform.Error(w, 502, res.Message)
		return
	}
	platform.JSON(w, 200, res.Models)
}

// Overview is the workspace's front page.
type Overview struct {
	KillSwitch bool       `json:"killSwitch"`
	KillReason string     `json:"killReason"`
	KillBy     string     `json:"killBy"`
	KillAt     *time.Time `json:"killAt"`
	// CanUse says the person holds Use AI.
	CanUse bool `json:"canUse"`
	// Admin and Manager say what else they see and change.
	Admin   bool `json:"admin"`
	Manager bool `json:"manager"`
	// Providers are the providers with whether the person may use them.
	Providers []ProviderView `json:"providers"`
	// Me is the person's own use this month.
	Me UsageTotals `json:"me"`
	// Instance is everyone's use this month (managers only).
	Instance *UsageTotals `json:"instance,omitempty"`
	// Policy summary.
	CloudEnabled int    `json:"cloudEnabled"`
	LocalReady   int    `json:"localReady"`
	FlowsMode    string `json:"flowsMode"`
	NoticeDue    bool   `json:"noticeDue"`
	ActEnabled   bool   `json:"actEnabled"`
	Rules        int    `json:"rules"`
	Month        string `json:"month"`
}

// UsageTotals is a month's use.
type UsageTotals struct {
	Calls   int64   `json:"calls"`
	Tokens  int64   `json:"tokens"`
	CostUSD float64 `json:"costUsd"`
}

// Status is the small answer every page asks for: whether the kill switch
// is on, for the banner shown to people who can use AI.
type Status struct {
	KillSwitch bool       `json:"killSwitch"`
	KillReason string     `json:"killReason"`
	KillBy     string     `json:"killBy"`
	KillAt     *time.Time `json:"killAt"`
	// CanUse says the person holds Use AI; the banner shows only then.
	CanUse bool `json:"canUse"`
}

func (m *Module) status(w http.ResponseWriter, r *http.Request) {
	u, ok := m.user(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	p, err := m.policy(ctx, nil)
	if err != nil {
		platform.Error(w, 500, "Could not read the AI policy")
		return
	}
	out := Status{CanUse: m.HasRight != nil && m.HasRight(ctx, u.ID, RightUse)}
	// Who turned it on and why is shown only to people it concerns.
	if out.CanUse || u.Role == "admin" {
		out.KillSwitch, out.KillReason, out.KillBy, out.KillAt = p.KillSwitch, p.KillReason, p.KillBy, p.KillAt
	}
	platform.JSON(w, 200, out)
}

func (m *Module) overview(w http.ResponseWriter, r *http.Request) {
	u, ok := m.user(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	p, err := m.policy(ctx, nil)
	if err != nil {
		platform.Error(w, 500, "Could not read the AI policy")
		return
	}
	manager := m.manager(r)
	views, err := m.providerViews(ctx, u, false)
	if err != nil {
		platform.Error(w, 500, "Could not read the providers")
		return
	}
	mo := monthOf(m.now())
	out := Overview{KillSwitch: p.KillSwitch, KillReason: p.KillReason, KillBy: p.KillBy, KillAt: p.KillAt, Admin: u.Role == "admin", Manager: manager,
		Providers: views, FlowsMode: p.FlowsMode, ActEnabled: p.ActEnabled, Month: mo.Format("2006-01")}
	out.CanUse = m.HasRight != nil && m.HasRight(ctx, u.ID, RightUse)
	out.Me = m.userTotals(ctx, u.ID, mo)
	pps, _ := m.providerPolicies(ctx)
	for _, pp := range pps {
		switch {
		case isLocal(pp) && pp.KeyMode != KeyDisabled:
			out.LocalReady++
		case !isLocal(pp) && pp.CloudMode != "none" && pp.KeyMode != KeyDisabled:
			out.CloudEnabled++
		}
	}
	if manager {
		t := m.instanceTotals(ctx, mo)
		out.Instance = &t
		out.NoticeDue = p.FlowsNotice == "pending" && m.flowCredentials(ctx) > 0
		_ = m.DB.QueryRow(ctx, `SELECT count(*) FROM ai_rules WHERE tenant_id=$1 AND effect<>'inherit'`, tid(ctx)).Scan(&out.Rules)
	}
	platform.JSON(w, 200, out)
}

// Me is My AI: the person's keys, default models, use and limits.
type Me struct {
	CanUse        bool              `json:"canUse"`
	Providers     []ProviderView    `json:"providers"`
	DefaultModels map[string]string `json:"defaultModels"`
	Usage         []UserUsageRow    `json:"usage"`
	Totals        UsageTotals       `json:"totals"`
	Limits        []UserLimit       `json:"limits"`
	Month         string            `json:"month"`
}

func (m *Module) me(w http.ResponseWriter, r *http.Request) {
	u, ok := m.user(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	views, err := m.providerViews(ctx, u, false)
	if err != nil {
		platform.Error(w, 500, "Could not read the providers")
		return
	}
	mo := monthOf(m.now())
	out := Me{Providers: views, DefaultModels: map[string]string{}, Month: mo.Format("2006-01")}
	out.CanUse = m.HasRight != nil && m.HasRight(ctx, u.ID, RightUse)
	var raw []byte
	if m.DB.QueryRow(ctx, `SELECT default_models FROM ai_user_settings WHERE tenant_id=$1 AND user_id=$2`, tid(ctx), u.ID).Scan(&raw) == nil {
		_ = json.Unmarshal(raw, &out.DefaultModels)
	}
	out.Usage, _ = m.userUsage(ctx, u.ID, mo)
	out.Totals = m.userTotals(ctx, u.ID, mo)
	out.Limits = m.limitsFor(ctx, u.ID)
	platform.JSON(w, 200, out)
}

// SettingsInput is a person's own AI settings.
type SettingsInput struct {
	// DefaultModels maps a provider to the model the person prefers.
	DefaultModels map[string]string `json:"defaultModels"`
}

func (m *Module) putMySettings(w http.ResponseWriter, r *http.Request) {
	u, ok := m.userWithUse(w, r)
	if !ok {
		return
	}
	var in SettingsInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.DefaultModels == nil {
		in.DefaultModels = map[string]string{}
	}
	for p, mo := range in.DefaultModels {
		if _, known := llm.ProviderOf(p); !known {
			platform.Error(w, 400, "Name providers by their type, such as ai_ollama")
			return
		}
		if mo == "" {
			delete(in.DefaultModels, p)
			continue
		}
		if !modelPattern.MatchString(mo) {
			platform.Error(w, 400, "Name models as the provider does, such as llama3.2")
			return
		}
	}
	b, _ := json.Marshal(in.DefaultModels)
	if _, err := m.DB.Exec(r.Context(), `INSERT INTO ai_user_settings(tenant_id,user_id,default_models) VALUES($1,$2,$3)
 ON CONFLICT(tenant_id,user_id) DO UPDATE SET default_models=EXCLUDED.default_models,updated_at=now()`, tid(r.Context()), u.ID, b); err != nil {
		platform.Error(w, 500, "Could not save your settings")
		return
	}
	platform.JSON(w, 200, in)
}
