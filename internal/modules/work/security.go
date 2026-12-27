package work

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform"
)

// This file holds security levels: a project's named lists of people and
// groups, and the condition that keeps an issue with a level from everyone
// else. A level only ever narrows what the project's rules give.

// schemaV20 adds security levels.
const schemaV20 = `
CREATE TABLE IF NOT EXISTS work_security_levels(
 id uuid PRIMARY KEY,
 project_id uuid NOT NULL REFERENCES work_projects(id) ON DELETE RESTRICT,
 name text NOT NULL CHECK(length(name) BETWEEN 1 AND 80),
 description text NOT NULL DEFAULT '' CHECK(length(description)<=500),
 members jsonb NOT NULL DEFAULT '[]',
 is_default boolean NOT NULL DEFAULT false,
 archived boolean NOT NULL DEFAULT false,
 version integer NOT NULL DEFAULT 1,
 created_at timestamptz NOT NULL DEFAULT now());
CREATE UNIQUE INDEX IF NOT EXISTS work_security_levels_name ON work_security_levels(project_id,lower(name));
CREATE UNIQUE INDEX IF NOT EXISTS work_security_levels_default ON work_security_levels(project_id) WHERE is_default;
ALTER TABLE work_issues ADD COLUMN IF NOT EXISTS security_id uuid REFERENCES work_security_levels(id) ON DELETE RESTRICT;
INSERT INTO module_migrations VALUES('work',20) ON CONFLICT DO NOTHING;`

const maxSecurityLevels = 50

// SecurityMember is a person or a group a level lets in.
type SecurityMember struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
	Name string `json:"name"`
}

// SecurityLevel is one of a project's security levels. members are listed
// to project administrators only; usable says whether the caller may
// choose the level for an issue.
type SecurityLevel struct {
	ID          string           `json:"id"`
	ProjectID   string           `json:"projectId"`
	Name        string           `json:"name"`
	Description string           `json:"description"`
	Members     []SecurityMember `json:"members"`
	Default     bool             `json:"default"`
	Archived    bool             `json:"archived"`
	Usable      bool             `json:"usable"`
	Issues      int              `json:"issues"`
	Version     int              `json:"version"`
}

// SecurityLevelInput creates or changes a level.
type SecurityLevelInput struct {
	Name        string           `json:"name"`
	Description string           `json:"description"`
	Members     []SecurityMember `json:"members"`
	Default     bool             `json:"default"`
	Archived    bool             `json:"archived"`
	Version     int              `json:"version"`
}

// levelsOf lists the levels that let a person in: those naming them or one
// of their groups, and every level of a project they lead.
func (m *Module) levelsOf(ctx context.Context, v Viewer) []string {
	groups := make([]string, 0, len(v.Groups))
	for g := range v.Groups {
		groups = append(groups, g)
	}
	rows, err := m.DB.Query(ctx, `SELECT l.id::text FROM work_security_levels l JOIN work_projects p ON p.id=l.project_id AND p.tenant_id=l.tenant_id
 WHERE l.tenant_id=$1 AND (p.lead_id=$2 OR EXISTS(SELECT 1 FROM jsonb_array_elements(l.members) x
  WHERE (x->>'kind'='user' AND x->>'id'=$2) OR (x->>'kind'='group' AND x->>'id'=ANY($3))))`, tenantOf(ctx), v.UserID, groups)
	if err != nil {
		return nil
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil
	}
	return ids
}

// sees is the SQL condition for the issues, under a table alias, whose
// security level lets the viewer in: no level, one of theirs, or an issue
// they report or are assigned. Every query that reads issues for a person
// carries it. IDs are checked before they are written into the query.
func (v Viewer) sees(alias string) string {
	if v.Admin {
		return "true"
	}
	conds := []string{alias + ".security_id IS NULL"}
	var ids []string
	for _, id := range v.levels {
		if uuidPattern.MatchString(id) {
			ids = append(ids, "'"+id+"'::uuid")
		}
	}
	if len(ids) > 0 {
		conds = append(conds, alias+".security_id IN ("+strings.Join(ids, ",")+")")
	}
	if uuidPattern.MatchString(v.UserID) {
		conds = append(conds, alias+".assignee_id='"+v.UserID+"'", alias+".reporter_id='"+v.UserID+"'")
	}
	return "(" + strings.Join(conds, " OR ") + ")"
}

// seesIssue decides one issue, for access checks that already read it.
func (v Viewer) seesIssue(level, assigneeID, reporterID string) bool {
	return level == "" || v.Admin || slices.Contains(v.levels, level) || (v.UserID != "" && (assigneeID == v.UserID || reporterID == v.UserID))
}

