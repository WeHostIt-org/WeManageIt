package secanalytics

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/compliance"
)

// assessSchema is phase SA4: configuration assessment. sec_assess_hosts
// holds each Server's choices (off until turned on: which packs, how
// often) and its last run's summary; sec_assess_history one score a day
// per Server, for the trend. The checks, their results and findings, and
// exceptions are Compliance's (compliance_scans, compliance_results,
// compliance_findings and compliance_waivers): a pack is a Compliance
// benchmark, so nothing here forks them.
const assessSchema = `
CREATE TABLE sec_assess_hosts(
 environment_id uuid PRIMARY KEY REFERENCES environments(id) ON DELETE CASCADE,
 enabled boolean NOT NULL DEFAULT false, packs jsonb NOT NULL DEFAULT '[]', every_hours integer NOT NULL DEFAULT 24,
 version integer NOT NULL DEFAULT 0, updated_at timestamptz, updated_by text NOT NULL DEFAULT '',
 state text NOT NULL DEFAULT '', message text NOT NULL DEFAULT '', checked_at timestamptz, took_ms integer NOT NULL DEFAULT 0,
 score real, passed integer NOT NULL DEFAULT 0, failed integer NOT NULL DEFAULT 0, waived integer NOT NULL DEFAULT 0,
 errors integer NOT NULL DEFAULT 0, failed_critical integer NOT NULL DEFAULT 0, failed_high integer NOT NULL DEFAULT 0);
CREATE TABLE sec_assess_history(
 environment_id uuid NOT NULL REFERENCES environments(id) ON DELETE CASCADE, day date NOT NULL,
 score real, passed integer NOT NULL DEFAULT 0, failed integer NOT NULL DEFAULT 0, waived integer NOT NULL DEFAULT 0,
 errors integer NOT NULL DEFAULT 0, PRIMARY KEY(environment_id, day));
INSERT INTO module_migrations VALUES('secanalytics',4);`

// AssessRight lets its holder turn configuration assessment on or off on
// the Servers they may change, choose its packs and run it.
const AssessRight = "assessments.run"

// Assessor runs configuration assessment packs and reads their results
// (the compliance module); nil leaves configuration assessment off.
type Assessor interface {
	AssessServer(ctx context.Context, environmentID string, packs []string, out io.Writer) error
	PackResults(ctx context.Context, environmentID string, packs []string) ([]compliance.PackResult, error)
	RequestAssessmentWaiver(r *http.Request, in compliance.AssessmentWaiverInput) (compliance.Waiver, error)
}

// AssessConfig is a Server's configuration assessment choices.
type AssessConfig struct {
	EnvironmentID string `json:"environmentId"`
	Enabled       bool   `json:"enabled"`
	// Packs are the configuration assessment packs run (compliance
	// benchmarks sca-*); empty runs every pack.
	Packs []string `json:"packs"`
	// EveryHours is how often the Server is assessed (1-168).
	EveryHours int        `json:"everyHours"`
	Version    int        `json:"version"`
	UpdatedAt  *time.Time `json:"updatedAt,omitempty"`
	UpdatedBy  string     `json:"updatedBy,omitempty"`
}

func (c *AssessConfig) normalize() {
	if c.EveryHours == 0 {
		c.EveryHours = 24
	}
	if c.Packs == nil {
		c.Packs = []string{}
	}
	seen := []string{}
	for _, p := range c.Packs {
		if p = strings.TrimSpace(p); p != "" && !slices.Contains(seen, p) {
			seen = append(seen, p)
		}
	}
	slices.Sort(seen)
	c.Packs = seen
}

func (c AssessConfig) validate() error {
	if c.EveryHours < 1 || c.EveryHours > 168 {
		return errors.New("Assess a Server every 1 to 168 hours")
	}
	for _, p := range c.Packs {
		if !slices.Contains(compliance.AssessmentPacks, p) {
			return fmt.Errorf("Unknown pack %s", p)
		}
	}
	return nil
}

// packsOf is the packs a run covers: the chosen ones, or every pack.
func (c AssessConfig) packsOf() []string {
	if len(c.Packs) == 0 {
		return slices.Clone(compliance.AssessmentPacks)
	}
	return c.Packs
}

// AssessSettings are configuration assessment's settings, kept in the
// settings table under "assessments".
type AssessSettings struct {
	// Stopped is the kill switch: no Server is assessed, on schedule or by
	// hand.
	Stopped bool `json:"stopped"`
	// Concurrency is how many Servers are assessed at once (1-8).
	Concurrency int `json:"concurrency"`
	Version     int `json:"version"`
}

func readAssessSettings(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}) (AssessSettings, error) {
	s := AssessSettings{Concurrency: 2}
	var raw []byte
	err := q.QueryRow(ctx, `SELECT value FROM settings WHERE key='assessments'`).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	if json.Unmarshal(raw, &s) != nil {
		return AssessSettings{Concurrency: 2}, nil
	}
	if s.Concurrency < 1 || s.Concurrency > 8 {
		s.Concurrency = 2
	}
	return s, nil
}

func readAssess(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, env string) (AssessConfig, error) {
	c := AssessConfig{EnvironmentID: env}
	var packs []byte
	err := q.QueryRow(ctx, `SELECT enabled,packs,every_hours,version,updated_at,updated_by FROM sec_assess_hosts WHERE environment_id::text=$1`, env).
		Scan(&c.Enabled, &packs, &c.EveryHours, &c.Version, &c.UpdatedAt, &c.UpdatedBy)
	if errors.Is(err, pgx.ErrNoRows) {
		c.normalize()
		return c, nil
	}
	if err != nil {
		return c, err
	}
	_ = json.Unmarshal(packs, &c.Packs)
	c.normalize()
	return c, nil
}

