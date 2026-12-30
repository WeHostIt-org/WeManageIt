package work

// Queues, canned responses, the agent's customer panel and articles from
// resolved requests (WK6). A queue is a saved WQL filter of a desk that
// agents work from; its issues and counts come from Search, as the agent,
// so a queue never shows what its reader may not browse.

import (
	"context"
	"net/http"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// Queue is a desk's saved view of its requests.
type Queue struct {
	ID        string   `json:"id"`
	ProjectID string   `json:"projectId"`
	Name      string   `json:"name"`
	WQL       string   `json:"wql"`
	Columns   []string `json:"columns"`
	Position  int      `json:"position"`
}

// QueueColumns are the columns a queue may show.
var QueueColumns = []string{"key", "summary", "status", "priority", "assignee", "reporter", "created", "updated", "sla"}

// Canned is a canned response: a person's own, or shared with a desk.
type Canned struct {
	ID        string `json:"id"`
	ProjectID string `json:"projectId"`
	Name      string `json:"name"`
	Body      string `json:"body"`
	Shared    bool   `json:"shared"`
	Mine      bool   `json:"mine"`
}

// CustomerContext is the agent's view of a request's customer.
type CustomerContext struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Customer bool   `json:"customer"`
	Email    string `json:"email"`
	Masked   bool   `json:"masked"`
	Org      string `json:"org"`
	// Requests are the customer's other requests in this desk.
	Requests []CustomerRequest `json:"requests"`
	// Plugins are those that may tell this agent more about the customer.
	Plugins []string `json:"plugins"`
}

// CustomerRequest is a past request in the customer panel.
type CustomerRequest struct {
	Key     string `json:"key"`
	Summary string `json:"summary"`
	Status  string `json:"status"`
}

func (m *Module) listQueues(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p, _, err := m.project(ctx, m.viewer(r), r.PathValue("project"))
	if err != nil {
		fail(w, err, "Project")
		return
	}
	rows, err := m.DB.Query(ctx, `SELECT id::text,project_id::text,name,wql,columns,position FROM work_queues WHERE tenant_id=$1 AND project_id::text=$2 ORDER BY position,name LIMIT 100`, tenantOf(ctx), p.ID)
	if err != nil {
		fail(w, err, "Queues")
		return
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Queue, error) {
		var q Queue
		return q, row.Scan(&q.ID, &q.ProjectID, &q.Name, &q.WQL, &q.Columns, &q.Position)
	})
	if err != nil {
		fail(w, err, "Queues")
		return
	}
	platform.JSON(w, 200, list)
}

func (m *Module) saveQueue(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	p, can, err := m.project(ctx, v, r.PathValue("project"))
	if err != nil {
		fail(w, err, "Project")
		return
	}
	if !can["administer"] {
		platform.Error(w, 403, "Only project administrators change queues")
		return
	}
	var in Queue
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.Name, err = line(in.Name, 80, "Name"); err != nil || in.Name == "" {
		platform.Error(w, 400, "Name the queue (at most 80 characters)")
		return
	}
	in.WQL = strings.TrimSpace(in.WQL)
	if len(in.WQL) > 4000 {
		platform.Error(w, 400, "The filter is at most 4000 characters")
		return
	}
	// The filter must compile, so a queue never breaks for its readers.
	if in.WQL != "" {
		s, err := m.scopeOf(ctx, r, v)
		if err == nil {
			_, err = m.run(ctx, s, "project = "+p.Key+" AND ("+in.WQL+")")
		}
		if err != nil {
			platform.Error(w, 400, "The filter is not valid WQL")
			return
		}
	}
	if len(in.Columns) == 0 {
		in.Columns = []string{"key", "summary", "status", "assignee", "sla"}
	}
	for _, c := range in.Columns {
		if !slices.Contains(QueueColumns, c) {
			platform.Error(w, 400, "A column is not known")
			return
		}
	}
	in.Columns = unique(in.Columns)
	id, code := r.PathValue("id"), 200
	t := tenantOf(ctx)
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if id == "" {
			var n int
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM work_queues WHERE tenant_id=$1 AND project_id::text=$2`, t, p.ID).Scan(&n); err != nil {
				return err
			}
			if n >= 100 {
				return refuse(409, "A desk holds at most 100 queues")
			}
			id, code = platform.ID(), 201
			if _, err := tx.Exec(ctx, `INSERT INTO work_queues(tenant_id,id,project_id,name,wql,columns,position) VALUES($1,$2,$3,$4,$5,$6,$7)`, t, id, p.ID, in.Name, in.WQL, in.Columns, in.Position); err != nil {
				return err
			}
		} else {
			tag, err := tx.Exec(ctx, `UPDATE work_queues SET name=$4,wql=$5,columns=$6,position=$7 WHERE tenant_id=$1 AND id::text=$2 AND project_id::text=$3`, t, id, p.ID, in.Name, in.WQL, in.Columns, in.Position)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 {
				return refuse(404, "Queue not found")
			}
		}
		return platform.AuditTx(ctx, tx, r, "work.queue.save", p.Key+"/"+in.Name, "success", nil, nil)
	})
	if err != nil {
		fail(w, err, "Queue")
		return
	}
	in.ID, in.ProjectID = id, p.ID
	platform.JSON(w, code, in)
}

func (m *Module) deleteQueue(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p, can, err := m.project(ctx, m.viewer(r), r.PathValue("project"))
	if err != nil {
		fail(w, err, "Project")
		return
	}
	if !can["administer"] {
		platform.Error(w, 403, "Only project administrators change queues")
		return
	}
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM work_queues WHERE tenant_id=$1 AND id::text=$2 AND project_id::text=$3`, tenantOf(ctx), r.PathValue("id"), p.ID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return refuse(404, "Queue not found")
		}
		return platform.AuditTx(ctx, tx, r, "work.queue.delete", p.Key+"/"+r.PathValue("id"), "success", nil, nil)
	})
	if err != nil {
		fail(w, err, "Queue")
		return
	}
	w.WriteHeader(204)
}

