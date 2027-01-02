package agentprotocol

import (
	"fmt"
	"time"
)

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
//     ([]BackupStats);
//   - verify: check the first destination's integrity (restic check),
//     ending the output with a BackupVerifyResult line;
//   - restore: restore Restore's snapshot from the first destination,
//     ending the output with a BackupRestoreResult line;
//   - browse: list a directory of Browse's snapshot in the first
//     destination, as JSON (BackupListing), without locking it;
//   - download: stream Download's file or directory (as ZIP) from the
//     first destination, without staging it;
//   - restore-test: restore Restore's snapshot (or Paths) into a temporary
//     directory, verify and read it back, remove it, and end the output
//     with a BackupRestoreTestResult line;
//   - copy: copy Copy.From's snapshots (or Copy.Snapshots) into the first
//     destination with restic copy, never deleting, and end the output with
//     a BackupCopyResult line;
//   - retention-preview: what Retention would keep and forget in each
//     destination now (restic forget --dry-run), as JSON
//     ([]BackupRetentionPreview), without changing anything. Agents that
//     answer it also honour Retention.Hold.
//
// A run with Retention forgets the policy's snapshots it no longer keeps
// in each destination every source was saved to, after the backup.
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
	Retention    *BackupRetention `json:",omitempty"`
	Restore      *BackupRestore   `json:",omitempty"`
	Verify       *BackupVerify    `json:",omitempty"`
	Browse       *BackupBrowse    `json:",omitempty"`
	Download     *BackupDownload  `json:",omitempty"`
	Keys         *BackupKeys      `json:",omitempty"`
	Copy         *BackupCopy      `json:",omitempty"`
	// ContainerRestore and MachineRestore are the container-restore and
	// machine-restore (and machine-test) actions' input.
	ContainerRestore *BackupContainerRestore `json:",omitempty"`
	MachineRestore   *BackupMachineRestore   `json:",omitempty"`
	// Probes are database integrity probes a restore-test runs on the
	// restored data, after reading it back; each answers as a check
	// (BackupCheckRun) named ProbeCheckName.
	Probes []BackupProbe `json:",omitempty"`
}

// BackupProbe is a built-in database integrity probe on restored data:
// Engine is sqlite (a database file), postgres-dump (a pg_dump archive,
// plain, custom or directory format), mysql-dump (a mysqldump or
// mariadb-dump file, plain or gzip) or postgres-data (a PostgreSQL data
// directory); Path is where it is in the snapshot. A probe only reads:
// it never starts a database server and runs no command a policy chose.
type BackupProbe struct {
	Engine string `json:"engine"`
	Path   string `json:"path"`
}

// ProbeEngines are the database integrity probes an agent knows.
var ProbeEngines = []string{"sqlite", "postgres-dump", "mysql-dump", "postgres-data"}

// ProbeCheckName names a probe's answer among a restore test's checks.
func ProbeCheckName(p BackupProbe) string { return "Database probe " + p.Engine + " " + p.Path }

// BackupCopy copies snapshots from another repository into the first
// destination: all of them, or the listed IDs.
type BackupCopy struct {
	From      BackupDestination
	Snapshots []string `json:",omitempty"`
}

// BackupCopyResult is a copy's outcome: snapshots copied, those already in
// the destination, or why it failed.
type BackupCopyResult struct {
	Status  string `json:"status"`
	Copied  int    `json:"copied"`
	Skipped int    `json:"skipped"`
	Error   string `json:"error,omitempty"`
}

// BackupRetention is what a run keeps of its policy's snapshots, for each
// source (restic forget --group-by host,paths with these --keep options).
// Prune then removes the data only forgotten snapshots used.
type BackupRetention struct {
	Last    int  `json:"last,omitempty"`
	Hourly  int  `json:"hourly,omitempty"`
	Daily   int  `json:"daily,omitempty"`
	Weekly  int  `json:"weekly,omitempty"`
	Monthly int  `json:"monthly,omitempty"`
	Yearly  int  `json:"yearly,omitempty"`
	Prune   bool `json:"prune,omitempty"`
	// Hold lists snapshot IDs (full) retention never forgets, whatever the
	// keep options say: held recovery points.
	Hold []string `json:"hold,omitempty"`
}

// BackupRetentionPreview is one destination's retention preview: the
// snapshots kept and those that would be forgotten, or why there is none.
type BackupRetentionPreview struct {
	ID     string             `json:"id"`
	Name   string             `json:"name"`
	Error  string             `json:"error,omitempty"`
	Reason string             `json:"reason,omitempty"`
	Keep   []BackupForgetItem `json:"keep"`
	Remove []BackupForgetItem `json:"remove"`
}

