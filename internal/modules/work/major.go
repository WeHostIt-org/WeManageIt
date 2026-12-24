package work

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// Major-incident mode (WMI-1877): an incident declared major gets a
// commander, a timeline, a status page incident kept up to date, posts
// to the project's chat and, when it ends, a postmortem page in Docs.
// Everything it does elsewhere goes through Core's API as the person
// acting, with their rights, and never inside a database transaction:
// the action is checked and marked in progress first, the outside call
// runs, and its result is saved in a second transaction.

// schemaV18 adds a major incident's record to its issue.
const schemaV18 = `
ALTER TABLE work_issues ADD COLUMN IF NOT EXISTS major jsonb;
INSERT INTO module_migrations VALUES('work',18) ON CONFLICT DO NOTHING;`

const (
	// majorTimeline bounds the entries of one major incident's timeline
	// (ending it always fits).
	majorTimeline = 200
	// majorPerMinute bounds a person's major-incident actions a minute.
	majorPerMinute = 20
	// majorPending is how long an action in progress holds others off.
	majorPending = 2 * time.Minute
)

// MajorIncident is an issue's major-incident record.
type MajorIncident struct {
	Active      bool       `json:"active"`
	CommanderID string     `json:"commanderId"`
	Commander   string     `json:"commander"`
	DeclaredBy  string     `json:"declaredBy"`
	DeclaredAt  time.Time  `json:"declaredAt"`
	EndedBy     string     `json:"endedBy,omitempty"`
	EndedAt     *time.Time `json:"endedAt,omitempty"`
	// Status is the status page incident, when one was opened.
	Status *MajorStatus `json:"status,omitempty"`
	// Postmortem is the Docs page written when it ended, if asked for.
	Postmortem *MajorPage   `json:"postmortem,omitempty"`
	Timeline   []MajorEntry `json:"timeline"`
	// Pending marks an action waiting on the status page or Docs.
	Pending *time.Time `json:"pending,omitempty"`
}

// MajorStatus is the status page incident a major incident keeps.
type MajorStatus struct {
	IncidentID string   `json:"incidentId"`
	Title      string   `json:"title"`
	State      string   `json:"state"`
	PageIDs    []string `json:"pageIds"`
	Version    int      `json:"version"`
}

// MajorPage names a Docs page.
type MajorPage struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Link  string `json:"link"`
}

// MajorEntry is one timeline entry: kind is declared, note, status,
// commander, warning or ended.
type MajorEntry struct {
	At   time.Time `json:"at"`
	By   string    `json:"by"`
	Kind string    `json:"kind"`
	Text string    `json:"text"`
}

// MajorView says whether an issue may be declared a major incident and
// holds its record, if any, and what did not go as asked.
type MajorView struct {
	Eligible bool           `json:"eligible"`
	Major    *MajorIncident `json:"major"`
	Warnings []string       `json:"warnings,omitempty"`
}

// MajorDeclareInput declares a major incident. commanderId (default:
// you) must be a person who may browse the project. With status pages, a
// status page incident opens on them with statusTitle (required: it is
// public) and statusMessage.
type MajorDeclareInput struct {
	CommanderID   string   `json:"commanderId"`
	StatusPageIDs []string `json:"statusPageIds"`
	StatusTitle   string   `json:"statusTitle"`
	StatusMessage string   `json:"statusMessage"`
}

// MajorNoteInput adds a timeline note, or hands over command when
// commanderId names another person who may browse the project.
type MajorNoteInput struct {
	Text        string `json:"text"`
	CommanderID string `json:"commanderId"`
}

// MajorStatusInput posts an update to the status page incident: state is
// investigating, identified or monitoring.
type MajorStatusInput struct {
	State   string `json:"state"`
	Message string `json:"message"`
}

// MajorEndInput ends a major incident: the status page incident is
// resolved with the message, and with postmortemSpaceId a postmortem page
// is started in that Docs space.
type MajorEndInput struct {
	Message           string `json:"message"`
	PostmortemSpaceID string `json:"postmortemSpaceId"`
}

