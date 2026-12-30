package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/flows/llm"
	"wemanageit/internal/platform"
)

// The built-in assistant (AI3, docs/AI-ASSISTANT.md): a chat on every page
// and a full page in the workspace, sharing one conversation. It uses the
// same tool layer and permission engine as AI clients over MCP, checked as
// its person; it reads, proposes as drafts that wait for a person's
// Approval and, where the policy, the Act With AI right and the rules
// allow, asks to act, again only through an Approval it can never answer.
//
// Conversations are each person's own: every query names the caller, and
// their text is sealed with the vault for the person and conversation, so
// administrators cannot read them through WeManageIt and a sealed row
// copied elsewhere does not open. Audit entries hold metadata only.

// schemaV5 is AI3: the assistant's settings, people's preferences,
// conversations, their messages, running turns, and group and instance
// limits.
const schemaV5 = `
CREATE TABLE ai_assistant_settings(
 tenant_id bigint PRIMARY KEY DEFAULT ` + tenantDefault + `,
 button_mode text NOT NULL DEFAULT 'off' CHECK(button_mode IN ('off','all','groups')),
 button_groups text[] NOT NULL DEFAULT '{}',
 turn_tokens integer NOT NULL DEFAULT 60000 CHECK(turn_tokens BETWEEN 1000 AND 2000000),
 turn_tools integer NOT NULL DEFAULT 10 CHECK(turn_tools BETWEEN 0 AND 50),
 reply_tokens integer NOT NULL DEFAULT 4000 CHECK(reply_tokens BETWEEN 256 AND 64000),
 redact_local boolean NOT NULL DEFAULT false,
 max_running_person integer NOT NULL DEFAULT 2 CHECK(max_running_person BETWEEN 1 AND 10),
 max_running_total integer NOT NULL DEFAULT 20 CHECK(max_running_total BETWEEN 1 AND 1000),
 version integer NOT NULL DEFAULT 1, updated_by text NOT NULL DEFAULT '', updated_at timestamptz);
CREATE TABLE ai_assistant_prefs(
 tenant_id bigint NOT NULL DEFAULT ` + tenantDefault + `, user_id text NOT NULL,
 prefs jsonb NOT NULL DEFAULT '{}', updated_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(tenant_id, user_id));
CREATE TABLE ai_conversations(
 id uuid PRIMARY KEY, tenant_id bigint NOT NULL DEFAULT ` + tenantDefault + `, user_id text NOT NULL,
 title text NOT NULL DEFAULT '', provider text NOT NULL DEFAULT '', model text NOT NULL DEFAULT '',
 placeholders text NOT NULL DEFAULT '', messages integer NOT NULL DEFAULT 0,
 created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now());
CREATE INDEX ai_conversations_user ON ai_conversations(tenant_id, user_id, updated_at DESC);
CREATE TABLE ai_conversation_messages(
 id bigserial PRIMARY KEY, tenant_id bigint NOT NULL DEFAULT ` + tenantDefault + `,
 conversation_id uuid NOT NULL REFERENCES ai_conversations(id) ON DELETE CASCADE, user_id text NOT NULL,
 role text NOT NULL CHECK(role IN ('user','assistant')), content text NOT NULL, created_at timestamptz NOT NULL DEFAULT now());
CREATE INDEX ai_conversation_messages_conv ON ai_conversation_messages(conversation_id, id);
CREATE TABLE ai_turns(
 id uuid PRIMARY KEY, tenant_id bigint NOT NULL DEFAULT ` + tenantDefault + `, user_id text NOT NULL,
 conversation_id uuid NOT NULL REFERENCES ai_conversations(id) ON DELETE CASCADE,
 state text NOT NULL DEFAULT 'running' CHECK(state IN ('running','done','stopped','failed')),
 stop_requested boolean NOT NULL DEFAULT false, provider text NOT NULL DEFAULT '', model text NOT NULL DEFAULT '',
 tokens bigint NOT NULL DEFAULT 0, tools integer NOT NULL DEFAULT 0, requests text[] NOT NULL DEFAULT '{}',
 error text NOT NULL DEFAULT '', started_at timestamptz NOT NULL DEFAULT now(), finished_at timestamptz,
 heartbeat_at timestamptz NOT NULL DEFAULT now());
CREATE UNIQUE INDEX ai_turns_running ON ai_turns(conversation_id) WHERE state='running';
CREATE TABLE ai_group_limits(
 tenant_id bigint NOT NULL DEFAULT ` + tenantDefault + `, group_id text NOT NULL DEFAULT '',
 monthly_micros bigint CHECK(monthly_micros >= 0), monthly_tokens bigint CHECK(monthly_tokens >= 0),
 updated_by text NOT NULL DEFAULT '', updated_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(tenant_id, group_id));
CREATE TABLE ai_reservations(
 id uuid PRIMARY KEY, tenant_id bigint NOT NULL DEFAULT ` + tenantDefault + `, user_id text NOT NULL,
 tokens bigint NOT NULL DEFAULT 0, micros bigint NOT NULL DEFAULT 0, expires_at timestamptz NOT NULL);
CREATE INDEX ai_reservations_tenant ON ai_reservations(tenant_id, expires_at);
ALTER TABLE ai_requests ADD COLUMN turn_id text NOT NULL DEFAULT '';
CREATE INDEX ai_requests_turn ON ai_requests(turn_id) WHERE turn_id<>'';
INSERT INTO module_migrations VALUES('ai',5);`

// AssistantTables are AI3's and AI4's tables, all tenant-owned.
var AssistantTables = []string{"ai_assistant_settings", "ai_assistant_prefs", "ai_conversations", "ai_conversation_messages", "ai_turns", "ai_group_limits", "ai_reservations", "ai_help_shares", "ai_log_reads", "ai_digests", "ai_knowledge", "ai_knowledge_state", "ai_knowledge_searches"}

// registerAssistant adds the assistant's routes.
func (m *Module) registerAssistant(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/ai/assistant", m.assistantState)
	mux.HandleFunc("PUT /api/ai/assistant/settings", m.putAssistantSettings)
	mux.HandleFunc("PUT /api/ai/assistant/prefs", m.putAssistantPrefs)
	mux.HandleFunc("GET /api/ai/assistant/here", m.assistantHere)
	mux.HandleFunc("GET /api/ai/assistant/conversations", m.listConversations)
	mux.HandleFunc("POST /api/ai/assistant/conversations", m.createConversation)
	mux.HandleFunc("POST /api/ai/assistant/clear", m.clearAll)
	mux.HandleFunc("GET /api/ai/assistant/conversations/{id}", m.getConversation)
	mux.HandleFunc("GET /api/ai/assistant/conversations/{id}/export", m.exportConversation)
	mux.HandleFunc("POST /api/ai/assistant/conversations/{id}/messages", m.chat)
	mux.HandleFunc("POST /api/ai/assistant/conversations/{id}/stop", m.stopTurn)
	mux.HandleFunc("POST /api/ai/assistant/conversations/{id}/clear", m.clearConversation)
	mux.HandleFunc("PUT /api/ai/limits/groups", m.putGroupLimit)
	mux.HandleFunc("POST /api/ai/redaction/test", m.testRedaction)
	m.registerHelp(mux)
	m.registerHelpers(mux)
	m.registerKnowledge(mux)
	m.registerDigests(mux)
	m.registerModels(mux)
	m.registerEvals(mux)
}

