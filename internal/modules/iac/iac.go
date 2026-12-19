// Package iac is the infrastructure-as-code runner (docs/IAC.md). IC1
// keeps projects (a Git repository, a path and a pinned tool image),
// their environments (where and how a plan runs) and variables, runner
// images, and plan runs. IC2 adds applies of approved plans, the built-in
// state backend and merge request comments.
//
// A plan runs code from a repository and from providers, so it never runs
// in Core: each run is an execution (kind iac.plan) that starts one
// disposable container on the runner its environment chose, with no host
// mounts, no container socket, every capability dropped, limits on CPU,
// memory, processes, file size and time, and the network the environment
// allows (none by default). Core fetches the commit itself, checks and
// rewrites the archive (no links out of the folder, no huge files, no CLI
// configuration or hooks from the repository) and copies it in; secrets
// travel in a file the container reads once and deletes, never in the
// container's configuration or arguments, and are masked in the output.
// The plan file comes back sealed with its own read right; the resource
// diff keeps no sensitive value.
//
// An apply (kind iac.apply) runs exactly one sealed plan after its
// Approvals: the same commit, variables, image digest and state version,
// or it is refused and a new plan is needed. It checks the Change Calendar
// when it starts, holds the state lock, and an apply that was interrupted
// is reported as outcome unknown and never run again by itself.
//
// Every table is tenant-owned and queries filter by the request's tenant;
// the area stays closed inside tenants (no tenant route reaches /api/iac).
package iac

import (
	"context"
	"io"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/modules/builders"
	"wemanageit/internal/modules/containers"
	"wemanageit/internal/modules/credentials"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/git"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/tenancy"
)

// Kind is the execution kind of a plan run, ApplyKind of an apply.
const (
	Kind      = "iac.plan"
	ApplyKind = "iac.apply"
)

// Module serves projects, environments, variables, runner images and runs.
type Module struct {
	DB    *pgxpool.Pool
	Vault *platform.Vault
	Jobs  *jobs.Module
	// Git fetches commits with the repository's own account and CA.
	Git *git.Module
	// Environments reads a runner Server (kind docker) and its TLS.
	Environments *environments.Module
	// Builders leases a server from a Build Runner pool.
	Builders *builders.Module
	// Engine opens a runner Server's Docker API; tests replace it.
	Engine func(ctx context.Context, environmentID string) (*containers.Engine, error)
	// Pull pulls an image onto a runner Server (containers.Module.Pull).
	Pull func(ctx context.Context, environmentID, image string, out io.Writer) error
	// RemoteDigest asks a registry for an image's digest
	// (registries.Module.RemoteDigest), for Look Up Digest.
	RemoteDigest func(ctx context.Context, environmentID, image string) (string, error)
	// Resources opens a project's Credential as the person who started
	// the run (connresources); Service records its use.
	Resources credentials.Resources
	Service   credentials.Service
	// Principals are a person's principal names (user:<id>, the Everyone
	// group and their groups): auth.Module.Principals.
	Principals func(ctx context.Context, userID string) []string
	// HasRight reports whether a person holds a right (auth.Module.HasRight).
	HasRight func(ctx context.Context, userID, right string) bool
	// CanExecute reports whether a person may run things on a Server
	// (auth.Module.CanExecute with kind "server").
	CanExecute func(ctx context.Context, userID, kind, id string) bool
	// MayUseCredential reports whether a person may use a Credential of a
	// workspace (connresources.Module.MayUse).
	MayUseCredential func(ctx context.Context, userID, workspace, id string) error
	// StepUp asks for a recent sign-in (auth.Module.Recent).
	StepUp func(w http.ResponseWriter, r *http.Request) bool
	// CoreEngineIDs are the IDs of the Docker engines on Core's own host,
	// so a runner that is Core's host, even through an agent, is refused.
	CoreEngineIDs func(ctx context.Context) []string
	// Approvals opens, reads and closes the Approvals an apply waits for
	// (approvals.Module); ApprovalOpen is nil when Approvals are off.
	ApprovalOpen  func(ctx context.Context, q approvals.Request) (approvals.Approval, error)
	ApprovalClose func(ctx context.Context, kind, run string)
	ApprovalByID  func(ctx context.Context, id string) (approvals.Approval, error)
	// ChangeGate asks the Change Calendar whether an apply may go ahead now.
	ChangeGate func(ctx context.Context, u platform.User, kind, label string, automatic bool) error
	// RunnerSSH signs a run's short-lived SSH certificate for a login on
	// Servers as the person the run acts as (stepca.Module.RunnerAccess),
	// valid for lifetime; a lifetime of zero signs nothing and only reports
	// the Servers the run would reach. SSHCertMax is the longest a
	// certificate may last (an hour when unset).
	RunnerSSH  func(ctx context.Context, u platform.User, servers []string, login, keyID string, lifetime time.Duration) (SSHAccess, error)
	SSHCertMax time.Duration
	// Alert raises (or resolves) an alert about an environment: drift.
	Alert func(ctx context.Context, key, environmentID, name, level, title, message string, raise bool) error
	// Now is the clock; tests replace it.
	Now func() time.Time
	// Poll is how often a run waits for its project's earlier run.
	Poll time.Duration

	reapMu sync.Mutex
}

