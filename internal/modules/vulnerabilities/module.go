// Package vulnerabilities discovers known vulnerabilities in the images that
// containers run and in servers' operating system packages. Core keeps an
// SBOM for every image (by image ID and platform), server and imported SBOM,
// matches them against a scanner's advisory database (Trivy, through
// vulnscan), and keeps each finding with its evidence and history: first
// and last seen, resolution, disputes and why a result is uncertain. See
// docs/VULNERABILITIES.md.
package vulnerabilities

import (
	"context"
	"io"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
	"wemanageit/internal/vulnscan"
)

// Scanner is a vulnerability scanner adapter (vulnscan.Trivy).
type Scanner interface {
	Version(ctx context.Context) (string, *vulnscan.DB, error)
	Refresh(ctx context.Context) error
	ImportDB(archive io.Reader) error
	ImageSBOM(ctx context.Context, archive, out string) error
	RootfsSBOM(ctx context.Context, dir, out string) error
	SPDX(ctx context.Context, sbom string) ([]byte, error)
	Scan(ctx context.Context, sbom string) (vulnscan.Report, error)
	SetRepository(repository string)
}

type Module struct {
	DB           *pgxpool.Pool
	Vault        *platform.Vault
	Jobs         *jobs.Module
	Environments *environments.Module
	// Packages streams a server's package databases (agents.Module.Packages).
	Packages func(ctx context.Context, id string, out io.Writer) error
	Scanner  Scanner
	// MSRCURL and NVDURL are where the advisories for Windows computers and
	// their programs come from (windows.go); NVDWait is the time between
	// requests to NVD, which allows five in 30 seconds.
	MSRCURL, NVDURL string
	NVDWait         time.Duration
	// ArtifactSaved is told of each SBOM stored (the software inventory
	// indexes it).
	ArtifactSaved func(ctx context.Context, id string)
	// Remediation: Redeploy recreates a container or stack services
	// (pulling again, or from local images for rollbacks); RunBuild runs a
	// saved build; OSUpdate upgrades a server's packages through its agent;
	// Backup returns a recent backup of a server (running one first when
	// asked); Procedure prepares a Procedure run.
	Redeploy func(ctx context.Context, env environments.Environment, t Target, pull bool, out io.Writer) error
	RunBuild func(ctx context.Context, buildID string, out io.Writer) error
	OSUpdate func(ctx context.Context, agent, family string, packages []string, out io.Writer) error
	Backup   func(ctx context.Context, environmentID string, maxAge time.Duration, runFirst bool, out io.Writer) (BackupEvidence, error)
	// BackupGate judges a remediation against the workspace's backup gate:
	// the containers it changes (kind container) or the server (host).
	BackupGate func(ctx context.Context, environmentID, kind, target string) (passed, blocked bool, message string, err error)
	Procedure  func(ctx context.Context, id string) (jobs.Prepared, error)
	// Fix candidates: RemoteDigest and RemoteTags ask an image's registry
	// what a tag is now and which tags it has; Pull pulls an image onto a
	// server; ReplaceImage recreates a container with another image
	// (pulling it or not), keeping the original stopped as a backup, and
	// RemoveContainer removes such a backup.
	RemoteDigest    func(ctx context.Context, environmentID, image string) (string, error)
	RemoteTags      func(ctx context.Context, environmentID, image string) ([]string, error)
	Pull            func(ctx context.Context, environmentID, image string, out io.Writer) error
	ReplaceImage    func(ctx context.Context, environmentID, name, image string, pull bool, out io.Writer) (backup, previous string, err error)
	RemoveContainer func(ctx context.Context, environmentID, name string) error
	// Stacks and Git: Stack reads a saved stack by its Compose project, with
	// the repository that owns it; SaveStack saves a changed Compose file
	// (version-checked); ReadGitFile reads a file at a repository's branch
	// head; ProposeGit commits files to a new branch and opens a merge
	// request.
	Stack       func(ctx context.Context, environmentID, project string) (StackFile, error)
	SaveStack   func(ctx context.Context, id string, version int, definition string, actor platform.User) error
	ReadGitFile func(ctx context.Context, repositoryID, path string) ([]byte, error)
	ProposeGit  func(ctx context.Context, repositoryID, branch string, files map[string][]byte, title, description string) (GitChange, error)
	// Apps are what plugins say about the apps they manage and the images
	// they run.
	Apps AppSource
	// Host packages, through the agent: OSCandidates asks the package
	// manager which versions it would install; OSInstall installs exact
	// versions (or simulates); OSProcesses finds what still runs replaced
	// files; OSRestart restarts systemd units; HostBoot reads the boot
	// time; Restart restarts the server and waits for it.
	OSCandidates func(ctx context.Context, agent string, in agentprotocol.OSCandidatesRequest) (agentprotocol.OSCandidates, error)
	OSInstall    func(ctx context.Context, agent string, spec agentprotocol.OSUpdate, out io.Writer) error
	OSProcesses  func(ctx context.Context, agent string, packages []string) (agentprotocol.OSProcesses, error)
	OSRestart    func(ctx context.Context, agent string, units []string) (agentprotocol.OSRestart, error)
	HostBoot     func(ctx context.Context, agent string) (time.Time, error)
	Restart      func(ctx context.Context, agent string, out io.Writer) (time.Time, time.Time, error)
	// OSVURL and OSVClient reach OSV for notes on findings without a fixed
	// package (patching.osv); empty uses https://api.osv.dev.
	OSVURL    string
	OSVClient *http.Client
	// OSProcessesNow lists what uses packages' files now, for a dry run's
	// predicted restarts; OpenApproval opens a plan's approval in
	// Approvals.
	OSProcessesNow func(ctx context.Context, agent string, packages []string) (agentprotocol.OSProcesses, error)
	OpenApproval   func(ctx context.Context, q approvals.Request) (approvals.Approval, error)
	// Notify delivers a report to the Alerters.
	Notify func(ctx context.Context, key, title, message string) error
	// Ingress reads how workloads are reached through ingress such as
	// Pangolin, for priorities.
	Ingress func(ctx context.Context) (IngressEvidence, error)
	// Containment restricts ingress (through a plugin, such as Pangolin)
	// while a mitigation lasts.
	Containment Containment
	// AIClient calls the Claude API; nil uses http.DefaultClient.
	AIClient *http.Client
	// Dir holds temporary image archives and SBOMs while they are made.
	// StepTime, when set, replaces the policy's step time (tests).
	StepTime time.Duration
	// StallTime and StopGrace, when set, replace how long a step may write
	// nothing and how long a stalled step has to stop (tests).
	StallTime, StopGrace time.Duration
	// Serves reports whether Core's edition serves a module; nil (the full
	// edition) serves every one. A standalone edition fixes findings only by
	// replacing containers' images and installing host packages
	// (edition.go).
	Serves func(module string) bool
	Dir    string
	Now    func() time.Time
	wake   chan struct{}
}