// listCanned answers the caller's own canned responses and those shared
// with desks they may browse; ?project= narrows to one desk.
func (m *Module) listCanned(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	if v.Limited || v.UserID == "" {
		platform.Error(w, 403, "Canned responses are for agents")
		return
	}
	want := ""
	if ref := r.URL.Query().Get("project"); ref != "" {
		p, _, err := m.project(ctx, v, ref)
		if err != nil {
			fail(w, err, "Project")
			return
		}
		want = p.ID
	}
	rows, err := m.DB.Query(ctx, `SELECT id::text,COALESCE(project_id::text,''),name,body,shared,owner_id=$2 FROM work_canned
 WHERE tenant_id=$1 AND (owner_id=$2 OR shared) AND ($3='' OR project_id IS NULL OR project_id::text=$3) ORDER BY name LIMIT 500`, tenantOf(ctx), v.UserID, want)
	if err != nil {
		fail(w, err, "Canned responses")
		return
	}
	all, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Canned, error) {
		var c Canned
		return c, row.Scan(&c.ID, &c.ProjectID, &c.Name, &c.Body, &c.Shared, &c.Mine)
	})
	if err != nil {
		fail(w, err, "Canned responses")
		return
	}
	list := []Canned{}
	ok := map[string]bool{}
	for _, c := range all {
		if !c.Mine && c.ProjectID != "" {
			if _, seen := ok[c.ProjectID]; !seen {
				_, _, err := m.project(ctx, v, c.ProjectID)
				ok[c.ProjectID] = err == nil
			}
			if !ok[c.ProjectID] {
				continue
			}
		}
		if !c.Mine && c.ProjectID == "" {
			continue
		}
		list = append(list, c)
	}
	platform.JSON(w, 200, list)
}

