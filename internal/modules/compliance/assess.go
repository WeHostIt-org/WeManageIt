package compliance

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
)

// AssessmentPacks are the configuration assessment packs (Security
// analytics phase SA4, docs/ASSESSMENTS.md): built-in benchmarks of server
// checks in catalog/checks-assessment.yaml. Security analytics runs them on
// the Servers where configuration assessment is on; their results are
// ordinary compliance scans and findings, so scores, frameworks, waivers
// and alerts apply to them as to any benchmark.
var AssessmentPacks = []string{"sca-ssh", "sca-kernel", "sca-docker", "sca-sudo", "sca-files", "sca-time", "sca-audit", "sca-windows"}

// PackInfo describes a pack.
type PackInfo struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Checks int    `json:"checks"`
}

// Packs lists the configuration assessment packs, in order.
func Packs() []PackInfo {
	out := []PackInfo{}
	for _, id := range AssessmentPacks {
		if i := slices.IndexFunc(builtin.Benchmarks, func(b Benchmark) bool { return b.ID == id }); i >= 0 {
			b := builtin.Benchmarks[i]
			out = append(out, PackInfo{ID: b.ID, Name: strings.TrimPrefix(b.Name, "Assessment: "), Checks: len(b.Checks)})
		}
	}
	return out
}

// AssessServer runs configuration assessment packs on one server, through
// its agent's read-only facts: only those benchmarks, and nothing else a
// compliance scan of the server does (no container benchmarks, host
// baseline, continuous policies or tools, and the facts are not kept for
// policies, since they are only the packs' families).
func (m *Module) AssessServer(ctx context.Context, environmentID string, packs []string, out io.Writer) error {
	for _, p := range packs {
		if !slices.Contains(AssessmentPacks, p) {
			return fmt.Errorf("unknown pack %s", p)
		}
	}
	if m.Facts == nil {
		return errors.New("Server agents are unavailable")
	}
	server := m.describe(ctx, ServerKey(environmentID))
	agent, err := m.agentOf(ctx, environmentID)
	if err != nil {
		return err
	}
	benches := []Benchmark{}
	for _, id := range packs {
		b, err := m.benchmark(ctx, id)
		if err != nil {
			return err
		}
		benches = append(benches, b)
	}
	benches = m.forSystem(ctx, environmentID, benches)
	if len(benches) == 0 {
		fmt.Fprintf(out, "None of the packs is about the system of %s.\n", server.Name)
		return nil
	}
	need := families(benches)
	fmt.Fprintf(out, "Collecting %s from %s.\n", strings.Join(need, ", "), server.Name)
	facts, err := m.Facts(ctx, agent, agentprotocol.FactsRequest{Families: need})
	if err != nil {
		for _, b := range benches {
			_, _ = m.storeScan(ctx, "", "", b, server, "", "", "", nil, nil, err)
		}
		return err
	}
	if facts.Facts == nil {
		facts.Facts = map[string]any{}
	}
	if facts.Errors == nil {
		facts.Errors = map[string]string{}
	}
	if d, ok := facts.Facts["docker"]; ok {
		facts.Facts["docker"] = redactConfig(d)
	}
	values := integers(redactValue(facts.Facts)).(map[string]any)
	digest := digestOf(values)
	for _, b := range benches {
		results := m.runBenchmark(ctx, b, values, facts.Errors, nil, server)
		if _, err := m.storeScan(ctx, "", "", b, server, "wemanageit-agent", facts.AgentVersion, digest, nil, results, nil); err != nil {
			return err
		}
		fmt.Fprintf(out, "%s on %s: %s\n", b.Name, server.Name, summarize(results))
	}
	return nil
}

