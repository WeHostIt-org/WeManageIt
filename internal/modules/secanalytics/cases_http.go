package secanalytics

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// EvidenceStore keeps Cases' uploads: the binary data store (encrypted,
// on Core's disk or in an S3 repository).
type EvidenceStore interface {
	Put(ctx context.Context, body io.Reader, name, mime string) (id string, size int64, err error)
	Open(ctx context.Context, id string) (io.ReadCloser, error)
	Forget(ctx context.Context, id string) error
}

func (m *Module) registerCases(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/cases", m.listCases)
	mux.HandleFunc("POST /api/cases", m.createCase)
	mux.HandleFunc("GET /api/cases/settings", m.getCaseSettings)
	mux.HandleFunc("PUT /api/cases/settings", m.saveCaseSettings)
	mux.HandleFunc("GET /api/cases/people", m.casePeople)
	mux.HandleFunc("POST /api/cases/evidence/search", m.searchEvidence)
	mux.HandleFunc("GET /api/cases/{id}", m.getCase)
	mux.HandleFunc("PATCH /api/cases/{id}", m.updateCase)
	mux.HandleFunc("POST /api/cases/{id}/items", m.addCaseItem)
	mux.HandleFunc("POST /api/cases/{id}/items/{item}/done", m.taskDone)
	mux.HandleFunc("POST /api/cases/{id}/uploads", m.uploadEvidence)
	mux.HandleFunc("GET /api/cases/{id}/uploads/{item}", m.downloadEvidence)
	mux.HandleFunc("PUT /api/cases/{id}/sharing", m.shareCase)
	mux.HandleFunc("POST /api/cases/{id}/merge", m.mergeCase)
	mux.HandleFunc("PUT /api/cases/{id}/incident", m.linkIncident)
	mux.HandleFunc("POST /api/cases/{id}/responses", m.recordResponse)
	mux.HandleFunc("GET /api/cases/{id}/export", m.exportCase)
}

func (m *Module) viewerOr500(w http.ResponseWriter, r *http.Request) (caseViewer, bool) {
	v, err := m.caseViewer(r.Context(), platform.CurrentUser(r))
	if err != nil {
		platform.Error(w, 500, "Could not read Cases")
		return v, false
	}
	return v, true
}

// loadCase reads the Case named in the path, as the viewer may see it,
// with the incident filled in.
func (m *Module) loadCase(w http.ResponseWriter, r *http.Request) (Case, caseViewer, bool) {
	v, ok := m.viewerOr500(w, r)
	if !ok {
		return Case{}, v, false
	}
	c, err := m.readCase(r.Context(), v, r.PathValue("id"))
	if errors.Is(err, errNoCase) {
		platform.Error(w, 404, "No such Case")
		return c, v, false
	}
	if err != nil {
		platform.Error(w, 500, "Could not read the Case")
		return c, v, false
	}
	m.fillIncident(r, &c)
	m.fillResponses(r.Context(), &c)
	return c, v, true
}

// editable reads the Case and checks the viewer may change it.
func (m *Module) editable(w http.ResponseWriter, r *http.Request) (Case, caseViewer, bool) {
	c, v, ok := m.loadCase(w, r)
	if !ok {
		return c, v, false
	}
	if !contains(c.Can, "edit") {
		platform.Error(w, 403, "Changing a Case needs the Security Cases right, its assignment or an administrator")
		return c, v, false
	}
	return c, v, true
}

func (m *Module) fillIncident(r *http.Request, c *Case) {
	if c.IncidentID == "" {
		return
	}
	if m.ReadIncident != nil {
		if inc, ok := m.ReadIncident(r, c.IncidentID); ok {
			c.Incident = &inc
			return
		}
	}
	c.IncidentHidden = true
}

// fillResponses reads the live state of a Case's responses.
func (m *Module) fillResponses(ctx context.Context, c *Case) {
	for i := range c.Items {
		it := &c.Items[i]
		if it.Kind != "response" || !isUUID(it.Ref) {
			continue
		}
		table := map[string]string{"crowdsec": "crowdsec_requests", "fail2ban": "fail2ban_requests"}[it.Source]
		if table == "" {
			continue
		}
		var state string
		if m.DB.QueryRow(ctx, `SELECT state FROM `+table+` WHERE id::text=$1`, it.Ref).Scan(&state) == nil {
			it.State = state
		}
	}
}

