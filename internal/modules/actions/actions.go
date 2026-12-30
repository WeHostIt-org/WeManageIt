// Package actions stores TypeScript automation and runs it with Deno through
// Jobs & Executions, using credentials that exist only for the run.
package actions

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/modules/containers"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

const (
	maxScript    = 256 << 10
	maxArguments = 16 << 10
)

type Module struct {
	// DuckDB connects a DuckDB script to its workspace (duckdb.go).
	DuckDB func(context.Context, DuckDBRequest) (DuckDBPrepared, error)
	DB     *pgxpool.Pool
	Vault  *platform.Vault
	Jobs   *jobs.Module
	// Client returns editor declarations and the Deno runtime for the API client.
	Client func() (declarations, runtime string)
	// Deno is the Deno executable; APIBase is the Core URL Actions call back to.
	Deno    string
	APIBase string
	// DenoDir caches remote modules between runs; CodebaseDir keeps
	// uploaded codebases.
	DenoDir     string
	CodebaseDir string
	// Saved and Deleted tell people co-editing an Action about a new
	// version or its deletion.
	Saved   func(id string, version int, by string, draft bool)
	Deleted func(id, by string)
	// Trash snapshots an item into its workspace's trash before it is
	// deleted; nil deletes outright.
	Trash func(ctx context.Context, tx pgx.Tx, kind, id, actor string) error
	// Engine connects to a Docker server and Pull pulls an image onto it
	// with matching registry credentials, for container runtimes.
	Engine func(ctx context.Context, environmentID string) (*containers.Engine, error)
	// PrepareFlow prepares a run of a Flow for a durable workflow's call.
	// Approvals holds the approvals workflows wait for; nil disables them.
	Approvals   *approvals.Module
	PrepareFlow func(ctx context.Context, workspaceID, ref string, input map[string]any) (jobs.Prepared, error)
	Pull        func(ctx context.Context, environmentID, image string, out io.Writer) error
	// StepUp requires a recent sign-in (turning on Run Without Approval);
	// it answers the request when not. nil does not check.
	StepUp func(w http.ResponseWriter, r *http.Request) bool
	// Permits checks a grant such as server:<id>:execute for someone
	// editing through a workspace role; nil refuses them Docker servers.
	Permits func(ctx context.Context, userID, grant string) bool
	// Resources resolves connection resource references in a run's
	// arguments as the run's user (picked are the inputs that choose a
	// resource by name), and Connection opens a resource as a SQL
	// connection string for a dialect. Both hide secret values in the run's
	// output. nil when connection resources are unavailable.
	Resources  func(ctx context.Context, workspaceID, userID, jobID string, args map[string]any, picked []string) (map[string]any, error)
	Connection func(ctx context.Context, workspaceID, userID, jobID, name, dialect string) (dsn, token string, err error)
	// ResourceExists checks a connection resource reference when an Action
	// is saved.
	ResourceExists func(ctx context.Context, workspaceID, name string) bool
	// Files opens a workspace's storage for a SQL run that reads or writes
	// files there, as whoever the run acts as.
	Files func(ctx context.Context, workspaceID, userID, jobID string, write bool) (ObjectFiles, error)
	// Volumes opens a workspace's storage for a run's named volumes, as
	// the run's user; nil when workspace storage is unavailable.
	Volumes func(ctx context.Context, workspaceID, userID, jobID string) (VolumeStore, error)
	// HostAgents reaches Servers' agents for scripts placed on Server
	// hosts, and Members resolves Fleet groups and Servers
	// (fleets.Members); without HostAgents host runs are refused.
	HostAgents HostAgents
	Members    func(ctx context.Context, groupIDs, serverIDs []string) ([]HostMember, error)
	// HostWait is how long a host run waits for an offline Server (15
	// minutes when zero), checking every HostPoll (5 seconds).
	HostWait, HostPoll time.Duration

	versionOnce sync.Once
	version     string
}

