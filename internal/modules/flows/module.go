package flows

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"wemanageit/internal/modules/actions"
	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/modules/credentials"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/live"
	"wemanageit/internal/modules/plugins"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/pluginkit"
	"wemanageit/internal/tenancy"
)

// Steps runs script and Action steps; the actions module provides it.
type Steps interface {
	SnapshotAction(ctx context.Context, workspaceID, ref string) (actions.Snapshot, error)
	SnapshotScript(ctx context.Context, workspaceID, ownerID, name, runtime string, settings actions.Settings, script string) (actions.Snapshot, error)
	PrepareStep(s actions.Snapshot, arguments map[string]any, label string, timeoutSeconds int, caps ...string) (jobs.Prepared, error)
	Result(ctx context.Context, jobID string) (json.RawMessage, error)
}

// PluginSteps runs plugins' Flow steps; the plugins module provides it.
type PluginSteps interface {
	CheckFlowStep(ctx context.Context, ref, connection string) error
	RunFlowStep(ctx context.Context, actor platform.User, ref, connection string, args map[string]any, run string) (any, error)
	// NodePlugins lists the installed plugins that add nodes (plugin API 7)
	// or Flow steps and events; the rest run their nodes.
	NodePlugins(ctx context.Context) ([]plugins.NodePlugin, error)
	NodeConnection(ctx context.Context, a plugins.NodeAccess) (map[string]any, error)
	NodeRequest(ctx context.Context, a plugins.NodeAccess, req *http.Request) (*http.Response, error)
	RunNode(ctx context.Context, a plugins.NodeAccess, handler string, input map[string]any) (json.RawMessage, error)
	AuditNodeRequest(ctx context.Context, a plugins.NodeAccess, operation string, err error)
	// GuardNode checks a guarded operation's right, switch and Change
	// Calendar for the run's owner (plugin API 12).
	GuardNode(ctx context.Context, a plugins.NodeAccess, node, operation string) error
	VerifyNodeHook(h pluginkit.WebhookTrigger, secret string, r *http.Request, body []byte) bool
}

type Module struct {
	DB      *pgxpool.Pool
	Vault   *platform.Vault
	Jobs    *jobs.Module
	Actions Steps
	// TenantTokens is the most AI tokens a tenant may use in a month, nil for
	// no limit.
	TenantTokens func(ctx context.Context, t tenant.ID) *int64
	// Tenants is what Flows inside tenants need (tenanted.go).
	Tenants TenantGate
	// Plugins runs plugin steps; nil makes them unavailable.
	Plugins PluginSteps
	// Trash snapshots an item into its workspace's trash before it is
	// deleted; nil deletes outright.
	Trash func(ctx context.Context, tx pgx.Tx, kind, id, actor string) error
	// Approvals holds the approvals runs wait for; nil disables approval
	// steps.
	Approvals *approvals.Module
	// StepUp requires a recent sign-in before a webhook trigger node's
	// secret is shown, answering the request when not; nil skips it.
	StepUp func(w http.ResponseWriter, r *http.Request) bool
	// Credentials adds workspace Credentials to graph nodes' requests
	// (Credentials v2); nil makes nodes that need one fail.
	Credentials credentials.Service
	// Resources opens Connection Resources for the Database, Object
	// Storage and Send Email nodes (integrations.go); nil makes them fail.
	Resources credentials.Resources
	// Backups lets Object Storage use S3 backup repositories; nil makes
	// them unavailable.
	Backups *BackupStorage
	// Routes serves graph Flows' Webhook and Form nodes; nil makes them
	// unavailable.
	Routes RouteSync
	// Schedules keeps graph Flows' Schedule nodes' Schedules; nil makes
	// them unavailable.
	Schedules ScheduleSync
	// BinaryDir is where the local binary data store keeps files, and
	// where files are staged; S3 reaches S3 Backup Repositories for it.
	BinaryDir string
	S3        S3Targets
	// Storage reads and writes workspace Storage for Read and Write File;
	// nil makes them unavailable.
	Storage WorkspaceFiles
	// Transfers runs File Transfer nodes; nil makes them unavailable.
	Transfers FileTransfers

	// testSettings and testClient stand in for the saved Flow settings and
	// the egress client in tests.
	testSettings *Settings
	testClient   *http.Client
	// Alert raises alerts, for AI usage limits; nil sends none.
	Alert func(ctx context.Context, e alerts.Event) error
	// AIGate is the AI policy every model call asks first; nil allows
	// them as before.
	AIGate AIGate
	// WMI is how WeManageIt nodes call Core; nil makes them unavailable.
	WMI    *WMI
	events eventIndex
	// listeners are the running listener triggers (listeners.go).
	listeners listenerSet
	mem       aiMem
	// Saved and Deleted tell people co-editing a Flow about a new version
	// (saved, restored or converted) and about a move to the trash; nil
	// skips that.
	Saved       func(id string, version int, by string)
	Deleted     func(id, by string)
	testBackend blobBackend
	testIndex   binaryIndex
	// evalCancels stop the Evaluation runs this Core minds, by run ID.
	evalCancels sync.Map
	// devCancels stop the AI Session turns this Core works on, and
	// devTyping holds the replies being written, by session ID.
	devCancels, devTyping sync.Map
	// vec is pgvector support; rag holds vector stores without a database.
	vec vectorState
	rag ragMem
}

