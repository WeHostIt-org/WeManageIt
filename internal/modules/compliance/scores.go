package compliance

import (
	"context"
	"math"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"

	"wemanageit/internal/platform"
)

// weights of a check's severity in weighted scores (design §4.4).
var weights = map[string]float64{"critical": 10, "high": 5, "medium": 3, "low": 1, "info": 0}

// row is the latest status of one check on one asset.
type row struct {
	asset, environment, check, status, severity string
	waived                                      bool
}

// Score is a pass rate: effective counts waived findings as neither pass
// nor failure, raw counts them as failures. Scores are 0–100, or nil when
// nothing was checked.
type Score struct {
	Effective *float64 `json:"effective"`
	Raw       *float64 `json:"raw"`
	Passed    int      `json:"passed"`
	Failed    int      `json:"failed"`
	Waived    int      `json:"waived"`
	NA        int      `json:"na"`
	Errors    int      `json:"errors"`
	Assets    int      `json:"assets"`
}

type tally struct {
	passed, failed, waived, na, errors int
	wPass, wFail, wWaived              float64
}

func (t *tally) add(r row) {
	w := weights[r.severity]
	switch {
	case r.status == "pass":
		t.passed++
		t.wPass += w
	case (r.status == "fail" || r.status == "warn") && r.waived:
		t.waived++
		t.wWaived += w
	case r.status == "fail" || r.status == "warn":
		t.failed++
		t.wFail += w
	case r.status == "error":
		t.errors++
	default:
		t.na++
	}
}

func pct(num, den float64) *float64 {
	if den == 0 {
		return nil
	}
	v := math.Round(num/den*1000) / 10
	return &v
}

func (t tally) effective() *float64 { return pct(t.wPass, t.wPass+t.wFail) }
func (t tally) raw() *float64       { return pct(t.wPass, t.wPass+t.wFail+t.wWaived) }

