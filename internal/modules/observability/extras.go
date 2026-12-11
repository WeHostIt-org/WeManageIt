package observability

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/klauspost/compress/zstd"

	"wemanageit/internal/platform"
	"wemanageit/internal/telemetry/grafana"
	"wemanageit/internal/telemetry/guard"
	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/telemetry/promql"
	"wemanageit/internal/telemetry/sources"
)

func (m *Module) registerExtras(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/observe/snapshots", m.listSnapshots)
	mux.HandleFunc("POST /api/observe/snapshots", m.createSnapshot)
	mux.HandleFunc("GET /api/observe/snapshots/{key}", m.getSnapshot)
	mux.HandleFunc("DELETE /api/observe/snapshots/{id}", m.deleteSnapshot)
	mux.HandleFunc("GET /api/observe/reports", m.listReports)
	mux.HandleFunc("POST /api/observe/reports", m.saveReport)
	mux.HandleFunc("PUT /api/observe/reports/{id}", m.saveReport)
	mux.HandleFunc("DELETE /api/observe/reports/{id}", m.deleteReport)
	mux.HandleFunc("POST /api/observe/reports/{id}/run", m.runReportNow)
	mux.HandleFunc("GET /api/observe/migrations", m.listMigrations)
	mux.HandleFunc("POST /api/observe/migrations/grafana", m.planMigration)
	mux.HandleFunc("GET /api/observe/migrations/{id}", m.getMigration)
	mux.HandleFunc("POST /api/observe/migrations/{id}/apply", m.applyMigration)
	mux.HandleFunc("GET /api/observe/grafana-com/{id}", m.grafanaCom)
}

// ---- Snapshots (signed-in only; decision 7) ----

// SnapshotInput holds a dashboard and the data its panels showed.
type SnapshotInput struct {
	Name                   string                     `json:"name"`
	Dashboard              json.RawMessage            `json:"dashboard"`
	Panels                 map[string][]model.Frame   `json:"panels"`
	ExpiresHours           int                        `json:"expiresHours"`
	AcknowledgeDataSharing bool                       `json:"acknowledgeDataSharing"`
	Extra                  map[string]json.RawMessage `json:"-"`
}

// Snapshot is a stored snapshot's description.
type Snapshot struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	CreatedBy string    `json:"createdBy"`
	CreatedAt time.Time `json:"createdAt"`
	ExpiresAt time.Time `json:"expiresAt"`
}

func newKey() (string, []byte) {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	k := base64.RawURLEncoding.EncodeToString(b)
	return k, digest(k)
}

func compress(b []byte) []byte {
	enc, _ := zstd.NewWriter(nil)
	defer enc.Close()
	return enc.EncodeAll(b, nil)
}

func decompress(b []byte) ([]byte, error) {
	dec, err := zstd.NewReader(nil, zstd.WithDecoderMaxMemory(256<<20))
	if err != nil {
		return nil, err
	}
	defer dec.Close()
	return dec.DecodeAll(b, nil)
}

func (m *Module) storeSnapshot(ctx context.Context, name string, dashboard json.RawMessage, panels map[string][]model.Frame, by string, expires time.Duration) (string, string, error) {
	frames, _ := json.Marshal(panels)
	if len(frames) > 64<<20 {
		return "", "", errors.New("a snapshot holds at most 64 MiB of data")
	}
	if len(dashboard) == 0 {
		dashboard = json.RawMessage("{}")
	}
	dashboard = StripPanelActions(dashboard)
	id := uuid.NewString()
	key, d := newKey()
	_, err := m.DB.Exec(ctx, `INSERT INTO obs_snapshots(id,key_digest,name,dashboard,frames,created_by,expires_at) VALUES($1,$2,$3,$4,$5,$6,$7)`,
		id, d, name, dashboard, compress(frames), by, time.Now().Add(expires))
	return id, key, err
}

