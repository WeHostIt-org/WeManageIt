package flows

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"wemanageit/internal/platform"
)

func (m *Module) registerExpressions(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/flows/expressions/helpers", m.opened(m.exprHelpers))
	mux.HandleFunc("GET /api/flows/{id}/expressions/context", m.opened(m.exprContext))
	mux.HandleFunc("POST /api/flows/{id}/expressions/evaluate", m.opened(m.exprEvaluate))
}

// ExprHelper is something expressions can use, for the editor's
// autocomplete.
type ExprHelper struct {
	// Name is what it is called: $json, $input.all, DateTime.fromISO.
	Name string `json:"name"`
	// Kind is variable, function, method or property.
	Kind string `json:"kind"`
	// Of is the type a method or property belongs to (DateTime, Duration,
	// node, $input), empty for globals.
	Of          string `json:"of,omitempty"`
	Signature   string `json:"signature,omitempty"`
	Returns     string `json:"returns,omitempty"`
	Description string `json:"description"`
	// Insert is the text the editor inserts.
	Insert string `json:"insert"`
}

func helper(kind, of, name, signature, returns, description string) ExprHelper {
	insert := name
	if of != "" {
		insert = name[strings.LastIndex(name, ".")+1:]
	}
	if kind == "function" || kind == "method" {
		insert += "()"
	}
	return ExprHelper{Name: name, Kind: kind, Of: of, Signature: signature, Returns: returns, Description: description, Insert: insert}
}

