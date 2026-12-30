package observability

// Server-side rendering (docs/DASHBOARDS.md#images-and-pdf): a dashboard or
// one panel drawn as PNG or PDF by the Renderer add-on, a headless browser
// Core drives over DevTools. It is off until an administrator allows it.
//
// Each render is a job held in memory for a minute. Core gives the browser
// a credential for that job alone, added by Core to the browser's requests
// for Core's own origin (probe.Render); every other request the page makes
// is refused. The job's page and data run as the person who asked, with
// their access when the page reads it.

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"wemanageit/internal/platform"
	"wemanageit/internal/probe"
	"wemanageit/internal/telemetry/query"
)

// RendererState is an installed Renderer add-on.
type RendererState struct {
	URL    string
	Status string
}

// DashboardRenderInput asks for a dashboard or panel as a file.
type DashboardRenderInput struct {
	DashboardID string `json:"dashboardId"`
	// PanelID draws one panel; empty draws the dashboard.
	PanelID string `json:"panelId"`
	Format  string `json:"format"` // png or pdf
	Width   int    `json:"width"`
	Height  int    `json:"height"`
	// RangeSeconds is how far back from now the panels read (60 s to 90
	// days); Vars are variable values, as on the dashboard.
	RangeSeconds int                 `json:"rangeSeconds"`
	Vars         map[string][]string `json:"vars"`
}

// Render limits.
const (
	renderConcurrent = 2
	renderTimeout    = 30 * time.Second
	renderJobLife    = 60 * time.Second
	renderMaxBytes   = 20 << 20
	renderBodyLimit  = 64 << 10
	renderMinW       = 320
	renderMaxW       = 3840
	renderMinH       = 200
	renderMaxH       = 4320
	renderHeader     = "X-WMI-Render-Token"
)

// renderJob is a render in progress.
type renderJob struct {
	digest       []byte
	userID       string
	dashboardID  string
	panelID      string
	rangeSeconds int
	vars         query.Vars
	expires      time.Time
}

type renderJobs struct {
	mu   sync.Mutex
	jobs map[string]*renderJob
	sem  chan struct{}
}

func (j *renderJobs) slots() chan struct{} {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.sem == nil {
		j.sem = make(chan struct{}, renderConcurrent)
	}
	return j.sem
}

func (j *renderJobs) add(id string, job *renderJob) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.jobs == nil {
		j.jobs = map[string]*renderJob{}
	}
	now := time.Now()
	for k, v := range j.jobs {
		if now.After(v.expires) {
			delete(j.jobs, k)
		}
	}
	j.jobs[id] = job
}

func (j *renderJobs) drop(id string) {
	j.mu.Lock()
	delete(j.jobs, id)
	j.mu.Unlock()
}

