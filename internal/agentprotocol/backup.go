package agentprotocol

// Backup is the body of a "backup" task, which runs restic on the server.
// Actions:
//   - resolve: answer which sources would be protected or skipped, as JSON
//     ([]BackupItem), without running anything;
//   - run: run the pre hooks, back each source up to every destination in
//     order, run the post hooks, and end the output with a BackupResult line;
//   - check: open each destination without changing it, as JSON
//     ([]BackupCheck); it needs no sources;
//   - snapshots: list each destination's snapshots, as JSON
//     ([]BackupSnapshotList), without locking or changing anything;
//   - stats: measure each destination's stored size, as JSON
//     ([]BackupStats).
type Backup struct {
	// Policy is the policy's ID, recorded as a snapshot tag; Name is shown
	// in the output; Host is the snapshot's host name.
	Policy, Name, Host string
	Sources            []BackupSource
	// Excludes are restic --exclude patterns for path and volume sources.
	Excludes []string
	Hooks    []BackupHook
	// Env is given to hooks and command sources, never to restic. Its values
	// are redacted from the output.
	Env          map[string]string
	Destinations []BackupDestination
}

// BackupSource is one thing to back up. Kinds:
//   - path: Paths, files and directories as the agent sees them;
//   - volume: the Docker volume named Volume;
//   - volumes: every Docker volume on the server when the backup runs,
//     except those in Skip, each as its own snapshot;
//   - command: the standard output of Command with Args, saved as Filename.
type BackupSource struct {
	Name, Kind string
	Paths      []string `json:",omitempty"`
	Volume     string   `json:",omitempty"`
	Skip       []string `json:",omitempty"`
	Command    string   `json:",omitempty"`
	Args       []string `json:",omitempty"`
	Filename   string   `json:",omitempty"`
	// Timeout bounds a command source, in seconds; 0 leaves it to the
	// execution timeout.
	Timeout int `json:",omitempty"`
}

// BackupHook runs Command with Args before (Phase pre) or after (post) the
// backups. OnFailure "fail" stops the backup when a pre hook fails, and
// fails the run when a post hook fails; "continue" only reports it. Post
// hooks always run, with WMI_BACKUP_STATUS set to the outcome so far.
type BackupHook struct {
	Name, Phase, Command string
	Args                 []string
	Timeout              int
	OnFailure            string
}

// BackupDestination is a restic repository. Password and Env (backend
// credentials) are given to restic only. Files (such as an SSH key or
// known_hosts) are written privately for each run and removed after it;
// an Env value of ${file:name} becomes the path of the file name.
type BackupDestination struct {
	ID, Name, Repository, Password string
	Env                            map[string]string
	Files                          map[string]string `json:",omitempty"`
	// Immutability is append-only or object-lock when the storage refuses
	// deletions; actions that delete (Deletes) are refused there.
	Immutability string `json:",omitempty"`
}

// Deletes reports whether a backup action deletes data from a repository
// (restic forget or prune).
func Deletes(action string) bool { return action == "forget" || action == "prune" }

// BackupItem is a resolved source: a path, a volume or a command, with
// whether it is protected and, when not, why.
type BackupItem struct {
	Source    string `json:"source"`
	Kind      string `json:"kind"`
	Target    string `json:"target"`
	Path      string `json:"path,omitempty"`
	Protected bool   `json:"protected"`
	Reason    string `json:"reason,omitempty"`
}

// BackupSnapshot is one source saved to one destination. Status is saved,
// incomplete (restic could not read some files) or failed.
type BackupSnapshot struct {
	Source       string  `json:"source"`
	Target       string  `json:"target"`
	Status       string  `json:"status"`
	ID           string  `json:"id,omitempty"`
	Error        string  `json:"error,omitempty"`
	FilesNew     int     `json:"filesNew"`
	FilesChanged int     `json:"filesChanged"`
	Files        int     `json:"files"`
	BytesAdded   int64   `json:"bytesAdded"`
	Bytes        int64   `json:"bytes"`
	Seconds      float64 `json:"seconds"`
}

// BackupDestinationResult is a destination's outcome: succeeded, partial or
// failed.
type BackupDestinationResult struct {
	ID          string           `json:"id"`
	Name        string           `json:"name"`
	Status      string           `json:"status"`
	Error       string           `json:"error,omitempty"`
	Initialized bool             `json:"initialized,omitempty"`
	Snapshots   []BackupSnapshot `json:"snapshots"`
}

// BackupHookResult is a hook's outcome: succeeded, failed or skipped.
type BackupHookResult struct {
	Name     string  `json:"name"`
	Phase    string  `json:"phase"`
	Status   string  `json:"status"`
	ExitCode int     `json:"exitCode"`
	Error    string  `json:"error,omitempty"`
	Seconds  float64 `json:"seconds"`
}

// BackupResult ends a run's output, on a line of its own after
// BackupResultMarker. Status is succeeded, partial (some destinations or
// sources failed) or failed.
type BackupResult struct {
	Status       string                    `json:"status"`
	Error        string                    `json:"error,omitempty"`
	Items        []BackupItem              `json:"items"`
	Destinations []BackupDestinationResult `json:"destinations"`
	Hooks        []BackupHookResult        `json:"hooks"`
}

// OSUpdate is the body of an "os-update" task: upgrade Packages with the
// package manager of Family (debian, alpine, redhat and the like).
type OSUpdate struct {
	Family   string
	Packages []string
}

// BackupCheck is a "check" action's answer for one destination: ready (it
// opens with the password), uninitialized (nothing there yet; the first
// backup creates it), wrong-password (a repository is there and the
// password does not open it) or unreachable.
type BackupCheck struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	State   string `json:"state"`
	Message string `json:"message,omitempty"`
}

// BackupSnapshotInfo is a snapshot in a repository, as restic lists it.
type BackupSnapshotInfo struct {
	ID    string   `json:"id"`
	Time  string   `json:"time"`
	Host  string   `json:"host"`
	Paths []string `json:"paths"`
	Tags  []string `json:"tags"`
	// Bytes and Files are what the backup read; Added is what it stored.
	Bytes int64 `json:"bytes"`
	Files int64 `json:"files"`
	Added int64 `json:"added"`
}

// BackupSnapshotList is one destination's snapshots, or why they could not
// be listed.
type BackupSnapshotList struct {
	ID        string               `json:"id"`
	Name      string               `json:"name"`
	Error     string               `json:"error,omitempty"`
	Snapshots []BackupSnapshotInfo `json:"snapshots"`
}

// BackupStats is a destination's size: what it stores after deduplication
// and compression (Bytes), before compression (Uncompressed), and its
// snapshot count.
type BackupStats struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Error        string `json:"error,omitempty"`
	Bytes        int64  `json:"bytes"`
	Uncompressed int64  `json:"uncompressed"`
	Snapshots    int    `json:"snapshots"`
}

// BackupResultMarker starts the result line of a backup run's output.
const BackupResultMarker = "\x1eWMI-BACKUP-RESULT "
