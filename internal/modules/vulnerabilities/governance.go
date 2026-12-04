package vulnerabilities

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/maintenance"
	"wemanageit/internal/platform"
)

// governance is the second schema version: priorities, threat intelligence,
// workflow, exceptions, gates, coverage and remediation plans.
const governance = `ALTER TABLE vuln_settings ADD COLUMN governance jsonb NOT NULL DEFAULT '{}',
 ADD COLUMN kev_version text NOT NULL DEFAULT '',ADD COLUMN kev_released timestamptz,ADD COLUMN kev_fetched timestamptz,
 ADD COLUMN epss_model text NOT NULL DEFAULT '',ADD COLUMN epss_date timestamptz,ADD COLUMN epss_fetched timestamptz,
 ADD COLUMN intel_origin text NOT NULL DEFAULT '',ADD COLUMN intel_error text NOT NULL DEFAULT '',ADD COLUMN intel_attempt timestamptz;
ALTER TABLE vuln_findings ADD COLUMN priority integer NOT NULL DEFAULT 0,ADD COLUMN bucket text NOT NULL DEFAULT 'P4',ADD COLUMN rationale jsonb NOT NULL DEFAULT '[]',
 ADD COLUMN kev boolean NOT NULL DEFAULT false,ADD COLUMN epss real,
 ADD COLUMN workflow text NOT NULL DEFAULT 'new' CHECK(workflow IN ('new','investigating','fix_pending','mitigated','accepted','verified')),
 ADD COLUMN owner_id uuid REFERENCES users(id) ON DELETE SET NULL,ADD COLUMN due_at timestamptz,ADD COLUMN due_manual boolean NOT NULL DEFAULT false,
 ADD COLUMN workflow_note text NOT NULL DEFAULT '',ADD COLUMN exception_id uuid;
CREATE INDEX vuln_findings_priority ON vuln_findings(priority DESC) WHERE resolved_at IS NULL;
ALTER TABLE vuln_links ADD COLUMN running boolean NOT NULL DEFAULT false,ADD COLUMN ports text[] NOT NULL DEFAULT '{}';
CREATE TABLE vuln_intel(cve text PRIMARY KEY,epss real,percentile real,kev boolean NOT NULL DEFAULT false,kev_added date,kev_due date,
 kev_ransomware text NOT NULL DEFAULT '',kev_name text NOT NULL DEFAULT '');
CREATE TABLE vuln_exceptions(id uuid PRIMARY KEY,kind text NOT NULL CHECK(kind IN ('accept','suppress','gate')),advisory text NOT NULL DEFAULT '',package text NOT NULL DEFAULT '',
 scope text NOT NULL CHECK(scope IN ('all','environment','artifact')),scope_id text NOT NULL DEFAULT '',justification text NOT NULL,
 requested_by uuid REFERENCES users(id) ON DELETE SET NULL,requester text NOT NULL,requested_at timestamptz NOT NULL DEFAULT now(),
 status text NOT NULL DEFAULT 'pending' CHECK(status IN ('pending','approved','rejected','revoked','expired')),
 decided_by text NOT NULL DEFAULT '',decided_at timestamptz,decision_note text NOT NULL DEFAULT '',expires_at timestamptz NOT NULL,
 snapshot jsonb NOT NULL DEFAULT '{}',review text NOT NULL DEFAULT '');
CREATE TABLE vuln_gate_decisions(id uuid PRIMARY KEY,at timestamptz NOT NULL DEFAULT now(),kind text NOT NULL,environment_id uuid REFERENCES environments(id) ON DELETE SET NULL,
 environment text NOT NULL,subject text NOT NULL,job_id uuid,outcome text NOT NULL,reasons jsonb NOT NULL DEFAULT '[]',exceptions jsonb NOT NULL DEFAULT '[]');
CREATE INDEX vuln_gate_decisions_at ON vuln_gate_decisions(at DESC);
CREATE TABLE vuln_coverage(environment_id uuid PRIMARY KEY REFERENCES environments(id) ON DELETE CASCADE,scanned_at timestamptz NOT NULL,scope text NOT NULL,
 images integer NOT NULL DEFAULT 0,sboms integer NOT NULL DEFAULT 0,failed integer NOT NULL DEFAULT 0,host text NOT NULL DEFAULT '',host_error text NOT NULL DEFAULT '');
CREATE TABLE vuln_plans(id uuid PRIMARY KEY,name text NOT NULL,status text NOT NULL DEFAULT 'draft' CHECK(status IN ('draft','reviewed')),filter jsonb NOT NULL DEFAULT '{}',
 items jsonb NOT NULL DEFAULT '[]',created_by text NOT NULL,created_at timestamptz NOT NULL DEFAULT now(),reviewed_by text NOT NULL DEFAULT '',reviewed_at timestamptz,review_note text NOT NULL DEFAULT '');`