// Settings controls automatic scans and advisory data.
type Settings struct {
	// AutoScan scans a server when its images change: pulls, deployments,
	// builds and anything else that adds an image.
	AutoScan bool `json:"autoScan"`
	// Scope is containers (images used by containers) or images (every
	// image on the server).
	Scope string `json:"scope"`
	// MaxAgeHours is how old the advisory database may be before results
	// are marked stale.
	MaxAgeHours int `json:"maxAgeHours"`
	// AutoRefresh downloads the database when it is due. Turn it off for
	// offline installations and upload copies instead.
	AutoRefresh  bool   `json:"autoRefresh"`
	DBRepository string `json:"dbRepository"`
	// FullScan scans every reachable server, its own packages included,
	// on a schedule: off, daily or weekly, at FullScanTime (HH:MM in the
	// instance time zone), weekly on FullScanDay (0 is Sunday). Servers
	// take turns, and one scanned in the last six hours is skipped.
	FullScan     string `json:"fullScan"`
	FullScanTime string `json:"fullScanTime"`
	FullScanDay  int    `json:"fullScanDay"`
	// SkipPrograms keeps the names and versions of programs on Windows
	// computers from being looked up in the National Vulnerability Database.
	SkipPrograms bool `json:"skipPrograms"`
	Version      int  `json:"version"`
}

