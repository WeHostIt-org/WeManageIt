package vulnerabilities

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Factor is one part of a finding's priority: what it is, how many points
// it adds, and where the information came from and when.
type Factor struct {
	Factor string     `json:"factor"`
	Detail string     `json:"detail"`
	Points float64    `json:"points"`
	Source string     `json:"source"`
	AsOf   *time.Time `json:"asOf"`
}

// signals are what a priority is computed from.
type signals struct {
	Severity, Fixed, Status string
	Score                   float64
	ScoreSource             string
	DBUpdated               *time.Time
	KEV                     bool
	KEVAdded, KEVDue        *time.Time
	KEVRansomware           string
	KEVCatalog              *time.Time
	EPSS, Percentile        *float64
	EPSSDate                *time.Time
	// Exposure: Running containers use it, Published ones publish ports,
	// Host is a server's own packages; InUse is false when nothing uses it.
	Running, Published, Host, InUse bool
	Where                           string
	Criticality                     string
	CriticalityOf                   string
	// Ingress is the most exposed way in through ingress such as Pangolin;
	// IngressIncomplete says why a server's ingress evidence is incomplete.
	Ingress           *Ingress
	IngressIncomplete string
}

// Ingress is how a workload is reached through ingress such as Pangolin:
// unauthenticated (public, no authentication), authenticated (public
// behind sign-in or similar) or private (for clients given access).
type Ingress struct {
	Level  string
	Detail string
	Source string
	AsOf   *time.Time
	Stale  bool
}

// IngressEvidence is ingress for workloads, keyed server-ID/container (or
// server-ID/#host), and the servers whose evidence is incomplete, with why.
type IngressEvidence struct {
	Workloads  map[string]Ingress
	Incomplete map[string]string
}

var ingressPoints = map[string]float64{"unauthenticated": 15, "authenticated": 8, "private": 2}
var ingressRank = map[string]int{"unauthenticated": 3, "authenticated": 2, "private": 1}

var severityBase = map[string]float64{"CRITICAL": 90, "HIGH": 70, "MEDIUM": 45, "LOW": 20, "UNKNOWN": 35}

var criticalityFactor = map[string]float64{"low": 0.8, "medium": 1, "high": 1.15, "critical": 1.3}

// prioritize scores a finding from 0 to 100 and places it in a bucket
// (P1 is the most urgent), explaining every part of the score.
func prioritize(s signals) (int, string, []Factor) {
	factors := []Factor{}
	base, detail := severityBase[s.Severity], "Severity "+strings.ToLower(s.Severity)
	if s.Score > 0 {
		base, detail = s.Score*10, fmt.Sprintf("CVSS %.1f, severity %s", s.Score, strings.ToLower(s.Severity))
	}
	factors = append(factors, Factor{"Severity", detail, math.Round(base * 0.4), s.ScoreSource, s.DBUpdated})
	if s.KEV {
		d := "Known to be exploited"
		if s.KEVAdded != nil {
			d += ", listed " + s.KEVAdded.Format("2006-01-02")
		}
		if s.KEVRansomware == "Known" {
			d += ", used in ransomware campaigns"
		}
		if s.KEVDue != nil {
			d += "; CISA remediation due " + s.KEVDue.Format("2006-01-02")
		}
		factors = append(factors, Factor{"Exploitation", d, 30, "CISA Known Exploited Vulnerabilities catalog", s.KEVCatalog})
	}
	if s.EPSS != nil {
		d := fmt.Sprintf("EPSS %.1f%% chance of exploitation in 30 days", *s.EPSS*100)
		if s.Percentile != nil {
			// The highest percentiles round to 100, which no CVE is above; the
			// exact one follows.
			d += fmt.Sprintf(" (higher than %.0f%% of CVEs; percentile %.5f)", math.Min(math.Round(*s.Percentile*100), 99), *s.Percentile)
		}
		factors = append(factors, Factor{"Exploit likelihood", d, math.Round(*s.EPSS * 20), "FIRST EPSS", s.EPSSDate})
	}
	switch {
	case !s.InUse:
		factors = append(factors, Factor{"Exposure", "Not used by any container or server now", -10, "Last scan", nil})
	case s.Published:
		factors = append(factors, Factor{"Exposure", "Running and publishing ports: " + s.Where, 10, "Last scan", nil})
	case s.Running || s.Host:
		factors = append(factors, Factor{"Exposure", "Running: " + s.Where, 5, "Last scan", nil})
	default:
		factors = append(factors, Factor{"Exposure", "On " + s.Where + ", not running", 0, "Last scan", nil})
	}
	// Ingress adds to the exposure above: a route in through Pangolin is
	// another way in besides published ports. Stale evidence still counts,
	// and missing or incomplete evidence never counts as isolation.
	switch {
	case s.InUse && s.Ingress != nil:
		detail := map[string]string{"unauthenticated": "Public with no authentication: ", "authenticated": "Public: ", "private": "Private access: "}[s.Ingress.Level] + s.Ingress.Detail
		if s.Ingress.Stale {
			detail += " (stale evidence, still counted)"
		}
		factors = append(factors, Factor{"Ingress", detail, ingressPoints[s.Ingress.Level], s.Ingress.Source, s.Ingress.AsOf})
	case s.InUse && s.IngressIncomplete != "":
		factors = append(factors, Factor{"Ingress", "Unknown: " + s.IngressIncomplete + "; not treated as unreachable", 0, "Ingress evidence", nil})
	}
	if s.Fixed != "" {
		factors = append(factors, Factor{"Fix", "Fixed in " + s.Fixed, 5, "Advisory", s.DBUpdated})
	} else {
		factors = append(factors, Factor{"Fix", "No fixed version (" + strings.ReplaceAll(s.Status, "_", " ") + ")", 0, "Advisory", s.DBUpdated})
	}
	total := 0.0
	for _, f := range factors {
		total += f.Points
	}
	level := s.Criticality
	if criticalityFactor[level] == 0 {
		level = "medium"
	}
	if level != "medium" {
		before := total
		total *= criticalityFactor[level]
		factors = append(factors, Factor{"Asset criticality", fmt.Sprintf("%s is %s criticality (×%.2f)", s.CriticalityOf, level, criticalityFactor[level]), math.Round(total - before), "Policy", nil})
	}
	score := int(math.Round(math.Max(0, math.Min(100, total))))
	bucket := "P4"
	switch {
	case score >= 70 || (s.KEV && s.InUse):
		bucket = "P1"
	case score >= 50:
		bucket = "P2"
	case score >= 30:
		bucket = "P3"
	}
	return score, bucket, factors
}