// severityWeight is Compliance's: a score is the weighted share of passing
// checks (docs/COMPLIANCE.md, Scores).
var severityWeight = map[string]float64{"critical": 10, "high": 5, "medium": 3, "low": 1, "info": 0}

// Tally sums a run's pack results: waived failures count as neither passed
// nor failed, as in Compliance's effective score; checks that do not apply
// or could not be evaluated are left out. Score is nil when nothing counted.
type Tally struct {
	Score          *float64 `json:"score"`
	Passed         int      `json:"passed"`
	Failed         int      `json:"failed"`
	Waived         int      `json:"waived"`
	Errors         int      `json:"errors"`
	NotApplicable  int      `json:"notApplicable"`
	FailedCritical int      `json:"failedCritical"`
	FailedHigh     int      `json:"failedHigh"`
}

func tally(packs []compliance.PackResult) Tally {
	var t Tally
	var good, all float64
	for _, p := range packs {
		for _, c := range p.Checks {
			w := severityWeight[c.Severity]
			switch {
			case c.Status == "pass":
				t.Passed++
				good += w
				all += w
			case (c.Status == "fail" || c.Status == "warn") && c.Waived():
				t.Waived++
			case c.Status == "fail" || c.Status == "warn":
				t.Failed++
				all += w
				switch c.Severity {
				case "critical":
					t.FailedCritical++
				case "high":
					t.FailedHigh++
				}
			case c.Status == "error":
				t.Errors++
			default:
				t.NotApplicable++
			}
		}
	}
	if all > 0 {
		s := math.Round(good/all*1000) / 10
		t.Score = &s
	}
	return t
}

// assessEligible lists the Servers configuration assessment can reach: an
// agent with host management on.
const assessEligible = fimEligible

// assessDue starts the Servers whose next assessment is due, within the
// settings' concurrency.
func (m *Module) assessDue(ctx context.Context) {
	s, err := readAssessSettings(ctx, m.DB)
	if err != nil || s.Stopped {
		return
	}
	busy := 0
	m.assessing.Range(func(any, any) bool { busy++; return true })
	if busy >= s.Concurrency {
		return
	}
	now := m.now().UTC()
	rows, err := m.DB.Query(ctx, `SELECT t.id FROM (`+assessEligible+`) t(id,name,agent) JOIN sec_assess_hosts h ON h.environment_id::text=t.id
 WHERE h.enabled AND (h.checked_at IS NULL OR h.checked_at < $1::timestamptz - make_interval(hours => h.every_hours))
 ORDER BY h.checked_at NULLS FIRST LIMIT $2`, now, s.Concurrency-busy)
	if err != nil {
		return
	}
	var list []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			list = append(list, id)
		}
	}
	rows.Close()
	for _, env := range list {
		// Claim it, so it is not picked again while it runs.
		if _, err := m.DB.Exec(ctx, `UPDATE sec_assess_hosts SET checked_at=$2 WHERE environment_id::text=$1`, env, now); err != nil {
			continue
		}
		go func(env string) {
			if _, err := m.assessOne(ctx, env); err != nil && ctx.Err() == nil {
				slog.WarnContext(ctx, "Configuration assessment failed", "server", env, "error", err)
			}
		}(env)
	}
}

// assessOne assesses one Server with its chosen packs and records the
// summary and the day's score. Read-only on the Server: the agent sends
// facts from its fixed vocabulary, and nothing is changed.
func (m *Module) assessOne(ctx context.Context, env string) (Tally, error) {
	if m.Assess == nil {
		return Tally{}, errors.New("Configuration assessment is not available here")
	}
	if _, busy := m.assessing.LoadOrStore(env, true); busy {
		return Tally{}, errors.New("An assessment of this Server is under way")
	}
	defer m.assessing.Delete(env)
	cfg, err := readAssess(ctx, m.DB, env)
	if err != nil {
		return Tally{}, err
	}
	started := m.now()
	c, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	packs := cfg.packsOf()
	var out strings.Builder
	runErr := m.Assess.AssessServer(c, env, packs, &out)
	took := int(m.now().Sub(started) / time.Millisecond)
	results, err := m.Assess.PackResults(ctx, env, packs)
	if err != nil {
		return Tally{}, err
	}
	t := tally(results)
	state, msg := "ok", ""
	switch {
	case runErr != nil:
		state, msg = "failed", runErr.Error()
	case t.Errors > 0:
		state, msg = "partial", fmt.Sprintf("%d checks could not be evaluated", t.Errors)
	}
	if len(msg) > 500 {
		msg = msg[:500]
	}
	now := m.now().UTC()
	if _, err = m.DB.Exec(ctx, `UPDATE sec_assess_hosts SET state=$2,message=$3,checked_at=$4,took_ms=$5,score=$6,passed=$7,failed=$8,waived=$9,errors=$10,
 failed_critical=$11,failed_high=$12 WHERE environment_id::text=$1`, env, state, msg, now, took, t.Score, t.Passed, t.Failed, t.Waived, t.Errors,
		t.FailedCritical, t.FailedHigh); err != nil {
		return t, err
	}
	if runErr == nil {
		_, err = m.DB.Exec(ctx, `INSERT INTO sec_assess_history(environment_id,day,score,passed,failed,waived,errors) VALUES($1::uuid,$2::date,$3,$4,$5,$6,$7)
 ON CONFLICT(environment_id,day) DO UPDATE SET score=EXCLUDED.score,passed=EXCLUDED.passed,failed=EXCLUDED.failed,waived=EXCLUDED.waived,errors=EXCLUDED.errors`,
			env, now.Format("2006-01-02"), t.Score, t.Passed, t.Failed, t.Waived, t.Errors)
	}
	return t, err
}