// tables are the module's tables, all tenant-owned.
var tables = []string{"iac_settings", "iac_runner_images", "iac_projects", "iac_environments", "iac_variables", "iac_runs", "iac_plan_files", "iac_networks", "iac_deliveries",
	"iac_state_versions", "iac_state_locks", "iac_state_tokens", "iac_policies", "iac_policy_results", "iac_policy_waivers", "iac_drift_reports", "iac_resources"}

const schema = `
CREATE TABLE IF NOT EXISTS iac_settings(id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
 plan_file_hours integer NOT NULL DEFAULT 24 CHECK(plan_file_hours BETWEEN 1 AND 168),
 max_source_mb integer NOT NULL DEFAULT 64 CHECK(max_source_mb BETWEEN 1 AND 512),
 max_file_mb integer NOT NULL DEFAULT 16 CHECK(max_file_mb BETWEEN 1 AND 256),
 max_files integer NOT NULL DEFAULT 20000 CHECK(max_files BETWEEN 10 AND 200000),
 updated_by text NOT NULL DEFAULT '',updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS iac_runner_images(id uuid PRIMARY KEY DEFAULT gen_random_uuid(),name text NOT NULL,
 tool text NOT NULL CHECK(tool IN ('tofu','terraform')),version text NOT NULL DEFAULT '',image text NOT NULL,
 licence text NOT NULL DEFAULT '',created_by text NOT NULL DEFAULT '',created_at timestamptz NOT NULL DEFAULT now(),
 updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS iac_projects(id uuid PRIMARY KEY DEFAULT gen_random_uuid(),name text NOT NULL,
 description text NOT NULL DEFAULT '',repository_id text NOT NULL,branch text NOT NULL DEFAULT '',path text NOT NULL DEFAULT '.',
 image_id uuid NOT NULL REFERENCES iac_runner_images(id) ON DELETE RESTRICT,workspace_id text NOT NULL DEFAULT '',
 access text[] NOT NULL DEFAULT '{}',webhook_secret text NOT NULL DEFAULT '',webhook_owner text NOT NULL DEFAULT '',
 push_plans boolean NOT NULL DEFAULT false,merge_request_plans boolean NOT NULL DEFAULT false,fork_plans boolean NOT NULL DEFAULT false,
 trusted_authors text[] NOT NULL DEFAULT '{}',version integer NOT NULL DEFAULT 1,created_by text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now(),updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS iac_environments(id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
 project_id uuid NOT NULL REFERENCES iac_projects(id) ON DELETE CASCADE,name text NOT NULL,
 runner_kind text NOT NULL CHECK(runner_kind IN ('server','builder')),runner_id text NOT NULL,
 network text NOT NULL DEFAULT 'none',proxy_url text NOT NULL DEFAULT '',
 cpus numeric(5,2) NOT NULL DEFAULT 1 CHECK(cpus BETWEEN 0.25 AND 16),memory_mb integer NOT NULL DEFAULT 1024 CHECK(memory_mb BETWEEN 256 AND 16384),
 disk_mb integer NOT NULL DEFAULT 2048 CHECK(disk_mb BETWEEN 256 AND 51200),pids integer NOT NULL DEFAULT 512 CHECK(pids BETWEEN 64 AND 4096),
 timeout_minutes integer NOT NULL DEFAULT 30 CHECK(timeout_minutes BETWEEN 1 AND 240),
 disk_quota boolean NOT NULL DEFAULT false,backend text NOT NULL DEFAULT 'repository' CHECK(backend IN ('repository','none')),
 workspace_name text NOT NULL DEFAULT '',credential_id text NOT NULL DEFAULT '',version integer NOT NULL DEFAULT 1,
 created_at timestamptz NOT NULL DEFAULT now(),updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS iac_variables(id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
 project_id uuid NOT NULL REFERENCES iac_projects(id) ON DELETE CASCADE,
 environment_id uuid REFERENCES iac_environments(id) ON DELETE CASCADE,name text NOT NULL,
 kind text NOT NULL CHECK(kind IN ('terraform','env')),source text NOT NULL CHECK(source IN ('value','reference')),
 sensitive boolean NOT NULL DEFAULT false,value text NOT NULL DEFAULT '',reference text NOT NULL DEFAULT '',
 created_by text NOT NULL DEFAULT '',created_at timestamptz NOT NULL DEFAULT now(),updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS iac_runs(id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
 project_id uuid NOT NULL REFERENCES iac_projects(id) ON DELETE CASCADE,
 environment_id uuid NOT NULL REFERENCES iac_environments(id) ON DELETE CASCADE,job_id text NOT NULL DEFAULT '',
 trigger text NOT NULL CHECK(trigger IN ('manual','push','merge_request')),commit text NOT NULL DEFAULT '',
 merge_request text NOT NULL DEFAULT '',untrusted boolean NOT NULL DEFAULT false,credentials_given boolean NOT NULL DEFAULT false,
 state text NOT NULL DEFAULT 'queued' CHECK(state IN ('queued','running','planned','no_changes','failed','cancelled')),
 adds integer NOT NULL DEFAULT 0,changes integer NOT NULL DEFAULT 0,destroys integer NOT NULL DEFAULT 0,imports integer NOT NULL DEFAULT 0,
 diff text NOT NULL DEFAULT '',error text NOT NULL DEFAULT '',started_by text NOT NULL DEFAULT '',started_by_id text NOT NULL DEFAULT '',
 runner_environment text NOT NULL DEFAULT '',container text NOT NULL DEFAULT '',cleaned boolean NOT NULL DEFAULT true,
 created_at timestamptz NOT NULL DEFAULT now(),started_at timestamptz,finished_at timestamptz);
CREATE INDEX IF NOT EXISTS iac_runs_project ON iac_runs(project_id,created_at DESC);
CREATE INDEX IF NOT EXISTS iac_runs_open ON iac_runs(created_at) WHERE state IN ('queued','running') OR NOT cleaned;
CREATE TABLE IF NOT EXISTS iac_plan_files(run_id uuid PRIMARY KEY REFERENCES iac_runs(id) ON DELETE CASCADE,
 plan text NOT NULL,bytes integer NOT NULL,expires_at timestamptz NOT NULL,created_at timestamptz NOT NULL DEFAULT now());
CREATE INDEX IF NOT EXISTS iac_plan_files_expiry ON iac_plan_files(expires_at);
CREATE TABLE IF NOT EXISTS iac_networks(id uuid PRIMARY KEY DEFAULT gen_random_uuid(),environment_id text NOT NULL,name text NOT NULL,
 untrusted boolean NOT NULL DEFAULT false,created_by text NOT NULL DEFAULT '',created_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS iac_deliveries(project_id uuid NOT NULL REFERENCES iac_projects(id) ON DELETE CASCADE,delivery text NOT NULL,
 received_at timestamptz NOT NULL DEFAULT now(),PRIMARY KEY(project_id,delivery));
ALTER TABLE iac_settings ADD COLUMN IF NOT EXISTS fetch_minutes integer NOT NULL DEFAULT 5 CHECK(fetch_minutes BETWEEN 1 AND 30);
ALTER TABLE iac_runner_images ADD COLUMN IF NOT EXISTS approved_image text NOT NULL DEFAULT '';
ALTER TABLE iac_runner_images ADD COLUMN IF NOT EXISTS approved_by text NOT NULL DEFAULT '';
ALTER TABLE iac_runs ADD COLUMN IF NOT EXISTS approved_by text NOT NULL DEFAULT '';
ALTER TABLE iac_runs ADD COLUMN IF NOT EXISTS approved_from text NOT NULL DEFAULT '';
ALTER TABLE iac_runs ADD COLUMN IF NOT EXISTS kind text NOT NULL DEFAULT 'plan';
ALTER TABLE iac_runs ADD COLUMN IF NOT EXISTS plan_run_id uuid;
ALTER TABLE iac_runs ADD COLUMN IF NOT EXISTS fingerprint text NOT NULL DEFAULT '';
ALTER TABLE iac_runs ADD COLUMN IF NOT EXISTS image text NOT NULL DEFAULT '';
ALTER TABLE iac_runs ADD COLUMN IF NOT EXISTS state_version text NOT NULL DEFAULT '';
ALTER TABLE iac_runs ADD COLUMN IF NOT EXISTS state_serial bigint NOT NULL DEFAULT -1;
ALTER TABLE iac_runs ADD COLUMN IF NOT EXISTS approvals_needed integer NOT NULL DEFAULT 0;
ALTER TABLE iac_runs ADD COLUMN IF NOT EXISTS approvers text[] NOT NULL DEFAULT '{}';
ALTER TABLE iac_runs ADD COLUMN IF NOT EXISTS approval_id text NOT NULL DEFAULT '';
ALTER TABLE iac_runs ADD COLUMN IF NOT EXISTS applying boolean NOT NULL DEFAULT false;
ALTER TABLE iac_runs ADD COLUMN IF NOT EXISTS outputs text NOT NULL DEFAULT '';
ALTER TABLE iac_runs ADD COLUMN IF NOT EXISTS commented boolean NOT NULL DEFAULT false;
ALTER TABLE iac_runs DROP CONSTRAINT IF EXISTS iac_runs_state_check;
ALTER TABLE iac_runs DROP CONSTRAINT IF EXISTS iac_runs_trigger_check;
DO $$ BEGIN
 IF NOT EXISTS(SELECT 1 FROM pg_constraint WHERE conname='iac_runs_state_v2' AND conrelid='iac_runs'::regclass) THEN
  ALTER TABLE iac_runs ADD CONSTRAINT iac_runs_state_v2 CHECK(state IN ('queued','running','planned','no_changes','failed','cancelled',
   'waiting','rejected','applied','outcome_unknown'));
  ALTER TABLE iac_runs ADD CONSTRAINT iac_runs_trigger_v2 CHECK(trigger IN ('manual','push','merge_request','merge'));
  ALTER TABLE iac_runs ADD CONSTRAINT iac_runs_kind CHECK(kind IN ('plan','apply'));
 END IF;
END $$;
ALTER TABLE iac_projects ADD COLUMN IF NOT EXISTS request_comments boolean NOT NULL DEFAULT false;
ALTER TABLE iac_environments ADD COLUMN IF NOT EXISTS approvals integer NOT NULL DEFAULT 1 CHECK(approvals BETWEEN 1 AND 2);
ALTER TABLE iac_environments ADD COLUMN IF NOT EXISTS approver_groups text[] NOT NULL DEFAULT '{}';
ALTER TABLE iac_environments ADD COLUMN IF NOT EXISTS safe boolean NOT NULL DEFAULT false;
ALTER TABLE iac_environments ADD COLUMN IF NOT EXISTS apply_on_merge boolean NOT NULL DEFAULT false;
ALTER TABLE iac_environments DROP CONSTRAINT IF EXISTS iac_environments_backend_check;
DO $$ BEGIN
 IF NOT EXISTS(SELECT 1 FROM pg_constraint WHERE conname='iac_environments_backend_v2' AND conrelid='iac_environments'::regclass) THEN
  ALTER TABLE iac_environments ADD CONSTRAINT iac_environments_backend_v2 CHECK(backend IN ('repository','none','builtin'));
 END IF;
END $$;
CREATE TABLE IF NOT EXISTS iac_state_versions(id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
 environment_id uuid NOT NULL REFERENCES iac_environments(id) ON DELETE CASCADE,serial bigint NOT NULL,lineage text NOT NULL DEFAULT '',
 state text NOT NULL,bytes integer NOT NULL,source text NOT NULL CHECK(source IN ('apply','upload','client','rollback')),
 run_id text NOT NULL DEFAULT '',created_by text NOT NULL DEFAULT '',created_at timestamptz NOT NULL DEFAULT now());
CREATE INDEX IF NOT EXISTS iac_state_versions_env ON iac_state_versions(environment_id,created_at DESC);
CREATE TABLE IF NOT EXISTS iac_state_locks(environment_id uuid PRIMARY KEY REFERENCES iac_environments(id) ON DELETE CASCADE,
 lock_id text NOT NULL,holder text NOT NULL,info text NOT NULL DEFAULT '',created_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS iac_state_tokens(id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
 environment_id uuid NOT NULL REFERENCES iac_environments(id) ON DELETE CASCADE,name text NOT NULL,hash text NOT NULL,
 created_by text NOT NULL DEFAULT '',created_at timestamptz NOT NULL DEFAULT now(),last_used timestamptz);
CREATE UNIQUE INDEX IF NOT EXISTS iac_state_tokens_hash ON iac_state_tokens(hash);
ALTER TABLE iac_runs ADD COLUMN IF NOT EXISTS approver_ids text[] NOT NULL DEFAULT '{}';
ALTER TABLE iac_runs ADD COLUMN IF NOT EXISTS approval_groups text[] NOT NULL DEFAULT '{}';
ALTER TABLE iac_runs ADD COLUMN IF NOT EXISTS approval_safe boolean NOT NULL DEFAULT false;
ALTER TABLE iac_runs ADD COLUMN IF NOT EXISTS state_rescued boolean NOT NULL DEFAULT false;
ALTER TABLE iac_state_tokens ADD COLUMN IF NOT EXISTS created_by_id text NOT NULL DEFAULT '';
ALTER TABLE iac_state_tokens ADD COLUMN IF NOT EXISTS expires_at timestamptz;
UPDATE iac_state_tokens SET expires_at=created_at+interval '90 days' WHERE expires_at IS NULL;
ALTER TABLE iac_state_versions DROP CONSTRAINT IF EXISTS iac_state_versions_source_check;
DO $$ BEGIN
 IF NOT EXISTS(SELECT 1 FROM pg_constraint WHERE conname='iac_state_versions_source_v2' AND conrelid='iac_state_versions'::regclass) THEN
  ALTER TABLE iac_state_versions ADD CONSTRAINT iac_state_versions_source_v2 CHECK(source IN ('apply','upload','client','rollback','interrupted'));
 END IF;
END $$;
ALTER TABLE iac_runner_images DROP CONSTRAINT IF EXISTS iac_runner_images_tool_check;
ALTER TABLE iac_variables DROP CONSTRAINT IF EXISTS iac_variables_kind_check;
ALTER TABLE iac_projects ADD COLUMN IF NOT EXISTS playbook text NOT NULL DEFAULT '';
ALTER TABLE iac_environments ADD COLUMN IF NOT EXISTS server_tags text[] NOT NULL DEFAULT '{}';
ALTER TABLE iac_environments ADD COLUMN IF NOT EXISTS servers text[] NOT NULL DEFAULT '{}';
ALTER TABLE iac_environments ADD COLUMN IF NOT EXISTS ssh_login text NOT NULL DEFAULT '';
ALTER TABLE iac_environments ADD COLUMN IF NOT EXISTS schedule_hours integer NOT NULL DEFAULT 0 CHECK(schedule_hours BETWEEN 0 AND 168);
ALTER TABLE iac_environments ADD COLUMN IF NOT EXISTS schedule_owner_id text NOT NULL DEFAULT '';
ALTER TABLE iac_environments ADD COLUMN IF NOT EXISTS schedule_owner text NOT NULL DEFAULT '';
ALTER TABLE iac_environments ADD COLUMN IF NOT EXISTS schedule_next timestamptz;
ALTER TABLE iac_environments ADD COLUMN IF NOT EXISTS schedule_note text NOT NULL DEFAULT '';
ALTER TABLE iac_runs ADD COLUMN IF NOT EXISTS limit_hosts text NOT NULL DEFAULT '';
ALTER TABLE iac_runs ADD COLUMN IF NOT EXISTS run_tags text NOT NULL DEFAULT '';
ALTER TABLE iac_environments ADD COLUMN IF NOT EXISTS check_login text NOT NULL DEFAULT '';
ALTER TABLE iac_environments ADD COLUMN IF NOT EXISTS auto_host_checks boolean NOT NULL DEFAULT false;
ALTER TABLE iac_environments ADD COLUMN IF NOT EXISTS show_diff boolean NOT NULL DEFAULT false;
ALTER TABLE iac_runs ADD COLUMN IF NOT EXISTS host_access text NOT NULL DEFAULT '';
ALTER TABLE iac_environments ADD COLUMN IF NOT EXISTS cost_estimate boolean NOT NULL DEFAULT false;
ALTER TABLE iac_environments ADD COLUMN IF NOT EXISTS scan_images text[] NOT NULL DEFAULT '{}';
ALTER TABLE iac_environments ADD COLUMN IF NOT EXISTS scan_fail_at text NOT NULL DEFAULT '';
ALTER TABLE iac_runs ADD COLUMN IF NOT EXISTS cost text NOT NULL DEFAULT '';
ALTER TABLE iac_runs ADD COLUMN IF NOT EXISTS overrides text NOT NULL DEFAULT '';
ALTER TABLE iac_runs DROP CONSTRAINT IF EXISTS iac_runs_trigger_v4;
ALTER TABLE iac_runs DROP CONSTRAINT IF EXISTS iac_runs_trigger_v2;
ALTER TABLE iac_runs DROP CONSTRAINT IF EXISTS iac_runs_trigger_v3;
DO $$ BEGIN
 IF NOT EXISTS(SELECT 1 FROM pg_constraint WHERE conname='iac_runner_images_tool_v2' AND conrelid='iac_runner_images'::regclass) THEN
  ALTER TABLE iac_runner_images ADD CONSTRAINT iac_runner_images_tool_v2 CHECK(tool IN ('tofu','terraform','ansible','pulumi','tflint','checkov','trivy'));
 END IF;
 IF EXISTS(SELECT 1 FROM pg_constraint WHERE conname='iac_runner_images_tool_v2' AND conrelid='iac_runner_images'::regclass AND NOT pg_get_constraintdef(oid) LIKE '%pulumi%') THEN
  ALTER TABLE iac_runner_images DROP CONSTRAINT iac_runner_images_tool_v2;
  ALTER TABLE iac_runner_images ADD CONSTRAINT iac_runner_images_tool_v2 CHECK(tool IN ('tofu','terraform','ansible','pulumi','tflint','checkov','trivy'));
 END IF;
 IF NOT EXISTS(SELECT 1 FROM pg_constraint WHERE conname='iac_variables_kind_v2' AND conrelid='iac_variables'::regclass) THEN
  ALTER TABLE iac_variables ADD CONSTRAINT iac_variables_kind_v2 CHECK(kind IN ('terraform','env','ansible','vault'));
 END IF;
 IF NOT EXISTS(SELECT 1 FROM pg_constraint WHERE conname='iac_runs_trigger_v5' AND conrelid='iac_runs'::regclass) THEN
  ALTER TABLE iac_runs ADD CONSTRAINT iac_runs_trigger_v5 CHECK(trigger IN ('manual','push','merge_request','merge','schedule','flow','autoscale'));
 END IF;
END $$;
CREATE INDEX IF NOT EXISTS iac_environments_schedule ON iac_environments(schedule_next) WHERE schedule_hours>0;
`

