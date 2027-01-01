package work

// WQL, the Work query language (docs/WORK.md#wql): clauses such as
// status = "In Progress" AND assignee = currentUser() ORDER BY updated DESC,
// parsed into a tree and compiled to SQL with every value a parameter. The
// caller's browsable projects are part of every compiled query, so issues
// they may not browse are never read.

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// Limits of a query.
const (
	maxWQL       = 2000
	maxClauses   = 50
	maxInList    = 100
	maxValues    = 500
	maxAssetsOf  = 3
	maxDepth     = 20
	maxOrderKeys = 3
)

// WQLError is a query that does not parse or compile: where it went wrong
// (a byte offset) and what may have been meant.
type WQLError struct {
	Message     string   `json:"message"`
	Pos         int      `json:"pos"`
	Suggestions []string `json:"suggestions"`
}

func (e *WQLError) Error() string { return e.Message }

func wqlErr(pos int, msg string, sugg ...string) *WQLError {
	if sugg == nil {
		sugg = []string{}
	}
	return &WQLError{Message: msg, Pos: pos, Suggestions: sugg}
}

// Tokens.

type tokKind int

const (
	tEOF tokKind = iota
	tWord
	tString
	tOp
	tLParen
	tRParen
	tComma
	tField // cf[Name]
)

type token struct {
	kind tokKind
	text string
	pos  int
	end  int
}

func lex(s string) ([]token, error) {
	var out []token
	i := 0
	for i < len(s) {
		c := s[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			i++
		case c == '(':
			out = append(out, token{tLParen, "(", i, i + 1})
			i++
		case c == ')':
			out = append(out, token{tRParen, ")", i, i + 1})
			i++
		case c == ',':
			out = append(out, token{tComma, ",", i, i + 1})
			i++
		case c == '"' || c == '\'':
			start := i
			var b strings.Builder
			i++
			closed := false
			for i < len(s) {
				if s[i] == '\\' && i+1 < len(s) {
					b.WriteByte(s[i+1])
					i += 2
					continue
				}
				if s[i] == c {
					closed = true
					i++
					break
				}
				b.WriteByte(s[i])
				i++
			}
			if !closed {
				return nil, wqlErr(start, "A quoted value is not closed")
			}
			out = append(out, token{tString, b.String(), start, i})
		case c == '=' || c == '~':
			out = append(out, token{tOp, string(c), i, i + 1})
			i++
		case (c == '&' || c == '|') && i+1 < len(s) && s[i+1] == c:
			out = append(out, token{tWord, map[byte]string{'&': "AND", '|': "OR"}[c], i, i + 2})
			i += 2
		case c == '!' || c == '<' || c == '>':
			if i+1 < len(s) && (s[i+1] == '=' || (c == '!' && s[i+1] == '~')) {
				out = append(out, token{tOp, s[i : i+2], i, i + 2})
				i += 2
			} else if c == '!' {
				// Alone it is NOT, as && and || are AND and OR.
				out = append(out, token{tWord, "NOT", i, i + 1})
				i++
			} else {
				out = append(out, token{tOp, string(c), i, i + 1})
				i++
			}
		default:
			start := i
			if strings.HasPrefix(strings.ToLower(s[i:]), "cf[") {
				end := strings.IndexByte(s[i:], ']')
				if end < 0 {
					return nil, wqlErr(i, "cf[ is not closed with ]")
				}
				name := strings.Trim(strings.TrimSpace(s[i+3:i+end]), `"'`)
				out = append(out, token{tField, name, start, i + end + 1})
				i += end + 1
				continue
			}
			for i < len(s) && wordByte(s[i]) {
				i++
			}
			if i == start {
				return nil, wqlErr(i, fmt.Sprintf("%q is not allowed here", string(c)))
			}
			out = append(out, token{tWord, s[start:i], start, i})
		}
	}
	out = append(out, token{tEOF, "", len(s), len(s)})
	return out, nil
}