// exprHelpers is the catalogue GET /api/flows/expressions/helpers serves.
var exprHelperList = func() []ExprHelper {
	v := func(name, returns, d string) ExprHelper { return helper("variable", "", name, "", returns, d) }
	f := func(name, sig, returns, d string) ExprHelper { return helper("function", "", name, sig, returns, d) }
	mt := func(of, name, sig, returns, d string) ExprHelper {
		return helper("method", of, of+"."+name, sig, returns, d)
	}
	p := func(of, name, returns, d string) ExprHelper {
		return helper("property", of, of+"."+name, "", returns, d)
	}
	list := []ExprHelper{
		v("$json", "object", "The current item's JSON."),
		v("$binary", "object", "The current item's files, by name: id, mimeType, fileName and size."),
		v("$itemIndex", "number", "The current item's position in the input, from 0."),
		v("$input", "object", "The node's input items."),
		mt("$input", "all", "()", "Item[]", "Every input item."),
		mt("$input", "first", "()", "Item", "The first input item."),
		mt("$input", "last", "()", "Item", "The last input item."),
		p("$input", "item", "Item", "The current item."),
		f("$", `(name: string)`, "node", "An earlier node, by name: the same as $node[name]."),
		v("$node", "object", "Earlier nodes, by name: $node[\"Name\"]."),
		p("node", "item", "Item", "The item of that node the current item came from, or its first item when there is no pairing."),
		p("node", "json", "object", "The JSON of that node's item."),
		p("node", "isExecuted", "boolean", "Whether that node has run in this run."),
		mt("node", "all", "()", "Item[]", "Every item of the node's first output."),
		mt("node", "first", "()", "Item", "The node's first output item."),
		mt("node", "last", "()", "Item", "The node's last output item."),
		v("$now", "DateTime", "The current date and time, in the Flow's time zone."),
		v("$today", "DateTime", "The start of today, in the Flow's time zone."),
		v("$vars", "object", "Shared Values that are not secret, by name. Secrets are never readable from expressions."),
		v("$flow", "object", "The Flow: id, name, version, workspaceId and timezone."),
		v("$execution", "object", "The run: id, test, and mode (test or production)."),
		f("$ifEmpty", "(value, fallback)", "any", "fallback when value is undefined, null, an empty string, array or object; otherwise value."),
		v("DateTime", "object", "Dates and times in a time zone."),
		v("Duration", "object", "Lengths of time."),
	}
	for _, h := range [][4]string{
		{"now", "()", "DateTime", "Now, in the Flow's time zone."},
		{"local", "(year, month, day, hour, minute, second, millisecond, {zone})", "DateTime", "A date in the Flow's time zone, or zone."},
		{"utc", "(year, month, day, hour, minute, second, millisecond)", "DateTime", "A date in UTC."},
		{"fromISO", "(text, {zone, setZone})", "DateTime", "Reads an ISO 8601 date (2024-05-17, 2024-05-17T14:05:00Z). A space may stand for T."},
		{"fromSQL", "(text, {zone, setZone})", "DateTime", "Reads a SQL date and time (2024-05-17 14:05:00)."},
		{"fromFormat", "(text, format, {zone, setZone})", "DateTime", "Reads text in a format of the toFormat tokens."},
		{"fromHTTP", "(text, {zone})", "DateTime", "Reads an HTTP date."},
		{"fromMillis", "(milliseconds, {zone})", "DateTime", "A date from Unix milliseconds."},
		{"fromSeconds", "(seconds, {zone})", "DateTime", "A date from Unix seconds."},
		{"fromJSDate", "(date, {zone})", "DateTime", "A date from a JavaScript Date."},
		{"fromObject", "({year, month, day, hour, minute, second, millisecond}, {zone})", "DateTime", "A date from its parts; missing parts are the start of the period."},
		{"isDateTime", "(value)", "boolean", "Whether value is a DateTime."},
		{"min", "(...dates)", "DateTime", "The earliest date."},
		{"max", "(...dates)", "DateTime", "The latest date."},
		{"invalid", "(reason)", "DateTime", "An invalid date."},
	} {
		list = append(list, helper("function", "", "DateTime."+h[0], h[1], h[2], h[3]))
	}
	for _, h := range [][3]string{
		{"year", "number", "The year."}, {"month", "number", "The month, 1 to 12."}, {"day", "number", "The day of the month."},
		{"hour", "number", "The hour, 0 to 23."}, {"minute", "number", "The minute."}, {"second", "number", "The second."},
		{"millisecond", "number", "The millisecond."}, {"weekday", "number", "The day of the week, 1 (Monday) to 7 (Sunday)."},
		{"ordinal", "number", "The day of the year."}, {"quarter", "number", "The quarter, 1 to 4."},
		{"weekNumber", "number", "The ISO week number."}, {"weekYear", "number", "The ISO week's year."},
		{"daysInMonth", "number", "The days in the month."}, {"daysInYear", "number", "The days in the year."},
		{"isInLeapYear", "boolean", "Whether the year is a leap year."},
		{"monthLong", "string", "The month's name: May."}, {"monthShort", "string", "The month's short name: May, Jun."},
		{"weekdayLong", "string", "The day's name: Friday."}, {"weekdayShort", "string", "The day's short name: Fri."},
		{"zoneName", "string", "The time zone."}, {"offset", "number", "The offset from UTC, in minutes."},
		{"ts", "number", "Unix milliseconds."}, {"isValid", "boolean", "Whether the date is valid."},
		{"invalidReason", "string", "Why the date is invalid."},
	} {
		list = append(list, p("DateTime", h[0], h[1], h[2]))
	}
	for _, h := range [][4]string{
		{"plus", "({years, months, weeks, days, hours, minutes, seconds, milliseconds})", "DateTime", "Adds a duration. Days keep the time of day across summer time changes; hours add exact hours."},
		{"minus", "(duration)", "DateTime", "Subtracts a duration."},
		{"set", "({year, month, day, hour, minute, second, millisecond, weekday})", "DateTime", "Changes parts of the date."},
		{"startOf", "(unit)", "DateTime", "The start of the year, quarter, month, week (Monday), day, hour, minute or second."},
		{"endOf", "(unit)", "DateTime", "The last millisecond of the unit."},
		{"setZone", "(zone, {keepLocalTime})", "DateTime", "The same moment in another time zone: an IANA name, UTC, or UTC+2."},
		{"toUTC", "()", "DateTime", "The same moment in UTC."},
		{"toLocal", "()", "DateTime", "The same moment in the Flow's time zone."},
		{"diff", "(other, units)", "Duration", "This minus other, in the units (milliseconds by default)."},
		{"diffNow", "(units)", "Duration", "This minus now."},
		{"hasSame", "(other, unit)", "boolean", "Whether other is in the same unit (day, month and so on)."},
		{"equals", "(other)", "boolean", "Whether other is the same moment in the same zone."},
		{"toISO", "({includeOffset, suppressMilliseconds})", "string", "2024-05-17T14:05:00.000+01:00."},
		{"toISODate", "()", "string", "2024-05-17."},
		{"toISOTime", "({includeOffset, suppressMilliseconds})", "string", "14:05:00.000+01:00."},
		{"toSQL", "()", "string", "2024-05-17 14:05:00.000 +01:00."},
		{"toSQLDate", "()", "string", "2024-05-17."},
		{"toHTTP", "()", "string", "An HTTP date."},
		{"toRFC2822", "()", "string", "Fri, 17 May 2024 14:05:00 +0100."},
		{"toFormat", "(format)", "string", "Formats with tokens: yyyy yy M MM MMM MMMM d dd o E EEE EEEE H HH h hh m mm s ss S SSS a Z ZZ ZZZ z q W kkkk X x; 'quoted' text is literal."},
		{"toLocaleString", "(format)", "string", "Formats with a preset such as DateTime.DATE_MED, in US English."},
		{"toRelative", "({base, unit})", "string", "How far from now (or base): in 3 days, 2 hours ago."},
		{"toMillis", "()", "number", "Unix milliseconds."},
		{"toSeconds", "()", "number", "Unix seconds, with a fraction."},
		{"toUnixInteger", "()", "number", "Whole Unix seconds."},
		{"toJSDate", "()", "Date", "A JavaScript Date."},
		{"toObject", "()", "object", "The parts: year, month, day, hour, minute, second, millisecond."},
	} {
		list = append(list, mt("DateTime", h[0], h[1], h[2], h[3]))
	}
	for _, h := range [][4]string{
		{"fromObject", "({years, quarters, months, weeks, days, hours, minutes, seconds, milliseconds})", "Duration", "A duration from its parts."},
		{"fromMillis", "(milliseconds)", "Duration", "A duration of milliseconds."},
		{"fromISO", "(text)", "Duration", "Reads an ISO 8601 duration: P1DT2H, PT30M."},
		{"isDuration", "(value)", "boolean", "Whether value is a Duration."},
	} {
		list = append(list, helper("function", "", "Duration."+h[0], h[1], h[2], h[3]))
	}
	for _, h := range [][4]string{
		{"as", "(unit)", "number", "The whole duration in one unit; a month counts as 30 days, a year as 365."},
		{"plus", "(duration)", "Duration", "Adds a duration."},
		{"minus", "(duration)", "Duration", "Subtracts a duration."},
		{"negate", "()", "Duration", "The duration the other way."},
		{"shiftTo", "(...units)", "Duration", "Spreads the duration over the units, largest first."},
		{"rescale", "()", "Duration", "Spreads the duration over days to milliseconds, leaving out zeros."},
		{"get", "(unit)", "number", "One part of the duration."},
		{"toMillis", "()", "number", "The duration in milliseconds."},
		{"toISO", "()", "string", "P1DT2H."},
		{"toHuman", "()", "string", "1 day, 2 hours."},
		{"toObject", "()", "object", "The parts."},
	} {
		list = append(list, mt("Duration", h[0], h[1], h[2], h[3]))
	}
	return list
}()

