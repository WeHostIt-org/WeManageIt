package work

// Calculated fields (docs/WORK.md, Calculated Fields): a custom field whose
// value is a formula over the issue's other fields, its dates and its
// children. A formula is parsed into a tree and compiled to one SQL
// expression over an issue, which the issue view, lists and WQL all read:
// nothing is stored, so a value is never out of date.

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/jackc/pgx/v5"
)

// schemaV43 adds the field type and its formula.
const schemaV43 = `
ALTER TABLE work_field_defs ADD COLUMN IF NOT EXISTS formula text NOT NULL DEFAULT '' CHECK(length(formula)<=4000);
ALTER TABLE work_field_defs DROP CONSTRAINT IF EXISTS work_field_defs_type_check;
ALTER TABLE work_field_defs ADD CONSTRAINT work_field_defs_type_check CHECK(type IN ('text','longtext','number','date','datetime','select','multiselect','cascading','user','group','label','checkbox','url','version','asset','alert','runbook','money','duration','plugin','calculated'));
INSERT INTO module_migrations VALUES('work',43) ON CONFLICT DO NOTHING;`

const (
	maxFormula      = 1000
	maxFormulaParts = 100
)

// What a part of a formula gives.
const (
	calcNumber = "a number"
	calcDate   = "a date"
	calcBool   = "a condition"
)

// calcNode is a part of a formula: a number, a field, an operator or a
// function with its arguments.
type calcNode struct {
	op   string
	num  string
	ref  calcRef
	args []*calcNode
	kind string
}

// calcRef is a field a formula reads: sql is its value with @ for the issue.
type calcRef struct {
	kind, sql string
	// id names a custom field.
	id string
}

// calcSystem are the issue's own fields formulas read. Times are in hours.
var calcSystem = map[string]calcRef{
	"story points":       {kind: calcNumber, sql: "@.story_points"},
	"original estimate":  {kind: calcNumber, sql: "(@.original_estimate::numeric/60)"},
	"remaining estimate": {kind: calcNumber, sql: "(@.remaining_estimate::numeric/60)"},
	"time spent":         {kind: calcNumber, sql: "(@.time_spent::numeric/60)"},
	"votes":              {kind: calcNumber, sql: "@.votes::numeric"},
	"start date":         {kind: calcDate, sql: "@.start_date::timestamp"},
	"due date":           {kind: calcDate, sql: "@.due_date::timestamp"},
	"created":            {kind: calcDate, sql: "(@.created_at AT TIME ZONE 'UTC')"},
	"updated":            {kind: calcDate, sql: "(@.updated_at AT TIME ZONE 'UTC')"},
	"resolved":           {kind: calcDate, sql: "(@.resolved_at AT TIME ZONE 'UTC')"},
}

func calcCustom(f Field) (calcRef, bool) {
	value := func(col string) string {
		return "(SELECT fv." + col + " FROM work_field_values fv WHERE fv.tenant_id=@.tenant_id AND fv.issue_id=@.id AND fv.field_id='" + f.ID + "'::uuid)"
	}
	if !uuidPattern.MatchString(f.ID) {
		return calcRef{}, false
	}
	switch f.Type {
	case "number", "money":
		return calcRef{calcNumber, value("num_value"), f.ID}, true
	case "duration":
		return calcRef{calcNumber, "(" + value("num_value") + "/60)", f.ID}, true
	case "date", "datetime":
		return calcRef{calcDate, "(" + value("date_value") + " AT TIME ZONE 'UTC')", f.ID}, true
	}
	return calcRef{}, false
}

// calcParser reads a formula.
type calcParser struct {
	s     []rune
	i     int
	parts int
	depth int
	refs  func(name string) (calcRef, error)
}

func parseFormula(text string, refs func(string) (calcRef, error)) (*calcNode, error) {
	p := &calcParser{s: []rune(text), refs: refs}
	n, err := p.compare()
	if err != nil {
		return nil, err
	}
	if p.space(); p.i < len(p.s) {
		return nil, fmt.Errorf("unexpected %q", string(p.s[p.i]))
	}
	if n.kind != calcNumber {
		return nil, fmt.Errorf("the formula gives %s; it must give a number", n.kind)
	}
	return n, nil
}

