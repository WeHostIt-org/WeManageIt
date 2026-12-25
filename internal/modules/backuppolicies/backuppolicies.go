// Package backuppolicies backs up servers' files, Docker volumes and command
// output (such as database dumps) with restic. A policy names an
// agent-managed server, its sources, hooks and the repositories to save to,
// in order; it runs as a backup.run execution, manually, from a Procedure
// step or on its own schedule, which is an ordinary Procedure and Schedule
// the policy manages. The agent runs restic, so repositories are encrypted
// on the server and can be restored with restic alone (see docs/BACKUP-POLICIES.md).
package backuppolicies

import (
	"context"
	"io"
	"net/http"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/errsummary"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

type Module struct {
	// RunEnded, when set, is told each backup run's final status
	// (succeeded, partial, failed or cancelled), for metrics.
	RunEnded func(status string)
	// Finished, when set, is told each backup run's outcome, for
	// Notifications' backup.* events.
	Finished func(ctx context.Context, p Policy, runID, status, message string)
	// Online reports whether a server's agent is connected.
	Online func(ctx context.Context, id string) bool
	// Inventory lists a server's containers and volumes as Docker reports
	// them.
	Inventory func(ctx context.Context, id string) (containers, volumes []map[string]any, err error)
	// LiveInventory is Inventory read from the engine now rather than
	// from the state cache, for the backup gate, which decides whether an
	// update may go ahead. When nil the gate uses Inventory.
	LiveInventory func(ctx context.Context, id string) (containers, volumes []map[string]any, err error)
	DB            *pgxpool.Pool
	Vault         *platform.Vault
	Jobs          *jobs.Module
	// Agent runs a backup task on a server (agents.Module.Backup).
	Agent func(ctx context.Context, id, action string, spec agentprotocol.Backup, out io.Writer) error
	// PingClient sends health check pings; tests replace it.
	PingClient *http.Client
	// Notify sends backup and repository maintenance events to the shared
	// notification channels.
	Notify func(ctx context.Context, n Notice)
	// RecentSignIn checks the caller signed in within minutes, for revealing
	// repository passwords.
	RecentSignIn func(w http.ResponseWriter, r *http.Request) bool
	Now          func() time.Time
	// Serves says whether Core's edition serves a module (internal/edition);
	// nil serves every module. Without the modules that consult it, the
	// backup gate cannot be changed; without Stacks, repositories take no
	// new shared values (edition.go).
	Serves func(module string) bool
}

// Repository is a restic repository policies save to. Its password and
// backend variables are write-only.
type Repository struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Kind is restic (URL as restic takes it), local, or s3; Config holds
	// the kind's fields, and URL the repository Core derives from them.
	Kind   string         `json:"kind"`
	Config map[string]any `json:"config"`
	// Enabled repositories are saved to; policies leave disabled ones out.
	Enabled bool `json:"enabled"`
	// Immutability is append-only or object-lock when the storage refuses
	// deletions (see Immutabilities); WeManageIt then never forgets or
	// prunes there. An append-only REST server is append-only whatever
	// was chosen.
	Immutability string `json:"immutability"`
	// Check is the last connection test.
	Check       *RepositoryCheck `json:"check"`
	URL         string           `json:"url"`
	HasPassword bool             `json:"hasPassword"`
	// PasswordSecret names a shared secret (Shared configuration) that holds
	// the password; SharedEnv sets variables from shared values.
	PasswordSecret string            `json:"passwordSecret"`
	SharedEnv      map[string]string `json:"sharedEnv"`
	// Snapshots are in the catalog; ImportedAt and ImportedBy say when the
	// repository's history was imported.
	Snapshots  int        `json:"snapshots"`
	ImportedAt *time.Time `json:"importedAt"`
	ImportedBy string     `json:"importedBy"`
	// SyncedAt is when the catalog last matched the repository; SyncError
	// is why the last synchronization failed.
	SyncedAt  *time.Time `json:"syncedAt"`
	SyncError string     `json:"syncError"`
	// SyncExplained is SyncError in plain words, when it is a common one.
	SyncExplained *errsummary.Explanation `json:"syncExplained,omitempty"`
	// Verify is the last integrity check; VerifySchedule checks it on a
	// schedule of its own.
	Verify         *Verification   `json:"verify"`
	VerifySchedule *VerifySchedule `json:"verifySchedule"`
	// Size is the last measurement; Active is maintenance running or
	// waiting on the repository.
	Size      *Measurement `json:"size"`
	Active    *ActiveJob   `json:"active"`
	Queue     []ActiveJob  `json:"queue"`
	EnvKeys   []string     `json:"envKeys"`
	Policies  int          `json:"policies"`
	Version   int          `json:"version"`
	CreatedAt time.Time    `json:"createdAt"`
}

