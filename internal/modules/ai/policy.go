package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"wemanageit/internal/modules/flows/llm"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// Redaction is what is masked before text goes to a cloud provider. Later
// phases (the assistant, helpers) apply it; AI1 stores and edits it.
type Redaction struct {
	Secrets   bool `json:"secrets"`
	Tokens    bool `json:"tokens"`
	IPs       bool `json:"ips"`
	Hostnames bool `json:"hostnames"`
	Emails    bool `json:"emails"`
	// Patterns are an administrator's own regular expressions.
	Patterns []string `json:"patterns"`
}

// defaultRedaction masks everything (decision 7).
var defaultRedaction = Redaction{Secrets: true, Tokens: true, IPs: true, Hostnames: true, Emails: true, Patterns: []string{}}

// Policy is a tenant's AI policy.
type Policy struct {
	// KillSwitch stops every AI call and all AI MCP access at once.
	KillSwitch bool       `json:"killSwitch"`
	KillReason string     `json:"killReason"`
	KillBy     string     `json:"killBy"`
	KillAt     *time.Time `json:"killAt"`
	// FlowsMode is policy (Flows' AI calls follow this policy like every
	// other AI call) or credentials (Flows keep using their workspace
	// Credentials as before this policy existed; the kill switch still
	// applies).
	FlowsMode string `json:"flowsMode"`
	// FlowsNotice is pending until an administrator answers the one-time
	// notice about Flows.
	FlowsNotice string    `json:"flowsNotice"`
	Redaction   Redaction `json:"redaction"`
	// ActEnabled is the act tier: off until an administrator enables it.
	ActEnabled bool `json:"actEnabled"`
	// RetentionDays is how long conversations are kept (the assistant, AI3).
	RetentionDays int `json:"retentionDays"`
	// ErrorHelp is the Help with AI button on errors and failed work (AI4):
	// off until an administrator turns it on.
	ErrorHelp bool `json:"errorHelp"`
	// ContainerLogs lets AI read container and Observe logs at all (AI4):
	// off until an administrator turns it on; rules then decide where.
	ContainerLogs bool `json:"containerLogs"`
	// LogLines, LogMinutes and LogReadsPerHour bound what one log read for
	// AI takes: lines, the time window before now, and reads per person.
	LogLines        int `json:"logLines"`
	LogMinutes      int `json:"logMinutes"`
	LogReadsPerHour int `json:"logReadsPerHour"`
	// Helpers turns each AI helper on (helpers.go); every one is off until
	// an administrator turns it on.
	Helpers map[string]bool `json:"helpers"`
	// Digests lets people schedule an ops digest (AI4); off by default.
	Digests bool `json:"digests"`
	// Knowledge turns the Knowledge store on (knowledge.go); Embedder is
	// local (built in, nothing leaves Core) or a provider type, with Model.
	Knowledge         bool   `json:"knowledge"`
	KnowledgeEmbedder string `json:"knowledgeEmbedder"`
	KnowledgeModel    string `json:"knowledgeModel"`
	Version           int    `json:"version"`
	UpdatedBy         string `json:"updatedBy"`
}

// ProviderPolicy is one provider's policy.
type ProviderPolicy struct {
	Provider string `json:"provider"`
	// CloudMode is none (the default), all, or groups.
	CloudMode string   `json:"cloudMode"`
	Groups    []string `json:"groups"`
	// KeyMode is per_user (default), global, group or disabled.
	KeyMode string `json:"keyMode"`
	// Endpoint is a local or compatible provider's address; cloud providers
	// always use their own.
	Endpoint      string `json:"endpoint"`
	EndpointLocal bool   `json:"endpointLocal"`
	// Redaction overrides the instance's for this provider; nil inherits.
	Redaction    *Redaction `json:"redaction"`
	Models       []string   `json:"models"`
	DefaultModel string     `json:"defaultModel"`
	// AllowTenants lets tenants' work (their Flows) use the provider as the
	// platform's policy allows it; off by default. Until the AI area opens
	// inside tenants, tenants follow the platform's policy.
	AllowTenants bool   `json:"allowTenants"`
	Version      int    `json:"version"`
	UpdatedBy    string `json:"updatedBy"`
}

// Key modes.
const (
	KeyPerUser  = "per_user"
	KeyGlobal   = "global"
	KeyGroup    = "group"
	KeyDisabled = "disabled"
)

var keyModes = []string{KeyPerUser, KeyGlobal, KeyGroup, KeyDisabled}
var cloudModes = []string{"none", "all", "groups"}

// localKinds are the provider types whose address an administrator sets
// and that may run on the private network.
var localKinds = []string{"ai_ollama", "ai_openai_compatible"}