func (m *Module) listCases(w http.ResponseWriter, r *http.Request) {
	v, ok := m.viewerOr500(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	f := caseFilter{Status: q.Get("status"), Severity: q.Get("severity"), Assignee: q.Get("assignee"), Query: q.Get("q")}
	f.Limit, _ = strconv.Atoi(q.Get("limit"))
	f.Before, _ = strconv.ParseInt(q.Get("before"), 10, 64)
	if f.Status != "" && f.Status != "all" && f.Status != "open" && !contains(CaseStatuses, f.Status) {
		platform.Error(w, 400, "status is open, all, new, investigating, contained or closed")
		return
	}
	if f.Severity != "" && !contains(Severities, f.Severity) {
		platform.Error(w, 400, "Unknown severity")
		return
	}
	if len(f.Query) > 200 {
		platform.Error(w, 400, "Search for at most 200 characters")
		return
	}
	list, err := m.readCases(r.Context(), v, f)
	if err != nil {
		platform.Error(w, 500, "Could not read Cases")
		return
	}
	platform.JSON(w, 200, list)
}

func (m *Module) getCase(w http.ResponseWriter, r *http.Request) {
	if c, _, ok := m.loadCase(w, r); ok {
		platform.JSON(w, 200, c)
	}
}

// Indicator names an address, host, user or Server.
type Indicator struct {
	Type  string `json:"type"`
	Value string `json:"value"`
}

// CaseInput opens a Case, optionally with its first evidence.
type CaseInput struct {
	Title      string   `json:"title"`
	Summary    string   `json:"summary"`
	Severity   string   `json:"severity"`
	AssigneeID string   `json:"assigneeId"`
	Tags       []string `json:"tags"`
	// Detection and Alert add a hit or an alert as the first evidence.
	Detection  int64       `json:"detection,omitempty"`
	Alert      int64       `json:"alert,omitempty"`
	Indicators []Indicator `json:"indicators"`
}

func (m *Module) checkTags(tags []string) error {
	if len(tags) > 32 {
		return errors.New("A Case has at most 32 tags")
	}
	for _, t := range tags {
		if !tagPattern.MatchString(t) {
			return fmt.Errorf("The tag %q has letters, digits and . _ : - only", t)
		}
	}
	return nil
}

// activeUser checks a person exists and is active.
func (m *Module) activeUser(ctx context.Context, id string) (string, bool) {
	var name string
	if m.DB.QueryRow(ctx, `SELECT username FROM users WHERE id::text=$1 AND status='active'`, id).Scan(&name) != nil {
		return "", false
	}
	return name, true
}

func (m *Module) createCase(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	v, ok := m.viewerOr500(w, r)
	if !ok {
		return
	}
	if !v.worker {
		platform.Error(w, 403, "Opening a Case needs the Security Cases right or an administrator")
		return
	}
	var in CaseInput
	if !decode(w, r, maxBody, &in) {
		return
	}
	in.Title, in.Summary = strings.TrimSpace(in.Title), strings.TrimSpace(search0(in.Summary))
	if in.Severity == "" {
		in.Severity = "medium"
	}
	if in.Tags == nil {
		in.Tags = []string{}
	}
	switch {
	case !nameOK.MatchString(in.Title):
		platform.Error(w, 400, "A Case has a title of up to 200 characters")
		return
	case len(in.Summary) > maxNoteChars:
		platform.Error(w, 400, "A summary is at most 20,000 characters")
		return
	case !contains(Severities, in.Severity):
		platform.Error(w, 400, "Unknown severity")
		return
	case len(in.Indicators) > 50:
		platform.Error(w, 400, "Add at most 50 indicators at once")
		return
	}
	if err := m.checkTags(in.Tags); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if in.AssigneeID != "" {
		if _, ok := m.activeUser(ctx, in.AssigneeID); !ok {
			platform.Error(w, 400, "The assignee is not an active person")
			return
		}
	}
	now := m.now()
	var first []newItem
	if in.Detection > 0 {
		it, code, err := m.detectionEvidence(ctx, v, in.Detection)
		if err != nil {
			platform.Error(w, code, err.Error())
			return
		}
		first = append(first, it)
	}
	if in.Alert > 0 {
		it, code, err := m.alertEvidence(ctx, v, in.Alert)
		if err != nil {
			platform.Error(w, code, err.Error())
			return
		}
		first = append(first, it)
	}
	for _, ind := range in.Indicators {
		it, code, err := m.indicatorItem(ctx, v, ind)
		if err != nil {
			platform.Error(w, code, err.Error())
			return
		}
		first = append(first, it)
	}
	c := Case{Title: in.Title, Summary: in.Summary, Severity: in.Severity, AssigneeID: in.AssigneeID, Tags: in.Tags}
	// The person who opens a Case keeps seeing it: they are on its sharing
	// list, which can be changed later.
	if !v.admin {
		c.SharedWith = []CasePerson{{ID: u.ID}}
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not open the Case")
		return
	}
	defer tx.Rollback(ctx)
	id, number, err := m.insertCase(ctx, tx, c, nil, "", actor(u), now)
	if err == nil {
		err = activity(ctx, tx, id, actor(u), now, "Opened")
	}
	for _, it := range first {
		if err == nil {
			err = addItem(ctx, tx, id, actor(u), now, it)
		}
	}
	if err == nil {
		err = platform.AuditTx(ctx, tx, r, "cases.create", id, "success", nil, map[string]any{"number": number, "title": in.Title, "severity": in.Severity,
			"assignee": in.AssigneeID, "evidence": len(first)})
	}
	if err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not open the Case")
		return
	}
	m.caseChanged(ctx, id, "open")
	// The opener sees it through sharing, an administrator through role.
	out, err := m.readCase(ctx, v, id)
	if err != nil {
		platform.Error(w, 500, "Could not read the Case")
		return
	}
	platform.JSON(w, 201, out)
}