func (m *Module) exprHelpers(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	platform.JSON(w, 200, exprHelperList)
}

// ExprField is a field expressions can read, seen in a run's items.
type ExprField struct {
	// Path is where the field is: customer.email, lines[0].sku.
	Path string `json:"path"`
	// Type is string, number, boolean, object, array or null.
	Type string `json:"type"`
	// Example is the first value seen, at most 80 characters, for values
	// that are not objects or arrays.
	Example string `json:"example,omitempty"`
	// Expression reads the field: $json.customer.email.
	Expression string `json:"expression"`
}

// ExprNode is an earlier node and the fields its output had.
type ExprNode struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Type string `json:"type"`
	// Ran is whether the run has the node's output; Pinned that its pinned
	// data stood in.
	Ran    bool        `json:"ran"`
	Pinned bool        `json:"pinned,omitempty"`
	Items  int         `json:"items"`
	Fields []ExprField `json:"fields"`
}

// ExprContext is what a node's expressions can read, for autocomplete.
type ExprContext struct {
	Node string `json:"node"`
	// Job is the run the data came from; empty when there is none.
	Job string `json:"job,omitempty"`
	// JSON are $json's fields: the node's first input in that run.
	JSON      []ExprField `json:"json"`
	Nodes     []ExprNode  `json:"nodes"`
	Vars      []string    `json:"vars"`
	Flow      []string    `json:"flow"`
	Execution []string    `json:"execution"`
}

const (
	maxContextItems  = 20
	maxContextFields = 500
	maxContextDepth  = 6
)

var identifier = regexp.MustCompile(`^[A-Za-z_$][A-Za-z0-9_$]*$`)