// sealPurpose binds the assistant's sealed text to its tenant, person and
// conversation.
const sealPurpose = "ai-assistant"

// AssistantSettings are the instance's assistant settings.
type AssistantSettings struct {
	// ButtonMode is off (the default), all or groups: who sees the floating
	// button.
	ButtonMode   string   `json:"buttonMode"`
	ButtonGroups []string `json:"buttonGroups"`
	// TurnTokens is each turn's token budget across its model calls;
	// TurnTools the most tool calls in a turn; ReplyTokens the most tokens
	// one reply may write.
	TurnTokens  int `json:"turnTokens"`
	TurnTools   int `json:"turnTools"`
	ReplyTokens int `json:"replyTokens"`
	// RedactLocal applies redaction to local providers too.
	RedactLocal bool `json:"redactLocal"`
	// MaxRunningPerson and MaxRunningTotal cap the replies being written at
	// once, for one person and for the whole installation.
	MaxRunningPerson int    `json:"maxRunningPerson"`
	MaxRunningTotal  int    `json:"maxRunningTotal"`
	Version          int    `json:"version"`
	UpdatedBy        string `json:"updatedBy"`
}

var defaultAssistant = AssistantSettings{ButtonMode: "off", ButtonGroups: []string{}, TurnTokens: 60000, TurnTools: 10, ReplyTokens: 4000, MaxRunningPerson: 2, MaxRunningTotal: 20, Version: 1}

// AssistantPrefs are a person's own assistant options.
type AssistantPrefs struct {
	// ShowButton shows the floating button where an administrator enabled
	// it; Position is bottom-right or bottom-left.
	ShowButton bool   `json:"showButton"`
	Position   string `json:"position"`
	// HiddenPages are page keys where the button stays hidden.
	HiddenPages []string `json:"hiddenPages"`
	// ShareContext shares the current page, item and filters with the
	// model (through redaction for cloud providers).
	ShareContext bool `json:"shareContext"`
	// Provider and Model are the person's choice; empty is the default
	// (a local provider first).
	Provider string `json:"provider"`
	Model    string `json:"model"`
	// FinishInBackground lets a reply go on when the browser goes away (it
	// is stored and shown next time); off, the reply ends with the page.
	FinishInBackground bool `json:"finishInBackground"`
	// ErrorHelpOff turns Error Help off for the person (AI4), wherever an
	// administrator turned it on.
	ErrorHelpOff bool `json:"errorHelpOff"`
}

var defaultPrefs = AssistantPrefs{ShowButton: true, Position: "bottom-right", HiddenPages: []string{}, ShareContext: true}

var (
	pageKeyPattern = regexp.MustCompile(`^[a-z0-9-]{1,60}(/[a-z0-9-]{1,60}){0,2}$`)
	positions      = []string{"bottom-right", "bottom-left"}
)

func (m *Module) assistantSettings(ctx context.Context, q querier) (AssistantSettings, error) {
	if q == nil {
		q = m.DB
	}
	s := defaultAssistant
	err := q.QueryRow(ctx, `SELECT button_mode,button_groups,turn_tokens,turn_tools,reply_tokens,redact_local,max_running_person,max_running_total,version,updated_by FROM ai_assistant_settings WHERE tenant_id=$1`, tid(ctx)).
		Scan(&s.ButtonMode, &s.ButtonGroups, &s.TurnTokens, &s.TurnTools, &s.ReplyTokens, &s.RedactLocal, &s.MaxRunningPerson, &s.MaxRunningTotal, &s.Version, &s.UpdatedBy)
	if errors.Is(err, pgx.ErrNoRows) {
		return defaultAssistant, nil
	}
	if s.ButtonGroups == nil {
		s.ButtonGroups = []string{}
	}
	return s, err
}

func (m *Module) prefs(ctx context.Context, userID string) AssistantPrefs {
	p := defaultPrefs
	var raw []byte
	if m.DB.QueryRow(ctx, `SELECT prefs FROM ai_assistant_prefs WHERE tenant_id=$1 AND user_id=$2`, tid(ctx), userID).Scan(&raw) == nil {
		_ = json.Unmarshal(raw, &p)
	}
	if p.HiddenPages == nil {
		p.HiddenPages = []string{}
	}
	if !slices.Contains(positions, p.Position) {
		p.Position = "bottom-right"
	}
	return p
}

// AssistantProvider is a provider as the assistant's picker shows it.
type AssistantProvider struct {
	Name     string `json:"name"`
	Title    string `json:"title"`
	Locality string `json:"locality"`
	// Usable says the caller may use it now; Why says why not, naming the
	// policy.
	Usable       bool     `json:"usable"`
	Why          string   `json:"why,omitempty"`
	DefaultModel string   `json:"defaultModel"`
	Models       []string `json:"models"`
}

// GroupLimit is a monthly cap or token budget for a group's AI use outside
// Flows, or (GroupID empty) for the whole instance's.
type GroupLimit struct {
	GroupID   string   `json:"groupId"`
	GroupName string   `json:"groupName,omitempty"`
	CapUSD    *float64 `json:"capUsd"`
	Tokens    *int64   `json:"tokens"`
}

// AssistantState is what the chat and the assistant page need.
type AssistantState struct {
	// CanUse says the caller may use the assistant now; Why says why not.
	CanUse     bool   `json:"canUse"`
	Why        string `json:"why,omitempty"`
	KillSwitch bool   `json:"killSwitch"`
	// ButtonEnabled says an administrator enabled the floating button for
	// the caller.
	ButtonEnabled bool                `json:"buttonEnabled"`
	Settings      AssistantSettings   `json:"settings"`
	Prefs         AssistantPrefs      `json:"prefs"`
	Providers     []AssistantProvider `json:"providers"`
	// Provider and Model are what a new message uses by default.
	Provider string `json:"provider"`
	Model    string `json:"model"`
	// ActEnabled is the policy's act tier; CanAct that the caller may act
	// with AI (the rules still decide where).
	ActEnabled    bool `json:"actEnabled"`
	CanAct        bool `json:"canAct"`
	RetentionDays int  `json:"retentionDays"`
	// Digests says people may schedule ops digests (the AI policy).
	Digests bool `json:"digests"`
	// Knowledge says the Knowledge store is on, for search by meaning.
	Knowledge bool `json:"knowledge"`
	// Temporary says temporary conversations are allowed (memory.go).
	Temporary bool `json:"temporary"`
	Admin     bool `json:"admin"`
	// Limits and Groups are for administrators.
	Limits []GroupLimit `json:"limits,omitempty"`
	Groups []GroupInfo  `json:"groups,omitempty"`
}