// search0 removes NUL bytes, which PostgreSQL text refuses.
func search0(s string) string { return strings.ReplaceAll(s, "\x00", "") }

// CaseUpdate changes a Case; fields left out stay.
type CaseUpdate struct {
	Version    int       `json:"version"`
	Title      *string   `json:"title,omitempty"`
	Summary    *string   `json:"summary,omitempty"`
	Severity   *string   `json:"severity,omitempty"`
	Status     *string   `json:"status,omitempty"`
	AssigneeID *string   `json:"assigneeId,omitempty"`
	Tags       *[]string `json:"tags,omitempty"`
	// Closure is required when closing: resolved, false_positive, benign,
	// duplicate or other.
	Closure *string `json:"closure,omitempty"`
	Lessons *string `json:"lessons,omitempty"`
}

func (m *Module) updateCase(w http.ResponseWriter, r *http.Request) {
	c, v, ok := m.editable(w, r)
	if !ok {
		return
	}
	ctx, u := r.Context(), platform.CurrentUser(r)
	var in CaseUpdate
	if !decode(w, r, maxBody, &in) {
		return
	}
	if in.Version != c.Version {
		platform.Error(w, 409, "The Case changed since you opened it; reload and try again")
		return
	}
	next := c
	var notes []string
	if in.Title != nil {
		t := strings.TrimSpace(*in.Title)
		if !nameOK.MatchString(t) {
			platform.Error(w, 400, "A Case has a title of up to 200 characters")
			return
		}
		if t != c.Title {
			next.Title = t
			notes = append(notes, "Title changed to "+t)
		}
	}
	if in.Summary != nil {
		s := strings.TrimSpace(search0(*in.Summary))
		if len(s) > maxNoteChars {
			platform.Error(w, 400, "A summary is at most 20,000 characters")
			return
		}
		if s != c.Summary {
			next.Summary = s
			notes = append(notes, "Summary changed")
		}
	}
	if in.Severity != nil && *in.Severity != c.Severity {
		if !contains(Severities, *in.Severity) {
			platform.Error(w, 400, "Unknown severity")
			return
		}
		next.Severity = *in.Severity
		notes = append(notes, "Severity changed from "+severityName(c.Severity)+" to "+severityName(next.Severity))
	}
	if in.AssigneeID != nil && *in.AssigneeID != c.AssigneeID {
		if *in.AssigneeID == "" {
			notes = append(notes, "Unassigned")
		} else {
			name, ok := m.activeUser(ctx, *in.AssigneeID)
			if !ok {
				platform.Error(w, 400, "The assignee is not an active person")
				return
			}
			notes = append(notes, "Assigned to "+name)
		}
		next.AssigneeID = *in.AssigneeID
	}
	if in.Tags != nil {
		tags := *in.Tags
		if tags == nil {
			tags = []string{}
		}
		if err := m.checkTags(tags); err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
		if strings.Join(tags, ",") != strings.Join(c.Tags, ",") {
			next.Tags = tags
			notes = append(notes, "Tags changed")
		}
	}
	if in.Lessons != nil {
		l := strings.TrimSpace(search0(*in.Lessons))
		if len(l) > maxNoteChars {
			platform.Error(w, 400, "Lessons are at most 20,000 characters")
			return
		}
		if l != c.Lessons {
			next.Lessons = l
			notes = append(notes, "Lessons changed")
		}
	}
	if in.Closure != nil {
		if *in.Closure != "" && !contains(Closures, *in.Closure) {
			platform.Error(w, 400, "A Case closes as resolved, false_positive, benign, duplicate or other")
			return
		}
		next.Closure = *in.Closure
	}
	if in.Status != nil && *in.Status != c.Status {
		if !contains(CaseStatuses, *in.Status) {
			platform.Error(w, 400, "Unknown status")
			return
		}
		if c.MergedInto != nil {
			platform.Error(w, 409, "This Case was merged into another; work on that one")
			return
		}
		next.Status = *in.Status
		notes = append(notes, "Status changed from "+statusLabel(c.Status)+" to "+statusLabel(next.Status))
	}
	if next.Status == "closed" && c.Status != "closed" && next.Closure == "" {
		platform.Error(w, 400, "Say why the Case is closed")
		return
	}
	if len(notes) == 0 && next.Closure == c.Closure {
		platform.JSON(w, 200, c)
		return
	}
	now := m.now()
	s, _ := m.CaseSettings(ctx)
	respondBy, resolveBy := c.RespondBy, c.ResolveBy
	if next.Severity != c.Severity {
		respondBy, resolveBy = slaTimes(s, next.Severity, c.CreatedAt)
	}
	respondedAt, closedAt := c.RespondedAt, c.ClosedAt
	if respondedAt == nil && next.Status != "new" {
		respondedAt = &now
	}
	switch {
	case next.Status == "closed" && c.Status != "closed":
		closedAt = &now
	case next.Status != "closed":
		closedAt = nil
	}
	tags, _ := json.Marshal(next.Tags)
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the Case")
		return
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `UPDATE sec_cases SET title=$3,summary=$4,severity=$5,status=$6,assignee_id=$7,tags=$8,closure=$9,lessons=$10,
 respond_by=$11,resolve_by=$12,responded_at=$13,closed_at=$14,updated_at=$15,updated_by=$16,version=version+1 WHERE id::text=$1 AND version=$2`,
		c.ID, c.Version, next.Title, next.Summary, next.Severity, next.Status, next.AssigneeID, tags, next.Closure, next.Lessons,
		respondBy, resolveBy, respondedAt, closedAt, now, actor(u))
	if err == nil && tag.RowsAffected() == 0 {
		platform.Error(w, 409, "The Case changed since you opened it; reload and try again")
		return
	}
	for _, n := range notes {
		if err == nil {
			err = activity(ctx, tx, c.ID, actor(u), now, n)
		}
	}
	if err == nil {
		err = platform.AuditTx(ctx, tx, r, "cases.update", c.ID, "success",
			map[string]any{"status": c.Status, "severity": c.Severity, "assignee": c.AssigneeID, "closure": c.Closure},
			map[string]any{"status": next.Status, "severity": next.Severity, "assignee": next.AssigneeID, "closure": next.Closure})
	}
	if err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the Case")
		return
	}
	if ev := statusEvent(c.Status, next.Status); ev != "" {
		m.caseChanged(ctx, c.ID, ev)
	} else if c.Severity != next.Severity {
		m.caseChanged(ctx, c.ID, "severity")
	}
	m.respondCase(w, r, v, c.ID, 200)
}