// incidentIssue is the SQL condition for an incident, on work_issues i:
// an issue of the type named Incident, or one following a copy of the
// built-in Incident workflow.
const incidentIssue = `(EXISTS(SELECT 1 FROM work_issue_types it WHERE it.tenant_id=i.tenant_id AND it.id=i.type_id AND lower(it.name)='incident')
 OR EXISTS(SELECT 1 FROM work_workflows iw WHERE iw.tenant_id=i.tenant_id AND iw.id=i.workflow_id AND iw.builtin='incident'))`

var majorStates = []string{"investigating", "identified", "monitoring"}

// declared says a record is a declared major incident, not a first
// declaration still waiting on the status page.
func (mi *MajorIncident) declared() bool { return mi != nil && !mi.DeclaredAt.IsZero() }

func (m *Module) majorOf(ctx context.Context, q querier, issueID string, lock bool) (MajorView, string, error) {
	var out MajorView
	var raw []byte
	var summary string
	sql := `SELECT ` + incidentIssue + `,major,summary FROM work_issues i WHERE i.tenant_id=$1 AND i.id::text=$2`
	if lock {
		sql += ` AND i.deleted_at IS NULL FOR UPDATE`
	}
	err := q.QueryRow(ctx, sql, tenantOf(ctx), issueID).Scan(&out.Eligible, &raw, &summary)
	if err == nil && raw != nil {
		out.Major = &MajorIncident{}
		err = json.Unmarshal(raw, out.Major)
	}
	return out, summary, err
}

// shown is the view as answered: a first declaration still in progress
// is not a record yet.
func (v MajorView) shown() MajorView {
	if !v.Major.declared() {
		v.Major = nil
	}
	return v
}

func (m *Module) getMajor(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	x, _, _, err := m.issue(ctx, m.viewer(r), r.PathValue("issue"))
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	out, _, err := m.majorOf(ctx, m.DB, x.id, false)
	if err != nil {
		fail(w, err, "Major incident")
		return
	}
	platform.JSON(w, 200, out.shown())
}

// majorGate checks a person may run a major incident on the issue: they
// may edit it, it is writable, they are not an AI client and are within
// their rate.
func (m *Module) majorGate(w http.ResponseWriter, r *http.Request) (Viewer, issueRef, projectRow, bool) {
	ctx := r.Context()
	v := m.viewer(r)
	if _, ai := platform.AIPrincipalFrom(ctx); ai {
		platform.Error(w, 403, "AI clients may not run major incidents")
		return v, issueRef{}, projectRow{}, false
	}
	x, p, can, err := m.issue(ctx, v, r.PathValue("issue"))
	if err == nil {
		err = writable(x, p)
	}
	if err != nil {
		fail(w, err, "Issue")
		return v, x, p, false
	}
	if !can["edit"] {
		platform.Error(w, 403, "You may not edit issues in this project")
		return v, x, p, false
	}
	if err := m.allow(ctx, v.UserID, "major", majorPerMinute); err != nil {
		fail(w, err, "Major incident")
		return v, x, p, false
	}
	return v, x, p, true
}