// Buckets from most to least urgent.
var Buckets = []string{"P1", "P2", "P3", "P4"}

// Criticality levels for servers.
var Criticalities = []string{"low", "medium", "high", "critical"}

// Gate is the policy builds and deployments are checked against. Mode is
// off, warn (report only) or block. A finding blocks when its priority is
// at or above Priority, or it is known to be exploited and KEV is set.
// Stale, Unsupported and Failed say what an image whose scan is stale,
// unsupported or not possible does: allow, warn or block.
type Gate struct {
	Deployments string `json:"deployments"`
	Builds      string `json:"builds"`
	Priority    string `json:"priority"`
	KEV         bool   `json:"kev"`
	Stale       string `json:"stale"`
	Unsupported string `json:"unsupported"`
	Failed      string `json:"failed"`
}

// Governance holds prioritization and governance settings.
type Governance struct {
	// Criticality is each server's asset criticality (low, medium, high,
	// critical; medium when unset).
	Criticality map[string]string `json:"criticality"`
	// SLA is the days to remediate by priority bucket.
	SLA map[string]int `json:"sla"`
	// KEVURL and EPSSURL are the threat intelligence feeds.
	KEVURL  string `json:"kevUrl"`
	EPSSURL string `json:"epssUrl"`
	// SecondApprover requires exceptions to be approved by someone other
	// than who asked for them.
	SecondApprover bool `json:"secondApprover"`
	Gate           Gate `json:"gate"`
	// Windows are the maintenance windows remediation runs in.
	Windows     []Window          `json:"windows"`
	Remediation RemediationPolicy `json:"remediation"`
	Reports     ReportSchedule    `json:"reports"`
	AI          AISettings        `json:"ai"`
	// Access limits non-administrators to the servers listed for them (user
	// ID → environment IDs): findings, SBOMs, coverage, gate decisions,
	// exceptions, plans and reports of other servers are hidden. Users not
	// listed see every server.
	Access    map[string][]string `json:"access"`
	Retention Retention           `json:"retention"`
	// Patching is how fixes for findings are looked for.
	Patching PatchingPolicy `json:"patching"`
	Version  int            `json:"version"`
}

// Window is a weekly maintenance window, shared with package updates.
type Window = maintenance.Window

// RemediationPolicy bounds remediation runs. A step on a server needs a
// successful backup of it no older than BackupMaxAgeHours (0: no backup
// gate); BackupFirst runs the server's backup policy when there is none.
// The first step runs alone as a canary, then BatchSize at a time; a run
// stops after FailureLimit failed steps. Workloads must be running and
// healthy within HealthSeconds. Each step's change (a Compose up, an
// upgrade, a build) gets StepMinutes, and its rollback as long again.
// RequireWindow refuses runs outside the maintenance windows unless
// overridden with a reason.
type RemediationPolicy struct {
	BackupMaxAgeHours int  `json:"backupMaxAgeHours"`
	BackupFirst       bool `json:"backupFirst"`
	BatchSize         int  `json:"batchSize"`
	FailureLimit      int  `json:"failureLimit"`
	HealthSeconds     int  `json:"healthSeconds"`
	StepMinutes       int  `json:"stepMinutes"`
	RequireWindow     bool `json:"requireWindow"`
}