// PackCheck is one check's latest result on a server, with its finding's
// state and any waiver.
type PackCheck struct {
	Check     string `json:"checkId"`
	Title     string `json:"title"`
	Severity  string `json:"severity"`
	Status    string `json:"status"`
	Rationale string `json:"rationale,omitempty"`
	// Fix is advice only: nothing runs from configuration assessment.
	Fix           string     `json:"fix,omitempty"`
	Evidence      any        `json:"evidence,omitempty"`
	FindingID     string     `json:"findingId,omitempty"`
	FindingState  string     `json:"findingState,omitempty"`
	WaiverID      string     `json:"waiverId,omitempty"`
	WaiverStatus  string     `json:"waiverStatus,omitempty"`
	WaiverExpires *time.Time `json:"waiverExpires,omitempty"`
}

// Waived says whether a failing check's finding is covered by a waiver.
func (c PackCheck) Waived() bool { return c.FindingState == "waived" }

// PackResult is a pack's latest results on a server: the checks of its
// last scan that finished, and how the last attempt went.
type PackResult struct {
	Pack      string      `json:"pack"`
	Name      string      `json:"name"`
	Status    string      `json:"status"`
	Error     string      `json:"error,omitempty"`
	ScannedAt *time.Time  `json:"scannedAt"`
	Checks    []PackCheck `json:"checks"`
}

// PackResults reads a server's latest results of the packs.
func (m *Module) PackResults(ctx context.Context, environmentID string, packs []string) ([]PackResult, error) {
	asset := ServerKey(environmentID)
	out := []PackResult{}
	byPack := map[string]int{}
	for _, info := range Packs() {
		if slices.Contains(packs, info.ID) {
			byPack[info.ID] = len(out)
			out = append(out, PackResult{Pack: info.ID, Name: info.Name, Status: "never", Checks: []PackCheck{}})
		}
	}
	// The last attempt of each pack.
	rows, err := m.DB.Query(ctx, `SELECT DISTINCT ON (benchmark_id) benchmark_id,status,error,started_at FROM compliance_scans
 WHERE asset=$1 AND benchmark_id=ANY($2) ORDER BY benchmark_id,started_at DESC`, asset, packs)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id, status, msg string
		var at time.Time
		if err := rows.Scan(&id, &status, &msg, &at); err != nil {
			rows.Close()
			return nil, err
		}
		if i, ok := byPack[id]; ok {
			out[i].Status, out[i].Error, out[i].ScannedAt = status, msg, &at
		}
	}
	rows.Close()
	// The checks of the last scan of each pack that finished.
	rows, err = m.DB.Query(ctx, `WITH latest AS (SELECT DISTINCT ON (benchmark_id) id,benchmark_id FROM compliance_scans
 WHERE asset=$1 AND benchmark_id=ANY($2) AND status IN ('done','partial') ORDER BY benchmark_id,started_at DESC)
 SELECT l.benchmark_id,r.check_id,COALESCE(c.title,r.check_id),COALESCE(c.severity,'low'),r.status,COALESCE(c.rationale,''),COALESCE(c.fix->>'text',''),r.evidence,
  COALESCE(f.id::text,''),COALESCE(f.state,''),COALESCE(w.id::text,''),
  COALESCE(CASE WHEN w.status='active' AND w.expires_at<now() THEN 'expired' ELSE w.status END,''),w.expires_at
 FROM latest l JOIN compliance_results r ON r.scan_id=l.id LEFT JOIN compliance_checks c ON c.id=r.check_id
 LEFT JOIN compliance_findings f ON f.check_id=r.check_id AND f.asset=$1 AND f.key=''
 LEFT JOIN compliance_waivers w ON w.id=f.waiver_id`, asset, packs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var pack string
		var c PackCheck
		var evidence []byte
		if err := rows.Scan(&pack, &c.Check, &c.Title, &c.Severity, &c.Status, &c.Rationale, &c.Fix, &evidence, &c.FindingID, &c.FindingState,
			&c.WaiverID, &c.WaiverStatus, &c.WaiverExpires); err != nil {
			return nil, err
		}
		if len(evidence) > 0 && string(evidence) != "{}" && string(evidence) != "null" {
			_ = json.Unmarshal(evidence, &c.Evidence)
			// Stored evidence was redacted when it was recorded; it is
			// masked again in case the rules have grown since.
			c.Evidence = redactValue(c.Evidence)
		}
		if i, ok := byPack[pack]; ok {
			out[i].Checks = append(out[i].Checks, c)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		order := map[string]int{}
		if b, ok := lookupBenchmark(out[i].Pack); ok {
			for n, id := range b.Checks {
				order[id] = n
			}
		}
		slices.SortStableFunc(out[i].Checks, func(a, b PackCheck) int { return order[a.Check] - order[b.Check] })
	}
	return out, nil
}