// majorTx changes the locked record in a transaction and saves it.
func (m *Module) majorTx(ctx context.Context, x issueRef, change func(tx pgx.Tx, view *MajorView, summary string) error) (MajorView, string, error) {
	var view MajorView
	var summary string
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		var err error
		if view, summary, err = m.majorOf(ctx, tx, x.id, true); err != nil {
			return err
		}
		if !view.Eligible {
			return refuse(409, "Only incidents can be declared major incidents")
		}
		if err := change(tx, &view, summary); err != nil {
			return err
		}
		raw, _ := json.Marshal(view.Major)
		_, err = tx.Exec(ctx, `UPDATE work_issues SET major=$3,updated_at=now() WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), x.id, raw)
		return err
	})
	return view, summary, err
}

// begin marks an action in progress, refusing while another is.
func (mi *MajorIncident) begin() error {
	if mi.Pending != nil && time.Since(*mi.Pending) < majorPending {
		return refuse(409, "Another change to this major incident is in progress; try again shortly")
	}
	now := time.Now().UTC()
	mi.Pending = &now
	return nil
}

// release clears an action in progress that failed.
func (m *Module) release(ctx context.Context, x issueRef) {
	if _, _, err := m.majorTx(ctx, x, func(_ pgx.Tx, view *MajorView, _ string) error {
		if view.Major != nil {
			view.Major.Pending = nil
		}
		return nil
	}); err != nil {
		slog.Warn("work: could not clear a major incident's action", "issue", x.key, "error", err)
	}
}

// entry adds a timeline entry.
func (mi *MajorIncident) entry(by, kind, text string) {
	mi.Timeline = append(mi.Timeline, MajorEntry{At: time.Now().UTC(), By: by, Kind: kind, Text: text})
}

// room refuses entries past the timeline's bound.
func (mi *MajorIncident) room(n int) error {
	if len(mi.Timeline)+n > majorTimeline {
		return refuse(409, "The timeline is full; end the major incident and continue in the postmortem")
	}
	return nil
}

// majorRecord saves the history and audit entries of an action.
func majorRecord(ctx context.Context, tx pgx.Tx, r *http.Request, v Viewer, x issueRef, before, after string, detail map[string]string) error {
	if before != after {
		if err := historyTx(ctx, tx, x.id, v, "major", before, after); err != nil {
			return err
		}
	}
	return platform.AuditTx(ctx, tx, r, "work.issue.major", x.key, "success", nil, detail)
}

// majorDone answers an action and posts to chat after it was saved.
func (m *Module) majorDone(ctx context.Context, w http.ResponseWriter, p projectRow, x issueRef, view MajorView, err error, said string) {
	if err != nil {
		fail(w, err, "Major incident")
		return
	}
	if said != "" {
		m.postMajor(ctx, p.ID, x, said)
	}
	platform.JSON(w, 200, view.shown())
}

func (m *Module) declareMajor(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var in MajorDeclareInput
	if !platform.Decode(w, r, &in) {
		return
	}
	v, x, p, ok := m.majorGate(w, r)
	if !ok {
		return
	}
	commanderID, commander := v.UserID, v.Name
	if in.CommanderID != "" && in.CommanderID != v.UserID {
		name, err := m.assignable(ctx, p, in.CommanderID)
		if err != nil {
			platform.Error(w, 400, "The commander must be a person who may browse this project")
			return
		}
		commanderID, commander = in.CommanderID, name
	}
	var title, msg string
	if len(in.StatusPageIDs) > 0 {
		var err error
		if len(in.StatusPageIDs) > 20 {
			err = refuse(400, "Choose at most 20 status pages")
		} else if title, err = clean(in.StatusTitle, 200, "The status title"); err == nil && title == "" {
			err = refuse(400, "Give the public status title: it is shown on the status pages")
		}
		if err == nil {
			msg, err = clean(in.StatusMessage, 2000, "The status message")
		}
		if err == nil && msg == "" {
			err = refuse(400, "Give the public status message: it is shown on the status pages")
		}
		if err != nil {
			fail(w, err, "Major incident")
			return
		}
	}
	said := x.key + " is a major incident. Commander: " + commander + "."
	check := func(view *MajorView) error {
		if view.Major.declared() && view.Major.Active {
			return refuse(409, "The issue is already a major incident")
		}
		if view.Major == nil {
			view.Major = &MajorIncident{Timeline: []MajorEntry{}}
		}
		if err := view.Major.room(2); err != nil {
			return err
		}
		return view.Major.begin()
	}
	declare := func(tx pgx.Tx, view *MajorView, st *MajorStatus) error {
		// Declared again: the earlier timeline is kept.
		before := view.Major
		mi := &MajorIncident{Active: true, CommanderID: commanderID, Commander: commander, DeclaredBy: v.Name, DeclaredAt: time.Now().UTC(),
			Timeline: before.Timeline, Status: st}
		mi.entry(v.Name, "declared", "Declared a major incident; "+commander+" commands it")
		detail := map[string]string{"action": "declare"}
		if st != nil {
			mi.entry(v.Name, "status", "Status page: Investigating. "+msg)
			detail["statusIncident"] = st.IncidentID
		}
		view.Major = mi
		from := ""
		if before.declared() {
			from = "Major Incident Ended"
		}
		return majorRecord(ctx, tx, r, v, x, from, "Major Incident", detail)
	}
	if len(in.StatusPageIDs) == 0 {
		view, _, err := m.majorTx(ctx, x, func(tx pgx.Tx, view *MajorView, _ string) error {
			if err := check(view); err != nil {
				return err
			}
			return declare(tx, view, nil)
		})
		m.majorDone(ctx, w, p, x, view, err, said)
		return
	}
	// Checked and marked first; the status page is changed outside the
	// transaction; the result is saved in a second one.
	if _, _, err := m.majorTx(ctx, x, func(_ pgx.Tx, view *MajorView, _ string) error { return check(view) }); err != nil {
		fail(w, err, "Major incident")
		return
	}
	pinned := true
	st, err := m.callStatus(ctx, r, "POST", "/api/uptime/incidents", map[string]any{"title": title, "style": "danger", "state": "investigating",
		"pinned": &pinned, "pageIds": in.StatusPageIDs, "monitorIds": []string{}, "body": msg})
	if err != nil {
		m.release(ctx, x)
		fail(w, err, "Major incident")
		return
	}
	st.Title, st.PageIDs, st.State = title, in.StatusPageIDs, "investigating"
	view, _, err := m.majorTx(ctx, x, func(tx pgx.Tx, view *MajorView, _ string) error {
		return declare(tx, view, &st)
	})
	if err != nil {
		slog.Error("work: a status page incident was opened but the major incident was not saved", "issue", x.key, "incident", st.IncidentID, "error", err)
	}
	m.majorDone(ctx, w, p, x, view, err, said)
}

func (m *Module) noteMajor(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var in MajorNoteInput
	if !platform.Decode(w, r, &in) {
		return
	}
	v, x, p, ok := m.majorGate(w, r)
	if !ok {
		return
	}
	text, err := clean(in.Text, 2000, "The note")
	if err != nil {
		fail(w, err, "Major incident")
		return
	}
	newID, newName := "", ""
	if in.CommanderID != "" {
		if newName, err = m.assignable(ctx, p, in.CommanderID); err != nil {
			platform.Error(w, 400, "The commander must be a person who may browse this project")
			return
		}
		newID = in.CommanderID
	}
	said := ""
	view, _, err := m.majorTx(ctx, x, func(tx pgx.Tx, view *MajorView, _ string) error {
		mi := view.Major
		if !mi.declared() || !mi.Active {
			return refuse(409, "The issue is not an active major incident")
		}
		handover := newID != "" && newID != mi.CommanderID
		if !handover && text == "" {
			return refuse(400, "Write the note")
		}
		n := 0
		if handover {
			n++
		}
		if text != "" {
			n++
		}
		if err := mi.room(n); err != nil {
			return err
		}
		action := "note"
		if handover {
			mi.CommanderID, mi.Commander = newID, newName
			mi.entry(v.Name, "commander", "Handed command to "+newName)
			said, action = x.key+": "+newName+" now commands the major incident.", "handover"
		}
		if text != "" {
			mi.entry(v.Name, "note", text)
		}
		return majorRecord(ctx, tx, r, v, x, "", "", map[string]string{"action": action})
	})
	m.majorDone(ctx, w, p, x, view, err, said)
}

func (m *Module) statusMajor(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var in MajorStatusInput
	if !platform.Decode(w, r, &in) {
		return
	}
	v, x, p, ok := m.majorGate(w, r)
	if !ok {
		return
	}
	if !slices.Contains(majorStates, in.State) {
		platform.Error(w, 400, "The state is investigating, identified or monitoring")
		return
	}
	msg, err := clean(in.Message, 2000, "The message")
	if err == nil && msg == "" {
		err = refuse(400, "Write the update")
	}
	if err != nil {
		fail(w, err, "Major incident")
		return
	}
	var st MajorStatus
	if _, _, err := m.majorTx(ctx, x, func(_ pgx.Tx, view *MajorView, _ string) error {
		mi := view.Major
		switch {
		case !mi.declared() || !mi.Active:
			return refuse(409, "The issue is not an active major incident")
		case mi.Status == nil || mi.Status.State == "gone":
			return refuse(409, "The major incident has no status page incident")
		}
		if err := mi.room(1); err != nil {
			return err
		}
		st = *mi.Status
		return mi.begin()
	}); err != nil {
		fail(w, err, "Major incident")
		return
	}
	got, err := m.moveStatus(ctx, r, st, in.State, msg)
	if err != nil {
		m.release(ctx, x)
		fail(w, err, "Major incident")
		return
	}
	view, _, err := m.majorTx(ctx, x, func(tx pgx.Tx, view *MajorView, _ string) error {
		mi := view.Major
		mi.Pending, mi.Status = nil, &got
		mi.entry(v.Name, "status", "Status page: "+stateName(in.State)+". "+msg)
		return majorRecord(ctx, tx, r, v, x, "", "", map[string]string{"action": "status", "state": in.State})
	})
	m.majorDone(ctx, w, p, x, view, err, x.key+" status page update: "+stateName(in.State)+".")
}

func stateName(s string) string {
	return map[string]string{"investigating": "Investigating", "identified": "Identified", "monitoring": "Monitoring", "resolved": "Resolved"}[s]
}

var (
	// errStatusGone says the status page incident no longer exists.
	errStatusGone = refuse(409, "The status page incident no longer exists")
	// errStatusResolved says it was already resolved.
	errStatusResolved = refuse(409, "The status page incident was already resolved")
)

// currentStatus reads the status page incident as it is now, as the
// person: its title, pages, monitors, state and version.
func (m *Module) currentStatus(ctx context.Context, r *http.Request, id string) (map[string]any, error) {
	code, body, err := m.callJSON(ctx, r, "GET", "/api/uptime/incidents?days=3650", nil)
	if err != nil {
		return nil, refuse(502, "The status page could not be reached")
	}
	if code == 401 || code == 403 {
		return nil, refuse(403, "You may not read status page incidents")
	}
	var list []map[string]any
	if code >= 300 || json.Unmarshal(body, &list) != nil {
		return nil, refuse(502, "The status page gave an answer that could not be read")
	}
	for _, inc := range list {
		if s, _ := inc["id"].(string); s == id {
			return inc, nil
		}
	}
	return nil, errStatusGone
}

// moveStatus moves the status page incident to a state with a message,
// as the person. It keeps the incident's own title, pages and monitors
// as they are now, and reads its version again when it changed since.
func (m *Module) moveStatus(ctx context.Context, r *http.Request, st MajorStatus, state, msg string) (MajorStatus, error) {
	for try := 0; ; try++ {
		cur, err := m.currentStatus(ctx, r, st.IncidentID)
		if err != nil {
			return st, err
		}
		if s, _ := cur["state"].(string); s == "resolved" && state == "resolved" {
			st.State = "resolved"
			return st, errStatusResolved
		}
		version, _ := cur["version"].(float64)
		pinned := state != "resolved"
		body := map[string]any{"title": cur["title"], "style": map[bool]string{true: "danger", false: "info"}[pinned], "state": state, "pinned": &pinned,
			"pageIds": cur["pageIds"], "monitorIds": cur["monitorIds"], "body": msg, "version": int(version)}
		got, err := m.callStatus(ctx, r, "PUT", "/api/uptime/incidents/"+st.IncidentID, body)
		var he httpError
		if err != nil && try == 0 && errors.As(err, &he) && he.status == 409 && !errors.Is(err, errStatusGone) {
			continue // changed since it was read: once more
		}
		if err != nil {
			return st, err
		}
		st.Version, st.State = got.Version, state
		if t, ok := cur["title"].(string); ok {
			st.Title = t
		}
		return st, nil
	}
}

// callStatus saves the status page incident as the person, and answers
// it.
func (m *Module) callStatus(ctx context.Context, r *http.Request, method, path string, in map[string]any) (MajorStatus, error) {
	code, body, err := m.callJSON(ctx, r, method, path, in)
	if err != nil {
		return MajorStatus{}, refuse(502, "The status page could not be reached")
	}
	if code >= 300 {
		var e struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(body, &e)
		switch code {
		case 401, 403:
			return MajorStatus{}, refuse(403, "You may not post status page incidents")
		case 404:
			return MajorStatus{}, errStatusGone
		}
		return MajorStatus{}, refuse(409, "The status page refused the incident: "+Cut(e.Error, 200))
	}
	var out struct {
		ID      string `json:"id"`
		Version int    `json:"version"`
		State   string `json:"state"`
	}
	if json.Unmarshal(body, &out) != nil || out.ID == "" {
		return MajorStatus{}, refuse(502, "The status page gave an answer that could not be read")
	}
	return MajorStatus{IncidentID: out.ID, Version: out.Version, State: out.State}, nil
}

func (m *Module) endMajor(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var in MajorEndInput
	if !platform.Decode(w, r, &in) {
		return
	}
	v, x, p, ok := m.majorGate(w, r)
	if !ok {
		return
	}
	msg, err := clean(in.Message, 2000, "The message")
	if err != nil {
		fail(w, err, "Major incident")
		return
	}
	if msg == "" {
		msg = "This incident has been resolved."
	}
	// Ending is never refused for a full timeline.
	var st *MajorStatus
	if _, _, err := m.majorTx(ctx, x, func(_ pgx.Tx, view *MajorView, _ string) error {
		mi := view.Major
		if !mi.declared() || !mi.Active {
			return refuse(409, "The issue is not an active major incident")
		}
		if mi.Status != nil && mi.Status.State != "resolved" && mi.Status.State != "gone" {
			s := *mi.Status
			st = &s
		}
		return mi.begin()
	}); err != nil {
		fail(w, err, "Major incident")
		return
	}
	var warnings []string
	var resolved *MajorStatus
	gone := false
	if st != nil {
		got, err := m.moveStatus(ctx, r, *st, "resolved", msg)
		switch {
		case errors.Is(err, errStatusGone):
			warnings, gone = append(warnings, "The status page incident no longer exists; nothing was posted to it"), true
		case errors.Is(err, errStatusResolved):
			warnings, resolved = append(warnings, "The status page incident was already resolved; nothing was posted to it"), &got
		case err != nil:
			m.release(ctx, x)
			fail(w, err, "Major incident")
			return
		default:
			resolved = &got
		}
	}
	view, summary, err := m.majorTx(ctx, x, func(tx pgx.Tx, view *MajorView, _ string) error {
		mi := view.Major
		mi.Pending = nil
		switch {
		case resolved != nil:
			mi.Status = resolved
			if len(warnings) == 0 {
				mi.entry(v.Name, "status", "Status page: Resolved. "+msg)
			}
		case gone && mi.Status != nil:
			mi.Status.State = "gone"
		}
		for _, w := range warnings {
			mi.entry(v.Name, "warning", w)
		}
		now := time.Now().UTC()
		mi.Active, mi.EndedBy, mi.EndedAt = false, v.Name, &now
		byCommander := v.UserID == mi.CommanderID
		if byCommander {
			mi.entry(v.Name, "ended", "Ended the major incident")
		} else {
			mi.entry(v.Name, "ended", "Ended the major incident, which "+mi.Commander+" commanded")
		}
		return majorRecord(ctx, tx, r, v, x, "Major Incident", "Major Incident Ended", map[string]string{"action": "end", "byCommander": fmt.Sprint(byCommander)})
	})
	if err != nil {
		fail(w, err, "Major incident")
		return
	}
	// The postmortem is written only once the end is saved.
	if in.PostmortemSpaceID != "" {
		page, perr := m.startPostmortem(ctx, r, x, view.Major, summary, in.PostmortemSpaceID)
		if perr != nil {
			warnings = append(warnings, "The postmortem page was not started: "+postmortemError(perr))
		}
		next, _, err := m.majorTx(ctx, x, func(_ pgx.Tx, view *MajorView, _ string) error {
			if perr != nil {
				view.Major.entry(v.Name, "warning", "The postmortem page was not started: "+postmortemError(perr))
				return nil
			}
			view.Major.Postmortem = page
			view.Major.entry(v.Name, "note", "Postmortem started: "+page.Title)
			return nil
		})
		switch {
		case err == nil:
			view = next
		case perr == nil:
			slog.Error("work: a postmortem page was started but not linked to its major incident", "issue", x.key, "page", page.ID, "error", err)
			view.Major.Postmortem = page
		}
	}
	view.Warnings = warnings
	m.majorDone(ctx, w, p, x, view, nil, x.key+" is no longer a major incident.")
}

func postmortemError(err error) string {
	var he httpError
	if errors.As(err, &he) {
		return he.message
	}
	return "Docs could not be reached"
}

// startPostmortem writes a postmortem page in a Docs space, as the
// person, with the timeline as plain text.
func (m *Module) startPostmortem(ctx context.Context, r *http.Request, x issueRef, mi *MajorIncident, summary, spaceID string) (*MajorPage, error) {
	var b strings.Builder
	fmt.Fprintf(&b, "## Summary\n\nPostmortem of %s: %s.\n\n## Timeline (UTC)\n\n", x.key, mdText(summary))
	for _, e := range mi.Timeline {
		fmt.Fprintf(&b, "- %s, %s: %s\n", e.At.Format("2006-01-02 15:04"), mdText(e.By), mdText(e.Text))
	}
	b.WriteString("\n## Impact\n\n## Root Cause\n\n## What Went Well\n\n## What Changes Now\n")
	title := Cut("Postmortem: "+x.key+" "+summary, 200)
	code, body, err := m.callJSON(ctx, r, "POST", "/api/docs/pages", map[string]any{"spaceId": spaceID, "title": title, "body": b.String()})
	if err != nil {
		return nil, refuse(502, "Docs could not be reached")
	}
	if code == 401 || code == 403 || code == 404 {
		return nil, refuse(403, "You may not write pages in that Docs space")
	}
	if code >= 300 {
		var e struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(body, &e)
		return nil, refuse(409, "Docs refused the page: "+Cut(e.Error, 200))
	}
	var p struct {
		ID       string `json:"id"`
		Title    string `json:"title"`
		SpaceKey string `json:"spaceKey"`
		Slug     string `json:"slug"`
	}
	if json.Unmarshal(body, &p) != nil || p.ID == "" {
		return nil, refuse(502, "Docs gave an answer that could not be read")
	}
	return &MajorPage{ID: p.ID, Title: p.Title, Link: "#docs/" + p.SpaceKey + "/" + p.Slug}, nil
}

// postMajor posts a major-incident event to the project's chat Alerter
// when the project posts major incidents there, in the background. A room
// has its own readers: an issue with a security level is not posted.
func (m *Module) postMajor(ctx context.Context, projectID string, x issueRef, text string) {
	key := x.key
	if m.Chat == nil {
		return
	}
	s := m.chatOf(ctx, projectID)
	if s.AlerterID == "" || !slices.Contains(s.Events, "major") || m.restricted(ctx, x.id) {
		return
	}
	if err := m.allow(ctx, "project:"+projectID, "chat", 60); err != nil {
		return
	}
	link := ""
	if m.Base != nil {
		if b := strings.TrimRight(m.Base(ctx), "/"); b != "" {
			link = b + "/#work/" + key
		}
	}
	post := ChatPost{Key: "work:" + key + ":major", Title: Cut(chatText("Major incident: "+key), 250), Text: Cut(chatText(text), 500), Link: link, Level: "critical"}
	bg := context.WithoutCancel(ctx)
	go func() {
		c, cancel := context.WithTimeout(bg, 30*time.Second)
		defer cancel()
		if err := m.Chat(c, s.AlerterID, post); err != nil {
			slog.Warn("work: chat post failed", "project", projectID, "error", err)
		}
	}()
}