// exposure summarizes where artifacts are in use: running containers,
// published ports, servers and the most critical server.
type exposure struct {
	running, published, host, inUse bool
	where                           []string
	criticality, of                 string
	ingress                         *Ingress
	incomplete                      string
}

func (m *Module) exposures(ctx context.Context, g Governance) (map[string]*exposure, error) {
	ingress := IngressEvidence{}
	if m.Ingress != nil {
		var err error
		if ingress, err = m.Ingress(ctx); err != nil {
			// Unknown ingress is never read as no ingress.
			ingress = IngressEvidence{Incomplete: map[string]string{"*": "ingress evidence could not be read"}}
		}
	}
	rows, err := m.DB.Query(ctx, `SELECT l.artifact_id::text,l.environment_id::text,e.name,l.kind,l.resource,l.running,cardinality(l.ports)>0 FROM vuln_links l JOIN environments e ON e.id=l.environment_id ORDER BY e.name,l.resource`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]*exposure{}
	for rows.Next() {
		var artifact, env, name, kind, resource string
		var running, published bool
		if err = rows.Scan(&artifact, &env, &name, &kind, &resource, &running, &published); err != nil {
			return nil, err
		}
		e := out[artifact]
		if e == nil {
			e = &exposure{criticality: "low"}
			out[artifact] = e
		}
		e.inUse = true
		key := env + "/" + resource
		if kind == "host" {
			key = env + "/#host"
		}
		if in, found := ingress.Workloads[key]; found && running && (e.ingress == nil || ingressRank[in.Level] > ingressRank[e.ingress.Level]) {
			in := in
			e.ingress = &in
		}
		if why := ingress.Incomplete[env] + ingress.Incomplete["*"]; why != "" && e.incomplete == "" {
			e.incomplete = name + ": " + why
		}
		e.running = e.running || running
		e.published = e.published || published
		e.host = e.host || kind == "host"
		place := name
		if kind != "host" {
			place = name + "/" + resource
		}
		if len(e.where) < 3 && !slices.Contains(e.where, place) {
			e.where = append(e.where, place)
		}
		level := g.Criticality[env]
		if level == "" {
			level = "medium"
		}
		if e.of == "" || slices.Index(Criticalities, level) > slices.Index(Criticalities, e.criticality) {
			e.criticality, e.of = level, name
		}
	}
	return out, rows.Err()
}

type intelMeta struct {
	kevCatalog, epssDate *time.Time
}

func (m *Module) intelMeta(ctx context.Context) intelMeta {
	var meta intelMeta
	_ = m.DB.QueryRow(ctx, `SELECT kev_released,epss_date FROM vuln_settings`).Scan(&meta.kevCatalog, &meta.epssDate)
	return meta
}