// RepositoryCheck is a repository's last connection test from a server:
// ready, uninitialized (nothing there yet; the first backup creates it),
// wrong-password or unreachable.
type RepositoryCheck struct {
	State   string    `json:"state"`
	Message string    `json:"message"`
	Server  string    `json:"server"`
	At      time.Time `json:"at"`
}

// TestInput tests a repository from a server: a saved one by its ID, or
// one being edited (Repository, with the saved secrets of ID when given).
type TestInput struct {
	EnvironmentID string           `json:"environmentId"`
	ID            string           `json:"id"`
	Repository    *RepositoryInput `json:"repository"`
}

// RepositoryInput creates or changes a repository. On a change, an empty
// password keeps the saved one, and a variable sent with an empty value
// keeps its saved value; variables left out are removed.
type RepositoryInput struct {
	Name     string            `json:"name"`
	Kind     string            `json:"kind"`
	Config   map[string]any    `json:"config"`
	URL      string            `json:"url"`
	Password string            `json:"password"`
	Env      map[string]string `json:"env"`
	// PasswordSecret takes the password from a shared secret instead;
	// SharedEnv sets variables from shared values, by name.
	PasswordSecret string            `json:"passwordSecret"`
	SharedEnv      map[string]string `json:"sharedEnv"`
	// Enabled is true when left out.
	Enabled      *bool  `json:"enabled"`
	Immutability string `json:"immutability"`
	Version      int    `json:"version"`
}

// Source is something a policy backs up: path (paths), volume (volume),
// volumes (every volume on the server except skip), command (its output,
// saved as filename), container (a container's data, configuration and
// optionally image, made consistent as consistency says) or machine (the
// whole server, in mode filesystem or block). See
// docs/design/backup-sources-and-restore.md.
type Source struct {
	Name         string   `json:"name"`
	Kind         string   `json:"kind"`
	Paths        []string `json:"paths,omitempty"`
	Volume       string   `json:"volume,omitempty"`
	Skip         []string `json:"skip,omitempty"`
	Command      string   `json:"command,omitempty"`
	Args         []string `json:"args,omitempty"`
	Filename     string   `json:"filename,omitempty"`
	Timeout      int      `json:"timeout,omitempty"`
	Container    string   `json:"container,omitempty"`
	Consistency  string   `json:"consistency,omitempty"`
	PreExec      []string `json:"preExec,omitempty"`
	PostExec     []string `json:"postExec,omitempty"`
	IncludeImage bool     `json:"includeImage,omitempty"`
	Mode         string   `json:"mode,omitempty"`
	Devices      []string `json:"devices,omitempty"`
	Snapshot     string   `json:"snapshot,omitempty"`
}

// Hook runs before (pre) or after (post) the backups.
type Hook struct {
	Name      string   `json:"name"`
	Phase     string   `json:"phase"`
	Command   string   `json:"command"`
	Args      []string `json:"args"`
	Timeout   int      `json:"timeout"`
	OnFailure string   `json:"onFailure"`
}

// Destination is a repository a policy saves to, in priority order.
type Destination struct {
	RepositoryID string `json:"repositoryId"`
	Name         string `json:"name"`
}

