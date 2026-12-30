package apps

import (
	"bytes"
	"context"
	"crypto/subtle"
	_ "embed"
	"encoding/json"
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/modules/schedules"
	"wemanageit/internal/platform"
)

// A report is a picture or PDF of an app, sent on a schedule to Alerters.
// The Renderer add-on's browser opens the app's page here (reportPage)
// with a credential for that one drawing, and the app runs as the person
// who saved the report: it shows what they may see.

// Report is a scheduled report of an app.
type Report struct {
	ID    string `json:"id"`
	AppID string `json:"appId"`
	Name  string `json:"name"`
	// Format is png or pdf; Width is the page's width in pixels.
	Format string `json:"format"`
	Width  int    `json:"width"`
	// Query is the address's values, such as day=today, which the app
	// reads as url.query.
	Query string `json:"query"`
	// Schedule is a five-field cron expression in Timezone.
	Schedule string `json:"schedule"`
	Timezone string `json:"timezone"`
	// Recipients are Alerter IDs.
	Recipients []string `json:"recipients"`
	Enabled    bool     `json:"enabled"`
	// RunAs is who the app is opened as: whoever saved the report last.
	RunAs     string     `json:"runAs"`
	NextRun   *time.Time `json:"nextRun"`
	LastRun   *time.Time `json:"lastRun"`
	LastError string     `json:"lastError"`
	Version   int        `json:"version"`
}

// ReportInput saves a report.
type ReportInput struct {
	Name       string   `json:"name"`
	Format     string   `json:"format"`
	Width      int      `json:"width"`
	Query      string   `json:"query"`
	Schedule   string   `json:"schedule"`
	Timezone   string   `json:"timezone"`
	Recipients []string `json:"recipients"`
	Enabled    bool     `json:"enabled"`
	Version    int      `json:"version"`
}

// Drawing asks the Renderer for a page of Core.
type Drawing struct {
	Path                 string
	Header, HeaderValue  string
	Format               string
	Width, Height        int
	Ready, HeightWhenSet string
}

// ReportFile is a drawn report on its way to Alerters.
type ReportFile struct {
	Key, Name, App, Path string
	FileName, Type       string
	Data                 []byte
	Recipients           []string
}

const reportColumns = `r.id::text,r.app_id::text,r.name,r.format,r.width,r.query,r.schedule,r.timezone,r.recipients,r.enabled,COALESCE(u.username,''),r.next_run,r.last_run,r.last_error,r.version`
const reportFrom = ` FROM app_reports r LEFT JOIN users u ON u.id=r.run_as`

func scanReport(row interface{ Scan(...any) error }) (Report, error) {
	var p Report
	var recipients []byte
	err := row.Scan(&p.ID, &p.AppID, &p.Name, &p.Format, &p.Width, &p.Query, &p.Schedule, &p.Timezone, &recipients, &p.Enabled, &p.RunAs, &p.NextRun, &p.LastRun, &p.LastError, &p.Version)
	_ = json.Unmarshal(recipients, &p.Recipients)
	if p.Recipients == nil {
		p.Recipients = []string{}
	}
	return p, err
}