// Flow is a saved flow. Definitions are encrypted at rest: inline scripts
// may contain secrets.
type Flow struct {
	ID          string    `json:"id"`
	WorkspaceID string    `json:"workspaceId"`
	FolderID    *string   `json:"folderId"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Version     int       `json:"version"`
	UpdatedAt   time.Time `json:"updatedAt"`
	UpdatedBy   string    `json:"updatedBy"`
	// Kind is openflow (Definition) or graph (Graph).
	Kind       string    `json:"kind"`
	Definition *OpenFlow `json:"definition,omitempty"`
	Graph      *Graph    `json:"graph,omitempty"`
	LastRun    *RunInfo  `json:"lastRun,omitempty"`
	// Access is what the caller may do with it: read, run or write.
	Access string `json:"access,omitempty"`
	// SavedMinutes is the time each successful production run saves, for
	// insights (null: not set).
	SavedMinutes *float64 `json:"savedMinutes"`
	// InputSchema is its inputs' schema, in lists with schemas=1.
	InputSchema *actions.Schema `json:"inputSchema,omitempty"`
}

// RunInfo summarizes a run.
type RunInfo struct {
	JobID     string    `json:"jobId"`
	State     string    `json:"state"`
	Actor     string    `json:"actor"`
	Test      bool      `json:"test"`
	Version   int       `json:"version"`
	Skipped   bool      `json:"skipped"`
	CreatedAt time.Time `json:"createdAt"`
	// StartedAt is when its first execution started; a delayed retry is
	// created well before it starts.
	StartedAt  time.Time  `json:"startedAt"`
	FinishedAt *time.Time `json:"finishedAt"`
	// Number is the run's execution number.
	Number int64 `json:"number"`
	// Source is how the run started: test, run, call, restart, retry,
	// errorFlow, or empty for a Schedule, webhook or other trigger.
	Source string `json:"source,omitempty"`
	// RetryOf is the run an automatic retry retries, the first of them;
	// Attempt is which retry it is.
	RetryOf string `json:"retryOf,omitempty"`
	Attempt int    `json:"attempt,omitempty"`
	// RetryJob is the execution queued to retry this failed run, at RetryAt.
	RetryJob   string     `json:"retryJob,omitempty"`
	RetryAt    *time.Time `json:"retryAt,omitempty"`
	RetryState string     `json:"retryState,omitempty"`
	// ErrorFlowJob is the Error Flow run this failed run started; ErrorOf,
	// on an Error Flow's run, the run it was for.
	ErrorFlowJob string `json:"errorFlowJob,omitempty"`
	ErrorOf      string `json:"errorOf,omitempty"`
	// Match says where a search matched the run.
	Match *RunMatch `json:"match,omitempty"`
}

const schema = `
CREATE TABLE IF NOT EXISTS flows (
 id uuid PRIMARY KEY, workspace_id uuid NOT NULL DEFAULT '` + workspaces.DefaultID + `', folder_id uuid,
 name text NOT NULL, description text NOT NULL DEFAULT '', definition text NOT NULL, version integer NOT NULL DEFAULT 1,
 updated_at timestamptz NOT NULL DEFAULT now(), updated_by text NOT NULL DEFAULT ''
);
CREATE UNIQUE INDEX IF NOT EXISTS flows_workspace_name ON flows(workspace_id, name);
CREATE INDEX IF NOT EXISTS flows_folder ON flows(folder_id) WHERE folder_id IS NOT NULL;
CREATE TABLE IF NOT EXISTS flow_runs (
 job_id uuid PRIMARY KEY REFERENCES jobs(id) ON DELETE CASCADE, flow_id uuid NOT NULL, version integer NOT NULL DEFAULT 0,
 test boolean NOT NULL DEFAULT false, definition text NOT NULL, result json, early_result json, skipped boolean NOT NULL DEFAULT false,
 steps jsonb NOT NULL DEFAULT '[]', updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS flow_runs_flow ON flow_runs(flow_id);
CREATE TABLE IF NOT EXISTS flow_step_cache (
 key text PRIMARY KEY, result json, expires_at timestamptz NOT NULL
);
`

func New(ctx context.Context, db *pgxpool.Pool, vault *platform.Vault, queue *jobs.Module, steps Steps) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.flows.schema'))`); err != nil {
		return nil, err
	}
	if _, err = tx.Exec(ctx, schema+schemaResume+schemaGraph+schemaWaits+schemaResponses+schemaPluginTriggers+schemaListeners+wmiSchema+schemaUnattended+schemaExecutions+schemaAI+schemaPriceList+schemaTemplates+schemaInsights+schemaBinary+schemaEvals+schemaAgentConfigs+schemaDevSessions+schemaRAG); err != nil {
		return nil, err
	}
	// A Flow's runs are its tenant's work (tenant_id, tenant.go); checked on
	// every start, like jobs and schedules.
	if err = tenancy.Own(ctx, tx, "flows"); err != nil {
		return nil, err
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	m := &Module{DB: db, Vault: vault, Jobs: queue, Actions: steps}
	m.Vectors(ctx)
	queue.Handle("flow.run", m.execute)
	return m, nil
}

func (m *Module) seal(def any) string {
	b, _ := json.Marshal(def)
	return m.Vault.Seal(string(b))
}

func (m *Module) open(sealed string) (OpenFlow, error) {
	var def OpenFlow
	raw, err := m.Vault.Open(sealed)
	if err == nil {
		err = json.Unmarshal([]byte(raw), &def)
	}
	return def, err
}

// load reads a flow by ID, or by name in a workspace.
func (m *Module) load(ctx context.Context, workspaceID, ref string) (Flow, error) {
	var f Flow
	var sealed string
	var saved *int
	err := m.DB.QueryRow(ctx, `SELECT id,workspace_id,folder_id,name,description,version,updated_at,updated_by,kind,definition,saved_seconds FROM flows
 WHERE id::text=$1 OR ($2<>'' AND name=$1 AND workspace_id::text=$2) ORDER BY id::text=$1 DESC LIMIT 1`, ref, workspaceID).
		Scan(&f.ID, &f.WorkspaceID, &f.FolderID, &f.Name, &f.Description, &f.Version, &f.UpdatedAt, &f.UpdatedBy, &f.Kind, &sealed, &saved)
	if err != nil {
		return f, err
	}
	f.SavedMinutes = savedMinutes(saved)
	return f, m.openFlow(&f, sealed)
}

// openFlow reads a sealed definition of the Flow's kind into it.
func (m *Module) openFlow(f *Flow, sealed string) error {
	if f.Kind == KindGraph {
		g, err := m.openGraph(sealed)
		if err != nil {
			return err
		}
		f.Graph = &g
		return nil
	}
	def, err := m.open(sealed)
	if err != nil {
		return err
	}
	f.Definition = &def
	return nil
}

func (m *Module) openGraph(sealed string) (Graph, error) {
	var g Graph
	raw, err := m.Vault.Open(sealed)
	if err == nil {
		err = json.Unmarshal([]byte(raw), &g)
	}
	return g, err
}

const maxSubflowDepth = 4

// plan checks a definition, resolves what its steps run and the inputs,
// and returns the run's plan.
func (m *Module) plan(ctx context.Context, workspaceID, flowID, name string, version int, def OpenFlow, input map[string]any, test bool) (plan, error) {
	if inTenant(ctx) {
		return plan{}, errTenantOpenFlow
	}
	if err := check(&def); err != nil {
		return plan{}, err
	}
	owner := flowID
	if owner == "" {
		owner = platform.ID()
	}
	p := plan{FlowID: owner, Name: name, Version: version, WorkspaceID: workspaceID, Test: test, Root: def,
		Steps: map[string]actions.Snapshot{}, Subflows: map[string]OpenFlow{}}
	if input != nil {
		in, err := def.Schema.Apply(input)
		if err != nil {
			return plan{}, fmt.Errorf("Inputs: %w", err)
		}
		p.Input = in
	}
	if err := m.resolve(ctx, &p, "", def, []string{flowID}, owner, name); err != nil {
		return plan{}, err
	}
	if len(p.Steps) > maxModules {
		return plan{}, fmt.Errorf("A run can have at most %d script and Action steps, subflows included", maxModules)
	}
	return p, nil
}

func (m *Module) resolve(ctx context.Context, p *plan, scope string, def OpenFlow, stack []string, owner, name string) error {
	if len(stack) > maxSubflowDepth+1 {
		return fmt.Errorf("Subflows nest at most %d levels deep", maxSubflowDepth)
	}
	all := def.Value.Modules
	if def.Value.FailureModule != nil {
		all = append(append([]Step{}, all...), *def.Value.FailureModule)
	}
	return walk(all, "", func(mod *Step, _ string) error {
		key := scope + mod.ID
		v := mod.Value
		switch v.Type {
		case "rawscript":
			runtime, err := runtimeOf(v)
			if err != nil {
				return fmt.Errorf("Step %s: %w", key, err)
			}
			settings := actions.Settings{}
			if v.Settings != nil {
				settings = *v.Settings
			}
			if d, ok := dialects[v.Language]; ok && runtime == "sql" && settings.Dialect == "" {
				settings.Dialect = d
			}
			snap, err := m.Actions.SnapshotScript(ctx, p.WorkspaceID, owner, name+": "+mod.ID, runtime, settings, v.Content)
			if err != nil {
				return fmt.Errorf("Step %s: %w", key, err)
			}
			p.Steps[key] = snap
		case "script":
			snap, err := m.Actions.SnapshotAction(ctx, p.WorkspaceID, v.Path)
			if err != nil {
				return fmt.Errorf("Step %s: %w", key, err)
			}
			p.Steps[key] = snap
		case "plugin":
			if m.Plugins == nil {
				return fmt.Errorf("Step %s: plugin steps are unavailable", key)
			}
			if err := m.Plugins.CheckFlowStep(ctx, v.Path, v.Connection); err != nil {
				return fmt.Errorf("Step %s: %w", key, err)
			}
		case "flow":
			sub, err := m.load(ctx, p.WorkspaceID, v.Path)
			if errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("Step %s: no Flow %s in this workspace", key, v.Path)
			}
			if err != nil {
				return fmt.Errorf("Step %s: %w", key, err)
			}
			if sub.WorkspaceID != p.WorkspaceID {
				return fmt.Errorf("Step %s: Flow %s is in another workspace", key, sub.Name)
			}
			for _, id := range stack {
				if id == sub.ID {
					return errCycle
				}
			}
			if sub.Kind == KindGraph {
				return fmt.Errorf("Step %s: Flow %s is a graph Flow; run it from a graph Flow's Run Flow node", key, sub.Name)
			}
			if err = check(sub.Definition); err != nil {
				return fmt.Errorf("Step %s: subflow %s: %w", key, sub.Name, err)
			}
			if err = m.callerMayRunFlow(ctx, p, sub); err != nil {
				return fmt.Errorf("Step %s: %w", key, err)
			}
			p.Subflows[key] = *sub.Definition
			p.editors = append(p.editors, sub.UpdatedBy)
			return m.resolve(ctx, p, key+">", *sub.Definition, append(append([]string{}, stack...), sub.ID), owner, name)
		}
		return nil
	})
}