// saveCanned makes or changes a canned response: one's own, or one shared
// with a desk the caller administers.
func (m *Module) saveCanned(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	if v.Limited || v.UserID == "" {
		platform.Error(w, 403, "Canned responses are for agents")
		return
	}
	var in Canned
	if !platform.Decode(w, r, &in) {
		return
	}
	var err error
	if in.Name, err = line(in.Name, 80, "Name"); err != nil || in.Name == "" {
		platform.Error(w, 400, "Name the response (at most 80 characters)")
		return
	}
	if in.Body, err = clean(in.Body, 16384, "Text"); err != nil || strings.TrimSpace(in.Body) == "" {
		platform.Error(w, 400, "Write the response (at most 16384 characters)")
		return
	}
	var project *string
	if in.ProjectID != "" {
		p, can, err := m.project(ctx, v, in.ProjectID)
		if err != nil {
			fail(w, err, "Project")
			return
		}
		if in.Shared && !can["administer"] {
			platform.Error(w, 403, "Only project administrators share responses with a desk")
			return
		}
		in.ProjectID = p.ID
		project = &in.ProjectID
	} else if in.Shared {
		platform.Error(w, 400, "Choose the desk to share the response with")
		return
	}
	id, code := r.PathValue("id"), 200
	t := tenantOf(ctx)
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if id == "" {
			var n int
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM work_canned WHERE tenant_id=$1 AND owner_id=$2`, t, v.UserID).Scan(&n); err != nil {
				return err
			}
			if n >= 200 {
				return refuse(409, "At most 200 canned responses each")
			}
			id, code = platform.ID(), 201
			_, err := tx.Exec(ctx, `INSERT INTO work_canned(tenant_id,id,project_id,name,body,owner_id,shared) VALUES($1,$2,$3,$4,$5,$6,$7)`, t, id, project, in.Name, in.Body, v.UserID, in.Shared)
			return err
		}
		tag, err := tx.Exec(ctx, `UPDATE work_canned SET project_id=$4,name=$5,body=$6,shared=$7,updated_at=now() WHERE tenant_id=$1 AND id::text=$2 AND owner_id=$3`, t, id, v.UserID, project, in.Name, in.Body, in.Shared)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return refuse(404, "Canned response not found")
		}
		return nil
	})
	if err != nil {
		fail(w, err, "Canned response")
		return
	}
	in.ID, in.Mine = id, true
	platform.JSON(w, code, in)
}

func (m *Module) deleteCanned(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	tag, err := m.DB.Exec(ctx, `DELETE FROM work_canned WHERE tenant_id=$1 AND id::text=$2 AND owner_id=$3`, tenantOf(ctx), r.PathValue("id"), v.UserID)
	if err != nil || tag.RowsAffected() == 0 || v.UserID == "" {
		platform.Error(w, 404, "Canned response not found")
		return
	}
	w.WriteHeader(204)
}

// issueCustomer is the agent's customer panel: who raised the request, their
// organisation and their other requests here. The address is masked unless
// the agent administers the project.
func (m *Module) issueCustomer(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	x, p, can, err := m.issue(ctx, v, r.PathValue("issue"))
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	var c CustomerContext
	var kind string
	if m.DB.QueryRow(ctx, `SELECT u.id::text,COALESCE(NULLIF(to_jsonb(u)->>'display_name',''),u.username),COALESCE(to_jsonb(u)->>'email',''),COALESCE(to_jsonb(u)->>'kind','person'),
 COALESCE((SELECT o.name FROM work_issues i JOIN work_orgs o ON o.id=i.org_id AND o.tenant_id=i.tenant_id WHERE i.tenant_id=$1 AND i.id::text=$3),'')
 FROM users u WHERE u.id::text=$2`, tenantOf(ctx), x.reporterID, x.id).Scan(&c.ID, &c.Name, &c.Email, &kind, &c.Org) != nil {
		platform.JSON(w, 200, CustomerContext{Requests: []CustomerRequest{}, Plugins: []string{}})
		return
	}
	c.Customer = kind == "customer"
	if !can["administer"] && c.Email != "" {
		c.Email, c.Masked = mask(c.Email), true
	}
	rows, err := m.DB.Query(ctx, `SELECT i.key,i.summary,s.name FROM work_issues i JOIN work_statuses s ON s.id=i.status_id AND s.tenant_id=i.tenant_id
 WHERE i.tenant_id=$1 AND i.project_id::text=$2 AND i.reporter_id=$3 AND i.id::text<>$4 AND i.deleted_at IS NULL AND `+v.sees("i")+` ORDER BY i.created_at DESC LIMIT 20`, tenantOf(ctx), p.ID, x.reporterID, x.id)
	if err == nil {
		c.Requests, _ = pgx.CollectRows(rows, func(row pgx.CollectableRow) (CustomerRequest, error) {
			var q CustomerRequest
			return q, row.Scan(&q.Key, &q.Summary, &q.Status)
		})
	}
	if c.Requests == nil {
		c.Requests = []CustomerRequest{}
	}
	c.Plugins = m.customerPlugins(ctx, p, can)
	platform.JSON(w, 200, c)
}

// issueArticle drafts a knowledge base page from a resolved request, as
// the agent (Docs decides whether they may add pages to the space): the
// summary, the description and the public comments, never internal notes.
// The draft is kept from customers and public readers until a space
// administrator reviews and publishes it.
func (m *Module) issueArticle(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	x, p, can, err := m.issue(ctx, v, r.PathValue("issue"))
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	if !can["edit"] {
		platform.Error(w, 403, "You may not edit this issue")
		return
	}
	d := m.deskOf(ctx, m.DB, p.ID)
	if d.KnowledgeSpace == "" || m.Knowledge == nil {
		platform.Error(w, 409, "The desk has no knowledge base")
		return
	}
	spaceID, _, err := m.Knowledge.Space(ctx, d.KnowledgeSpace)
	if err != nil {
		platform.Error(w, 409, "The knowledge base space was not found")
		return
	}
	var summary, description string
	var resolved bool
	_ = m.DB.QueryRow(ctx, `SELECT summary,description,resolved_at IS NOT NULL FROM work_issues WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), x.id).Scan(&summary, &description, &resolved)
	if !resolved {
		platform.Error(w, 409, "Resolve the request first")
		return
	}
	var b strings.Builder
	b.WriteString(description)
	rows, err := m.DB.Query(ctx, `SELECT body FROM work_comments WHERE tenant_id=$1 AND issue_id::text=$2 AND visibility='public' AND deleted_at IS NULL ORDER BY created_at LIMIT 50`, tenantOf(ctx), x.id)
	if err == nil {
		bodies, _ := pgx.CollectRows(rows, pgx.RowTo[string])
		if len(bodies) > 0 {
			b.WriteString("\n\n## Answer\n")
			for _, body := range bodies {
				b.WriteString("\n" + body + "\n")
			}
		}
	}
	id, err := m.Knowledge.Draft(ctx, r, spaceID, Cut(summary, 200), Cut(b.String(), 200000))
	if err != nil {
		platform.Error(w, 409, "The draft was not saved: "+err.Error())
		return
	}
	platform.JSON(w, 201, map[string]any{"id": id, "draft": true})
}

