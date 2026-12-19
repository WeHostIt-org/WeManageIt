package compliance

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// frameworkList reads every framework with its controls.
func (m *Module) frameworkList(ctx context.Context) ([]Framework, error) {
	rows, err := m.DB.Query(ctx, `SELECT f.id,f.name,f.version,f.origin,f.description,c.control,c.title,c.parent,c.manual FROM compliance_frameworks f
 LEFT JOIN compliance_controls c ON c.framework_id=f.id ORDER BY f.origin,f.id,c.sort,c.control`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Framework{}
	for rows.Next() {
		var f Framework
		var control, title, parent *string
		var manual *bool
		if err = rows.Scan(&f.ID, &f.Name, &f.Version, &f.Origin, &f.Description, &control, &title, &parent, &manual); err != nil {
			return nil, err
		}
		if len(out) == 0 || out[len(out)-1].ID != f.ID {
			f.Controls = []Control{}
			out = append(out, f)
		}
		if control != nil {
			last := &out[len(out)-1]
			last.Controls = append(last.Controls, Control{Control: *control, Title: *title, Parent: *parent, Manual: *manual})
		}
	}
	return out, rows.Err()
}

func (m *Module) frameworks(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	list, err := m.frameworkList(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load frameworks")
		return
	}
	platform.JSON(w, 200, list)
}

// framework reads a framework with each control's state over the caller's
// visible assets, its checks and manual evidence.
func (m *Module) framework(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	ctx := r.Context()
	list, err := m.frameworkList(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not load frameworks")
		return
	}
	i := slices.IndexFunc(list, func(f Framework) bool { return f.ID == r.PathValue("id") })
	if i < 0 {
		platform.Error(w, 404, "Framework not found")
		return
	}
	fw := list[i]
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
	rows := m.filterRows(ctx, all, scopeFilter{framework: fw.ID}, maps, reachOf(r))
	states := controlStates(fw, rows, maps)
	checks := map[string][]string{}
	for check, refs := range maps {
		for _, c := range refs {
			if c.Framework == fw.ID {
				checks[c.Control] = append(checks[c.Control], check)
			}
		}
	}
	evidence := map[string][]Manual{}
	erows, err := m.DB.Query(ctx, `SELECT control,period,evidence,link,actor,at::text FROM compliance_manual WHERE framework_id=$1 ORDER BY period DESC`, fw.ID)
	if err == nil {
		for erows.Next() {
			var control string
			var e Manual
			if erows.Scan(&control, &e.Period, &e.Evidence, &e.Link, &e.Actor, &e.At) == nil {
				evidence[control] = append(evidence[control], e)
			}
		}
		erows.Close()
	}
	for j := range fw.Controls {
		c := &fw.Controls[j]
		c.State = states[c.Control]
		c.Checks = checks[c.Control]
		slices.Sort(c.Checks)
		c.Evidence = evidence[c.Control]
		for _, row := range rows {
			if !slices.Contains(c.Checks, row.check) {
				continue
			}
			switch {
			case row.status == "pass":
				c.Passed++
			case (row.status == "fail" || row.status == "warn") && row.waived:
				c.Waived++
			case row.status == "fail" || row.status == "warn":
				c.Failed++
			}
		}
	}
	platform.JSON(w, 200, fw)
}

// FrameworkImport is a custom framework: its controls and mappings.
type FrameworkImport struct {
	Name        string          `json:"name"`
	Version     string          `json:"version"`
	Description string          `json:"description"`
	Controls    []Control       `json:"controls"`
	Mappings    []FrameworkLink `json:"mappings"`
}

// FrameworkLink maps a check or policy to one of a custom framework's
// controls.
type FrameworkLink struct {
	Check    string `json:"check"`
	Control  string `json:"control"`
	Strength string `json:"strength"`
}

var frameworkID = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,62}$`)

func (m *Module) importFramework(w http.ResponseWriter, r *http.Request) {
	if !admin(w, r) {
		return
	}
	ctx := r.Context()
	id := r.PathValue("id")
	if !frameworkID.MatchString(id) {
		platform.Error(w, 400, "Use a framework ID of lowercase letters, digits, dots and hyphens")
		return
	}
	var in FrameworkImport
	if !platform.Decode(w, r, &in) {
		return
	}
	if strings.TrimSpace(in.Name) == "" || len(in.Controls) == 0 || len(in.Controls) > 2000 || len(in.Mappings) > 20000 {
		platform.Error(w, 400, "A framework needs a name and 1–2000 controls")
		return
	}
	var origin string
	if m.DB.QueryRow(ctx, `SELECT origin FROM compliance_frameworks WHERE id=$1`, id).Scan(&origin) == nil && origin == "builtin" {
		platform.Error(w, 409, "Built-in frameworks cannot be replaced; import under another ID")
		return
	}
	controls := map[string]bool{}
	for _, c := range in.Controls {
		if c.Control == "" || c.Title == "" || len(c.Control) > 64 || len(c.Title) > 300 || controls[c.Control] {
			platform.Error(w, 400, "Each control needs a unique ID and a title")
			return
		}
		controls[c.Control] = true
	}
	for _, l := range in.Mappings {
		if !controls[l.Control] || (l.Strength != "direct" && l.Strength != "partial") {
			platform.Error(w, 400, "Each mapping names one of the framework's controls and a strength (direct or partial)")
			return
		}
		var ok bool
		_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM compliance_checks WHERE id=$1)`, l.Check).Scan(&ok)
		if !ok {
			platform.Error(w, 400, "Unknown check "+l.Check)
			return
		}
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not import the framework")
		return
	}
	defer tx.Rollback(ctx)
	_, err = tx.Exec(ctx, `DELETE FROM compliance_frameworks WHERE id=$1 AND origin='custom'`, id)
	if err == nil {
		_, err = tx.Exec(ctx, `INSERT INTO compliance_frameworks(id,name,version,origin,description) VALUES($1,$2,$3,'custom',$4)`, id, in.Name, in.Version, in.Description)
	}
	for i, c := range in.Controls {
		if err == nil {
			_, err = tx.Exec(ctx, `INSERT INTO compliance_controls(framework_id,control,title,parent,sort,manual) VALUES($1,$2,$3,$4,$5,$6)`, id, c.Control, c.Title, c.Parent, i, c.Manual)
		}
	}
	for _, l := range in.Mappings {
		if err == nil {
			_, err = tx.Exec(ctx, `INSERT INTO compliance_check_controls VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING`, l.Check, id, l.Control, l.Strength)
		}
	}
	if err == nil {
		err = platform.AuditTx(ctx, tx, r, "compliance.framework.import", id, "success", nil, map[string]any{"controls": len(in.Controls), "mappings": len(in.Mappings)})
	}
	if err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not import the framework")
		return
	}
	list, _ := m.frameworkList(ctx)
	for _, f := range list {
		if f.ID == id {
			platform.JSON(w, 200, f)
			return
		}
	}
	platform.Error(w, 500, "Could not import the framework")
}