// restricted says whether an issue has a security level: what leaves Work
// for a place with its own readers (chat, outbound webhooks) leaves such
// issues out.
func (m *Module) restricted(ctx context.Context, issueID string) bool {
	hidden := true
	if m.DB.QueryRow(ctx, `SELECT security_id IS NOT NULL FROM work_issues WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), issueID).Scan(&hidden) != nil {
		return true
	}
	return hidden
}

// hideReports takes the issues the person may not see out of the reports
// kept with closed sprints, and out of their totals: those reports are made
// again from the sprints' events, without them.
func (m *Module) hideReports(ctx context.Context, v Viewer, list []Sprint) error {
	if v.Admin {
		return nil
	}
	ids := []string{}
	for _, s := range list {
		if s.Report != nil {
			ids = append(ids, s.ID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	rows, err := m.DB.Query(ctx, `SELECT DISTINCT e.sprint_id::text FROM work_sprint_events e JOIN work_issues i ON i.id=e.issue_id AND i.tenant_id=e.tenant_id
 WHERE e.tenant_id=$1 AND e.sprint_id::text=ANY($2) AND NOT `+v.sees("i"), tenantOf(ctx), ids)
	if err != nil {
		return err
	}
	partial, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for i, s := range list {
		if s.Report == nil || !slices.Contains(partial, s.ID) {
			continue
		}
		rep, err := m.sprintReport(ctx, v, s, s.Report.Unit)
		if err != nil {
			return err
		}
		rep.CarriedTo = s.Report.CarriedTo
		list[i].Report = &rep
	}
	return nil
}

func (m *Module) hideReport(ctx context.Context, v Viewer, s *Sprint) error {
	one := []Sprint{*s}
	err := m.hideReports(ctx, v, one)
	s.Report = one[0].Report
	return err
}

// securityLevels lists a project's levels, each with how many of its issues
// the person sees.
func (m *Module) securityLevels(ctx context.Context, v Viewer, projectID string) ([]SecurityLevel, error) {
	rows, err := m.DB.Query(ctx, `SELECT l.id::text,l.project_id::text,l.name,l.description,l.members,l.is_default,l.archived,
 (SELECT count(*) FROM work_issues i WHERE i.tenant_id=l.tenant_id AND i.security_id=l.id AND i.deleted_at IS NULL AND `+v.sees("i")+`),l.version
 FROM work_security_levels l WHERE l.tenant_id=$1 AND l.project_id::text=$2 ORDER BY lower(l.name)`, tenantOf(ctx), projectID)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (SecurityLevel, error) {
		var l SecurityLevel
		var raw []byte
		err := row.Scan(&l.ID, &l.ProjectID, &l.Name, &l.Description, &raw, &l.Default, &l.Archived, &l.Issues, &l.Version)
		l.Members = []SecurityMember{}
		_ = json.Unmarshal(raw, &l.Members)
		return l, err
	})
	if list == nil {
		list = []SecurityLevel{}
	}
	return list, err
}

// listSecurityLevels answers every level to project administrators, and to
// others the ones that let them in, without who else they name.
func (m *Module) listSecurityLevels(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	p, can, err := m.project(ctx, v, r.PathValue("project"))
	if err != nil {
		fail(w, err, "Project")
		return
	}
	list, err := m.securityLevels(ctx, v, p.ID)
	if err != nil {
		fail(w, err, "Security levels")
		return
	}
	out := []SecurityLevel{}
	for _, l := range list {
		l.Usable = can["edit"] && !l.Archived && v.seesIssue(l.ID, "", "")
		if !can["administer"] {
			if !v.seesIssue(l.ID, "", "") {
				continue
			}
			l.Members, l.Issues = []SecurityMember{}, 0
		}
		out = append(out, l)
	}
	platform.JSON(w, 200, out)
}

func (m *Module) securityInput(ctx context.Context, in SecurityLevelInput) (SecurityLevelInput, error) {
	var err error
	if in.Name, err = line(in.Name, 80, "Name"); err != nil {
		return in, err
	}
	if in.Name == "" {
		return in, refuse(400, "Name is required")
	}
	if in.Description, err = clean(in.Description, 500, "Description"); err != nil {
		return in, err
	}
	if len(in.Members) > 200 {
		return in, refuse(400, "A level names at most 200 people and groups")
	}
	if in.Archived && in.Default {
		return in, refuse(400, "An archived level cannot be the default")
	}
	out := []SecurityMember{}
	for _, x := range in.Members {
		switch x.Kind {
		case "user":
			name, ok := m.person(ctx, x.ID)
			if !ok {
				return in, refuse(400, "A level names someone who is not a person here")
			}
			x.Name = name
		case "group":
			if !uuidPattern.MatchString(x.ID) || m.DB.QueryRow(ctx, `SELECT name FROM iam_groups WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), x.ID).Scan(&x.Name) != nil {
				return in, refuse(400, "A level names a group that does not exist")
			}
		default:
			return in, refuse(400, "kind must be group or user")
		}
		if !slices.ContainsFunc(out, func(o SecurityMember) bool { return o.Kind == x.Kind && o.ID == x.ID }) {
			out = append(out, x)
		}
	}
	in.Members = out
	return in, nil
}

// named says whether a list of members names the person or a group of theirs.
func (v Viewer) named(list []SecurityMember) bool {
	return slices.ContainsFunc(list, func(x SecurityMember) bool {
		return x.Kind == "user" && x.ID == v.UserID || x.Kind == "group" && v.Groups[x.ID]
	})
}