// PrepareSchedule prepares a run of a saved flow with its default inputs,
// for Schedules and webhooks. It returns the flow's version.
func (m *Module) PrepareSchedule(ctx context.Context, id string) (jobs.Prepared, int, error) {
	f, err := m.load(ctx, "", id)
	if err != nil {
		return jobs.Prepared{}, 0, errors.New("Flow not found")
	}
	p, err := m.planFlow(ctx, f, map[string]any{}, false)
	if err != nil {
		return jobs.Prepared{}, 0, fmt.Errorf("Flow %s: %w", f.Name, err)
	}
	prepared, err := jobs.Prepare("flow.run", "flow:"+f.ID, "Flow: "+f.Name, p)
	return prepared, f.Version, err
}

// PrepareWebhook prepares a Git webhook's run of a saved flow with its
// default inputs as the trigger's owner, refusing it when its owner may not
// run a sub-Flow or someone who is not an administrator changed what it
// runs (reviewedStart). It returns the flow's version.
func (m *Module) PrepareWebhook(ctx context.Context, id string, owner platform.User) (jobs.Prepared, int, error) {
	f, err := m.load(ctx, "", id)
	if err != nil {
		return jobs.Prepared{}, 0, errors.New("Flow not found")
	}
	p, err := m.planFlow(ctx, f, map[string]any{}, false)
	if err != nil {
		return jobs.Prepared{}, 0, fmt.Errorf("Flow %s: %w", f.Name, err)
	}
	if err = m.reviewedStart(ctx, m.DB, owner, f, p, "", "Git webhook"); err != nil {
		return jobs.Prepared{}, 0, err
	}
	prepared, err := jobs.Prepare("flow.run", "flow:"+f.ID, "Flow: "+f.Name, p)
	return prepared, f.Version, err
}

