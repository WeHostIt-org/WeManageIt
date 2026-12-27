package work

import (
	"fmt"
	"slices"
	"strings"
)

// This file holds WQL's history clauses (WAS and CHANGED) and the
// functions that name a set of issues, people or versions.

// wasFields are the fields whose past values queries find.
var wasFields = []string{"status", "assignee", "reporter", "priority", "resolution", "type", "sprint"}

// wqlQual narrows a history clause: FROM and TO name values, BY a person,
// AFTER and BEFORE a time.
type wqlQual struct {
	word  string
	value wqlValue
}

// past parses what follows WAS or CHANGED.
func (p *parser) past(n *wqlNode, o token) error {
	if n.custom || !slices.Contains(wasFields, n.field) {
		return wqlErr(o.pos, fmt.Sprintf("Only %s have a searchable history", strings.Join(wasFields, ", ")), wasFields...)
	}
	words := []string{"FROM", "TO", "BY", "AFTER", "BEFORE", "DURING"}
	if n.cmp = "changed"; isKw(o, "WAS") {
		n.cmp, words = "was", words[2:]
		if isKw(p.peek(), "NOT") {
			p.next()
			n.cmp = "was not"
		}
		if isKw(p.peek(), "IN") {
			p.next()
			if err := p.list(n); err != nil {
				return err
			}
		} else {
			v, err := p.value()
			if err != nil {
				return err
			}
			n.values = []wqlValue{v}
		}
	}
	for {
		t := p.peek()
		i := slices.IndexFunc(words, func(w string) bool { return isKw(t, w) })
		if i < 0 {
			return nil
		}
		p.next()
		if len(n.quals) >= 6 {
			return wqlErr(t.pos, "A clause has at most six conditions on its history")
		}
		if words[i] != "DURING" {
			v, err := p.value()
			if err != nil {
				return err
			}
			n.quals = append(n.quals, wqlQual{words[i], v})
			continue
		}
		// DURING (a, b) is AFTER a BEFORE b.
		if l := p.next(); l.kind != tLParen {
			return wqlErr(l.pos, "DURING is followed by two dates in brackets")
		}
		a, err := p.value()
		if err != nil {
			return err
		}
		if c := p.next(); c.kind != tComma {
			return wqlErr(c.pos, "DURING takes two dates with a comma between them")
		}
		b, err := p.value()
		if err != nil {
			return err
		}
		if c := p.next(); c.kind != tRParen {
			return wqlErr(c.pos, "Expected ) after the second date")
		}
		n.quals = append(n.quals, wqlQual{"AFTER", a}, wqlQual{"BEFORE", b})
	}
}

// list parses the values of IN. One function that names a set may stand
// without brackets, as in key IN linkedIssues("OPS-1").
func (p *parser) list(n *wqlNode) error {
	if t := p.peek(); t.kind == tWord && p.toks[min(p.i+1, len(p.toks)-1)].kind == tLParen {
		v, err := p.value()
		if err != nil {
			return err
		}
		n.values = []wqlValue{v}
		return nil
	}
	if l := p.next(); l.kind != tLParen {
		return wqlErr(l.pos, "IN is followed by a list in brackets, such as (A, B)")
	}
	for {
		v, err := p.value()
		if err != nil {
			return err
		}
		n.values = append(n.values, v)
		if len(n.values) > maxInList {
			return wqlErr(v.pos, fmt.Sprintf("A list has at most %d values", maxInList))
		}
		c := p.next()
		if c.kind == tRParen {
			return nil
		}
		if c.kind != tComma {
			return wqlErr(c.pos, "Separate values with commas and close the list with )")
		}
	}
}

// pastValue is a value as the history holds it: the name of a status,
// type, sprint or person, the ID of a priority or resolution.
func (c *compiler) pastValue(field string, v wqlValue) (string, error) {
	if v.empty {
		return "''", nil
	}
	switch field {
	case "assignee", "reporter":
		if v.fn == "currentuser" {
			return "(SELECT u.username FROM users u WHERE u.id::text=" + c.arg(c.s.userID) + ")", nil
		}
	case "priority", "resolution":
		if v.fn == "" {
			id, err := c.choice(field, v)
			if err != nil {
				return "", err
			}
			return c.arg(id) + "::text", nil
		}
	}
	if v.fn != "" {
		return "", wqlErr(v.pos, fmt.Sprintf("%s() does not apply to the history of %s", v.fn, field))
	}
	return c.arg(v.text) + "::text", nil
}

