package compliance

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// Finding is the open (or past) state of a failing check, policy or drift
// item on an asset.
type Finding struct {
	ID          string          `json:"id"`
	Check       string          `json:"checkId"`
	Asset       string          `json:"asset"`
	AssetName   string          `json:"assetName,omitempty"`
	Environment string          `json:"environmentId,omitempty"`
	Workspace   string          `json:"workspaceId,omitempty"`
	Source      string          `json:"source"`
	Severity    string          `json:"severity"`
	State       string          `json:"state"`
	Title       string          `json:"title"`
	Key         string          `json:"key,omitempty"`
	Evidence    json.RawMessage `json:"evidence"`
	FirstSeen   time.Time       `json:"firstSeen"`
	LastSeen    time.Time       `json:"lastSeen"`
	ResolvedAt  *time.Time      `json:"resolvedAt"`
	Waiver      string          `json:"waiverId,omitempty"`
	AlertKey    string          `json:"alertKey,omitempty"`
}

// FindingDetail adds the finding's history, fix and mapped controls.
type FindingDetail struct {
	Finding
	Fix       Fix          `json:"fix"`
	Rationale string       `json:"rationale,omitempty"`
	Controls  []ControlRef `json:"controls"`
	Events    []Event      `json:"events"`
}

// Event is one entry of a finding's history.
type Event struct {
	At     time.Time       `json:"at"`
	Kind   string          `json:"kind"`
	Actor  string          `json:"actor"`
	Detail json.RawMessage `json:"detail"`
}

// FindingPage is a page of findings.
type FindingPage struct {
	Items []Finding `json:"items"`
	Total int       `json:"total"`
}

// FindingCounts are an asset's open findings by severity, for the
// inventory's health overlay and asset page.
type FindingCounts struct {
	Critical int `json:"critical"`
	High     int `json:"high"`
	Medium   int `json:"medium"`
	Low      int `json:"low"`
	Info     int `json:"info"`
	Drift    int `json:"drift"`
	Waived   int `json:"waived"`
}

const findingColumns = `id::text,check_id,asset,COALESCE(environment_id::text,''),COALESCE(workspace_id::text,''),source,severity,state,title,key,evidence,first_seen,last_seen,resolved_at,COALESCE(waiver_id::text,''),alert_key`