// LocalCapable says a provider type can be local.
func LocalCapable(provider string) bool { return slices.Contains(localKinds, provider) }

func tid(ctx context.Context) int64 { return int64(tenant.Of(ctx)) }

// policy reads the tenant's policy. Reading never writes: a tenant with no
// row yet has the defaults (version 1, as the row ensurePolicy creates).
func (m *Module) policy(ctx context.Context, q querier) (Policy, error) {
	if q == nil {
		q = m.DB
	}
	t := tid(ctx)
	var p Policy
	var red, helpers []byte
	err := q.QueryRow(ctx, `SELECT kill_switch,kill_reason,kill_by,kill_at,flows_mode,flows_notice,redaction,act_enabled,retention_days,error_help,container_logs,log_lines,log_minutes,log_reads_per_hour,helpers,digests,knowledge,knowledge_embedder,knowledge_model,version,updated_by
 FROM ai_policy WHERE tenant_id=$1`, t).Scan(&p.KillSwitch, &p.KillReason, &p.KillBy, &p.KillAt, &p.FlowsMode, &p.FlowsNotice, &red, &p.ActEnabled, &p.RetentionDays, &p.ErrorHelp, &p.ContainerLogs, &p.LogLines, &p.LogMinutes, &p.LogReadsPerHour, &helpers, &p.Digests, &p.Knowledge, &p.KnowledgeEmbedder, &p.KnowledgeModel, &p.Version, &p.UpdatedBy)
	if errors.Is(err, pgx.ErrNoRows) {
		return Policy{FlowsMode: "policy", FlowsNotice: "pending", Redaction: defaultRedaction, RetentionDays: 90, LogLines: 200, LogMinutes: 60, LogReadsPerHour: 30, Helpers: map[string]bool{}, KnowledgeEmbedder: "local", Version: 1}, nil
	}
	if err != nil {
		return Policy{}, err
	}
	p.Redaction = defaultRedaction
	_ = json.Unmarshal(red, &p.Redaction)
	p.Helpers = map[string]bool{}
	_ = json.Unmarshal(helpers, &p.Helpers)
	if p.Redaction.Patterns == nil {
		p.Redaction.Patterns = []string{}
	}
	return p, nil
}

// ensurePolicy creates the tenant's policy row for a writer, inside its
// transaction.
func ensurePolicy(ctx context.Context, q querier) error {
	_, err := q.Exec(ctx, `INSERT INTO ai_policy(tenant_id) VALUES($1) ON CONFLICT DO NOTHING`, tid(ctx))
	return err
}

type querier interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// providerPolicy reads one provider's policy; a provider nobody set has
// the defaults: no cloud use, per-user keys, its own address.
func (m *Module) providerPolicy(ctx context.Context, provider string) (ProviderPolicy, error) {
	all, err := m.providerPolicies(ctx)
	if err != nil {
		return ProviderPolicy{}, err
	}
	for _, p := range all {
		if p.Provider == provider {
			return p, nil
		}
	}
	return ProviderPolicy{}, fmt.Errorf("%s is not an AI provider", provider)
}

// providerPolicies reads every provider's policy, in the providers' order.
func (m *Module) providerPolicies(ctx context.Context) ([]ProviderPolicy, error) {
	rows, err := m.DB.Query(ctx, `SELECT provider,cloud_mode,groups,key_mode,endpoint,endpoint_local,redaction,models,default_model,allow_tenants,version,updated_by
 FROM ai_providers WHERE tenant_id=$1`, tid(ctx))
	if err != nil {
		return nil, err
	}
	stored := map[string]ProviderPolicy{}
	for rows.Next() {
		var p ProviderPolicy
		var red []byte
		if err := rows.Scan(&p.Provider, &p.CloudMode, &p.Groups, &p.KeyMode, &p.Endpoint, &p.EndpointLocal, &red, &p.Models, &p.DefaultModel, &p.AllowTenants, &p.Version, &p.UpdatedBy); err != nil {
			rows.Close()
			return nil, err
		}
		if len(red) > 0 && string(red) != "null" {
			r := defaultRedaction
			if json.Unmarshal(red, &r) == nil {
				if r.Patterns == nil {
					r.Patterns = []string{}
				}
				p.Redaction = &r
			}
		}
		stored[p.Provider] = p
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]ProviderPolicy, 0, len(llm.Providers))
	for _, prov := range llm.Providers {
		p, ok := stored[prov.Name]
		if !ok {
			p = ProviderPolicy{Provider: prov.Name, CloudMode: "none", KeyMode: KeyPerUser}
			if LocalCapable(prov.Name) && prov.BaseURL != "" {
				// Ollama's own default address is this machine.
				p.Endpoint, p.EndpointLocal = prov.BaseURL, true
			}
		}
		if p.Groups == nil {
			p.Groups = []string{}
		}
		if p.Models == nil {
			p.Models = []string{}
		}
		out = append(out, p)
	}
	return out, nil
}