// past compiles WAS and CHANGED over the issue's history. WAS looks at
// every value the field held and when; the first is the value the first
// change replaced, or the one it still has.
func (c *compiler) past(n *wqlNode) (string, error) {
	field := c.arg(n.field)
	now := map[string]string{
		"status": "s.name", "assignee": "i.assignee_name", "reporter": "i.reporter_name", "priority": "i.priority", "resolution": "i.resolution",
		"type":   "(SELECT t.name FROM work_issue_types t WHERE t.tenant_id=$1 AND t.id=i.type_id)",
		"sprint": "COALESCE((SELECT x.name FROM work_sprints x WHERE x.tenant_id=$1 AND x.id=i.sprint_id),'')",
	}[n.field]
	var conds []string
	for _, q := range n.quals {
		switch q.word {
		case "FROM", "TO":
			v, err := c.pastValue(n.field, q.value)
			if err != nil {
				return "", err
			}
			conds = append(conds, "lower(h."+map[string]string{"FROM": "from_value", "TO": "to_value"}[q.word]+")=lower("+v+")")
		case "BY":
			u, err := c.user(q.value)
			if err != nil {
				return "", err
			}
			conds = append(conds, "h.actor_id="+u)
		case "AFTER", "BEFORE":
			t, err := c.date(q.value)
			if err != nil {
				return "", err
			}
			a := c.arg(t)
			switch {
			case n.cmp == "changed" && q.word == "AFTER":
				conds = append(conds, "h.at>="+a)
			case n.cmp == "changed":
				conds = append(conds, "h.at<="+a)
			case q.word == "AFTER":
				// Held at some time after it, whenever it was set.
				conds = append(conds, "(h.until IS NULL OR h.until>"+a+")")
			default:
				conds = append(conds, "h.at<="+a)
			}
		}
	}
	and := ""
	for _, x := range conds {
		and += " AND " + x
	}
	rows := "FROM work_history h WHERE h.tenant_id=$1 AND h.issue_id=i.id AND h.field=" + field
	if n.cmp == "changed" {
		return "EXISTS(SELECT 1 " + rows + " AND h.from_value<>h.to_value" + and + ")", nil
	}
	var values []string
	for _, v := range n.values {
		x, err := c.pastValue(n.field, v)
		if err != nil {
			return "", err
		}
		values = append(values, "lower("+x+")")
	}
	cond := "EXISTS(SELECT 1 FROM (SELECT h.to_value AS val,h.actor_id,h.at,lead(h.at) OVER (ORDER BY h.at,h.id) AS until " + rows +
		" UNION ALL SELECT COALESCE((SELECT h.from_value " + rows + " ORDER BY h.at,h.id LIMIT 1)," + now + "),i.reporter_id,i.created_at,(SELECT min(h.at) " + rows + ")) h" +
		" WHERE lower(h.val) IN (" + strings.Join(values, ",") + ")" + and + ")"
	if n.cmp == "was not" {
		return "NOT " + cond, nil
	}
	return cond, nil
}

// choice reads a priority or resolution by ID or name.
func (c *compiler) choice(field string, v wqlValue) (string, error) {
	if c.choices == nil {
		all := Choices{Priorities: builtIn(Priorities), Resolutions: builtIn(Resolutions)}
		if c.m != nil && c.m.DB != nil {
			var err error
			if all, err = c.m.choices(c.ctx); err != nil {
				return "", err
			}
		}
		c.choices = &all
	}
	list := c.choices.Priorities
	if field == "resolution" {
		list = c.choices.Resolutions
	}
	val := strings.ToLower(strings.ReplaceAll(v.text, " ", "_"))
	val = strings.ReplaceAll(val, "won't", "wont")
	names := []string{}
	for _, x := range list {
		if x.ID == val || strings.EqualFold(x.Name, v.text) {
			return x.ID, nil
		}
		names = append(names, quoteWQL(x.Name))
	}
	return "", wqlErr(v.pos, fmt.Sprintf("%s is one of %s", field, strings.Join(names, ", ")), closest(v.text, names)...)
}