func severityName(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// respondCase answers with the Case as the viewer sees it now; after a
// change that took it out of their sight, with 204.
func (m *Module) respondCase(w http.ResponseWriter, r *http.Request, v caseViewer, id string, status int) {
	c, err := m.readCase(r.Context(), v, id)
	if errors.Is(err, errNoCase) {
		w.WriteHeader(204)
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not read the Case")
		return
	}
	m.fillIncident(r, &c)
	m.fillResponses(r.Context(), &c)
	platform.JSON(w, status, c)
}

// ItemInput adds to a Case: a hit (detection, ref its ID), an alert (ref
// its ID), a stored record (record: source, key, at and server, from an
// evidence search), an indicator (type and value), a note, a task or a
// link (title and url).
type ItemInput struct {
	Kind   string    `json:"kind"`
	Ref    string    `json:"ref,omitempty"`
	Source string    `json:"source,omitempty"`
	Key    string    `json:"key,omitempty"`
	At     time.Time `json:"at,omitempty"`
	Server string    `json:"server,omitempty"`
	Type   string    `json:"type,omitempty"`
	Value  string    `json:"value,omitempty"`
	Title  string    `json:"title,omitempty"`
	Body   string    `json:"body,omitempty"`
	URL    string    `json:"url,omitempty"`
}

func (m *Module) addCaseItem(w http.ResponseWriter, r *http.Request) {
	c, v, ok := m.editable(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	var in ItemInput
	if !decode(w, r, maxBody, &in) {
		return
	}
	if !contains(addableKinds, in.Kind) {
		platform.Error(w, 400, "Add a detection, alert, record, indicator, note, task or link")
		return
	}
	if c.Status == "closed" && in.Kind != "note" {
		platform.Error(w, 409, "The Case is closed; reopen it to add evidence or tasks")
		return
	}
	var it newItem
	var err error
	code := 400
	switch in.Kind {
	case "detection":
		id, _ := strconv.ParseInt(in.Ref, 10, 64)
		it, code, err = m.detectionEvidence(ctx, v, id)
	case "alert":
		id, _ := strconv.ParseInt(in.Ref, 10, 64)
		it, code, err = m.alertEvidence(ctx, v, id)
	case "record":
		it, code, err = m.recordEvidence(ctx, v, in)
	case "indicator":
		it, code, err = m.indicatorItem(ctx, v, Indicator{Type: in.Type, Value: in.Value})
	case "note":
		body := strings.TrimSpace(search0(in.Body))
		if body == "" || len(body) > maxNoteChars {
			err = errors.New("A note has 1-20,000 characters")
		}
		// Credentials pasted into a note are masked.
		it = newItem{Kind: "note", Body: redactNote(body)}
	case "task":
		t := strings.TrimSpace(in.Title)
		if !nameOK.MatchString(t) {
			err = errors.New("A task has a title of up to 200 characters")
		}
		it = newItem{Kind: "task", Title: t}
	case "link":
		t, link := strings.TrimSpace(in.Title), strings.TrimSpace(in.URL)
		if !nameOK.MatchString(t) {
			err = errors.New("A link has a title of up to 200 characters")
		} else if !safeLink(link) {
			err = errors.New("A link is an https address or a page of this app (starting with #)")
		}
		it = newItem{Kind: "link", Title: t, Data: map[string]string{"url": link}}
	}
	if err != nil {
		platform.Error(w, code, err.Error())
		return
	}
	m.insertItems(w, r, v, c, []newItem{it}, "cases.item.add", map[string]any{"kind": it.Kind, "source": it.Source, "ref": it.Ref})
}

// insertItems adds items to a Case with an audit entry, within the item cap.
func (m *Module) insertItems(w http.ResponseWriter, r *http.Request, v caseViewer, c Case, items []newItem, action string, details map[string]any) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	now := m.now()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not change the Case")
		return
	}
	defer tx.Rollback(ctx)
	n, err := itemCount(ctx, tx, c.ID)
	if err == nil && n+len(items) > maxCaseItems {
		platform.Error(w, 409, "A Case holds at most 2,000 entries; open a new Case and link them")
		return
	}
	for _, it := range items {
		if err == nil {
			err = addItem(ctx, tx, c.ID, actor(u), now, it)
		}
	}
	if err == nil {
		_, err = tx.Exec(ctx, `UPDATE sec_cases SET version=version+1 WHERE id::text=$1`, c.ID)
	}
	if err == nil {
		err = platform.AuditTx(ctx, tx, r, action, c.ID, "success", nil, details)
	}
	if err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not change the Case")
		return
	}
	m.respondCase(w, r, v, c.ID, 200)
}