func lookupBenchmark(id string) (Benchmark, bool) {
	i := slices.IndexFunc(builtin.Benchmarks, func(b Benchmark) bool { return b.ID == id })
	if i < 0 {
		return Benchmark{}, false
	}
	return builtin.Benchmarks[i], true
}

// AssessmentWaiverInput asks for an exception to configuration assessment
// checks on one server: a compliance waiver of those findings.
type AssessmentWaiverInput struct {
	EnvironmentID string    `json:"environmentId"`
	Checks        []string  `json:"checks"`
	Reason        string    `json:"reason"`
	Kind          string    `json:"kind"`
	Owner         string    `json:"ownerId,omitempty"`
	ExpiresAt     time.Time `json:"expiresAt"`
}

// RequestAssessmentWaiver asks for a waiver of a server's assessment
// checks as the person making r, under Compliance's rules: an owner, a
// reason, an expiry within the limits, and an approval for high and
// critical ones. Audited as compliance.waiver.request.
func (m *Module) RequestAssessmentWaiver(r *http.Request, in AssessmentWaiverInput) (Waiver, error) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	if in.EnvironmentID == "" || len(in.Checks) == 0 || len(in.Checks) > 50 {
		return Waiver{}, errors.New("Name the Server and 1 to 50 checks")
	}
	if in.Kind == "admission" {
		return Waiver{}, errors.New("The kind is accept, compensating or false-positive")
	}
	packChecks := []string{}
	for _, id := range AssessmentPacks {
		if b, ok := lookupBenchmark(id); ok {
			packChecks = append(packChecks, b.Checks...)
		}
	}
	w := WaiverInput{Reason: in.Reason, Kind: in.Kind, Owner: in.Owner, ExpiresAt: in.ExpiresAt}
	for _, c := range in.Checks {
		if !slices.Contains(packChecks, c) {
			return Waiver{}, fmt.Errorf("Unknown check %s", c)
		}
		w.Scope.Items = append(w.Scope.Items, WaiverItem{Check: c, Asset: ServerKey(in.EnvironmentID)})
	}
	if w.Owner == "" {
		w.Owner = u.ID
	}
	s, err := m.Settings(ctx)
	if err != nil {
		return Waiver{}, err
	}
	severity, err := m.validateWaiver(ctx, &w, s, reachOf(r))
	if err != nil {
		return Waiver{}, err
	}
	// The waiver's severity is the highest of its checks'.
	for _, c := range in.Checks {
		if ch, ok := lookupCheck(c); ok && severityRank[ch.Severity] > severityRank[severity] {
			severity = ch.Severity
		}
	}
	// validateWaiver checked the expiry before the checks raised the
	// severity: a critical waiver keeps the shorter limit.
	if severity == "critical" && w.ExpiresAt.After(m.now().Add(time.Duration(s.Waivers.MaxCriticalDays)*24*time.Hour+time.Hour)) {
		return Waiver{}, fmt.Errorf("A critical waiver expires within %d days", s.Waivers.MaxCriticalDays)
	}
	wv, err := m.createWaiver(ctx, w, severity, u, "", "")
	if err != nil {
		return Waiver{}, err
	}
	platform.Audit(m.DB, r, "compliance.waiver.request", wv.ID, "success")
	return wv, nil
}

// ExpireWaivers ends waivers past their expiry and reopens their findings.
// Compliance's own loop does it every minute; an edition that runs
// configuration assessment without the Compliance pages calls it instead.
func (m *Module) ExpireWaivers(ctx context.Context) { m.expireWaivers(ctx) }