// people compiles the test of a column that holds a person's ID: one
// person, or the members of a team or group.
func (c *compiler) people(col string, v wqlValue) (string, error) {
	if v.fn != "membersof" {
		u, err := c.user(v)
		if err != nil {
			return "", err
		}
		return col + "=" + u, nil
	}
	if v.text == "" {
		return "", wqlErr(v.pos, `membersOf() names a team or a group, such as membersOf("Operations")`)
	}
	// Teams are Work's own, seen by everyone who uses it. A group's members
	// are known to those in it and to administrators.
	name := c.arg(v.text)
	return col + " IN (SELECT tm.user_id FROM work_team_members tm JOIN work_teams t ON t.id=tm.team_id AND t.tenant_id=tm.tenant_id WHERE tm.tenant_id=$1 AND NOT t.archived AND lower(t.name)=lower(" + name + ")" +
		" UNION ALL SELECT gm.user_id::text FROM iam_group_members gm JOIN iam_groups g ON g.id=gm.group_id AND g.tenant_id=gm.tenant_id WHERE gm.tenant_id=$1 AND lower(g.name)=lower(" + name + ") AND (" +
		c.arg(c.s.all) + "::boolean OR g.id::text=ANY(" + c.arg(c.s.groups) + "::text[])))", nil
}

// issueSet compiles the functions that name a set of issues, for key.
func (c *compiler) issueSet(v wqlValue) (string, error) {
	me := func() string { return c.arg(c.s.userID) }
	switch v.fn {
	case "linkedissues":
		if v.text == "" {
			return "", wqlErr(v.pos, `linkedIssues() names an issue, such as linkedIssues("OPS-1") or linkedIssues("OPS-1", "blocks")`)
		}
		// The issue named must be one the person may see.
		base := "SELECT x.id FROM work_issues x WHERE x.tenant_id=$1 AND x.project_id=ANY($2::uuid[]) AND x.deleted_at IS NULL AND x.key=upper(" + c.arg(v.text) + ") AND " + c.s.sees("x")
		out, in := "", ""
		if len(v.rest) > 0 {
			label := c.arg(v.rest[0])
			out, in = " AND lower(t.outward)=lower("+label+")", " AND lower(t.inward)=lower("+label+")"
		}
		links := " FROM work_links l JOIN work_link_types t ON t.id=l.type_id AND t.tenant_id=l.tenant_id WHERE l.tenant_id=$1 AND l."
		return "i.id IN (SELECT l.target_id" + links + "source_id IN (" + base + ")" + out + " UNION ALL SELECT l.source_id" + links + "target_id IN (" + base + ")" + in + ")", nil
	case "watchedissues":
		return "i.id IN (SELECT wt.issue_id FROM work_watchers wt WHERE wt.tenant_id=$1 AND wt.user_id=" + me() + ")", nil
	case "votedissues":
		return "i.id IN (SELECT vt.issue_id FROM work_votes vt WHERE vt.tenant_id=$1 AND vt.user_id=" + me() + ")", nil
	case "pendingapprovals":
		return "i.id IN (SELECT pt.issue_id FROM work_pending_transitions pt WHERE pt.tenant_id=$1 AND pt.state='waiting')", nil
	case "myapprovals":
		return "i.id IN (SELECT pt.issue_id FROM work_pending_transitions pt WHERE pt.tenant_id=$1 AND pt.state='waiting' AND pt.requested_by<>" + me() +
			" AND (cardinality(pt.approver_groups)=0 OR pt.approver_groups && " + c.arg(c.s.groups) + "::text[]))", nil
	}
	return c.moreIssues(v)
}

var issueFunctions = []string{"linkedIssues()", "watchedIssues()", "votedIssues()", "pendingApprovals()", "myApprovals()", "updatedBy()", "childIssuesOf()", "issueHistory()"}

// leader is the person whose projects or components a function names: the
// one asking unless it names someone.
func (c *compiler) leader(v wqlValue) (string, error) {
	if v.text == "" {
		return c.arg(c.s.userID), nil
	}
	return c.user(wqlValue{text: v.text, pos: v.pos})
}

// versionSet compiles the functions that name versions, of the issue's own
// project unless one names another.
func (c *compiler) versionSet(col string, v wqlValue) (string, error) {
	if v.fn == "latestreleasedversion" || v.fn == "earliestunreleasedversion" {
		return c.oneVersion(col, v), nil
	}
	released := map[string]string{"releasedversions": "x.released", "unreleasedversions": "NOT x.released"}[v.fn]
	if released == "" {
		return "", wqlErr(v.pos, "A version is named, or releasedVersions() or unreleasedVersions()", "releasedVersions()", "unreleasedVersions()")
	}
	return col + " && ARRAY(SELECT x.id FROM work_versions x WHERE x.tenant_id=$1 AND x.project_id=i.project_id AND NOT x.archived AND " + released + ")", nil
}