// safeLink accepts https addresses and the app's own pages.
func safeLink(s string) bool {
	if len(s) == 0 || len(s) > 2000 || strings.ContainsAny(s, " \r\n\t\x00<>\"'`") {
		return false
	}
	if strings.HasPrefix(s, "#") {
		return true
	}
	u, err := url.Parse(s)
	return err == nil && u.Scheme == "https" && u.Host != "" && u.User == nil
}

// redactNote masks credentials in a note but keeps hashes and words.
func redactNote(s string) string {
	x := map[string]string{"body": s}
	redactSample(x)
	return x["body"]
}

func (m *Module) taskDone(w http.ResponseWriter, r *http.Request) {
	c, v, ok := m.editable(w, r)
	if !ok {
		return
	}
	ctx, u := r.Context(), platform.CurrentUser(r)
	var in struct {
		Done bool `json:"done"`
	}
	if !decode(w, r, 1024, &in) {
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("item"), 10, 64)
	var title string
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not change the task")
		return
	}
	defer tx.Rollback(ctx)
	err = tx.QueryRow(ctx, `UPDATE sec_case_items SET done=$3 WHERE id=$1 AND case_id::text=$2 AND kind='task' RETURNING title`, id, c.ID, in.Done).Scan(&title)
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 404, "No such task")
		return
	}
	now := m.now()
	if err == nil {
		word := "Task reopened: "
		if in.Done {
			word = "Task done: "
		}
		err = activity(ctx, tx, c.ID, actor(u), now, word+title)
	}
	if err == nil {
		_, err = tx.Exec(ctx, `UPDATE sec_cases SET version=version+1 WHERE id::text=$1`, c.ID)
	}
	if err == nil {
		err = platform.AuditTx(ctx, tx, r, "cases.task", c.ID, "success", nil, map[string]any{"task": id, "done": in.Done})
	}
	if err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not change the task")
		return
	}
	m.respondCase(w, r, v, c.ID, 200)
}

