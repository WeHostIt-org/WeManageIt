package work

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// schemaV26 adds request participants: people beside the reporter who see a
// request on the portal, reply to it and hear of replies.
const schemaV26 = `
CREATE TABLE IF NOT EXISTS work_participants(
 issue_id uuid NOT NULL REFERENCES work_issues(id) ON DELETE RESTRICT,
 user_id text NOT NULL,
 added_by text NOT NULL DEFAULT '',
 added_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(issue_id,user_id));
CREATE INDEX IF NOT EXISTS work_participants_user ON work_participants(user_id);
INSERT INTO module_migrations VALUES('work',26) ON CONFLICT DO NOTHING;`

// maxParticipants is the most participants a request has.
const maxParticipants = 50

// participantAddsPerMinute limits adding by name, which answers whether
// somebody uses the desk.
const participantAddsPerMinute = 10

// Participant is a person who follows somebody else's request.
type Participant struct {
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	AddedAt time.Time `json:"addedAt"`
}

// ParticipantInput names the person: their whole username or email address.
type ParticipantInput struct {
	Person string `json:"person"`
}

// takesPart is the SQL that says the person ($n) participates in issue i.
func takesPart(n string) string {
	return `EXISTS(SELECT 1 FROM work_participants wp WHERE wp.tenant_id=i.tenant_id AND wp.issue_id=i.id AND wp.user_id=` + n + `)`
}

// participantsOf lists a request's participants. For the portal, staff go
// by their display name, or as Support when the desk hides names, and nobody
// by their username.
func (m *Module) participantsOf(ctx context.Context, issueID string, portal, hide bool) ([]Participant, error) {
	rows, err := m.DB.Query(ctx, `SELECT wp.user_id,CASE WHEN $3 AND COALESCE(to_jsonb(u)->>'kind','')<>'customer' THEN (CASE WHEN $4 THEN 'Support' ELSE COALESCE(NULLIF(to_jsonb(u)->>'display_name',''),'Support') END)
	 ELSE COALESCE(NULLIF(to_jsonb(u)->>'display_name',''),CASE WHEN $3 THEN 'Customer' ELSE u.username END,'') END,wp.added_at
	 FROM work_participants wp LEFT JOIN users u ON u.id::text=wp.user_id WHERE wp.tenant_id=$1 AND wp.issue_id::text=$2 ORDER BY wp.added_at,wp.user_id`, tenantOf(ctx), issueID, portal, hide)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Participant])
	if list == nil {
		list = []Participant{}
	}
	return list, err
}

// errNoParticipant is one answer for every reason, so adding by name tells
// nobody who has an account.
var errNoParticipant = refuse(400, "Nobody with that username or email address may use this help desk")

// deskPerson finds the person with a whole username or email address who
// may use a project's desk, with the kind of their account. Everybody else
// gets one answer.
func (m *Module) deskPerson(ctx context.Context, v Viewer, person, projectID string) (string, string, error) {
	person = strings.TrimSpace(person)
	if person == "" || len(person) > 254 {
		return "", "", refuse(400, "Write the person's username or email address")
	}
	if err := m.allow(ctx, v.UserID, "participant", participantAddsPerMinute); err != nil {
		return "", "", err
	}
	rows, err := m.DB.Query(ctx, `SELECT u.id::text,COALESCE(to_jsonb(u)->>'kind','') FROM users u WHERE u.status='active' AND `+memberOf+` AND (lower(u.username)=lower($2) OR lower(COALESCE(to_jsonb(u)->>'email',''))=lower($2)) LIMIT 2`, tenantOf(ctx), person)
	if err != nil {
		return "", "", err
	}
	type found struct{ ID, Kind string }
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[found])
	if err != nil {
		return "", "", err
	}
	if len(list) != 1 {
		return "", "", errNoParticipant
	}
	u, ok := m.principal(ctx, list[0].ID)
	if !ok {
		return "", "", errNoParticipant
	}
	if _, _, err := m.deskFor(ctx, m.viewerOf(ctx, u), projectID); err != nil {
		return "", "", errNoParticipant
	}
	return list[0].ID, list[0].Kind, nil
}

// shareOrg says whether two people are members of one organisation.
func (m *Module) shareOrg(ctx context.Context, a, b string) bool {
	theirs := m.orgsOf(ctx, b)
	return slices.ContainsFunc(m.orgsOf(ctx, a), func(o PortalOrg) bool {
		return slices.ContainsFunc(theirs, func(x PortalOrg) bool { return x.ID == o.ID })
	})
}