func (m *Module) createSecurityLevel(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p, can, err := m.project(ctx, m.viewer(r), r.PathValue("project"))
	if err != nil {
		fail(w, err, "Project")
		return
	}
	if !can["administer"] {
		platform.Error(w, 403, "Only project administrators manage security levels")
		return
	}
	m.saveSecurityLevel(w, r, p, "")
}

func (m *Module) updateSecurityLevel(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	p, err := m.owning(r, "work_security_levels", id, "administer")
	if err != nil {
		fail(w, err, "Security level")
		return
	}
	m.saveSecurityLevel(w, r, p, id)
}

func (m *Module) saveSecurityLevel(w http.ResponseWriter, r *http.Request, p projectRow, id string) {
	ctx := r.Context()
	var in SecurityLevelInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in, err := m.securityInput(ctx, in)
	if err != nil {
		fail(w, err, "Security level")
		return
	}
	t := tenantOf(ctx)
	raw, _ := json.Marshal(in.Members)
	status, action := 200, "work.security.update"
	// Who the level let in before and lets in now is audited, and said
	// plainly when people let themselves in.
	me := m.viewer(r)
	var before any
	was := []SecurityMember{}
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		// The project's row is locked: one default, and a bounded list.
		if _, err := tx.Exec(ctx, `SELECT 1 FROM work_projects WHERE tenant_id=$1 AND id::text=$2 FOR UPDATE`, t, p.ID); err != nil {
			return err
		}
		if in.Default {
			if _, err := tx.Exec(ctx, `UPDATE work_security_levels SET is_default=false,version=version+1 WHERE tenant_id=$1 AND project_id::text=$2 AND is_default AND id::text<>$3`, t, p.ID, id); err != nil {
				return err
			}
		}
		if id == "" {
			var n int
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM work_security_levels WHERE tenant_id=$1 AND project_id::text=$2`, t, p.ID).Scan(&n); err != nil {
				return err
			}
			if n >= maxSecurityLevels {
				return refuse(409, "A project has at most 50 security levels")
			}
			id, status, action = platform.ID(), 201, "work.security.create"
			if _, err := tx.Exec(ctx, `INSERT INTO work_security_levels(tenant_id,id,project_id,name,description,members,is_default,archived) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`,
				t, id, p.ID, in.Name, in.Description, raw, in.Default, in.Archived); err != nil {
				if isUnique(err) {
					return refuse(409, "The project has a security level with that name")
				}
				return err
			}
		} else {
			var old SecurityLevelInput
			var members []byte
			if err := tx.QueryRow(ctx, `SELECT name,description,members,is_default,archived,version FROM work_security_levels WHERE tenant_id=$1 AND id::text=$2 FOR UPDATE`, t, id).Scan(&old.Name, &old.Description, &members, &old.Default, &old.Archived, &old.Version); err != nil {
				return errNotFound
			}
			_ = json.Unmarshal(members, &was)
			old.Members = was
			before = old
			tag, err := tx.Exec(ctx, `UPDATE work_security_levels SET name=$4,description=$5,members=$6,is_default=$7,archived=$8,version=version+1 WHERE tenant_id=$1 AND id::text=$2 AND version=$3`,
				t, id, in.Version, in.Name, in.Description, raw, in.Default, in.Archived)
			if isUnique(err) {
				return refuse(409, "The project has a security level with that name")
			}
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 {
				return refuse(409, "Someone changed this security level; reload it and try again")
			}
		}
		after := struct {
			SecurityLevelInput
			AddedSelf bool `json:"addedSelf"`
		}{in, me.named(in.Members) && !me.named(was)}
		return platform.AuditTx(ctx, tx, r, action, p.Key+"/"+in.Name, "success", before, after)
	})
	if err != nil {
		fail(w, err, "Security level")
		return
	}
	list, err := m.securityLevels(ctx, m.viewer(r), p.ID)
	if err != nil {
		fail(w, err, "Security level")
		return
	}
	i := slices.IndexFunc(list, func(l SecurityLevel) bool { return l.ID == id })
	if i < 0 {
		fail(w, errNotFound, "Security level")
		return
	}
	platform.JSON(w, status, list[i])
}

// chooseLevel checks a level someone sets on an issue: a current level of
// the project that lets them in, so nobody hides an issue from themselves
// behind a list they cannot see. It answers the level's name.
func (m *Module) chooseLevel(ctx context.Context, v Viewer, p projectRow, can Can, id string) (string, error) {
	if !can["edit"] {
		return "", refuse(403, "You may not set the security level of issues in this project")
	}
	if id == "" {
		return "", nil
	}
	var name string
	if !uuidPattern.MatchString(id) || !v.seesIssue(id, "", "") ||
		m.DB.QueryRow(ctx, `SELECT name FROM work_security_levels WHERE tenant_id=$1 AND id::text=$2 AND project_id::text=$3 AND NOT archived`, tenantOf(ctx), id, p.ID).Scan(&name) != nil {
		return "", refuse(400, "Choose a security level of this project that you belong to")
	}
	return name, nil
}