// SharingInput is who a Case is shared with.
type SharingInput struct {
	Users []string `json:"users"`
}

func (m *Module) shareCase(w http.ResponseWriter, r *http.Request) {
	c, v, ok := m.editable(w, r)
	if !ok {
		return
	}
	ctx, u := r.Context(), platform.CurrentUser(r)
	var in SharingInput
	if !decode(w, r, 16<<10, &in) {
		return
	}
	if len(in.Users) > 50 {
		platform.Error(w, 400, "Share a Case with at most 50 people")
		return
	}
	seen := map[string]bool{}
	users := []string{}
	names := []string{}
	for _, id := range in.Users {
		if seen[id] {
			continue
		}
		seen[id] = true
		name, ok := m.activeUser(ctx, id)
		if !ok {
			platform.Error(w, 400, "Share only with active people")
			return
		}
		users = append(users, id)
		names = append(names, name)
	}
	before := []string{}
	for _, p := range c.SharedWith {
		before = append(before, p.ID)
	}
	now := m.now()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not share the Case")
		return
	}
	defer tx.Rollback(ctx)
	_, err = tx.Exec(ctx, `UPDATE sec_cases SET shared_with=$2,version=version+1,updated_at=$3,updated_by=$4 WHERE id::text=$1`, c.ID, users, now, actor(u))
	if err == nil {
		text := "Shared with nobody"
		if len(names) > 0 {
			sort.Strings(names)
			text = "Shared with " + strings.Join(names, ", ")
		}
		err = activity(ctx, tx, c.ID, actor(u), now, text)
	}
	if err == nil {
		err = platform.AuditTx(ctx, tx, r, "cases.share", c.ID, "success", map[string]any{"users": before}, map[string]any{"users": users})
	}
	if err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not share the Case")
		return
	}
	m.respondCase(w, r, v, c.ID, 200)
}

// MergeInput names the Case another is merged into.
type MergeInput struct {
	Into string `json:"into"`
}

