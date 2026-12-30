// Package ai is the Artificial Intelligence workspace (docs/AI.md): the
// instance's AI policy (cloud providers per group, key modes, redaction,
// the kill switch), people's own provider keys, the permission engine that
// decides what AI may do where, and per-person usage and limits.
//
// Everything here is per tenant: every table carries tenant_id and every
// query names the request's tenant (tenant.Of), so one tenant's policy,
// keys, rules and usage never reach another's.
//
// Local-only by default: a provider that is not local is refused until an
// administrator enables it for everyone or for chosen groups. Local
// providers still need the Use AI right. Keys are sealed with the vault,
// bound to the provider address they were saved for, and never returned.
package ai

import (
	"context"
	"net/http"
	"net/netip"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/platform"
	"wemanageit/internal/tenancy"
)

// Rights.
const (
	// RightUse lets a person use AI features at all: the assistant and
	// helpers (later phases), their own provider keys, and local and
	// enabled cloud providers.
	RightUse = "ai.use"
	// RightManage lets a person manage providers' keys for groups, the
	// permission rules of groups, and read the AI policy and everyone's
	// usage. The policy itself and the kill switch stay with administrators.
	RightManage = "ai.manage"
	// RightAct lets a person allow AI to act (run operations) where the
	// permission rules and the policy's act tier allow it, always through an
	// Approval.
	RightAct = "ai.act"
)

// keyPurpose binds sealed provider keys to their row, owner, provider and
// address.
const keyPurpose = "ai-provider-key"

// tenantDefault is the tenant column's default, as tenancy sets it.
const tenantDefault = `COALESCE(NULLIF(current_setting('app.tenant_id',true),'')::bigint,1)`

