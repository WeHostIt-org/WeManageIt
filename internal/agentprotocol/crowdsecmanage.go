package agentprotocol

import "time"

// CrowdSec hub and configuration management (CS4).
//
//   - CrowdSecConfigTask reads the hub catalog, the managed configuration
//     files (masked on the agent: credentials and the main configuration
//     never leave it, only their hashes), AppSec, remediation and health,
//     and the state hash plans are bound to. Body CrowdSecConfigRequest.
//     Read-only.
//   - CrowdSecApplyTask applies a reviewed plan: a CrowdSecApply sent as
//     the task's artifact (a database restore does not fit in a task body),
//     checked against the artifact's signed SHA-256. It refuses when
//     CrowdSec's state hash or engine is no longer the plan's, keeps what it
//     replaces in a root-only journal in the agent's state directory first,
//     runs CrowdSec's own configuration test before any reload, reloads,
//     confirms the reload, checks health and puts everything back when the
//     test or the health check fails or the task is cancelled. Putting back,
//     starting and reloading run with their own time limits, past the
//     task's. A journal left by an apply that never finished (the agent
//     stopped) is put back by the next config or apply task, which reports
//     it (CrowdSecConfig.Recovered).
//   - CrowdSecBackupTask returns the managed files, the installed hub items,
//     the lists and, when asked, the Local API database (body
//     CrowdSecBackupRequest). It carries credentials: Core seals it at
//     once and never shows, logs or returns it.
const (
	CrowdSecConfigTask = "crowdsec-config"
	CrowdSecApplyTask  = "crowdsec-apply"
	CrowdSecBackupTask = "crowdsec-backup"
)

// CrowdSecMachineAdd registers a machine again (CrowdSecAction.Name); the
// result's Secret is its credentials file, shown once.
const CrowdSecMachineAdd = "machine-add"

// CrowdSecHubOp is one hub action: install, upgrade or remove an item of a
// kind (collections, parsers, scenarios, postoverflows, contexts,
// appsec-configs or appsec-rules).
type CrowdSecHubOp struct {
	Action string `json:"action"`
	Kind   string `json:"kind"`
	Name   string `json:"name"`
}

// CrowdSecConfigRequest asks for the configuration; Inspect lists hub
// items whose dependencies to read (at most 20).
type CrowdSecConfigRequest struct {
	Inspect []CrowdSecHubOp `json:"inspect,omitempty"`
}

// CrowdSecConfig answers a CrowdSecConfigTask.
type CrowdSecConfig struct {
	State   string `json:"state"`
	Message string `json:"message,omitempty"`
	Mode    string `json:"mode,omitempty"`
	// Engine is where CrowdSec runs: host, or container:<full container ID>.
	Engine  string `json:"engine,omitempty"`
	Version string `json:"version,omitempty"`
	// Applying says a plan or backup is changing or stopping CrowdSec now;
	// Recovered describes a change the agent found interrupted and put back
	// while answering.
	Applying  bool   `json:"applying,omitempty"`
	Recovered string `json:"recovered,omitempty"`
	// StateHash is crowdsecconf.StateHash of the engine, the installed hub
	// items and FileHashes.
	StateHash string `json:"stateHash"`
	// Catalog is every hub item, installed or not.
	Catalog []CrowdSecHubEntry `json:"catalog"`
	// Files are the viewable files, masked.
	Files []CrowdSecConfigFile `json:"files"`
	// FileHashes are the SHA-256 of every managed file by relative path,
	// credentials included (hashes only).
	FileHashes map[string]string `json:"fileHashes"`
	// Dependencies of the inspected items, by kind:name.
	Dependencies map[string][]string `json:"dependencies,omitempty"`
	AppSec       CrowdSecAppSec      `json:"appsec"`
	Remediation  CrowdSecRemediation `json:"remediation"`
	Health       CrowdSecHealth      `json:"health"`
	Truncated    bool                `json:"truncated,omitempty"`
	CheckedAt    time.Time           `json:"checkedAt"`
}

// CrowdSecHubEntry is one hub item.
type CrowdSecHubEntry struct {
	Kind          string `json:"kind"`
	Name          string `json:"name"`
	Description   string `json:"description,omitempty"`
	Installed     bool   `json:"installed"`
	LocalVersion  string `json:"localVersion,omitempty"`
	LatestVersion string `json:"latestVersion,omitempty"`
	UpToDate      bool   `json:"upToDate"`
	Tainted       bool   `json:"tainted,omitempty"`
	// Local items are not from the hub (no author); WeManageIt never
	// changes them.
	Local bool `json:"local,omitempty"`
}

// CrowdSecConfigFile is a viewable configuration file, masked.
type CrowdSecConfigFile struct {
	Path    string `json:"path"`
	Class   string `json:"class"`
	Content string `json:"content,omitempty"`
	Masked  int    `json:"masked,omitempty"`
	// Own marks WeManageIt's own acquisition files.
	Own   bool   `json:"own,omitempty"`
	Error string `json:"error,omitempty"`
}

// CrowdSecAppSec says whether CrowdSec's AppSec component is configured.
type CrowdSecAppSec struct {
	// Listening are the listen addresses of appsec acquisition sources.
	Listening []string `json:"listening"`
	Rules     int      `json:"rules"`
	Configs   int      `json:"configs"`
}

// CrowdSecRemediation reports captcha support, as a health finding only.
type CrowdSecRemediation struct {
	// ProfilesCaptcha says a profile gives captcha decisions.
	ProfilesCaptcha bool                     `json:"profilesCaptcha"`
	Bouncers        []CrowdSecBouncerSupport `json:"bouncers"`
}