func (m *Module) mergeCase(w http.ResponseWriter, r *http.Request) {
	from, v, ok := m.editable(w, r)
	if !ok {
		return
	}
	ctx, u := r.Context(), platform.CurrentUser(r)
	var in MergeInput
	if !decode(w, r, 1024, &in) {
		return
	}
	into, err := m.readCase(ctx, v, in.Into)
	if errors.Is(err, errNoCase) {
		platform.Error(w, 404, "No such Case to merge into")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not read the Case")
		return
	}
	switch {
	case into.ID == from.ID:
		platform.Error(w, 400, "A Case cannot be merged into itself")
		return
	case !contains(into.Can, "edit"):
		platform.Error(w, 403, "You may not change the Case to merge into")
		return
	case into.Status == "closed" || into.MergedInto != nil:
		platform.Error(w, 409, "Merge into an open Case")
		return
	case from.MergedInto != nil:
		platform.Error(w, 409, "This Case was already merged")
		return
	}
	now := m.now()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not merge the Cases")
		return
	}
	defer tx.Rollback(ctx)
	var moved int64
	tag, err := tx.Exec(ctx, `UPDATE sec_case_items SET case_id=$2::uuid WHERE case_id::text=$1 AND kind<>'activity'`, from.ID, into.ID)
	if err == nil {
		moved = tag.RowsAffected()
		_, err = tx.Exec(ctx, `UPDATE sec_cases t SET environments=ARRAY(SELECT DISTINCT unnest(t.environments || f.environments)),
 shared_with=ARRAY(SELECT DISTINCT unnest(t.shared_with || f.shared_with)),
 tags=(SELECT COALESCE(jsonb_agg(DISTINCT x),'[]') FROM jsonb_array_elements(t.tags || f.tags) x),
 updated_at=$3,updated_by=$4,version=t.version+1 FROM sec_cases f WHERE t.id::text=$2 AND f.id::text=$1`, from.ID, into.ID, now, actor(u))
	}
	if err == nil {
		_, err = tx.Exec(ctx, `UPDATE sec_cases SET status='closed',closure='duplicate',merged_into=$2::uuid,closed_at=$3,
 responded_at=COALESCE(responded_at,$3),updated_at=$3,updated_by=$4,version=version+1 WHERE id::text=$1`, from.ID, into.ID, now, actor(u))
	}
	if err == nil {
		err = activity(ctx, tx, from.ID, actor(u), now, fmt.Sprintf("Merged into CASE-%d", into.Number))
	}
	if err == nil {
		err = activity(ctx, tx, into.ID, actor(u), now, fmt.Sprintf("CASE-%d merged in (%d entries)", from.Number, moved))
	}
	if err == nil {
		err = platform.AuditTx(ctx, tx, r, "cases.merge", from.ID, "success", nil, map[string]any{"into": into.ID, "entries": moved})
	}
	if err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not merge the Cases")
		return
	}
	if from.Status != "closed" {
		m.caseChanged(ctx, from.ID, "resolve")
	}
	m.respondCase(w, r, v, into.ID, 200)
}

// IncidentLinkInput links an Incident (its ID or number), or unlinks with
// an empty value.
type IncidentLinkInput struct {
	Incident string `json:"incident"`
}

func (m *Module) linkIncident(w http.ResponseWriter, r *http.Request) {
	c, v, ok := m.editable(w, r)
	if !ok {
		return
	}
	ctx, u := r.Context(), platform.CurrentUser(r)
	var in IncidentLinkInput
	if !decode(w, r, 1024, &in) {
		return
	}
	ref := strings.TrimPrefix(strings.ToUpper(strings.TrimSpace(in.Incident)), "INC-")
	id, text := "", "Incident unlinked"
	if ref != "" {
		if m.ReadIncident == nil {
			platform.Error(w, 404, "This edition has no Incidents")
			return
		}
		inc, ok := m.ReadIncident(r, strings.ToLower(ref))
		if !ok {
			platform.Error(w, 404, "No such Incident")
			return
		}
		id, text = inc.ID, fmt.Sprintf("Linked to INC-%d", inc.Number)
	}
	if id == c.IncidentID {
		platform.JSON(w, 200, c)
		return
	}
	now := m.now()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not link the Incident")
		return
	}
	defer tx.Rollback(ctx)
	_, err = tx.Exec(ctx, `UPDATE sec_cases SET incident_id=$2,version=version+1,updated_at=$3,updated_by=$4 WHERE id::text=$1`, c.ID, id, now, actor(u))
	if err == nil {
		err = activity(ctx, tx, c.ID, actor(u), now, text)
	}
	if err == nil {
		err = platform.AuditTx(ctx, tx, r, "cases.incident", c.ID, "success", map[string]any{"incident": c.IncidentID}, map[string]any{"incident": id})
	}
	if err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not link the Incident")
		return
	}
	m.respondCase(w, r, v, c.ID, 200)
}

