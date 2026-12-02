package notify

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"path"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/platform"
)

// Template replaces the title (Subject) and text (Body) a Channel receives,
// for an event type or glob and a format. Without one, Channels receive
// the standard format they receive for alerts.
type Template struct {
	ID        string     `json:"id"`
	EventType string     `json:"eventType"`
	Format    string     `json:"format"`
	Subject   string     `json:"subject"`
	Body      string     `json:"body"`
	Version   int        `json:"version"`
	UpdatedAt time.Time  `json:"updatedAt"`
	DeletedAt *time.Time `json:"deletedAt"`
}

// TemplateInput creates or changes a template.
type TemplateInput struct {
	EventType string `json:"eventType"`
	Format    string `json:"format"`
	Subject   string `json:"subject"`
	Body      string `json:"body"`
	Version   int    `json:"version"`
}

// Formats are the message formats templates are written for. inbox is used
// by the in-app inbox once it receives events.
var Formats = []string{"text", "markdown", "html", "discord", "slack", "webhook", "inbox"}

// formatOf is the format a Channel kind receives.
func formatOf(kind string) string {
	switch kind {
	case "discord", "slack", "webhook":
		return kind
	case "email":
		return "html"
	}
	if f := alerts.KindFormat(kind); f != "" {
		return f
	}
	switch alerts.KindGroup(kind) {
	case "email":
		return "html"
	case "chat":
		return "markdown"
	case "automation":
		return "webhook"
	}
	return "text"
}

func validTemplate(in *TemplateInput) error {
	in.EventType = strings.ToLower(strings.TrimSpace(in.EventType))
	if _, err := path.Match(in.EventType, ""); err != nil || in.EventType == "" || len(in.EventType) > 200 || strings.ContainsAny(in.EventType, " /") {
		return inputError("eventType must be an event type or glob such as alert.* or *")
	}
	if !slices.Contains(Formats, in.Format) {
		return inputError("format must be text, markdown, html, discord, slack, webhook or inbox")
	}
	if strings.TrimSpace(in.Subject) == "" && strings.TrimSpace(in.Body) == "" {
		return inputError("A template needs a subject, a body or both")
	}
	if _, err := compileLimited("subject", in.Subject, 1000); err != nil {
		return inputError(err.Error())
	}
	if _, err := compileLimited("body", in.Body, 20000); err != nil {
		return inputError(err.Error())
	}
	return nil
}

func (m *Module) registerTemplates(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/notify/templates", m.listTemplates)
	mux.HandleFunc("GET /api/notify/templates/formats", m.templateFormats)
	mux.HandleFunc("POST /api/notify/templates", m.saveTemplate)
	mux.HandleFunc("POST /api/notify/templates/preview", m.previewTemplate)
	mux.HandleFunc("GET /api/notify/templates/{id}", m.getTemplate)
	mux.HandleFunc("PUT /api/notify/templates/{id}", m.saveTemplate)
	mux.HandleFunc("DELETE /api/notify/templates/{id}", m.trashTemplate)
	mux.HandleFunc("POST /api/notify/templates/{id}/restore", m.trashTemplate)
}

const templateColumns = `id::text,event_type,format,subject,body,version,updated_at,deleted_at`

func scanTemplate(row pgx.Row) (Template, error) {
	var t Template
	return t, row.Scan(&t.ID, &t.EventType, &t.Format, &t.Subject, &t.Body, &t.Version, &t.UpdatedAt, &t.DeletedAt)
}

