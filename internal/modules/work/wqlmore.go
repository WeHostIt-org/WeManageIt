package work

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
)

// This file holds WQL's fields beyond an issue's own row (comments, files,
// time, people, goals and saved filters), the names other trackers give
// fields, and the functions that go with them.

// maxFilterDepth is how deep saved filters may name one another.
const maxFilterDepth = 5

// spokenNames are fields as other trackers name them in quotes, lower case
// and without spaces. A custom field of the same name comes first.
var spokenNames = map[string]string{
	"epiclink": "epic", "parentlink": "parent", "storypointestimate": "storyPoints", "linkedissue": "key",
	"requesttype": "requestType", "customerrequesttype": "requestType", "organizations": "organisation", "timetracking": "timeSpent",
}

// spoken is the built-in field a quoted name means, or nothing.
func spoken(name string) string {
	s := strings.ToLower(strings.ReplaceAll(name, " ", ""))
	if f, ok := spokenNames[s]; ok {
		return f
	}
	if f := canonicalField(s); wqlFields[f].kind != "" {
		return f
	}
	return ""
}

// functionArgs are how many arguments functions take, where it is not one.
var functionArgs = map[string]int{"linkedissues": 2, "updatedby": 3}

// slaFunctions are the states of a service level goal.
var slaFunctions = map[string]string{
	"breached": "x.breached_at IS NOT NULL", "everbreached": "x.breached_at IS NOT NULL",
	"running":   "x.stopped_at IS NULL AND x.running_since IS NOT NULL",
	"paused":    "x.stopped_at IS NULL AND x.running_since IS NULL",
	"completed": "x.stopped_at IS NOT NULL",
	"atrisk":    "x.warned_at IS NOT NULL AND x.breached_at IS NULL AND x.stopped_at IS NULL",
}

var slaFunctionNames = []string{"breached()", "atRisk()", "running()", "paused()", "completed()"}

// sla compiles a clause on the goal of a name, or on any goal: the states
// it may be in or, for any, the goal's name.
func (c *compiler) sla(n *wqlNode, name string) (string, error) {
	timer := func(cond string) string {
		if name != "" {
			cond = "lower(o.name)=lower(" + c.arg(name) + ") AND " + cond
		}
		return "EXISTS(SELECT 1 FROM work_sla_timers x JOIN work_slas o ON o.id=x.sla_id AND o.tenant_id=x.tenant_id WHERE x.tenant_id=$1 AND x.issue_id=i.id AND " + cond + ")"
	}
	return c.set(n, func(v wqlValue) (string, error) {
		if state, ok := slaFunctions[v.fn]; ok {
			return timer(state), nil
		}
		if v.fn != "" || name != "" {
			return "", wqlErr(v.pos, "A goal is "+strings.Join(slaFunctionNames, ", "), slaFunctionNames...)
		}
		return timer("lower(o.name)=lower(" + c.arg(v.text) + ")"), nil
	}, "NOT "+timer("true"))
}

// hasSLA says whether a project of the scope has a goal of this name.
func (c *compiler) hasSLA(name string) bool {
	var ok bool
	_ = c.m.DB.QueryRow(c.ctx, `SELECT EXISTS(SELECT 1 FROM work_slas WHERE tenant_id=$1 AND project_id=ANY($2::uuid[]) AND lower(name)=lower($3))`, c.s.tenant, c.s.projects, name).Scan(&ok)
	return ok
}

// heard is the condition on a comment c of issue i that the person may read
// it, as hears decides for one issue.
func (c *compiler) heard() string {
	me := c.arg(c.s.userID)
	return "(" + c.arg(c.s.all) + "::boolean OR c.limit_kind='' OR c.author_id=" + me +
		" OR (c.limit_kind='permission' AND ((c.limit_id='edit' AND i.project_id=ANY(" + c.arg(c.s.edit) + "::uuid[])) OR (c.limit_id='administer' AND i.project_id=ANY(" + c.arg(c.s.admin) + "::uuid[]))))" +
		" OR (c.limit_kind='group' AND c.limit_id=ANY(" + c.arg(c.s.groups) + "::text[]))" +
		" OR i.project_id IN (SELECT lp.id FROM work_projects lp WHERE lp.tenant_id=$1 AND lp.lead_id<>'' AND lp.lead_id=" + me + "))"
}