// keys are the unique keys, made once tenant_id is there: names are
// unique within a tenant (projects, images) or project (environments,
// variables of one scope).
const keys = `
CREATE UNIQUE INDEX IF NOT EXISTS iac_settings_tenant ON iac_settings(tenant_id);
CREATE UNIQUE INDEX IF NOT EXISTS iac_projects_name ON iac_projects(tenant_id,lower(name));
CREATE UNIQUE INDEX IF NOT EXISTS iac_runner_images_name ON iac_runner_images(tenant_id,lower(name));
CREATE UNIQUE INDEX IF NOT EXISTS iac_environments_name ON iac_environments(project_id,lower(name));
CREATE UNIQUE INDEX IF NOT EXISTS iac_variables_name ON iac_variables(project_id,coalesce(environment_id,'00000000-0000-0000-0000-000000000000'::uuid),kind,name);
CREATE INDEX IF NOT EXISTS iac_runs_tenant ON iac_runs(tenant_id,created_at DESC);
CREATE UNIQUE INDEX IF NOT EXISTS iac_networks_name ON iac_networks(tenant_id,environment_id,name);
`

// New creates the tables on first start and makes them tenant-owned.
func New(ctx context.Context, db *pgxpool.Pool, vault *platform.Vault, queue *jobs.Module, g *git.Module, env *environments.Module) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.iac.schema'))`); err != nil {
		return nil, err
	}
	for _, s := range []string{schema, policySchema, driftSchema, resourceSchema} {
		if _, err = tx.Exec(ctx, s); err != nil {
			return nil, err
		}
	}
	for _, t := range tables {
		if err = tenancy.Own(ctx, tx, t); err != nil {
			return nil, err
		}
	}
	if _, err = tx.Exec(ctx, keys+policyKeys+readmeKeys+autoscaleKeys); err != nil {
		return nil, err
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	m := &Module{DB: db, Vault: vault, Jobs: queue, Git: g, Environments: env, Now: time.Now}
	if queue != nil {
		// Plans bound their own time (each environment's limit), so the
		// execution timeout does not stop a long one early.
		queue.HandleLong(Kind, m.execute, 4*time.Hour+10*time.Minute)
		// Run output is read through the project (GET /api/iac/runs/{id}),
		// which hides runs of projects the reader may not see; the
		// Executions API shows it to instance administrators only.
		queue.AdminOnly(Kind)
		queue.HandleLong(ApplyKind, m.execute, 4*time.Hour+10*time.Minute)
		queue.AdminOnly(ApplyKind)
		// An apply that has started, or may have, is never stopped through
		// the Executions API either.
		queue.GuardCancel(ApplyKind, m.applyCancellable)
	}
	return m, nil
}