func (m *Module) listTemplates(w http.ResponseWriter, r *http.Request) {
	if !allowed(w, r) {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT `+templateColumns+` FROM notify_templates WHERE (deleted_at IS NOT NULL)=$1 ORDER BY event_type,format`, r.URL.Query().Get("trash") == "true")
	if err != nil {
		platform.Error(w, 500, "Could not read templates")
		return
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Template, error) { return scanTemplate(row) })
	if err != nil {
		platform.Error(w, 500, "Could not read templates")
		return
	}
	platform.JSON(w, 200, out)
}

// FormatUse is a template format with the Channels that receive it.
type FormatUse struct {
	Format   string       `json:"format"`
	Channels []ChannelUse `json:"channels"`
}

// ChannelUse names a Channel that receives a format.
type ChannelUse struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Kind    string `json:"kind"`
	Enabled bool   `json:"enabled"`
}

// templateFormats lists every format with the Channels that use it, so
// the Templates page can say whom a template reaches.
func (m *Module) templateFormats(w http.ResponseWriter, r *http.Request) {
	if !allowed(w, r) {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT id::text,name,kind,enabled FROM alerters WHERE deleted_at IS NULL ORDER BY name`)
	if err != nil {
		platform.Error(w, 500, "Could not read Channels")
		return
	}
	by := map[string][]ChannelUse{}
	for rows.Next() {
		var c ChannelUse
		if err := rows.Scan(&c.ID, &c.Name, &c.Kind, &c.Enabled); err != nil {
			rows.Close()
			platform.Error(w, 500, "Could not read Channels")
			return
		}
		f := formatOf(c.Kind)
		by[f] = append(by[f], c)
	}
	rows.Close()
	out := make([]FormatUse, 0, len(Formats))
	for _, f := range Formats {
		list := by[f]
		if list == nil {
			list = []ChannelUse{}
		}
		out = append(out, FormatUse{Format: f, Channels: list})
	}
	platform.JSON(w, 200, out)
}

func (m *Module) template(ctx context.Context, id string) (Template, error) {
	return scanTemplate(m.DB.QueryRow(ctx, `SELECT `+templateColumns+` FROM notify_templates WHERE id::text=$1`, id))
}

func (m *Module) getTemplate(w http.ResponseWriter, r *http.Request) {
	if !allowed(w, r) {
		return
	}
	t, err := m.template(r.Context(), r.PathValue("id"))
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 404, "Template not found")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not read the template")
		return
	}
	platform.JSON(w, 200, t)
}

func (m *Module) saveTemplate(w http.ResponseWriter, r *http.Request) {
	if !manager(w, r) {
		return
	}
	var in TemplateInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := validTemplate(&in); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	ctx := r.Context()
	id := r.PathValue("id")
	create := id == ""
	if create {
		id = uuid.NewString()
	} else if in.Version == 0 {
		platform.Error(w, 400, "Current version required")
		return
	}
	user := nullUUID(platform.CurrentUser(r).ID)
	err := m.tx(ctx, func(tx pgx.Tx) error {
		action := "notify.template.create"
		if create {
			if _, err := tx.Exec(ctx, `INSERT INTO notify_templates(id,event_type,format,subject,body,updated_by) VALUES($1,$2,$3,$4,$5,$6)`,
				id, in.EventType, in.Format, in.Subject, in.Body, user); err != nil {
				return err
			}
		} else {
			action = "notify.template.update"
			tag, err := tx.Exec(ctx, `UPDATE notify_templates SET event_type=$2,format=$3,subject=$4,body=$5,updated_by=$6,version=version+1,updated_at=now()
 WHERE id::text=$1 AND version=$7 AND deleted_at IS NULL`, id, in.EventType, in.Format, in.Subject, in.Body, user, in.Version)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 {
				return inputError("changed")
			}
		}
		return platform.AuditTx(ctx, tx, r, action, id, "success", nil, in)
	})
	var pg *pgconn.PgError
	switch {
	case errors.As(err, &pg) && pg.Code == "23505":
		platform.Error(w, 409, "A template for "+in.EventType+" in "+in.Format+" already exists")
		return
	case err != nil && err.Error() == "changed":
		platform.Error(w, 409, "The template changed, was moved to Trash or does not exist; reload it and try again")
		return
	case err != nil:
		slog.ErrorContext(r.Context(), "Notifications: saving a template failed", "error", err, "request_id", platform.RequestID(r.Context()))
		platform.Error(w, 500, "Could not save the template")
		return
	}
	t, _ := m.template(ctx, id)
	status := 200
	if create {
		status = 201
	}
	platform.JSON(w, status, t)
}