// durationPat is a length of time such as 2h, 1d 4h or 90 (minutes).
var durationPat = regexp.MustCompile(`^(\d{1,6}(?:\.\d{1,2})?)([mhdw]?)$`)

// wqlMinutes reads a length of time as Work counts it: a day has eight
// hours and a week five days.
func wqlMinutes(v wqlValue) (int, error) {
	total := 0.0
	parts := strings.Fields(strings.ToLower(v.text))
	for _, p := range parts {
		m := durationPat.FindStringSubmatch(p)
		if m == nil {
			parts = nil
			break
		}
		x, _ := strconv.ParseFloat(m[1], 64)
		total += x * map[string]float64{"": 1, "m": 1, "h": 60, "d": 480, "w": 2400}[m[2]]
	}
	if len(parts) == 0 || v.fn != "" || total > 1e9 {
		return 0, wqlErr(v.pos, "Time is such as 90m, 2h or \"1d 4h\"", "2h", "1d")
	}
	return int(total), nil
}

// contains compiles ~ and !~ over a condition with one %s for the words.
func (c *compiler) contains(n *wqlNode, cond string) (string, error) {
	if n.cmp != "~" && n.cmp != "!~" {
		return "", wqlErr(n.pos, n.field+" takes ~ or !~ (contains)", "~", "!~")
	}
	v := n.values[0]
	if v.fn != "" || v.empty {
		return "", wqlErr(v.pos, "~ takes words in quotes")
	}
	out := fmt.Sprintf(cond, c.arg("%"+likeEscape(Cut(v.text, 200))+"%"))
	if n.cmp == "!~" {
		return "NOT " + out, nil
	}
	return out, nil
}

// count compiles a comparison with a whole number.
func (c *compiler) count(n *wqlNode, col, says string) (string, error) {
	return c.compare(n, col, func(v wqlValue) (string, error) {
		x, err := strconv.Atoi(v.text)
		if err != nil || v.fn != "" || x < 0 || x > 1e9 {
			return "", wqlErr(v.pos, says+" are a whole number")
		}
		return c.arg(x) + "::bigint", nil
	})
}

// counts says whether a clause on a set of people counts them instead.
func counts(n *wqlNode) bool {
	if strings.ContainsAny(n.cmp, "<>") {
		return true
	}
	return len(n.values) > 0 && !slices.ContainsFunc(n.values, func(v wqlValue) bool {
		_, err := strconv.Atoi(v.text)
		return err != nil || v.fn != "" || v.quoted
	})
}

