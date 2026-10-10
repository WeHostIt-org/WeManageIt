package vulnerabilities

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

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
	Version        int  `json:"version"`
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
	return g, nil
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
	version := in.Version
	in.Version = 0
	raw, _ := json.Marshal(in)
	err := m.DB.QueryRow(r.Context(), `UPDATE vuln_settings SET governance=$1,version=version+1 WHERE version=$2 RETURNING version`, raw, version).Scan(&in.Version)
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 409, "The policy changed; reload it")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not save the policy")
		return
	}
	platform.Audit(m.DB, r, "vulnerability.policy", "vulnerabilities", "success")
	// Criticality and remediation targets change priorities and due dates.
	if err = m.reprioritize(r.Context(), nil); err != nil {
		platform.Error(w, 500, "Saved, but priorities could not be updated: "+err.Error())
		return
	}
	platform.JSON(w, 200, in)
}