func (m *Module) trashTemplate(w http.ResponseWriter, r *http.Request) {
	if !manager(w, r) {
		return
	}
	ctx := r.Context()
	action, query := "notify.template.restore", `UPDATE notify_templates SET deleted_at=NULL,version=version+1,updated_at=now() WHERE id::text=$1 AND deleted_at IS NOT NULL RETURNING event_type`
	if r.Method == "DELETE" {
		action, query = "notify.template.delete", `UPDATE notify_templates SET deleted_at=now(),version=version+1,updated_at=now() WHERE id::text=$1 AND deleted_at IS NULL RETURNING event_type`
	}
	err := m.tx(ctx, func(tx pgx.Tx) error {
		var typ string
		if err := tx.QueryRow(ctx, query, r.PathValue("id")).Scan(&typ); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, action, r.PathValue("id"), "success", nil, map[string]string{"eventType": typ})
	})
	var pg *pgconn.PgError
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		platform.Error(w, 404, "Template not found")
		return
	case errors.As(err, &pg) && pg.Code == "23505":
		platform.Error(w, 409, "Another template for that event type and format is in use; move it to Trash first")
		return
	case err != nil:
		platform.Error(w, 500, "Could not change the template")
		return
	}
	t, _ := m.template(ctx, r.PathValue("id"))
	platform.JSON(w, 200, t)
}

// ---- resolution and rendering --------------------------------------------------

// pick chooses the template for an event type and format: the exact type,
// then the most specific glob that matches; then the same for text, which
// every format falls back to. Nil means the standard format.
func pick(list []Template, typ, format string) *Template {
	for _, f := range []string{format, "text"} {
		var best *Template
		for i := range list {
			t := &list[i]
			if t.Format != f {
				continue
			}
			if t.EventType == typ {
				return t
			}
			if ok, _ := path.Match(t.EventType, typ); ok && (best == nil || specificity(t.EventType) > specificity(best.EventType)) {
				best = t
			}
		}
		if best != nil {
			return best
		}
		if f == "text" {
			break
		}
	}
	return nil
}

// specificity ranks globs: more literal characters win.
func specificity(glob string) int {
	return len(glob) - 2*strings.Count(glob, "*")
}

func (m *Module) liveTemplates(ctx context.Context, q queryer) ([]Template, error) {
	rows, err := q.Query(ctx, `SELECT `+templateColumns+` FROM notify_templates WHERE deleted_at IS NULL`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Template, error) { return scanTemplate(row) })
}

// Rendered is a template's output.
type Rendered struct {
	Subject string `json:"subject"`
	Body    string `json:"body"`
}

// render runs a subject and body on an event. Empty parts stay empty, so
// the standard title or text is kept for them.
func render(subject, body string, e Event) (Rendered, error) {
	var out Rendered
	var err error
	if strings.TrimSpace(subject) != "" {
		if out.Subject, err = renderExpr("subject", subject, e); err != nil {
			return out, err
		}
		out.Subject = clip(strings.Join(strings.Fields(out.Subject), " "), 500)
	}
	if strings.TrimSpace(body) != "" {
		if out.Body, err = renderExpr("body", body, e); err != nil {
			return out, err
		}
	}
	return out, nil
}

// TemplatePreviewInput renders a template for a format on a recorded event
// (eventId) or a made-up one (event). With no subject and body, the saved
// template that applies is used, or the standard format.
type TemplatePreviewInput struct {
	Format  string `json:"format"`
	EventID int64  `json:"eventId"`
	Event   *Event `json:"event"`
	Subject string `json:"subject"`
	Body    string `json:"body"`
	// StepSubject and StepBody try a Send step's override.
	StepSubject string `json:"stepSubject"`
	StepBody    string `json:"stepBody"`
}

// TemplatePreview is what a Channel of the format would receive.
type TemplatePreview struct {
	// Source is step (a Send step's override), input (the template being
	// edited), template (a saved one, TemplateID) or standard.
	Source     string `json:"source"`
	TemplateID string `json:"templateId,omitempty"`
	Title      string `json:"title"`
	Body       string `json:"body"`
	// Characters counts title and body; SMSSegments is how many SMS parts
	// the body needs; Warnings name limits it passes (Discord 2000,
	// Telegram 4096, Slack 3000 per block).
	Characters  int      `json:"characters"`
	SMSSegments int      `json:"smsSegments"`
	Warnings    []string `json:"warnings"`
	Error       string   `json:"error"`
}