// open finds a live job by its ID and credential.
func (j *renderJobs) open(id, token string) (*renderJob, bool) {
	if token == "" {
		return nil, false
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	job, ok := j.jobs[id]
	if !ok || time.Now().After(job.expires) || subtle.ConstantTimeCompare(job.digest, digest(token)) != 1 {
		return nil, false
	}
	return job, true
}

func (m *Module) registerRender(private, public *http.ServeMux) {
	private.HandleFunc("GET /api/observe/render/status", m.renderStatus)
	private.HandleFunc("POST /api/observe/render", m.render)
	public.HandleFunc("GET /render/api/jobs/{id}", m.renderJobDashboard)
	public.HandleFunc("GET /render/api/jobs/{id}/data", m.renderJobData)
}

// renderer is the first running Renderer add-on's DevTools address.
func (m *Module) renderer(ctx context.Context) (string, bool) {
	if m.Renderers == nil {
		return "", false
	}
	for _, r := range m.Renderers(ctx) {
		if r.URL != "" && r.Status == "running" {
			return r.URL, true
		}
	}
	return "", false
}

// rendererExposed says whether a Renderer is installed but not used because
// its DevTools port listens on every address or a public one (the add-ons
// module marks it "exposed").
func (m *Module) rendererExposed(ctx context.Context) bool {
	if m.Renderers == nil {
		return false
	}
	for _, r := range m.Renderers(ctx) {
		if r.Status == "exposed" {
			return true
		}
	}
	return false
}

func (m *Module) renderStatus(w http.ResponseWriter, r *http.Request) {
	_, installed := m.renderer(r.Context())
	platform.JSON(w, 200, map[string]bool{"installed": installed, "enabled": m.Current().sharing().Rendering})
}

// checkRender checks a render request's size and range.
func checkRender(in *DashboardRenderInput) string {
	switch in.Format {
	case "":
		in.Format = "png"
	case "png", "pdf":
	default:
		return "format: png or pdf"
	}
	if in.Width == 0 {
		in.Width = 1600
	}
	if in.Height == 0 {
		in.Height = 900
	}
	if in.Width < renderMinW || in.Width > renderMaxW || in.Height < renderMinH || in.Height > renderMaxH {
		return "width: 320 to 3840; height: 200 to 4320"
	}
	if in.RangeSeconds == 0 {
		in.RangeSeconds = 6 * 3600
	}
	if in.RangeSeconds < 60 || in.RangeSeconds > 90*24*3600 {
		return "rangeSeconds: 60 to 7776000 (90 days)"
	}
	if len(in.Vars) > 50 {
		return "vars: at most 50"
	}
	return ""
}

func (m *Module) render(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, renderBodyLimit)
	var in DashboardRenderInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if !m.Current().sharing().Rendering {
		platform.Error(w, 403, "Rendering is turned off; an administrator can turn it on in Settings, Observability")
		return
	}
	if msg := checkRender(&in); msg != "" {
		platform.Error(w, 400, msg)
		return
	}
	u := user(r)
	if _, err := uuid.Parse(in.DashboardID); err != nil {
		platform.Error(w, 400, "dashboardId: a dashboard ID")
		return
	}
	// The person must see the dashboard; the drawing runs as them.
	if _, _, _, err := m.dashboardAccess(r.Context(), in.DashboardID, u.ID); err != nil {
		platform.Error(w, 404, "Dashboard not found")
		return
	}
	browser, ok := m.renderer(r.Context())
	if !ok {
		if m.rendererExposed(r.Context()) {
			platform.Error(w, 503, "The Renderer is not used: its DevTools port has no password and listens on every address or a public one. Reinstall it with the listen address 127.0.0.1 or a private address only Core reaches")
			return
		}
		platform.Error(w, 503, "Rendering needs the Renderer add-on, installed and running")
		return
	}
	core := ""
	if m.CoreURL != nil {
		core = strings.TrimSuffix(m.CoreURL(r.Context()), "/")
	}
	cu, err := url.Parse(core)
	if err != nil || cu.Host == "" {
		platform.Error(w, 503, "Core's public address is not set (Settings, General), so the Renderer cannot reach it")
		return
	}
	sem := m.renders.slots()
	select {
	case sem <- struct{}{}:
	default:
		w.Header().Set("Retry-After", "10")
		platform.Error(w, 429, "Two drawings are already running; try again in a moment")
		return
	}
	defer func() { <-sem }()
	vars := query.Vars{}
	for k, v := range in.Vars {
		vars[k] = query.Var{Values: v}
	}
	id := uuid.NewString()
	token, d := newKey()
	m.renders.add(id, &renderJob{digest: d, userID: u.ID, dashboardID: in.DashboardID, panelID: in.PanelID,
		rangeSeconds: in.RangeSeconds, vars: vars, expires: time.Now().Add(renderJobLife)})
	defer m.renders.drop(id)
	ctx, cancel := context.WithTimeout(r.Context(), renderTimeout)
	defer cancel()
	origin := cu.Scheme + "://" + cu.Host
	b, err := probe.Render(ctx, &probe.Env{}, probe.RenderOptions{Browser: browser, PageURL: origin + "/render/jobs/" + id, CoreOrigin: origin,
		Header: renderHeader, HeaderValue: token, Format: in.Format, Width: in.Width, Height: in.Height, MaxBytes: renderMaxBytes,
		ReadyExpression: "document.body && document.body.dataset.ready === 'true'"})
	outcome := "success"
	if err != nil {
		outcome = "failure"
	}
	m.audit(r, "observability.render", "dashboard:"+in.DashboardID, outcome, map[string]any{"panel": in.PanelID, "format": in.Format,
		"width": in.Width, "height": in.Height, "rangeSeconds": in.RangeSeconds})
	if err != nil {
		status := 502
		if errors.Is(err, probe.ErrRenderRefused) {
			status = 400
		}
		platform.Error(w, status, err.Error())
		return
	}
	name := "dashboard"
	if in.PanelID != "" {
		name = "panel"
	}
	if in.Format == "pdf" {
		w.Header().Set("Content-Type", "application/pdf")
	} else {
		w.Header().Set("Content-Type", "image/png")
	}
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+"."+in.Format+`"`)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(b)
}

// PageDrawing is a page of Core another module has drawn: Path, with a
// credential in Header that only that page's requests carry.
type PageDrawing struct {
	Path                string
	Header, HeaderValue string
	Format              string
	Width, Height       int
	// Ready is evaluated until it is true; HeightExpression then says how
	// high the page is.
	Ready, HeightExpression string
}