// fields lists the fields of items' JSON, the first value seen for each.
func fields(items []Item, base string) []ExprField {
	out := []ExprField{}
	seen := map[string]bool{}
	var walk func(v any, path, expr string, depth int)
	walk = func(v any, path, expr string, depth int) {
		if len(out) >= maxContextFields {
			return
		}
		if path != "" && !seen[path] {
			seen[path] = true
			f := ExprField{Path: path, Type: jsonType(v), Expression: expr}
			switch x := v.(type) {
			case map[string]any, []any:
			case string:
				f.Example = clip(x)
			default:
				b, _ := json.Marshal(x)
				f.Example = clip(string(b))
			}
			out = append(out, f)
		}
		if depth >= maxContextDepth {
			return
		}
		switch x := v.(type) {
		case map[string]any:
			keys := make([]string, 0, len(x))
			for k := range x {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				p, e := k, expr
				if path != "" {
					p = path + "." + k
				}
				if identifier.MatchString(k) {
					e += "." + k
				} else {
					q, _ := json.Marshal(k)
					e += "[" + string(q) + "]"
				}
				walk(x[k], p, e, depth+1)
			}
		case []any:
			if len(x) > 0 {
				walk(x[0], path+"[0]", expr+"[0]", depth+1)
			}
		}
	}
	for i, it := range items {
		if i >= maxContextItems {
			break
		}
		walk(map[string]any(it.JSON), "", base, 0)
	}
	return out
}

func jsonType(v any) string {
	switch v.(type) {
	case nil:
		return "null"
	case string:
		return "string"
	case bool:
		return "boolean"
	case float64, json.Number, int, int64:
		return "number"
	case []any:
		return "array"
	}
	return "object"
}

func clip(s string) string {
	if r := []rune(s); len(r) > 80 {
		return string(r[:79]) + "…"
	}
	return s
}

// exprRun is a Flow's graph with a run's node records, for working out
// what a node's expressions see.
func (m *Module) exprRun(ctx context.Context, f Flow, g *Graph, job string, actor platform.User) (*graphRun, error) {
	p := plan{FlowID: f.ID, Name: f.Name, Version: f.Version, WorkspaceID: f.WorkspaceID, Kind: KindGraph, Graph: g}
	if job != "" {
		var sealed string
		err := m.DB.QueryRow(ctx, `SELECT j.payload,fr.test FROM flow_runs fr JOIN jobs j ON j.id=fr.job_id WHERE fr.job_id::text=$1 AND fr.flow_id::text=$2`, job, f.ID).Scan(&sealed, &p.Test)
		if err != nil {
			return nil, errors.New("This Flow has no such run")
		}
		var ran plan
		if raw, err := m.Vault.Open(sealed); err == nil && json.Unmarshal([]byte(raw), &ran) == nil {
			p.Input = ran.Input
		}
	}
	r := newGraphRun(m, p, g, "", p.Input, &graphStore{recs: map[string]*nodeRec{}})
	r.id, r.parent, r.actor = job, job, actor
	if job != "" {
		m.loadNodeRuns(ctx, r)
	}
	return r, nil
}

// latestRun is the Flow's latest graph run with node records.
func (m *Module) latestRun(ctx context.Context, flowID string) string {
	var job string
	_ = m.DB.QueryRow(ctx, `SELECT fr.job_id::text FROM flow_runs fr JOIN jobs j ON j.id=fr.job_id
 WHERE fr.flow_id::text=$1 AND fr.kind=$2 AND EXISTS(SELECT 1 FROM flow_node_runs nr WHERE nr.job_id=fr.job_id)
 ORDER BY j.created_at DESC LIMIT 1`, flowID, KindGraph).Scan(&job)
	return job
}

// outputOf is a node's first output in the run, or its pinned data.
func (r *graphRun) outputOf(id string) (items []Item, ran, pinned bool) {
	if rec := r.rec(id); rec != nil && len(rec.outputs) > 0 {
		all := []Item{}
		for _, h := range rec.outputs {
			all = append(all, h...)
		}
		return all, true, false
	}
	if pin, ok := r.g.PinData[id]; ok {
		return pin, false, true
	}
	return nil, false, false
}

// upstream are the nodes before id, nearest first.
func (r *graphRun) upstream(id string) []*Node {
	seen := map[string]bool{id: true}
	out := []*Node{}
	queue := []string{id}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, e := range r.ins[cur] {
			if !seen[e.Source] && r.byID[e.Source] != nil {
				seen[e.Source] = true
				out = append(out, r.byID[e.Source])
				queue = append(queue, e.Source)
			}
		}
	}
	return out
}

// nodeInput is a node's first input as it ran, from the nodes before it
// (or their pinned data).
func (r *graphRun) nodeInput(n *Node) []Item {
	ins, _ := ports(n)
	out := []Item{}
	for _, e := range r.ins[n.ID] {
		if handleIndex(ins, e.TargetHandle) != 0 {
			continue
		}
		src := r.byID[e.Source]
		if src == nil {
			continue
		}
		_, outs := ports(src)
		h := handleIndex(outs, e.SourceHandle)
		if rec := r.rec(e.Source); rec != nil && h >= 0 && h < len(rec.outputs) {
			out = append(out, rec.outputs[h]...)
		} else if pin, ok := r.g.PinData[e.Source]; ok && h == 0 {
			out = append(out, pin...)
		}
	}
	return out
}