func (p *calcParser) space() {
	for p.i < len(p.s) && unicode.IsSpace(p.s[p.i]) {
		p.i++
	}
}

// take reads one of the given signs, longest first.
func (p *calcParser) take(signs ...string) string {
	p.space()
	for _, x := range signs {
		if strings.HasPrefix(string(p.s[p.i:min(len(p.s), p.i+len(x))]), x) {
			p.i += len(x)
			return x
		}
	}
	return ""
}

func (p *calcParser) node(op, kind string, args ...*calcNode) (*calcNode, error) {
	if p.parts++; p.parts > maxFormulaParts {
		return nil, fmt.Errorf("the formula is too long; use at most %d parts", maxFormulaParts)
	}
	return &calcNode{op: op, kind: kind, args: args}, nil
}

func (p *calcParser) compare() (*calcNode, error) {
	if p.depth++; p.depth > 20 {
		return nil, fmt.Errorf("the formula has too many brackets inside each other")
	}
	defer func() { p.depth-- }()
	a, err := p.sum()
	if err != nil {
		return nil, err
	}
	op := p.take(">=", "<=", "!=", "=", ">", "<")
	if op == "" {
		return a, nil
	}
	b, err := p.sum()
	if err != nil {
		return nil, err
	}
	if a.kind != b.kind || a.kind == calcBool {
		return nil, fmt.Errorf("%s compares two numbers or two dates", op)
	}
	return p.node(op, calcBool, a, b)
}

func (p *calcParser) chain(next func() (*calcNode, error), ops ...string) (*calcNode, error) {
	a, err := next()
	if err != nil {
		return nil, err
	}
	for {
		op := p.take(ops...)
		if op == "" {
			return a, nil
		}
		b, err := next()
		if err != nil {
			return nil, err
		}
		if a.kind != calcNumber || b.kind != calcNumber {
			return nil, fmt.Errorf("%s is for numbers; days(from, to) gives the days between two dates", op)
		}
		if a, err = p.node(op, calcNumber, a, b); err != nil {
			return nil, err
		}
	}
}

func (p *calcParser) sum() (*calcNode, error)     { return p.chain(p.product, "+", "-") }
func (p *calcParser) product() (*calcNode, error) { return p.chain(p.one, "*", "/") }

func (p *calcParser) one() (*calcNode, error) {
	minus := false
	for p.take("-") != "" {
		minus = !minus
	}
	n, err := p.atom()
	if err != nil || !minus {
		return n, err
	}
	if n.kind != calcNumber {
		return nil, fmt.Errorf("- is for numbers")
	}
	return p.node("neg", calcNumber, n)
}

func (p *calcParser) atom() (*calcNode, error) {
	p.space()
	if p.i >= len(p.s) {
		return nil, fmt.Errorf("the formula ends too soon")
	}
	start := p.i
	switch c := p.s[p.i]; {
	case c == '(':
		p.i++
		n, err := p.compare()
		if err != nil {
			return nil, err
		}
		if p.take(")") == "" {
			return nil, fmt.Errorf("a ( is not closed")
		}
		return n, nil
	case c == '{':
		end := slices.Index(p.s[p.i:], '}')
		if end < 0 {
			return nil, fmt.Errorf("a { is not closed")
		}
		name := strings.TrimSpace(string(p.s[p.i+1 : p.i+end]))
		p.i += end + 1
		ref, err := p.refs(name)
		if err != nil {
			return nil, err
		}
		n, err := p.node("ref", ref.kind)
		if err != nil {
			return nil, err
		}
		n.ref = ref
		return n, nil
	case c >= '0' && c <= '9':
		for p.i < len(p.s) && (p.s[p.i] >= '0' && p.s[p.i] <= '9' || p.s[p.i] == '.') {
			p.i++
		}
		text := string(p.s[start:p.i])
		if v, err := strconv.ParseFloat(text, 64); err != nil || len(text) > 20 || v > 1e15 {
			return nil, fmt.Errorf("%s is not a number", text)
		}
		n, err := p.node("num", calcNumber)
		if err != nil {
			return nil, err
		}
		n.num = strings.TrimSuffix(text, ".")
		return n, nil
	case unicode.IsLetter(c):
		for p.i < len(p.s) && unicode.IsLetter(p.s[p.i]) {
			p.i++
		}
		return p.call(strings.ToLower(string(p.s[start:p.i])))
	default:
		return nil, fmt.Errorf("unexpected %q", string(c))
	}
}