// endpointOf is where a provider's calls go under its policy: a local or
// compatible provider's address, or the provider's own fixed address.
func endpointOf(p ProviderPolicy) string {
	prov, _ := llm.ProviderOf(p.Provider)
	if LocalCapable(p.Provider) {
		return strings.TrimRight(p.Endpoint, "/")
	}
	return strings.TrimRight(prov.BaseURL, "/")
}

// isLocal says a provider's calls stay on the private network: only
// local-capable providers whose address an administrator saved as private.
func isLocal(p ProviderPolicy) bool {
	return LocalCapable(p.Provider) && p.EndpointLocal && p.Endpoint != ""
}

// Locality is "local" or "cloud", as the pages show it in text.
func locality(p ProviderPolicy) string {
	if isLocal(p) {
		return "local"
	}
	return "cloud"
}

// --- HTTP ---

func (m *Module) admin(w http.ResponseWriter, r *http.Request) bool {
	return platform.RequireRole(w, r, "admin")
}

// realAdmin says the person is an administrator themselves: a request a
// right raised to the administrator role (Manage AI on the key routes)
// does not count.
func realAdmin(r *http.Request) bool {
	if d, ok := platform.DelegationFrom(r.Context()); ok {
		return d.Role == "admin"
	}
	return platform.CurrentUser(r).Role == "admin"
}

// manager is an administrator or a holder of Manage AI.
func (m *Module) manager(r *http.Request) bool {
	u := platform.CurrentUser(r)
	return u.Role == "admin" || (m.HasRight != nil && m.HasRight(r.Context(), u.ID, RightManage))
}

// PolicyView is the policy with each provider's.
type PolicyView struct {
	Policy
	Providers []ProviderView `json:"providers"`
	// FlowCredentials counts the workspaces' AI Credentials, for the
	// one-time notice about Flows.
	FlowCredentials int `json:"flowCredentials"`
	// NoticeDue says the one-time notice about Flows should show.
	NoticeDue bool `json:"noticeDue"`
	// Notice lists the Flows the pending choice affects, and the people
	// whose Flows need Use AI, while it is due.
	Notice  *FlowsNotice `json:"notice,omitempty"`
	CanEdit bool         `json:"canEdit"`
}

func (m *Module) getPolicy(w http.ResponseWriter, r *http.Request) {
	if !m.manager(r) {
		platform.Error(w, 403, "This needs the Manage AI right")
		return
	}
	v, err := m.policyView(r.Context(), platform.CurrentUser(r))
	if err != nil {
		platform.Error(w, 500, "Could not read the AI policy")
		return
	}
	platform.JSON(w, 200, v)
}

func (m *Module) policyView(ctx context.Context, u platform.User) (PolicyView, error) {
	p, err := m.policy(ctx, nil)
	if err != nil {
		return PolicyView{}, err
	}
	provs, err := m.providerViews(ctx, u, true)
	if err != nil {
		return PolicyView{}, err
	}
	v := PolicyView{Policy: p, Providers: provs, CanEdit: u.Role == "admin"}
	v.FlowCredentials = m.flowCredentials(ctx)
	v.NoticeDue = p.FlowsNotice == "pending" && v.FlowCredentials > 0
	if v.NoticeDue {
		if n, err := m.flowsNotice(ctx); err == nil {
			v.Notice = &n
		}
	}
	return v, nil
}

// flowCredentials counts the tenant's AI model Credentials that are not
// archived, which Flows' AI nodes use.
func (m *Module) flowCredentials(ctx context.Context) int {
	var n int
	_ = m.DB.QueryRow(ctx, `SELECT count(*) FROM connection_resources WHERE tenant_id=$1 AND type LIKE 'ai\_%'`, tid(ctx)).Scan(&n)
	return n
}