// addParticipant adds the person named to a request, if they may use its
// desk, and tells them.
func (m *Module) addParticipant(ctx context.Context, r *http.Request, v Viewer, x portalIssue, person string, portal bool) error {
	id, kind, err := m.deskPerson(ctx, v, person, x.projectID)
	if err != nil {
		return err
	}
	if portal && x.desk.HideAgentNames && kind != "customer" {
		return errNoParticipant
	}
	if id == x.reporterID {
		return refuse(409, "The person who raised the request follows it already")
	}
	// On the portal, only people of the reporter's own organisations are
	// added: adding anyone else would tell their name.
	if portal && !m.shareOrg(ctx, x.reporterID, id) {
		return errNoParticipant
	}
	added := false
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		// The issue's row is locked, so the count holds.
		var n int
		if _, err := tx.Exec(ctx, `SELECT 1 FROM work_issues WHERE tenant_id=$1 AND id::text=$2 FOR UPDATE`, tenantOf(ctx), x.id); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM work_participants WHERE tenant_id=$1 AND issue_id::text=$2`, tenantOf(ctx), x.id).Scan(&n); err != nil {
			return err
		}
		if n >= maxParticipants {
			return refuse(409, "A request has at most 50 participants")
		}
		tag, err := tx.Exec(ctx, `INSERT INTO work_participants(tenant_id,issue_id,user_id,added_by) VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING`, tenantOf(ctx), x.id, id, v.UserID)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		added = true
		return platform.AuditTx(ctx, tx, r, "work.participant.add", x.key, "success", nil, map[string]string{"user": id})
	})
	if err == nil && added {
		m.tellPortal(ctx, x.id, id, "participant", "You Were Added to a Request", v.UserID)
	}
	return err
}

// removeParticipant takes a person off a request.
func (m *Module) removeParticipant(ctx context.Context, r *http.Request, x portalIssue, id string) error {
	return pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM work_participants WHERE tenant_id=$1 AND issue_id::text=$2 AND user_id=$3`, tenantOf(ctx), x.id, id)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "work.participant.remove", x.key, "success", nil, map[string]string{"user": id})
	})
}

// portalParticipants adds (POST) or removes (DELETE) a participant on the
// portal: the person who raised the request, and a participant themselves.
func (m *Module) portalParticipants(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	x, err := m.portalRequest(ctx, v, r.PathValue("key"))
	if err != nil {
		fail(w, err, "Request")
		return
	}
	id := r.PathValue("id")
	if x.reporterID != v.UserID && (id == "" || id != v.UserID) {
		platform.Error(w, 403, "Only the person who raised the request changes who takes part")
		return
	}
	if r.Method == "DELETE" {
		if err := m.removeParticipant(ctx, r, x, id); err != nil {
			fail(w, err, "Participant")
			return
		}
		// Someone who left may see the request no more.
		w.WriteHeader(204)
		return
	}
	var in ParticipantInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := m.addParticipant(ctx, r, v, x, in.Person, true); err != nil {
		fail(w, err, "Participant")
		return
	}
	out, err := m.portalLoad(ctx, v, x.key)
	if err != nil {
		fail(w, err, "Request")
		return
	}
	platform.JSON(w, 200, out)
}

// issueParticipants lists, adds and removes a request's participants for
// staff: Browse to read, Edit Issues to change.
func (m *Module) issueParticipants(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	x, p, can, err := m.issue(ctx, v, r.PathValue("issue"))
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	q := portalIssue{id: x.id, key: x.key, projectID: p.ID, p: p, desk: m.deskOf(ctx, m.DB, p.ID)}
	var request bool
	if err := m.DB.QueryRow(ctx, `SELECT reporter_id,request_type_id IS NOT NULL FROM work_issues WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), x.id).Scan(&q.reporterID, &request); err != nil {
		fail(w, err, "Issue")
		return
	}
	if r.Method != "GET" {
		if !can["edit"] {
			platform.Error(w, 403, "You may not edit this issue")
			return
		}
		if err := writable(x, p); err != nil {
			fail(w, err, "Issue")
			return
		}
		if !request {
			platform.Error(w, 409, "Only customer requests have participants")
			return
		}
	}
	switch r.Method {
	case "POST":
		var in ParticipantInput
		if !platform.Decode(w, r, &in) {
			return
		}
		err = m.addParticipant(ctx, r, v, q, in.Person, false)
	case "DELETE":
		err = m.removeParticipant(ctx, r, q, r.PathValue("user"))
	}
	if err != nil {
		fail(w, err, "Participant")
		return
	}
	list, err := m.participantsOf(ctx, x.id, false, false)
	if err != nil {
		fail(w, err, "Participants")
		return
	}
	platform.JSON(w, 200, list)
}