func scanFinding(row pgx.Row) (Finding, error) {
	var f Finding
	err := row.Scan(&f.ID, &f.Check, &f.Asset, &f.Environment, &f.Workspace, &f.Source, &f.Severity, &f.State, &f.Title, &f.Key, &f.Evidence, &f.FirstSeen, &f.LastSeen, &f.ResolvedAt, &f.Waiver, &f.AlertKey)
	return f, err
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// record writes one scan's results as findings: failures open (or keep
// open) a finding, passes resolve one. Only the checks in results are
// touched, so a partial scan never resolves what it did not look at.
// It returns the IDs of findings that opened or reopened.
func (m *Module) record(ctx context.Context, scanID, source string, asset AssetInfo, workspace string, results []Result) ([]string, error) {
	waivers, err := m.activeWaivers(ctx)
	if err != nil {
		return nil, err
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	opened := []string{}
	for _, r := range results {
		switch r.Status {
		case "fail", "warn":
			severity := r.Severity
			if r.Status == "warn" && severityRank[severity] > severityRank["low"] {
				severity = "low"
			}
			title := r.Title
			if title == "" {
				title = r.Check
			}
			waiver := waivers.match(r.Check, asset, r.Key, severity)
			state := "open"
			if waiver != "" {
				state = "waived"
			}
			var id, previous string
			err = tx.QueryRow(ctx, `SELECT id::text,state FROM compliance_findings WHERE check_id=$1 AND asset=$2 AND key=$3 FOR UPDATE`, r.Check, asset.Key, r.Key).Scan(&id, &previous)
			switch {
			case errors.Is(err, pgx.ErrNoRows):
				id = platform.ID()
				_, err = tx.Exec(ctx, `INSERT INTO compliance_findings(id,check_id,asset,environment_id,workspace_id,source,severity,state,title,evidence,key,waiver_id,last_scan)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`, id, r.Check, asset.Key, nullable(asset.Environment), nullable(workspace), source, severity, state, title, jsonb(r.Evidence), r.Key, nullable(waiver), nullable(scanID))
				if err == nil {
					err = event(ctx, tx, id, "opened", "", map[string]any{"scan": scanID})
					if state == "open" {
						opened = append(opened, id)
					}
				}
			case err == nil:
				if previous == "muted" {
					state = "muted"
				}
				_, err = tx.Exec(ctx, `UPDATE compliance_findings SET state=$2,severity=$3,title=$4,evidence=$5,last_seen=now(),resolved_at=NULL,waiver_id=$6,last_scan=$7 WHERE id=$1`,
					id, state, severity, title, jsonb(r.Evidence), nullable(waiver), nullable(scanID))
				if err == nil && previous == "resolved" {
					err = event(ctx, tx, id, "reopened", "", map[string]any{"scan": scanID})
					if state == "open" {
						opened = append(opened, id)
					}
				}
			}
		case "pass", "na":
			var id string
			err = tx.QueryRow(ctx, `UPDATE compliance_findings SET state='resolved',resolved_at=now(),last_scan=$4 WHERE check_id=$1 AND asset=$2 AND key=$3 AND state<>'resolved' RETURNING id::text`,
				r.Check, asset.Key, r.Key, nullable(scanID)).Scan(&id)
			if errors.Is(err, pgx.ErrNoRows) {
				err = nil
			} else if err == nil {
				err = event(ctx, tx, id, "resolved", "", map[string]any{"scan": scanID, "status": r.Status})
			}
		}
		if err != nil {
			return nil, err
		}
	}
	return opened, tx.Commit(ctx)
}

// resolveMissing resolves an asset's open findings of the given checks
// whose keys were not reported this time (drift items that went away).
func (m *Module) resolveMissing(ctx context.Context, asset string, checks []string, keep []string, scanID string) error {
	rows, err := m.DB.Query(ctx, `UPDATE compliance_findings SET state='resolved',resolved_at=now() WHERE asset=$1 AND check_id=ANY($2) AND state<>'resolved' AND NOT key=ANY($3) RETURNING id::text`, asset, checks, keep)
	if err != nil {
		return err
	}
	ids := []string{}
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	for _, id := range ids {
		if err = event(ctx, m.DB, id, "resolved", "", map[string]any{"scan": scanID, "status": "gone"}); err != nil {
			return err
		}
	}
	return nil
}

func event(ctx context.Context, q platform.Execer, findingID, kind, actor string, detail any) error {
	_, err := q.Exec(ctx, `INSERT INTO compliance_events(finding_id,kind,actor,detail) VALUES($1,$2,$3,$4)`, findingID, kind, actor, jsonb(detail))
	return err
}

// filters reads the findings list's query parameters.
type findingFilter struct {
	State, Severity, Source, Check, Asset, Environment, Framework, Control, Key, Query string
	Limit, Offset                                                                      int
}

func (m *Module) queryFindings(ctx context.Context, f findingFilter, reach platform.Reach) (FindingPage, error) {
	args := []any{}
	arg := func(v any) string {
		args = append(args, v)
		return "$" + strconv.Itoa(len(args))
	}
	where := []string{"true"}
	switch f.State {
	case "", "open":
		where = append(where, "state='open'")
	case "all":
	default:
		where = append(where, "state="+arg(f.State))
	}
	if f.Severity != "" {
		where = append(where, "severity=ANY("+arg(strings.Split(f.Severity, ","))+")")
	}
	if f.Source != "" {
		where = append(where, "source=ANY("+arg(strings.Split(f.Source, ","))+")")
	}
	if f.Check != "" {
		where = append(where, "check_id="+arg(f.Check))
	}
	if f.Asset != "" {
		where = append(where, "asset="+arg(f.Asset))
	}
	if f.Key != "" {
		where = append(where, "key="+arg(f.Key))
	}
	if f.Environment != "" {
		where = append(where, "environment_id::text="+arg(f.Environment))
	}
	if f.Framework != "" {
		sub := "framework_id=" + arg(f.Framework)
		if f.Control != "" {
			sub += " AND control=" + arg(f.Control)
		}
		where = append(where, "(check_id IN (SELECT check_id FROM compliance_check_controls WHERE "+sub+") OR check_id IN (SELECT 'policy.'||p.id::text FROM compliance_policies p, jsonb_array_elements(p.controls) c WHERE c->>'framework'="+arg(f.Framework)+"))")
	}
	if f.Query != "" {
		where = append(where, "(title ILIKE "+arg("%"+likeEscape(f.Query)+"%")+" OR asset ILIKE "+arg("%"+likeEscape(f.Query)+"%")+" OR check_id ILIKE "+arg("%"+likeEscape(f.Query)+"%")+")")
	}
	rows, err := m.DB.Query(ctx, `SELECT `+findingColumns+` FROM compliance_findings WHERE `+strings.Join(where, " AND ")+`
 ORDER BY CASE severity WHEN 'critical' THEN 5 WHEN 'high' THEN 4 WHEN 'medium' THEN 3 WHEN 'low' THEN 2 ELSE 1 END DESC,last_seen DESC LIMIT 20000`, args...)
	if err != nil {
		return FindingPage{}, err
	}
	defer rows.Close()
	page := FindingPage{Items: []Finding{}}
	for rows.Next() {
		fd, err := scanFinding(rows)
		if err != nil {
			return page, err
		}
		if !visible(reach, fd.Asset, fd.Environment) {
			continue
		}
		page.Total++
		if page.Total > f.Offset && len(page.Items) < f.Limit {
			page.Items = append(page.Items, fd)
		}
	}
	return page, rows.Err()
}

func likeEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

func (m *Module) findings(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	offset, _ := strconv.Atoi(q.Get("offset"))
	if offset < 0 {
		offset = 0
	}
	page, err := m.queryFindings(r.Context(), findingFilter{State: q.Get("state"), Severity: q.Get("severity"), Source: q.Get("source"), Check: q.Get("check"), Asset: q.Get("asset"),
		Environment: q.Get("environment"), Framework: q.Get("framework"), Control: q.Get("control"), Key: q.Get("key"), Query: q.Get("q"), Limit: limit, Offset: offset}, reachOf(r))
	if err != nil {
		platform.Error(w, 500, "Could not load findings")
		return
	}
	for i := range page.Items {
		page.Items[i].AssetName = m.describe(r.Context(), page.Items[i].Asset).Name
	}
	platform.JSON(w, 200, page)
}

func (m *Module) loadFinding(ctx context.Context, id string) (Finding, error) {
	return scanFinding(m.DB.QueryRow(ctx, `SELECT `+findingColumns+` FROM compliance_findings WHERE id::text=$1`, id))
}

func (m *Module) finding(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	ctx := r.Context()
	f, err := m.loadFinding(ctx, r.PathValue("id"))
	if err != nil || !visible(reachOf(r), f.Asset, f.Environment) {
		platform.Error(w, 404, "Finding not found")
		return
	}
	f.AssetName = m.describe(ctx, f.Asset).Name
	d := FindingDetail{Finding: f, Controls: []ControlRef{}, Events: []Event{}}
	var fix []byte
	_ = m.DB.QueryRow(ctx, `SELECT fix,rationale FROM compliance_checks WHERE id=$1`, f.Check).Scan(&fix, &d.Rationale)
	_ = json.Unmarshal(fix, &d.Fix)
	if ch, ok := builtin.Checks[f.Check]; ok {
		d.Controls = ch.Controls
	} else {
		d.Controls = m.controlsOf(ctx, f.Check)
	}
	if strings.HasPrefix(f.Check, "policy.") {
		if p, err := m.loadPolicy(ctx, strings.TrimPrefix(f.Check, "policy.")); err == nil {
			d.Fix = Fix{Text: p.Description}
			d.Controls = p.Controls
		}
	}
	rows, err := m.DB.Query(ctx, `SELECT at,kind,actor,detail FROM compliance_events WHERE finding_id::text=$1 ORDER BY id`, f.ID)
	if err == nil {
		for rows.Next() {
			var e Event
			if rows.Scan(&e.At, &e.Kind, &e.Actor, &e.Detail) == nil {
				d.Events = append(d.Events, e)
			}
		}
		rows.Close()
	}
	platform.JSON(w, 200, d)
}

// controlsOf reads a check's mapped controls from the database (tool and
// imported mappings).
func (m *Module) controlsOf(ctx context.Context, check string) []ControlRef {
	out := []ControlRef{}
	rows, err := m.DB.Query(ctx, `SELECT framework_id,control,strength FROM compliance_check_controls WHERE check_id=$1 ORDER BY framework_id,control`, check)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var c ControlRef
		if rows.Scan(&c.Framework, &c.Control, &c.Strength) == nil {
			out = append(out, c)
		}
	}
	return out
}

// Findings counts open findings per asset key, for the inventory's health
// overlay (service-map-inventory.md §13).
func (m *Module) Findings(ctx context.Context, keys []string) (map[string]FindingCounts, error) {
	out := map[string]FindingCounts{}
	rows, err := m.DB.Query(ctx, `SELECT asset,severity,state,source,count(*) FROM compliance_findings WHERE asset=ANY($1) AND state IN ('open','waived') GROUP BY 1,2,3,4`, keys)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var asset, severity, state, source string
		var n int
		if err = rows.Scan(&asset, &severity, &state, &source, &n); err != nil {
			return nil, err
		}
		c := out[asset]
		switch {
		case state == "waived":
			c.Waived += n
		case source == "drift":
			c.Drift += n
			fallthrough
		default:
			if state == "open" {
				switch severity {
				case "critical":
					c.Critical += n
				case "high":
					c.High += n
				case "medium":
					c.Medium += n
				case "low":
					c.Low += n
				default:
					c.Info += n
				}
			}
		}
		out[asset] = c
	}
	return out, rows.Err()
}