// schemaV1 is AI1: the policy, providers' policy, keys, permission rules,
// people's usage, limits and settings.
const schemaV1 = `
CREATE TABLE ai_policy(
 tenant_id bigint PRIMARY KEY DEFAULT ` + tenantDefault + `,
 kill_switch boolean NOT NULL DEFAULT false, kill_reason text NOT NULL DEFAULT '', kill_by text NOT NULL DEFAULT '', kill_at timestamptz,
 flows_mode text NOT NULL DEFAULT 'policy' CHECK(flows_mode IN ('policy','credentials')),
 flows_notice text NOT NULL DEFAULT 'pending' CHECK(flows_notice IN ('pending','answered')),
 redaction jsonb NOT NULL DEFAULT '{"secrets":true,"tokens":true,"ips":true,"hostnames":true,"emails":true,"patterns":[]}',
 act_enabled boolean NOT NULL DEFAULT false,
 retention_days integer NOT NULL DEFAULT 90 CHECK(retention_days BETWEEN 1 AND 3650),
 rules_version bigint NOT NULL DEFAULT 1,
 version integer NOT NULL DEFAULT 1, updated_by text NOT NULL DEFAULT '', updated_at timestamptz);
CREATE TABLE ai_providers(
 tenant_id bigint NOT NULL DEFAULT ` + tenantDefault + `, provider text NOT NULL,
 cloud_mode text NOT NULL DEFAULT 'none' CHECK(cloud_mode IN ('none','all','groups')),
 groups text[] NOT NULL DEFAULT '{}',
 key_mode text NOT NULL DEFAULT 'per_user' CHECK(key_mode IN ('per_user','global','group','disabled')),
 endpoint text NOT NULL DEFAULT '', endpoint_local boolean NOT NULL DEFAULT false,
 redaction jsonb, models text[] NOT NULL DEFAULT '{}', default_model text NOT NULL DEFAULT '',
 version integer NOT NULL DEFAULT 1, updated_by text NOT NULL DEFAULT '', updated_at timestamptz,
 PRIMARY KEY(tenant_id, provider));
CREATE TABLE ai_keys(
 id uuid PRIMARY KEY, tenant_id bigint NOT NULL DEFAULT ` + tenantDefault + `,
 scope text NOT NULL CHECK(scope IN ('user','group','global')), owner text NOT NULL DEFAULT '',
 provider text NOT NULL, sealed text NOT NULL DEFAULT '', endpoint text NOT NULL DEFAULT '',
 created_by text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now(), rotated_at timestamptz,
 tested_at timestamptz, test_ok boolean, test_message text NOT NULL DEFAULT '',
 archived_at timestamptz, archived_by text NOT NULL DEFAULT '');
CREATE UNIQUE INDEX ai_keys_live ON ai_keys(tenant_id, scope, owner, provider) WHERE archived_at IS NULL;
CREATE TABLE ai_rules(
 id uuid PRIMARY KEY, tenant_id bigint NOT NULL DEFAULT ` + tenantDefault + `,
 layer text NOT NULL CHECK(layer IN ('instance','group','user')), subject text NOT NULL DEFAULT '',
 node text NOT NULL, capability text NOT NULL, item_kind text NOT NULL DEFAULT '', item_id text NOT NULL DEFAULT '',
 effect text NOT NULL CHECK(effect IN ('allow','deny','inherit')),
 reason text NOT NULL DEFAULT '', updated_by text NOT NULL DEFAULT '', updated_at timestamptz NOT NULL DEFAULT now());
CREATE UNIQUE INDEX ai_rules_key ON ai_rules(tenant_id, layer, subject, node, capability, item_kind, item_id);
CREATE TABLE ai_user_usage(
 tenant_id bigint NOT NULL DEFAULT ` + tenantDefault + `, user_id text NOT NULL, provider text NOT NULL, model text NOT NULL,
 feature text NOT NULL DEFAULT 'flows', month date NOT NULL,
 calls bigint NOT NULL DEFAULT 0, unpriced_calls bigint NOT NULL DEFAULT 0,
 input_tokens bigint NOT NULL DEFAULT 0, output_tokens bigint NOT NULL DEFAULT 0,
 cache_read_tokens bigint NOT NULL DEFAULT 0, cache_write_tokens bigint NOT NULL DEFAULT 0,
 cost_micros bigint NOT NULL DEFAULT 0, updated_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(tenant_id, user_id, provider, model, feature, month));
CREATE TABLE ai_user_limits(
 tenant_id bigint NOT NULL DEFAULT ` + tenantDefault + `, user_id text NOT NULL DEFAULT '', provider text NOT NULL DEFAULT '',
 monthly_micros bigint CHECK(monthly_micros >= 0), monthly_tokens bigint CHECK(monthly_tokens >= 0),
 updated_by text NOT NULL DEFAULT '', updated_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(tenant_id, user_id, provider));
CREATE TABLE ai_user_settings(
 tenant_id bigint NOT NULL DEFAULT ` + tenantDefault + `, user_id text NOT NULL,
 default_models jsonb NOT NULL DEFAULT '{}', updated_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(tenant_id, user_id));
INSERT INTO module_migrations VALUES('ai',1);`

// migrations are applied in order: version n is migrations[n-1].
var migrations = []string{schemaV1, schemaV2, schemaV3, schemaV4, schemaV5, schemaV6, schemaV7, schemaV8, schemaV9, schemaV10, schemaV11, schemaV12, schemaV13, schemaV14, schemaV15}

// schemaV2 adds Allow in Tenants: whether tenants' work may use a provider
// the platform enabled (off by default, docs/AI.md#tenants).
const schemaV2 = `ALTER TABLE ai_providers ADD COLUMN allow_tenants boolean NOT NULL DEFAULT false;
INSERT INTO module_migrations VALUES('ai',2);`

// Tables are the module's tables, all tenant-owned.
var Tables = []string{"ai_policy", "ai_providers", "ai_keys", "ai_rules", "ai_user_usage", "ai_user_limits", "ai_user_settings",
	"ai_access_settings", "ai_access_keys", "ai_oauth_clients", "ai_oauth_requests", "ai_oauth_grants", "ai_oauth_codes", "ai_oauth_tokens", "ai_requests",
	"ai_assistant_settings", "ai_assistant_prefs", "ai_conversations", "ai_conversation_messages", "ai_turns", "ai_group_limits", "ai_yolo", "ai_instructions", "ai_memory_people", "ai_memories"}