// latestRows reads the latest status of every check on every asset: the
// newest finished scan per asset and benchmark.
func (m *Module) latestRows(ctx context.Context) ([]row, error) {
	rows, err := m.DB.Query(ctx, `WITH latest AS (SELECT DISTINCT ON (asset,benchmark_id) id,asset,COALESCE(environment_id::text,'') env FROM compliance_scans
 WHERE status IN ('done','partial') ORDER BY asset,benchmark_id,started_at DESC)
 SELECT l.asset,l.env,r.check_id,r.status,COALESCE(c.severity,p.severity,'medium'),
 EXISTS(SELECT 1 FROM compliance_findings f WHERE f.check_id=r.check_id AND f.asset=l.asset AND f.state='waived')
 FROM latest l JOIN compliance_results r ON r.scan_id=l.id LEFT JOIN compliance_checks c ON c.id=r.check_id
 LEFT JOIN compliance_policies p ON 'policy.'||p.id::text=r.check_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []row{}
	for rows.Next() {
		var r row
		if err = rows.Scan(&r.asset, &r.environment, &r.check, &r.status, &r.severity, &r.waived); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// mappings reads which frameworks each check (and policy) maps to.
func (m *Module) mappings(ctx context.Context) (map[string][]ControlRef, error) {
	out := map[string][]ControlRef{}
	rows, err := m.DB.Query(ctx, `SELECT check_id,framework_id,control,strength FROM compliance_check_controls
 UNION ALL SELECT 'policy.'||p.id::text,c->>'framework',c->>'control',COALESCE(c->>'strength','partial') FROM compliance_policies p, jsonb_array_elements(p.controls) c`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var check string
		var c ControlRef
		if err = rows.Scan(&check, &c.Framework, &c.Control, &c.Strength); err != nil {
			return nil, err
		}
		out[check] = append(out[check], c)
	}
	return out, rows.Err()
}

func mappedTo(maps map[string][]ControlRef, check, framework string) bool {
	if framework == "" {
		return true
	}
	for _, c := range maps[check] {
		if c.Framework == framework {
			return true
		}
	}
	return false
}

// aggregate scores a set of rows: per asset, then the mean of asset scores.
func aggregate(rows []row) Score {
	perAsset := map[string]*tally{}
	total := tally{}
	for _, r := range rows {
		t := perAsset[r.asset]
		if t == nil {
			t = &tally{}
			perAsset[r.asset] = t
		}
		t.add(r)
		total.add(r)
	}
	s := Score{Passed: total.passed, Failed: total.failed, Waived: total.waived, NA: total.na, Errors: total.errors, Assets: len(perAsset)}
	var effSum, rawSum float64
	var effN, rawN int
	for _, t := range perAsset {
		if e := t.effective(); e != nil {
			effSum += *e
			effN++
		}
		if r := t.raw(); r != nil {
			rawSum += *r
			rawN++
		}
	}
	if effN > 0 {
		v := math.Round(effSum/float64(effN)*10) / 10
		s.Effective = &v
	}
	if rawN > 0 {
		v := math.Round(rawSum/float64(rawN)*10) / 10
		s.Raw = &v
	}
	return s
}

// scope is what a score covers.
type scopeFilter struct {
	asset, environment, project, framework string
}

func (m *Module) filterRows(ctx context.Context, rows []row, f scopeFilter, maps map[string][]ControlRef, reach platform.Reach) []row {
	out := []row{}
	projects := map[string]string{}
	for _, r := range rows {
		if !visible(reach, r.asset, r.environment) {
			continue
		}
		if f.asset != "" && r.asset != f.asset {
			continue
		}
		if f.environment != "" && r.environment != f.environment {
			continue
		}
		if f.project != "" {
			p, ok := projects[r.asset]
			if !ok {
				p = m.describe(ctx, r.asset).Project
				projects[r.asset] = p
			}
			if !strings.EqualFold(p, f.project) {
				continue
			}
		}
		if !mappedTo(maps, r.check, f.framework) {
			continue
		}
		out = append(out, r)
	}
	return out
}

// snapshot writes today's scores for every scope (run daily by the
// background loop, and after scans so the trend's last point is current).
func (m *Module) snapshot(ctx context.Context) error {
	rows, err := m.latestRows(ctx)
	if err != nil {
		return err
	}
	maps, err := m.mappings(ctx)
	if err != nil {
		return err
	}
	frameworks := []string{""}
	frows, err := m.DB.Query(ctx, `SELECT id FROM compliance_frameworks ORDER BY id`)
	if err != nil {
		return err
	}
	for frows.Next() {
		var id string
		if frows.Scan(&id) == nil {
			frameworks = append(frameworks, id)
		}
	}
	frows.Close()
	scopes := map[string][]row{"global": rows}
	for _, r := range rows {
		scopes["asset:"+r.asset] = append(scopes["asset:"+r.asset], r)
		if r.environment != "" {
			scopes["environment:"+r.environment] = append(scopes["environment:"+r.environment], r)
		}
	}
	projects := map[string]string{}
	for _, r := range rows {
		p, ok := projects[r.asset]
		if !ok {
			p = strings.ToLower(m.describe(ctx, r.asset).Project)
			projects[r.asset] = p
		}
		if p != "" {
			scopes["project:"+p] = append(scopes["project:"+p], r)
		}
	}
	day := m.now().UTC().Format("2006-01-02")
	for scope, list := range scopes {
		for _, fw := range frameworks {
			sub := list
			if fw != "" {
				sub = []row{}
				for _, r := range list {
					if mappedTo(maps, r.check, fw) {
						sub = append(sub, r)
					}
				}
				if len(sub) == 0 {
					continue
				}
			}
			s := aggregate(sub)
			eff, raw := -1.0, -1.0
			if s.Effective != nil {
				eff = *s.Effective
			}
			if s.Raw != nil {
				raw = *s.Raw
			}
			if _, err = m.DB.Exec(ctx, `INSERT INTO compliance_scores(day,scope,framework_id,passed,failed,waived,na,weighted_score,raw_score) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)
 ON CONFLICT(day,scope,framework_id) DO UPDATE SET passed=excluded.passed,failed=excluded.failed,waived=excluded.waived,na=excluded.na,weighted_score=excluded.weighted_score,raw_score=excluded.raw_score`,
				day, scope, fw, s.Passed, s.Failed, s.Waived, s.NA, eff, raw); err != nil {
				return err
			}
		}
	}
	return nil
}

// ScorePoint is one day of a score's history.
type ScorePoint struct {
	Day       string   `json:"day"`
	Effective *float64 `json:"effective"`
	Raw       *float64 `json:"raw"`
	Passed    int      `json:"passed"`
	Failed    int      `json:"failed"`
	Waived    int      `json:"waived"`
}

func (m *Module) scores(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	ctx := r.Context()
	q := r.URL.Query()
	scope := q.Get("scope")
	if scope == "" {
		scope = "global"
	}
	reach := reachOf(r)
	kind, id, _ := strings.Cut(scope, ":")
	switch kind {
	case "asset":
		if !visible(reach, id, "") {
			platform.Error(w, 404, "Asset not found")
			return
		}
	case "environment":
		if !reach("server", id) {
			platform.Error(w, 404, "Server not found")
			return
		}
	case "global", "project":
		// Restricted people see trends recomputed on what they may see:
		// the stored history is for everything, so it is withheld.
		if !platform.Everything(reach) {
			platform.JSON(w, 200, []ScorePoint{})
			return
		}
	default:
		platform.Error(w, 400, "scope is global, asset:<key>, environment:<id> or project:<name>")
		return
	}
	from := m.now().AddDate(0, 0, -90)
	if v, err := time.Parse("2006-01-02", q.Get("from")); err == nil {
		from = v
	}
	to := m.now()
	if v, err := time.Parse("2006-01-02", q.Get("to")); err == nil {
		to = v
	}
	if to.Sub(from) > 2*366*24*time.Hour {
		platform.Error(w, 400, "Ask for at most two years")
		return
	}
	rows, err := m.DB.Query(ctx, `SELECT day::text,weighted_score,raw_score,passed,failed,waived FROM compliance_scores WHERE scope=$1 AND framework_id=$2 AND day BETWEEN $3 AND $4 ORDER BY day`,
		strings.ToLower(scope), q.Get("framework"), from.Format("2006-01-02"), to.Format("2006-01-02"))
	if err != nil {
		platform.Error(w, 500, "Could not load scores")
		return
	}
	defer rows.Close()
	out := []ScorePoint{}
	for rows.Next() {
		var p ScorePoint
		var eff, raw float64
		if rows.Scan(&p.Day, &eff, &raw, &p.Passed, &p.Failed, &p.Waived) == nil {
			if eff >= 0 {
				p.Effective = &eff
			}
			if raw >= 0 {
				p.Raw = &raw
			}
			out = append(out, p)
		}
	}
	platform.JSON(w, 200, out)
}

// Overview is the Compliance page's first tab.
type Overview struct {
	Score        Score            `json:"score"`
	Basis        ScoreBasis       `json:"basis"`
	Frameworks   []FrameworkScore `json:"frameworks"`
	Environments []GroupScore     `json:"environments"`
	Projects     []GroupScore     `json:"projects"`
	Lowest       []GroupScore     `json:"lowestAssets"`
	Open         map[string]int   `json:"open"`
	Drift        map[string]int   `json:"drift"`
	NewThisWeek  int              `json:"newThisWeek"`
	Expiring     []Waiver         `json:"waiversExpiring"`
	Blocked7d    int              `json:"blockedLast7Days"`
	Pending      int              `json:"pendingApprovals"`
	LastScans    []Scan           `json:"lastScans"`
}

// ScoreBasis is what a score rests on, for the assets the caller may see.
// Eligible are the servers, clusters and endpoints that scans can reach;
// Assessed are those of them with results. Other are assets scored with
// their server, such as containers.
type ScoreBasis struct {
	Eligible   int        `json:"eligible"`
	Assessed   int        `json:"assessed"`
	Other      int        `json:"other"`
	Checks     int        `json:"checks"`
	Benchmarks []string   `json:"benchmarks"`
	Oldest     *time.Time `json:"oldestScan"`
	Newest     *time.Time `json:"newestScan"`
}

// basis says what the scored rows rest on.
func (m *Module) basis(ctx context.Context, rows []row, reach platform.Reach) (ScoreBasis, error) {
	out := ScoreBasis{Benchmarks: []string{}}
	scored, checks := map[string]bool{}, map[string]bool{}
	for _, r := range rows {
		scored[r.asset], checks[r.check] = true, true
	}
	out.Checks = len(checks)
	for _, kind := range []string{"server", "k8s-cluster", "endpoint"} {
		keys, err := m.assetsOfKind(ctx, kind)
		if err != nil {
			return out, err
		}
		for _, key := range keys {
			if visible(reach, key, "") && !scored[key] {
				out.Eligible++
			}
		}
	}
	for key := range scored {
		switch kindOf(key) {
		case "server", "k8s-cluster", "endpoint":
			out.Assessed++
		default:
			out.Other++
		}
	}
	// An asset with results counts as eligible even if scans no longer
	// reach it: the score still holds its last results.
	out.Eligible += out.Assessed
	list, err := m.DB.Query(ctx, `SELECT l.asset,COALESCE(b.name,l.benchmark_id),l.started_at FROM (SELECT DISTINCT ON (asset,benchmark_id) asset,benchmark_id,started_at
 FROM compliance_scans WHERE status IN ('done','partial') ORDER BY asset,benchmark_id,started_at DESC) l LEFT JOIN compliance_benchmarks b ON b.id=l.benchmark_id`)
	if err != nil {
		return out, err
	}
	defer list.Close()
	for list.Next() {
		var asset, name string
		var at time.Time
		if err = list.Scan(&asset, &name, &at); err != nil {
			return out, err
		}
		if !scored[asset] {
			continue
		}
		if !slices.Contains(out.Benchmarks, name) {
			out.Benchmarks = append(out.Benchmarks, name)
		}
		if out.Oldest == nil || at.Before(*out.Oldest) {
			out.Oldest = &at
		}
		if out.Newest == nil || at.After(*out.Newest) {
			out.Newest = &at
		}
	}
	sort.Strings(out.Benchmarks)
	return out, list.Err()
}

// FrameworkScore is a framework's score and control counts.
type FrameworkScore struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Score    Score  `json:"score"`
	Controls int    `json:"controls"`
	Passing  int    `json:"passing"`
	Failing  int    `json:"failing"`
	Manual   int    `json:"manual"`
}

// GroupScore is the score of a server, project or asset.
type GroupScore struct {
	Key   string `json:"key"`
	Name  string `json:"name"`
	Score Score  `json:"score"`
}

func (m *Module) overview(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	ctx := r.Context()
	reach := reachOf(r)
	all, err := m.latestRows(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not load results")
		return
	}
	maps, err := m.mappings(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not load mappings")
		return
	}
	rows := m.filterRows(ctx, all, scopeFilter{}, maps, reach)
	out := Overview{Score: aggregate(rows), Frameworks: []FrameworkScore{}, Environments: []GroupScore{}, Projects: []GroupScore{}, Lowest: []GroupScore{},
		Open: map[string]int{}, Drift: map[string]int{}, Expiring: []Waiver{}, LastScans: []Scan{}}
	if out.Basis, err = m.basis(ctx, rows, reach); err != nil {
		platform.Error(w, 500, "Could not load what the score covers")
		return
	}
	fws, err := m.frameworkList(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not load frameworks")
		return
	}
	for _, fw := range fws {
		sub := []row{}
		for _, r := range rows {
			if mappedTo(maps, r.check, fw.ID) {
				sub = append(sub, r)
			}
		}
		fs := FrameworkScore{ID: fw.ID, Name: fw.Name, Score: aggregate(sub), Controls: len(fw.Controls)}
		states := controlStates(fw, sub, maps)
		for _, st := range states {
			switch st {
			case "passing":
				fs.Passing++
			case "failing":
				fs.Failing++
			case "manual":
				fs.Manual++
			}
		}
		out.Frameworks = append(out.Frameworks, fs)
	}
	byEnv, byProject, byAsset := map[string][]row{}, map[string][]row{}, map[string][]row{}
	for _, r := range rows {
		byAsset[r.asset] = append(byAsset[r.asset], r)
		if r.environment != "" {
			byEnv[r.environment] = append(byEnv[r.environment], r)
		}
	}
	names := map[string]AssetInfo{}
	for key := range byAsset {
		info := m.describe(ctx, key)
		names[key] = info
		if info.Project != "" {
			byProject[info.Project] = append(byProject[info.Project], byAsset[key]...)
		}
	}
	for env, list := range byEnv {
		out.Environments = append(out.Environments, GroupScore{Key: env, Name: m.describe(ctx, ServerKey(env)).Name, Score: aggregate(list)})
	}
	for p, list := range byProject {
		out.Projects = append(out.Projects, GroupScore{Key: p, Name: p, Score: aggregate(list)})
	}
	for key, list := range byAsset {
		out.Lowest = append(out.Lowest, GroupScore{Key: key, Name: names[key].Name, Score: aggregate(list)})
	}
	lower := func(list []GroupScore) {
		sort.Slice(list, func(i, j int) bool {
			a, b := list[i].Score.Effective, list[j].Score.Effective
			if a == nil || b == nil {
				return b == nil && a != nil
			}
			if *a != *b {
				return *a < *b
			}
			return list[i].Name < list[j].Name
		})
	}
	lower(out.Environments)
	lower(out.Projects)
	lower(out.Lowest)
	if len(out.Lowest) > 10 {
		out.Lowest = out.Lowest[:10]
	}
	frows, err := m.DB.Query(ctx, `SELECT asset,COALESCE(environment_id::text,''),severity,source,first_seen>now()-interval '7 days' FROM compliance_findings WHERE state='open'`)
	if err == nil {
		for frows.Next() {
			var asset, env, severity, source string
			var recent bool
			if frows.Scan(&asset, &env, &severity, &source, &recent) == nil && visible(reach, asset, env) {
				out.Open[severity]++
				if recent {
					out.NewThisWeek++
				}
			}
		}
		frows.Close()
	}
	drows, err := m.DB.Query(ctx, `SELECT detector,asset,COALESCE(environment_id::text,'') FROM compliance_drift WHERE resolved_at IS NULL`)
	if err == nil {
		for drows.Next() {
			var detector, asset, env string
			if drows.Scan(&detector, &asset, &env) == nil && visible(reach, asset, env) {
				out.Drift[detector]++
			}
		}
		drows.Close()
	}
	wrows, err := m.DB.Query(ctx, `SELECT `+waiverColumns+` FROM compliance_waivers w LEFT JOIN users u ON u.id=w.owner_id WHERE w.status='active' AND w.expires_at<now()+interval '14 days' ORDER BY w.expires_at`)
	if err == nil {
		for wrows.Next() {
			if wv, err := scanWaiver(wrows); err == nil && waiverVisible(reach, wv) {
				out.Expiring = append(out.Expiring, wv)
			}
		}
		wrows.Close()
	}
	_ = m.DB.QueryRow(ctx, `SELECT count(*) FROM compliance_admissions WHERE outcome='blocked' AND at>now()-interval '7 days'`).Scan(&out.Blocked7d)
	_ = m.DB.QueryRow(ctx, `SELECT (SELECT count(*) FROM compliance_admissions WHERE outcome='approval' AND approved_until IS NULL AND at>now()-interval '1 day')+(SELECT count(*) FROM compliance_waivers WHERE status='pending')+(SELECT count(*) FROM compliance_plans WHERE status='pending')`).Scan(&out.Pending)
	scans, err := m.listScans(ctx, "", "", 10, reach)
	if err == nil {
		out.LastScans = scans
	}
	platform.JSON(w, 200, out)
}

// controlStates decides each control's state over the rows: passing when
// every direct check passes on every asset, failing when any mapped check
// fails, manual for organisational controls, unknown otherwise.
func controlStates(fw Framework, rows []row, maps map[string][]ControlRef) map[string]string {
	out := map[string]string{}
	type acc struct{ direct, failed, passed bool }
	seen := map[string]*acc{}
	for _, r := range rows {
		for _, c := range maps[r.check] {
			if c.Framework != fw.ID {
				continue
			}
			a := seen[c.Control]
			if a == nil {
				a = &acc{}
				seen[c.Control] = a
			}
			if (r.status == "fail" || r.status == "warn") && !r.waived {
				a.failed = true
			}
			if r.status == "pass" {
				a.passed = true
				if c.Strength == "direct" {
					a.direct = true
				}
			}
		}
	}
	for _, ctl := range fw.Controls {
		a := seen[ctl.Control]
		switch {
		case ctl.Manual && a == nil:
			out[ctl.Control] = "manual"
		case a == nil:
			out[ctl.Control] = "unknown"
		case a.failed:
			out[ctl.Control] = "failing"
		case a.direct:
			out[ctl.Control] = "passing"
		case a.passed:
			out[ctl.Control] = "supported"
		default:
			out[ctl.Control] = "unknown"
		}
	}
	return out
}

// AssetCompliance is the compliance of one asset.
type AssetCompliance struct {
	Asset      AssetInfo `json:"asset"`
	Score      Score     `json:"score"`
	Benchmarks []Scan    `json:"benchmarks"`
	Findings   []Finding `json:"findings"`
	Drift      []Drift   `json:"drift"`
	Waivers    []Waiver  `json:"waivers"`
}

func (m *Module) asset(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	ctx := r.Context()
	key := r.PathValue("asset")
	reach := reachOf(r)
	if !validKey(key) || !visible(reach, key, "") {
		platform.Error(w, 404, "Asset not found")
		return
	}
	out := AssetCompliance{Asset: m.describe(ctx, key), Benchmarks: []Scan{}, Findings: []Finding{}, Drift: []Drift{}, Waivers: []Waiver{}}
	rows, err := m.latestRows(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not load results")
		return
	}
	mine := []row{}
	for _, r := range rows {
		if r.asset == key {
			mine = append(mine, r)
		}
	}
	out.Score = aggregate(mine)
	srows, err := m.DB.Query(ctx, `SELECT DISTINCT ON (benchmark_id) `+scanColumns+` FROM compliance_scans WHERE asset=$1 ORDER BY benchmark_id,started_at DESC`, key)
	if err == nil {
		for srows.Next() {
			if s, err := scanScan(srows); err == nil {
				out.Benchmarks = append(out.Benchmarks, s)
			}
		}
		srows.Close()
	}
	for i := range out.Benchmarks {
		out.Benchmarks[i].Results, _ = m.results(ctx, out.Benchmarks[i].ID)
	}
	page, err := m.queryFindings(ctx, findingFilter{State: "all", Asset: key, Limit: 500}, reach)
	if err == nil {
		for _, f := range page.Items {
			if f.State != "resolved" {
				out.Findings = append(out.Findings, f)
			}
		}
	}
	out.Drift, _ = m.loadDrift(ctx, driftFilter{asset: key}, reach)
	ws, err := m.activeWaivers(ctx)
	if err == nil {
		for _, wv := range ws {
			for _, f := range out.Findings {
				if f.Waiver == wv.ID && !slices.ContainsFunc(out.Waivers, func(x Waiver) bool { return x.ID == wv.ID }) {
					out.Waivers = append(out.Waivers, wv)
				}
			}
		}
	}
	platform.JSON(w, 200, out)
}