// Run is one execution of a policy. Added and removed list the volumes of
// "volumes" sources that appeared or went away since the run before.
type Run struct {
	ID      string `json:"id"`
	JobID   string `json:"jobId"`
	Trigger string `json:"trigger"`
	Status  string `json:"status"`
	Error   string `json:"error"`
	// Explained is a common error in plain words.
	Explained  *errsummary.Explanation     `json:"explained,omitempty"`
	StartedAt  time.Time                   `json:"startedAt"`
	FinishedAt *time.Time                  `json:"finishedAt"`
	Added      []string                    `json:"added"`
	Removed    []string                    `json:"removed"`
	Result     *agentprotocol.BackupResult `json:"result,omitempty"`
}

// Policy is a backup policy. Variables are write-only: EnvKeys lists them.
type Policy struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	EnvironmentID string   `json:"environmentId"`
	Server        string   `json:"server"`
	Enabled       bool     `json:"enabled"`
	Sources       []Source `json:"sources"`
	Excludes      []string `json:"excludes"`
	Hooks         []Hook   `json:"hooks"`
	// Retention is what each run keeps of the policy's snapshots in each
	// repository; nil keeps everything.
	Retention *agentprotocol.BackupRetention `json:"retention"`
	// Recovery, when set, tries a backup again after the connection to the
	// server was lost during it; nil fails it.
	Recovery     *Recovery     `json:"recovery"`
	EnvKeys      []string      `json:"envKeys"`
	Destinations []Destination `json:"destinations"`
	Schedule     string        `json:"schedule"`
	Timezone     string        `json:"timezone"`
	NextRun      *time.Time    `json:"nextRun"`
	LastRun      *Run          `json:"lastRun"`
	ProcedureID  string        `json:"procedureId"`
	ScheduleID   string        `json:"scheduleId"`
	Version      int           `json:"version"`
	// Healthcheck is the policy's Healthchecks.io-compatible ping URL.
	Healthcheck *Healthcheck `json:"healthcheck"`
}

// hideServer empties the policy's server for someone who may read the
// policy but not the server it backs up: a permission on a backup policy
// does not reveal its server.
func (p *Policy) hideServer(reach platform.Reach) {
	if !reach("server", p.EnvironmentID) {
		p.EnvironmentID, p.Server = "", ""
	}
}

// Recovery tries a backup interrupted by a lost connection to its server
// again, up to Attempts more times, each after the server reconnects
// within WaitMinutes. Only backups are tried again: restores and other
// executions interrupted this way, or by a Core restart, are not.
type Recovery struct {
	Attempts    int `json:"attempts"`
	WaitMinutes int `json:"waitMinutes"`
}

// PolicyDetail is a policy with its recent runs, newest first.
type PolicyDetail struct {
	Policy
	Runs []Run `json:"runs"`
}

// PolicyInput creates or changes a policy. Env follows the same write-only
// rules as a repository's variables. An empty schedule runs the policy
// only manually and from Procedures.
type PolicyInput struct {
	Name          string                         `json:"name"`
	EnvironmentID string                         `json:"environmentId"`
	Enabled       bool                           `json:"enabled"`
	Sources       []Source                       `json:"sources"`
	Excludes      []string                       `json:"excludes"`
	Hooks         []Hook                         `json:"hooks"`
	Retention     *agentprotocol.BackupRetention `json:"retention"`
	Recovery      *Recovery                      `json:"recovery"`
	Env           map[string]string              `json:"env"`
	Destinations  []Destination                  `json:"destinations"`
	Schedule      string                         `json:"schedule"`
	Timezone      string                         `json:"timezone"`
	Version       int                            `json:"version"`
}

// PreviewInput asks a server which of these sources it can back up now.
type PreviewInput struct {
	EnvironmentID string   `json:"environmentId"`
	Sources       []Source `json:"sources"`
	Excludes      []string `json:"excludes"`
}