// PolicyInput changes the instance's policy.
type PolicyInput struct {
	Redaction     Redaction `json:"redaction"`
	ActEnabled    bool      `json:"actEnabled"`
	RetentionDays int       `json:"retentionDays"`
	ErrorHelp     bool      `json:"errorHelp"`
	ContainerLogs bool      `json:"containerLogs"`
	// Zero keeps the default (200 lines, 60 minutes, 30 reads an hour).
	LogLines        int `json:"logLines"`
	LogMinutes      int `json:"logMinutes"`
	LogReadsPerHour int `json:"logReadsPerHour"`
	// Helpers, when given, replaces the helpers' switches; nil keeps them.
	Helpers           map[string]bool `json:"helpers"`
	Digests           bool            `json:"digests"`
	Knowledge         bool            `json:"knowledge"`
	KnowledgeEmbedder string          `json:"knowledgeEmbedder"`
	KnowledgeModel    string          `json:"knowledgeModel"`
	Version           int             `json:"version"`
}

func checkRedaction(r *Redaction) error {
	if r.Patterns == nil {
		r.Patterns = []string{}
	}
	if len(r.Patterns) > 50 {
		return errors.New("Add at most 50 patterns")
	}
	for i, p := range r.Patterns {
		p = strings.TrimSpace(p)
		if p == "" || len(p) > 500 {
			return errors.New("A pattern is 1 to 500 characters")
		}
		if _, err := regexp.Compile(p); err != nil {
			return fmt.Errorf("Pattern %d is not a regular expression: %v", i+1, err)
		}
		r.Patterns[i] = p
	}
	return nil
}

// widensModels says a model allow-list lets more through: cleared (any
// model), or a model added.
func widensModels(before, after []string) bool {
	if len(before) == 0 {
		return false
	}
	return len(after) == 0 || slices.ContainsFunc(after, func(m string) bool { return !slices.Contains(before, m) })
}

// loosens says turning a redaction off or adding fewer patterns.
func (a Redaction) loosens(b Redaction) bool {
	return (a.Secrets && !b.Secrets) || (a.Tokens && !b.Tokens) || (a.IPs && !b.IPs) || (a.Hostnames && !b.Hostnames) || (a.Emails && !b.Emails) ||
		slices.ContainsFunc(a.Patterns, func(p string) bool { return !slices.Contains(b.Patterns, p) })
}

func (m *Module) putPolicy(w http.ResponseWriter, r *http.Request) {
	if !m.admin(w, r) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	ctx, u := r.Context(), platform.CurrentUser(r)
	before, err := m.policy(ctx, nil)
	if err != nil {
		platform.Error(w, 500, "Could not read the AI policy")
		return
	}
	// Fields left out keep their current values.
	in := PolicyInput{Redaction: before.Redaction, ActEnabled: before.ActEnabled, RetentionDays: before.RetentionDays, ErrorHelp: before.ErrorHelp,
		ContainerLogs: before.ContainerLogs, LogLines: before.LogLines, LogMinutes: before.LogMinutes, LogReadsPerHour: before.LogReadsPerHour,
		Helpers: maps.Clone(before.Helpers), Digests: before.Digests, Knowledge: before.Knowledge, KnowledgeEmbedder: before.KnowledgeEmbedder,
		KnowledgeModel: before.KnowledgeModel, Version: -1}
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.RetentionDays < 1 || in.RetentionDays > 3650 {
		platform.Error(w, 400, "Keep conversations 1 to 3,650 days")
		return
	}
	if err := checkRedaction(&in.Redaction); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	in.LogLines, in.LogMinutes, in.LogReadsPerHour = orInt(in.LogLines, 200), orInt(in.LogMinutes, 60), orInt(in.LogReadsPerHour, 30)
	if in.LogLines < 10 || in.LogLines > 1000 || in.LogMinutes < 1 || in.LogMinutes > 1440 || in.LogReadsPerHour < 1 || in.LogReadsPerHour > 500 {
		platform.Error(w, 400, "Read 10 to 1,000 log lines, from 1 to 1,440 minutes back, 1 to 500 times an hour")
		return
	}
	if before.Version != in.Version {
		platform.Error(w, 409, "The policy changed since you opened it; reload and try again")
		return
	}
	if in.Helpers == nil {
		in.Helpers = before.Helpers
	}
	if err := checkHelperSwitches(in.Helpers); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if err := checkEmbedder(&in.KnowledgeEmbedder, &in.KnowledgeModel); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	// Loosening asks for a recent sign-in.
	if (before.Redaction.loosens(in.Redaction) || (!before.ActEnabled && in.ActEnabled) || (!before.ContainerLogs && in.ContainerLogs) || (!before.ErrorHelp && in.ErrorHelp) ||
		helpersWiden(before.Helpers, in.Helpers) || (!before.Digests && in.Digests) || (!before.Knowledge && in.Knowledge) ||
		(in.Knowledge && in.KnowledgeEmbedder != before.KnowledgeEmbedder) ||
		in.LogLines > before.LogLines || in.LogMinutes > before.LogMinutes || in.LogReadsPerHour > before.LogReadsPerHour || in.RetentionDays > before.RetentionDays) && m.StepUp != nil && !m.StepUp(w, r) {
		return
	}
	red, _ := json.Marshal(in.Redaction)
	helpers, _ := json.Marshal(in.Helpers)
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the AI policy")
		return
	}
	defer tx.Rollback(ctx)
	if err := ensurePolicy(ctx, tx); err != nil {
		platform.Error(w, 500, "Could not save the AI policy")
		return
	}
	tag, err := tx.Exec(ctx, `UPDATE ai_policy SET redaction=$2,act_enabled=$3,retention_days=$4,error_help=$7,container_logs=$8,log_lines=$9,log_minutes=$10,log_reads_per_hour=$11,helpers=$12,digests=$13,knowledge=$14,knowledge_embedder=$15,knowledge_model=$16,version=version+1,updated_by=$5,updated_at=now()
 WHERE tenant_id=$1 AND version=$6`, tid(ctx), red, in.ActEnabled, in.RetentionDays, u.Username, in.Version, in.ErrorHelp, in.ContainerLogs, in.LogLines, in.LogMinutes, in.LogReadsPerHour, helpers, in.Digests, in.Knowledge, in.KnowledgeEmbedder, in.KnowledgeModel)
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 409, "The policy changed since you opened it; reload and try again")
		return
	}
	after := before
	after.Redaction, after.ActEnabled, after.RetentionDays, after.ErrorHelp, after.ContainerLogs = in.Redaction, in.ActEnabled, in.RetentionDays, in.ErrorHelp, in.ContainerLogs
	after.LogLines, after.LogMinutes, after.LogReadsPerHour = in.LogLines, in.LogMinutes, in.LogReadsPerHour
	after.Helpers, after.Digests, after.Knowledge, after.KnowledgeEmbedder, after.KnowledgeModel = in.Helpers, in.Digests, in.Knowledge, in.KnowledgeEmbedder, in.KnowledgeModel
	if err = platform.AuditTx(ctx, tx, r, "ai.policy.update", "ai/policy", "success", policyAudit(before), policyAudit(after)); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the AI policy")
		return
	}
	_ = m.CheckFlowsNotice(ctx)
	v, _ := m.policyView(ctx, u)
	platform.JSON(w, 200, v)
}