// related compiles the fields that are kept beside an issue. ok is false
// for a field that is not one of them.
func (c *compiler) related(n *wqlNode) (cond string, ok bool, err error) {
	named := func(cond string) func(v wqlValue) (string, error) {
		return func(v wqlValue) (string, error) {
			if v.fn != "" {
				return "", wqlErr(v.pos, fmt.Sprintf("%s() does not apply to %s", v.fn, n.field))
			}
			return fmt.Sprintf(cond, c.arg(v.text)), nil
		}
	}
	// people are the rows of a table that name a person, one each.
	people := func(from, col string) (string, error) {
		if counts(n) {
			return c.count(n, "(SELECT count(*) FROM "+from+")", titleish(n.field)+"s")
		}
		return c.set(n, func(v wqlValue) (string, error) {
			u, err := c.people(col, v)
			return "EXISTS(SELECT 1 FROM " + from + " AND " + u + ")", err
		}, "NOT EXISTS(SELECT 1 FROM "+from+")")
	}
	logs := "work_worklogs wl WHERE wl.tenant_id=$1 AND wl.issue_id=i.id AND wl.deleted_at IS NULL"
	switch n.field {
	case "watcher":
		cond, err = people("work_watchers wt WHERE wt.tenant_id=$1 AND wt.issue_id=i.id", "wt.user_id")
	case "voter":
		cond, err = people("work_votes vt WHERE vt.tenant_id=$1 AND vt.issue_id=i.id", "vt.user_id")
	case "votes":
		cond, err = c.count(n, "i.votes", "Votes")
	case "hierarchyLevel":
		cond, err = c.compare(n, "(SELECT ty.level FROM work_issue_types ty WHERE ty.tenant_id=$1 AND ty.id=i.type_id)", func(v wqlValue) (string, error) {
			x, err := strconv.Atoi(v.text)
			if err != nil || v.fn != "" || x < -1 || x > 100 {
				return "", wqlErr(v.pos, "A level is -1 for sub-tasks, 0 for issues, 1 for epics and more above them", "-1", "0", "1")
			}
			return c.arg(x) + "::int", nil
		})
	case "creator":
		cond, err = c.set(n, func(v wqlValue) (string, error) {
			u, err := c.people("h.actor_id", v)
			return "EXISTS(SELECT 1 FROM work_history h WHERE h.tenant_id=$1 AND h.issue_id=i.id AND h.field='created' AND " + u + ")", err
		}, "NOT EXISTS(SELECT 1 FROM work_history h WHERE h.tenant_id=$1 AND h.issue_id=i.id AND h.field='created' AND h.actor_id<>'')")
	case "comment":
		cond, err = c.contains(n, "EXISTS(SELECT 1 FROM work_comments c WHERE c.tenant_id=$1 AND c.issue_id=i.id AND c.deleted_at IS NULL AND c.body ILIKE %s AND "+c.heard()+")")
	case "attachments":
		// Files on comments with fewer readers are not told of.
		files := "EXISTS(SELECT 1 FROM work_attachments a WHERE a.tenant_id=$1 AND a.issue_id=i.id AND a.deleted_at IS NULL AND NOT a.draft AND NOT EXISTS(SELECT 1 FROM work_comments c WHERE c.tenant_id=$1 AND c.id=a.comment_id AND c.limit_kind<>'')"
		switch n.cmp {
		case "is":
			cond = "NOT " + files + ")"
		case "is not":
			cond = files + ")"
		case "~", "!~":
			cond, err = c.contains(n, files+" AND a.name ILIKE %s)")
		default:
			err = wqlErr(n.pos, "attachments takes IS EMPTY, IS NOT EMPTY or ~ with part of a file's name", "IS NOT EMPTY", "~")
		}
	case "timeSpent", "originalEstimate", "remainingEstimate":
		col := map[string]string{"timeSpent": "NULLIF(i.time_spent,0)", "originalEstimate": "i.original_estimate", "remainingEstimate": "i.remaining_estimate"}[n.field]
		cond, err = c.compare(n, col, func(v wqlValue) (string, error) {
			x, err := wqlMinutes(v)
			return c.arg(x) + "::int", err
		})
	case "workRatio":
		cond, err = c.count(n, "(i.time_spent::bigint*100/NULLIF(i.original_estimate,0))", "Percentages")
	case "worklogAuthor":
		cond, err = c.set(n, func(v wqlValue) (string, error) {
			u, err := c.people("wl.user_id", v)
			return "EXISTS(SELECT 1 FROM " + logs + " AND " + u + ")", err
		}, "NOT EXISTS(SELECT 1 FROM "+logs+")")
	case "worklogDate":
		if n.cmp == "is" || n.cmp == "is not" {
			cond = map[string]string{"is": "NOT ", "is not": ""}[n.cmp] + "EXISTS(SELECT 1 FROM " + logs + ")"
			break
		}
		var day string
		if day, err = c.compare(n, "(wl.started_at AT TIME ZONE 'UTC')::date", func(v wqlValue) (string, error) {
			t, err := c.date(v)
			return c.arg(t.Format(dateLayout)) + "::date", err
		}); err == nil {
			cond = "EXISTS(SELECT 1 FROM " + logs + " AND " + day + ")"
		}
	case "worklogComment":
		cond, err = c.contains(n, "EXISTS(SELECT 1 FROM "+logs+" AND wl.note ILIKE %s)")
	case "affectedVersion":
		one := named("i.affected_version_ids && ARRAY(SELECT x.id FROM work_versions x WHERE x.tenant_id=$1 AND x.project_id=i.project_id AND lower(x.name)=lower(%s))")
		cond, err = c.set(n, func(v wqlValue) (string, error) {
			if v.fn != "" {
				return c.versionSet("i.affected_version_ids", v)
			}
			return one(v)
		}, "cardinality(i.affected_version_ids)=0")
	case "level":
		cond, err = c.set(n, named("i.security_id IN (SELECT x.id FROM work_security_levels x WHERE x.tenant_id=$1 AND lower(x.name)=lower(%s))"), "i.security_id IS NULL")
	case "issueLinkType":
		// Both ends of a link name its type or their own side of it.
		cond, err = c.set(n, named("EXISTS(SELECT 1 FROM work_links l JOIN work_link_types lt ON lt.id=l.type_id AND lt.tenant_id=l.tenant_id WHERE l.tenant_id=$1 AND ((l.source_id=i.id AND lower(%[1]s) IN (lower(lt.name),lower(lt.outward))) OR (l.target_id=i.id AND lower(%[1]s) IN (lower(lt.name),lower(lt.inward)))))"),
			"NOT EXISTS(SELECT 1 FROM work_links l WHERE l.tenant_id=$1 AND (l.source_id=i.id OR l.target_id=i.id))")
	case "lastViewed":
		cond, err = c.compare(n, "(SELECT rc.viewed_at FROM work_recent rc WHERE rc.tenant_id=$1 AND rc.issue_id=i.id AND rc.user_id="+c.arg(c.s.userID)+")", func(v wqlValue) (string, error) {
			t, err := c.date(v)
			return c.arg(t), err
		})
	case "requestType":
		cond, err = c.set(n, named("i.request_type_id IN (SELECT x.id FROM work_request_types x WHERE x.tenant_id=$1 AND lower(x.name)=lower(%s))"), "i.request_type_id IS NULL")
	case "form":
		cond, err = c.set(n, named("i.form_id IN (SELECT x.id FROM work_forms x WHERE x.tenant_id=$1 AND lower(x.name)=lower(%s))"), "i.form_id IS NULL")
	case "organisation":
		cond, err = c.set(n, named("i.org_id IN (SELECT x.id FROM work_orgs x WHERE x.tenant_id=$1 AND lower(x.name)=lower(%s))"), "i.org_id IS NULL")
	case "sla":
		cond, err = c.sla(n, "")
	default:
		return "", false, nil
	}
	return cond, true, err
}