// Database is the scanner and the state of its advisory database.
type Database struct {
	Scanner      string       `json:"scanner"`
	Adapter      string       `json:"adapter"`
	Installed    bool         `json:"installed"`
	Version      string       `json:"version"`
	Error        string       `json:"error,omitempty"`
	DB           *vulnscan.DB `json:"db"`
	Stale        bool         `json:"stale"`
	Origin       string       `json:"origin"`
	RefreshedAt  *time.Time   `json:"refreshedAt"`
	RefreshError string       `json:"refreshError,omitempty"`
}

// Resource is where an artifact is in use: a container or image on a
// server, or the server itself.
type Resource struct {
	EnvironmentID string    `json:"environmentId"`
	Environment   string    `json:"environment"`
	Kind          string    `json:"kind"`
	Name          string    `json:"name"`
	Reference     string    `json:"reference"`
	SeenAt        time.Time `json:"seenAt"`
}

// Scan is one match of an artifact against the advisory database. Status
// is supported, eosl, unsupported, stale (the database was older than the
// settings allow) or error.
type Scan struct {
	ID             string       `json:"id"`
	JobID          string       `json:"jobId"`
	Scanner        string       `json:"scanner"`
	ScannerVersion string       `json:"scannerVersion"`
	Adapter        string       `json:"adapter"`
	DB             *vulnscan.DB `json:"db"`
	Status         string       `json:"status"`
	Error          string       `json:"error"`
	Findings       int          `json:"findings"`
	// Advisories counts Findings once per advisory and source package.
	Advisories int       `json:"advisories"`
	New        int       `json:"new"`
	Resolved   int       `json:"resolved"`
	At         time.Time `json:"at"`
	// changes are new and resolved findings by package, for the log.
	changes map[string]*[2]int
}

// Artifact is an SBOM: an image (identity is the image ID, with its
// platform), a server's packages (host) or an imported SBOM.
type Artifact struct {
	ID         string         `json:"id"`
	Kind       string         `json:"kind"`
	Identity   string         `json:"identity"`
	Platform   string         `json:"platform"`
	Name       string         `json:"name"`
	Digests    []string       `json:"digests"`
	Format     string         `json:"format"`
	Generator  string         `json:"generator"`
	Components int            `json:"components"`
	OS         string         `json:"os"`
	Coverage   string         `json:"coverage"`
	Notes      []string       `json:"notes"`
	Ecosystems []string       `json:"ecosystems"`
	CreatedAt  time.Time      `json:"createdAt"`
	LastScan   *Scan          `json:"lastScan"`
	Open       map[string]int `json:"open"`
	Resources  []Resource     `json:"resources"`
}

// ArtifactDetail adds the scan history.
type ArtifactDetail struct {
	Artifact
	Scans []Scan `json:"scans"`
}

// Overview is the Vulnerabilities page's summary. Open, Buckets and the
// other counts are of findings nobody has dealt with (not resolved,
// disputed or covered by an exception); Coverage is what was scanned, kept
// apart from what was found.
type Overview struct {
	Settings          Settings       `json:"settings"`
	FullScan          FullScanStatus `json:"fullScan"`
	Policy            Governance     `json:"policy"`
	Database          Database       `json:"database"`
	Intel             Intel          `json:"intel"`
	Open              map[string]int `json:"open"`
	Buckets           map[string]int `json:"buckets"`
	Uncertain         int            `json:"uncertain"`
	Disputed          int            `json:"disputed"`
	Exploited         int            `json:"exploited"`
	Overdue           int            `json:"overdue"`
	Accepted          int            `json:"accepted"`
	Suppressed        int            `json:"suppressed"`
	Mitigated         int            `json:"mitigated"`
	PendingExceptions int            `json:"pendingExceptions"`
	Coverage          []Coverage     `json:"coverage"`
	People            []Person       `json:"people"`
	Artifacts         []Artifact     `json:"artifacts"`
}

// Coverage is what a server's last scan covered. Unscanned servers have no
// scannedAt.
type Coverage struct {
	EnvironmentID string     `json:"environmentId"`
	Environment   string     `json:"environment"`
	Agent         bool       `json:"agent"`
	ScannedAt     *time.Time `json:"scannedAt"`
	Scope         string     `json:"scope"`
	Images        int        `json:"images"`
	SBOMs         int        `json:"sboms"`
	Failed        int        `json:"failed"`
	Host          string     `json:"host"`
	HostError     string     `json:"hostError"`
	Unsupported   int        `json:"unsupported"`
	Stale         int        `json:"stale"`
}