// DrawPage draws a page of Core with the Renderer add-on, under the same
// setting and limits as dashboards. It waits its turn.
func (m *Module) DrawPage(ctx context.Context, d PageDrawing) ([]byte, error) {
	if !m.Current().sharing().Rendering {
		return nil, errors.New("Drawing is turned off; an administrator can turn on PNG and PDF rendering in Settings, Observability")
	}
	browser, ok := m.renderer(ctx)
	if !ok {
		return nil, errors.New("Drawing needs the Renderer add-on, installed and running on an address only Core reaches")
	}
	core := ""
	if m.CoreURL != nil {
		core = m.CoreURL(ctx)
	}
	cu, err := url.Parse(core)
	if err != nil || cu.Host == "" {
		return nil, errors.New("Core's public address is not set (Settings, General), so the Renderer cannot reach it")
	}
	sem := m.renders.slots()
	select {
	case sem <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(time.Minute):
		return nil, errors.New("Other drawings took too long; try again in a moment")
	}
	defer func() { <-sem }()
	ctx, cancel := context.WithTimeout(ctx, renderTimeout)
	defer cancel()
	origin := cu.Scheme + "://" + cu.Host
	return probe.Render(ctx, &probe.Env{}, probe.RenderOptions{Browser: browser, PageURL: origin + d.Path, CoreOrigin: origin,
		Header: d.Header, HeaderValue: d.HeaderValue, Format: d.Format, Width: d.Width, Height: d.Height, MaxBytes: maxPageBytes,
		ReadyExpression: d.Ready, HeightExpression: d.HeightExpression})
}

// maxPageBytes is as much as one notification may carry in a file.
const maxPageBytes = 5 << 20

// RenderPage serves the render job's page (the public dashboard page) to
// the Renderer's browser, with the job's credential only.
func (m *Module) RenderPage(file string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token := r.Header.Get(renderHeader)
		r = cleanPublicKeepPath(w, r)
		if _, ok := m.renders.open(r.PathValue("id"), token); !ok {
			notFoundPublic(w)
			return
		}
		servePage(w, file, PublicPagePolicy)
	}
}

// renderJobOf opens the job a request is for, dropping any session.
func (m *Module) renderJobOf(w http.ResponseWriter, r *http.Request) (*renderJob, *http.Request, bool) {
	token := r.Header.Get(renderHeader)
	raw := r.URL.RawQuery
	r = cleanPublicKeepPath(w, r)
	r.URL.RawQuery = raw
	job, ok := m.renders.open(r.PathValue("id"), token)
	if !ok {
		notFoundPublic(w)
		return nil, r, false
	}
	return job, r, true
}

// renderView is the job's dashboard as the page draws it: one panel full
// width, or every panel; no controls.
func (m *Module) renderView(ctx context.Context, job *renderJob) (PublicDashboard, json.RawMessage, error) {
	dash, _, _, err := m.dashboardAccess(ctx, job.dashboardID, job.userID)
	if err != nil {
		return PublicDashboard{}, nil, err
	}
	v := publicView(dash, publicLink{maxRange: job.rangeSeconds, defRange: job.rangeSeconds})
	v.Ranges, v.Variables = []int{job.rangeSeconds}, []PublicVariable{}
	if job.panelID != "" {
		var one []PublicPanel
		for _, p := range v.Panels {
			if p.ID == job.panelID {
				p.X, p.Y, p.W = 0, 0, v.Columns
				one = append(one, p)
			}
		}
		v.Panels = one
		if v.Panels == nil {
			v.Panels = []PublicPanel{}
		}
	}
	return v, dash, nil
}

func (m *Module) renderJobDashboard(w http.ResponseWriter, r *http.Request) {
	job, r, ok := m.renderJobOf(w, r)
	if !ok {
		return
	}
	v, _, err := m.renderView(r.Context(), job)
	if err != nil {
		notFoundPublic(w)
		return
	}
	platform.JSON(w, 200, v)
}

func (m *Module) renderJobData(w http.ResponseWriter, r *http.Request) {
	job, r, ok := m.renderJobOf(w, r)
	if !ok {
		return
	}
	_, dash, err := m.renderView(r.Context(), job)
	if err != nil {
		notFoundPublic(w)
		return
	}
	metrics, logs, err := m.reachScopes(r.Context(), job.userID)
	if err != nil {
		notFoundPublic(w)
		return
	}
	reach, u, err := m.ReachOf(r.Context(), job.userID)
	if err != nil || reach == nil {
		notFoundPublic(w)
		return
	}
	vars := query.Vars{}
	for _, v := range dashboardVariables(dash) {
		vars[v.Name] = savedVar(v)
	}
	for k, v := range job.vars {
		vars[k] = v
	}
	out, err := m.runPanelsAs(r.Context(), fixedScope{metrics: metrics, logs: logs, user: u}, dash, time.Duration(job.rangeSeconds)*time.Second, time.Now(), vars, job.panelID, 0)
	if err != nil {
		notFoundPublic(w)
		return
	}
	platform.JSON(w, 200, out)
}