// moreIssues compiles the functions of moreIssueFunctions that name a set
// of issues, for key.
func (c *compiler) moreIssues(v wqlValue) (string, error) {
	switch v.fn {
	case "issuehistory":
		return "i.id IN (SELECT rc.issue_id FROM work_recent rc WHERE rc.tenant_id=$1 AND rc.user_id=" + c.arg(c.s.userID) + ")", nil
	case "updatedby":
		if v.text == "" {
			return "", wqlErr(v.pos, `updatedBy() names a person, and may take dates, such as updatedBy(ada, -14d)`)
		}
		u, err := c.user(wqlValue{text: v.text, pos: v.pos})
		if err != nil {
			return "", err
		}
		when := ""
		for i, x := range v.rest {
			t, err := c.date(wqlValue{text: x, pos: v.pos})
			if err != nil {
				return "", err
			}
			when += " AND h.at" + []string{">=", "<="}[i] + c.arg(t)
		}
		return "i.id IN (SELECT h.issue_id FROM work_history h WHERE h.tenant_id=$1 AND h.actor_id=" + u + when + ")", nil
	case "childissuesof":
		if v.text == "" {
			return "", wqlErr(v.pos, `childIssuesOf() names an issue, such as childIssuesOf("OPS-1")`)
		}
		return "i.id IN (WITH RECURSIVE tree(id,n) AS (SELECT x.id,0 FROM work_issues x WHERE x.tenant_id=$1 AND x.project_id=ANY($2::uuid[]) AND x.deleted_at IS NULL AND x.key=upper(" + c.arg(v.text) + ") AND " + c.s.sees("x") +
			" UNION SELECT k.id,tree.n+1 FROM work_issues k JOIN tree ON k.parent_id=tree.id WHERE k.tenant_id=$1 AND tree.n<10) SELECT id FROM tree WHERE n>0)", nil
	}
	return "", wqlErr(v.pos, "An issue is its key, or "+strings.Join(issueFunctions, ", "), issueFunctions...)
}