// FindingException is the exception covering a finding.
type FindingException struct {
	ID            string     `json:"id"`
	Kind          string     `json:"kind"`
	ExpiresAt     *time.Time `json:"expiresAt"`
	Justification string     `json:"justification"`
	ApprovedBy    string     `json:"approvedBy"`
}

// Finding is an advisory affecting a package in an artifact.
type Finding struct {
	ID          string     `json:"id"`
	Advisory    string     `json:"advisory"`
	Aliases     []string   `json:"aliases"`
	Package     string     `json:"package"`
	Ecosystem   string     `json:"ecosystem"`
	PURL        string     `json:"purl"`
	Installed   string     `json:"installed"`
	Fixed       string     `json:"fixed"`
	Status      string     `json:"status"`
	Severity    string     `json:"severity"`
	Score       float64    `json:"score"`
	Title       string     `json:"title"`
	URL         string     `json:"url"`
	Source      string     `json:"source"`
	SourceURL   string     `json:"sourceUrl"`
	Published   *time.Time `json:"published"`
	Scanners    []string   `json:"scanners"`
	Uncertain   string     `json:"uncertain"`
	Disputed    bool       `json:"disputed"`
	DisputeNote string     `json:"disputeNote"`
	FirstSeen   time.Time  `json:"firstSeen"`
	LastSeen    time.Time  `json:"lastSeen"`
	ResolvedAt  *time.Time `json:"resolvedAt"`
	Artifact    struct {
		ID       string `json:"id"`
		Kind     string `json:"kind"`
		Name     string `json:"name"`
		Platform string `json:"platform"`
		OS       string `json:"os"`
	} `json:"artifact"`
	Resources []Resource `json:"resources"`
	// Priority is 0–100 with its bucket (P1 most urgent) and the factors
	// behind it; KEV and EPSS are the exploitation data used.
	Priority  int      `json:"priority"`
	Bucket    string   `json:"bucket"`
	Rationale []Factor `json:"rationale"`
	KEV       bool     `json:"kev"`
	EPSS      *float64 `json:"epss"`
	// Workflow is new, investigating, fix_pending, mitigated, accepted or
	// verified; Overdue is past DueAt while still open.
	Workflow     string `json:"workflow"`
	WorkflowNote string `json:"workflowNote"`
	Owner        struct {
		ID       string `json:"id"`
		Username string `json:"username"`
	} `json:"owner"`
	DueAt   *time.Time `json:"dueAt"`
	Overdue bool       `json:"overdue"`
	// Ingress is how the most exposed workload using it is reached
	// through ingress such as Pangolin: unauthenticated, authenticated,
	// private, or empty when no evidence says.
	Ingress   string            `json:"ingress"`
	Exception *FindingException `json:"exception"`
	// FixState says whether an update would fix it (see candidates.go):
	// available, likely, update-insufficient, no-fix, no-candidate or
	// unchecked; RecheckAt is when one without a fix is looked at again.
	FixState  string     `json:"fixState"`
	RecheckAt *time.Time `json:"recheckAt"`
}

// Event is a change in a finding's history.
type Event struct {
	At     time.Time `json:"at"`
	Kind   string    `json:"kind"`
	Detail string    `json:"detail"`
	Actor  string    `json:"actor"`
}

// FindingDetail adds the scanners' evidence and history.
type FindingDetail struct {
	Finding
	Evidence map[string]Evidence `json:"evidence"`
	Events   []Event             `json:"events"`
}

// Evidence is what one scanner reported, with the database it used.
type Evidence struct {
	Version  string       `json:"version"`
	Adapter  string       `json:"adapter"`
	DB       *vulnscan.DB `json:"db"`
	Status   string       `json:"status"`
	Fixed    string       `json:"fixed"`
	Severity string       `json:"severity"`
	Source   string       `json:"source"`
	SeenAt   time.Time    `json:"seenAt"`
}

// FindingPage is a page of findings.
type FindingPage struct {
	Items []Finding `json:"items"`
	Total int       `json:"total"`
}