// ReportSchedule sends the summary report to the Alerters every week.
type ReportSchedule struct {
	Weekly   bool   `json:"weekly"`
	Day      int    `json:"day"`
	Hour     int    `json:"hour"`
	Timezone string `json:"timezone"`
}

// AISettings configures optional AI-written drafts through the Claude API.
// The API key is write-only: send apiKey to set it, clearKey to remove it.
type AISettings struct {
	Enabled  bool   `json:"enabled"`
	Model    string `json:"model"`
	BaseURL  string `json:"baseUrl"`
	Weekly   bool   `json:"weekly"`
	HasKey   bool   `json:"hasKey"`
	APIKey   string `json:"apiKey,omitempty"`
	ClearKey bool   `json:"clearKey,omitempty"`
}

// Retention is how many days records are kept; 0 keeps them.
type Retention struct {
	ResolvedDays  int `json:"resolvedDays"`
	ScanDays      int `json:"scanDays"`
	DecisionDays  int `json:"decisionDays"`
	RunDays       int `json:"runDays"`
	DraftDays     int `json:"draftDays"`
	BackupRunDays int `json:"backupRunDays"`
	ReportDays    int `json:"reportDays"`
	// PlanArchiveDays archives remediation plans with nothing happening
	// for that long; PlanDeleteDays deletes plans archived that long,
	// with their runs. 0 never does.
	PlanArchiveDays int `json:"planArchiveDays"`
	PlanDeleteDays  int `json:"planDeleteDays"`
}

const (
	DefaultKEVURL  = "https://www.cisa.gov/sites/default/files/feeds/known_exploited_vulnerabilities.json"
	DefaultEPSSURL = "https://epss.empiricalsecurity.com/epss_scores-current.csv.gz"
)

func (g *Governance) defaults() {
	if g.Criticality == nil {
		g.Criticality = map[string]string{}
	}
	if g.SLA == nil {
		g.SLA = map[string]int{}
	}
	for bucket, days := range map[string]int{"P1": 7, "P2": 30, "P3": 90, "P4": 180} {
		if g.SLA[bucket] == 0 {
			g.SLA[bucket] = days
		}
	}
	if g.KEVURL == "" {
		g.KEVURL = DefaultKEVURL
	}
	if g.EPSSURL == "" {
		g.EPSSURL = DefaultEPSSURL
	}
	for _, p := range []*string{&g.Gate.Deployments, &g.Gate.Builds} {
		if *p == "" {
			*p = "off"
		}
	}
	if g.Gate.Priority == "" {
		g.Gate.Priority = "P1"
	}
	if g.Gate.Stale == "" {
		g.Gate.Stale = "warn"
	}
	if g.Gate.Unsupported == "" {
		g.Gate.Unsupported = "warn"
	}
	if g.Gate.Failed == "" {
		g.Gate.Failed = "block"
	}
	if g.Windows == nil {
		g.Windows = []Window{}
	}
	if g.Access == nil {
		g.Access = map[string][]string{}
	}
	r := &g.Remediation
	if r.BatchSize == 0 {
		r.BatchSize = 3
	}
	if r.FailureLimit == 0 {
		r.FailureLimit = 1
	}
	if r.HealthSeconds == 0 {
		r.HealthSeconds = 60
	}
	if r.StepMinutes == 0 {
		r.StepMinutes = 30
	}
	if g.Reports.Timezone == "" {
		g.Reports.Timezone = "UTC"
	}
	if g.Reports.Hour == 0 && g.Reports.Day == 0 && !g.Reports.Weekly {
		g.Reports.Day, g.Reports.Hour = 1, 8
	}
	if g.AI.Model == "" {
		g.AI.Model = "claude-opus-5-5"
	}
	if g.AI.BaseURL == "" {
		g.AI.BaseURL = "https://api.anthropic.com"
	}
	g.Patching.defaults()
	if g.Retention == (Retention{}) {
		g.Retention = Retention{ResolvedDays: 365, ScanDays: 180, DecisionDays: 365, RunDays: 730, DraftDays: 365, ReportDays: 365}
	}
}