// policyAudit is what the audit trail keeps of a policy: never keys.
func policyAudit(p Policy) map[string]any {
	return map[string]any{"killSwitch": p.KillSwitch, "flowsMode": p.FlowsMode, "redaction": p.Redaction, "actEnabled": p.ActEnabled, "retentionDays": p.RetentionDays, "errorHelp": p.ErrorHelp, "containerLogs": p.ContainerLogs,
		"logLines": p.LogLines, "logMinutes": p.LogMinutes, "logReadsPerHour": p.LogReadsPerHour,
		"helpers": p.Helpers, "digests": p.Digests, "knowledge": p.Knowledge, "knowledgeEmbedder": p.KnowledgeEmbedder, "knowledgeModel": p.KnowledgeModel}
}

// ProviderPolicyInput changes one provider's policy.
type ProviderPolicyInput struct {
	CloudMode    string     `json:"cloudMode"`
	Groups       []string   `json:"groups"`
	KeyMode      string     `json:"keyMode"`
	Endpoint     string     `json:"endpoint"`
	Redaction    *Redaction `json:"redaction"`
	Models       []string   `json:"models"`
	DefaultModel string     `json:"defaultModel"`
	AllowTenants bool       `json:"allowTenants"`
	Version      int        `json:"version"`
}

// ProviderPolicySaved is a saved provider policy, with how many stored keys
// the change of address stopped (they must be entered again).
type ProviderPolicySaved struct {
	ProviderView
	KeysStopped int `json:"keysStopped"`
}

var modelPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/@-]{0,199}$`)

func (m *Module) putProviderPolicy(w http.ResponseWriter, r *http.Request) {
	if !m.admin(w, r) {
		return
	}
	name := r.PathValue("provider")
	prov, ok := llm.ProviderOf(name)
	if !ok {
		platform.Error(w, 404, "AI provider not found")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	var in ProviderPolicyInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if !slices.Contains(cloudModes, in.CloudMode) {
		platform.Error(w, 400, "Cloud use is none, all or groups")
		return
	}
	if !slices.Contains(keyModes, in.KeyMode) {
		platform.Error(w, 400, "The key mode is per_user, global, group or disabled")
		return
	}
	in.Groups = slices.Compact(slices.Sorted(slices.Values(in.Groups)))
	if in.CloudMode == "groups" && len(in.Groups) == 0 {
		platform.Error(w, 400, "Choose at least one group, or another cloud setting")
		return
	}
	if in.CloudMode != "groups" {
		in.Groups = []string{}
	}
	if len(in.Groups) > 100 {
		platform.Error(w, 400, "Choose at most 100 groups")
		return
	}
	ctx, u := r.Context(), platform.CurrentUser(r)
	for _, g := range in.Groups {
		var exists bool
		if m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM iam_groups WHERE id::text=$1 AND tenant_id=$2)`, g, tid(ctx)).Scan(&exists) != nil || !exists {
			platform.Error(w, 400, "A group you chose does not exist")
			return
		}
	}
	if in.Models == nil {
		in.Models = []string{}
	}
	if len(in.Models) > 100 {
		platform.Error(w, 400, "Allow at most 100 models")
		return
	}
	for _, mo := range append(slices.Clone(in.Models), in.DefaultModel) {
		if mo != "" && !modelPattern.MatchString(mo) {
			platform.Error(w, 400, "Name models as the provider does, such as claude-sonnet-5-5")
			return
		}
	}
	if in.DefaultModel != "" && len(in.Models) > 0 && !slices.Contains(in.Models, in.DefaultModel) {
		platform.Error(w, 400, "The default model must be one of the allowed models")
		return
	}
	if in.Redaction != nil {
		if err := checkRedaction(in.Redaction); err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
	}
	before, err := m.providerPolicy(ctx, name)
	if err != nil {
		platform.Error(w, 500, "Could not read the provider's policy")
		return
	}
	if before.Version != in.Version {
		platform.Error(w, 409, "The provider's policy changed since you opened it; reload and try again")
		return
	}
	// The address: fixed for cloud providers, so a stored key can never be
	// sent elsewhere; checked and classified for local ones.
	endpoint, local := "", false
	if LocalCapable(name) {
		endpoint, local, err = m.checkEndpoint(ctx, in.Endpoint)
		if err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
	} else if strings.TrimSpace(in.Endpoint) != "" && strings.TrimRight(in.Endpoint, "/") != strings.TrimRight(prov.BaseURL, "/") {
		platform.Error(w, 400, prov.Title+" is always reached at its own address")
		return
	}
	enabling := before.CloudMode == "none" && in.CloudMode != "none" ||
		(before.CloudMode == "groups" && in.CloudMode == "all") ||
		(in.CloudMode == "groups" && slices.ContainsFunc(in.Groups, func(g string) bool { return !slices.Contains(before.Groups, g) })) ||
		(before.KeyMode == KeyDisabled && in.KeyMode != KeyDisabled) ||
		(before.Redaction != nil && in.Redaction != nil && before.Redaction.loosens(*in.Redaction)) ||
		// Removing the override falls back to the instance's redaction,
		// which may mask less.
		(before.Redaction != nil && in.Redaction == nil) ||
		widensModels(before.Models, in.Models) ||
		(!before.AllowTenants && in.AllowTenants)
	if enabling && m.StepUp != nil && !m.StepUp(w, r) {
		return
	}
	var red []byte
	if in.Redaction != nil {
		red, _ = json.Marshal(in.Redaction)
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the provider's policy")
		return
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `INSERT INTO ai_providers(tenant_id,provider,cloud_mode,groups,key_mode,endpoint,endpoint_local,redaction,models,default_model,allow_tenants,version,updated_by,updated_at)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$13,2,$11,now())
 ON CONFLICT(tenant_id,provider) DO UPDATE SET cloud_mode=EXCLUDED.cloud_mode,groups=EXCLUDED.groups,key_mode=EXCLUDED.key_mode,endpoint=EXCLUDED.endpoint,
 endpoint_local=EXCLUDED.endpoint_local,redaction=EXCLUDED.redaction,models=EXCLUDED.models,default_model=EXCLUDED.default_model,allow_tenants=EXCLUDED.allow_tenants,
 version=ai_providers.version+1,updated_by=EXCLUDED.updated_by,updated_at=now() WHERE ai_providers.version=$12`,
		tid(ctx), name, in.CloudMode, in.Groups, in.KeyMode, endpoint, local, red, in.Models, in.DefaultModel, u.Username, in.Version, in.AllowTenants)
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 409, "The provider's policy changed since you opened it; reload and try again")
		return
	}
	// Keys saved for another address no longer open (they are sealed with
	// it); count them so the administrator knows who must enter theirs again.
	stopped := 0
	if LocalCapable(name) && endpoint != strings.TrimRight(before.Endpoint, "/") {
		_ = tx.QueryRow(ctx, `SELECT count(*) FROM ai_keys WHERE tenant_id=$1 AND provider=$2 AND archived_at IS NULL AND endpoint<>$3`, tid(ctx), name, endpoint).Scan(&stopped)
	}
	after := ProviderPolicy{Provider: name, CloudMode: in.CloudMode, Groups: in.Groups, KeyMode: in.KeyMode, Endpoint: endpoint, EndpointLocal: local,
		Redaction: in.Redaction, Models: in.Models, DefaultModel: in.DefaultModel, AllowTenants: in.AllowTenants}
	beforeAudit, afterAudit := providerAudit(before), providerAudit(after)
	afterAudit["keysStopped"] = stopped
	if err = platform.AuditTx(ctx, tx, r, "ai.policy.update", "ai/providers/"+name, "success", beforeAudit, afterAudit); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the provider's policy")
		return
	}
	views, err := m.providerViews(ctx, u, true)
	if err != nil {
		platform.Error(w, 500, "Could not read the provider's policy")
		return
	}
	for _, v := range views {
		if v.Name == name {
			platform.JSON(w, 200, ProviderPolicySaved{ProviderView: v, KeysStopped: stopped})
			return
		}
	}
	platform.Error(w, 500, "Could not read the provider's policy")
}