// Register adds the routes.
func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/iac/overview", m.overview)
	mux.HandleFunc("GET /api/iac/projects", m.listProjects)
	mux.HandleFunc("POST /api/iac/projects", m.createProject)
	mux.HandleFunc("GET /api/iac/projects/{id}", m.getProject)
	mux.HandleFunc("GET /api/iac/projects/{id}/readme", m.readme)
	mux.HandleFunc("PUT /api/iac/projects/{id}", m.updateProject)
	mux.HandleFunc("DELETE /api/iac/projects/{id}", m.removeProject)
	mux.HandleFunc("POST /api/iac/projects/{id}/webhook", m.rotateWebhook)
	mux.HandleFunc("POST /api/iac/projects/{id}/webhook/confirm", m.confirmWebhook)
	mux.HandleFunc("POST /api/iac/projects/{id}/environments", m.createEnvironment)
	mux.HandleFunc("PUT /api/iac/environments/{id}", m.updateEnvironment)
	mux.HandleFunc("DELETE /api/iac/environments/{id}", m.removeEnvironment)
	mux.HandleFunc("POST /api/iac/projects/{id}/variables", m.createVariable)
	mux.HandleFunc("PUT /api/iac/variables/{id}", m.updateVariable)
	mux.HandleFunc("DELETE /api/iac/variables/{id}", m.removeVariable)
	mux.HandleFunc("POST /api/iac/environments/{id}/plan", m.plan)
	mux.HandleFunc("POST /api/iac/environments/{id}/check-on-hosts", m.checkOnHosts)
	mux.HandleFunc("GET /api/iac/runs", m.listRuns)
	mux.HandleFunc("GET /api/iac/runs/{id}", m.getRun)
	mux.HandleFunc("POST /api/iac/runs/{id}/cancel", m.cancelRun)
	mux.HandleFunc("GET /api/iac/runs/{id}/review", m.reviewRun)
	mux.HandleFunc("POST /api/iac/runs/{id}/approve", m.approveRun)
	mux.HandleFunc("GET /api/iac/runs/{id}/plan-file", m.planFile)
	mux.HandleFunc("POST /api/iac/runs/{id}/apply", m.requestApply)
	mux.HandleFunc("GET /api/iac/environments/{id}/state", m.stateOverview)
	mux.HandleFunc("GET /api/iac/environments/{id}/state/download", m.downloadState)
	mux.HandleFunc("POST /api/iac/environments/{id}/state", m.uploadState)
	mux.HandleFunc("POST /api/iac/environments/{id}/state/versions/{version}/rollback", m.rollbackState)
	mux.HandleFunc("POST /api/iac/environments/{id}/state/unlock", m.unlockState)
	mux.HandleFunc("GET /api/iac/environments/{id}/outputs", m.readOutputs)
	mux.HandleFunc("POST /api/iac/environments/{id}/state-tokens", m.createStateToken)
	mux.HandleFunc("DELETE /api/iac/state-tokens/{id}", m.removeStateToken)
	mux.HandleFunc("POST /api/iac/state-tokens/{id}/renew", m.renewStateToken)
	mux.HandleFunc("GET /api/iac/runner-images", m.listImages)
	mux.HandleFunc("POST /api/iac/runner-images", m.createImage)
	mux.HandleFunc("PUT /api/iac/runner-images/{id}", m.updateImage)
	mux.HandleFunc("DELETE /api/iac/runner-images/{id}", m.removeImage)
	mux.HandleFunc("POST /api/iac/runner-images/digest", m.lookUpDigest)
	mux.HandleFunc("POST /api/iac/runner-images/{id}/approve", m.approveImage)
	mux.HandleFunc("GET /api/iac/networks", m.listNetworks)
	mux.HandleFunc("POST /api/iac/networks", m.createNetwork)
	mux.HandleFunc("DELETE /api/iac/networks/{id}", m.removeNetwork)
	mux.HandleFunc("GET /api/iac/policies", m.listPolicies)
	mux.HandleFunc("POST /api/iac/policies", m.savePolicy)
	mux.HandleFunc("POST /api/iac/policies/test", m.testPolicy)
	mux.HandleFunc("PUT /api/iac/policies/{id}", m.savePolicy)
	mux.HandleFunc("DELETE /api/iac/policies/{id}", m.removePolicy)
	mux.HandleFunc("GET /api/iac/runs/{id}/policies", m.runPolicies)
	mux.HandleFunc("GET /api/iac/waivers", m.listWaivers)
	mux.HandleFunc("POST /api/iac/waivers", m.createWaiver)
	mux.HandleFunc("POST /api/iac/waivers/{id}/revoke", m.revokeWaiver)
	mux.HandleFunc("GET /api/iac/drift", m.listDrift)
	mux.HandleFunc("POST /api/iac/drift/{id}/accept", m.acceptDrift)
	mux.HandleFunc("POST /api/iac/drift/{id}/reconcile", m.reconcileDrift)
	mux.HandleFunc("GET /api/iac/resources", m.listResources)
	mux.HandleFunc("GET /api/iac/settings", m.readSettings)
	mux.HandleFunc("PUT /api/iac/settings", m.saveSettings)
}