func (m *Module) removeFramework(w http.ResponseWriter, r *http.Request) {
	if !admin(w, r) {
		return
	}
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM compliance_frameworks WHERE id=$1 AND origin='custom'`, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 500, "Could not delete the framework")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Custom framework not found; built-in frameworks cannot be deleted")
		return
	}
	platform.Audit(m.DB, r, "compliance.framework.delete", r.PathValue("id"), "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// ManualEvidence records evidence for a manual control and period.
type ManualEvidence struct {
	Period   string `json:"period"`
	Evidence string `json:"evidence"`
	Link     string `json:"link"`
}

var period = regexp.MustCompile(`^\d{4}(-(Q[1-4]|H[12]|\d{2}))?$`)

func (m *Module) manualEvidence(w http.ResponseWriter, r *http.Request) {
	if !operator(w, r) {
		return
	}
	var in ManualEvidence
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Evidence = strings.TrimSpace(in.Evidence)
	if !period.MatchString(in.Period) || in.Evidence == "" || len(in.Evidence) > 4000 || len(in.Link) > 1000 || (in.Link != "" && !strings.HasPrefix(in.Link, "https://")) {
		platform.Error(w, 400, "Give a period (2026, 2026-Q3, 2026-H2 or 2026-10), evidence of up to 4000 characters and an optional https link")
		return
	}
	ctx := r.Context()
	var exists bool
	_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM compliance_controls WHERE framework_id=$1 AND control=$2)`, r.PathValue("id"), r.PathValue("control")).Scan(&exists)
	if !exists {
		platform.Error(w, 404, "Control not found")
		return
	}
	u := platform.CurrentUser(r)
	if _, err := m.DB.Exec(ctx, `INSERT INTO compliance_manual(framework_id,control,period,evidence,link,actor) VALUES($1,$2,$3,$4,$5,$6)
 ON CONFLICT(framework_id,control,period) DO UPDATE SET evidence=excluded.evidence,link=excluded.link,actor=excluded.actor,source='',at=now()`,
		r.PathValue("id"), r.PathValue("control"), in.Period, in.Evidence, in.Link, u.Username); err != nil {
		platform.Error(w, 500, "Could not save the evidence")
		return
	}
	platform.Audit(m.DB, r, "compliance.evidence.save", r.PathValue("id")+" "+r.PathValue("control"), "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func (m *Module) checks(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	ctx := r.Context()
	q := r.URL.Query()
	rows, err := m.DB.Query(ctx, `SELECT id,source,asset_kind,title,rationale,severity,definition,fix,version FROM compliance_checks WHERE NOT retired ORDER BY id`)
	if err != nil {
		platform.Error(w, 500, "Could not load checks")
		return
	}
	defer rows.Close()
	maps, _ := m.mappings(ctx)
	out := []Check{}
	for rows.Next() {
		var c Check
		var def, fix []byte
		if err = rows.Scan(&c.ID, &c.Source, &c.Asset, &c.Title, &c.Rationale, &c.Severity, &def, &fix, &c.Version); err != nil {
			platform.Error(w, 500, "Could not load checks")
			return
		}
		var d struct {
			Facts                          []string
			Applies, Expr, Evidence, Level string
		}
		_ = json.Unmarshal(def, &d)
		c.Facts, c.Applies, c.Expr, c.Evidence, c.Level = d.Facts, d.Applies, d.Expr, d.Evidence, d.Level
		_ = json.Unmarshal(fix, &c.Fix)
		c.Controls = maps[c.ID]
		if c.Controls == nil {
			c.Controls = []ControlRef{}
		}
		if (q.Get("source") != "" && c.Source != q.Get("source")) || (q.Get("asset") != "" && c.Asset != q.Get("asset")) ||
			(q.Get("framework") != "" && !mappedTo(maps, c.ID, q.Get("framework"))) {
			continue
		}
		if ctl := q.Get("control"); ctl != "" && !slices.ContainsFunc(c.Controls, func(x ControlRef) bool { return x.Control == ctl }) {
			continue
		}
		out = append(out, c)
	}
	platform.JSON(w, 200, out)
}