// ResponseInput records a response made through CrowdSec or Fail2ban.
type ResponseInput struct {
	Tool    string `json:"tool"`
	Request string `json:"request"`
}

// recordResponse ties a ban request the reader just made, through its own
// module, rights, confirmation, approvals and audit, to the Case. Nothing
// here bans: it only records which request was made.
func (m *Module) recordResponse(w http.ResponseWriter, r *http.Request) {
	c, v, ok := m.loadCase(w, r)
	if !ok {
		return
	}
	if !contains(c.Can, "respond") {
		platform.Error(w, 403, "Responses from Cases are off, or you may not change this Case")
		return
	}
	ctx, u := r.Context(), platform.CurrentUser(r)
	var in ResponseInput
	if !decode(w, r, 1024, &in) {
		return
	}
	table := map[string]string{"crowdsec": "crowdsec_requests", "fail2ban": "fail2ban_requests"}[in.Tool]
	if table == "" || !isUUID(in.Request) {
		platform.Error(w, 400, "Name a CrowdSec or Fail2ban request")
		return
	}
	value := "value"
	if in.Tool == "fail2ban" {
		value = "host(address)"
	}
	var op, target, state, targets string
	err := m.DB.QueryRow(ctx, `SELECT op,`+value+`,state,targets::text FROM `+table+` WHERE id::text=$1 AND requested_by=$2 AND created_at > $3`,
		in.Request, u.ID, m.now().Add(-time.Hour)).Scan(&op, &target, &state, &targets)
	if err != nil {
		platform.Error(w, 404, "No such request of yours in the last hour")
		return
	}
	title := fmt.Sprintf("%s %s with %s", severityName(op), target, map[string]string{"crowdsec": "CrowdSec", "fail2ban": "Fail2ban"}[in.Tool])
	it := newItem{Kind: "response", Source: in.Tool, Ref: strings.ToLower(in.Request), Title: title,
		Data: map[string]string{"op": op, "value": target}, ObservedAt: ptrTime(m.now())}
	m.insertItems(w, r, v, c, []newItem{it}, "cases.response", map[string]any{"tool": in.Tool, "request": in.Request, "op": op})
}

func ptrTime(t time.Time) *time.Time { return &t }

// CasePeople are the people a Case may be assigned or shared to.
func (m *Module) casePeople(w http.ResponseWriter, r *http.Request) {
	v, ok := m.viewerOr500(w, r)
	if !ok {
		return
	}
	out := []CasePerson{}
	if !v.worker {
		platform.JSON(w, 200, out)
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT id::text,username FROM users WHERE status='active' ORDER BY lower(username) LIMIT 2000`)
	if err != nil {
		platform.Error(w, 500, "Could not read people")
		return
	}
	defer rows.Close()
	for rows.Next() {
		var p CasePerson
		if rows.Scan(&p.ID, &p.Name) == nil {
			out = append(out, p)
		}
	}
	platform.JSON(w, 200, out)
}

func (m *Module) getCaseSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	m.forgetCaseSettings()
	s, err := m.CaseSettings(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not read the Case settings")
		return
	}
	platform.JSON(w, 200, s)
}

func (m *Module) saveCaseSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in CaseSettings
	if !decode(w, r, 8<<10, &in) {
		return
	}
	in.normalize()
	if err := in.validate(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the Case settings")
		return
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.seccases.settings'))`); err != nil {
		platform.Error(w, 500, "Could not save the Case settings")
		return
	}
	before, err := readCaseSettings(ctx, tx)
	if err != nil {
		platform.Error(w, 500, "Could not save the Case settings")
		return
	}
	if before.Version != in.Version {
		platform.Error(w, 409, "The Case settings changed since you opened them; reload and try again")
		return
	}
	in.Version++
	if _, err = tx.Exec(ctx, `INSERT INTO settings(key,value) VALUES('seccases',$1) ON CONFLICT(key) DO UPDATE SET value=EXCLUDED.value`, mustJSON(in)); err != nil {
		platform.Error(w, 500, "Could not save the Case settings")
		return
	}
	if err = platform.AuditTx(ctx, tx, r, "cases.settings", "seccases", "success", before, in); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the Case settings")
		return
	}
	m.forgetCaseSettings()
	platform.JSON(w, 200, in)
}