// calcFuncs are the functions: what each takes and gives, in words for its
// mistakes. The ones over children read each child issue.
var calcFuncs = map[string]struct{ usage, gives string }{
	"if":      {"if(condition, then, otherwise)", calcNumber},
	"min":     {"min(number, number, ...)", calcNumber},
	"max":     {"max(number, number, ...)", calcNumber},
	"first":   {"first(number, number, ...)", calcNumber},
	"abs":     {"abs(number)", calcNumber},
	"round":   {"round(number) or round(number, places)", calcNumber},
	"days":    {"days(from date, to date)", calcNumber},
	"today":   {"today()", calcDate},
	"done":    {"done()", calcBool},
	"empty":   {"empty(field)", calcBool},
	"and":     {"and(condition, condition, ...)", calcBool},
	"or":      {"or(condition, condition, ...)", calcBool},
	"not":     {"not(condition)", calcBool},
	"sum":     {"sum(number), over the child issues", calcNumber},
	"average": {"average(number), over the child issues", calcNumber},
	"count":   {"count() or count(condition), over the child issues", calcNumber},
}

func overChildren(op string) bool { return op == "sum" || op == "average" || op == "count" }

func (p *calcParser) call(name string) (*calcNode, error) {
	f, ok := calcFuncs[name]
	if !ok {
		return nil, fmt.Errorf("there is no function %s(); fields are written in braces, such as {Story Points}", Cut(name, 40))
	}
	if p.take("(") == "" {
		return nil, fmt.Errorf("write %s", f.usage)
	}
	var args []*calcNode
	for p.take(")") == "" {
		if len(args) > 0 && p.take(",") == "" {
			return nil, fmt.Errorf("write %s", f.usage)
		}
		a, err := p.compare()
		if err != nil {
			return nil, err
		}
		args = append(args, a)
	}
	all := func(kind string, least int) bool {
		return len(args) >= least && !slices.ContainsFunc(args, func(a *calcNode) bool { return a.kind != kind })
	}
	good := false
	switch name {
	case "if":
		good = len(args) == 3 && args[0].kind == calcBool && args[1].kind == calcNumber && args[2].kind == calcNumber
	case "min", "max", "first":
		good = all(calcNumber, 2)
	case "abs", "sum", "average":
		good = len(args) == 1 && all(calcNumber, 1)
	case "round":
		good = all(calcNumber, 1) && (len(args) == 1 || len(args) == 2 && args[1].op == "num" && len(args[1].num) == 1 && args[1].num <= "6")
	case "days":
		good = len(args) == 2 && all(calcDate, 2)
	case "today", "done":
		good = len(args) == 0
	case "empty":
		good = len(args) == 1 && args[0].op == "ref"
	case "and", "or":
		good = all(calcBool, 2)
	case "not":
		good = len(args) == 1 && all(calcBool, 1)
	case "count":
		good = len(args) == 0 || len(args) == 1 && all(calcBool, 1)
	}
	if !good {
		return nil, fmt.Errorf("write %s", f.usage)
	}
	if overChildren(name) && slices.ContainsFunc(args, readsChildren) {
		return nil, fmt.Errorf("sum, average and count cannot be inside each other")
	}
	return p.node(name, f.gives, args...)
}

func readsChildren(n *calcNode) bool {
	return overChildren(n.op) || slices.ContainsFunc(n.args, readsChildren)
}