func (m *Module) benchmarks(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT id,name,asset_kind,source,origin,checks,params FROM compliance_benchmarks ORDER BY asset_kind,id`)
	if err != nil {
		platform.Error(w, 500, "Could not load benchmarks")
		return
	}
	defer rows.Close()
	out := []Benchmark{}
	for rows.Next() {
		var b Benchmark
		var params []byte
		if rows.Scan(&b.ID, &b.Name, &b.Asset, &b.Source, &b.Origin, &b.Checks, &params) == nil {
			b.Params = map[string]any{}
			_ = json.Unmarshal(params, &b.Params)
			out = append(out, b)
		}
	}
	platform.JSON(w, 200, out)
}

// Assignment runs a benchmark on selected assets on a schedule.
type Assignment struct {
	ID        string         `json:"id"`
	Benchmark string         `json:"benchmarkId"`
	Selector  Selector       `json:"selector"`
	Params    map[string]any `json:"params"`
	Schedule  string         `json:"schedule"`
	Enabled   bool           `json:"enabled"`
	Workspace string         `json:"workspaceId,omitempty"`
	LastRun   *time.Time     `json:"lastRun"`
	Version   int            `json:"version"`
	UpdatedAt time.Time      `json:"updatedAt"`
	UpdatedBy string         `json:"updatedBy"`
}

// AssignmentInput creates or changes an assignment.
type AssignmentInput struct {
	Benchmark string         `json:"benchmarkId"`
	Selector  Selector       `json:"selector"`
	Params    map[string]any `json:"params"`
	Schedule  string         `json:"schedule"`
	Enabled   *bool          `json:"enabled"`
	Version   int            `json:"version"`
}

const assignmentColumns = `id::text,benchmark_id,selector,params,schedule,enabled,COALESCE(workspace_id::text,''),last_run,version,updated_at,updated_by`

func scanAssignment(row pgx.Row) (Assignment, error) {
	var a Assignment
	var sel, params []byte
	err := row.Scan(&a.ID, &a.Benchmark, &sel, &params, &a.Schedule, &a.Enabled, &a.Workspace, &a.LastRun, &a.Version, &a.UpdatedAt, &a.UpdatedBy)
	if err == nil {
		_ = json.Unmarshal(sel, &a.Selector)
		a.Params = map[string]any{}
		_ = json.Unmarshal(params, &a.Params)
	}
	return a, err
}

func (m *Module) loadAssignments(ctx context.Context) ([]Assignment, error) {
	rows, err := m.DB.Query(ctx, `SELECT `+assignmentColumns+` FROM compliance_assignments ORDER BY benchmark_id,id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Assignment{}
	for rows.Next() {
		a, err := scanAssignment(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (m *Module) loadAssignment(ctx context.Context, id string) (Assignment, error) {
	return scanAssignment(m.DB.QueryRow(ctx, `SELECT `+assignmentColumns+` FROM compliance_assignments WHERE id::text=$1`, id))
}

func (m *Module) assignments(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	list, err := m.loadAssignments(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load assignments")
		return
	}
	platform.JSON(w, 200, list)
}

var schedules = []string{"hourly", "daily", "weekly", "manual"}

// privileged sources run tools as root or privileged pods (step-up).
func privilegedSource(source string) bool {
	return source == "kube-bench" || source == "lynis" || source == "openscap"
}

func (m *Module) validAssignment(ctx context.Context, in *AssignmentInput) (Benchmark, error) {
	b, err := m.benchmark(ctx, in.Benchmark)
	if err != nil {
		return b, errors.New("Unknown benchmark")
	}
	if in.Schedule == "" {
		in.Schedule = "daily"
	}
	if !slices.Contains(schedules, in.Schedule) {
		return b, errors.New("The schedule is hourly, daily, weekly or manual")
	}
	if in.Params == nil {
		in.Params = map[string]any{}
	}
	if len(jsonb(in.Params)) > 8<<10 || len(jsonb(in.Selector)) > 16<<10 {
		return b, errors.New("The selector and parameters are too large")
	}
	for _, k := range in.Selector.Kinds {
		if !slices.Contains(assetKinds, k) {
			return b, errors.New("Unknown asset kind " + k)
		}
	}
	return b, nil
}

func (m *Module) createAssignment(w http.ResponseWriter, r *http.Request) {
	if !admin(w, r) {
		return
	}
	var in AssignmentInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	if _, err := m.validAssignment(ctx, &in); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	enabled := in.Enabled == nil || *in.Enabled
	id := platform.ID()
	u := platform.CurrentUser(r)
	if _, err := m.DB.Exec(ctx, `INSERT INTO compliance_assignments(id,benchmark_id,selector,params,schedule,enabled,updated_by) VALUES($1,$2,$3,$4,$5,$6,$7)`,
		id, in.Benchmark, jsonb(in.Selector), jsonb(in.Params), in.Schedule, enabled, u.Username); err != nil {
		platform.Error(w, 500, "Could not save the assignment")
		return
	}
	platform.Audit(m.DB, r, "compliance.assignment.save", id, "success")
	a, _ := m.loadAssignment(ctx, id)
	platform.JSON(w, 201, a)
}

func (m *Module) updateAssignment(w http.ResponseWriter, r *http.Request) {
	if !admin(w, r) {
		return
	}
	var in AssignmentInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	if _, err := m.validAssignment(ctx, &in); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	old, err := m.loadAssignment(ctx, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Assignment not found")
		return
	}
	enabled := old.Enabled
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	tag, err := m.DB.Exec(ctx, `UPDATE compliance_assignments SET benchmark_id=$2,selector=$3,params=$4,schedule=$5,enabled=$6,version=version+1,updated_at=now(),updated_by=$7
 WHERE id::text=$1 AND version=$8`, old.ID, in.Benchmark, jsonb(in.Selector), jsonb(in.Params), in.Schedule, enabled, platform.CurrentUser(r).Username, in.Version)
	if err != nil {
		platform.Error(w, 500, "Could not save the assignment")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 409, "The assignment changed since it was loaded")
		return
	}
	platform.Audit(m.DB, r, "compliance.assignment.save", old.ID, "success")
	a, _ := m.loadAssignment(ctx, old.ID)
	platform.JSON(w, 200, a)
}

func (m *Module) removeAssignment(w http.ResponseWriter, r *http.Request) {
	if !admin(w, r) {
		return
	}
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM compliance_assignments WHERE id::text=$1`, r.PathValue("id"))
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Assignment not found")
		return
	}
	platform.Audit(m.DB, r, "compliance.assignment.delete", r.PathValue("id"), "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// scanNow queues a scan of one asset or one assignment.
func (m *Module) scanNow(w http.ResponseWriter, r *http.Request) {
	if !operator(w, r) {
		return
	}
	var in ScanRequest
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	reach := reachOf(r)
	label := "Compliance scan"
	resource := "compliance-scan:"
	switch {
	case in.Asset != "":
		if !validKey(in.Asset) || !visible(reach, in.Asset, "") {
			platform.Error(w, 404, "Asset not found")
			return
		}
		if env := environmentOf(in.Asset); env != "" {
			if agent, err := m.agentOf(ctx, env); err == nil {
				var approved bool
				if m.DB.QueryRow(ctx, `SELECT approved FROM agents WHERE id::text=$1`, agent).Scan(&approved) == nil && !approved {
					platform.Error(w, 409, "This server is waiting for approval; it is scanned once an administrator approves it")
					return
				}
			}
		}
		label += " of " + m.describe(ctx, in.Asset).Name
		resource += in.Asset
	case in.Assignment != "":
		if !platform.Everything(reach) {
			platform.Error(w, 403, "Scanning a whole assignment covers servers you may not see; scan your servers one by one")
			return
		}
		if _, err := m.loadAssignment(ctx, in.Assignment); err != nil {
			platform.Error(w, 404, "Assignment not found")
			return
		}
		resource += in.Assignment
	default:
		platform.Error(w, 400, "Name an asset or an assignment")
		return
	}
	for _, b := range in.Benchmarks {
		bench, err := m.benchmark(ctx, b)
		if err != nil {
			platform.Error(w, 400, "Unknown benchmark "+b)
			return
		}
		if privilegedSource(bench.Source) && platform.CurrentUser(r).Role != "admin" {
			platform.Error(w, 403, "Tool scans (Lynis, OpenSCAP, kube-bench) are for administrators")
			return
		}
	}
	j, err := m.enqueue(ctx, platform.CurrentUser(r), "compliance.scan", resource, label, in)
	if err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	platform.Audit(m.DB, r, "compliance.scan.start", resource, "success")
	w.Header().Set("Location", "/api/jobs/"+j.ID)
	platform.JSON(w, 202, j)
}

const scanColumns = `id::text,COALESCE(assignment_id::text,''),benchmark_id,asset,COALESCE(environment_id::text,''),COALESCE(job_id::text,''),source,tool,tool_version,status,error,facts_digest,raw IS NOT NULL,started_at,finished_at,passed,failed,other`

func scanScan(row pgx.Row) (Scan, error) {
	var s Scan
	err := row.Scan(&s.ID, &s.Assignment, &s.Benchmark, &s.Asset, &s.Environment, &s.Job, &s.Source, &s.Tool, &s.ToolVersion, &s.Status, &s.Error, &s.Digest, &s.HasRaw, &s.StartedAt, &s.FinishedAt, &s.Passed, &s.Failed, &s.Other)
	return s, err
}

func (m *Module) listScans(ctx context.Context, asset, assignment string, limit int, reach platform.Reach) ([]Scan, error) {
	rows, err := m.DB.Query(ctx, `SELECT `+scanColumns+` FROM compliance_scans WHERE ($1='' OR asset=$1) AND ($2='' OR assignment_id::text=$2) ORDER BY started_at DESC LIMIT 2000`, asset, assignment)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Scan{}
	for rows.Next() {
		s, err := scanScan(rows)
		if err != nil {
			return nil, err
		}
		if visible(reach, s.Asset, s.Environment) {
			out = append(out, s)
		}
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

func (m *Module) scans(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	list, err := m.listScans(r.Context(), q.Get("asset"), q.Get("assignment"), limit, reachOf(r))
	if err != nil {
		platform.Error(w, 500, "Could not load scans")
		return
	}
	if status := q.Get("status"); status != "" {
		list = slices.DeleteFunc(list, func(s Scan) bool { return s.Status != status })
	}
	platform.JSON(w, 200, list)
}

func (m *Module) results(ctx context.Context, scanID string) ([]Result, error) {
	rows, err := m.DB.Query(ctx, `SELECT r.check_id,COALESCE(c.title,r.check_id),COALESCE(c.severity,'medium'),r.status,r.evidence FROM compliance_results r
 LEFT JOIN compliance_checks c ON c.id=r.check_id WHERE r.scan_id::text=$1 ORDER BY r.status='pass',r.check_id`, scanID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Result{}
	for rows.Next() {
		var res Result
		var ev []byte
		if err = rows.Scan(&res.Check, &res.Title, &res.Severity, &res.Status, &ev); err != nil {
			return nil, err
		}
		if len(ev) > 2 {
			var v any
			_ = json.Unmarshal(ev, &v)
			res.Evidence = v
		}
		out = append(out, res)
	}
	return out, rows.Err()
}

func (m *Module) scan(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	ctx := r.Context()
	s, err := scanScan(m.DB.QueryRow(ctx, `SELECT `+scanColumns+` FROM compliance_scans WHERE id::text=$1`, r.PathValue("id")))
	if err != nil || !visible(reachOf(r), s.Asset, s.Environment) {
		platform.Error(w, 404, "Scan not found")
		return
	}
	if s.Results, err = m.results(ctx, s.ID); err != nil {
		platform.Error(w, 500, "Could not load results")
		return
	}
	platform.JSON(w, 200, s)
}

// scanRaw downloads a tool's raw report, unsealed for the download.
func (m *Module) scanRaw(w http.ResponseWriter, r *http.Request) {
	if !admin(w, r) {
		return
	}
	ctx := r.Context()
	var sealed []byte
	var tool string
	if err := m.DB.QueryRow(ctx, `SELECT raw,tool FROM compliance_scans WHERE id::text=$1 AND raw IS NOT NULL`, r.PathValue("id")).Scan(&sealed, &tool); err != nil {
		platform.Error(w, 404, "This scan has no raw report")
		return
	}
	raw, _, err := m.Vault.OpenFor("compliance.raw", r.PathValue("id"), string(sealed))
	if err != nil {
		platform.Error(w, 500, "Could not open the report")
		return
	}
	platform.Audit(m.DB, r, "compliance.scan.raw", r.PathValue("id"), "success")
	name := "wemanageit-" + tool + "-" + r.PathValue("id")[:8]
	switch tool {
	case "openscap":
		w.Header().Set("Content-Type", "application/xml")
		name += ".xml"
	case "kube-bench":
		w.Header().Set("Content-Type", "application/json")
		name += ".json"
	default:
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		name += ".txt"
	}
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	_, _ = w.Write([]byte(raw))
}