// oneVersion compiles latestReleasedVersion() and
// earliestUnreleasedVersion(), of the project named or the issue's own.
func (c *compiler) oneVersion(col string, v wqlValue) string {
	cond, order := "x.released", "DESC"
	if v.fn == "earliestunreleasedversion" {
		cond, order = "NOT x.released", "ASC"
	}
	project := "x.project_id=i.project_id"
	if v.text != "" {
		project = "x.project_id IN (SELECT p.id FROM work_projects p WHERE p.tenant_id=$1 AND p.id=ANY($2::uuid[]) AND (p.key=upper(" + c.arg(v.text) + ") OR lower(p.name)=lower(" + c.arg(v.text) + ")))"
	}
	return "(SELECT x.id FROM work_versions x WHERE x.tenant_id=$1 AND " + project + " AND NOT x.archived AND " + cond + " ORDER BY x.release_date " + order + " NULLS LAST,x.created_at " + order + " LIMIT 1)=ANY(" + col + ")"
}

// expand puts the queries of saved filters in place of the clauses that
// name them. A filter must be the person's or shared with them.
func (m *Module) expand(c *compiler, n *wqlNode, clauses *int, depth int) (*wqlNode, error) {
	if n == nil {
		return nil, nil
	}
	if n.op != "clause" {
		out := &wqlNode{op: n.op}
		for _, k := range n.kids {
			x, err := m.expand(c, k, clauses, depth)
			if err != nil {
				return nil, err
			}
			out.kids = append(out.kids, x)
		}
		return out, nil
	}
	if n.custom || n.field != "filter" {
		return n, nil
	}
	if err := cmpOK(n, "=", "!=", "in", "not in"); err != nil {
		return nil, err
	}
	if depth >= maxFilterDepth {
		return nil, wqlErr(n.pos, "The saved filters name one another too deeply")
	}
	var all *wqlNode
	for _, v := range n.values {
		var id, name, wql string
		if v.fn != "" || v.empty {
			return nil, wqlErr(v.pos, "A filter is named, such as filter = \"My Bugs\"")
		}
		// One's own filter of a name comes before those of others.
		err := m.DB.QueryRow(c.ctx, `SELECT f.id::text,f.name,f.wql FROM work_filters f WHERE f.tenant_id=$1 AND `+visibleSQL("f")+` AND (lower(f.name)=lower($4) OR f.id::text=lower($4))
 ORDER BY f.owner_id=$2 DESC,f.created_at LIMIT 1`, c.s.tenant, c.s.userID, c.s.groups, v.text).Scan(&id, &name, &wql)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, wqlErr(v.pos, fmt.Sprintf("There is no saved filter %q", v.text))
		}
		if err != nil {
			return nil, err
		}
		inner := func(err error) error {
			var we *WQLError
			if errors.As(err, &we) && !strings.HasPrefix(we.Message, "The saved filter") {
				return wqlErr(v.pos, fmt.Sprintf("The saved filter %q does not work: %s", name, we.Message))
			}
			return err
		}
		q, err := ParseWQL(wql)
		if err != nil {
			return nil, inner(err)
		}
		if *clauses += q.clauses; *clauses > maxClauses {
			return nil, wqlErr(v.pos, fmt.Sprintf("With its saved filters, a query has at most %d clauses", maxClauses))
		}
		k := &wqlNode{op: "all"}
		if q.where != nil {
			if k, err = m.expand(c, q.where, clauses, depth+1); err == nil {
				// Compiled once here, so what is wrong names the filter.
				_, err = c.node(k)
			}
			if err != nil {
				return nil, inner(err)
			}
		}
		if all == nil {
			all = k
		} else {
			all = &wqlNode{op: "or", kids: []*wqlNode{all, k}}
		}
	}
	if n.cmp == "!=" || n.cmp == "not in" {
		all = &wqlNode{op: "not", kids: []*wqlNode{all}}
	}
	return all, nil
}