func (m *Module) createSnapshot(w http.ResponseWriter, r *http.Request) {
	var in SnapshotInput
	r.Body = http.MaxBytesReader(w, r.Body, 80<<20)
	if !platform.Decode(w, r, &in) {
		return
	}
	if !in.AcknowledgeDataSharing {
		platform.Error(w, 400, "A snapshot shows the data you can see now to every signed-in person with the link; confirm with acknowledgeDataSharing")
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 120 {
		platform.Error(w, 400, "name: 1–120 characters")
		return
	}
	if in.ExpiresHours <= 0 {
		in.ExpiresHours = 24 * 7
	}
	if in.ExpiresHours > 24*30 {
		platform.Error(w, 400, "expiresHours: at most 30 days")
		return
	}
	id, key, err := m.storeSnapshot(r.Context(), in.Name, in.Dashboard, in.Panels, user(r).Username, time.Duration(in.ExpiresHours)*time.Hour)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	m.audit(r, "observability.snapshot.create", "snapshot:"+id, "success", map[string]any{"name": in.Name, "panels": len(in.Panels), "expiresHours": in.ExpiresHours})
	platform.JSON(w, 201, map[string]string{"id": id, "key": key, "url": "#observe/snapshot/" + key})
}

func (m *Module) listSnapshots(w http.ResponseWriter, r *http.Request) {
	q := `SELECT id::text, name, created_by, created_at, expires_at FROM obs_snapshots WHERE expires_at > now() AND ($1 OR created_by=$2) ORDER BY created_at DESC LIMIT 500`
	rows, err := m.DB.Query(r.Context(), q, isAdmin(r), user(r).Username)
	if err != nil {
		platform.Error(w, 500, "Snapshots could not be read")
		return
	}
	defer rows.Close()
	out := []Snapshot{}
	for rows.Next() {
		var s Snapshot
		if rows.Scan(&s.ID, &s.Name, &s.CreatedBy, &s.CreatedAt, &s.ExpiresAt) == nil {
			out = append(out, s)
		}
	}
	platform.JSON(w, 200, out)
}

func (m *Module) getSnapshot(w http.ResponseWriter, r *http.Request) {
	// Any signed-in person with the key (the route is not public).
	var s Snapshot
	var dash, frames []byte
	err := m.DB.QueryRow(r.Context(), `SELECT id::text, name, created_by, created_at, expires_at, dashboard, frames FROM obs_snapshots WHERE key_digest=$1 AND expires_at > now()`,
		digest(r.PathValue("key"))).Scan(&s.ID, &s.Name, &s.CreatedBy, &s.CreatedAt, &s.ExpiresAt, &dash, &frames)
	if err != nil {
		platform.Error(w, 404, "Snapshot not found or expired")
		return
	}
	raw, err := decompress(frames)
	if err != nil {
		platform.Error(w, 500, "Snapshot could not be read")
		return
	}
	platform.JSON(w, 200, map[string]any{"snapshot": s, "dashboard": json.RawMessage(dash), "panels": json.RawMessage(raw)})
}

func (m *Module) deleteSnapshot(w http.ResponseWriter, r *http.Request) {
	ct, err := m.DB.Exec(r.Context(), `DELETE FROM obs_snapshots WHERE id::text=$1 AND ($2 OR created_by=$3)`, r.PathValue("id"), isAdmin(r), user(r).Username)
	if err != nil || ct.RowsAffected() == 0 {
		platform.Error(w, 404, "Snapshot not found")
		return
	}
	m.audit(r, "observability.snapshot.delete", "snapshot:"+r.PathValue("id"), "success", nil)
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// ---- Scheduled reports: a link and CSV (decision 10) ----

// Report is a scheduled report.
type Report struct {
	ID          string     `json:"id"`
	DashboardID string     `json:"dashboardId"`
	Name        string     `json:"name"`
	Schedule    string     `json:"schedule"` // hourly, daily HH:MM, weekly DAY HH:MM (UTC)
	Recipients  []string   `json:"recipients"`
	PanelsCSV   []string   `json:"panelsCsv"`
	Range       string     `json:"range"` // 1h, 24h, 7d
	Enabled     bool       `json:"enabled"`
	CreatedBy   string     `json:"createdBy"`
	LastRun     *time.Time `json:"lastRun"`
	LastError   string     `json:"lastError"`
	Version     int        `json:"version"`
}

// DashboardReader returns a dashboard's JSON and title (dashboards module);
// the report runs as its creator would see it.
type DashboardReader func(ctx context.Context, dashboardID, asUser string) (json.RawMessage, string, error)

func (m *Module) listReports(w http.ResponseWriter, r *http.Request) {
	rows, err := m.DB.Query(r.Context(), `SELECT id::text, dashboard_id::text, name, schedule, recipients, panels_csv, range, enabled, created_by, last_run, last_error, version
		FROM obs_reports WHERE ($1 OR created_by=$2) AND ($3='' OR dashboard_id::text=$3) ORDER BY name`, isAdmin(r), user(r).Username, r.URL.Query().Get("dashboard"))
	if err != nil {
		platform.Error(w, 500, "Reports could not be read")
		return
	}
	defer rows.Close()
	out := []Report{}
	for rows.Next() {
		var rep Report
		var rec []byte
		if rows.Scan(&rep.ID, &rep.DashboardID, &rep.Name, &rep.Schedule, &rec, &rep.PanelsCSV, &rep.Range, &rep.Enabled, &rep.CreatedBy, &rep.LastRun, &rep.LastError, &rep.Version) == nil {
			_ = json.Unmarshal(rec, &rep.Recipients)
			out = append(out, rep)
		}
	}
	platform.JSON(w, 200, out)
}

func validSchedule(s string) bool {
	if s == "hourly" {
		return true
	}
	parts := strings.Fields(s)
	clock := func(c string) bool {
		t, err := time.Parse("15:04", c)
		return err == nil && t.Minute() >= 0
	}
	switch {
	case len(parts) == 2 && parts[0] == "daily":
		return clock(parts[1])
	case len(parts) == 3 && parts[0] == "weekly":
		days := map[string]bool{"mon": true, "tue": true, "wed": true, "thu": true, "fri": true, "sat": true, "sun": true}
		return days[strings.ToLower(parts[1])] && clock(parts[2])
	}
	return false
}

func (m *Module) saveReport(w http.ResponseWriter, r *http.Request) {
	var in Report
	if !platform.Decode(w, r, &in) {
		return
	}
	if _, err := uuid.Parse(in.DashboardID); err != nil {
		platform.Error(w, 400, "dashboardId: a dashboard ID")
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 120 || !validSchedule(in.Schedule) {
		platform.Error(w, 400, "name 1–120 characters; schedule hourly, daily HH:MM or weekly DAY HH:MM (UTC)")
		return
	}
	if _, err := promql.ParseDuration(in.Range); err != nil {
		platform.Error(w, 400, "range: a duration such as 24h")
		return
	}
	if len(in.Recipients) == 0 || len(in.Recipients) > 20 {
		platform.Error(w, 400, "recipients: 1–20 Alerter IDs")
		return
	}
	for _, id := range in.Recipients {
		if _, err := uuid.Parse(id); err != nil {
			platform.Error(w, 400, "recipients: 1–20 Alerter IDs")
			return
		}
	}
	if m.Dashboard != nil {
		if _, _, err := m.Dashboard(r.Context(), in.DashboardID, user(r).ID); err != nil {
			platform.Error(w, 404, "Dashboard not found")
			return
		}
	}
	rec, _ := json.Marshal(in.Recipients)
	id := r.PathValue("id")
	var err error
	if id == "" {
		id = uuid.NewString()
		_, err = m.DB.Exec(r.Context(), `INSERT INTO obs_reports(id,dashboard_id,name,schedule,recipients,panels_csv,range,enabled,created_by) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
			id, in.DashboardID, in.Name, in.Schedule, rec, in.PanelsCSV, in.Range, in.Enabled, user(r).ID)
	} else {
		var ok bool
		err = m.DB.QueryRow(r.Context(), `UPDATE obs_reports SET name=$3,schedule=$4,recipients=$5,panels_csv=$6,range=$7,enabled=$8,version=version+1
			WHERE id::text=$1 AND ($9 OR created_by=$10) AND version=$2 RETURNING true`, id, in.Version, in.Name, in.Schedule, rec, in.PanelsCSV, in.Range, in.Enabled, isAdmin(r), user(r).ID).Scan(&ok)
		if notFound(err) {
			platform.Error(w, 409, "The report changed elsewhere, or is not yours")
			return
		}
	}
	if err != nil {
		platform.Error(w, 400, "The report could not be saved")
		return
	}
	m.audit(r, "observability.report.save", "report:"+id, "success", map[string]any{"name": in.Name, "schedule": in.Schedule, "recipients": len(in.Recipients)})
	platform.JSON(w, 200, map[string]string{"id": id})
}

func (m *Module) deleteReport(w http.ResponseWriter, r *http.Request) {
	ct, err := m.DB.Exec(r.Context(), `DELETE FROM obs_reports WHERE id::text=$1 AND ($2 OR created_by=$3)`, r.PathValue("id"), isAdmin(r), user(r).ID)
	if err != nil || ct.RowsAffected() == 0 {
		platform.Error(w, 404, "Report not found")
		return
	}
	m.audit(r, "observability.report.delete", "report:"+r.PathValue("id"), "success", nil)
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func (m *Module) runReportNow(w http.ResponseWriter, r *http.Request) {
	var rep reportRow
	err := m.DB.QueryRow(r.Context(), `SELECT id::text, dashboard_id::text, name, recipients, panels_csv, range, created_by FROM obs_reports WHERE id::text=$1 AND ($2 OR created_by=$3)`,
		r.PathValue("id"), isAdmin(r), user(r).ID).Scan(&rep.id, &rep.dashboard, &rep.name, &rep.recipients, &rep.panels, &rep.rng, &rep.by)
	if err != nil {
		platform.Error(w, 404, "Report not found")
		return
	}
	link, err := m.runReport(r.Context(), rep)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	platform.JSON(w, 200, map[string]string{"link": link})
}

type reportRow struct {
	id, dashboard, name, rng, by string
	recipients                   []byte
	panels                       []string
}

// due reports whether a schedule is due in the minute of now (UTC).
func due(schedule string, now time.Time, last *time.Time) bool {
	now = now.UTC()
	if last != nil && now.Sub(*last) < 50*time.Second {
		return false
	}
	if schedule == "hourly" {
		return now.Minute() == 0
	}
	parts := strings.Fields(schedule)
	clock := parts[len(parts)-1]
	t, err := time.Parse("15:04", clock)
	if err != nil || now.Hour() != t.Hour() || now.Minute() != t.Minute() {
		return false
	}
	if parts[0] == "weekly" {
		return strings.EqualFold(now.Weekday().String()[:3], parts[1])
	}
	return true
}

func (m *Module) reportLoop(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			rows, err := m.DB.Query(ctx, `SELECT id::text, dashboard_id::text, name, recipients, panels_csv, range, created_by, schedule, last_run FROM obs_reports WHERE enabled`)
			if err != nil {
				continue
			}
			var dueReps []reportRow
			for rows.Next() {
				var rep reportRow
				var sched string
				var last *time.Time
				if rows.Scan(&rep.id, &rep.dashboard, &rep.name, &rep.recipients, &rep.panels, &rep.rng, &rep.by, &sched, &last) == nil && due(sched, now, last) {
					dueReps = append(dueReps, rep)
				}
			}
			rows.Close()
			for _, rep := range dueReps {
				_, err := m.runReport(ctx, rep)
				msg := ""
				if err != nil {
					msg = err.Error()
				}
				_, _ = m.DB.Exec(ctx, `UPDATE obs_reports SET last_run=now(), last_error=$2 WHERE id::text=$1`, rep.id, msg)
			}
		}
	}
}

// runReport queries the dashboard's panels as its creator, stores the
// result as a snapshot (30 days), and notifies the recipients with links.
func (m *Module) runReport(ctx context.Context, rep reportRow) (string, error) {
	if m.Dashboard == nil || m.Notify == nil {
		return "", errors.New("reports need the dashboards module and Alerters")
	}
	dash, title, err := m.Dashboard(ctx, rep.dashboard, rep.by)
	if err != nil {
		return "", err
	}
	rng, _ := promql.ParseDuration(rep.rng)
	to := time.Now()
	from := to.Add(-rng)
	panels, titles, err := panelsAndTitles(dash)
	if err != nil {
		return "", err
	}
	scope, err := m.scopeOfUser(ctx, rep.by)
	if err != nil {
		return "", err
	}
	results := map[string][]model.Frame{}
	for id, targets := range panels {
		results[id] = m.queryAs(ctx, scope, rep.by, targets, from, to)
	}
	_, key, err := m.storeSnapshot(ctx, title+" — "+to.UTC().Format("2006-01-02 15:04 UTC"), dash, results, rep.by, 30*24*time.Hour)
	if err != nil {
		return "", err
	}
	var rec []string
	_ = json.Unmarshal(rep.recipients, &rec)
	link := "#observe/snapshot/" + key
	details := map[string]string{"report": rep.name, "dashboard": title, "snapshot": link, "range": rep.rng, "recipients": strings.Join(rec, ",")}
	files, total := []Attachment{}, 0
	n := 0
	for _, p := range rep.panels {
		frames, ok := results[p]
		if !ok {
			continue
		}
		n++
		detail := "csv." + strconv.Itoa(n)
		details[detail] = "#observe/snapshot/" + key + "?csv=" + url.QueryEscape(p)
		// Email attaches the CSV; a file over the limits stays a link only.
		data := FramesCSV(frames)
		if len(data) <= maxReportCSV && total+len(data) <= maxReportCSVTotal {
			total += len(data)
			name := titles[p]
			if name == "" {
				name = p
			}
			files = append(files, Attachment{Name: csvName(rep.name, name, n), ContentType: "text/csv; charset=utf-8", Data: data, Detail: detail})
		}
	}
	err = m.Notify(ctx, Event{Key: "obs:report:" + rep.id, Type: "observability_report", Level: "info",
		Message: fmt.Sprintf("Report %s: %s, last %s", rep.name, title, rep.rng), Details: details, Attachments: files, Route: rec})
	return link, err
}

// Report CSV attachment limits (the alerts module refuses more).
const (
	maxReportCSV      = 5 << 20
	maxReportCSVTotal = 15 << 20
)

var unsafeFileChars = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// csvName is a report CSV's file name: the report and panel, safe for a
// MIME header.
func csvName(report, panel string, n int) string {
	name := strings.Trim(unsafeFileChars.ReplaceAllString(report+"-"+panel, "-"), "-._")
	if len(name) > 100 {
		name = name[:100]
	}
	if name == "" {
		name = "panel-" + strconv.Itoa(n)
	}
	return name + ".csv"
}

// panelsAndTitles extracts each observability panel's targets and title
// (for CSV file names) from a dashboard.
func panelsAndTitles(dash json.RawMessage) (map[string][]json.RawMessage, map[string]string, error) {
	var d struct {
		Widgets []struct {
			ID     string `json:"id"`
			Type   string `json:"type"`
			Title  string `json:"title"`
			Config struct {
				Title      string            `json:"title"`
				Datasource json.RawMessage   `json:"datasource"`
				Targets    []json.RawMessage `json:"targets"`
			} `json:"config"`
		} `json:"widgets"`
	}
	if err := json.Unmarshal(dash, &d); err != nil {
		return nil, nil, err
	}
	out, titles := map[string][]json.RawMessage{}, map[string]string{}
	for _, wd := range d.Widgets {
		if !strings.HasPrefix(wd.Type, "obs.") || len(wd.Config.Targets) == 0 {
			continue
		}
		titles[wd.ID] = wd.Title
		if titles[wd.ID] == "" {
			titles[wd.ID] = wd.Config.Title
		}
		var ts []json.RawMessage
		for _, t := range wd.Config.Targets {
			var tm map[string]any
			if json.Unmarshal(t, &tm) != nil {
				continue
			}
			if _, ok := tm["datasource"]; !ok && len(wd.Config.Datasource) > 0 {
				var ds any
				_ = json.Unmarshal(wd.Config.Datasource, &ds)
				tm["datasource"] = ds
			}
			b, _ := json.Marshal(tm)
			ts = append(ts, b)
		}
		out[wd.ID] = ts
	}
	return out, titles, nil
}

// scopeOfUser builds a stored user's scope (for reports and rules).
func (m *Module) scopeOfUser(ctx context.Context, userID string) (promql.Scope, error) {
	if m.ReachOf == nil {
		return promql.Scope{}, errors.New("cannot determine the report owner's access")
	}
	reach, u, err := m.ReachOf(ctx, userID)
	if err != nil {
		return promql.Scope{}, err
	}
	return scopeOf(ctx, m, reach, u)
}

// ReachOf returns a stored user's reach and identity (auth module).
type ReachOfFunc func(ctx context.Context, userID string) (platform.Reach, platform.User, error)

// ReachAtFunc returns a stored user's reach at a level (auth module).
type ReachAtFunc func(ctx context.Context, userID, level string) (platform.Reach, platform.User, error)

// queryAs runs targets as a user with a fixed scope (reports).
func (m *Module) queryAs(ctx context.Context, scope promql.Scope, userID string, targets []json.RawMessage, from, to time.Time) []model.Frame {
	var out []model.Frame
	for _, raw := range targets {
		var t target
		if json.Unmarshal(raw, &t) != nil {
			continue
		}
		uid := t.Datasource.UID
		if uid == "" {
			uid = "wmi-metrics"
		}
		src, ok := m.Engine.BuiltinSource(uid)
		if !ok {
			s, err := m.source(ctx, uid)
			if err != nil || !m.canQuery(ctx, platform.User{ID: userID}, s) {
				continue
			}
			if src, err = m.open(ctx, s); err != nil {
				continue
			}
		}
		q := sources.Query{RefID: t.RefID, Raw: raw, MaxDataPoints: 300}
		frames, err := src.Query(ctx, sources.Request{Queries: []sources.Query{q}, From: from, To: to, Scope: scope, LogScope: scope, UserID: userID})
		if err == nil {
			out = append(out, frames...)
		}
	}
	return out
}

// FramesCSV renders frames as CSV (one block per frame).
func FramesCSV(frames []model.Frame) []byte {
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	for i, f := range frames {
		if i > 0 {
			_ = w.Write(nil)
		}
		var head []string
		for _, fl := range f.Fields {
			name := fl.Name
			if len(fl.Labels) > 0 {
				b, _ := json.Marshal(fl.Labels)
				name += " " + string(b)
			}
			head = append(head, name)
		}
		_ = w.Write(head)
		for row := 0; row < f.Len(); row++ {
			var rec []string
			for _, fl := range f.Fields {
				v := fl.Values[row]
				switch x := v.(type) {
				case nil:
					rec = append(rec, "")
				case int64:
					if fl.Type == model.FieldTime {
						rec = append(rec, time.UnixMilli(x).UTC().Format(time.RFC3339))
					} else {
						rec = append(rec, strconv.FormatInt(x, 10))
					}
				case float64:
					rec = append(rec, strconv.FormatFloat(x, 'g', -1, 64))
				case string:
					rec = append(rec, x)
				default:
					b, _ := json.Marshal(x)
					rec = append(rec, string(b))
				}
			}
			_ = w.Write(rec)
		}
	}
	w.Flush()
	return buf.Bytes()
}

// ---- grafana.com and Grafana instance migration ----

// FetchGrafanaCom downloads a dashboard from grafana.com by ID (and
// revision, 0 for the latest) when the setting allows it.
func (m *Module) FetchGrafanaCom(ctx context.Context, id, revision int) ([]byte, error) {
	if !m.Current().GrafanaCom {
		return nil, errors.New("Fetching from grafana.com is turned off; paste the dashboard JSON instead")
	}
	client := guard.Client(guard.Options{Timeout: 20 * time.Second})
	get := func(u string) ([]byte, error) {
		req, _ := http.NewRequestWithContext(ctx, "GET", u, nil)
		resp, err := client.Do(req)
		if err != nil {
			return nil, errors.New(guard.Scrub(err.Error()))
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			return nil, fmt.Errorf("grafana.com answered %d", resp.StatusCode)
		}
		return guard.ReadLimited(resp.Body, 8<<20)
	}
	if revision <= 0 {
		b, err := get(fmt.Sprintf("https://grafana.com/api/dashboards/%d", id))
		if err != nil {
			return nil, err
		}
		var meta struct {
			Revision int `json:"revision"`
		}
		if json.Unmarshal(b, &meta) != nil || meta.Revision <= 0 {
			return nil, errors.New("grafana.com did not say which revision is latest")
		}
		revision = meta.Revision
	}
	return get(fmt.Sprintf("https://grafana.com/api/dashboards/%d/revisions/%d/download", id, revision))
}

func (m *Module) grafanaCom(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || id <= 0 {
		platform.Error(w, 400, "A grafana.com dashboard ID is a number")
		return
	}
	rev, _ := strconv.Atoi(r.URL.Query().Get("revision"))
	b, err := m.FetchGrafanaCom(r.Context(), id, rev)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	d, notes, err := grafana.Upgrade(b)
	if err != nil {
		platform.Error(w, 400, "That is not a dashboard Core can read: "+err.Error())
		return
	}
	platform.JSON(w, 200, map[string]any{"dashboard": json.RawMessage(b), "title": d.Title, "inputs": grafana.Inputs(d), "notes": notes})
}

// MigrationInput starts a migration from a Grafana instance.
type MigrationInput struct {
	URL          string `json:"url"`
	Token        string `json:"token"`
	AllowPrivate bool   `json:"allowPrivate"`
}

// MigrationPlan is what a Grafana instance holds, ready to apply.
type MigrationPlan struct {
	Folders       []json.RawMessage `json:"folders"`
	Dashboards    []MigDashboard    `json:"dashboards"`
	Datasources   []json.RawMessage `json:"datasources"`
	LibraryPanels []json.RawMessage `json:"libraryPanels"`
	AlertRules    json.RawMessage   `json:"alertRules"`
	ContactPoints json.RawMessage   `json:"contactPoints"`
	Policies      json.RawMessage   `json:"policies"`
	MuteTimings   json.RawMessage   `json:"muteTimings"`
	Errors        []string          `json:"errors"`
}

// MigDashboard is one dashboard found.
type MigDashboard struct {
	UID        string          `json:"uid"`
	Title      string          `json:"title"`
	FolderUID  string          `json:"folderUid"`
	FolderName string          `json:"folderTitle"`
	Dashboard  json.RawMessage `json:"dashboard"`
}

const migrationPurpose = "observability.migration"

// migrationReadLimit bounds everything one migration reads from Grafana
// (a variable for tests).
var migrationReadLimit int64 = 256 << 20

var errMigrationTooLarge = errors.New("the Grafana instance answered more than 256 MiB in all; the plan stops here")

func (m *Module) planMigration(w http.ResponseWriter, r *http.Request) {
	if !m.requireObsAdmin(w, r) {
		return
	}
	var in MigrationInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := guard.ValidURL(in.URL); err != nil {
		platform.Error(w, 400, "url: "+err.Error())
		return
	}
	if in.Token == "" {
		platform.Error(w, 400, "token: a Grafana service account token")
		return
	}
	if !m.stepUp(w, r) {
		return
	}
	id := uuid.NewString()
	sealed := m.Vault.SealFor(migrationPurpose, id, in.Token)
	if _, err := m.DB.Exec(r.Context(), `INSERT INTO obs_migrations(id,source_url,sealed,allow_private,state,created_by) VALUES($1,$2,$3,$4,'reading',$5)`,
		id, strings.TrimRight(in.URL, "/"), sealed, in.AllowPrivate, user(r).Username); err != nil {
		platform.Error(w, 500, "The migration could not be started")
		return
	}
	m.audit(r, "observability.migration.start", "migration:"+id, "success", map[string]any{"url": guard.Scrub(in.URL), "allowPrivate": in.AllowPrivate})
	go m.readGrafana(context.Background(), id, strings.TrimRight(in.URL, "/"), in.Token, in.AllowPrivate)
	platform.JSON(w, 202, map[string]string{"id": id})
}

func (m *Module) readGrafana(ctx context.Context, id, base, token string, allowPrivate bool) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	client := guard.Client(guard.Options{AllowPrivate: allowPrivate, Timeout: 30 * time.Second})
	var plan MigrationPlan
	// The whole read is bounded too, so an instance that answers every
	// request in full cannot fill Core's memory or the plan's row.
	left := migrationReadLimit
	get := func(path string) (json.RawMessage, error) {
		if left <= 0 {
			return nil, errMigrationTooLarge
		}
		req, _ := http.NewRequestWithContext(ctx, "GET", base+path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := client.Do(req)
		if err != nil {
			return nil, errors.New(guard.Scrub(err.Error()))
		}
		defer resp.Body.Close()
		limit := min(32<<20, left)
		b, err := guard.ReadLimited(resp.Body, limit)
		if err != nil {
			if limit == left && strings.HasPrefix(err.Error(), "response larger") {
				left = 0
				return nil, errMigrationTooLarge
			}
			return nil, err
		}
		left -= int64(len(b))
		if resp.StatusCode != 200 {
			return nil, fmt.Errorf("%s answered %d", path, resp.StatusCode)
		}
		return b, nil
	}
	note := func(err error) {
		if err != nil {
			plan.Errors = append(plan.Errors, err.Error())
		}
	}
	if b, err := get("/api/folders?limit=1000"); err == nil {
		_ = json.Unmarshal(b, &plan.Folders)
	} else {
		note(err)
	}
	if b, err := get("/api/datasources"); err == nil {
		_ = json.Unmarshal(b, &plan.Datasources)
	} else {
		note(err)
	}
	if b, err := get("/api/library-elements?perPage=500"); err == nil {
		var le struct {
			Result struct {
				Elements []json.RawMessage `json:"elements"`
			} `json:"result"`
		}
		_ = json.Unmarshal(b, &le)
		plan.LibraryPanels = le.Result.Elements
	}
	for path, into := range map[string]*json.RawMessage{"/api/v1/provisioning/alert-rules": &plan.AlertRules, "/api/v1/provisioning/contact-points": &plan.ContactPoints,
		"/api/v1/provisioning/policies": &plan.Policies, "/api/v1/provisioning/mute-timings": &plan.MuteTimings} {
		if b, err := get(path); err == nil {
			*into = b
		} else {
			note(err)
		}
	}
	for page := 1; page <= 50; page++ {
		b, err := get(fmt.Sprintf("/api/search?type=dash-db&limit=500&page=%d", page))
		if err != nil {
			note(err)
			break
		}
		var hits []struct {
			UID         string `json:"uid"`
			Title       string `json:"title"`
			FolderUID   string `json:"folderUid"`
			FolderTitle string `json:"folderTitle"`
		}
		if json.Unmarshal(b, &hits) != nil || len(hits) == 0 {
			break
		}
		full := false
		for _, h := range hits {
			db, err := get("/api/dashboards/uid/" + url.PathEscape(h.UID))
			if errors.Is(err, errMigrationTooLarge) {
				note(err)
				full = true
				break
			}
			if err != nil {
				note(err)
				continue
			}
			var wrap struct {
				Dashboard json.RawMessage `json:"dashboard"`
			}
			_ = json.Unmarshal(db, &wrap)
			plan.Dashboards = append(plan.Dashboards, MigDashboard{UID: h.UID, Title: h.Title, FolderUID: h.FolderUID, FolderName: h.FolderTitle, Dashboard: wrap.Dashboard})
		}
		if full || len(hits) < 500 {
			break
		}
	}
	b, _ := json.Marshal(plan)
	_, _ = m.DB.Exec(context.Background(), `UPDATE obs_migrations SET plan=$2, state='planned', updated_at=now() WHERE id=$1`, id, b)
	m.publishNow("/observe/migrations/" + id)
}

func (m *Module) getMigration(w http.ResponseWriter, r *http.Request) {
	if !m.requireObsAdmin(w, r) {
		return
	}
	var state, src string
	var plan, report []byte
	if err := m.DB.QueryRow(r.Context(), `SELECT state, source_url, plan, report FROM obs_migrations WHERE id::text=$1`, r.PathValue("id")).Scan(&state, &src, &plan, &report); err != nil {
		platform.Error(w, 404, "Migration not found")
		return
	}
	platform.JSON(w, 200, map[string]any{"state": state, "source": guard.Scrub(src), "plan": json.RawMessage(plan), "report": json.RawMessage(report)})
}

// ApplyInput maps the plan onto this instance.
type ApplyInput struct {
	// Datasources maps Grafana data source UIDs to local ones; Create lists
	// Grafana data sources to create here, with their secrets.
	Datasources map[string]string            `json:"datasources"`
	Create      map[string]map[string]string `json:"create"`
	Dashboards  []string                     `json:"dashboards"` // UIDs; empty means all
	KeepColours bool                         `json:"keepColours"`
	Rules       bool                         `json:"rules"`
	Contacts    bool                         `json:"contactPoints"`
	// Policies brings Grafana's mute timings in as time intervals and its
	// notification policy tree in as this instance's tree (when it has
	// none), mapping contact points to Alerters of the same name.
	Policies bool `json:"policies"`
}

// Hooks into other modules for applying a migration; nil ones are listed
// as not migrated.
type (
	ImportDashboardFunc func(ctx context.Context, r *http.Request, raw json.RawMessage, inputs map[string]string, folder string, keepColours bool) (string, []grafana.PanelReport, error)
	CreateAlerterFunc   func(ctx context.Context, r *http.Request, name, kind string, settings map[string]any) error
)

func (m *Module) applyMigration(w http.ResponseWriter, r *http.Request) {
	if !m.requireObsAdmin(w, r) {
		return
	}
	var in ApplyInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if !m.stepUp(w, r) {
		return
	}
	var raw []byte
	if err := m.DB.QueryRow(r.Context(), `SELECT plan FROM obs_migrations WHERE id::text=$1 AND state IN ('planned','applied')`, r.PathValue("id")).Scan(&raw); err != nil {
		platform.Error(w, 404, "Migration not found or not ready")
		return
	}
	var plan MigrationPlan
	_ = json.Unmarshal(raw, &plan)
	report := map[string]any{}
	var notMigrated []string
	want := map[string]bool{}
	for _, u := range in.Dashboards {
		want[u] = true
	}
	imported := 0
	for _, d := range plan.Dashboards {
		if len(want) > 0 && !want[d.UID] {
			continue
		}
		if m.ImportDashboard == nil {
			notMigrated = append(notMigrated, "dashboard "+d.Title+": the dashboards module is not available")
			continue
		}
		if _, _, err := m.ImportDashboard(r.Context(), r, d.Dashboard, in.Datasources, d.FolderName, in.KeepColours); err != nil {
			notMigrated = append(notMigrated, "dashboard "+d.Title+": "+err.Error())
			continue
		}
		imported++
	}
	report["dashboards"] = imported
	if in.Contacts && len(plan.ContactPoints) > 0 {
		var cps []struct {
			Name     string         `json:"name"`
			Type     string         `json:"type"`
			Settings map[string]any `json:"settings"`
		}
		_ = json.Unmarshal(plan.ContactPoints, &cps)
		n := 0
		for _, cp := range cps {
			if m.CreateAlerter == nil {
				notMigrated = append(notMigrated, "contact point "+cp.Name)
				continue
			}
			if err := m.CreateAlerter(r.Context(), r, cp.Name, cp.Type, cp.Settings); err != nil {
				notMigrated = append(notMigrated, "contact point "+cp.Name+" ("+cp.Type+"): "+err.Error())
				continue
			}
			n++
		}
		report["contactPoints"] = n
	}
	// Policies come after contact points, whose Alerters they name.
	if in.Policies {
		n, tree := m.migratePolicies(r, plan, &notMigrated)
		report["timeIntervals"] = n
		report["policies"] = tree
	} else if len(plan.Policies) > 0 && string(plan.Policies) != "null" {
		notMigrated = append(notMigrated, "notification policies and mute timings: not chosen; the Grafana tree is kept in the plan")
	}
	if in.Rules && len(plan.AlertRules) > 0 {
		report["alertRules"] = "import them from Alert rules → Import with the Grafana format; the file is attached to this plan"
	}
	report["notMigrated"] = notMigrated
	b, _ := json.Marshal(report)
	_, _ = m.DB.Exec(r.Context(), `UPDATE obs_migrations SET report=$2, state='applied', updated_at=now() WHERE id::text=$1`, r.PathValue("id"), b)
	m.audit(r, "observability.migration.apply", "migration:"+r.PathValue("id"), "success", map[string]any{"dashboards": imported, "notMigrated": len(notMigrated)})
	platform.JSON(w, 200, report)
}

// StripPanelActions removes panel Action buttons (a list of objects that
// name an "action") from a dashboard's JSON, wherever they sit, so a
// snapshot or a public dashboard never offers to run anything.
func StripPanelActions(dashboard json.RawMessage) json.RawMessage {
	var v any
	if json.Unmarshal(dashboard, &v) != nil {
		return dashboard
	}
	out, err := json.Marshal(stripActions(v))
	if err != nil {
		return dashboard
	}
	return out
}

func stripActions(v any) any {
	switch x := v.(type) {
	case map[string]any:
		if list, ok := x["actions"].([]any); ok && isActionList(list) {
			delete(x, "actions")
		}
		for k, c := range x {
			x[k] = stripActions(c)
		}
	case []any:
		for i, c := range x {
			x[i] = stripActions(c)
		}
	}
	return v
}

func isActionList(list []any) bool {
	for _, it := range list {
		if o, ok := it.(map[string]any); ok {
			if _, ok := o["action"]; ok {
				return true
			}
		}
	}
	return false
}