func wordByte(c byte) bool {
	return c >= 0x80 || c == '_' || c == '.' || c == '-' || c == '+' || c == ':' || c == '@' || c == '/' ||
		(c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

// The tree.

type wqlNode struct {
	op       string // and, or, not, clause
	kids     []*wqlNode
	field    string
	custom   bool // a custom field by name
	cmp      string
	values   []wqlValue
	pos      int
	fieldEnd int
	quals    []wqlQual // what narrows WAS or CHANGED
}

type wqlValue struct {
	text   string
	quoted bool
	fn     string   // a function's name; text is its argument
	rest   []string // a function's arguments after the first
	empty  bool
	pos    int
}

type wqlOrder struct {
	field string
	desc  bool
}

// WQLQuery is a parsed query.
type WQLQuery struct {
	where   *wqlNode
	order   []wqlOrder
	clauses int
}

var keywords = []string{"AND", "OR", "NOT", "IN", "IS", "EMPTY", "NULL", "ORDER", "BY", "ASC", "DESC", "WAS", "CHANGED"}

func isKw(t token, kw string) bool { return t.kind == tWord && strings.EqualFold(t.text, kw) }

type parser struct {
	toks    []token
	i       int
	clauses int
	values  int
}

func (p *parser) peek() token { return p.toks[p.i] }
func (p *parser) next() token { t := p.toks[p.i]; p.i++; return t }

// ParseWQL parses a query; an empty query matches every issue.
func ParseWQL(s string) (*WQLQuery, error) {
	if len(s) > maxWQL {
		return nil, wqlErr(maxWQL, fmt.Sprintf("A query is at most %d characters", maxWQL))
	}
	toks, err := lex(s)
	if err != nil {
		return nil, err
	}
	p := &parser{toks: toks}
	q := &WQLQuery{}
	if !isKw(p.peek(), "ORDER") && p.peek().kind != tEOF {
		if q.where, err = p.or(0); err != nil {
			return nil, err
		}
	}
	if isKw(p.peek(), "ORDER") {
		p.next()
		if !isKw(p.peek(), "BY") {
			return nil, wqlErr(p.peek().pos, "ORDER is followed by BY")
		}
		p.next()
		for {
			t := p.next()
			if t.kind != tWord && t.kind != tString {
				return nil, wqlErr(t.pos, "ORDER BY needs a field", orderFields...)
			}
			f := canonicalField(t.text)
			if !slices.Contains(orderFields, f) {
				return nil, wqlErr(t.pos, fmt.Sprintf("Issues cannot be sorted by %q", t.text), closest(t.text, orderFields)...)
			}
			o := wqlOrder{field: f}
			if isKw(p.peek(), "DESC") {
				o.desc = true
				p.next()
			} else if isKw(p.peek(), "ASC") {
				p.next()
			}
			q.order = append(q.order, o)
			if len(q.order) > maxOrderKeys {
				return nil, wqlErr(t.pos, fmt.Sprintf("Sort by at most %d fields", maxOrderKeys))
			}
			if p.peek().kind != tComma {
				break
			}
			p.next()
		}
	}
	if t := p.peek(); t.kind != tEOF {
		return nil, wqlErr(t.pos, fmt.Sprintf("Expected AND, OR or ORDER BY before %q", t.text), "AND", "OR", "ORDER BY")
	}
	q.clauses = p.clauses
	return q, nil
}

func (p *parser) or(depth int) (*wqlNode, error) {
	left, err := p.and(depth)
	if err != nil {
		return nil, err
	}
	for isKw(p.peek(), "OR") {
		p.next()
		right, err := p.and(depth)
		if err != nil {
			return nil, err
		}
		left = &wqlNode{op: "or", kids: []*wqlNode{left, right}}
	}
	return left, nil
}

func (p *parser) and(depth int) (*wqlNode, error) {
	left, err := p.unary(depth)
	if err != nil {
		return nil, err
	}
	for isKw(p.peek(), "AND") {
		p.next()
		right, err := p.unary(depth)
		if err != nil {
			return nil, err
		}
		left = &wqlNode{op: "and", kids: []*wqlNode{left, right}}
	}
	return left, nil
}

func (p *parser) unary(depth int) (*wqlNode, error) {
	if depth > maxDepth {
		return nil, wqlErr(p.peek().pos, "The query nests too deeply")
	}
	t := p.peek()
	if isKw(t, "NOT") {
		p.next()
		kid, err := p.unary(depth + 1)
		if err != nil {
			return nil, err
		}
		return &wqlNode{op: "not", kids: []*wqlNode{kid}}, nil
	}
	if t.kind == tLParen {
		p.next()
		n, err := p.or(depth + 1)
		if err != nil {
			return nil, err
		}
		if c := p.next(); c.kind != tRParen {
			return nil, wqlErr(c.pos, "Expected )")
		}
		return n, nil
	}
	return p.clause()
}

func (p *parser) clause() (*wqlNode, error) {
	t := p.next()
	n := &wqlNode{op: "clause", pos: t.pos, fieldEnd: t.end}
	switch t.kind {
	case tField, tString:
		n.field, n.custom = t.text, true
	case tWord:
		if slices.ContainsFunc(keywords, func(k string) bool { return strings.EqualFold(k, t.text) }) {
			return nil, wqlErr(t.pos, fmt.Sprintf("Expected a field, not %s", strings.ToUpper(t.text)), fieldNames()...)
		}
		f := canonicalField(t.text)
		if _, ok := wqlFields[f]; !ok {
			return nil, wqlErr(t.pos, fmt.Sprintf("There is no field %q", t.text), closest(t.text, fieldNames())...)
		}
		n.field = f
	case tEOF:
		return nil, wqlErr(t.pos, "Expected a field", fieldNames()...)
	default:
		return nil, wqlErr(t.pos, fmt.Sprintf("Expected a field, not %q", t.text), fieldNames()...)
	}
	p.clauses++
	if p.clauses > maxClauses {
		return nil, wqlErr(t.pos, fmt.Sprintf("A query has at most %d clauses", maxClauses))
	}
	o := p.next()
	switch {
	case o.kind == tOp:
		n.cmp = o.text
	case isKw(o, "IN"):
		n.cmp = "in"
	case isKw(o, "NOT") && isKw(p.peek(), "IN"):
		p.next()
		n.cmp = "not in"
	case isKw(o, "WAS"), isKw(o, "CHANGED"):
		return n, p.past(n, o)
	case isKw(o, "IS"):
		n.cmp = "is"
		if isKw(p.peek(), "NOT") {
			p.next()
			n.cmp = "is not"
		}
		e := p.next()
		if !isKw(e, "EMPTY") && !isKw(e, "NULL") {
			return nil, wqlErr(e.pos, "IS is followed by EMPTY or NOT EMPTY", "EMPTY", "NOT EMPTY")
		}
		return n, nil
	default:
		return nil, wqlErr(o.pos, "Expected an operator", "=", "!=", "~", "IN", "IS EMPTY", "WAS", "CHANGED")
	}
	if n.cmp == "in" || n.cmp == "not in" {
		return n, p.list(n)
	}
	v, err := p.value()
	if err != nil {
		return nil, err
	}
	n.values = []wqlValue{v}
	return n, nil
}

func (p *parser) value() (wqlValue, error) {
	t := p.next()
	if p.values++; p.values > maxValues {
		return wqlValue{}, wqlErr(t.pos, fmt.Sprintf("A query has at most %d values", maxValues))
	}
	switch t.kind {
	case tString:
		return wqlValue{text: t.text, quoted: true, pos: t.pos}, nil
	case tWord:
		if isKw(t, "EMPTY") || isKw(t, "NULL") {
			return wqlValue{empty: true, pos: t.pos}, nil
		}
		if p.peek().kind == tLParen {
			name := strings.ToLower(t.text)
			if !slices.Contains(wqlFunctions, name) {
				return wqlValue{}, wqlErr(t.pos, fmt.Sprintf("There is no function %s()", t.text), closest(name, wqlFunctions)...)
			}
			p.next()
			v := wqlValue{fn: name, pos: t.pos}
			if a := p.peek(); a.kind == tString || a.kind == tWord {
				v.text = a.text
				p.next()
				for p.peek().kind == tComma {
					p.next()
					b := p.next()
					if most := max(1, functionArgs[name]); len(v.rest)+1 >= most {
						return wqlValue{}, wqlErr(b.pos, fmt.Sprintf("%s() takes at most %d", t.text, most))
					}
					if b.kind != tString && b.kind != tWord {
						return wqlValue{}, wqlErr(b.pos, "Expected a value after the comma")
					}
					v.rest = append(v.rest, b.text)
				}
			}
			if c := p.next(); c.kind != tRParen {
				return wqlValue{}, wqlErr(c.pos, "Expected ) after the function's argument")
			}
			return v, nil
		}
		return wqlValue{text: t.text, pos: t.pos}, nil
	}
	return wqlValue{}, wqlErr(t.pos, "Expected a value")
}

// Fields.

type wqlField struct {
	kind  string // ref, text, date, number, enum, user, list
	label string
}

var wqlFields = map[string]wqlField{
	"project":        {"ref", "Project"},
	"key":            {"ref", "Key"},
	"summary":        {"text", "Summary"},
	"description":    {"text", "Description"},
	"text":           {"text", "Any Text"},
	"type":           {"ref", "Issue Type"},
	"status":         {"ref", "Status"},
	"statusCategory": {"enum", "Status Category"},
	"priority":       {"enum", "Priority"},
	"resolution":     {"enum", "Resolution"},
	"assignee":       {"user", "Assignee"},
	"reporter":       {"user", "Reporter"},
	"watcher":        {"user", "Watcher"},
	"labels":         {"list", "Labels"},
	"component":      {"ref", "Component"},
	"fixVersion":     {"ref", "Fix Version"},
	"sprint":         {"ref", "Sprint"},
	"parent":         {"ref", "Parent"},
	"epic":           {"ref", "Epic"},
	"asset":          {"ref", "Asset"},
	"created":        {"date", "Created"},
	"updated":        {"date", "Updated"},
	"resolved":       {"date", "Resolved"},
	"due":            {"date", "Due"},
	"storyPoints":    {"number", "Story Points"},
	"size":           {"enum", "Size"},
	"flagged":        {"enum", "Flagged"},
	"archived":       {"enum", "Archived"},

	"creator":           {"user", "Creator"},
	"voter":             {"user", "Voter"},
	"votes":             {"number", "Votes"},
	"comment":           {"text", "Comment"},
	"attachments":       {"text", "Attachments"},
	"timeSpent":         {"duration", "Time Spent"},
	"originalEstimate":  {"duration", "Original Estimate"},
	"remainingEstimate": {"duration", "Remaining Estimate"},
	"workRatio":         {"number", "Time Spent, Percent of the Estimate"},
	"worklogAuthor":     {"user", "Work Logged By"},
	"worklogDate":       {"date", "Work Logged On"},
	"worklogComment":    {"text", "Work Log Note"},
	"affectedVersion":   {"ref", "Affected Version"},
	"start":             {"date", "Start"},
	"level":             {"ref", "Security Level"},
	"issueLinkType":     {"ref", "Link Type"},
	"hierarchyLevel":    {"number", "Hierarchy Level"},
	"lastViewed":        {"date", "Last Viewed by You"},
	"requestType":       {"ref", "Request Type"},
	"form":              {"ref", "Form"},
	"organisation":      {"ref", "Organisation"},
	"sla":               {"ref", "SLA"},
	"filter":            {"ref", "Saved Filter"},
}

var fieldAliases = map[string]string{
	"issuetype": "type", "issuekey": "key", "label": "labels", "duedate": "due", "points": "storyPoints",
	"storypoints": "storyPoints", "statuscategory": "statusCategory", "fixversion": "fixVersion", "fixversions": "fixVersion", "components": "component",
	"watchers": "watcher", "assets": "asset",
	// As other trackers name them.
	"issue": "key", "id": "key", "resolutiondate": "resolved", "createddate": "created", "updateddate": "updated", "startdate": "start",
	"affectedversions": "affectedVersion", "timeoriginalestimate": "originalEstimate", "timeestimate": "remainingEstimate", "attachment": "attachments",
	"securitylevel": "level", "request-type": "requestType", "organization": "organisation", "organizations": "organisation", "organisations": "organisation",
	"savedfilter": "filter", "searchrequest": "filter", "request": "filter", "voters": "voter", "comments": "comment",
}

var orderFields = []string{"created", "updated", "resolved", "due", "priority", "key", "type", "status", "summary", "assignee", "reporter", "start", "storyPoints", "size", "rank", "labels", "component", "fixVersion", "sprint", "votes", "timeSpent", "originalEstimate", "remainingEstimate"}

var wqlFunctions = []string{"currentuser", "opensprints", "closedsprints", "now", "startofday", "startofweek", "startofmonth", "startofyear", "endofday", "endofweek", "endofmonth", "assetsof",
	"membersof", "futuresprints", "linkedissues", "watchedissues", "votedissues", "pendingapprovals", "myapprovals", "releasedversions", "unreleasedversions",
	"activesprints", "endofyear", "updatedby", "childissuesof", "issuehistory", "latestreleasedversion", "earliestunreleasedversion", "standardissuetypes", "subtaskissuetypes",
	"projectsleadbyuser", "componentsleadbyuser", "breached", "everbreached", "atrisk", "running", "paused", "completed"}

func canonicalField(s string) string {
	if a, ok := fieldAliases[strings.ToLower(s)]; ok {
		return a
	}
	for f := range wqlFields {
		if strings.EqualFold(f, s) {
			return f
		}
	}
	for _, f := range orderFields {
		if strings.EqualFold(f, s) {
			return f
		}
	}
	return s
}

func fieldNames() []string {
	out := make([]string, 0, len(wqlFields))
	for f := range wqlFields {
		out = append(out, f)
	}
	sort.Strings(out)
	return out
}

// closest names up to three of choices nearest to s.
func closest(s string, choices []string) []string {
	type scored struct {
		c string
		d int
	}
	var list []scored
	ls := strings.ToLower(s)
	for _, c := range choices {
		lc := strings.ToLower(c)
		d := distance(ls, lc)
		if strings.HasPrefix(lc, ls) && ls != "" {
			d = 0
		}
		if d <= max(2, len(ls)/3) {
			list = append(list, scored{c, d})
		}
	}
	sort.SliceStable(list, func(i, j int) bool { return list[i].d < list[j].d })
	out := []string{}
	for i := 0; i < len(list) && i < 3; i++ {
		out = append(out, list[i].c)
	}
	return out
}

func distance(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	prev := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		cur := make([]int, len(rb)+1)
		cur[0] = i
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev = cur
	}
	return prev[len(rb)]
}

// Compiling.

// wqlScope is who the query runs for: the tenant, the projects they may
// browse and those they administer (for restricted custom fields).
type wqlScope struct {
	tenant   int64
	userID   string
	projects []string
	admin    []string
	// edit are the projects whose issues they may edit, for the comments
	// kept to such people.
	edit []string
	now  time.Time
	// groups are the person's groups; all is an administrator.
	groups []string
	all    bool
	// sees is the viewer's condition on security levels (Viewer.sees).
	sees func(alias string) string
	// assets resolves assetsOf(): asset IDs the caller may read.
	assets func(ctx context.Context, q string) []string
}

// kin is the condition for the parents and children of what a query finds:
// they may be of another project, which the person must be able to browse.
func (s wqlScope) kin(alias string) string {
	return alias + ".project_id=ANY($2::uuid[]) AND " + s.sees(alias)
}

type compiled struct {
	where string
	args  []any
	order string
}

type compiler struct {
	// assetCalls counts assetsOf() lookups; assetsSeen caches them.
	assetCalls int
	assetsSeen map[string][]string
	ctx        context.Context
	m          *Module
	s          wqlScope
	args       []any
	fields     map[string][]customField
	choices    *Choices
}

type customField struct {
	id, typ    string
	restricted bool
	// owner is the project the field belongs to; empty when shared.
	owner string
	// value is a calculated field's value for issue i.
	value string
}

func (c *compiler) arg(v any) string {
	c.args = append(c.args, v)
	return "$" + strconv.Itoa(len(c.args))
}

// compileWQL turns a query into SQL over work_issues i joined to its
// status s (rowJoins), limited to the scope's projects and live issues.
func (m *Module) compileWQL(ctx context.Context, q *WQLQuery, s wqlScope) (compiled, error) {
	c := &compiler{ctx: ctx, m: m, s: s}
	c.args = []any{s.tenant, s.projects}
	where := "i.tenant_id=$1 AND i.project_id=ANY($2::uuid[]) AND i.deleted_at IS NULL AND " + s.sees("i")
	tree := &wqlNode{}
	if q.where != nil {
		clauses := q.clauses
		var err error
		if tree, err = m.expand(c, q.where, &clauses, 0); err != nil {
			return compiled{}, err
		}
		// What trying the filters added is not part of the query.
		c.args = c.args[:2]
	}
	// Archived issues match only a query that names archived.
	if !tree.names("archived") {
		where += " AND i.archived_at IS NULL"
	}
	if tree.op != "" {
		cond, err := c.node(tree)
		if err != nil {
			return compiled{}, err
		}
		where += " AND (" + cond + ")"
	}
	var order []string
	for _, o := range q.order {
		order = append(order, m.orderSQL(ctx, o.field, o.desc)...)
	}
	order = append(order, "i.updated_at DESC", "i.id")
	return compiled{where: where, args: c.args, order: strings.Join(order, ",")}, nil
}

// names says whether a query has a clause on a field.
func (n *wqlNode) names(field string) bool {
	if n == nil {
		return false
	}
	return (n.op == "clause" && !n.custom && n.field == field) || slices.ContainsFunc(n.kids, func(k *wqlNode) bool { return k.names(field) })
}

func (c *compiler) node(n *wqlNode) (string, error) {
	switch n.op {
	case "all":
		return "true", nil
	case "and", "or":
		l, err := c.node(n.kids[0])
		if err != nil {
			return "", err
		}
		r, err := c.node(n.kids[1])
		if err != nil {
			return "", err
		}
		return "(" + l + " " + strings.ToUpper(n.op) + " " + r + ")", nil
	case "not":
		k, err := c.node(n.kids[0])
		if err != nil {
			return "", err
		}
		return "NOT COALESCE(" + k + ",false)", nil
	}
	if n.custom {
		return c.custom(n)
	}
	if n.cmp == "was" || n.cmp == "was not" || n.cmp == "changed" {
		return c.past(n)
	}
	return c.clause(n)
}

func cmpOK(n *wqlNode, allowed ...string) error {
	if slices.Contains(allowed, n.cmp) {
		return nil
	}
	return wqlErr(n.pos, fmt.Sprintf("%s does not take %s", n.field, strings.ToUpper(n.cmp)), allowed...)
}

// set compiles =, !=, IN and NOT IN (and IS [NOT] EMPTY) from one
// predicate per value, with empty the predicate for no value.
func (c *compiler) set(n *wqlNode, one func(v wqlValue) (string, error), empty string) (string, error) {
	switch n.cmp {
	case "is":
		return empty, nil
	case "is not":
		return "NOT (" + empty + ")", nil
	}
	if err := cmpOK(n, "=", "!=", "in", "not in"); err != nil {
		return "", err
	}
	var parts []string
	for _, v := range n.values {
		if v.empty {
			parts = append(parts, empty)
			continue
		}
		p, err := one(v)
		if err != nil {
			return "", err
		}
		parts = append(parts, p)
	}
	cond := "(" + strings.Join(parts, " OR ") + ")"
	if n.cmp == "!=" || n.cmp == "not in" {
		return "NOT COALESCE(" + cond + ",false)", nil
	}
	return cond, nil
}

func (c *compiler) user(v wqlValue) (string, error) {
	if v.fn == "currentuser" {
		return c.arg(c.s.userID), nil
	}
	if v.fn != "" {
		return "", wqlErr(v.pos, "People are named, or currentUser() or membersOf()", "currentUser()", "membersOf()")
	}
	return "(SELECT u.id::text FROM users u WHERE lower(u.username)=lower(" + c.arg(v.text) + ") OR u.id::text=" + c.arg(v.text) + " LIMIT 1)", nil
}

func (c *compiler) clause(n *wqlNode) (string, error) {
	plain := func(v wqlValue) error {
		if v.fn != "" {
			return wqlErr(v.pos, fmt.Sprintf("%s() does not apply to %s", v.fn, n.field))
		}
		return nil
	}
	byName := func(table, cond string) func(v wqlValue) (string, error) {
		return func(v wqlValue) (string, error) {
			if err := plain(v); err != nil {
				return "", err
			}
			return fmt.Sprintf(cond, c.arg(v.text)), nil
		}
	}
	if cond, ok, err := c.related(n); ok {
		return cond, err
	}
	switch n.field {
	case "project":
		named := byName("", "i.project_id IN (SELECT p.id FROM work_projects p WHERE p.tenant_id=$1 AND (p.key=upper(%[1]s) OR lower(p.name)=lower(%[1]s)))")
		return c.set(n, func(v wqlValue) (string, error) {
			if v.fn == "projectsleadbyuser" {
				u, err := c.leader(v)
				return "i.project_id IN (SELECT p.id FROM work_projects p WHERE p.tenant_id=$1 AND p.lead_id<>'' AND p.lead_id=" + u + ")", err
			}
			return named(v)
		}, "false")
	case "key":
		named := byName("", "(i.key=upper(%[1]s) OR i.id IN (SELECT k.issue_id FROM work_issue_keys k WHERE k.tenant_id=$1 AND k.old_key=upper(%[1]s)))")
		return c.set(n, func(v wqlValue) (string, error) {
			if v.fn != "" {
				return c.issueSet(v)
			}
			return named(v)
		}, "false")
	case "flagged", "archived":
		col := "i." + n.field + "_at"
		return c.set(n, func(v wqlValue) (string, error) {
			switch strings.ToLower(v.text) {
			case "true", "yes", "impediment":
				return col + " IS NOT NULL", nil
			case "false", "no":
				return col + " IS NULL", nil
			}
			return "", wqlErr(v.pos, n.field+" is true or false", "true", "false")
		}, col+" IS NULL")
	case "type":
		named := byName("", "i.type_id IN (SELECT t.id FROM work_issue_types t WHERE t.tenant_id=$1 AND lower(t.name)=lower(%s))")
		return c.set(n, func(v wqlValue) (string, error) {
			if level := map[string]string{"standardissuetypes": ">=0", "subtaskissuetypes": "<0"}[v.fn]; level != "" {
				return "i.type_id IN (SELECT t.id FROM work_issue_types t WHERE t.tenant_id=$1 AND t.level" + level + ")", nil
			}
			return named(v)
		}, "false")
	case "status":
		return c.set(n, byName("", "i.status_id IN (SELECT x.id FROM work_statuses x WHERE x.tenant_id=$1 AND lower(x.name)=lower(%s))"), "false")
	case "statusCategory":
		return c.set(n, func(v wqlValue) (string, error) {
			if err := plain(v); err != nil {
				return "", err
			}
			cat := map[string]string{"to do": "todo", "todo": "todo", "in progress": "in_progress", "in_progress": "in_progress", "inprogress": "in_progress", "done": "done"}[strings.ToLower(v.text)]
			if cat == "" {
				return "", wqlErr(v.pos, "A status category is To Do, In Progress or Done", "\"To Do\"", "\"In Progress\"", "Done")
			}
			return "s.category=" + c.arg(cat), nil
		}, "false")
	case "priority", "resolution", "size":
		col := map[string]string{"priority": "i.priority", "resolution": "i.resolution", "size": "i.size"}[n.field]
		return c.set(n, func(v wqlValue) (string, error) {
			if err := plain(v); err != nil {
				return "", err
			}
			val := strings.ToLower(v.text)
			if n.field == "resolution" && val == "unresolved" {
				return col + "=''", nil
			}
			if n.field != "size" {
				id, err := c.choice(n.field, v)
				if err != nil {
					return "", err
				}
				val = id
			} else if !slices.Contains(Sizes, val) {
				return "", wqlErr(v.pos, "size is one of "+strings.Join(Sizes, ", "), closest(val, Sizes)...)
			}
			return col + "=" + c.arg(val), nil
		}, col+"=''")
	case "assignee", "reporter":
		col := "i." + n.field + "_id"
		return c.set(n, func(v wqlValue) (string, error) {
			return c.people(col, v)
		}, col+"=''")
	case "labels":
		if n.cmp == "~" {
			return "EXISTS(SELECT 1 FROM unnest(i.labels) l WHERE l ILIKE " + c.arg("%"+likeEscape(n.values[0].text)+"%") + ")", nil
		}
		return c.set(n, byName("", "%s=ANY(i.labels)"), "cardinality(i.labels)=0")
	case "component":
		named := byName("", "i.component_ids && ARRAY(SELECT x.id FROM work_components x WHERE x.tenant_id=$1 AND x.project_id=i.project_id AND lower(x.name)=lower(%s))")
		return c.set(n, func(v wqlValue) (string, error) {
			if v.fn == "componentsleadbyuser" {
				u, err := c.leader(v)
				return "i.component_ids && ARRAY(SELECT x.id FROM work_components x WHERE x.tenant_id=$1 AND x.project_id=i.project_id AND x.lead_id<>'' AND x.lead_id=" + u + ")", err
			}
			return named(v)
		}, "cardinality(i.component_ids)=0")
	case "fixVersion":
		named := byName("", "i.fix_version_ids && ARRAY(SELECT x.id FROM work_versions x WHERE x.tenant_id=$1 AND x.project_id=i.project_id AND lower(x.name)=lower(%s))")
		return c.set(n, func(v wqlValue) (string, error) {
			if v.fn != "" {
				return c.versionSet("i.fix_version_ids", v)
			}
			return named(v)
		}, "cardinality(i.fix_version_ids)=0")
	case "sprint":
		return c.set(n, func(v wqlValue) (string, error) {
			switch v.fn {
			case "opensprints":
				return "i.sprint_id IN (SELECT x.id FROM work_sprints x WHERE x.tenant_id=$1 AND x.state IN ('active','future'))", nil
			case "activesprints":
				return "i.sprint_id IN (SELECT x.id FROM work_sprints x WHERE x.tenant_id=$1 AND x.state='active')", nil
			case "futuresprints":
				return "i.sprint_id IN (SELECT x.id FROM work_sprints x WHERE x.tenant_id=$1 AND x.state='future')", nil
			case "closedsprints":
				return "EXISTS(SELECT 1 FROM work_sprint_events e JOIN work_sprints x ON x.id=e.sprint_id AND x.tenant_id=e.tenant_id WHERE e.tenant_id=$1 AND e.issue_id=i.id AND x.state='closed')", nil
			case "":
				return "i.sprint_id IN (SELECT x.id FROM work_sprints x WHERE x.tenant_id=$1 AND x.project_id=i.project_id AND (lower(x.name)=lower(" + c.arg(v.text) + ") OR x.id::text=" + c.arg(v.text) + "))", nil
			}
			return "", wqlErr(v.pos, "A sprint is named, or openSprints(), futureSprints() or closedSprints()", "openSprints()", "futureSprints()", "closedSprints()")
		}, "i.sprint_id IS NULL")
	case "parent":
		return c.set(n, byName("", "i.parent_id IN (SELECT x.id FROM work_issues x WHERE x.tenant_id=$1 AND x.key=upper(%s) AND "+c.s.kin("x")+")"), "i.parent_id IS NULL")
	case "epic":
		return c.set(n, byName("", "(i.parent_id IN (SELECT x.id FROM work_issues x WHERE x.tenant_id=$1 AND x.key=upper(%[1]s) AND "+c.s.kin("x")+") OR i.parent_id IN (SELECT y.id FROM work_issues y WHERE y.tenant_id=$1 AND y.parent_id IN (SELECT x.id FROM work_issues x WHERE x.tenant_id=$1 AND x.key=upper(%[1]s) AND "+c.s.kin("x")+")))"), "i.parent_id IS NULL")
	case "asset":
		return c.set(n, func(v wqlValue) (string, error) {
			ids := []string{v.text}
			if v.fn == "assetsof" {
				ids = []string{}
				if cached, ok := c.assetsSeen[v.text]; ok {
					ids = cached
				} else if c.s.assets != nil {
					if c.assetCalls++; c.assetCalls > maxAssetsOf {
						return "", wqlErr(v.pos, fmt.Sprintf("A query uses assetsOf() at most %d times", maxAssetsOf))
					}
					ids = c.s.assets(c.ctx, v.text)
					if c.assetsSeen == nil {
						c.assetsSeen = map[string][]string{}
					}
					c.assetsSeen[v.text] = ids
				}
			} else if v.fn != "" {
				return "", wqlErr(v.pos, "An asset is its ID, or assetsOf(\"name\")", "assetsOf()")
			}
			return "EXISTS(SELECT 1 FROM work_refs r WHERE r.tenant_id=$1 AND r.issue_id=i.id AND r.kind='asset' AND r.ref=ANY(" + c.arg(ids) + "::text[]))", nil
		}, "NOT EXISTS(SELECT 1 FROM work_refs r WHERE r.tenant_id=$1 AND r.issue_id=i.id AND r.kind='asset')")
	case "summary", "description", "text":
		if n.cmp != "~" && n.cmp != "!~" {
			if n.field == "text" {
				return "", wqlErr(n.pos, "text takes ~, such as text ~ \"disk full\"", "~")
			}
			if n.cmp == "is" || n.cmp == "is not" {
				cond := "i." + n.field + "=''"
				if n.cmp == "is not" {
					cond = "NOT (" + cond + ")"
				}
				return cond, nil
			}
			return "", wqlErr(n.pos, n.field+" takes ~ or !~ (contains)", "~", "!~")
		}
		v := n.values[0]
		if v.fn != "" || v.empty {
			return "", wqlErr(v.pos, "~ takes words in quotes")
		}
		var cond string
		if n.field == "text" {
			cond = "i.search @@ plainto_tsquery('simple'," + c.arg(Cut(v.text, 200)) + ")"
		} else {
			cond = "i." + n.field + " ILIKE " + c.arg("%"+likeEscape(Cut(v.text, 200))+"%")
		}
		if n.cmp == "!~" {
			return "NOT (" + cond + ")", nil
		}
		return cond, nil
	case "created", "updated", "resolved", "due", "start":
		col := map[string]string{"start": "i.start_date", "created": "i.created_at", "updated": "i.updated_at", "resolved": "i.resolved_at", "due": "i.due_date"}[n.field]
		return c.compare(n, col, func(v wqlValue) (string, error) {
			t, err := c.date(v)
			if err != nil {
				return "", err
			}
			if n.field == "due" || n.field == "start" {
				return c.arg(t.Format("2006-01-02")) + "::date", nil
			}
			return c.arg(t), nil
		})
	case "storyPoints":
		return c.compare(n, "i.story_points", func(v wqlValue) (string, error) {
			f, err := strconv.ParseFloat(v.text, 64)
			if err != nil || v.fn != "" {
				return "", wqlErr(v.pos, "Story points are a number")
			}
			return c.arg(f), nil
		})
	}
	return "", wqlErr(n.pos, fmt.Sprintf("There is no field %q", n.field))
}

// compare compiles the comparison operators of dates and numbers.
func (c *compiler) compare(n *wqlNode, col string, val func(v wqlValue) (string, error)) (string, error) {
	switch n.cmp {
	case "is":
		return col + " IS NULL", nil
	case "is not":
		return col + " IS NOT NULL", nil
	case "=", "!=", "<", "<=", ">", ">=":
		v := n.values[0]
		if v.empty {
			if n.cmp == "=" {
				return col + " IS NULL", nil
			}
			if n.cmp == "!=" {
				return col + " IS NOT NULL", nil
			}
			return "", wqlErr(v.pos, "EMPTY only takes = or !=")
		}
		x, err := val(v)
		if err != nil {
			return "", err
		}
		op := n.cmp
		if op == "!=" {
			op = "<>"
		}
		return col + op + x, nil
	case "in", "not in":
		var parts []string
		for _, v := range n.values {
			x, err := val(v)
			if err != nil {
				return "", err
			}
			parts = append(parts, x)
		}
		cond := col + " IN (" + strings.Join(parts, ",") + ")"
		if n.cmp == "not in" {
			return "NOT COALESCE(" + cond + ",false)", nil
		}
		return cond, nil
	}
	return "", wqlErr(n.pos, fmt.Sprintf("%s takes =, !=, <, <=, >, >=, IN or IS EMPTY", n.field))
}

// relativePat is a relative date such as -7d; relativeMax bounds each
// unit (about ten years).
var relativePat = regexp.MustCompile(`^([+-]?)(\d{1,7})([mhdw])$`)

var relativeMax = map[string]int{"m": 5256000, "h": 87600, "d": 3660, "w": 522}

// date reads a date value: 2026-01-31, 2026-01-31 14:00, a relative
// offset such as -7d, or a date function. Times are UTC; weeks start on
// Monday.
func (c *compiler) date(v wqlValue) (time.Time, error) {
	now := c.s.now.UTC()
	if v.fn != "" {
		off := 0
		if v.text != "" {
			n, err := strconv.Atoi(strings.TrimRight(v.text, "dwMy"))
			if err != nil || n < -10000 || n > 10000 {
				return time.Time{}, wqlErr(v.pos, v.fn+"() takes a whole number, such as -1")
			}
			off = n
		}
		day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
		week := day.AddDate(0, 0, -((int(day.Weekday()) + 6) % 7))
		month := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
		switch v.fn {
		case "now":
			return now, nil
		case "startofday":
			return day.AddDate(0, 0, off), nil
		case "endofday":
			return day.AddDate(0, 0, off+1).Add(-time.Microsecond), nil
		case "startofweek":
			return week.AddDate(0, 0, 7*off), nil
		case "endofweek":
			return week.AddDate(0, 0, 7*(off+1)).Add(-time.Microsecond), nil
		case "startofmonth":
			return month.AddDate(0, off, 0), nil
		case "endofmonth":
			return month.AddDate(0, off+1, 0).Add(-time.Microsecond), nil
		case "endofyear":
			return time.Date(now.Year()+off+1, 1, 1, 0, 0, 0, 0, time.UTC).Add(-time.Microsecond), nil
		case "startofyear":
			return time.Date(now.Year()+off, 1, 1, 0, 0, 0, 0, time.UTC), nil
		}
		return time.Time{}, wqlErr(v.pos, v.fn+"() is not a date")
	}
	if m := relativePat.FindStringSubmatch(v.text); m != nil {
		n, _ := strconv.Atoi(m[2])
		if m[1] == "-" {
			n = -n
		}
		if abs := max(n, -n); abs > relativeMax[m[3]] {
			return time.Time{}, wqlErr(v.pos, fmt.Sprintf("%s goes back or forward at most %d%s", v.text, relativeMax[m[3]], m[3]))
		}
		// Days and weeks are calendar days, so a change of clocks does not
		// shift them.
		switch m[3] {
		case "d":
			return now.AddDate(0, 0, n), nil
		case "w":
			return now.AddDate(0, 0, 7*n), nil
		}
		unit := map[string]time.Duration{"m": time.Minute, "h": time.Hour}[m[3]]
		return now.Add(time.Duration(n) * unit), nil
	}
	for _, layout := range []string{"2006-01-02", "2006-01-02 15:04", "2006/01/02"} {
		if t, err := time.Parse(layout, v.text); err == nil {
			return t, nil
		}
	}
	return time.Time{}, wqlErr(v.pos, fmt.Sprintf("%q is not a date: write 2026-01-31, -7d or startOfWeek()", v.text), "-7d", "startOfWeek()", "now()")
}

// custom compiles a clause on a custom field, by its name. A field only
// administrators see matches only in projects the caller administers.
func (c *compiler) custom(n *wqlNode) (string, error) {
	if c.fields == nil {
		c.fields = map[string][]customField{}
		list, err := c.m.fields(c.ctx)
		if err != nil {
			return "", err
		}
		for _, f := range list {
			restricted := f.ViewAccess == "administer"
			// Fields only administrators read are unknown to everyone else,
			// in matching and in hints alike, and so are those of a project
			// they may not browse.
			if f.Archived || restricted && len(c.s.admin) == 0 || f.OwnerID != "" && !slices.Contains(c.s.projects, f.OwnerID) {
				continue
			}
			x := customField{id: f.ID, typ: f.Type, restricted: restricted, owner: f.OwnerID}
			if f.Type == "calculated" {
				x.value = calcSQL(f, list, c.s.kin)
			}
			name := strings.ToLower(f.Name)
			if f.OwnerID == "" {
				// Of several shared fields with a name, the last one counts.
				c.fields[name] = slices.DeleteFunc(c.fields[name], func(y customField) bool { return y.owner == "" })
			}
			c.fields[name] = append(c.fields[name], x)
		}
	}
	found := c.fields[strings.ToLower(n.field)]
	if len(found) == 0 {
		if name := spoken(n.field); name != "" {
			own := *n
			own.field, own.custom = name, false
			return c.clause(&own)
		}
		if c.hasSLA(n.field) {
			return c.sla(n, n.field)
		}
		var names []string
		for k := range c.fields {
			names = append(names, k)
		}
		return "", wqlErr(n.pos, fmt.Sprintf("There is no field %q", n.field), closest(n.field, append(names, fieldNames()...))...)
	}
	if len(found) == 1 && found[0].owner == "" {
		return c.customOne(n, found[0])
	}
	// Projects may each have a field of this name: an issue answers for its
	// own project's, or for the shared one where its project has none.
	owners, parts := []string{}, []string{}
	for _, f := range found {
		if f.owner != "" {
			owners = append(owners, f.owner)
		}
	}
	for _, f := range found {
		cond, err := c.customOne(n, f)
		if err != nil {
			return "", err
		}
		if f.owner != "" {
			cond = "i.project_id=" + c.arg(f.owner) + "::uuid AND " + cond
		} else {
			cond = "NOT i.project_id=ANY(" + c.arg(owners) + "::uuid[]) AND " + cond
		}
		parts = append(parts, "("+cond+")")
	}
	return "(" + strings.Join(parts, " OR ") + ")", nil
}

// customOne compiles a clause on one custom field.
func (c *compiler) customOne(n *wqlNode, f customField) (string, error) {
	exists := func(cond string) string {
		return "EXISTS(SELECT 1 FROM work_field_values fv WHERE fv.tenant_id=$1 AND fv.issue_id=i.id AND fv.field_id=" + c.arg(f.id) + "::uuid" + cond + ")"
	}
	var cond string
	var err error
	switch {
	case f.typ == "calculated" && (n.cmp == "is" || n.cmp == "is not"):
		cond = "(" + f.value + " IS NULL)"
		if n.cmp == "is not" {
			cond = "(" + f.value + " IS NOT NULL)"
		}
	case n.cmp == "is" || n.cmp == "is not":
		cond = "NOT " + exists("")
		if n.cmp == "is not" {
			cond = exists("")
		}
	case f.typ == "number" || f.typ == "duration" || f.typ == "money" || f.typ == "calculated":
		value := f.value + "::numeric"
		if f.typ != "calculated" {
			value = "(SELECT fv.num_value FROM work_field_values fv WHERE fv.tenant_id=$1 AND fv.issue_id=i.id AND fv.field_id=" + c.arg(f.id) + "::uuid)"
		}
		cond, err = c.compare(n, value, func(v wqlValue) (string, error) {
			x, err := strconv.ParseFloat(v.text, 64)
			if err != nil || v.fn != "" {
				return "", wqlErr(v.pos, n.field+" is a number")
			}
			return c.arg(x) + "::numeric", nil
		})
	case f.typ == "date" || f.typ == "datetime":
		cond, err = c.compare(n, "(SELECT fv.date_value FROM work_field_values fv WHERE fv.tenant_id=$1 AND fv.issue_id=i.id AND fv.field_id="+c.arg(f.id)+"::uuid)", func(v wqlValue) (string, error) {
			t, err := c.date(v)
			if err != nil {
				return "", err
			}
			return c.arg(t), nil
		})
	case n.cmp == "~" || n.cmp == "!~":
		cond = exists(" AND (fv.text_value ILIKE " + c.arg("%"+likeEscape(n.values[0].text)+"%") + " OR fv.value::text ILIKE " + c.arg("%"+likeEscape(n.values[0].text)+"%") + ")")
		if n.cmp == "!~" {
			cond = "NOT " + cond
		}
	default:
		cond, err = c.set(n, func(v wqlValue) (string, error) {
			if v.fn == "currentuser" {
				return exists(" AND fv.value::text LIKE " + c.arg("%\""+likeEscape(c.s.userID)+"\"%")), nil
			}
			if v.fn != "" {
				return "", wqlErr(v.pos, v.fn+"() does not apply to "+n.field)
			}
			a := c.arg(v.text)
			return exists(" AND (lower(fv.text_value)=lower(" + a + ") OR fv.value::text ILIKE " + c.arg("%\""+likeEscape(v.text)+"\"%") + ")"), nil
		}, "NOT "+exists(""))
	}
	if err != nil {
		return "", err
	}
	if f.restricted {
		return "(i.project_id=ANY(" + c.arg(c.s.admin) + "::uuid[]) AND " + cond + ")", nil
	}
	return cond, nil
}

func likeEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// Suggestions.

// WQLSuggestion is what may come next at a point of a query.
type WQLSuggestion struct {
	// Kind is field, operator, value or keyword.
	Kind string `json:"kind"`
	// From and To are the byte range the chosen value replaces.
	From  int              `json:"from"`
	To    int              `json:"to"`
	Items []WQLSuggestItem `json:"items"`
}

// WQLSuggestItem is one suggestion.
type WQLSuggestItem struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// suggestAt works out what may come at pos: the token being typed and
// what kind of thing belongs there.
func suggestAt(q string, pos int) (kind, field, prefix string, from int) {
	if pos < 0 || pos > len(q) {
		pos = len(q)
	}
	head := q[:pos]
	toks, err := lex(head)
	if err != nil {
		// Inside an open quote: a value. Anything else that does not lex
		// gets keywords.
		i := strings.LastIndexAny(head, `"'`)
		if i < 0 {
			return "keyword", "", "", pos
		}
		_, field, _, _ = suggestAt(head[:i], i)
		return "value", field, head[i+1:], i
	}
	toks = toks[:len(toks)-1]
	from = pos
	if len(toks) > 0 && toks[len(toks)-1].end == pos && (toks[len(toks)-1].kind == tWord || toks[len(toks)-1].kind == tOp) {
		last := toks[len(toks)-1]
		prefix, from = last.text, last.pos
		toks = toks[:len(toks)-1]
	}
	if len(toks) == 0 {
		return "field", "", prefix, from
	}
	prev := toks[len(toks)-1]
	upper := strings.ToUpper(prev.text)
	switch {
	case prev.kind == tLParen && len(toks) >= 2 && isKw(toks[len(toks)-2], "IN"):
		return "value", clauseField(toks[:len(toks)-1]), prefix, from
	case prev.kind == tComma:
		return "value", clauseField(toks), prefix, from
	case prev.kind == tLParen || upper == "AND" || upper == "OR" || upper == "NOT" && !(len(toks) >= 2 && (isKw(toks[len(toks)-2], "IS") || isKw(toks[len(toks)-2], "WAS"))):
		return "field", "", prefix, from
	case upper == "BY" && !(len(toks) >= 2 && isKw(toks[len(toks)-2], "ORDER")):
		return "value", "assignee", prefix, from
	case upper == "AFTER" || upper == "BEFORE":
		return "value", "created", prefix, from
	case upper == "WAS" || upper == "FROM" || upper == "TO" || upper == "NOT" && len(toks) >= 2 && isKw(toks[len(toks)-2], "WAS"):
		return "value", clauseField(toks), prefix, from
	case upper == "CHANGED":
		return "past", "", prefix, from
	case upper == "BY" || (prev.kind == tComma && orderContext(toks)):
		return "order", "", prefix, from
	case prev.kind == tOp:
		return "value", clauseField(toks), prefix, from
	case upper == "IS" || (upper == "NOT" && len(toks) >= 2 && isKw(toks[len(toks)-2], "IS")):
		return "keyword", "", prefix, from
	case prev.kind == tField || prev.kind == tString && len(toks) >= 2 && isConnector(toks[len(toks)-2]) || prev.kind == tWord && (len(toks) == 1 || isConnector(toks[len(toks)-2])) && !isKw(prev, "EMPTY"):
		return "operator", "", prefix, from
	}
	return "keyword", "", prefix, from
}

func isConnector(t token) bool {
	return t.kind == tLParen || isKw(t, "AND") || isKw(t, "OR") || isKw(t, "NOT")
}

func orderContext(toks []token) bool {
	for _, t := range toks {
		if isKw(t, "ORDER") {
			return true
		}
	}
	return false
}

// clauseField is the field of the clause the tokens end inside.
func clauseField(toks []token) string {
	for i := len(toks) - 1; i >= 0; i-- {
		if toks[i].kind == tOp || isKw(toks[i], "IN") || isKw(toks[i], "WAS") || isKw(toks[i], "CHANGED") {
			if i >= 1 {
				j := i - 1
				for j >= 1 && (isKw(toks[j], "NOT") || isKw(toks[j], "WAS")) {
					j--
				}
				if toks[j].kind == tField || toks[j].kind == tString {
					return "cf:" + toks[j].text
				}
				return canonicalField(toks[j].text)
			}
		}
	}
	return ""
}

func titleish(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	r[0] = unicode.ToUpper(r[0])
	return string(r)
}

// quoteWQL quotes a value when it is not a bare word.
func quoteWQL(s string) string {
	for i := 0; i < len(s); i++ {
		if !wordByte(s[i]) {
			return strconv.Quote(s)
		}
	}
	if s == "" || slices.ContainsFunc(keywords, func(k string) bool { return strings.EqualFold(k, s) }) {
		return strconv.Quote(s)
	}
	return s
}