// RegisterHooks adds the signed webhook, on the public mux.
func (m *Module) RegisterHooks(mux *http.ServeMux) {
	mux.HandleFunc("POST /hooks/iac/{id}", m.webhook)
	// The Terraform HTTP backend of an environment with built-in state,
	// for clients outside WeManageIt; a state token authenticates.
	mux.HandleFunc("/hooks/iac-state/{id}", m.httpBackend)
}

// Start cleans up after runs (and keeps doing so every minute): runs whose
// execution ended without finishing them, containers left on runners and
// plan files past their time.
func (m *Module) Start(ctx context.Context) error {
	go func() {
		m.backfillResources(ctx)
		t := time.NewTicker(time.Minute)
		defer t.Stop()
		for {
			m.Reap(ctx)
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
	return nil
}

func (m *Module) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

// tenantArg is the request's tenant as a query argument.
func tenantArg(ctx context.Context) int64 { return int64(tenant.Of(ctx)) }

// visible reports whether the person in ctx may see a project: instance
// administrators see every project, and a project with an access list
// shows only to the people and groups on it.
func (m *Module) visible(ctx context.Context, access []string) bool {
	if len(access) == 0 || jobs.InstanceAdmin(ctx) {
		return true
	}
	u := platform.ContextUser(ctx)
	if m.Principals == nil || u.ID == "" {
		return false
	}
	for _, p := range m.Principals(ctx, u.ID) {
		if slices.Contains(access, p) {
			return true
		}
	}
	return false
}

// itoa is strconv.Itoa, for query placeholders.
func itoa(i int) string { return strconv.Itoa(i) }
