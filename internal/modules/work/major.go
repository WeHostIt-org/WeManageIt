package work

import (
	"context"
	"encoding/json"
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
// acting, with their rights.

// schemaV18 adds a major incident's record to its issue.
const schemaV18 = `
ALTER TABLE work_issues ADD COLUMN IF NOT EXISTS major jsonb;
INSERT INTO module_migrations VALUES('work',18) ON CONFLICT DO NOTHING;`

const (
	// majorTimeline bounds the entries of one major incident's timeline.
	majorTimeline = 200
	// majorPerMinute bounds a person's major-incident actions a minute.
	majorPerMinute = 20
)

// MajorIncident is an issue's major-incident record.
type MajorIncident struct {
	Active     bool       `json:"active"`
	Commander  string     `json:"commander"`
	DeclaredBy string     `json:"declaredBy"`
	DeclaredAt time.Time  `json:"declaredAt"`
	EndedBy    string     `json:"endedBy,omitempty"`
	EndedAt    *time.Time `json:"endedAt,omitempty"`
	// Status is the status page incident, when one was opened.
	Status *MajorStatus `json:"status,omitempty"`
	// Postmortem is the Docs page written when it ended, if asked for.
	Postmortem *MajorPage   `json:"postmortem,omitempty"`
	Timeline   []MajorEntry `json:"timeline"`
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
// commander or ended.
type MajorEntry struct {
	At   time.Time `json:"at"`
	By   string    `json:"by"`
	Kind string    `json:"kind"`
	Text string    `json:"text"`
}

// MajorView says whether an issue may be declared a major incident and
// holds its record, if any.
type MajorView struct {
	Eligible bool           `json:"eligible"`
	Major    *MajorIncident `json:"major"`
}

// MajorDeclareInput declares a major incident. With status pages, a
// status page incident opens on them (statusTitle, or the issue's
// summary, and statusMessage).
type MajorDeclareInput struct {
	Commander     string   `json:"commander"`
	StatusPageIDs []string `json:"statusPageIds"`
	StatusTitle   string   `json:"statusTitle"`
	StatusMessage string   `json:"statusMessage"`
}

// MajorNoteInput adds a timeline note, or hands over command when
// commander is set.
type MajorNoteInput struct {
	Text      string `json:"text"`
	Commander string `json:"commander"`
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

func (m *Module) majorOf(ctx context.Context, q pgx.Tx, issueID string, lock bool) (MajorView, string, error) {
	var out MajorView
	var raw []byte
	var summary string
	sql := `SELECT ` + incidentIssue + `,major,summary FROM work_issues i WHERE i.tenant_id=$1 AND i.id::text=$2`
	var err error
	if q != nil {
		if lock {
			sql += ` AND i.deleted_at IS NULL FOR UPDATE`
		}
		err = q.QueryRow(ctx, sql, tenantOf(ctx), issueID).Scan(&out.Eligible, &raw, &summary)
	} else {
		err = m.DB.QueryRow(ctx, sql, tenantOf(ctx), issueID).Scan(&out.Eligible, &raw, &summary)
	}
	if err == nil && raw != nil {
		out.Major = &MajorIncident{}
		err = json.Unmarshal(raw, out.Major)
	}
	return out, summary, err
}

func (m *Module) getMajor(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	x, _, _, err := m.issue(ctx, m.viewer(r), r.PathValue("issue"))
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	out, _, err := m.majorOf(ctx, nil, x.id, false)
	if err != nil {
		fail(w, err, "Major incident")
		return
	}
	platform.JSON(w, 200, out)
}

// majorChange runs one major-incident action for a person who may edit
// the issue (never an AI client), on the locked record, then saves it
// with history and an audit entry and posts to chat after commit.
func (m *Module) majorChange(w http.ResponseWriter, r *http.Request, action string, change func(ctx context.Context, v Viewer, x issueRef, view *MajorView, summary string) (string, error)) {
	ctx := r.Context()
	v := m.viewer(r)
	if _, ai := platform.AIPrincipalFrom(ctx); ai {
		platform.Error(w, 403, "AI clients may not run major incidents")
		return
	}
	x, p, can, err := m.issue(ctx, v, r.PathValue("issue"))
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	if err := writable(x, p); err != nil {
		fail(w, err, "Issue")
		return
	}
	if !can["edit"] {
		platform.Error(w, 403, "You may not edit issues in this project")
		return
	}
	if err := m.allow(ctx, v.UserID, "major", majorPerMinute); err != nil {
		fail(w, err, "Major incident")
		return
	}
	var view MajorView
	var said string
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		var summary string
		var err error
		if view, summary, err = m.majorOf(ctx, tx, x.id, true); err != nil {
			return err
		}
		if !view.Eligible {
			return refuse(409, "Only incidents can be declared major incidents")
		}
		before := majorName(view.Major)
		if said, err = change(ctx, v, x, &view, summary); err != nil {
			return err
		}
		if n := len(view.Major.Timeline); n > majorTimeline {
			return refuse(409, "The timeline is full; end the major incident and continue in the postmortem")
		}
		raw, _ := json.Marshal(view.Major)
		if _, err := tx.Exec(ctx, `UPDATE work_issues SET major=$3,updated_at=now() WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), x.id, raw); err != nil {
			return err
		}
		if after := majorName(view.Major); after != before {
			if err := historyTx(ctx, tx, x.id, v, "major", before, after); err != nil {
				return err
			}
		}
		return platform.AuditTx(ctx, tx, r, "work.issue.major", x.key, "success", nil, map[string]string{"action": action})
	})
	if err != nil {
		fail(w, err, "Major incident")
		return
	}
	if said != "" {
		m.postMajor(ctx, p.ID, x.key, said)
	}
	platform.JSON(w, 200, view)
}

func majorName(mi *MajorIncident) string {
	switch {
	case mi == nil:
		return ""
	case mi.Active:
		return "Major Incident"
	}
	return "Major Incident Ended"
}

// entry adds a timeline entry.
func (mi *MajorIncident) entry(v Viewer, kind, text string) {
	mi.Timeline = append(mi.Timeline, MajorEntry{At: time.Now().UTC(), By: v.Name, Kind: kind, Text: text})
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
		if code == 401 || code == 403 {
			return MajorStatus{}, refuse(403, "You may not post status page incidents")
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

func (m *Module) declareMajor(w http.ResponseWriter, r *http.Request) {
	var in MajorDeclareInput
	if !platform.Decode(w, r, &in) {
		return
	}
	m.majorChange(w, r, "declare", func(ctx context.Context, v Viewer, x issueRef, view *MajorView, summary string) (string, error) {
		if view.Major != nil && view.Major.Active {
			return "", refuse(409, "The issue is already a major incident")
		}
		commander, err := clean(in.Commander, 100, "The commander")
		if err != nil {
			return "", err
		}
		if commander == "" {
			commander = v.Name
		}
		if len(in.StatusPageIDs) > 20 {
			return "", refuse(400, "Choose at most 20 status pages")
		}
		mi := &MajorIncident{Active: true, Commander: commander, DeclaredBy: v.Name, DeclaredAt: time.Now().UTC(), Timeline: []MajorEntry{}}
		if view.Major != nil {
			// Declared again: the earlier timeline is kept.
			mi.Timeline = view.Major.Timeline
		}
		mi.entry(v, "declared", "Declared a major incident; "+commander+" commands it")
		if len(in.StatusPageIDs) > 0 {
			title, err := clean(in.StatusTitle, 200, "The status title")
			if err != nil {
				return "", err
			}
			if title == "" {
				title = Cut(summary, 200)
			}
			msg, err := clean(in.StatusMessage, 2000, "The status message")
			if err != nil {
				return "", err
			}
			if msg == "" {
				msg = "We are investigating."
			}
			pinned := true
			st, err := m.callStatus(ctx, r, "POST", "/api/uptime/incidents", map[string]any{"title": title, "style": "danger", "state": "investigating",
				"pinned": &pinned, "pageIds": in.StatusPageIDs, "monitorIds": []string{}, "body": msg})
			if err != nil {
				return "", err
			}
			st.Title, st.PageIDs, st.State = title, in.StatusPageIDs, "investigating"
			mi.Status = &st
			mi.entry(v, "status", "Status page: Investigating. "+msg)
		}
		view.Major = mi
		return x.key + " is a major incident. Commander: " + commander + ".", nil
	})
}

func (m *Module) noteMajor(w http.ResponseWriter, r *http.Request) {
	var in MajorNoteInput
	if !platform.Decode(w, r, &in) {
		return
	}
	m.majorChange(w, r, "note", func(ctx context.Context, v Viewer, x issueRef, view *MajorView, _ string) (string, error) {
		if view.Major == nil || !view.Major.Active {
			return "", refuse(409, "The issue is not an active major incident")
		}
		text, err := clean(in.Text, 2000, "The note")
		if err != nil {
			return "", err
		}
		commander, err := clean(in.Commander, 100, "The commander")
		if err != nil {
			return "", err
		}
		switch {
		case commander != "" && commander != view.Major.Commander:
			view.Major.Commander = commander
			view.Major.entry(v, "commander", "Handed command to "+commander)
			if text != "" {
				view.Major.entry(v, "note", text)
			}
			return x.key + ": " + commander + " now commands the major incident.", nil
		case text == "":
			return "", refuse(400, "Write the note")
		}
		view.Major.entry(v, "note", text)
		return "", nil
	})
}

func (m *Module) statusMajor(w http.ResponseWriter, r *http.Request) {
	var in MajorStatusInput
	if !platform.Decode(w, r, &in) {
		return
	}
	m.majorChange(w, r, "status", func(ctx context.Context, v Viewer, x issueRef, view *MajorView, _ string) (string, error) {
		if view.Major == nil || !view.Major.Active {
			return "", refuse(409, "The issue is not an active major incident")
		}
		if view.Major.Status == nil {
			return "", refuse(409, "The major incident has no status page incident")
		}
		if !slices.Contains(majorStates, in.State) {
			return "", refuse(400, "The state is investigating, identified or monitoring")
		}
		msg, err := clean(in.Message, 2000, "The message")
		if err != nil {
			return "", err
		}
		if msg == "" {
			return "", refuse(400, "Write the update")
		}
		if err := m.saveStatus(ctx, r, view.Major.Status, in.State, msg); err != nil {
			return "", err
		}
		view.Major.entry(v, "status", "Status page: "+stateName(in.State)+". "+msg)
		return x.key + " status page update: " + stateName(in.State) + ".", nil
	})
}

// saveStatus moves the status page incident on, as the person.
func (m *Module) saveStatus(ctx context.Context, r *http.Request, st *MajorStatus, state, msg string) error {
	pinned := state != "resolved"
	got, err := m.callStatus(ctx, r, "PUT", "/api/uptime/incidents/"+st.IncidentID, map[string]any{"title": st.Title, "style": map[bool]string{true: "danger", false: "info"}[pinned],
		"state": state, "pinned": &pinned, "pageIds": st.PageIDs, "monitorIds": []string{}, "body": msg, "version": st.Version})
	if err != nil {
		return err
	}
	st.Version, st.State = got.Version, state
	return nil
}

func stateName(s string) string {
	return map[string]string{"investigating": "Investigating", "identified": "Identified", "monitoring": "Monitoring", "resolved": "Resolved"}[s]
}

func (m *Module) endMajor(w http.ResponseWriter, r *http.Request) {
	var in MajorEndInput
	if !platform.Decode(w, r, &in) {
		return
	}
	m.majorChange(w, r, "end", func(ctx context.Context, v Viewer, x issueRef, view *MajorView, summary string) (string, error) {
		mi := view.Major
		if mi == nil || !mi.Active {
			return "", refuse(409, "The issue is not an active major incident")
		}
		msg, err := clean(in.Message, 2000, "The message")
		if err != nil {
			return "", err
		}
		if msg == "" {
			msg = "This incident has been resolved."
		}
		if mi.Status != nil && mi.Status.State != "resolved" {
			if err := m.saveStatus(ctx, r, mi.Status, "resolved", msg); err != nil {
				return "", err
			}
			mi.entry(v, "status", "Status page: Resolved. "+msg)
		}
		now := time.Now().UTC()
		mi.Active, mi.EndedBy, mi.EndedAt = false, v.Name, &now
		mi.entry(v, "ended", "Ended the major incident")
		if in.PostmortemSpaceID != "" {
			page, err := m.startPostmortem(ctx, r, x, mi, summary, in.PostmortemSpaceID)
			if err != nil {
				return "", err
			}
			mi.Postmortem = page
		}
		return x.key + " is no longer a major incident.", nil
	})
}

// startPostmortem writes a postmortem page in a Docs space, as the
// person, from the postmortem template with the timeline as plain text.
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
		return nil, refuse(502, "Docs could not be reached for the postmortem")
	}
	if code == 401 || code == 403 || code == 404 {
		return nil, refuse(403, "You may not write pages in that Docs space")
	}
	if code >= 300 {
		var e struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(body, &e)
		return nil, refuse(409, "Docs refused the postmortem: "+Cut(e.Error, 200))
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
	mi.entry(Viewer{Name: mi.EndedBy}, "note", "Postmortem started: "+p.Title)
	return &MajorPage{ID: p.ID, Title: p.Title, Link: "#docs/" + p.SpaceKey + "/" + p.Slug}, nil
}

// postMajor posts a major-incident event to the project's chat Alerter
// when the project posts major incidents there, in the background.
func (m *Module) postMajor(ctx context.Context, projectID, key, text string) {
	if m.Chat == nil {
		return
	}
	s := m.chatOf(ctx, projectID)
	if s.AlerterID == "" || !slices.Contains(s.Events, "major") {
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