// PrepareScheduled prepares a run of a saved flow with inputs, for
// Schedules and HTTP routes; loose drops inputs the flow does not take.
// Runs follow by flow:<execution>.
func (m *Module) PrepareScheduled(ctx context.Context, id string, args map[string]any, loose bool) (actions.Starter, int, error) {
	f, err := m.load(ctx, "", id)
	if err != nil {
		return nil, 0, errors.New("Flow not found")
	}
	if args == nil || loose {
		kept := map[string]any{}
		if loose && f.schema() != nil {
			for _, n := range f.schema().Names() {
				if v, ok := args[n]; ok {
					kept[n] = v
				}
			}
		} else {
			for k, v := range args {
				kept[k] = v
			}
		}
		args = kept
	}
	p, err := m.planFlow(ctx, f, args, false)
	if err != nil {
		return nil, 0, fmt.Errorf("Flow %s: %w", f.Name, err)
	}
	prepared, err := jobs.Prepare("flow.run", "flow:"+f.ID, "Flow: "+f.Name, p)
	if err != nil {
		return nil, 0, err
	}
	editors := m.editors(ctx, f, p)
	return func(ctx context.Context, tx pgx.Tx, u platform.User, unique bool) (string, string, error) {
		// A Schedule's or Route's owner raised for this Flow alone needs run
		// access to every sub-Flow it runs too.
		if workspaces.Delegated(ctx) {
			if err := m.subFlowsAllowed(ctx, tx, ownRole(ctx, u), p); err != nil {
				m.blocked(ctx, ownRole(ctx, u), f.ID, "", err.Error())
				return "", "", err
			}
		}
		if err := actions.CheckReviewed(ctx, tx, u, editors); err != nil {
			return "", "", err
		}
		if !unique {
			j, err := m.enqueueRun(ctx, tx, u, f, p, prepared.Label)
			return j.ID, "flow:" + j.ID, err
		}
		j, err := m.Jobs.EnqueueTx(ctx, tx, u, prepared.Kind, "flow-step:"+platform.ID(), prepared.Label, prepared.Payload)
		return j.ID, "flow:" + j.ID, err
	}, f.Version, nil
}