// BackupForgetItem is a snapshot in a retention preview; Held marks a
// snapshot kept only because it is held.
type BackupForgetItem struct {
	ID    string   `json:"id"`
	Time  string   `json:"time"`
	Paths []string `json:"paths"`
	Held  bool     `json:"held,omitempty"`
}

// BackupRetentionResult is retention in one destination: applied, skipped
// (with Reason) or failed. Forgotten are the snapshot IDs removed.
type BackupRetentionResult struct {
	Status    string   `json:"status"`
	Reason    string   `json:"reason,omitempty"`
	Error     string   `json:"error,omitempty"`
	Kept      int      `json:"kept"`
	Forgotten []string `json:"forgotten"`
	Pruned    bool     `json:"pruned,omitempty"`
}

// BackupRestore restores Snapshot (an ID or latest) into Target, a host
// directory that must be empty or missing. Path restores only the contents
// of that directory in the snapshot (as restic names it, such as /srv/app
// or /C/Users for C:\Users); Include limits it to these paths.
type BackupRestore struct {
	Snapshot string
	Target   string
	Path     string   `json:",omitempty"`
	Include  []string `json:",omitempty"`
	// Paths are snapshot paths to restore: into Target, or, InPlace, each
	// back where it was backed up (as a host path, through backup
	// mounts), overwriting existing files as Overwrite says (restic
	// --overwrite: never, if-changed, if-newer or always).
	Paths     []string `json:",omitempty"`
	InPlace   bool     `json:",omitempty"`
	Overwrite string   `json:",omitempty"`
	// DryRun writes nothing and answers with the plan.
	DryRun bool `json:",omitempty"`
}

// BackupRestorePlan is what a restore does, or in a dry run would do:
// files restored new, updated (overwritten) and left unchanged, the bytes
// written, and the items written (at most 500; Truncated says there were
// more). Digest covers every item, so a later run can tell whether the
// destination changed since the plan was made.
type BackupRestorePlan struct {
	Restored  int              `json:"restored"`
	Updated   int              `json:"updated"`
	Unchanged int              `json:"unchanged"`
	Bytes     int64            `json:"bytes"`
	Items     []BackupPlanItem `json:"items"`
	Truncated bool             `json:"truncated"`
	Digest    string           `json:"digest"`
}

// BackupPlanItem is one file or directory a restore writes: restored or
// updated, at Path on the server.
type BackupPlanItem struct {
	Action string `json:"action"`
	Path   string `json:"path"`
	Size   int64  `json:"size"`
}

// BackupBrowse lists the directory Path of Snapshot (by ID), as restic
// names snapshot paths (/C/Users for C:\Users).
type BackupBrowse struct {
	Snapshot string
	Path     string
}

// BackupDownload streams Path of Snapshot (by ID): a file as it is, or,
// with Archive, a directory as a ZIP archive.
type BackupDownload struct {
	Snapshot string
	Path     string
	Archive  bool `json:",omitempty"`
}

// BackupListing answers browse: the snapshot, and the entries of the
// directory (at most 5000; Truncated says there were more).
type BackupListing struct {
	ID        string        `json:"id"`
	Time      string        `json:"time"`
	Host      string        `json:"host"`
	Paths     []string      `json:"paths"`
	Entries   []BackupEntry `json:"entries"`
	Truncated bool          `json:"truncated"`
	// Missing says the snapshot has no directory at the path.
	Missing bool   `json:"missing,omitempty"`
	Error   string `json:"error,omitempty"`
}

// BackupEntry is a file, directory, symbolic link or other node in a
// snapshot, with its metadata.
type BackupEntry struct {
	Name    string `json:"name"`
	Type    string `json:"type"`
	Path    string `json:"path"`
	Size    int64  `json:"size"`
	Mode    string `json:"mode"`
	ModTime string `json:"modTime"`
	UID     int    `json:"uid"`
	GID     int    `json:"gid"`
	User    string `json:"user,omitempty"`
	Group   string `json:"group,omitempty"`
	Link    string `json:"link,omitempty"`
}

// BackupVerify says how deeply verify checks: metadata (structure, index
// and snapshots only), sampled (also reads Sample percent of the data) or
// full (reads all data). Empty is metadata.
type BackupVerify struct {
	Mode   string `json:"mode,omitempty"`
	Sample int    `json:"sample,omitempty"`
}

// BackupVerifyResult ends a verify's output: ok, damaged (restic found
// errors; Packs lists the data packs it named) or failed (the check could
// not run).
type BackupVerifyResult struct {
	Status  string   `json:"status"`
	Error   string   `json:"error,omitempty"`
	Packs   []string `json:"packs,omitempty"`
	Seconds float64  `json:"seconds"`
}