// Module is the Artificial Intelligence workspace.
type Module struct {
	DB    *pgxpool.Pool
	Vault *platform.Vault
	// HasRight checks a feature right; administrators hold every right
	// that is not separated.
	HasRight func(ctx context.Context, userID, right string) bool
	// StepUp asks for a recent sign-in, answering the request when there
	// was none.
	StepUp func(w http.ResponseWriter, r *http.Request) bool
	// Client is the HTTP client for a provider call; local says the
	// provider's address is on a private network. Tests replace it.
	Client func(local bool) *http.Client
	// Resolve looks a host name up; tests replace it.
	Resolve func(ctx context.Context, host string) ([]string, error)
	// Now is replaced in tests.
	Now func() time.Time

	// KillRecorded and KillExplained note a use of the kill switch, and its
	// reason, in the Kill Switches log (killswitches.Module), in the
	// change's transaction.
	KillRecorded  func(ctx context.Context, tx pgx.Tx, u platform.User, id string, stop bool, reason string) error
	KillExplained func(ctx context.Context, tx pgx.Tx, u platform.User, id, reason string) error

	// LocalPassword says an account signs in with a password kept here, and
	// CheckPassword checks it, answering the request when it is wrong or
	// locked. BrowserSession is the browser session a request comes from,
	// or "". They guard YOLO Mode (yolo.go).
	LocalPassword  func(ctx context.Context, userID string) bool
	CheckPassword  func(w http.ResponseWriter, r *http.Request, userID, password string) bool
	BrowserSession func(r *http.Request) string

	rules ruleCache
	// Alert raises (raise) or resolves the instance health warning for the
	// pending Flows notice.
	Alert func(ctx context.Context, raise bool, title, message string) error
	// FlowUses lists the Flows using any of the given Credential IDs.
	FlowUses func(ctx context.Context, credentialIDs []string) ([]FlowUse, error)
	// holds serialise a person's calls while a personal limit applies.
	holds sync.Map

	// Base is the instance's public address: the OAuth issuer and the MCP
	// endpoint's origin.
	Base func(ctx context.Context) string
	// MetadataFetch reads a client ID metadata document; nil goes through
	// the outbound guard to public addresses only. Tests replace it.
	MetadataFetch func(ctx context.Context, url string) ([]byte, error)
	// Approvals opens the Approvals propose and act requests wait for.
	Approvals Approver
	// Execute runs an approved request's tool as the person (the MCP
	// module's tool layer), only against what the request was pinned to.
	Execute func(ctx context.Context, userID string, p platform.AIPrincipal, tool string, args, pin map[string]any) (any, error)
	// calls are the MCP rate limits' buckets.
	calls limiter

	// The assistant (AI3) reaches the MCP module's tool layer through
	// these: the tools its person may use now, and one call as them.
	AssistantTools func(ctx context.Context, userID string, p platform.AIPrincipal) ([]AssistantTool, error)
	AssistantCall  func(ctx context.Context, userID string, p platform.AIPrincipal, tool string, args map[string]any) (any, error)
	// AssistantLogs reads a container's logs as the person for Error Help
	// (AI4), with secrets masked; it answers the text and its line count.
	AssistantLogs func(ctx context.Context, userID string, p platform.AIPrincipal, server, container string, lines int, since, until, q string) (string, int, error)
	// ContainerName resolves a container's name as the person sees it, so
	// logs are decided by what is read (logs.go).
	ContainerName func(ctx context.Context, userID string, p platform.AIPrincipal, server, container string) (string, error)
	// AssistantRead reads Core's API as the person for a helper (AI4): GET
	// or a read-only POST, secrets masked; it answers the JSON as text.
	AssistantRead func(ctx context.Context, userID string, p platform.AIPrincipal, method, path string, body any) (string, error)
	// TenantOpens says the person of r sees a section of their tenant and
	// may open path in it.
	TenantOpens func(r *http.Request, section, path string) bool
	// DigestAlerters lists the enabled Alerters, with whether each is
	// marked for digests; SendDigest sends a digest through one directly,
	// with no row in the shared alerts list.
	DigestAlerters func(ctx context.Context) ([]DigestAlerter, error)
	// ModelAlert raises (or, with resolved, resolves) a model server's
	// alert by key.
	ModelAlert func(ctx context.Context, key, typ, level, title, message string, resolved bool) error
	// InstallOllama installs the Ollama add-on on a Server as the request's
	// administrator and answers the installation's ID.
	InstallOllama func(ctx context.Context, r *http.Request, environmentID, name string, values map[string]string) (string, error)
	// RemoveOllama takes back an installation InstallOllama made, when the
	// model server could not be registered, so no add-on is left that
	// nothing lists.
	RemoveOllama func(r *http.Request, installation string) (string, error)
	// RecoveryDocs and RecoveryDoc give the Knowledge store the tenant's
	// recovery plans with their last four quarters (recovery.Module), as
	// reference, title and text; nil leaves recovery out.
	RecoveryDocs func(ctx context.Context) ([][3]string, error)
	// knowledgeSyncs holds the tenants whose Knowledge store is being
	// brought in step now, so one runs per tenant at a time.
	knowledgeSyncs sync.Map
	RecoveryDoc    func(ctx context.Context, ref string) ([3]string, bool)
	// ServerAddresses says whether a Server is the host Core runs on and
	// which addresses WeManageIt knows it has (its agent's connection, the
	// interface addresses it reported, its Docker endpoint's address).
	ServerAddresses func(ctx context.Context, environmentID string) (coreHost bool, addrs []netip.Addr, err error)
	// pulls cancels this replica's model pulls by claim.
	pulls sync.Map
	// ModelsSync waits for model pulls and EvalSync for evaluation runs
	// (tests).
	ModelsSync, EvalSync bool
	// EvalBeat is how often a running evaluation case renews its run's
	// heartbeat (30 seconds; tests shorten it).
	EvalBeat   time.Duration
	SendDigest func(ctx context.Context, alerterID, key, title, text string) error
	// KnowledgeSync indexes the Knowledge store before answering (tests).
	KnowledgeSync bool
	// CloseApprovals cancels a request's waiting Approval (approvals.Close).
	CloseApprovals func(ctx context.Context, kind, run string)
}