// validate checks the parts of the policy added for remediation and reports.
func (g Governance) validate() error {
	if err := maintenance.Validate(g.Windows); err != nil {
		return err
	}
	if err := g.Patching.validate(); err != nil {
		return err
	}
	r := g.Remediation
	if r.BackupMaxAgeHours < 0 || r.BackupMaxAgeHours > 8760 || r.BatchSize < 1 || r.BatchSize > 100 || r.FailureLimit < 1 || r.FailureLimit > 100 || r.HealthSeconds < 5 || r.HealthSeconds > 3600 || r.StepMinutes < 5 || r.StepMinutes > 240 {
		return errors.New("Remediation needs a backup age of 0–8760 hours, batches of 1–100, a failure limit of 1–100, a health wait of 5–3600 seconds and a step time of 5–240 minutes")
	}
	if g.Reports.Day < 0 || g.Reports.Day > 6 || g.Reports.Hour < 0 || g.Reports.Hour > 23 {
		return errors.New("Weekly reports need a day from 0 (Sunday) to 6 and an hour from 0 to 23")
	}
	if _, err := time.LoadLocation(g.Reports.Timezone); err != nil || g.Reports.Timezone == "Local" {
		return errors.New("Choose an IANA timezone for reports, such as UTC")
	}
	if !validURL(g.AI.BaseURL) || !regexp.MustCompile(`^[a-z0-9][a-z0-9.\-]{0,80}$`).MatchString(g.AI.Model) {
		return errors.New("AI needs an http(s) API address and a model name such as claude-opus-5-5")
	}
	if len(g.AI.APIKey) > 512 {
		return errors.New("The API key is too long")
	}
	for user, envs := range g.Access {
		if len(user) > 64 || len(envs) > 1000 {
			return errors.New("Invalid access list")
		}
	}
	for _, days := range []int{g.Retention.ResolvedDays, g.Retention.ScanDays, g.Retention.DecisionDays, g.Retention.RunDays, g.Retention.DraftDays, g.Retention.BackupRunDays, g.Retention.ReportDays,
		g.Retention.PlanArchiveDays, g.Retention.PlanDeleteDays} {
		if days < 0 || days > 36500 {
			return errors.New("Keep records for 0 (forever) to 36500 days")
		}
	}
	return nil
}

func (m *Module) governance(ctx context.Context) (Governance, error) {
	var g Governance
	var raw []byte
	var version int
	if err := m.DB.QueryRow(ctx, `SELECT governance,version FROM vuln_settings`).Scan(&raw, &version); err != nil {
		return g, err
	}
	_ = json.Unmarshal(raw, &g)
	g.Version = version
	g.defaults()
	g.AI.APIKey, g.AI.ClearKey = "", false
	_ = m.DB.QueryRow(ctx, `SELECT ai_key<>'' FROM vuln_settings`).Scan(&g.AI.HasKey)
	return g, nil
}

// aiKeyKeptForNewHost reports whether saving would keep the stored AI API
// key (none entered, not cleared) while the API address moves to another
// host, which would send the key somewhere it was not entered for.
func aiKeyKeptForNewHost(oldURL, newURL string, hasKey bool, key string, clear bool) bool {
	return hasKey && key == "" && !clear && !platform.SameHost(oldURL, newURL)
}