// BackupRestoreResult ends a restore's output: restored, incomplete (some
// items were not restored completely; Error names one), partial (some
// paths restored in place were skipped or failed; Sources says which),
// planned (a dry run) or failed. Path is
// where the agent wrote Target.
type BackupRestoreResult struct {
	Status   string             `json:"status"`
	Error    string             `json:"error,omitempty"`
	Snapshot string             `json:"snapshot"`
	Target   string             `json:"target"`
	Path     string             `json:"path,omitempty"`
	Files    int                `json:"files"`
	Bytes    int64              `json:"bytes"`
	Seconds  float64            `json:"seconds"`
	Plan     *BackupRestorePlan `json:"plan,omitempty"`
	// Sources is each restored path's result.
	Sources []BackupRestoreSource `json:"sources,omitempty"`
}

// BackupRestoreTestResult ends a restore test's output: passed only when
// every file of the snapshot (or of Restore's Paths) came back, restic
// verified it, and it was read back whole; failed otherwise, with the
// problems (at most 20; ProblemCount counts all). Target is the temporary
// directory used, removed afterwards (CleanedUp).
type BackupRestoreTestResult struct {
	Status        string   `json:"status"`
	Error         string   `json:"error,omitempty"`
	Snapshot      string   `json:"snapshot"`
	Target        string   `json:"target"`
	Files         int      `json:"files"`
	Bytes         int64    `json:"bytes"`
	Verified      int      `json:"verified"`
	VerifiedBytes int64    `json:"verifiedBytes"`
	Problems      []string `json:"problems"`
	ProblemCount  int      `json:"problemCount"`
	CleanedUp     bool     `json:"cleanedUp"`
	Seconds       float64  `json:"seconds"`
	// Checks are the policy's recovery checks, run on the restored data.
	Checks   []BackupCheckRun `json:"checks"`
	Evidence *BackupEvidence  `json:"evidence,omitempty"`
}

// BackupCheckRun is a recovery check run on restored data: passed or
// failed, with the end of its output.
type BackupCheckRun struct {
	Name     string  `json:"name"`
	Status   string  `json:"status"`
	ExitCode int     `json:"exitCode"`
	Error    string  `json:"error,omitempty"`
	Output   string  `json:"output"`
	Seconds  float64 `json:"seconds"`
}

// BackupEvidence is what a restore test proved: ManifestDigest is the
// SHA-256 of the sorted list of every file read back with its size and
// SHA-256, so the same snapshot restores to the same digest; the times
// measure recovery (restore, reading back, checks, in all).
type BackupEvidence struct {
	ManifestDigest string  `json:"manifestDigest"`
	Files          int     `json:"files"`
	Bytes          int64   `json:"bytes"`
	RestoreSeconds float64 `json:"restoreSeconds"`
	ReadSeconds    float64 `json:"readSeconds"`
	CheckSeconds   float64 `json:"checkSeconds"`
	TotalSeconds   float64 `json:"totalSeconds"`
}

// BackupRestoreSource is one path of a restore: restored, planned (a dry
// run), incomplete, failed, or skipped (in place, in use by running
// containers or not checkable), with why.
type BackupRestoreSource struct {
	Path   string `json:"path"`
	Status string `json:"status"`
	Reason string `json:"reason,omitempty"`
	Files  int    `json:"files"`
	Bytes  int64  `json:"bytes"`
}

// BackupSource is one thing to back up. Kinds:
//   - path: Paths, files and directories as the agent sees them;
//   - volume: the Docker volume named Volume;
//   - volumes: every Docker volume on the server when the backup runs,
//     except those in Skip, each as its own snapshot;
//   - command: the standard output of Command with Args, saved as Filename;
//   - container: the container named Container, its volumes, bind mounts,
//     configuration and Compose files (and, with IncludeImage, its image),
//     made consistent as Consistency says;
//   - machine: the whole server, in Mode filesystem (every local file
//     system and the disk layout) or block (each of Devices as an image).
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
	// Container sources: Consistency is none, exec (PreExec before and
	// PostExec after the copy, run inside the container), pause or stop.
	Container    string   `json:",omitempty"`
	Consistency  string   `json:",omitempty"`
	PreExec      []string `json:",omitempty"`
	PostExec     []string `json:",omitempty"`
	IncludeImage bool     `json:",omitempty"`
	// Machine sources: Mode filesystem or block; block reads Devices,
	// through an LVM snapshot when Snapshot is lvm.
	Mode     string   `json:",omitempty"`
	Devices  []string `json:",omitempty"`
	Snapshot string   `json:",omitempty"`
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
	// LimitUpload and LimitDownload bound restic's transfers to and from
	// the repository, in KiB/s (0: unlimited).
	LimitUpload   int `json:",omitempty"`
	LimitDownload int `json:",omitempty"`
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
	ID          string                 `json:"id"`
	Name        string                 `json:"name"`
	Status      string                 `json:"status"`
	Error       string                 `json:"error,omitempty"`
	Initialized bool                   `json:"initialized,omitempty"`
	Snapshots   []BackupSnapshot       `json:"snapshots"`
	Retention   *BackupRetentionResult `json:"retention,omitempty"`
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
	// Versions installs exactly these versions (os-candidates checked
	// them); Simulate only shows what would change.
	Versions map[string]string `json:",omitempty"`
	Simulate bool              `json:",omitempty"`
}

