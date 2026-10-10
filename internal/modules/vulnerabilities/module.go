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
	// Dir holds temporary image archives and SBOMs while they are made.
	Dir  string
	Now  func() time.Time
	wake chan struct{}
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
	Version      int    `json:"version"`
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
	New            int          `json:"new"`
	Resolved       int          `json:"resolved"`
	At             time.Time    `json:"at"`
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

// Overview is the Vulnerabilities page's summary.
type Overview struct {
	Settings  Settings       `json:"settings"`
	Database  Database       `json:"database"`
	Open      map[string]int `json:"open"`
	Uncertain int            `json:"uncertain"`
	Disputed  int            `json:"disputed"`
	Artifacts []Artifact     `json:"artifacts"`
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
	return &Module{DB: db, Vault: vault, Jobs: queue, wake: make(chan struct{}, 1)}, tx.Commit(ctx)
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
	mux.HandleFunc("GET /api/vulnerabilities", m.overview)
	mux.HandleFunc("PUT /api/vulnerabilities/settings", m.saveSettings)
	mux.HandleFunc("POST /api/vulnerabilities/scan", m.scan)
	mux.HandleFunc("POST /api/vulnerabilities/refresh", m.refresh)
	mux.HandleFunc("POST /api/vulnerabilities/database", m.importDB)
	mux.HandleFunc("GET /api/vulnerabilities/findings", m.findings)
	mux.HandleFunc("GET /api/vulnerabilities/findings/{id}", m.finding)
	mux.HandleFunc("PUT /api/vulnerabilities/findings/{id}/dispute", m.dispute)
	mux.HandleFunc("POST /api/vulnerabilities/sboms", m.importSBOM)
	mux.HandleFunc("GET /api/vulnerabilities/artifacts/{id}", m.artifact)
	mux.HandleFunc("GET /api/vulnerabilities/artifacts/{id}/sbom", m.downloadSBOM)
	mux.HandleFunc("DELETE /api/vulnerabilities/artifacts/{id}", m.removeArtifact)
}