// ScanRequest scans a server: its images, and its packages when host is
// set (agent servers started with -host-root).
type ScanRequest struct {
	EnvironmentID string `json:"environmentId"`
	Host          bool   `json:"host"`
	Trigger       string `json:"trigger,omitempty"`
}

// SBOMImport adds an SBOM made elsewhere (CycloneDX or SPDX JSON).
type SBOMImport struct {
	Name    string `json:"name"`
	Content string `json:"content"`
}

// Dispute marks a finding as disputed (a false positive, or not
// applicable) or clears it. Disputed findings keep their evidence.
type Dispute struct {
	Disputed bool   `json:"disputed"`
	Note     string `json:"note"`
}

const schema = `CREATE TABLE vuln_settings(singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),auto_scan boolean NOT NULL DEFAULT true,
 scope text NOT NULL DEFAULT 'containers' CHECK(scope IN ('containers','images')),max_age_hours integer NOT NULL DEFAULT 72,auto_refresh boolean NOT NULL DEFAULT true,
 db_repository text NOT NULL DEFAULT '',refreshed_at timestamptz,refresh_error text NOT NULL DEFAULT '',refresh_attempt timestamptz,origin text NOT NULL DEFAULT '',version integer NOT NULL DEFAULT 1);
INSERT INTO vuln_settings DEFAULT VALUES;
CREATE TABLE vuln_artifacts(id uuid PRIMARY KEY,kind text NOT NULL CHECK(kind IN ('image','host','sbom')),identity text NOT NULL,platform text NOT NULL DEFAULT '',
 name text NOT NULL,digests jsonb NOT NULL DEFAULT '[]',sbom bytea NOT NULL,format text NOT NULL,generator text NOT NULL,components integer NOT NULL DEFAULT 0,
 os text NOT NULL DEFAULT '',coverage text NOT NULL DEFAULT 'pending',notes jsonb NOT NULL DEFAULT '[]',ecosystems jsonb NOT NULL DEFAULT '[]',
 created_at timestamptz NOT NULL DEFAULT now(),UNIQUE(kind,identity,platform));
CREATE TABLE vuln_links(artifact_id uuid NOT NULL REFERENCES vuln_artifacts(id) ON DELETE CASCADE,environment_id uuid NOT NULL REFERENCES environments(id) ON DELETE CASCADE,
 kind text NOT NULL,resource text NOT NULL,reference text NOT NULL DEFAULT '',seen_at timestamptz NOT NULL DEFAULT now(),PRIMARY KEY(artifact_id,environment_id,kind,resource));
CREATE TABLE vuln_scans(id uuid PRIMARY KEY,artifact_id uuid NOT NULL REFERENCES vuln_artifacts(id) ON DELETE CASCADE,job_id uuid,scanner text NOT NULL,
 scanner_version text NOT NULL DEFAULT '',adapter text NOT NULL DEFAULT '',db jsonb,status text NOT NULL,error text NOT NULL DEFAULT '',
 findings integer NOT NULL DEFAULT 0,new integer NOT NULL DEFAULT 0,resolved integer NOT NULL DEFAULT 0,at timestamptz NOT NULL DEFAULT now());
CREATE INDEX vuln_scans_artifact ON vuln_scans(artifact_id,at DESC);
CREATE TABLE vuln_findings(id uuid PRIMARY KEY,artifact_id uuid NOT NULL REFERENCES vuln_artifacts(id) ON DELETE CASCADE,advisory text NOT NULL,aliases text[] NOT NULL DEFAULT '{}',
 package text NOT NULL,ecosystem text NOT NULL DEFAULT '',purl text NOT NULL DEFAULT '',installed text NOT NULL,fixed text NOT NULL DEFAULT '',status text NOT NULL,
 severity text NOT NULL,score real NOT NULL DEFAULT 0,title text NOT NULL DEFAULT '',url text NOT NULL DEFAULT '',source text NOT NULL DEFAULT '',source_url text NOT NULL DEFAULT '',
 published timestamptz,scanners text[] NOT NULL DEFAULT '{}',evidence jsonb NOT NULL DEFAULT '{}',uncertain text NOT NULL DEFAULT '',disputed boolean NOT NULL DEFAULT false,
 dispute_note text NOT NULL DEFAULT '',first_seen timestamptz NOT NULL DEFAULT now(),last_seen timestamptz NOT NULL DEFAULT now(),resolved_at timestamptz,
 UNIQUE(artifact_id,advisory,package,installed));
CREATE INDEX vuln_findings_open ON vuln_findings(severity) WHERE resolved_at IS NULL;
CREATE TABLE vuln_events(id bigserial PRIMARY KEY,finding_id uuid NOT NULL REFERENCES vuln_findings(id) ON DELETE CASCADE,at timestamptz NOT NULL DEFAULT now(),
 kind text NOT NULL,detail text NOT NULL DEFAULT '',actor text NOT NULL DEFAULT '');
CREATE INDEX vuln_events_finding ON vuln_events(finding_id,id);`