// Execution is the backup.run payload. Trigger is manual or procedure.
type Execution struct {
	ID      string `json:"id"`
	Trigger string `json:"trigger"`
	// Version is the policy's version when the run was queued.
	Version int `json:"version,omitempty"`
}

var (
	namePattern     = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]{0,62}$`)
	volumePattern   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,254}$`)
	filenamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)
	envKey          = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)
)

const schema = `CREATE TABLE backup_repositories(id uuid PRIMARY KEY,name text NOT NULL UNIQUE,url text NOT NULL,password text NOT NULL,env text NOT NULL DEFAULT '',
 version integer NOT NULL DEFAULT 1,created_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE backup_policies(id uuid PRIMARY KEY,name text NOT NULL UNIQUE,environment_id uuid NOT NULL REFERENCES environments(id) ON DELETE CASCADE,
 enabled boolean NOT NULL DEFAULT true,definition jsonb NOT NULL,env text NOT NULL DEFAULT '',schedule text NOT NULL DEFAULT '',timezone text NOT NULL DEFAULT 'UTC',
 procedure_id uuid REFERENCES procedures(id) ON DELETE SET NULL,schedule_id uuid REFERENCES schedules(id) ON DELETE SET NULL,
 version integer NOT NULL DEFAULT 1,owner_id uuid NOT NULL REFERENCES users(id),created_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE backup_policy_repositories(policy_id uuid NOT NULL REFERENCES backup_policies(id) ON DELETE CASCADE,
 repository_id uuid NOT NULL REFERENCES backup_repositories(id) ON DELETE RESTRICT,priority integer NOT NULL,PRIMARY KEY(policy_id,repository_id));
CREATE TABLE backup_runs(id uuid PRIMARY KEY,policy_id uuid NOT NULL REFERENCES backup_policies(id) ON DELETE CASCADE,job_id uuid,trigger text NOT NULL,
 status text NOT NULL,error text NOT NULL DEFAULT '',started_at timestamptz NOT NULL DEFAULT now(),finished_at timestamptz,result jsonb,
 volumes jsonb,added jsonb NOT NULL DEFAULT '[]',removed jsonb NOT NULL DEFAULT '[]');
CREATE INDEX backup_runs_policy ON backup_runs(policy_id,started_at DESC);`

// schemaKinds (version 2) describes repositories by kind and fields.
const schemaKinds = `ALTER TABLE backup_repositories ADD COLUMN kind text NOT NULL DEFAULT 'restic',ADD COLUMN config jsonb NOT NULL DEFAULT '{}';
INSERT INTO module_migrations VALUES('backuppolicies',2);`

// schemaChecks (version 3) disables repositories and keeps their last
// connection test.
const schemaChecks = `ALTER TABLE backup_repositories ADD COLUMN enabled boolean NOT NULL DEFAULT true,ADD COLUMN check_state text NOT NULL DEFAULT '',
 ADD COLUMN check_message text NOT NULL DEFAULT '',ADD COLUMN check_server text NOT NULL DEFAULT '',ADD COLUMN checked_at timestamptz;
INSERT INTO module_migrations VALUES('backuppolicies',3);`

// schemaShared (version 4) takes passwords and variables from shared values.
const schemaShared = `ALTER TABLE backup_repositories ADD COLUMN password_secret text NOT NULL DEFAULT '',ADD COLUMN shared_env jsonb NOT NULL DEFAULT '{}';
INSERT INTO module_migrations VALUES('backuppolicies',4);`