// New prepares the module's tables.
func New(ctx context.Context, db *pgxpool.Pool, vault *platform.Vault) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.ai.schema'))`); err != nil {
		return nil, err
	}
	for v, ddl := range migrations {
		var exists bool
		if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='ai' AND version=$1)`, v+1).Scan(&exists); err != nil {
			return nil, err
		}
		if !exists {
			if _, err = tx.Exec(ctx, ddl); err != nil {
				return nil, err
			}
		}
	}
	// The tables name their tenant in every query, so they get the tenant
	// column's policies now rather than when Core adopts the rest.
	for _, t := range Tables {
		if err = tenancy.Own(ctx, tx, t); err != nil {
			return nil, err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &Module{DB: db, Vault: vault, rules: ruleCache{by: map[int64]cachedRules{}}}, nil
}

func (m *Module) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

// Register adds the module's routes.
func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/ai/status", m.status)
	mux.HandleFunc("GET /api/ai/overview", m.overview)
	mux.HandleFunc("GET /api/ai/policy", m.getPolicy)
	mux.HandleFunc("PUT /api/ai/policy", m.putPolicy)
	mux.HandleFunc("PUT /api/ai/policy/providers/{provider}", m.putProviderPolicy)
	mux.HandleFunc("POST /api/ai/policy/flows", m.setFlowsMode)
	mux.HandleFunc("POST /api/ai/kill-switch", m.killSwitch)
	mux.HandleFunc("PUT /api/ai/kill-switch/reason", m.killReason)
	mux.HandleFunc("GET /api/ai/providers", m.listProviders)
	mux.HandleFunc("POST /api/ai/providers/{provider}/test", m.testProvider)
	mux.HandleFunc("GET /api/ai/providers/{provider}/models", m.providerModels)
	mux.HandleFunc("PUT /api/ai/keys/{provider}", m.putSharedKey)
	mux.HandleFunc("POST /api/ai/keys/{id}/remove", m.removeSharedKey)
	mux.HandleFunc("GET /api/ai/me", m.me)
	mux.HandleFunc("PUT /api/ai/me/keys/{provider}", m.putMyKey)
	mux.HandleFunc("POST /api/ai/me/keys/{provider}/remove", m.removeMyKey)
	mux.HandleFunc("POST /api/ai/me/keys/{provider}/test", m.testMyKey)
	mux.HandleFunc("PUT /api/ai/me/settings", m.putMySettings)
	mux.HandleFunc("GET /api/ai/permissions/tree", m.permissionTree)
	mux.HandleFunc("GET /api/ai/permissions/rules", m.listRules)
	mux.HandleFunc("PUT /api/ai/permissions/rules", m.putRules)
	mux.HandleFunc("POST /api/ai/permissions/preview", m.previewRules)
	mux.HandleFunc("POST /api/ai/permissions/preset", m.applyPreset)
	mux.HandleFunc("GET /api/ai/permissions/effective", m.effective)
	mux.HandleFunc("GET /api/ai/permissions/export", m.exportRules)
	mux.HandleFunc("POST /api/ai/permissions/import", m.importRules)
	mux.HandleFunc("GET /api/ai/usage/users", m.usageByUser)
	mux.HandleFunc("PUT /api/ai/limits/users", m.putUserLimit)
	// AI clients (AI2): keys, OAuth grants, requests and the consent page.
	mux.HandleFunc("GET /api/ai/access", m.accessView)
	mux.HandleFunc("PUT /api/ai/access/settings", m.putAccess)
	mux.HandleFunc("POST /api/me/ai/keys", m.createKey)
	mux.HandleFunc("POST /api/ai/access/keys/{id}/revoke", m.revoke("ai_access_keys", "ai.access.key.revoke"))
	mux.HandleFunc("POST /api/ai/access/grants/{id}/revoke", m.revoke("ai_oauth_grants", "ai.access.grant.revoke"))
	mux.HandleFunc("POST /api/ai/access/clients/{id}/delete", m.deleteClient)
	mux.HandleFunc("GET /api/ai/access/requests", m.listRequests)
	mux.HandleFunc("GET /api/me/ai/oauth/requests/{id}", m.consentGet)
	mux.HandleFunc("POST /api/me/ai/oauth/requests/{id}/approve", m.consentApprove)
	mux.HandleFunc("POST /api/me/ai/oauth/requests/{id}/deny", m.consentDeny)
	// YOLO Mode (yolo.go).
	mux.HandleFunc("GET /api/ai/yolo", m.getYolo)
	mux.HandleFunc("POST /api/ai/yolo", m.beginYolo)
	mux.HandleFunc("POST /api/ai/yolo/{id}/confirm", m.confirmYolo)
	mux.HandleFunc("POST /api/ai/yolo/{id}/end", m.endYolo)
	mux.HandleFunc("GET /api/ai/yolo/active", m.yoloActive)
	mux.HandleFunc("GET /api/ai/yolo/policy", m.getYoloPolicy)
	mux.HandleFunc("PUT /api/ai/yolo/policy", m.putYoloPolicy)
	m.registerMemory(mux)
	m.registerAssistant(mux)
}

// ruleCache keeps each tenant's permission rules with the version they
// were read at; a change bumps the version, so the next decision reads
// them again.
type ruleCache struct {
	mu sync.Mutex
	by map[int64]cachedRules
}

type cachedRules struct {
	version int64
	rules   []Rule
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n])
	}
	return s
}