func providerAudit(p ProviderPolicy) map[string]any {
	return map[string]any{"cloudMode": p.CloudMode, "groups": p.Groups, "keyMode": p.KeyMode, "endpoint": p.Endpoint, "local": isLocal(p),
		"redaction": p.Redaction, "models": p.Models, "defaultModel": p.DefaultModel, "allowTenants": p.AllowTenants}
}

// FlowsModeInput answers the one-time notice about Flows.
type FlowsModeInput struct {
	// Mode is credentials (keep today's Flow Credentials working) or
	// policy (Flows follow the AI policy).
	Mode string `json:"mode"`
}

func (m *Module) setFlowsMode(w http.ResponseWriter, r *http.Request) {
	if !m.admin(w, r) {
		return
	}
	var in FlowsModeInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.Mode != "credentials" && in.Mode != "policy" {
		platform.Error(w, 400, "The mode is credentials or policy")
		return
	}
	ctx, u := r.Context(), platform.CurrentUser(r)
	before, err := m.policy(ctx, nil)
	if err != nil {
		platform.Error(w, 500, "Could not read the AI policy")
		return
	}
	// Exempting Flows from the policy loosens it.
	if in.Mode == "credentials" && before.FlowsMode != "credentials" && m.StepUp != nil && !m.StepUp(w, r) {
		return
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the AI policy")
		return
	}
	defer tx.Rollback(ctx)
	if err := ensurePolicy(ctx, tx); err != nil {
		platform.Error(w, 500, "Could not save the AI policy")
		return
	}
	if _, err = tx.Exec(ctx, `UPDATE ai_policy SET flows_mode=$2,flows_notice='answered',version=version+1,updated_by=$3,updated_at=now() WHERE tenant_id=$1`,
		tid(ctx), in.Mode, u.Username); err != nil {
		platform.Error(w, 500, "Could not save the AI policy")
		return
	}
	after := before
	after.FlowsMode = in.Mode
	if err = platform.AuditTx(ctx, tx, r, "ai.policy.update", "ai/policy/flows", "success", policyAudit(before), policyAudit(after)); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the AI policy")
		return
	}
	_ = m.CheckFlowsNotice(ctx)
	v, _ := m.policyView(ctx, u)
	platform.JSON(w, 200, v)
}

// KillSwitchInput turns the kill switch on or off.
type KillSwitchInput struct {
	On     bool   `json:"on"`
	Reason string `json:"reason"`
}

// SetKillTx turns the kill switch on or off in tx. Pressed again while it
// is on, it keeps who stopped AI first and when, and a reason already
// given.
func (m *Module) SetKillTx(ctx context.Context, tx pgx.Tx, u platform.User, on bool, reason string) error {
	if err := ensurePolicy(ctx, tx); err != nil {
		return err
	}
	if !on {
		_, err := tx.Exec(ctx, `UPDATE ai_policy SET kill_switch=false,kill_reason='',kill_by='',kill_at=NULL,version=version+1,updated_by=$2,updated_at=now() WHERE tenant_id=$1`,
			tid(ctx), u.Username)
		return err
	}
	_, err := tx.Exec(ctx, `UPDATE ai_policy SET kill_switch=true,kill_reason=CASE WHEN kill_switch AND $2='' THEN kill_reason ELSE $2 END,
 kill_by=CASE WHEN kill_switch THEN kill_by ELSE $3 END,kill_at=CASE WHEN kill_switch THEN kill_at ELSE now() END,version=version+1,updated_by=$3,updated_at=now() WHERE tenant_id=$1`,
		tid(ctx), clip(strings.TrimSpace(reason), 300), u.Username)
	if err == nil {
		err = endAllYolo(ctx, tx, "The kill switch ended it.")
	}
	return err
}