func validURL(u string) bool {
	return len(u) < 2048 && (strings.HasPrefix(u, "https://") || strings.HasPrefix(u, "http://")) && !strings.ContainsAny(u, " \r\n")
}

func (m *Module) getGovernance(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	g, err := m.governance(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load the policy")
		return
	}
	platform.JSON(w, 200, g)
}

func (m *Module) saveGovernance(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in Governance
	if !platform.Decode(w, r, &in) {
		return
	}
	in.defaults()
	for env, level := range in.Criticality {
		if !slices.Contains(Criticalities, level) || len(env) > 64 {
			platform.Error(w, 400, "Criticality is low, medium, high or critical")
			return
		}
	}
	for bucket, days := range in.SLA {
		if !slices.Contains(Buckets, bucket) || days < 1 || days > 3650 {
			platform.Error(w, 400, "Remediation targets are 1–3650 days for P1 to P4")
			return
		}
	}
	if !validURL(in.KEVURL) || !validURL(in.EPSSURL) {
		platform.Error(w, 400, "Feed addresses must be http or https URLs")
		return
	}
	modes := []string{"off", "warn", "block"}
	actions := []string{"allow", "warn", "block"}
	g := in.Gate
	if !slices.Contains(modes, g.Deployments) || !slices.Contains(modes, g.Builds) || !slices.Contains(Buckets, g.Priority) ||
		!slices.Contains(actions, g.Stale) || !slices.Contains(actions, g.Unsupported) || !slices.Contains(actions, g.Failed) {
		platform.Error(w, 400, "Gates are off, warn or block, with a priority of P1 to P4 and allow, warn or block for stale, unsupported and failed scans")
		return
	}
	if err := in.validate(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	version := in.Version
	key, clear := in.AI.APIKey, in.AI.ClearKey
	// The saved API key goes only to the address it was entered for.
	current, err := m.governance(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load the policy")
		return
	}
	if current.Version != version {
		platform.Error(w, 409, "The policy changed; reload it")
		return
	}
	// Without backup policies a backup before each step can be turned off,
	// or kept as the full WeManageIt set it, but not turned on or changed.
	if !m.backupsIncluded() && in.Remediation.BackupMaxAgeHours > 0 &&
		(in.Remediation.BackupMaxAgeHours != current.Remediation.BackupMaxAgeHours || (in.Remediation.BackupFirst && !current.Remediation.BackupFirst)) {
		platform.Error(w, 400, backupNotIncluded())
		return
	}
	if aiKeyKeptForNewHost(current.AI.BaseURL, in.AI.BaseURL, current.AI.HasKey, key, clear) {
		platform.Error(w, 400, "The AI API address moved to another host: re-enter the API key for it, or clear the saved key")
		return
	}
	in.Version, in.AI.APIKey, in.AI.ClearKey, in.AI.HasKey = 0, "", false, false
	raw, _ := json.Marshal(in)
	sealed := ""
	if key != "" {
		sealed = m.Vault.Seal(key)
	}
	err = m.DB.QueryRow(r.Context(), `UPDATE vuln_settings SET governance=$1,version=version+1,ai_key=CASE WHEN $3<>'' THEN $3 WHEN $4 THEN '' ELSE ai_key END WHERE version=$2 RETURNING version`, raw, version, sealed, clear).Scan(&in.Version)
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 409, "The policy changed; reload it")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not save the policy")
		return
	}
	platform.Audit(m.DB, r, "vulnerability.policy", "vulnerabilities", "success")
	_ = m.DB.QueryRow(r.Context(), `SELECT ai_key<>'' FROM vuln_settings`).Scan(&in.AI.HasKey)
	// Criticality and remediation targets change priorities and due dates.
	if err = m.reprioritize(r.Context(), nil); err != nil {
		platform.Error(w, 500, "Saved, but priorities could not be updated: "+err.Error())
		return
	}
	platform.JSON(w, 200, in)
}