// sql compiles a part for the issue under a table alias. Nothing a person
// wrote is in it: numbers were read as numbers and fields are IDs. sees
// limits child issues to the ones the reader may see.
func (n *calcNode) sql(alias string, sees func(string) string) string {
	at := func(i int) string { return n.args[i].sql(alias, sees) }
	list := func(sep string) string {
		out := []string{}
		for i := range n.args {
			out = append(out, at(i))
		}
		return "(" + strings.Join(out, sep) + ")"
	}
	kids := func(value string) string {
		return "(SELECT " + value + " FROM work_issues kid WHERE kid.tenant_id=" + alias + ".tenant_id AND kid.parent_id=" + alias + ".id AND kid.deleted_at IS NULL AND " + sees("kid") + ")"
	}
	switch n.op {
	case "num":
		return n.num + "::numeric"
	case "ref":
		return strings.ReplaceAll(n.ref.sql, "@", alias)
	case "neg":
		return "(-" + at(0) + ")"
	case "+", "-", "*", "=", ">", "<", ">=", "<=":
		return "(" + at(0) + n.op + " " + at(1) + ")"
	case "!=":
		return "(" + at(0) + "<>" + at(1) + ")"
	case "/":
		return "(" + at(0) + "/NULLIF(" + at(1) + ",0))"
	case "if":
		return "(CASE WHEN " + at(0) + " THEN " + at(1) + " ELSE " + at(2) + " END)"
	case "min":
		return "LEAST" + list(",")
	case "max":
		return "GREATEST" + list(",")
	case "first":
		return "COALESCE" + list(",")
	case "abs":
		return "abs(" + at(0) + ")"
	case "round":
		if len(n.args) == 1 {
			return "round(" + at(0) + ")"
		}
		return "round(" + at(0) + "," + n.args[1].num + ")"
	case "days":
		return "(extract(epoch FROM (" + at(1) + "-" + at(0) + "))::numeric/86400)"
	case "today":
		return "date_trunc('day',now() AT TIME ZONE 'UTC')"
	case "done":
		return "EXISTS(SELECT 1 FROM work_statuses ws WHERE ws.tenant_id=" + alias + ".tenant_id AND ws.id=" + alias + ".status_id AND ws.category='done')"
	case "empty":
		return "(" + at(0) + " IS NULL)"
	case "and":
		return list(" AND ")
	case "or":
		return list(" OR ")
	case "not":
		return "(NOT " + at(0) + ")"
	case "sum":
		return kids("COALESCE(sum(" + n.args[0].sql("kid", sees) + "),0)")
	case "average":
		return kids("avg(" + n.args[0].sql("kid", sees) + ")")
	case "count":
		if len(n.args) == 0 {
			return kids("count(*)::numeric")
		}
		return kids("(count(*) FILTER (WHERE " + n.args[0].sql("kid", sees) + "))::numeric")
	}
	return "NULL::numeric"
}

// calcSQL is a calculated field's value for issue i, or no value when its
// formula cannot be read any more. A result too large to mean anything is
// none.
func calcSQL(f Field, fields []Field, sees func(string) string) string {
	n, _, err := readFormula(f, fields)
	if err != nil {
		return "NULL::float8"
	}
	return "(SELECT CASE WHEN abs(q.v)<1e15 THEN round(q.v,4)::float8 END FROM (SELECT " + n.sql("i", sees) + " AS v) q)"
}

// readFormula parses a field's formula, whose fields may be written by name
// or as cf: and an ID, and answers it with IDs, as it is stored.
func readFormula(f Field, fields []Field) (*calcNode, string, error) {
	stored := f.formula
	n, err := parseFormula(f.formula, func(name string) (calcRef, error) {
		if x, ok := calcSystem[strings.ToLower(name)]; ok {
			return x, nil
		}
		found, own := []Field{}, []Field{}
		id, byID := strings.CutPrefix(name, "cf:")
		for _, x := range fields {
			switch {
			case byID && x.ID == id, !byID && !x.Archived && strings.EqualFold(x.Name, name) && (x.OwnerID == "" || x.OwnerID == f.OwnerID):
				found = append(found, x)
				if x.OwnerID != "" {
					own = append(own, x)
				}
			}
		}
		if len(own) == 1 {
			found = own
		}
		if len(found) == 0 || found[0].OwnerID != "" && found[0].OwnerID != f.OwnerID {
			return calcRef{}, fmt.Errorf("there is no field {%s}", Cut(name, 80))
		}
		if len(found) > 1 {
			return calcRef{}, fmt.Errorf("several fields are called {%s}; rename one", Cut(name, 80))
		}
		ref, ok := calcCustom(found[0])
		if !ok {
			return ref, fmt.Errorf("{%s} is not a number, amount, duration or date", Cut(name, 80))
		}
		if !byID {
			stored = strings.ReplaceAll(stored, "{"+name+"}", "{cf:"+found[0].ID+"}")
		}
		return ref, nil
	})
	return n, stored, err
}