func (m *Module) reports(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT `+reportColumns+reportFrom+` WHERE r.app_id::text=$1 ORDER BY r.name`, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 500, "Could not load the reports")
		return
	}
	defer rows.Close()
	out := []Report{}
	for rows.Next() {
		if p, err := scanReport(rows); err == nil {
			out = append(out, p)
		}
	}
	platform.JSON(w, 200, out)
}

func (in *ReportInput) check() (time.Time, error) {
	var none time.Time
	in.Name, in.Query = strings.TrimSpace(in.Name), strings.TrimPrefix(strings.TrimSpace(in.Query), "?")
	if in.Width == 0 {
		in.Width = 1280
	}
	if in.Timezone == "" {
		in.Timezone = "UTC"
	}
	switch {
	case in.Name == "" || len(in.Name) > 120:
		return none, errors.New("Name the report, in up to 120 characters")
	case in.Format != "png" && in.Format != "pdf":
		return none, errors.New("A report is a PNG or a PDF")
	case in.Width < 360 || in.Width > 3840:
		return none, errors.New("Use a width of 360 to 3840 pixels")
	case len(in.Query) > 2000:
		return none, errors.New("The address values are too long")
	case len(in.Recipients) == 0 || len(in.Recipients) > 20:
		return none, errors.New("Choose 1 to 20 Alerters to send it to")
	}
	if _, err := url.ParseQuery(in.Query); err != nil {
		return none, errors.New("Write address values as day=today&team=shop")
	}
	for _, id := range in.Recipients {
		if !uuidPattern.MatchString(id) {
			return none, errors.New("Recipients are Alerter IDs")
		}
	}
	return schedules.Next(in.Schedule, in.Timezone, time.Now())
}

func (m *Module) saveReport(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in ReportInput
	if !platform.Decode(w, r, &in) {
		return
	}
	next, err := in.check()
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	var found int
	if m.DB.QueryRow(r.Context(), `SELECT count(*) FROM alerters WHERE id::text=ANY($1)`, in.Recipients).Scan(&found) != nil || found != len(in.Recipients) {
		platform.Error(w, 400, "One of these Alerters does not exist any more")
		return
	}
	u, appID, id := platform.CurrentUser(r), r.PathValue("id"), r.PathValue("report")
	recipients, _ := json.Marshal(in.Recipients)
	var ok bool
	if id == "" {
		id = platform.ID()
		err = m.DB.QueryRow(r.Context(), `INSERT INTO app_reports(id,app_id,name,format,width,query,schedule,timezone,recipients,enabled,run_as,next_run)
 SELECT $1,id,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12 FROM apps WHERE id::text=$2 AND NOT draft RETURNING true`,
			id, appID, in.Name, in.Format, in.Width, in.Query, in.Schedule, in.Timezone, recipients, in.Enabled, u.ID, next).Scan(&ok)
	} else {
		err = m.DB.QueryRow(r.Context(), `UPDATE app_reports SET name=$3,format=$4,width=$5,query=$6,schedule=$7,timezone=$8,recipients=$9,enabled=$10,run_as=$11,next_run=$12,version=version+1
 WHERE id::text=$1 AND app_id::text=$2 AND version=$13 RETURNING true`,
			id, appID, in.Name, in.Format, in.Width, in.Query, in.Schedule, in.Timezone, recipients, in.Enabled, u.ID, next, in.Version).Scan(&ok)
	}
	if err != nil {
		platform.Error(w, 409, "The report changed or was deleted; reload it first")
		return
	}
	platform.Audit(m.DB, r, "app.report.save", appID, "success")
	p, err := scanReport(m.DB.QueryRow(r.Context(), `SELECT `+reportColumns+reportFrom+` WHERE r.id::text=$1`, id))
	if err != nil {
		platform.Error(w, 500, "Could not load the report")
		return
	}
	platform.JSON(w, 200, p)
}

func (m *Module) deleteReport(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM app_reports WHERE id::text=$1 AND app_id::text=$2`, r.PathValue("report"), r.PathValue("id"))
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Report not found")
		return
	}
	platform.Audit(m.DB, r, "app.report.delete", r.PathValue("id"), "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// sendReport draws a report now and sends it.
func (m *Module) sendReport(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var app string
	if m.DB.QueryRow(r.Context(), `SELECT app_id::text FROM app_reports WHERE id::text=$1`, r.PathValue("report")).Scan(&app) != nil || app != r.PathValue("id") {
		platform.Error(w, 404, "Report not found")
		return
	}
	err := m.report(r.Context(), r.PathValue("report"))
	outcome := "success"
	if err != nil {
		outcome = "failure"
	}
	platform.Audit(m.DB, r, "app.report.send", app, outcome)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// RunReports sends reports when they are due, on the active Core.
func (m *Module) RunReports(ctx context.Context) error {
	go func() {
		t := time.NewTicker(20 * time.Second)
		defer t.Stop()
		for {
			m.Due(ctx)
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
	return nil
}

// Due sends the reports whose time has come.
func (m *Module) Due(ctx context.Context) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,schedule,timezone FROM app_reports WHERE enabled AND next_run<=now() ORDER BY next_run LIMIT 50`)
	if err != nil {
		return
	}
	type due struct{ id, schedule, timezone string }
	var list []due
	for rows.Next() {
		var d due
		if rows.Scan(&d.id, &d.schedule, &d.timezone) == nil {
			list = append(list, d)
		}
	}
	rows.Close()
	for _, d := range list {
		// The next time is set first: a report Core stops in is not sent
		// twice. A schedule with no next time stops.
		next, err := schedules.Next(d.schedule, d.timezone, time.Now())
		var at *time.Time
		if err == nil {
			at = &next
		}
		if tag, err := m.DB.Exec(ctx, `UPDATE app_reports SET next_run=$2 WHERE id::text=$1 AND next_run<=now()`, d.id, at); err != nil || tag.RowsAffected() == 0 {
			continue
		}
		_ = m.report(ctx, d.id)
	}
}

// report draws one report and sends it, and keeps how that went.
func (m *Module) report(ctx context.Context, id string) error {
	err := m.drawReport(ctx, id)
	text := ""
	if err != nil {
		text = short(err.Error(), 1000)
	}
	_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE app_reports SET last_run=now(),last_error=$2 WHERE id::text=$1`, id, text)
	return err
}

var fileChars = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

func (m *Module) drawReport(ctx context.Context, id string) error {
	if m.Draw == nil || m.Send == nil {
		return errors.New("Reports need the Renderer add-on and Alerters")
	}
	var user string
	if err := m.DB.QueryRow(ctx, `SELECT run_as::text FROM app_reports WHERE id::text=$1`, id).Scan(&user); err != nil {
		return errors.New("Report not found")
	}
	p, err := scanReport(m.DB.QueryRow(ctx, `SELECT `+reportColumns+reportFrom+` WHERE r.id::text=$1`, id))
	if err != nil {
		return errors.New("Report not found")
	}
	a, err := scan(m.DB.QueryRow(ctx, `SELECT `+columns+from+` WHERE a.id::text=$1`, p.AppID))
	if err != nil {
		return errors.New("App not found")
	}
	if a.deployed == nil {
		return errors.New("Deploy the app first; reports show what is deployed")
	}
	key := platform.ID()
	token := strings.ReplaceAll(platform.ID()+platform.ID(), "-", "")
	m.drawings.add(key, &drawing{token: token, user: user, path: a.Path, query: p.Query, expires: time.Now().Add(2 * time.Minute)})
	defer m.drawings.drop(key)
	data, err := m.Draw(ctx, Drawing{Path: "/render/apps/" + key, Header: renderHeader, HeaderValue: token, Format: p.Format, Width: p.Width, Height: 900,
		Ready: "document.body && document.body.dataset.ready === 'true'", HeightWhenSet: "Number(document.body.dataset.height) || 0"})
	if problem := m.drawings.problem(key); problem != "" {
		return errors.New(problem)
	}
	if err != nil {
		return err
	}
	name := strings.Trim(fileChars.ReplaceAllString(p.Name, "-"), "-._")
	if name == "" {
		name = "report"
	}
	kind := "image/png"
	if p.Format == "pdf" {
		kind = "application/pdf"
	}
	return m.Send(ctx, ReportFile{Key: "app:report:" + p.ID, Name: p.Name, App: a.Name, Path: a.Path, FileName: name + "." + p.Format, Type: kind, Data: data, Recipients: p.Recipients})
}

// ---- The page the Renderer opens ----

const renderHeader = "X-WMI-Render-Token"

type drawing struct {
	token, user, path, query, problem string
	expires                           time.Time
}

type drawings struct {
	mu   sync.Mutex
	jobs map[string]*drawing
}

func (d *drawings) add(id string, j *drawing) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.jobs == nil {
		d.jobs = map[string]*drawing{}
	}
	d.jobs[id] = j
}

func (d *drawings) drop(id string) {
	d.mu.Lock()
	delete(d.jobs, id)
	d.mu.Unlock()
}

func (d *drawings) problem(id string) string {
	d.mu.Lock()
	defer d.mu.Unlock()
	if j := d.jobs[id]; j != nil {
		return j.problem
	}
	return ""
}

func (d *drawings) open(id, token string) (drawing, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	j := d.jobs[id]
	if j == nil || token == "" || time.Now().After(j.expires) || subtle.ConstantTimeCompare([]byte(j.token), []byte(token)) != 1 {
		return drawing{}, false
	}
	return *j, true
}

//go:embed report.html
var reportHTML string

var reportTemplate = template.Must(template.New("report").Parse(reportHTML))

// as answers a request of the page the way the app's own address does, for
// the report's person.
func (m *Module) as(r *http.Request, d drawing, method string, h http.HandlerFunc, body any, values map[string]string) (int, []byte) {
	var u platform.User
	if m.DB.QueryRow(r.Context(), `SELECT id,username,role FROM users WHERE id::text=$1 AND status='active'`, d.user).Scan(&u.ID, &u.Username, &u.Role) != nil {
		return 403, []byte(`{"error":"The person this report opens the app as has no active account"}`)
	}
	raw, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(platform.WithUser(r.Context(), u), method, "/", bytes.NewReader(raw))
	if err != nil {
		return 500, []byte(`{"error":"The app cannot be reached"}`)
	}
	req.Header.Set("Content-Type", "application/json")
	req.SetPathValue("path", d.path)
	for k, v := range values {
		req.SetPathValue(k, v)
	}
	res := &answer{status: 200, header: http.Header{}}
	h(res, req)
	return res.status, res.body.Bytes()
}

// answer keeps what a handler answers.
type answer struct {
	status int
	header http.Header
	body   bytes.Buffer
}

func (a *answer) Header() http.Header         { return a.header }
func (a *answer) WriteHeader(status int)      { a.status = status }
func (a *answer) Write(b []byte) (int, error) { return a.body.Write(b) }

func (m *Module) reportPage(w http.ResponseWriter, r *http.Request) {
	d, ok := m.drawings.open(r.PathValue("id"), r.Header.Get(renderHeader))
	if !ok {
		http.NotFound(w, r)
		return
	}
	status, body := m.as(r, d, "GET", m.info, nil, nil)
	var info Info
	if status != 200 || json.Unmarshal(body, &info) != nil {
		var out struct{ Error string }
		_ = json.Unmarshal(body, &out)
		m.refuse(r.PathValue("id"), out.Error)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<!doctype html><body data-ready="true"></body>`))
		return
	}
	query := map[string]string{}
	if v, err := url.ParseQuery(d.query); err == nil {
		for k := range v {
			query[k] = v.Get(k)
		}
	}
	nonce := strings.ReplaceAll(platform.ID(), "-", "")
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Security-Policy", "default-src 'none'; script-src 'nonce-"+nonce+"'; style-src 'nonce-"+nonce+"'; connect-src 'self'; frame-src 'self'; base-uri 'none'; form-action 'none'")
	_ = reportTemplate.Execute(w, map[string]any{"Nonce": nonce, "Name": info.Name, "Context": appContext(info, query),
		"Source": "/app-files/" + url.PathEscape(info.Path) + "/" + info.Build + "/?report=1", "Call": "/render/apps/" + r.PathValue("id") + "/call"})
}

// refuse keeps why a drawing cannot show its app.
func (m *Module) refuse(id, problem string) {
	if problem == "" {
		problem = "The app does not open"
	}
	m.drawings.mu.Lock()
	defer m.drawings.mu.Unlock()
	if j := m.drawings.jobs[id]; j != nil {
		j.problem = problem
	}
}

// reportCall relays what the app asks for while it is drawn.
func (m *Module) reportCall(w http.ResponseWriter, r *http.Request) {
	d, ok := m.drawings.open(r.PathValue("id"), r.Header.Get(renderHeader))
	if !ok {
		http.NotFound(w, r)
		return
	}
	var in struct {
		Op     string          `json:"op"`
		Name   string          `json:"name"`
		Args   map[string]any  `json:"args"`
		Action string          `json:"action"`
		Query  json.RawMessage `json:"query"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(&in); err != nil {
		platform.Error(w, 400, "Invalid request body")
		return
	}
	var h http.HandlerFunc
	var body any = CallInput{Args: in.Args}
	values := map[string]string{"name": in.Name}
	switch in.Op {
	case "backend":
		h = m.callBackend
	case "query":
		h = m.callQuery
	case "table":
		h, values = m.callTable, map[string]string{"table": in.Name}
		if len(in.Query) == 0 {
			in.Query = json.RawMessage("{}")
		}
		body = map[string]any{"action": in.Action, "query": in.Query}
	default:
		platform.Error(w, 400, "Unknown request")
		return
	}
	status, out := m.as(r, d, "POST", h, body, values)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(out)
}

// AppContext is what an app knows about where it runs.
type AppContext struct {
	User      Viewer       `json:"user"`
	Workspace AppWorkspace `json:"workspace"`
	URL       AppURL       `json:"url"`
}

// AppWorkspace is the workspace an app is in.
type AppWorkspace struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// AppURL is the address an app is opened at.
type AppURL struct {
	Path  string            `json:"path"`
	Query map[string]string `json:"query"`
}

func appContext(i Info, query map[string]string) AppContext {
	return AppContext{User: i.User, Workspace: i.Workspace, URL: AppURL{Path: "/apps/" + i.Path, Query: query}}
}

// Recipient is an Alerter a report may go to.
type Recipient struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Kind string `json:"kind"`
}

// recipients lists the enabled Alerters, by name, without their settings.
func (m *Module) recipients(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT id::text,name,kind FROM alerters WHERE enabled ORDER BY name`)
	if err != nil {
		platform.Error(w, 500, "Could not load the Alerters")
		return
	}
	defer rows.Close()
	out := []Recipient{}
	for rows.Next() {
		var a Recipient
		if rows.Scan(&a.ID, &a.Name, &a.Kind) == nil {
			out = append(out, a)
		}
	}
	slices.SortFunc(out, func(a, b Recipient) int { return strings.Compare(a.Name, b.Name) })
	platform.JSON(w, 200, out)
}