// assistantProviders lists the chat providers for the person, with the
// default: their choice when usable, else a local provider, else any.
func (m *Module) assistantProviders(ctx context.Context, u platform.User, prefs AssistantPrefs) ([]AssistantProvider, string, string) {
	views, err := m.providerViews(ctx, u, false)
	if err != nil {
		return []AssistantProvider{}, "", ""
	}
	pps, _ := m.providerPolicies(ctx)
	defaults := map[string]string{}
	var raw []byte
	if m.DB.QueryRow(ctx, `SELECT default_models FROM ai_user_settings WHERE tenant_id=$1 AND user_id=$2`, tid(ctx), u.ID).Scan(&raw) == nil {
		_ = json.Unmarshal(raw, &defaults)
	}
	out := []AssistantProvider{}
	for _, v := range views {
		if !v.Chat {
			continue
		}
		p := AssistantProvider{Name: v.Name, Title: v.Title, Locality: v.Locality, Usable: v.EnabledForMe, Why: v.Why, Models: []string{}}
		for _, pp := range pps {
			if pp.Provider == v.Name {
				p.DefaultModel = pp.DefaultModel
				if len(pp.Models) > 0 {
					p.Models = slices.Clone(pp.Models)
				}
			}
		}
		if len(p.Models) == 0 {
			if prov, ok := llm.ProviderOf(v.Name); ok {
				p.Models = slices.Clone(prov.Models)
			}
		}
		if d := defaults[v.Name]; d != "" {
			p.DefaultModel = d
		}
		if p.DefaultModel == "" && len(p.Models) > 0 {
			p.DefaultModel = p.Models[0]
		}
		out = append(out, p)
	}
	pick := func(ok func(AssistantProvider) bool) *AssistantProvider {
		for i := range out {
			if out[i].Usable && ok(out[i]) {
				return &out[i]
			}
		}
		return nil
	}
	choice := pick(func(p AssistantProvider) bool { return p.Name == prefs.Provider })
	if choice == nil {
		choice = pick(func(p AssistantProvider) bool { return p.Locality == "local" })
	}
	if choice == nil {
		choice = pick(func(AssistantProvider) bool { return true })
	}
	if choice == nil {
		return out, "", ""
	}
	model := choice.DefaultModel
	if choice.Name == prefs.Provider && prefs.Model != "" {
		model = prefs.Model
	}
	return out, choice.Name, model
}

// buttonFor says the floating button is enabled for a person.
func (m *Module) buttonFor(ctx context.Context, userID string, s AssistantSettings) bool {
	switch s.ButtonMode {
	case "all":
		return true
	case "groups":
		in, err := m.inAnyGroup(ctx, userID, s.ButtonGroups)
		return err == nil && in
	}
	return false
}

func (m *Module) assistantState(w http.ResponseWriter, r *http.Request) {
	if closedInTenants(w, r) {
		return
	}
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
	s, err := m.assistantSettings(ctx, nil)
	if err != nil {
		platform.Error(w, 500, "Could not read the assistant settings")
		return
	}
	prefs := m.prefs(ctx, u.ID)
	hasUse := m.HasRight != nil && m.HasRight(ctx, u.ID, RightUse)
	out := AssistantState{KillSwitch: p.KillSwitch, Settings: s, Prefs: prefs, ActEnabled: p.ActEnabled, RetentionDays: p.RetentionDays, Digests: p.Digests, Knowledge: p.Knowledge,
		Admin: u.Role == "admin", Providers: []AssistantProvider{}}
	out.Temporary = m.temporaryAllowed(ctx)
	out.CanAct = p.ActEnabled && m.HasRight != nil && m.HasRight(ctx, u.ID, RightAct)
	switch {
	case p.KillSwitch:
		out.Why = "The kill switch in Artificial Intelligence → Policy stops all AI"
	case !hasUse:
		out.Why = "The assistant needs the Use AI right; ask an administrator to grant it"
	default:
		out.CanUse = true
	}
	if out.CanUse {
		out.ButtonEnabled = m.buttonFor(ctx, u.ID, s)
		out.Providers, out.Provider, out.Model = m.assistantProviders(ctx, u, prefs)
		if out.Provider == "" {
			out.Why = "No provider is available to you: add a local provider, or ask an administrator to enable one"
		}
	}
	if u.Role == "admin" {
		out.Limits = m.groupLimits(ctx)
		out.Groups = m.groups(ctx)
	}
	platform.JSON(w, 200, out)
}

// AssistantSettingsInput changes the instance's assistant settings.
type AssistantSettingsInput struct {
	AssistantSettings
	Reason string `json:"reason"`
}

func (m *Module) putAssistantSettings(w http.ResponseWriter, r *http.Request) {
	if closedInTenants(w, r) || !m.admin(w, r) {
		return
	}
	var in AssistantSettingsInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.MaxRunningPerson == 0 {
		in.MaxRunningPerson = defaultAssistant.MaxRunningPerson
	}
	if in.MaxRunningTotal == 0 {
		in.MaxRunningTotal = defaultAssistant.MaxRunningTotal
	}
	switch {
	case in.MaxRunningPerson < 1 || in.MaxRunningPerson > 10:
		platform.Error(w, 400, "Replies running at once per person are 1 to 10")
		return
	case in.MaxRunningTotal < 1 || in.MaxRunningTotal > 1000:
		platform.Error(w, 400, "Replies running at once in the installation are 1 to 1,000")
		return
	case !slices.Contains([]string{"off", "all", "groups"}, in.ButtonMode):
		platform.Error(w, 400, "buttonMode is off, all or groups")
		return
	case in.TurnTokens < 1000 || in.TurnTokens > 2000000:
		platform.Error(w, 400, "The token budget per turn is 1,000 to 2,000,000")
		return
	case in.TurnTools < 0 || in.TurnTools > 50:
		platform.Error(w, 400, "Tool calls per turn are 0 to 50")
		return
	case in.ReplyTokens < 256 || in.ReplyTokens > 64000:
		platform.Error(w, 400, "A reply's tokens are 256 to 64,000")
		return
	case len(in.ButtonGroups) > 200:
		platform.Error(w, 400, "Choose at most 200 groups")
		return
	}
	if in.ButtonGroups == nil {
		in.ButtonGroups = []string{}
	}
	if in.ButtonMode != "groups" {
		in.ButtonGroups = []string{}
	} else if len(in.ButtonGroups) == 0 {
		platform.Error(w, 400, "Choose the groups that see the button")
		return
	}
	ctx := r.Context()
	u := platform.CurrentUser(r)
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the assistant settings")
		return
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `INSERT INTO ai_assistant_settings(tenant_id) VALUES($1) ON CONFLICT DO NOTHING`, tid(ctx)); err != nil {
		platform.Error(w, 500, "Could not save the assistant settings")
		return
	}
	var version int
	if err = tx.QueryRow(ctx, `SELECT version FROM ai_assistant_settings WHERE tenant_id=$1 FOR UPDATE`, tid(ctx)).Scan(&version); err != nil {
		platform.Error(w, 500, "Could not save the assistant settings")
		return
	}
	if version != in.Version {
		platform.Error(w, 409, "Someone else changed the assistant settings; reload and try again")
		return
	}
	before, _ := m.assistantSettings(ctx, tx)
	if in.ButtonMode == "groups" {
		var known int
		if err = tx.QueryRow(ctx, `SELECT count(*) FROM iam_groups WHERE tenant_id=$1 AND id::text=ANY($2)`, tid(ctx), in.ButtonGroups).Scan(&known); err != nil || known != len(in.ButtonGroups) {
			platform.Error(w, 400, "One of the groups does not exist")
			return
		}
	}
	if _, err = tx.Exec(ctx, `UPDATE ai_assistant_settings SET button_mode=$2,button_groups=$3,turn_tokens=$4,turn_tools=$5,reply_tokens=$6,redact_local=$7,
 max_running_person=$9,max_running_total=$10,version=version+1,updated_by=$8,updated_at=now() WHERE tenant_id=$1`,
		tid(ctx), in.ButtonMode, in.ButtonGroups, in.TurnTokens, in.TurnTools, in.ReplyTokens, in.RedactLocal, u.Username, in.MaxRunningPerson, in.MaxRunningTotal); err != nil {
		platform.Error(w, 500, "Could not save the assistant settings")
		return
	}
	after, _ := m.assistantSettings(ctx, tx)
	audit := func(s AssistantSettings) map[string]any {
		return map[string]any{"buttonMode": s.ButtonMode, "buttonGroups": s.ButtonGroups, "turnTokens": s.TurnTokens, "turnTools": s.TurnTools, "replyTokens": s.ReplyTokens, "redactLocal": s.RedactLocal,
			"maxRunningPerson": s.MaxRunningPerson, "maxRunningTotal": s.MaxRunningTotal}
	}
	details := audit(after)
	details["reason"] = clip(in.Reason, 300)
	if err = platform.AuditTx(ctx, tx, r, "ai.assistant.update", "ai/assistant", "success", audit(before), details); err != nil {
		platform.Error(w, 500, "Could not save the assistant settings")
		return
	}
	if err = tx.Commit(ctx); err != nil {
		platform.Error(w, 500, "Could not save the assistant settings")
		return
	}
	platform.JSON(w, 200, after)
}