type Run struct {
	ID string `json:"id"`
	// Test marks a test run of the draft; Version is the deployed version
	// a run used.
	Test            bool       `json:"test"`
	Version         int        `json:"version"`
	HasResult       bool       `json:"hasResult"`
	State           string     `json:"state"`
	Actor           string     `json:"actor"`
	CancelRequested bool       `json:"cancelRequested"`
	CreatedAt       time.Time  `json:"createdAt"`
	StartedAt       *time.Time `json:"startedAt"`
	FinishedAt      *time.Time `json:"finishedAt"`
}
type Summary struct {
	ID          string    `json:"id"`
	WorkspaceID string    `json:"workspaceId"`
	FolderID    *string   `json:"folderId"`
	Runtime     string    `json:"runtime"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Version     int       `json:"version"`
	UpdatedAt   time.Time `json:"updatedAt"`
	UpdatedBy   string    `json:"updatedBy"`
	LastRun     *Run      `json:"lastRun"`
	// InputSchema is the deployed arguments' JSON schema, with schemas=1.
	InputSchema json.RawMessage `json:"inputSchema,omitempty"`
}
type Action struct {
	ID          string         `json:"id"`
	WorkspaceID string         `json:"workspaceId"`
	FolderID    *string        `json:"folderId"`
	Runtime     string         `json:"runtime"`
	Settings    Settings       `json:"settings"`
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Version     int            `json:"version"`
	UpdatedAt   time.Time      `json:"updatedAt"`
	UpdatedBy   string         `json:"updatedBy"`
	Script      string         `json:"script"`
	Arguments   map[string]any `json:"arguments"`
	Schema      *Schema        `json:"schema"`
	// Codebase is the hash of the codebase deployed with the script.
	Codebase string `json:"codebase"`
	// Draft is the unsaved work everyone editing the Action shares.
	Draft *Draft `json:"draft"`
}
type Input struct {
	// WorkspaceID places a new Action; the default workspace when empty.
	// Moving an existing one goes through the workspace API.
	WorkspaceID string `json:"workspaceId"`
	// Runtime is deno (the default), sql, or a container runtime.
	Runtime     string         `json:"runtime"`
	Settings    Settings       `json:"settings"`
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Script      string         `json:"script"`
	Arguments   map[string]any `json:"arguments"`
	Schema      *Schema        `json:"schema"`
	Version     int            `json:"version"`
	// Codebase is an uploaded codebase's hash; empty for none.
	Codebase string `json:"codebase"`
	// Message is the version's deploy message.
	Message string `json:"message,omitempty"`
	// Lock is a lock generated during local development (wmi actions
	// metadata). It is kept when it matches the Action's dependencies.
	Lock *Lock `json:"lock,omitempty"`
	// workspace is where the Action is or will be, for checking references.
	workspace string
	// agent marks a coding agent's step, which has a default image.
	agent bool
	// id is the saved Action's ID, empty for a new Action or a Flow step.
	id string
}
type RunInput struct {
	Version   int            `json:"version"`
	Arguments map[string]any `json:"arguments"`
	// Source names where the run was started from, such as a dashboard
	// panel's button (dashboard:<id>/panel:<id>) or a live block on a Docs
	// page (docs:<page ID>); it is audited.
	Source string `json:"source,omitempty"`
}

// RuntimeInfo is what the editor needs: the Deno declarations and version,
// and the runtimes and SQL databases Actions can use.
type RuntimeInfo struct {
	Declarations string    `json:"declarations"`
	DenoVersion  string    `json:"denoVersion"`
	Runtimes     []Runtime `json:"runtimes"`
	Dialects     []string  `json:"dialects"`
	// Ecosystems are the package ecosystems Actions can depend on.
	Ecosystems []Ecosystem `json:"ecosystems"`
	// Workflow is the TypeScript workflow helpers, for the editor.
	Workflow string `json:"workflow"`
}
type payload struct {
	ActionID  string         `json:"actionId"`
	Name      string         `json:"name"`
	Runtime   string         `json:"runtime,omitempty"`
	Settings  Settings       `json:"settings"`
	Script    string         `json:"script"`
	Arguments map[string]any `json:"arguments"`
	UserID    string         `json:"userId"`
	// Caps are the caps of the request that started the run (a run
	// token's authors): its own credentials keep them.
	Caps []string `json:"caps,omitempty"`
	// Schema orders the inputs for a main function and marks secrets.
	Schema *Schema `json:"schema,omitempty"`
	// Test runs the draft; Version is the deployed version run.
	Test    bool `json:"test,omitempty"`
	Version int  `json:"version,omitempty"`
	// Shared are the workspace Actions the script imports, by file name;
	// Manifest is what it needs installed and LockKey the lock known when
	// the run was accepted; Codebase is the codebase unpacked next to it.
	Shared   map[string]string `json:"shared,omitempty"`
	Manifest *Manifest         `json:"manifest,omitempty"`
	LockKey  string            `json:"lockKey,omitempty"`
	Codebase string            `json:"codebase,omitempty"`
	// TimeoutSeconds stops the run sooner than the execution timeout (Flow
	// steps).
	TimeoutSeconds int `json:"timeoutSeconds,omitempty"`
	// Workflow makes the run a durable workflow's replay or task.
	Workflow *WorkflowExec `json:"workflow,omitempty"`
	// Files are written next to the script; Agent makes the run a coding
	// agent's (see Snapshot).
	Files map[string]string `json:"files,omitempty"`
	Agent *AgentGrant       `json:"agent,omitempty"`
	// Job is set when the run starts, and Workspace with it.
	// InWorkspace is the workspace of a preview, whose script is not saved.
	InWorkspace string `json:"inWorkspace,omitempty"`
	Job         string `json:"-"`
	extensions  bool
	Workspace   string `json:"-"`
}

const schema = `
CREATE TABLE IF NOT EXISTS actions (
 id uuid PRIMARY KEY, name text NOT NULL UNIQUE, description text NOT NULL DEFAULT '',
 script text NOT NULL, arguments jsonb NOT NULL DEFAULT '{}', version integer NOT NULL DEFAULT 1,
 updated_at timestamptz NOT NULL DEFAULT now(), updated_by text NOT NULL DEFAULT ''
);
ALTER TABLE actions ADD COLUMN IF NOT EXISTS workspace_id uuid NOT NULL DEFAULT '` + workspaces.DefaultID + `',
 ADD COLUMN IF NOT EXISTS folder_id uuid;
ALTER TABLE actions ADD COLUMN IF NOT EXISTS runtime text NOT NULL DEFAULT 'deno',
 ADD COLUMN IF NOT EXISTS settings jsonb NOT NULL DEFAULT '{}';
ALTER TABLE actions ADD COLUMN IF NOT EXISTS schema jsonb NOT NULL DEFAULT '{}',
 ADD COLUMN IF NOT EXISTS draft jsonb;
CREATE TABLE IF NOT EXISTS action_versions (
 action_id uuid NOT NULL, version integer NOT NULL, name text NOT NULL, description text NOT NULL,
 runtime text NOT NULL, settings jsonb NOT NULL, script text NOT NULL, arguments jsonb NOT NULL, schema jsonb NOT NULL,
 message text NOT NULL DEFAULT '', deployed_by text NOT NULL, deployed_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(action_id, version)
);
CREATE TABLE IF NOT EXISTS action_results (
 job_id uuid PRIMARY KEY REFERENCES jobs(id) ON DELETE CASCADE, action_id uuid NOT NULL,
 test boolean NOT NULL DEFAULT false, version integer NOT NULL DEFAULT 0, result json
);
ALTER TABLE actions ADD COLUMN IF NOT EXISTS codebase text NOT NULL DEFAULT '';
ALTER TABLE action_versions ADD COLUMN IF NOT EXISTS codebase text NOT NULL DEFAULT '';
CREATE TABLE IF NOT EXISTS action_locks (
 key text PRIMARY KEY, ecosystem text NOT NULL, installer text NOT NULL, lock jsonb NOT NULL, created_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS action_dependency_sets (
 id uuid PRIMARY KEY, workspace_id uuid NOT NULL, name text NOT NULL, ecosystem text NOT NULL, content text NOT NULL,
 is_default boolean NOT NULL DEFAULT false, updated_at timestamptz NOT NULL DEFAULT now(), updated_by text NOT NULL DEFAULT '',
 UNIQUE(workspace_id, name)
);
CREATE UNIQUE INDEX IF NOT EXISTS action_dependency_sets_default ON action_dependency_sets(workspace_id, ecosystem) WHERE is_default;
CREATE TABLE IF NOT EXISTS action_dependency_settings (
 id boolean PRIMARY KEY DEFAULT true CHECK (id), settings jsonb NOT NULL DEFAULT '{}'
);
CREATE TABLE IF NOT EXISTS action_dep_caches (
 environment_id uuid NOT NULL, key text NOT NULL, volume text NOT NULL, installer text NOT NULL, image text NOT NULL,
 packages integer NOT NULL DEFAULT 0, from_s3 boolean NOT NULL DEFAULT false, ready boolean NOT NULL DEFAULT false,
 created_at timestamptz NOT NULL DEFAULT now(), used_at timestamptz NOT NULL DEFAULT now(), PRIMARY KEY(environment_id, key)
);
CREATE TABLE IF NOT EXISTS action_codebases (
 hash text PRIMARY KEY, size bigint NOT NULL, unpacked bigint NOT NULL, files integer NOT NULL, top text[] NOT NULL DEFAULT '{}',
 uploaded_by text NOT NULL, uploaded_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS workflow_runs (
 id uuid PRIMARY KEY, action_id uuid NOT NULL, workspace_id uuid NOT NULL, name text NOT NULL, version integer NOT NULL DEFAULT 0,
 test boolean NOT NULL DEFAULT false, state text NOT NULL, snapshot text NOT NULL, result json, error text,
 replays integer NOT NULL DEFAULT 0, replay_job uuid, actor_id uuid NOT NULL, actor text NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now(), finished_at timestamptz
);
CREATE INDEX IF NOT EXISTS workflow_runs_action ON workflow_runs(action_id, created_at DESC);
CREATE INDEX IF NOT EXISTS workflow_runs_active ON workflow_runs(updated_at) WHERE state IN ('replaying','waiting');
CREATE TABLE IF NOT EXISTS workflow_tasks (
 run_id uuid NOT NULL REFERENCES workflow_runs(id) ON DELETE CASCADE, seq integer NOT NULL, kind text NOT NULL, name text NOT NULL,
 state text NOT NULL, replay integer NOT NULL, job_id uuid, result json, error text, wake_at timestamptz,
 started_at timestamptz NOT NULL DEFAULT now(), finished_at timestamptz, PRIMARY KEY(run_id, seq)
);
CREATE TABLE IF NOT EXISTS workflow_outputs (
 job_id uuid PRIMARY KEY REFERENCES jobs(id) ON DELETE CASCADE, output json NOT NULL
);
CREATE TABLE IF NOT EXISTS action_tokens (
 job_id uuid PRIMARY KEY REFERENCES jobs(id) ON DELETE CASCADE, digest text NOT NULL UNIQUE,
 user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE, expires_at timestamptz NOT NULL
);
ALTER TABLE action_tokens ADD COLUMN IF NOT EXISTS caps text[] NOT NULL DEFAULT '{}';
`

func New(ctx context.Context, db *pgxpool.Pool, vault *platform.Vault, queue *jobs.Module, client func() (string, string)) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.actions.schema'))`); err != nil {
		return nil, err
	}
	if _, err = tx.Exec(ctx, schema); err != nil {
		return nil, err
	}
	if _, err = tx.Exec(ctx, libSchema); err != nil {
		return nil, err
	}
	if _, err = tx.Exec(ctx, hostSchema); err != nil {
		return nil, err
	}
	if _, err = tx.Exec(ctx, placementMigration, containerRuntimeIDs()); err != nil {
		return nil, err
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	m := &Module{DB: db, Vault: vault, Jobs: queue, Client: client, Deno: "deno", DenoDir: filepath.Join(os.TempDir(), "wemanageit-deno"),
		CodebaseDir: filepath.Join(os.TempDir(), "wemanageit-codebases")}
	queue.Handle("action.run", m.execute)
	m.registerJobs(queue)
	queue.Handle("action.lock", m.executeLock)
	queue.HandleLong("action.host", m.executeHost, hostLimit())
	// Only instance administrators read or cancel host runs' executions.
	queue.AdminOnly("action.host")
	return m, nil
}

func digest(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }

// VerifyToken authenticates a running Action. The token is valid only while its
// job runs without a cancellation request and its user remains an active admin.
func (m *Module) VerifyToken(ctx context.Context, token string) (platform.User, bool) {
	var u platform.User
	err := m.DB.QueryRow(ctx, `SELECT u.id,u.username,u.role FROM action_tokens t JOIN jobs j ON j.id=t.job_id JOIN users u ON u.id=t.user_id
WHERE t.digest=$1 AND t.expires_at>now() AND j.state='running' AND NOT j.cancel_requested AND u.status='active' AND (t.agent IS NULL OR t.agent->>'api'='true')`, digest(token)).Scan(&u.ID, &u.Username, &u.Role)
	return u, err == nil
}

// TokenCaps are the people, other than the one running it, who last saved
// the code a run token belongs to. A request made with the token must be
// one each of them could make too (auth checks it), so the code never acts
// with more than the lesser of its authors' and its runner's access.
func (m *Module) TokenCaps(ctx context.Context, token string) []string {
	var caps []string
	if err := m.DB.QueryRow(ctx, `SELECT caps FROM action_tokens WHERE digest=$1`, digest(token)).Scan(&caps); err != nil {
		return []string{noOne}
	}
	return caps
}

// noOne is a cap nobody satisfies: an author who no longer exists.
const noOne = "00000000-0000-0000-0000-000000000000"

// tokenCaps resolves the run's editors (the Action or Flow, and the shared
// modules it imports) to account IDs, leaving out the runner. An editor
// with no account caps the token at nothing.
func (m *Module) tokenCaps(ctx context.Context, p payload) []string {
	names := ActionEditors(ctx, m.DB, p.Workspace, p.ActionID, SharedNames(p.Runtime, p.Shared))
	var flowEditor string
	if m.DB.QueryRow(ctx, `SELECT updated_by FROM flows WHERE id::text=$1`, p.ActionID).Scan(&flowEditor) == nil {
		names = append(names, flowEditor)
	}
	caps := []string{}
	for _, name := range names {
		if name == "" {
			continue
		}
		var id string
		if err := m.DB.QueryRow(ctx, `SELECT id::text FROM users WHERE username=$1`, name).Scan(&id); err != nil {
			id = noOne
		}
		if id != p.UserID && !slices.Contains(caps, id) {
			caps = append(caps, id)
		}
	}
	// Started by a capped request: those caps stay.
	for _, id := range p.Caps {
		if !slices.Contains(caps, id) {
			caps = append(caps, id)
		}
	}
	return caps
}

// credentials issues the run's API token, valid only while the run lasts;
// done revokes it.
func (m *Module) credentials(ctx context.Context, p payload) (string, func(), error) {
	token := make([]byte, 32)
	if _, err := rand.Read(token); err != nil {
		return "", nil, err
	}
	secret := "wmia_" + hex.EncodeToString(token)
	if p.Agent != nil && m.Jobs != nil {
		// An agent may print its environment.
		m.Jobs.Mask(ctx, p.Job, secret)
	}
	expires := time.Now().Add(2 * time.Hour)
	if d, ok := ctx.Deadline(); ok {
		expires = d
	}
	var agent any
	if p.Agent != nil {
		agent, _ = json.Marshal(p.Agent)
	}
	if _, err := m.DB.Exec(ctx, `INSERT INTO action_tokens(job_id,digest,user_id,expires_at,caps,agent) VALUES($1,$2,$3,$4,$5,$6)`, p.Job, digest(secret), p.UserID, expires, m.tokenCaps(ctx, p), agent); err != nil {
		return "", nil, errors.New("Could not issue Action credentials")
	}
	return secret, func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = m.DB.Exec(cleanup, `DELETE FROM action_tokens WHERE job_id=$1`, p.Job)
	}, nil
}

// PublicURL is the address containers call the API at: the public URL from
// the authentication settings, or Core's own address.
func (m *Module) PublicURL(ctx context.Context) string {
	var public string
	_ = m.DB.QueryRow(ctx, `SELECT public_url FROM auth_settings`).Scan(&public)
	if public = strings.TrimRight(strings.TrimSpace(public), "/"); public != "" {
		return public
	}
	return strings.TrimRight(m.APIBase, "/")
}

// DenoVersion reports the configured Deno, or "" when it cannot be started.
func (m *Module) DenoVersion() string {
	m.versionOnce.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, m.Deno, "--version").Output()
		if err == nil {
			m.version = strings.TrimSpace(strings.SplitN(string(out), "\n", 2)[0])
		}
	})
	return m.version
}