// New applies the module's schema. Procedures and schedules must exist first.
func New(ctx context.Context, db *pgxpool.Pool, vault *platform.Vault, queue *jobs.Module) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.backuppolicies.schema'))`); err != nil {
		return nil, err
	}
	var applied bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='backuppolicies' AND version=1)`).Scan(&applied); err != nil {
		return nil, err
	}
	if !applied {
		if _, err = tx.Exec(ctx, schema+`INSERT INTO module_migrations VALUES('backuppolicies',1);`); err != nil {
			return nil, err
		}
	}
	for _, step := range []struct {
		version int
		sql     string
	}{{2, schemaKinds}, {3, schemaChecks}, {4, schemaShared}, {5, schemaCatalog}, {6, schemaMeasure}, {7, schemaImmutable}, {8, schemaQueue}, {9, schemaSync}, {10, schemaDetached}, {11, schemaVerify}, {12, schemaDownloads}, {13, schemaRestorePlans}, {14, schemaRestoreSources}, {15, schemaRestoreTests}, {16, schemaRestoreEvidence}, {17, schemaGate}, {18, schemaLimits}, {19, schemaKeys}, {20, schemaHealthchecks}, {21, schemaHolds}, {22, schemaReplication}, {23, schemaRecovery}} {
		if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='backuppolicies' AND version=$1)`, step.version).Scan(&applied); err != nil {
			return nil, err
		}
		if !applied {
			if _, err = tx.Exec(ctx, step.sql); err != nil {
				return nil, err
			}
		}
	}
	return &Module{DB: db, Vault: vault, Jobs: queue}, tx.Commit(ctx)
}

func (m *Module) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