func (m *Module) previewTemplate(w http.ResponseWriter, r *http.Request) {
	if !allowed(w, r) {
		return
	}
	var in TemplatePreviewInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if !slices.Contains(Formats, in.Format) {
		platform.Error(w, 400, "format must be text, markdown, html, discord, slack, webhook or inbox")
		return
	}
	ctx := r.Context()
	e, status, msg := m.eventFor(ctx, r, in.EventID, in.Event)
	if status != 0 {
		platform.Error(w, status, msg)
		return
	}
	out := TemplatePreview{Warnings: []string{}}
	subject, body := in.Subject, in.Body
	switch {
	case in.StepSubject != "" || in.StepBody != "":
		out.Source, subject, body = "step", in.StepSubject, in.StepBody
	case subject != "" || body != "":
		out.Source = "input"
	default:
		list, err := m.liveTemplates(ctx, m.DB)
		if err != nil {
			platform.Error(w, 500, "Could not read templates")
			return
		}
		out.Source = "standard"
		if t := pick(list, e.Type, in.Format); t != nil {
			out.Source, out.TemplateID, subject, body = "template", t.ID, t.Subject, t.Body
		}
	}
	n, err := m.notificationFor(ctx, m.DB, e)
	if err != nil {
		platform.Error(w, 500, "Could not read the event")
		return
	}
	if out.Source != "standard" {
		rendered, err := render(subject, body, e)
		if err != nil {
			out.Error = err.Error()
		}
		n.Title, n.Body = rendered.Subject, rendered.Body
	}
	out.Title, out.Body = alerts.Preview(n)
	out.Characters = utf8.RuneCountInString(out.Title) + 1 + utf8.RuneCountInString(out.Body)
	out.SMSSegments = smsSegments(out.Body)
	limits := map[string]int{"discord": 2000, "markdown": 4096, "slack": 3000}
	if limit, ok := limits[in.Format]; ok && out.Characters > limit {
		out.Warnings = append(out.Warnings, map[string]string{"discord": "Longer than Discord's 2000 characters; it will be cut",
			"markdown": "Longer than Telegram's 4096 characters; it will be cut", "slack": "Longer than a Slack block's 3000 characters"}[in.Format])
	}
	platform.JSON(w, 200, out)
}

// smsSegments is how many parts an SMS needs: 160 GSM characters (153 when
// split), or 70 (67) with anything outside ASCII.
func smsSegments(s string) int {
	n := utf8.RuneCountInString(s)
	if n == 0 {
		return 0
	}
	single, part := 160, 153
	for _, r := range s {
		if r > 127 {
			single, part = 70, 67
			break
		}
	}
	if n <= single {
		return 1
	}
	return (n + part - 1) / part
}

// eventFor reads a recorded event the person may see, or completes a
// made-up one.
func (m *Module) eventFor(ctx context.Context, r *http.Request, id int64, fake *Event) (Event, int, string) {
	switch {
	case id != 0:
		e, err := scanEvent(m.DB.QueryRow(ctx, `SELECT `+eventColumns+` FROM notify_events e JOIN notify_sources s ON s.id=e.source_id WHERE e.id=$1`, id))
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && !visible(e, platform.Reaching(r, "read"))) {
			return e, 404, "Event not found"
		}
		if err != nil {
			return e, 500, "Could not read the event"
		}
		return e, 0, ""
	case fake != nil:
		e := *fake
		e.Type = strings.ToLower(strings.TrimSpace(e.Type))
		if !eventTypeKey.MatchString(e.Type) {
			return e, 400, "event.type must be an event type"
		}
		if e.Severity == "" {
			e.Severity = "info"
		}
		if levelRank[e.Severity] == 0 || (e.Action != "" && !slices.Contains(actions, e.Action)) {
			return e, 400, "event.severity is info, warning or critical, and event.action open, update, resolve or event"
		}
		if e.Action == "" {
			e.Action = "event"
		}
		if e.SourceID == "" {
			e.SourceID = InternalSource
		}
		_ = m.DB.QueryRow(ctx, `SELECT name FROM notify_sources WHERE id::text=$1`, e.SourceID).Scan(&e.Source)
		if e.Title == "" {
			e.Title = e.Type
		}
		if e.Fields == nil {
			e.Fields = map[string]string{}
		}
		e.ReceivedAt = m.now()
		return e, 0, ""
	}
	return Event{}, 400, "Send eventId, or event with at least a type"
}