// ExplainKillTx says why the kill switch is on, in tx.
func (m *Module) ExplainKillTx(ctx context.Context, tx pgx.Tx, u platform.User, reason string) error {
	_, err := tx.Exec(ctx, `UPDATE ai_policy SET kill_reason=$2,version=version+1,updated_by=$3,updated_at=now() WHERE tenant_id=$1 AND kill_switch`, tid(ctx), clip(strings.TrimSpace(reason), 300), u.Username)
	return err
}

// Killed says whether the kill switch is on, and Replying counts the
// assistant's replies being written now.
func (m *Module) Killed(ctx context.Context) (bool, error) {
	p, err := m.policy(ctx, nil)
	return p.KillSwitch, err
}

func (m *Module) Replying(ctx context.Context) (int, error) {
	var n int
	err := m.DB.QueryRow(ctx, `SELECT count(*) FROM ai_turns WHERE state='running' AND heartbeat_at >= now() - make_interval(secs => $1)`, turnStale.Seconds()).Scan(&n)
	return n, err
}

func (m *Module) killSwitch(w http.ResponseWriter, r *http.Request) {
	if !m.admin(w, r) {
		return
	}
	var in KillSwitchInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx, u := r.Context(), platform.CurrentUser(r)
	before, err := m.policy(ctx, nil)
	if err != nil {
		platform.Error(w, 500, "Could not read the AI policy")
		return
	}
	// Turning it on never waits; turning it off asks for a recent sign-in.
	if !in.On && before.KillSwitch && m.StepUp != nil && !m.StepUp(w, r) {
		return
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not change the kill switch")
		return
	}
	defer tx.Rollback(ctx)
	if err := m.SetKillTx(ctx, tx, u, in.On, in.Reason); err != nil {
		platform.Error(w, 500, "Could not change the kill switch")
		return
	}
	if in.On != before.KillSwitch && m.KillRecorded != nil {
		if err := m.KillRecorded(ctx, tx, u, "ai", in.On, in.Reason); err != nil {
			platform.Error(w, 500, "Could not change the kill switch")
			return
		}
	}
	action := "ai.killswitch.off"
	if in.On {
		action = "ai.killswitch.on"
	}
	if err = platform.AuditTx(ctx, tx, r, action, "ai/policy", "success", map[string]any{"killSwitch": before.KillSwitch},
		map[string]any{"killSwitch": in.On, "reason": clip(strings.TrimSpace(in.Reason), 300)}); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not change the kill switch")
		return
	}
	_ = m.CheckFlowsNotice(ctx)
	v, _ := m.policyView(ctx, u)
	platform.JSON(w, 200, v)
}

// KillReasonInput says why the kill switch is on.
type KillReasonInput struct {
	Reason string `json:"reason"`
}

// killReason records why the kill switch is on. The switch itself never
// waits for a reason, so people give it afterwards; this never turns the
// switch on or off.
func (m *Module) killReason(w http.ResponseWriter, r *http.Request) {
	if !m.admin(w, r) {
		return
	}
	var in KillReasonInput
	if !platform.Decode(w, r, &in) {
		return
	}
	reason := clip(strings.TrimSpace(in.Reason), 300)
	if reason == "" {
		platform.Error(w, 400, "Say why the kill switch is on")
		return
	}
	ctx, u := r.Context(), platform.CurrentUser(r)
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the reason")
		return
	}
	defer tx.Rollback(ctx)
	var before string
	err = tx.QueryRow(ctx, `SELECT kill_reason FROM ai_policy WHERE tenant_id=$1 AND kill_switch FOR UPDATE`, tid(ctx)).Scan(&before)
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 409, "The kill switch is off, so there is nothing to explain")
		return
	}
	if err == nil {
		err = m.ExplainKillTx(ctx, tx, u, reason)
	}
	if err == nil && m.KillExplained != nil {
		err = m.KillExplained(ctx, tx, u, "ai", reason)
	}
	if err == nil {
		err = platform.AuditTx(ctx, tx, r, "ai.killswitch.reason", "ai/policy", "success", map[string]any{"reason": before}, map[string]any{"reason": reason})
	}
	if err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the reason")
		return
	}
	v, _ := m.policyView(ctx, u)
	platform.JSON(w, 200, v)
}