func (m *Module) Register(mux *http.ServeMux) {
	m.Jobs.Handle("backup.run", m.execute)
	m.Jobs.Handle("backup.maintenance", m.maintain)
	m.Jobs.Handle("backup.restore", m.restore)
	m.Jobs.Handle("backup.restoretest", m.restoreTest)
	m.Jobs.Handle("backup.recovery", m.recover)
	m.Jobs.Handle("backup.recoverytest", m.recoveryTest)
	mux.HandleFunc("GET /api/backup-repositories", m.listRepositories)
	mux.HandleFunc("POST /api/backup-repositories", m.saveRepository)
	mux.HandleFunc("PUT /api/backup-repositories/{id}", m.saveRepository)
	mux.HandleFunc("DELETE /api/backup-repositories/{id}", m.removeRepository)
	mux.HandleFunc("POST /api/backup-repositories/test", m.testRepository)
	mux.HandleFunc("GET /api/backup-repositories/settings", m.getQueueSettings)
	mux.HandleFunc("PUT /api/backup-repositories/settings", m.saveQueueSettings)
	mux.HandleFunc("POST /api/backup-repositories/{id}/import", m.importRepository)
	mux.HandleFunc("POST /api/backup-repositories/{id}/measure", m.startMaintenance("measure"))
	mux.HandleFunc("POST /api/backup-repositories/{id}/verify", m.startMaintenance("verify"))
	mux.HandleFunc("PUT /api/backup-repositories/{id}/verify-schedule", m.saveVerifySchedule)
	mux.HandleFunc("POST /api/backup-repositories/{id}/sync", m.startMaintenance("sync"))
	mux.HandleFunc("POST /api/backup-repositories/sync", m.syncAll)
	mux.HandleFunc("POST /api/backup-repositories/{id}/restore", m.startRestore)
	mux.HandleFunc("GET /api/backup-dashboard", m.dashboard)
	mux.HandleFunc("GET /api/backup-recovery-points", m.recoveryPoints)
	mux.HandleFunc("GET /api/backup-holds", m.listHolds)
	mux.HandleFunc("GET /api/backup-repositories/{id}/replication", m.getReplication)
	mux.HandleFunc("PUT /api/backup-repositories/{id}/replication", m.saveReplication)
	mux.HandleFunc("POST /api/backup-repositories/{id}/copy", m.copyNow)
	mux.HandleFunc("PUT /api/backup-snapshots/{id}/hold", m.hold)
	mux.HandleFunc("DELETE /api/backup-snapshots/{id}/hold", m.release)
	mux.HandleFunc("POST /api/backup-policies/{id}/retention-preview", m.previewRetention)
	mux.HandleFunc("GET /api/backup-coverage", m.coverage)
	mux.HandleFunc("GET /api/backup-repositories/{id}/keys", m.listKeys)
	mux.HandleFunc("POST /api/backup-repositories/{id}/keys/rotate", m.rotateKey)
	mux.HandleFunc("POST /api/backup-repositories/{id}/keys/reveal", m.revealKey)
	mux.HandleFunc("POST /api/backup-repositories/{id}/keys/{key}/remove", m.removeKey)
	mux.HandleFunc("PUT /api/backup-policies/{id}/healthcheck", m.saveHealthcheck)
	mux.HandleFunc("POST /api/backup-policies/{id}/healthcheck/test", m.testHealthcheck)
	mux.HandleFunc("GET /api/backup-limits", m.listLimits)
	mux.HandleFunc("PUT /api/backup-limits", m.saveLimit)
	mux.HandleFunc("GET /api/backup-gate", m.getGate)
	mux.HandleFunc("PUT /api/backup-gate", m.saveGate)
	mux.HandleFunc("POST /api/backup-gate/check", m.checkGate)
	mux.HandleFunc("GET /api/backup-snapshots", m.snapshotPage)
	mux.HandleFunc("DELETE /api/backup-snapshots/{id}", m.removeSnapshot)
	mux.HandleFunc("GET /api/backup-snapshots/{id}/browse", m.browseSnapshot)
	mux.HandleFunc("POST /api/backup-snapshots/{id}/download", m.downloadTicket)
	mux.HandleFunc("GET /api/backup-downloads/{token}", m.download)
	mux.HandleFunc("POST /api/backup-snapshots/{id}/restore-test", m.startRestoreTest)
	mux.HandleFunc("GET /api/backup-restore-tests", m.listRestoreTests)
	mux.HandleFunc("GET /api/backup-restore-tests/{id}/evidence", m.testEvidence)
	mux.HandleFunc("GET /api/backup-recovery/items", m.recoveryItems)
	mux.HandleFunc("GET /api/backup-recovery/timeline", m.recoveryPointsOf)
	mux.HandleFunc("GET /api/backup-recovery/disks", m.recoveryDisks)
	mux.HandleFunc("POST /api/backup-recovery/container/plan", m.planContainer)
	mux.HandleFunc("POST /api/backup-recovery/machine/plan", m.planMachine)
	mux.HandleFunc("GET /api/backup-recovery/plans/{id}", m.getRecoveryPlan)
	mux.HandleFunc("POST /api/backup-recovery/plans/{id}/run", m.runRecoveryPlan)
	mux.HandleFunc("GET /api/backup-snapshots/{id}/manifest", m.snapshotManifest)
	mux.HandleFunc("POST /api/backup-snapshots/{id}/container-test", m.startContainerTest)
	mux.HandleFunc("POST /api/backup-snapshots/{id}/machine-test", m.startMachineTest)
	mux.HandleFunc("POST /api/backup-restores/plan", m.planRestore)
	mux.HandleFunc("GET /api/backup-restores/{id}", m.getPlan)
	mux.HandleFunc("POST /api/backup-restores/{id}/run", m.runPlan)
	mux.HandleFunc("GET /api/backup-policies", m.listPolicies)
	mux.HandleFunc("POST /api/backup-policies", m.savePolicy)
	mux.HandleFunc("POST /api/backup-policies/preview", m.preview)
	mux.HandleFunc("POST /api/backup-policies/review", m.review)
	mux.HandleFunc("GET /api/backup-policies/{id}", m.getPolicy)
	mux.HandleFunc("PUT /api/backup-policies/{id}", m.savePolicy)
	mux.HandleFunc("DELETE /api/backup-policies/{id}", m.removePolicy)
	mux.HandleFunc("POST /api/backup-policies/{id}/run", m.run)
	mux.HandleFunc("GET /api/backup-servers", m.listServerBackups)
	mux.HandleFunc("GET /api/backup-servers/{id}", m.getServerBackup)
	mux.HandleFunc("POST /api/backup-servers/{id}/run", m.runServerBackup)
}