// tellCustomer lets a request's reporter and participants know of a public
// reply or a status change, if they may still see it on the portal.
// kind names the notice for the project's wording.
func (m *Module) tellCustomer(ctx context.Context, issueID, kind, what, actorID string) {
	var reporter string
	if m.DB.QueryRow(ctx, `SELECT reporter_id FROM work_issues WHERE tenant_id=$1 AND id::text=$2 AND deleted_at IS NULL AND request_type_id IS NOT NULL`,
		tenantOf(ctx), issueID).Scan(&reporter) != nil {
		return
	}
	m.tellPortal(ctx, issueID, reporter, kind, what, actorID)
	rows, err := m.DB.Query(ctx, `SELECT user_id FROM work_participants WHERE tenant_id=$1 AND issue_id::text=$2 AND user_id<>$3`, tenantOf(ctx), issueID, reporter)
	if err != nil {
		return
	}
	people, _ := pgx.CollectRows(rows, pgx.RowTo[string])
	for _, id := range people {
		m.tellPortal(ctx, issueID, id, kind, what, actorID)
	}
}

// tellPortal tells one person about a request, other than whoever did it,
// if they may see it on the portal. The text names the request, never what
// agents wrote internally.
func (m *Module) tellPortal(ctx context.Context, issueID, reporter, kind, what, actorID string) {
	var key, summary, status, statusID string
	if reporter == "" || reporter == actorID || m.DB.QueryRow(ctx, `SELECT i.key,i.summary,s.name,s.id::text FROM work_issues i JOIN work_statuses s ON s.id=i.status_id AND s.tenant_id=i.tenant_id WHERE i.tenant_id=$1 AND i.id::text=$2 AND i.deleted_at IS NULL`,
		tenantOf(ctx), issueID).Scan(&key, &summary, &status, &statusID) != nil {
		return
	}
	u, ok := m.principal(ctx, reporter)
	if !ok {
		return
	}
	x, err := m.portalRequest(ctx, m.viewerOf(ctx, u), key)
	if err != nil {
		return
	}
	// The actor is who the customer would see on the portal.
	actor := "Support"
	if m.isCustomer(ctx, actorID) || !x.desk.HideAgentNames {
		_ = m.DB.QueryRow(ctx, `SELECT COALESCE(NULLIF(to_jsonb(u)->>'display_name',''),'Support') FROM users u WHERE u.id::text=$1`, actorID).Scan(&actor)
	}
	title, body := m.noticeTexts(ctx, x.projectID)["customer_"+kind].worded(Cut(what+": "+key, 200), Cut(summary, 500),
		map[string]string{"key": key, "summary": summary, "actor": actor, "project": deskName(x.p, x.desk), "status": x.desk.customerStatus(statusID, status)})
	n := Notice{UserID: reporter, Kind: "notified", ActorID: actorID, Title: title, Body: body, Link: "/support/#/requests/" + key}
	if x.desk.MailFrom != "" {
		n.FromName, n.FromAddress = deskName(x.p, x.desk), x.desk.MailFrom
	}
	if err := m.notify(ctx, n); err != nil {
		return
	}
}