// New applies the module's schema.
func New(ctx context.Context, db *pgxpool.Pool, vault *platform.Vault, queue *jobs.Module) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.vulnerabilities.schema'))`); err != nil {
		return nil, err
	}
	var applied bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='vulnerabilities' AND version=1)`).Scan(&applied); err != nil {
		return nil, err
	}
	if !applied {
		if _, err = tx.Exec(ctx, schema+`INSERT INTO module_migrations VALUES('vulnerabilities',1);`); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='vulnerabilities' AND version=2)`).Scan(&applied); err != nil {
		return nil, err
	}
	if !applied {
		if _, err = tx.Exec(ctx, governance+`INSERT INTO module_migrations VALUES('vulnerabilities',2);`); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='vulnerabilities' AND version=3)`).Scan(&applied); err != nil {
		return nil, err
	}
	if !applied {
		if _, err = tx.Exec(ctx, remediationSchema+`INSERT INTO module_migrations VALUES('vulnerabilities',3);`); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='vulnerabilities' AND version=4)`).Scan(&applied); err != nil {
		return nil, err
	}
	if !applied {
		if _, err = tx.Exec(ctx, `ALTER TABLE vuln_findings ADD COLUMN ingress text NOT NULL DEFAULT '';INSERT INTO module_migrations VALUES('vulnerabilities',4);`); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='vulnerabilities' AND version=5)`).Scan(&applied); err != nil {
		return nil, err
	}
	if !applied {
		if _, err = tx.Exec(ctx, `ALTER TABLE vuln_exceptions ADD COLUMN containment jsonb,ADD COLUMN restore_when text NOT NULL DEFAULT 'expiry';INSERT INTO module_migrations VALUES('vulnerabilities',5);`); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='vulnerabilities' AND version=6)`).Scan(&applied); err != nil {
		return nil, err
	}
	if !applied {
		// Containment moved to plugins: Pangolin's specs name the Pangolin
		// plugin and the connection, keeping the rest as the plugin's values.
		if _, err = tx.Exec(ctx, `UPDATE vuln_exceptions SET containment=jsonb_build_object('plugin','wemanageit.pangolin','connection',containment->>'connectionId','values',containment)
 WHERE containment IS NOT NULL AND jsonb_typeof(containment)='object' AND NOT containment ? 'plugin';INSERT INTO module_migrations VALUES('vulnerabilities',6);`); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='vulnerabilities' AND version=7)`).Scan(&applied); err != nil {
		return nil, err
	}
	if !applied {
		if _, err = tx.Exec(ctx, candidateSchema+`INSERT INTO module_migrations VALUES('vulnerabilities',7);`); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='vulnerabilities' AND version=8)`).Scan(&applied); err != nil {
		return nil, err
	}
	if !applied {
		if _, err = tx.Exec(ctx, changeSchema+`INSERT INTO module_migrations VALUES('vulnerabilities',8);`); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='vulnerabilities' AND version=9)`).Scan(&applied); err != nil {
		return nil, err
	}
	if !applied {
		if _, err = tx.Exec(ctx, hostSchema+`INSERT INTO module_migrations VALUES('vulnerabilities',9);`); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='vulnerabilities' AND version=10)`).Scan(&applied); err != nil {
		return nil, err
	}
	if !applied {
		if _, err = tx.Exec(ctx, reviewSchema+`INSERT INTO module_migrations VALUES('vulnerabilities',10);`); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='vulnerabilities' AND version=11)`).Scan(&applied); err != nil {
		return nil, err
	}
	if !applied {
		if _, err = tx.Exec(ctx, amendSchema+`INSERT INTO module_migrations VALUES('vulnerabilities',11);`); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='vulnerabilities' AND version=12)`).Scan(&applied); err != nil {
		return nil, err
	}
	if !applied {
		if _, err = tx.Exec(ctx, archiveSchema+`INSERT INTO module_migrations VALUES('vulnerabilities',12);`); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='vulnerabilities' AND version=13)`).Scan(&applied); err != nil {
		return nil, err
	}
	if !applied {
		if _, err = tx.Exec(ctx, robustSchema+`INSERT INTO module_migrations VALUES('vulnerabilities',13);`); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='vulnerabilities' AND version=14)`).Scan(&applied); err != nil {
		return nil, err
	}
	if !applied {
		// Runs that verified nothing and failed nothing are no-change.
		if _, err = tx.Exec(ctx, `ALTER TABLE vuln_runs DROP CONSTRAINT vuln_runs_status_check;
ALTER TABLE vuln_runs ADD CONSTRAINT vuln_runs_status_check CHECK(status IN ('scheduled','queued','running','succeeded','partial','no-change','failed','cancelled'));
INSERT INTO module_migrations VALUES('vulnerabilities',14);`); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='vulnerabilities' AND version=15)`).Scan(&applied); err != nil {
		return nil, err
	}
	if !applied {
		if _, err = tx.Exec(ctx, fullScanSchema+`INSERT INTO module_migrations VALUES('vulnerabilities',15);`); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='vulnerabilities' AND version=16)`).Scan(&applied); err != nil {
		return nil, err
	}
	if !applied {
		// Runs say what is left: a person (needs-you), upstream, or no fix.
		if _, err = tx.Exec(ctx, `ALTER TABLE vuln_runs DROP CONSTRAINT vuln_runs_status_check;
ALTER TABLE vuln_runs ADD CONSTRAINT vuln_runs_status_check CHECK(status IN ('scheduled','queued','running','succeeded','partial','no-change','needs-you','waiting-upstream','no-fix','failed','cancelled'));
INSERT INTO module_migrations VALUES('vulnerabilities',16);`); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='vulnerabilities' AND version=17)`).Scan(&applied); err != nil {
		return nil, err
	}
	if !applied {
		if _, err = tx.Exec(ctx, windowsSchema+`INSERT INTO module_migrations VALUES('vulnerabilities',17);`); err != nil {
			return nil, err
		}
	}
	return &Module{DB: db, Vault: vault, Jobs: queue, wake: make(chan struct{}, 1),
		MSRCURL: "https://api.msrc.microsoft.com/cvrf/v3.0/", NVDURL: "https://services.nvd.nist.gov/rest/json/cves/2.0", NVDWait: 7 * time.Second}, tx.Commit(ctx)
}

func (m *Module) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

func (m *Module) Register(mux *http.ServeMux) {
	m.Jobs.Handle("vulnerability.scan", m.executeScan)
	m.Jobs.Handle("vulnerability.rescan", m.executeRescan)
	m.Jobs.Handle("vulnerability.refresh", m.executeRefresh)
	m.Jobs.Handle("vulnerability.intel", m.executeIntel)
	// A run is bounded by its steps' time limits, not the execution timeout.
	m.Jobs.HandleLong("vulnerability.remediate", m.executeRemediation, 24*time.Hour)
	m.Jobs.Handle("vulnerability.ai", m.executeDraft)
	m.Jobs.Handle("vulnerability.candidates", m.executeCandidates)
	m.Jobs.Handle("vulnerability.dryrun", m.executeDryRun)
	mux.HandleFunc("GET /api/vulnerabilities", m.overview)
	mux.HandleFunc("PUT /api/vulnerabilities/settings", m.saveSettings)
	mux.HandleFunc("POST /api/vulnerabilities/scan", m.scan)
	mux.HandleFunc("POST /api/vulnerabilities/refresh", m.refresh)
	mux.HandleFunc("POST /api/vulnerabilities/database", m.importDB)
	mux.HandleFunc("GET /api/vulnerabilities/findings", m.findings)
	mux.HandleFunc("GET /api/vulnerabilities/findings/{id}", m.finding)
	mux.HandleFunc("PUT /api/vulnerabilities/findings/{id}/dispute", m.dispute)
	mux.HandleFunc("GET /api/vulnerabilities/findings/{id}/fixes", m.fixes)
	mux.HandleFunc("GET /api/vulnerabilities/candidates", m.candidates)
	mux.HandleFunc("POST /api/vulnerabilities/candidates/check", m.checkCandidates)
	mux.HandleFunc("POST /api/vulnerabilities/sboms", m.importSBOM)
	mux.HandleFunc("GET /api/vulnerabilities/artifacts/{id}", m.artifact)
	mux.HandleFunc("GET /api/vulnerabilities/artifacts/{id}/sbom", m.downloadSBOM)
	mux.HandleFunc("DELETE /api/vulnerabilities/artifacts/{id}", m.removeArtifact)
	mux.HandleFunc("GET /api/vulnerabilities/policy", m.getGovernance)
	mux.HandleFunc("PUT /api/vulnerabilities/policy", m.saveGovernance)
	mux.HandleFunc("POST /api/vulnerabilities/intel/refresh", m.refreshIntel)
	mux.HandleFunc("POST /api/vulnerabilities/intel", m.uploadIntel)
	mux.HandleFunc("PUT /api/vulnerabilities/findings/{id}/workflow", m.updateWorkflow)
	mux.HandleFunc("GET /api/vulnerabilities/exceptions", m.exceptions)
	mux.HandleFunc("POST /api/vulnerabilities/exceptions", m.requestException)
	mux.HandleFunc("PUT /api/vulnerabilities/exceptions/{id}/decision", m.decideException)
	mux.HandleFunc("DELETE /api/vulnerabilities/exceptions/{id}", m.revokeException)
	mux.HandleFunc("GET /api/vulnerabilities/gate", m.gateDecisions)
	mux.HandleFunc("GET /api/vulnerabilities/plans", m.plans)
	mux.HandleFunc("POST /api/vulnerabilities/plans", m.createPlan)
	mux.HandleFunc("POST /api/vulnerabilities/plans/archive", m.archivePlans)
	mux.HandleFunc("POST /api/vulnerabilities/plans/restore", m.restorePlans)
	mux.HandleFunc("GET /api/vulnerabilities/plans/{id}", m.plan)
	mux.HandleFunc("PUT /api/vulnerabilities/plans/{id}/review", m.reviewPlan)
	mux.HandleFunc("PUT /api/vulnerabilities/plans/{id}/amendment", m.amendPlan)
	mux.HandleFunc("PUT /api/vulnerabilities/plans/{id}/exclusions", m.excludePlan)
	mux.HandleFunc("DELETE /api/vulnerabilities/plans/{id}/exclusions/{index}", m.includePlan)
	mux.HandleFunc("POST /api/vulnerabilities/plans/{id}/dry-run", m.dryRun)
	mux.HandleFunc("POST /api/vulnerabilities/plans/{id}/approval", m.requestApproval)
	mux.HandleFunc("GET /api/vulnerabilities/rechecks", m.rechecks)
	mux.HandleFunc("DELETE /api/vulnerabilities/plans/{id}", m.removePlan)
	mux.HandleFunc("POST /api/vulnerabilities/plans/{id}/runs", m.startRun)
	mux.HandleFunc("GET /api/vulnerabilities/runs", m.runs)
	mux.HandleFunc("GET /api/vulnerabilities/runs/{id}", m.run)
	mux.HandleFunc("DELETE /api/vulnerabilities/runs/{id}", m.cancelRun)
	mux.HandleFunc("GET /api/vulnerabilities/reports", m.reportDeliveries)
	mux.HandleFunc("GET /api/vulnerabilities/reports/{kind}", m.report)
	mux.HandleFunc("POST /api/vulnerabilities/reports/{kind}/send", m.sendReportHandler)
	mux.HandleFunc("GET /api/vulnerabilities/drafts", m.drafts)
	mux.HandleFunc("POST /api/vulnerabilities/drafts", m.requestDraft)
	mux.HandleFunc("PUT /api/vulnerabilities/drafts/{id}/review", m.reviewDraft)
}