// checkFormula reads a formula as someone wrote it and answers it as
// stored, once the database has worked it out on an issue.
func (m *Module) checkFormula(ctx context.Context, in FieldInput) (string, error) {
	in.Formula = strings.TrimSpace(in.Formula)
	if in.Formula == "" || len(in.Formula) > maxFormula {
		return "", refuse(400, "A calculated field needs a formula of at most "+strconv.Itoa(maxFormula)+" characters")
	}
	fields, err := m.fields(ctx)
	if err != nil {
		return "", err
	}
	f := Field{Name: in.Name, Type: in.Type, OwnerID: in.OwnerID, formula: tidyRefs(in.Formula)}
	n, stored, err := readFormula(f, fields)
	if err != nil {
		return "", refuse(400, "Formula: "+err.Error())
	}
	var v *float64
	err = m.DB.QueryRow(ctx, `SELECT `+n.sql("i", func(string) string { return "true" })+`::float8 FROM work_issues i WHERE i.tenant_id=$1 LIMIT 1`, tenantOf(ctx)).Scan(&v)
	if err != nil && err != pgx.ErrNoRows {
		return "", refuse(400, "Formula: it cannot be worked out; try a simpler one")
	}
	return stored, nil
}

// tidyRefs drops the spaces inside braces, so each name is written one way.
func tidyRefs(s string) string {
	var b strings.Builder
	for {
		i := strings.IndexByte(s, '{')
		j := strings.IndexByte(s, '}')
		if i < 0 || j < i {
			b.WriteString(s)
			return b.String()
		}
		b.WriteString(s[:i] + "{" + strings.TrimSpace(s[i+1:j]) + "}")
		s = s[j+1:]
	}
}

// finishFields writes formulas with the fields' names as they are now, and
// hides a calculated field from whoever may not see what it reads.
func finishFields(list []Field) {
	for i := range list {
		f := &list[i]
		if f.Type != "calculated" {
			continue
		}
		f.Formula = f.formula
		for _, x := range list {
			ref := "{cf:" + x.ID + "}"
			if !strings.Contains(f.formula, ref) {
				continue
			}
			if x.ViewAccess == "administer" {
				f.ViewAccess = "administer"
			}
			same := 0
			for _, y := range list {
				if strings.EqualFold(x.Name, y.Name) && !y.Archived && (y.OwnerID == "" || y.OwnerID == f.OwnerID) {
					same++
				}
			}
			if _, system := calcSystem[strings.ToLower(x.Name)]; same == 1 && !system && !x.Archived && !strings.ContainsAny(x.Name, "{}") {
				f.Formula = strings.ReplaceAll(f.Formula, ref, "{"+x.Name+"}")
			}
		}
	}
}

// calculate works out calculated fields for issues: by issue, then field.
func (m *Module) calculate(ctx context.Context, v Viewer, fields []Field, want func(Field) bool, ids []string) (map[string]map[string]json.RawMessage, error) {
	out := map[string]map[string]json.RawMessage{}
	kin, err := m.kin(ctx, v)
	if err != nil {
		return nil, err
	}
	cols, of := []string{"i.id::text", "i.project_id::text", "i.type_id::text"}, []Field{}
	for _, f := range fields {
		if f.Type == "calculated" && !f.Archived && want(f) {
			cols, of = append(cols, calcSQL(f, fields, kin)), append(of, f)
		}
	}
	if len(of) == 0 {
		return out, nil
	}
	rows, err := m.DB.Query(ctx, `SELECT `+strings.Join(cols, ",")+` FROM work_issues i WHERE i.tenant_id=$1 AND i.id=ANY($2::uuid[])`, tenantOf(ctx), ids)
	if err != nil {
		return nil, err
	}
	var id, project, typeID string
	values := make([]*float64, len(of))
	into := []any{&id, &project, &typeID}
	for i := range values {
		into = append(into, &values[i])
	}
	_, err = pgx.ForEachRow(rows, into, func() error {
		for i, f := range of {
			if values[i] == nil || !f.appliesTo(project, typeID) {
				continue
			}
			if out[id] == nil {
				out[id] = map[string]json.RawMessage{}
			}
			out[id][f.ID], _ = json.Marshal(*values[i])
		}
		return nil
	})
	return out, err
}