func (m *Module) putAssistantPrefs(w http.ResponseWriter, r *http.Request) {
	if closedInTenants(w, r) {
		return
	}
	u, ok := m.userWithUse(w, r)
	if !ok {
		return
	}
	var in AssistantPrefs
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.Position == "" {
		in.Position = "bottom-right"
	}
	if !slices.Contains(positions, in.Position) {
		platform.Error(w, 400, "position is bottom-right or bottom-left")
		return
	}
	if len(in.HiddenPages) > 300 {
		platform.Error(w, 400, "Hide the button on at most 300 pages")
		return
	}
	pages := []string{}
	for _, p := range in.HiddenPages {
		if !pageKeyPattern.MatchString(p) {
			platform.Error(w, 400, "Name pages by their keys, such as infrastructure/containers")
			return
		}
		if !slices.Contains(pages, p) {
			pages = append(pages, p)
		}
	}
	in.HiddenPages = pages
	if in.Provider != "" {
		if p, known := llm.ProviderOf(in.Provider); !known || !p.Chat {
			platform.Error(w, 400, "Name a chat provider by its type, such as ai_ollama")
			return
		}
	}
	if in.Model != "" && !modelPattern.MatchString(in.Model) {
		platform.Error(w, 400, "Name models as the provider does, such as llama3.2")
		return
	}
	b, _ := json.Marshal(in)
	if _, err := m.DB.Exec(r.Context(), `INSERT INTO ai_assistant_prefs(tenant_id,user_id,prefs) VALUES($1,$2,$3)
 ON CONFLICT(tenant_id,user_id) DO UPDATE SET prefs=EXCLUDED.prefs,updated_at=now()`, tid(r.Context()), u.ID, b); err != nil {
		platform.Error(w, 500, "Could not save your assistant settings")
		return
	}
	platform.JSON(w, 200, m.prefs(r.Context(), u.ID))
}

// Here is what the assistant may do on a page for the caller.
type Here struct {
	Node      string `json:"node"`
	Available bool   `json:"available"`
	// Can maps each capability to whether it is allowed here.
	Can map[string]bool `json:"can"`
	// Line says it in one line, such as "Can read, cannot change here".
	Line   string `json:"line"`
	Reason string `json:"reason,omitempty"`
}

// hereLine is a page's decisions in one line of words.
func hereLine(can map[string]bool) string {
	if !can["available"] {
		return "The assistant is not available here"
	}
	reads := false
	for _, c := range []string{"read.metrics", "read.config", "read.state", "read.audit", "read.personal", "logs"} {
		reads = reads || can[c]
	}
	first := "Cannot read"
	if reads {
		first = "Can read"
	} else if can["explain"] {
		first = "Can explain"
	}
	switch {
	case can["act"]:
		return first + ", can act with approval here"
	case can["propose"]:
		return first + ", can propose changes here"
	}
	return first + ", cannot change here"
}

func (m *Module) assistantHere(w http.ResponseWriter, r *http.Request) {
	if closedInTenants(w, r) {
		return
	}
	u, ok := m.user(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	node := q.Get("node")
	kind, id := clip(q.Get("itemKind"), 60), clip(q.Get("itemId"), 200)
	decide := m.DecideFor(r.Context(), u.ID)
	out := Here{Node: node, Can: map[string]bool{}}
	for _, c := range Capabilities {
		d := decide(Question{Node: node, Capability: c, ItemKind: kind, ItemID: id})
		out.Can[c] = d.Allowed
		if c == "available" && !d.Allowed {
			out.Reason = d.Reason
		}
	}
	out.Available = out.Can["available"]
	out.Line = hereLine(out.Can)
	platform.JSON(w, 200, out)
}

// --- Conversations ---

// ConversationSummary is a conversation in a list.
type ConversationSummary struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Provider string `json:"provider"`
	Model    string `json:"model"`
	Messages int    `json:"messages"`
	Running  bool   `json:"running"`
	// Temporary keeps nothing: no memory, not in the list, deleted when left.
	Temporary bool      `json:"temporary,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// ToolUse is one tool the assistant called in a reply, without its
// arguments or result.
type ToolUse struct {
	Name    string `json:"name"`
	Title   string `json:"title,omitempty"`
	Outcome string `json:"outcome"`
	Note    string `json:"note,omitempty"`
}

// ChatMessage is one message of a conversation.
type ChatMessage struct {
	ID       int64     `json:"id"`
	Role     string    `json:"role"`
	Text     string    `json:"text"`
	Tools    []ToolUse `json:"tools,omitempty"`
	Requests []string  `json:"requests,omitempty"`
	// Page is the page a person's message was sent from, when shared.
	Page string `json:"page,omitempty"`
	// Shared says the message carried what the person previewed for help
	// (AI4); the shared parts themselves are not kept.
	Shared bool `json:"shared,omitempty"`
	// Helper names the AI helper a reply answers for (AI4), labelled AI
	// generated, with the Sources the helper read as the person.
	Helper   string       `json:"helper,omitempty"`
	Sources  []HelpSource `json:"sources,omitempty"`
	Provider string       `json:"provider,omitempty"`
	Model    string       `json:"model,omitempty"`
	Locality string       `json:"locality,omitempty"`
	// State is done, stopped or failed for a reply.
	State string `json:"state,omitempty"`
	Error string `json:"error,omitempty"`
	// Memories are what the reply read of the person's and the shared
	// memories, and what it saved, by ID: their text stays in one place.
	Memories []MemoryUse `json:"memories,omitempty"`
	// Masked counts values redaction replaced in this turn.
	Masked int   `json:"masked,omitempty"`
	Tokens int64 `json:"tokens,omitempty"`
	// CostUSD is what a reply's calls cost, when its model has a price.
	CostUSD   *float64  `json:"costUsd,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
}