// exprTarget reads the Flow, the graph (the request's, else the saved
// one), the node and the run that a context or evaluate request names.
func (m *Module) exprTarget(w http.ResponseWriter, r *http.Request, g *Graph, node, job string) (*graphRun, *Node, bool) {
	f, err := m.load(r.Context(), "", r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Flow not found")
		return nil, nil, false
	}
	if g == nil {
		if f.Kind != KindGraph {
			platform.Error(w, 409, "This is an OpenFlow Flow; open it in the Builder first")
			return nil, nil, false
		}
		g = f.Graph
	}
	if job == "" {
		job = m.latestRun(r.Context(), f.ID)
	}
	run, err := m.exprRun(r.Context(), f, g, job, platform.CurrentUser(r))
	if err != nil {
		platform.Error(w, 404, err.Error())
		return nil, nil, false
	}
	n := run.byID[node]
	if n == nil {
		platform.Error(w, 400, "The Flow has no node "+strconv.Quote(node))
		return nil, nil, false
	}
	return run, n, true
}

func (m *Module) exprContext(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	q := r.URL.Query()
	run, n, ok := m.exprTarget(w, r, nil, q.Get("node"), q.Get("job"))
	if !ok {
		return
	}
	out := ExprContext{Node: n.ID, Job: run.id, JSON: fields(run.nodeInput(n), "$json"), Nodes: []ExprNode{},
		Flow:      []string{"id", "name", "version", "workspaceId", "timezone"},
		Execution: []string{"id", "test", "mode"}}
	for _, up := range run.upstream(n.ID) {
		items, ran, pinned := run.outputOf(up.ID)
		ref, _ := json.Marshal(up.Name)
		out.Nodes = append(out.Nodes, ExprNode{ID: up.ID, Name: up.Name, Type: up.Type, Ran: ran, Pinned: pinned, Items: len(items),
			Fields: fields(items, "$("+string(ref)+").item.json")})
	}
	names, err := m.varNames(r.Context(), run.p.WorkspaceID, run.actor.ID)
	if err != nil {
		names = []string{}
	}
	out.Vars = names
	platform.JSON(w, 200, out)
}

// ExprEvaluate previews a template for a node with a run's data.
type ExprEvaluate struct {
	Template string `json:"template"`
	Node     string `json:"node"`
	// Job is the run whose data to use; empty is the latest.
	Job string `json:"job"`
	// ItemIndex is the input item to evaluate for.
	ItemIndex int `json:"itemIndex"`
	// Graph is an unsaved graph to use instead of the saved one.
	Graph *Graph `json:"graph,omitempty"`
}

// ExprResult is a preview's value, or why there is none.
type ExprResult struct {
	Value any    `json:"value"`
	Error string `json:"error,omitempty"`
	Job   string `json:"job,omitempty"`
	// Items is how many input items the node had.
	Items int `json:"items"`
}

func (m *Module) exprEvaluate(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in ExprEvaluate
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.Graph != nil {
		if err := checkGraph(in.Graph); err != nil {
			badDefinition(w, err)
			return
		}
	}
	if err := graphExpressions.Check(in.Template); err != nil {
		platform.JSON(w, 200, ExprResult{Error: err.Error()})
		return
	}
	run, n, ok := m.exprTarget(w, r, in.Graph, in.Node, in.Job)
	if !ok {
		return
	}
	input := run.nodeInput(n)
	out := ExprResult{Job: run.id, Items: len(input)}
	item := Item{JSON: map[string]any{}}
	if in.ItemIndex < 0 || (in.ItemIndex > 0 && in.ItemIndex >= len(input)) {
		platform.Error(w, 400, fmt.Sprintf("The node had %d input items", len(input)))
		return
	}
	if in.ItemIndex < len(input) {
		item = input[in.ItemIndex]
	}
	v, err := graphExpressions.Eval(in.Template, run.exprScope(n, item, in.ItemIndex, input))
	if err != nil {
		out.Error = err.Error()
	} else {
		out.Value = v
		if run.id != "" {
			// Records are masked already; mask what the expression made too.
			b, _ := json.Marshal(v)
			masked := m.Jobs.MaskText(r.Context(), run.id, string(b))
			if json.Unmarshal([]byte(masked), &out.Value) != nil {
				out.Value = masked
			}
		}
	}
	platform.JSON(w, 200, out)
}