// UpgradeCommands are the package manager commands that upgrade packages,
// without a shell.
func UpgradeCommands(family string, packages []string) ([][]string, error) {
	switch family {
	case "debian", "ubuntu":
		return [][]string{{"apt-get", "update"}, append([]string{"apt-get", "install", "-y", "--only-upgrade"}, packages...)}, nil
	case "alpine", "wolfi", "chainguard":
		// Installed packages only: apk add alone would install new ones.
		return [][]string{append([]string{"apk", "info", "-e"}, packages...), {"apk", "update"}, append([]string{"apk", "add", "--upgrade"}, packages...)}, nil
	case "redhat", "rocky", "alma", "centos", "fedora", "oracle", "amazon", "azurelinux", "cbl-mariner":
		return [][]string{append([]string{"dnf", "-y", "upgrade"}, packages...)}, nil
	case "opensuse", "opensuse-leap", "opensuse-tumbleweed", "sles", "slem":
		return [][]string{append([]string{"zypper", "--non-interactive", "update"}, packages...)}, nil
	case "arch", "archlinux", "manjaro", "endeavouros":
		return [][]string{append([]string{"pacman", "-S", "--noconfirm", "--needed"}, packages...)}, nil
	case WindowsFamily:
		return [][]string{append([]string{"Windows Update:", "install"}, packages...)}, nil
	}
	return nil, fmt.Errorf("Upgrading packages on %s is not supported", family)
}

// OSUpdateCheck answers an "os-check" task: the host's pending package
// updates as its package manager (Manager) lists them from its cached
// metadata, last refreshed at MetadataAt, and whether it needs a restart.
// Command and Evidence are what ran and what it printed (its end).
type OSUpdateCheck struct {
	Distribution   string          `json:"distribution"`
	Family         string          `json:"family"`
	Manager        string          `json:"manager"`
	Updates        []PendingUpdate `json:"updates"`
	Security       int             `json:"security"`
	RebootRequired bool            `json:"rebootRequired"`
	RebootReasons  []string        `json:"rebootReasons"`
	MetadataAt     *time.Time      `json:"metadataAt"`
	CheckedAt      time.Time       `json:"checkedAt"`
	// LeftOut are optional updates and new versions of Windows, which are
	// offered but not part of Updates.
	LeftOut  []string `json:"leftOut,omitempty"`
	Command  string   `json:"command"`
	Evidence string   `json:"evidence"`
	Error    string   `json:"error,omitempty"`
}

// PendingUpdate is a package with a newer version available. Current is
// empty when the package manager does not say.
type PendingUpdate struct {
	Name       string `json:"name"`
	Current    string `json:"current"`
	Available  string `json:"available"`
	Repository string `json:"repository"`
	Security   bool   `json:"security"`
	// What Windows Update says beyond that. Name is the KB number there, and
	// Available the update's identity, so that exactly the reviewed one is
	// installed.
	Title     string   `json:"title,omitempty"`
	Severity  string   `json:"severity,omitempty"`
	SizeBytes int64    `json:"sizeBytes,omitempty"`
	Restart   string   `json:"restart,omitempty"`
	CVEs      []string `json:"cves,omitempty"`
	Published string   `json:"published,omitempty"`
}

// WindowsFamily is the Family of a Windows computer in these tasks.
const WindowsFamily = "windows"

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

// BackupKeys manages a repository's restic keys (each wraps the
// repository's data key with a password). Op list lists them; rotate adds
// a key for NewPassword, checks it opens the repository and removes the
// key the destination's password opened; remove removes KeyID, which must
// not be the key in use.
type BackupKeys struct {
	Op          string
	NewPassword string `json:",omitempty"`
	KeyID       string `json:",omitempty"`
}

// BackupKey is one of a repository's restic keys.
type BackupKey struct {
	ID      string `json:"id"`
	User    string `json:"user"`
	Host    string `json:"host"`
	Created string `json:"created"`
	Current bool   `json:"current"`
}

// BackupKeysResult answers a keys task: the keys afterwards, the key a
// rotation added and the one it or a removal removed, and an error. A
// rotation that added a key but could not remove the old one says so in
// Added with Error set: both passwords then open the repository.
type BackupKeysResult struct {
	Keys    []BackupKey `json:"keys"`
	Added   string      `json:"added,omitempty"`
	Removed string      `json:"removed,omitempty"`
	Error   string      `json:"error,omitempty"`
}
