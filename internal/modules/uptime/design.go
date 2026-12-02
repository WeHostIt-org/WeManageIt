package uptime

import (
	"context"
	"embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// A page's design is its template and CSS (design §5.2). The editor saves
// a draft, previews it with the page's live data and publishes it:
//
//   - uptime_page_drafts holds at most one draft per page. Its template is
//     sanitized on save; its CSS is kept as written, rebuilt when it is
//     clean, so an author can fix what was refused. Nothing renders a
//     draft except the preview, which sanitizes both again.
//   - Publishing copies the draft into a new version in
//     uptime_page_designs (the history) and makes it live: the page's
//     template column and its css column (the same CSS the page editor's
//     Custom CSS section edits). The draft is then removed.
//   - theme only labels which starter a design began from: picking a
//     starter copies its template and CSS into the draft, so the published
//     CSS is always exactly what the editor saved.
//   - An empty published template means the built-in layout.

// schema5 adds page designs: published versions, drafts and the page's
// live template.
const schema5 = `CREATE TABLE uptime_page_designs(page_id uuid NOT NULL REFERENCES uptime_pages(id) ON DELETE CASCADE,version integer NOT NULL,
 template text NOT NULL DEFAULT '',css text NOT NULL DEFAULT '',theme text NOT NULL DEFAULT '',author text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now(),PRIMARY KEY(page_id,version));
CREATE TABLE uptime_page_drafts(page_id uuid PRIMARY KEY REFERENCES uptime_pages(id) ON DELETE CASCADE,template text NOT NULL DEFAULT '',
 css text NOT NULL DEFAULT '',theme text NOT NULL DEFAULT '',updated_by text NOT NULL DEFAULT '',updated_at timestamptz NOT NULL DEFAULT now());
ALTER TABLE uptime_pages ADD COLUMN template text NOT NULL DEFAULT '';`

// Design is a page's published design or its draft.
type Design struct {
	// Version is the published version; drafts have none.
	Version   *int      `json:"version,omitempty"`
	Template  string    `json:"template"`
	CSS       string    `json:"css"`
	Theme     string    `json:"theme"`
	Author    string    `json:"author"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// Starter is a starter design to copy into a draft.
type Starter struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Template    string `json:"template"`
	CSS         string `json:"css"`
	// Theme is the colour theme the starter is drawn for.
	Theme string `json:"theme"`
}

// PageDesign is GET /api/uptime/pages/{id}/design.
type PageDesign struct {
	Published *Design         `json:"published"`
	Draft     *Design         `json:"draft"`
	Starters  []Starter       `json:"starters"`
	Reference DesignReference `json:"reference"`
}

// DesignInput saves a draft or asks for a preview.
type DesignInput struct {
	Template string `json:"template"`
	CSS      string `json:"css"`
	// Theme is the colour theme the design is drawn for: auto, light or
	// dark, which publishing sets on the page, or "" for the page's own.
	Theme string `json:"theme"`
}

// DesignDraft is a saved draft and what saving it changed or refused.
type DesignDraft struct {
	Draft    Design    `json:"draft"`
	Findings []Finding `json:"findings"`
}

// DesignPublishInput publishes the draft the editor last saw.
type DesignPublishInput struct {
	ExpectedDraftUpdatedAt time.Time `json:"expectedDraftUpdatedAt"`
}

// DesignPublished is the newly published design.
type DesignPublished struct {
	Published Design `json:"published"`
}

// DesignVersion is one published version.
type DesignVersion struct {
	Version   int       `json:"version"`
	Author    string    `json:"author"`
	CreatedAt time.Time `json:"createdAt"`
	Theme     string    `json:"theme"`
}

// DesignPreview is a rendered preview.
type DesignPreview struct {
	HTML     string    `json:"html"`
	Findings []Finding `json:"findings"`
}

// DesignProblem is a 400 answer with the findings that caused it.
type DesignProblem struct {
	Error    string    `json:"error"`
	Findings []Finding `json:"findings"`
}

//go:embed statuspage/starters
var starterFiles embed.FS

var starters = loadStarters()

func loadStarters() []Starter {
	dirs, err := fs.ReadDir(starterFiles, "statuspage/starters")
	if err != nil {
		panic(err)
	}
	type ordered struct {
		Starter
		order int
	}
	var list []ordered
	for _, d := range dirs {
		if !d.IsDir() {
			continue
		}
		read := func(name string) string {
			b, err := starterFiles.ReadFile(path.Join("statuspage/starters", d.Name(), name))
			if err != nil {
				panic(err)
			}
			return string(b)
		}
		var meta struct {
			Name        string `json:"name"`
			Description string `json:"description"`
			Theme       string `json:"theme"`
			Order       int    `json:"order"`
		}
		if err := json.Unmarshal([]byte(read("meta.json")), &meta); err != nil {
			panic("starter " + d.Name() + ": " + err.Error())
		}
		list = append(list, ordered{Starter{ID: d.Name(), Name: meta.Name, Description: meta.Description, Template: read("template.html"), CSS: read("style.css"), Theme: meta.Theme}, meta.Order})
	}
	slices.SortFunc(list, func(a, b ordered) int { return a.order - b.order })
	out := make([]Starter, len(list))
	for i, s := range list {
		out[i] = s.Starter
	}
	return out
}

// validTheme says whether theme is a design's colour theme: the page's
// own (""), the visitor's system ("auto"), "light" or "dark".
func validTheme(theme string) bool {
	return theme == "" || theme == "auto" || theme == "light" || theme == "dark"
}

// previewLimit allows each user 20 previews in 10 seconds.
type previewLimit struct {
	mu   sync.Mutex
	seen map[string][]time.Time
}

var previews = &previewLimit{seen: map[string][]time.Time{}}

func (l *previewLimit) allow(user string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	cut := now.Add(-10 * time.Second)
	if len(l.seen) > 1000 {
		for k, list := range l.seen {
			if len(list) == 0 || list[len(list)-1].Before(cut) {
				delete(l.seen, k)
			}
		}
	}
	list := slices.DeleteFunc(l.seen[user], func(t time.Time) bool { return t.Before(cut) })
	if len(list) >= 20 {
		l.seen[user] = list
		return false
	}
	l.seen[user] = append(list, now)
	return true
}

// RegisterDesign adds the design editor's routes.
func (m *Module) registerDesign(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/uptime/pages/{id}/design", m.design)
	mux.HandleFunc("PUT /api/uptime/pages/{id}/design/draft", m.saveDraft)
	mux.HandleFunc("DELETE /api/uptime/pages/{id}/design/draft", m.discardDraft)
	mux.HandleFunc("POST /api/uptime/pages/{id}/design/publish", m.publishDesign)
	mux.HandleFunc("GET /api/uptime/pages/{id}/design/versions", m.designVersions)
	mux.HandleFunc("POST /api/uptime/pages/{id}/design/versions/{version}/restore", m.restoreDesign)
	mux.HandleFunc("POST /api/uptime/pages/{id}/design/preview", m.previewDesign)
}

// designPage reads the page a design route names, answering 404 itself.
func (m *Module) designPage(w http.ResponseWriter, r *http.Request) (Page, bool) {
	id := r.PathValue("id")
	if !uuidPattern.MatchString(id) {
		platform.Error(w, 404, "Status page not found")
		return Page{}, false
	}
	p, err := m.loadPage(r.Context(), "id=$1", id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			platform.Error(w, 404, "Status page not found")
		} else {
			platform.Error(w, 500, "Could not load the page")
		}
		return Page{}, false
	}
	return p, true
}

func (m *Module) loadDraft(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, pageID string, lock bool) (*Design, error) {
	sql := `SELECT template,css,theme,updated_by,updated_at FROM uptime_page_drafts WHERE page_id=$1`
	if lock {
		sql += ` FOR UPDATE`
	}
	var d Design
	err := q.QueryRow(ctx, sql, pageID).Scan(&d.Template, &d.CSS, &d.Theme, &d.Author, &d.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &d, nil
}

// published is the page's live design: its template and CSS, labelled with
// the newest version. A page whose CSS was set in the page editor and that
// never published a design has a published design without a version.
func (m *Module) published(ctx context.Context, p Page) (*Design, error) {
	d := Design{Template: p.Template, CSS: p.CSS, UpdatedAt: p.UpdatedAt}
	var version int
	err := m.DB.QueryRow(ctx, `SELECT version,theme,author,created_at FROM uptime_page_designs WHERE page_id=$1 ORDER BY version DESC LIMIT 1`, p.ID).
		Scan(&version, &d.Theme, &d.Author, &d.UpdatedAt)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		if p.Template == "" && p.CSS == "" {
			return nil, nil
		}
	case err != nil:
		return nil, err
	default:
		d.Version = &version
	}
	return &d, nil
}

func (m *Module) design(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	p, ok := m.designPage(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	pub, err := m.published(ctx, p)
	if err != nil {
		platform.Error(w, 500, "Could not load the design")
		return
	}
	draft, err := m.loadDraft(ctx, m.DB, p.ID, false)
	if err != nil {
		platform.Error(w, 500, "Could not load the design")
		return
	}
	platform.JSON(w, 200, PageDesign{Published: pub, Draft: draft, Starters: starters, Reference: designReference()})
}

// checkDesign validates a design's sizes and theme and sanitizes its
// template. It answers 400 itself when the design cannot be read at all.
func checkDesign(w http.ResponseWriter, in *DesignInput, o tmplOptions) (string, []Finding, bool) {
	if !validTheme(in.Theme) {
		platform.Error(w, 400, "The theme is auto, light, dark or empty")
		return "", nil, false
	}
	if len(in.CSS) > MaxCSS {
		f := Finding{Kind: "limit", Message: "The CSS is larger than 256 KiB"}
		platform.JSON(w, 400, DesignProblem{Error: f.Message, Findings: []Finding{f}})
		return "", nil, false
	}
	tmpl, findings, err := sanitizeTemplate(in.Template, o)
	if err != nil {
		var te *errTemplate
		if errors.As(err, &te) {
			platform.JSON(w, 400, DesignProblem{Error: te.msg, Findings: orEmpty(te.findings)})
		} else {
			platform.Error(w, 400, err.Error())
		}
		return "", nil, false
	}
	return tmpl, findings, true
}

func orEmpty(f []Finding) []Finding {
	if f == nil {
		return []Finding{}
	}
	return f
}

// renderDesign renders page p with a template and CSS as the public page
// would, from the page's live data, and returns what sanitizing, the slots
// and the CSS changed or refused, with positions in tmpl as given. It
// saves nothing and caches nothing.
func (m *Module) renderDesign(ctx context.Context, p Page, tmpl, css, theme string) (string, []Finding, error) {
	p.Template, p.CSS = tmpl, css
	if theme != "" {
		p.Theme = theme
	}
	d, err := m.pageDataFor(ctx, p, beatSlots, true)
	if err != nil {
		return "", nil, err
	}
	d.preview = true
	if d.inline, err = m.inlineAssets(ctx, p); err != nil {
		return "", nil, err
	}
	out, err := m.renderPage(d)
	if err != nil {
		return "", nil, err
	}
	return string(out.body), d.findings, nil
}

// inlineAssets maps page p's file URLs to data: URLs for a preview. Its
// files are served only once it is published, and the preview frame is an
// opaque origin where the page's 'self' matches nothing.
func (m *Module) inlineAssets(ctx context.Context, p Page) (*strings.Replacer, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,content_type,bytes FROM uptime_assets WHERE page_id=$1`, p.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var pairs []string
	for rows.Next() {
		var id, typ string
		var data []byte
		if err := rows.Scan(&id, &typ, &data); err != nil {
			return nil, err
		}
		if assetTypes[typ] {
			pairs = append(pairs, "/status/"+p.Slug+"/assets/"+id, "data:"+typ+";base64,"+base64.StdEncoding.EncodeToString(data))
		}
	}
	return strings.NewReplacer(pairs...), rows.Err()
}

// draftFindings are what rendering the author's template and CSS reports;
// without the page's data, the sanitizer's and the CSS's findings alone.
func (m *Module) draftFindings(ctx context.Context, p Page, src, css string, findings []Finding) []Finding {
	_, all, err := m.renderDesign(ctx, p, src, css, "")
	if err != nil {
		slog.ErrorContext(ctx, "Uptime: checking a status page design failed", "page", p.Slug, "error", err)
		_, more := cssFindings(css, cssOptions{external: p.Options.ExternalImages, slug: p.Slug})
		all = append(slices.Clone(findings), more...)
	}
	return orEmpty(all)
}

// draftCSS is what a draft keeps of its CSS: the rebuilt stylesheet when
// it is clean, otherwise the author's own so it can be fixed.
func draftCSS(css string, external bool) string {
	clean, problems := cssFindings(css, cssOptions{external: external})
	if len(problems) > 0 {
		return css
	}
	return clean
}

func (m *Module) saveDraft(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in DesignInput
	if !platform.Decode(w, r, &in) {
		return
	}
	p, ok := m.designPage(w, r)
	if !ok {
		return
	}
	tmpl, findings, ok := checkDesign(w, &in, tmplOptions{external: p.Options.ExternalImages, slug: p.Slug, keepRelative: true})
	if !ok {
		return
	}
	css := draftCSS(in.CSS, p.Options.ExternalImages)
	ctx := r.Context()
	d, err := m.writeDraft(ctx, r, p.ID, tmpl, css, in.Theme, "uptime.page.design.draft")
	if err != nil {
		platform.Error(w, 500, "Could not save the draft")
		return
	}
	platform.JSON(w, 200, DesignDraft{Draft: *d, Findings: m.draftFindings(ctx, p, in.Template, in.CSS, findings)})
}

// writeDraft stores a page's draft and records it.
func (m *Module) writeDraft(ctx context.Context, r *http.Request, pageID, tmpl, css, theme, action string) (*Design, error) {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	author := platform.CurrentUser(r).Username
	d := &Design{Template: tmpl, CSS: css, Theme: theme, Author: author}
	if err := tx.QueryRow(ctx, `INSERT INTO uptime_page_drafts(page_id,template,css,theme,updated_by) VALUES($1,$2,$3,$4,$5)
 ON CONFLICT(page_id) DO UPDATE SET template=excluded.template,css=excluded.css,theme=excluded.theme,updated_by=excluded.updated_by,updated_at=now()
 RETURNING updated_at`, pageID, tmpl, css, theme, author).Scan(&d.UpdatedAt); err != nil {
		return nil, err
	}
	if err := platform.AuditTx(ctx, tx, r, action, "status-page:"+pageID, "success", nil,
		map[string]any{"templateBytes": len(tmpl), "cssBytes": len(css), "theme": theme}); err != nil {
		return nil, err
	}
	return d, tx.Commit(ctx)
}

func (m *Module) discardDraft(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	p, ok := m.designPage(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	tag, err := m.DB.Exec(ctx, `DELETE FROM uptime_page_drafts WHERE page_id=$1`, p.ID)
	if err != nil {
		platform.Error(w, 500, "Could not discard the draft")
		return
	}
	if tag.RowsAffected() > 0 {
		platform.Audit(m.DB, r, "uptime.page.design.discard", "status-page:"+p.ID, "success")
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func (m *Module) publishDesign(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in DesignPublishInput
	if !platform.Decode(w, r, &in) {
		return
	}
	p, ok := m.designPage(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not publish the design")
		return
	}
	defer tx.Rollback(ctx)
	draft, err := m.loadDraft(ctx, tx, p.ID, true)
	if err != nil {
		platform.Error(w, 500, "Could not publish the design")
		return
	}
	if draft == nil {
		platform.Error(w, 409, "There is no draft to publish; it was published or discarded since you opened it")
		return
	}
	if !draft.UpdatedAt.Equal(in.ExpectedDraftUpdatedAt) {
		platform.Error(w, 409, "The draft changed since you opened it (saved by "+draft.Author+"); reload it and publish again")
		return
	}
	// The rules may have changed since the draft was saved: clean both
	// again, and refuse CSS that is not clean.
	tmpl, _, ok := checkDesign(w, &DesignInput{Template: draft.Template, CSS: draft.CSS, Theme: draft.Theme}, tmplOptions{external: p.Options.ExternalImages, slug: p.Slug, keepRelative: true})
	if !ok {
		return
	}
	css, problems := cssFindings(draft.CSS, cssOptions{external: p.Options.ExternalImages})
	if len(problems) > 0 {
		platform.JSON(w, 400, DesignProblem{Error: "Fix the CSS before publishing: " + problems[0].Message, Findings: problems})
		return
	}
	author := platform.CurrentUser(r).Username
	var version int
	var at time.Time
	if err = tx.QueryRow(ctx, `INSERT INTO uptime_page_designs(page_id,version,template,css,theme,author)
 SELECT $1,COALESCE(max(version),0)+1,$2,$3,$4,$5 FROM uptime_page_designs WHERE page_id=$1 RETURNING version,created_at`,
		p.ID, tmpl, css, draft.Theme, author).Scan(&version, &at); err == nil {
		_, err = tx.Exec(ctx, `UPDATE uptime_pages SET template=$2,css=$3,theme=COALESCE(NULLIF($4,''),theme),version=version+1,updated_at=now() WHERE id=$1`, p.ID, tmpl, css, draft.Theme)
	}
	if err == nil {
		_, err = tx.Exec(ctx, `DELETE FROM uptime_page_drafts WHERE page_id=$1`, p.ID)
	}
	if err == nil {
		err = platform.AuditTx(ctx, tx, r, "uptime.page.design.publish", "status-page:"+p.ID, "success", nil,
			map[string]any{"version": version, "templateBytes": len(tmpl), "cssBytes": len(css), "theme": draft.Theme})
	}
	if err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		platform.Error(w, 500, "Could not publish the design")
		return
	}
	m.pageChanged(p.ID)
	platform.JSON(w, 200, DesignPublished{Published: Design{Version: &version, Template: tmpl, CSS: css, Theme: draft.Theme, Author: author, UpdatedAt: at}})
}

func (m *Module) designVersions(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	p, ok := m.designPage(w, r)
	if !ok {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT version,author,created_at,theme FROM uptime_page_designs WHERE page_id=$1 ORDER BY version DESC LIMIT 100`, p.ID)
	if err != nil {
		platform.Error(w, 500, "Could not load the versions")
		return
	}
	defer rows.Close()
	out := []DesignVersion{}
	for rows.Next() {
		var v DesignVersion
		if err := rows.Scan(&v.Version, &v.Author, &v.CreatedAt, &v.Theme); err != nil {
			platform.Error(w, 500, "Could not load the versions")
			return
		}
		out = append(out, v)
	}
	platform.JSON(w, 200, out)
}

func (m *Module) restoreDesign(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	p, ok := m.designPage(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	var in DesignInput
	err := m.DB.QueryRow(ctx, `SELECT template,css,theme FROM uptime_page_designs WHERE page_id=$1 AND version::text=$2`, p.ID, r.PathValue("version")).
		Scan(&in.Template, &in.CSS, &in.Theme)
	if err != nil {
		platform.Error(w, 404, "Version not found")
		return
	}
	if !validTheme(in.Theme) {
		in.Theme = ""
	}
	tmpl, findings, ok := checkDesign(w, &in, tmplOptions{external: p.Options.ExternalImages, slug: p.Slug, keepRelative: true})
	if !ok {
		return
	}
	css := draftCSS(in.CSS, p.Options.ExternalImages)
	d, err := m.writeDraft(ctx, r, p.ID, tmpl, css, in.Theme, "uptime.page.design.restore")
	if err != nil {
		platform.Error(w, 500, "Could not restore the version")
		return
	}
	platform.JSON(w, 200, DesignDraft{Draft: *d, Findings: m.draftFindings(ctx, p, in.Template, in.CSS, findings)})
}

func (m *Module) previewDesign(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	if !previews.allow(platform.CurrentUser(r).ID, time.Now()) {
		w.Header().Set("Retry-After", "10")
		platform.Error(w, 429, "Too many previews; wait a few seconds")
		return
	}
	var in DesignInput
	if !platform.Decode(w, r, &in) {
		return
	}
	p, ok := m.designPage(w, r)
	if !ok {
		return
	}
	if _, _, ok := checkDesign(w, &in, tmplOptions{external: p.Options.ExternalImages, slug: p.Slug, keepRelative: true}); !ok {
		return
	}
	body, findings, err := m.renderDesign(r.Context(), p, in.Template, in.CSS, in.Theme)
	if err != nil {
		slog.ErrorContext(r.Context(), "Uptime: status page preview failed", "page", p.Slug, "error", err, "request_id", platform.RequestID(r.Context()))
		platform.Error(w, 500, "Could not render the preview")
		return
	}
	platform.JSON(w, 200, DesignPreview{HTML: body, Findings: orEmpty(findings)})
}