// editors are who last saved what a plan of a saved flow runs: the flow,
// its subflows, the Actions its steps run and the shared modules they
// import, for actions.CheckReviewed.
func (m *Module) editors(ctx context.Context, f Flow, p plan) []string {
	out := append([]string{f.UpdatedBy}, p.editors...)
	for _, s := range p.Steps {
		id := s.ActionID
		if id == f.ID {
			// Inline scripts are the flow's own.
			id = ""
		}
		out = append(out, actions.ActionEditors(ctx, m.DB, p.WorkspaceID, id, actions.SharedNames(s.Runtime, s.Shared))...)
	}
	return out
}

// begin records a run when its coordinator starts, whoever queued it.
func (m *Module) begin(ctx context.Context, job string, p plan) {
	kind, def := KindOpenFlow, any(p.Root)
	if p.Kind == KindGraph {
		kind, def = KindGraph, p.Graph
	}
	source := p.Source
	if p.Test {
		source = "test"
	} else if source == "" && p.RestartOf != "" {
		source = "restart"
	}
	_, _ = m.DB.Exec(ctx, `INSERT INTO flow_runs(job_id,flow_id,version,test,definition,kind,source,retry_of,attempt,error_of) VALUES($1,$2,$3,$4,$5,$6,$7,NULLIF($8,'')::uuid,$9,NULLIF($10,'')::uuid) ON CONFLICT DO NOTHING`,
		job, p.FlowID, p.Version, p.Test, m.seal(def), kind, source, p.RetryOf, p.Attempt, p.ErrorOf)
	if tenant.Of(ctx) != tenant.Platform && p.FlowID != "" {
		// Executions' own events stay the platform's, so a tenant's open
		// Flows page hears of a new run this way.
		_ = live.Publish(ctx, m.DB, "/flows/"+p.FlowID+"/runs")
	}
}

func trimName(s string) string { return strings.TrimSpace(s) }

// PrepareCall prepares a run of a saved flow, named by name or ID in a
// workspace, for a durable workflow's call. Each call has its own
// resource, so calls of one flow never block each other.
func (m *Module) PrepareCall(ctx context.Context, workspaceID, ref string, input map[string]any) (jobs.Prepared, error) {
	f, err := m.load(ctx, workspaceID, ref)
	if err != nil || f.WorkspaceID != workspaceID {
		return jobs.Prepared{}, fmt.Errorf("No Flow %s in this workspace", ref)
	}
	if input == nil {
		input = map[string]any{}
	}
	p, err := m.planFlow(ctx, f, input, false)
	if err != nil {
		return jobs.Prepared{}, fmt.Errorf("Flow %s: %w", f.Name, err)
	}
	p.Source = "call"
	return jobs.Prepare("flow.run", "flow-step:"+platform.ID(), "Flow: "+f.Name, p)
}