// scored is an unresolved finding with what its priority is computed from;
// exposure is filled in by the caller.
type scored struct {
	id, artifact, advisory, pkg string
	firstSeen                   time.Time
	epss                        *float32
	s                           signals
}

// findingSignals loads unresolved findings with their threat intelligence:
// of the artifacts given, or all; only those not excepted or disputed when
// open is set.
func (m *Module) findingSignals(ctx context.Context, artifacts []string, open bool) ([]scored, error) {
	meta := m.intelMeta(ctx)
	rows, err := m.DB.Query(ctx, `SELECT f.id::text,f.artifact_id::text,f.advisory,f.package,f.severity,f.score,f.fixed,f.status,f.first_seen,f.evidence,
 i.epss,i.percentile,COALESCE(i.kev,false),i.kev_added,i.kev_due,COALESCE(i.kev_ransomware,'')
 FROM vuln_findings f LEFT JOIN LATERAL (SELECT * FROM vuln_intel WHERE cve=f.advisory OR cve=ANY(f.aliases) ORDER BY kev DESC LIMIT 1) i ON true
 WHERE f.resolved_at IS NULL AND (cardinality(COALESCE($1::text[],'{}'))=0 OR f.artifact_id::text=ANY($1)) AND (NOT $2 OR (f.exception_id IS NULL AND NOT f.disputed))`, artifacts, open)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []scored{}
	for rows.Next() {
		var x scored
		var evidence []byte
		var percentile *float32
		var added, due *time.Time
		if err = rows.Scan(&x.id, &x.artifact, &x.advisory, &x.pkg, &x.s.Severity, &x.s.Score, &x.s.Fixed, &x.s.Status, &x.firstSeen, &evidence, &x.epss, &percentile, &x.s.KEV, &added, &due, &x.s.KEVRansomware); err != nil {
			return nil, err
		}
		var ev map[string]Evidence
		_ = json.Unmarshal(evidence, &ev)
		for scanner, e := range ev {
			x.s.ScoreSource = scanner + " " + e.Version
			if e.DB != nil {
				x.s.DBUpdated = e.DB.UpdatedAt
			}
		}
		if x.epss != nil {
			v := float64(*x.epss)
			x.s.EPSS = &v
		}
		if percentile != nil {
			v := float64(*percentile)
			x.s.Percentile = &v
		}
		x.s.KEVAdded, x.s.KEVDue, x.s.KEVCatalog, x.s.EPSSDate = added, due, meta.kevCatalog, meta.epssDate
		x.s.Criticality, x.s.CriticalityOf = "medium", "Its servers"
		out = append(out, x)
	}
	return out, rows.Err()
}

// reprioritize recomputes the priority, rationale, threat intelligence and
// automatic due date of unresolved findings: of the artifacts given, or all.
func (m *Module) reprioritize(ctx context.Context, artifacts []string) error {
	g, err := m.governance(ctx)
	if err != nil {
		return err
	}
	exposed, err := m.exposures(ctx, g)
	if err != nil {
		return err
	}
	findings, err := m.findingSignals(ctx, artifacts, false)
	if err != nil {
		return err
	}
	batch := &pgx.Batch{}
	for _, x := range findings {
		if e := exposed[x.artifact]; e != nil {
			x.s.Running, x.s.Published, x.s.Host, x.s.InUse, x.s.Where = e.running, e.published, e.host, e.inUse, strings.Join(e.where, ", ")
			x.s.Criticality, x.s.CriticalityOf = e.criticality, e.of
			x.s.Ingress, x.s.IngressIncomplete = e.ingress, e.incomplete
		}
		score, bucket, factors := prioritize(x.s)
		raw, _ := json.Marshal(factors)
		dueAt := x.firstSeen.AddDate(0, 0, g.SLA[bucket])
		level := ""
		if x.s.Ingress != nil {
			level = x.s.Ingress.Level
		}
		batch.Queue(`UPDATE vuln_findings SET priority=$2,bucket=$3,rationale=$4,kev=$5,epss=$6,due_at=CASE WHEN due_manual THEN due_at ELSE $7 END,ingress=$8 WHERE id=$1`,
			x.id, score, bucket, raw, x.s.KEV, x.epss, dueAt, level)
	}
	if batch.Len() == 0 {
		return nil
	}
	return m.DB.SendBatch(ctx, batch).Close()
}

// rank orders buckets: P1 is 4, P4 is 1.
func bucketRank(b string) int {
	i := slices.Index(Buckets, b)
	if i < 0 {
		return 0
	}
	return len(Buckets) - i
}