// CrowdSecBouncerSupport is what a bouncer can enforce: Captcha is yes, no
// or unknown, from its type.
type CrowdSecBouncerSupport struct {
	Name    string `json:"name"`
	Type    string `json:"type,omitempty"`
	Captcha string `json:"captcha"`
	AppSec  bool   `json:"appsec,omitempty"`
}

// CrowdSecHealth is CrowdSec's connectivity after a read or a change.
type CrowdSecHealth struct {
	// Running says CrowdSec answers; LAPI and CAPI are ok, failed or
	// unknown (no Local API here, or no online API configured).
	Running  bool                    `json:"running"`
	LAPI     string                  `json:"lapi"`
	CAPI     string                  `json:"capi"`
	Bouncers []CrowdSecBouncerHealth `json:"bouncers"`
	Message  string                  `json:"message,omitempty"`
	At       time.Time               `json:"at"`
}

// CrowdSecBouncerHealth is a bouncer's last pull.
type CrowdSecBouncerHealth struct {
	Name     string     `json:"name"`
	LastPull *time.Time `json:"lastPull,omitempty"`
}

// CrowdSecFileChange writes (Content) or removes one managed file by its
// relative path.
type CrowdSecFileChange struct {
	Path    string `json:"path"`
	Content []byte `json:"content,omitempty"`
	Remove  bool   `json:"remove,omitempty"`
}

// CrowdSecApply is a reviewed plan for the agent to apply.
type CrowdSecApply struct {
	// ExpectState is the state hash the plan was made against;
	// ExpectEngine where CrowdSec ran then.
	ExpectState  string `json:"expectState"`
	ExpectEngine string `json:"expectEngine"`
	// HubUpdate refreshes the hub index first.
	HubUpdate bool            `json:"hubUpdate,omitempty"`
	Hub       []CrowdSecHubOp `json:"hub,omitempty"`
	// ForceItems are the items (kind:name) whose local changes a person
	// confirmed overwriting: --force is passed for these only.
	ForceItems []string             `json:"forceItems,omitempty"`
	Files      []CrowdSecFileChange `json:"files,omitempty"`
	// Database replaces the Local API's SQLite database: CrowdSec is
	// stopped, the current database kept in the journal, stale -wal and
	// -shm files removed, the file written (DatabaseWAL with it when the
	// backup had one) and CrowdSec started.
	Database    []byte `json:"database,omitempty"`
	DatabaseWAL []byte `json:"databaseWal,omitempty"`
	// DatabaseTarget is, for a PostgreSQL dump, the database the backup was
	// taken from (crowdsecconf.PostgresTarget of its config.yaml): the
	// restore is refused when config.yaml now points elsewhere.
	// AllowSuperuser is the reviewed confirmation that CrowdSec's
	// database role is a superuser (or could not be checked).
	DatabaseTarget string `json:"databaseTarget,omitempty"`
	AllowSuperuser bool   `json:"allowSuperuser,omitempty"`
	// DeleteBouncers and DeleteMachines are removed right after a database
	// restore: registrations removed since the backup, which the restore
	// would bring back with their old keys. A failure puts the database
	// back.
	DeleteBouncers []string `json:"deleteBouncers,omitempty"`
	DeleteMachines []string `json:"deleteMachines,omitempty"`
	// DryRun checks the plan against the state and the files' YAML without
	// changing anything.
	DryRun bool `json:"dryRun,omitempty"`
}

// CrowdSecApplyStep is one step of an apply, for the request's record.
type CrowdSecApplyStep struct {
	Name    string `json:"name"`
	OK      bool   `json:"ok"`
	Message string `json:"message,omitempty"`
}

// CrowdSecApplyResult answers a CrowdSecApplyTask.
type CrowdSecApplyResult struct {
	OK      bool   `json:"ok"`
	Message string `json:"message,omitempty"`
	// Stale says the state no longer matched the plan: nothing changed.
	Stale bool `json:"stale,omitempty"`
	// Busy says another change was running: nothing changed.
	Busy       bool                `json:"busy,omitempty"`
	Validated  bool                `json:"validated"`
	Reloaded   bool                `json:"reloaded"`
	RolledBack bool                `json:"rolledBack"`
	Steps      []CrowdSecApplyStep `json:"steps"`
	Health     CrowdSecHealth      `json:"health"`
	StateHash  string              `json:"stateHash,omitempty"`
}

// CrowdSecBackupRequest asks for a backup: Database adds the Local API's
// SQLite database (CrowdSec is stopped for the few seconds the copy takes,
// so the copy is consistent), Lists the decisions, allowlists and machine
// and bouncer names.
type CrowdSecBackupRequest struct {
	Database bool `json:"database"`
	Lists    bool `json:"lists"`
}

// CrowdSecBackupFile is one file of a backup.
type CrowdSecBackupFile struct {
	Path string `json:"path"`
	Data []byte `json:"data"`
}

// CrowdSecBackup answers a CrowdSecBackupTask.
type CrowdSecBackup struct {
	OK      bool   `json:"ok"`
	Message string `json:"message,omitempty"`
	// Engine is where CrowdSec ran (see CrowdSecConfig.Engine).
	Engine string               `json:"engine"`
	Files  []CrowdSecBackupFile `json:"files"`
	// Hub lists the installed hub items as kind:name.
	Hub []string `json:"hub"`
	// Lists are cscli exports by name (decisions, allowlists, bouncers,
	// machines), JSON; bouncer and machine lists hold names, never keys.
	Lists       map[string][]byte `json:"lists,omitempty"`
	Database    []byte            `json:"database,omitempty"`
	DatabaseWAL []byte            `json:"databaseWal,omitempty"`
	// DatabaseNote says why the database was left out.
	DatabaseNote string `json:"databaseNote,omitempty"`
}