// Conversation is a conversation with its messages and the requests its
// replies opened, with their live state.
type Conversation struct {
	ConversationSummary
	Messages []ChatMessage `json:"messages"`
	Requests []RequestView `json:"requests"`
	// Memories are those the replies name, as they are now.
	Memories []Memory `json:"memories"`
}

func sealID(tenant int64, userID, convID string) string {
	return fmt.Sprintf("%d/%s/%s", tenant, userID, convID)
}

func (m *Module) seal(ctx context.Context, userID, convID, plain string) string {
	return m.Vault.SealFor(sealPurpose, sealID(tid(ctx), userID, convID), plain)
}

func (m *Module) open(ctx context.Context, userID, convID, sealed string) (string, bool) {
	if sealed == "" {
		return "", true
	}
	plain, legacy, err := m.Vault.OpenFor(sealPurpose, sealID(tid(ctx), userID, convID), sealed)
	if err != nil || legacy {
		return "", false
	}
	return plain, true
}

// conversations lists a person's conversations, newest first.
func (m *Module) conversations(ctx context.Context, userID string) ([]ConversationSummary, error) {
	rows, err := m.DB.Query(ctx, `SELECT c.id::text,c.title,c.provider,c.model,c.messages,c.created_at,c.updated_at,
 EXISTS(SELECT 1 FROM ai_turns t WHERE t.conversation_id=c.id AND t.state='running')
 FROM ai_conversations c WHERE c.tenant_id=$1 AND c.user_id=$2 AND NOT c.temporary ORDER BY c.updated_at DESC LIMIT 500`, tid(ctx), userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ConversationSummary{}
	for rows.Next() {
		var c ConversationSummary
		var title string
		if err := rows.Scan(&c.ID, &title, &c.Provider, &c.Model, &c.Messages, &c.CreatedAt, &c.UpdatedAt, &c.Running); err != nil {
			return nil, err
		}
		c.Title, _ = m.open(ctx, userID, c.ID, title)
		if c.Title == "" {
			c.Title = "New conversation"
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// conversation reads one of a person's conversations; another person's,
// administrators' included, is not found.
func (m *Module) conversation(ctx context.Context, userID, id string, limit int) (Conversation, error) {
	var c Conversation
	var title string
	err := m.DB.QueryRow(ctx, `SELECT c.id::text,c.title,c.provider,c.model,c.messages,c.created_at,c.updated_at,c.temporary,
 EXISTS(SELECT 1 FROM ai_turns t WHERE t.conversation_id=c.id AND t.state='running')
 FROM ai_conversations c WHERE c.tenant_id=$1 AND c.user_id=$2 AND c.id::text=$3`, tid(ctx), userID, id).
		Scan(&c.ID, &title, &c.Provider, &c.Model, &c.ConversationSummary.Messages, &c.CreatedAt, &c.UpdatedAt, &c.Temporary, &c.Running)
	if err != nil {
		return c, err
	}
	c.Title, _ = m.open(ctx, userID, c.ID, title)
	if c.Title == "" {
		c.Title = "New conversation"
	}
	c.Messages, err = m.messages(ctx, userID, c.ID, limit)
	if err != nil {
		return c, err
	}
	c.Requests = m.conversationRequests(ctx, userID, c.ID)
	c.Memories = m.conversationMemories(ctx, userID, c.Messages)
	return c, nil
}

// messages are a conversation's last messages, oldest first.
func (m *Module) messages(ctx context.Context, userID, convID string, limit int) ([]ChatMessage, error) {
	rows, err := m.DB.Query(ctx, `SELECT id,role,content,created_at FROM (SELECT id,role,content,created_at FROM ai_conversation_messages
 WHERE tenant_id=$1 AND conversation_id::text=$2 AND user_id=$3 ORDER BY id DESC LIMIT $4) t ORDER BY id`, tid(ctx), convID, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ChatMessage{}
	for rows.Next() {
		var id int64
		var role, sealed string
		var at time.Time
		if err := rows.Scan(&id, &role, &sealed, &at); err != nil {
			return nil, err
		}
		plain, ok := m.open(ctx, userID, convID, sealed)
		msg := ChatMessage{}
		if !ok || json.Unmarshal([]byte(plain), &msg) != nil {
			msg = ChatMessage{Text: "This message cannot be opened.", State: "failed"}
		}
		msg.ID, msg.Role, msg.CreatedAt = id, role, at
		out = append(out, msg)
	}
	return out, rows.Err()
}

// conversationRequests are the propose and act requests a conversation's
// replies opened, newest first.
func (m *Module) conversationRequests(ctx context.Context, userID, convID string) []RequestView {
	out := []RequestView{}
	rows, err := m.DB.Query(ctx, `SELECT id::text FROM ai_requests WHERE tenant_id=$1 AND user_id=$2 AND principal_kind='assistant' AND principal_id=$3
 ORDER BY created_at DESC LIMIT 50`, tid(ctx), userID, convID)
	if err != nil {
		return out
	}
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	for _, id := range ids {
		if v, err := m.Request(ctx, userID, id); err == nil {
			v.Result = nil
			out = append(out, v)
		}
	}
	return out
}

// addMessage stores a message, sealed for its person and conversation.
func (m *Module) addMessage(ctx context.Context, userID, convID string, msg ChatMessage) (int64, error) {
	b, _ := json.Marshal(msg)
	var id int64
	err := m.DB.QueryRow(context.WithoutCancel(ctx), `WITH ins AS (INSERT INTO ai_conversation_messages(tenant_id,conversation_id,user_id,role,content)
 VALUES($1,$2::uuid,$3,$4,$5) RETURNING id) UPDATE ai_conversations SET messages=messages+1,updated_at=now() WHERE id=$2::uuid AND user_id=$3 RETURNING (SELECT id FROM ins)`,
		tid(ctx), convID, userID, msg.Role, m.seal(ctx, userID, convID, string(b))).Scan(&id)
	return id, err
}

// maxConversations is how many conversations a person keeps at once.
const maxConversations = 500

func (m *Module) listConversations(w http.ResponseWriter, r *http.Request) {
	if closedInTenants(w, r) {
		return
	}
	u, ok := m.user(w, r)
	if !ok {
		return
	}
	list, err := m.conversations(r.Context(), u.ID)
	if err != nil {
		platform.Error(w, 500, "Could not read your conversations")
		return
	}
	platform.JSON(w, 200, list)
}

// ConversationInput starts a conversation.
type ConversationInput struct {
	Temporary bool `json:"temporary,omitempty"`
}

func (m *Module) createConversation(w http.ResponseWriter, r *http.Request) {
	if closedInTenants(w, r) {
		return
	}
	u, ok := m.userWithUse(w, r)
	if !ok {
		return
	}
	var in ConversationInput
	if r.ContentLength != 0 && !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	if in.Temporary && !m.temporaryAllowed(ctx) {
		platform.Error(w, 403, "Temporary conversations are off here")
		return
	}
	// A temporary conversation left behind ends with the next one.
	if rows, err := m.DB.Query(ctx, `SELECT id::text FROM ai_conversations c WHERE tenant_id=$1 AND user_id=$2 AND temporary AND NOT EXISTS(SELECT 1 FROM ai_turns t WHERE t.conversation_id=c.id AND t.state='running')`, tid(ctx), u.ID); err == nil {
		old, _ := pgx.CollectRows(rows, pgx.RowTo[string])
		for _, id := range old {
			_, _ = m.clear(ctx, u.ID, id)
		}
	}
	var n int
	if err := m.DB.QueryRow(ctx, `SELECT count(*) FROM ai_conversations WHERE tenant_id=$1 AND user_id=$2`, tid(ctx), u.ID).Scan(&n); err != nil {
		platform.Error(w, 500, "Could not start a conversation")
		return
	}
	if n >= maxConversations {
		platform.Error(w, 409, "You keep 500 conversations at most; clear some first")
		return
	}
	id := newID()
	if _, err := m.DB.Exec(ctx, `INSERT INTO ai_conversations(id,tenant_id,user_id,temporary) VALUES($1::uuid,$2,$3,$4)`, id, tid(ctx), u.ID, in.Temporary); err != nil {
		platform.Error(w, 500, "Could not start a conversation")
		return
	}
	c, err := m.conversation(ctx, u.ID, id, 1)
	if err != nil {
		platform.Error(w, 500, "Could not start a conversation")
		return
	}
	platform.JSON(w, 201, c.ConversationSummary)
}

func (m *Module) getConversation(w http.ResponseWriter, r *http.Request) {
	if closedInTenants(w, r) {
		return
	}
	u, ok := m.user(w, r)
	if !ok {
		return
	}
	c, err := m.conversation(r.Context(), u.ID, r.PathValue("id"), 200)
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 404, "Conversation not found")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not read the conversation")
		return
	}
	platform.JSON(w, 200, c)
}

// ConversationExport is a conversation as its person downloads it.
type ConversationExport struct {
	Kind       string        `json:"kind"`
	ExportedAt time.Time     `json:"exportedAt"`
	Title      string        `json:"title"`
	CreatedAt  time.Time     `json:"createdAt"`
	Messages   []ChatMessage `json:"messages"`
	Requests   []RequestView `json:"requests"`
}

func (m *Module) exportConversation(w http.ResponseWriter, r *http.Request) {
	if closedInTenants(w, r) {
		return
	}
	u, ok := m.user(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	c, err := m.conversation(ctx, u.ID, r.PathValue("id"), 100000)
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 404, "Conversation not found")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not read the conversation")
		return
	}
	_ = platform.WriteAudit(context.WithoutCancel(ctx), m.DB, platform.AuditEntry{Actor: u.Username, ActorID: u.ID, Action: "ai.assistant.export",
		Resource: "ai/assistant/" + c.ID, Outcome: "success", Details: map[string]any{"messages": len(c.Messages)}})
	w.Header().Set("Content-Disposition", `attachment; filename="conversation-`+c.ID[:8]+`.json"`)
	w.Header().Set("Cache-Control", "no-store")
	platform.JSON(w, 200, ConversationExport{Kind: "AIConversation", ExportedAt: m.now().UTC(), Title: c.Title, CreatedAt: c.CreatedAt, Messages: c.Messages, Requests: c.Requests})
}

// clear deletes a person's conversations (all, or one): a running reply
// is stopped first, and requests its replies opened that still wait for an
// Approval are cancelled, so nothing approved later runs unseen.
func (m *Module) clear(ctx context.Context, userID, id string) (int64, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text FROM ai_conversations WHERE tenant_id=$1 AND user_id=$2 AND ($3='' OR id::text=$3)`, tid(ctx), userID, id)
	if err != nil {
		return 0, err
	}
	var ids []string
	for rows.Next() {
		var c string
		if rows.Scan(&c) == nil {
			ids = append(ids, c)
		}
	}
	rows.Close()
	if len(ids) == 0 {
		return 0, pgx.ErrNoRows
	}
	_, _ = m.DB.Exec(ctx, `UPDATE ai_turns SET stop_requested=true WHERE tenant_id=$1 AND user_id=$2 AND conversation_id::text=ANY($3) AND state='running'`, tid(ctx), userID, ids)
	m.cancelWaiting(ctx, userID, ids, "The assistant conversation was cleared")
	tag, err := m.DB.Exec(ctx, `DELETE FROM ai_conversations WHERE tenant_id=$1 AND user_id=$2 AND id::text=ANY($3)`, tid(ctx), userID, ids)
	if err != nil {
		return 0, err
	}
	// Unsent previews go with the conversations they were for.
	_, _ = m.DB.Exec(ctx, `DELETE FROM ai_help_shares WHERE tenant_id=$1 AND user_id=$2`, tid(ctx), userID)
	return tag.RowsAffected(), nil
}

// cancelWaiting cancels the waiting requests of conversations (or of the
// given request IDs when conversations is nil) and their Approvals.
func (m *Module) cancelWaiting(ctx context.Context, userID string, conversations []string, why string) {
	m.cancelRequests(ctx, `SELECT id::text FROM ai_requests WHERE tenant_id=$1 AND user_id=$2 AND principal_kind='assistant' AND principal_id=ANY($3) AND state='waiting'`, userID, conversations, why)
}

func (m *Module) cancelRequests(ctx context.Context, query, userID string, arg []string, why string) {
	ctx = context.WithoutCancel(ctx)
	rows, err := m.DB.Query(ctx, query, tid(ctx), userID, arg)
	if err != nil {
		return
	}
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	for _, id := range ids {
		tag, err := m.DB.Exec(ctx, `UPDATE ai_requests SET state='cancelled',error=$2,finished_at=now() WHERE id::text=$1 AND state='waiting'`, id, clip(why, 300))
		if err == nil && tag.RowsAffected() > 0 && m.CloseApprovals != nil {
			m.CloseApprovals(ctx, ApprovalKind, id)
		}
	}
}

func (m *Module) clearConversation(w http.ResponseWriter, r *http.Request) {
	m.clearHTTP(w, r, r.PathValue("id"))
}

func (m *Module) clearAll(w http.ResponseWriter, r *http.Request) {
	m.clearHTTP(w, r, "")
}

func (m *Module) clearHTTP(w http.ResponseWriter, r *http.Request, id string) {
	if closedInTenants(w, r) {
		return
	}
	u, ok := m.user(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	n, err := m.clear(ctx, u.ID, id)
	if errors.Is(err, pgx.ErrNoRows) {
		if id == "" {
			platform.JSON(w, 200, map[string]any{"cleared": 0})
			return
		}
		platform.Error(w, 404, "Conversation not found")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not clear the conversation")
		return
	}
	resource := "ai/assistant"
	if id != "" {
		resource += "/" + id
	}
	_ = platform.WriteAudit(context.WithoutCancel(ctx), m.DB, platform.AuditEntry{Actor: u.Username, ActorID: u.ID, Action: "ai.assistant.clear",
		Resource: resource, Outcome: "success", Details: map[string]any{"conversations": n}})
	platform.JSON(w, 200, map[string]any{"cleared": n})
}

func (m *Module) stopTurn(w http.ResponseWriter, r *http.Request) {
	if closedInTenants(w, r) {
		return
	}
	u, ok := m.user(w, r)
	if !ok {
		return
	}
	tag, err := m.DB.Exec(r.Context(), `UPDATE ai_turns SET stop_requested=true WHERE tenant_id=$1 AND user_id=$2 AND conversation_id::text=$3 AND state='running'`,
		tid(r.Context()), u.ID, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 500, "Could not stop the reply")
		return
	}
	platform.JSON(w, 200, map[string]any{"stopping": tag.RowsAffected() > 0})
}

// turnStale is how long a running turn may go without its watcher's
// heartbeat before the sweep ends it: its replica stopped.
var turnStale = 90 * time.Second

// SweepAssistant deletes conversations idle longer than the policy keeps
// them and memories past their time, then ends stale turns.
func (m *Module) SweepAssistant(ctx context.Context) {
	_, _ = m.DB.Exec(ctx, `DELETE FROM ai_conversations c WHERE c.updated_at < now() - make_interval(days =>
 COALESCE((SELECT p.retention_days FROM ai_policy p WHERE p.tenant_id=c.tenant_id),90))`)
	m.sweepMemory(ctx)
	m.sweepTurns(ctx)
}

// sweepTurns ends turns whose heartbeat stopped (a replica that stopped
// mid-reply), cancelling the requests they opened, and drops expired
// budget reservations.
func (m *Module) sweepTurns(ctx context.Context) {
	rows, err := m.DB.Query(ctx, `UPDATE ai_turns SET state='failed',error='The reply was interrupted',finished_at=now()
 WHERE state='running' AND heartbeat_at < now() - make_interval(secs => $1) RETURNING id::text`, turnStale.Seconds())
	if err == nil {
		var ids []string
		for rows.Next() {
			var id string
			if rows.Scan(&id) == nil {
				ids = append(ids, id)
			}
		}
		rows.Close()
		for _, id := range ids {
			m.cancelTurnRequests(ctx, "", id, "The reply that opened it was interrupted")
		}
	}
	_, _ = m.DB.Exec(ctx, `DELETE FROM ai_reservations WHERE expires_at < now()`)
}

// WatchAssistant sweeps stale turns every minute and old conversations
// every hour (on the leader).
func (m *Module) WatchAssistant(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for i := 0; ; i++ {
		if i%60 == 0 {
			m.SweepAssistant(ctx)
			m.SweepShares(ctx)
		} else {
			m.sweepTurns(ctx)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// cancelTurnRequests cancels the waiting requests a turn opened, found by
// the turn in the database (each request names its turn when it is
// opened), so none is missed whatever the turn's own memory holds.
func (m *Module) cancelTurnRequests(ctx context.Context, userID, turnID, why string) {
	m.cancelRequests(ctx, `SELECT id::text FROM ai_requests WHERE tenant_id=$1 AND ($2='' OR user_id=$2) AND principal_kind='assistant' AND turn_id=ANY($3) AND state='waiting'`, userID, []string{turnID}, why)
}

// --- Group and instance limits ---

func (m *Module) groupLimits(ctx context.Context) []GroupLimit {
	out := []GroupLimit{}
	rows, err := m.DB.Query(ctx, `SELECT l.group_id,COALESCE(g.name,''),l.monthly_micros,l.monthly_tokens FROM ai_group_limits l
 LEFT JOIN iam_groups g ON g.id::text=l.group_id WHERE l.tenant_id=$1 ORDER BY l.group_id<>'' ,lower(COALESCE(g.name,''))`, tid(ctx))
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var l GroupLimit
		var micros *int64
		if rows.Scan(&l.GroupID, &l.GroupName, &micros, &l.Tokens) != nil {
			continue
		}
		if micros != nil {
			usd := float64(*micros) / 1e6
			l.CapUSD = &usd
		}
		out = append(out, l)
	}
	return out
}

func (m *Module) putGroupLimit(w http.ResponseWriter, r *http.Request) {
	if closedInTenants(w, r) || !m.admin(w, r) {
		return
	}
	var in GroupLimit
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	if in.GroupID != "" {
		var n int
		if err := m.DB.QueryRow(ctx, `SELECT count(*) FROM iam_groups WHERE tenant_id=$1 AND id::text=$2`, tid(ctx), in.GroupID).Scan(&n); err != nil || n == 0 {
			platform.Error(w, 400, "The group does not exist")
			return
		}
	}
	var micros *int64
	if in.CapUSD != nil {
		if *in.CapUSD < 0 || *in.CapUSD > 1e7 {
			platform.Error(w, 400, "A cap is 0 to 10,000,000 US dollars")
			return
		}
		v := int64(*in.CapUSD * 1e6)
		micros = &v
	}
	if in.Tokens != nil && *in.Tokens < 0 {
		platform.Error(w, 400, "A token budget is 0 or more")
		return
	}
	u := platform.CurrentUser(r)
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the limit")
		return
	}
	defer tx.Rollback(ctx)
	if micros == nil && in.Tokens == nil {
		_, err = tx.Exec(ctx, `DELETE FROM ai_group_limits WHERE tenant_id=$1 AND group_id=$2`, tid(ctx), in.GroupID)
	} else {
		_, err = tx.Exec(ctx, `INSERT INTO ai_group_limits(tenant_id,group_id,monthly_micros,monthly_tokens,updated_by) VALUES($1,$2,$3,$4,$5)
 ON CONFLICT(tenant_id,group_id) DO UPDATE SET monthly_micros=EXCLUDED.monthly_micros,monthly_tokens=EXCLUDED.monthly_tokens,updated_by=EXCLUDED.updated_by,updated_at=now()`,
			tid(ctx), in.GroupID, micros, in.Tokens, u.Username)
	}
	if err == nil {
		scope := "group"
		if in.GroupID == "" {
			scope = "instance"
		}
		err = platform.AuditTx(ctx, tx, r, "ai.limits.update", "ai/limits/"+scope, "success", nil,
			map[string]any{"scope": scope, "group": in.GroupID, "capUsd": in.CapUSD, "tokens": in.Tokens})
	}
	if err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		platform.Error(w, 500, "Could not save the limit")
		return
	}
	platform.JSON(w, 200, m.groupLimits(ctx))
}

// chargeShared refuses an assistant call once a group the person is in, or
// the whole instance, would go over its limit this month, counting what
// calls still running reserved. Use outside Flows counts (Flows have their
// own workspace and instance limits). The check and the reservation are one
// transaction under a lock per tenant, so calls at once cannot all pass on
// the same remainder. It fails closed. release drops the reservation, once
// the call's real use is recorded.
func (m *Module) chargeShared(ctx context.Context, userID string, priced bool, tokens, micros int64) (release func(), err error) {
	release = func() {}
	unavailable := refuse("policy unavailable", "the AI limits could not be read, so nothing is sent")
	groups, err := m.groupsOf(ctx, userID)
	if err != nil {
		return release, unavailable
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return release, unavailable
	}
	defer tx.Rollback(context.WithoutCancel(ctx))
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, fmt.Sprint("ai_shared_budget:", tid(ctx))); err != nil {
		return release, unavailable
	}
	rows, err := tx.Query(ctx, `SELECT group_id,monthly_micros,monthly_tokens FROM ai_group_limits WHERE tenant_id=$1 AND (group_id='' OR group_id=ANY($2))`, tid(ctx), groups)
	if err != nil {
		return release, unavailable
	}
	type lim struct {
		group          string
		micros, tokens *int64
	}
	var limits []lim
	for rows.Next() {
		var l lim
		if err := rows.Scan(&l.group, &l.micros, &l.tokens); err != nil {
			rows.Close()
			return release, unavailable
		}
		limits = append(limits, l)
	}
	rows.Close()
	if rows.Err() != nil {
		return release, unavailable
	}
	if len(limits) == 0 {
		return release, nil
	}
	for _, l := range limits {
		scope, policy := "your group", "group limit"
		if l.group == "" {
			scope, policy = "this instance", "instance limit"
		}
		if l.micros != nil && !priced {
			return release, refuse(policy, "a spending cap applies to %s, and this model has no price, so its cost could not be counted; an administrator can price it in Artificial Intelligence → Usage", scope)
		}
		usage := `SELECT COALESCE(sum(cost_micros),0),COALESCE(sum(input_tokens+output_tokens+cache_read_tokens+cache_write_tokens),0) FROM ai_user_usage
 WHERE tenant_id=$1 AND month=$2 AND feature<>'flows'`
		held := `SELECT COALESCE(sum(micros),0),COALESCE(sum(tokens),0) FROM ai_reservations WHERE tenant_id=$1 AND expires_at>now() AND $2::date IS NOT NULL`
		args := []any{tid(ctx), monthOf(m.now())}
		if l.group != "" {
			in := ` AND user_id IN (SELECT user_id::text FROM iam_group_members WHERE tenant_id=$1 AND group_id::text=$3)`
			usage += in
			held += in
			args = append(args, l.group)
		}
		var spent, used, heldMicros, heldTokens int64
		if err := tx.QueryRow(ctx, usage, args...).Scan(&spent, &used); err != nil {
			return release, unavailable
		}
		if err := tx.QueryRow(ctx, held, args...).Scan(&heldMicros, &heldTokens); err != nil {
			return release, unavailable
		}
		if l.micros != nil {
			if spent >= *l.micros {
				return release, refuse(policy, "%s has spent its $%.2f for AI this month; an administrator can raise it on the AI Assistant page", scope, float64(*l.micros)/1e6)
			}
			if spent+heldMicros+micros > *l.micros {
				return release, refuse(policy, "%s has too little of its $%.2f for AI left this month for this reply, counting replies still being written", scope, float64(*l.micros)/1e6)
			}
		}
		if l.tokens != nil {
			if used >= *l.tokens {
				return release, refuse(policy, "%s has used its %d AI tokens this month; an administrator can raise it on the AI Assistant page", scope, *l.tokens)
			}
			if used+heldTokens+tokens > *l.tokens {
				return release, refuse(policy, "%s has too few of its %d AI tokens left this month for this reply, counting replies still being written", scope, *l.tokens)
			}
		}
	}
	id := newID()
	if _, err := tx.Exec(ctx, `INSERT INTO ai_reservations(id,tenant_id,user_id,tokens,micros,expires_at) VALUES($1::uuid,$2,$3,$4,$5,now()+interval '10 minutes')`,
		id, tid(ctx), userID, tokens, micros); err != nil {
		return release, unavailable
	}
	if err := tx.Commit(ctx); err != nil {
		return release, unavailable
	}
	return func() {
		_, _ = m.DB.Exec(context.WithoutCancel(ctx), `DELETE FROM ai_reservations WHERE id=$1::uuid`, id)
	}, nil
}

// --- Redaction test ---

// RedactionTest is sample text to mask with a provider's rules.
type RedactionTest struct {
	Provider string `json:"provider"`
	Text     string `json:"text"`
}

// RedactionResult is the masked text and how many values of each kind
// were masked.
type RedactionResult struct {
	Text   string         `json:"text"`
	Counts map[string]int `json:"counts"`
	// Applies says redaction applies to the provider's calls at all.
	Applies bool `json:"applies"`
}

// redactionFor is the redaction a provider's calls get: its own rules or
// the instance's, for cloud providers, and for local ones only when an
// administrator turned that on.
func (m *Module) redactionFor(ctx context.Context, pp ProviderPolicy, p Policy, s AssistantSettings) (Redaction, bool) {
	rules := p.Redaction
	if pp.Redaction != nil {
		rules = *pp.Redaction
	}
	return rules, !isLocal(pp) || s.RedactLocal
}

func (m *Module) testRedaction(w http.ResponseWriter, r *http.Request) {
	if closedInTenants(w, r) {
		return
	}
	if !m.manager(r) {
		platform.Error(w, 403, "Testing redaction needs Manage AI or administrator")
		return
	}
	var in RedactionTest
	if !platform.Decode(w, r, &in) {
		return
	}
	if len(in.Text) > 64<<10 {
		platform.Error(w, 400, "Test at most 64 KB of text")
		return
	}
	ctx := r.Context()
	p, err := m.policy(ctx, nil)
	if err != nil {
		platform.Error(w, 500, "Could not read the AI policy")
		return
	}
	s, _ := m.assistantSettings(ctx, nil)
	pp := ProviderPolicy{Provider: in.Provider}
	if in.Provider != "" {
		if pp, err = m.providerPolicy(ctx, in.Provider); err != nil {
			platform.Error(w, 400, "Name a provider by its type, such as ai_anthropic")
			return
		}
	}
	rules, applies := m.redactionFor(ctx, pp, p, s)
	red := NewRedactor(rules, nil)
	out := RedactionResult{Text: red.Mask(in.Text), Counts: red.Counts, Applies: applies}
	platform.JSON(w, 200, out)
}
