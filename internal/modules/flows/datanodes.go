package flows

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"strings"
)

// Data nodes reshape items in Core: they never leave the run.

func init() {
	for _, t := range []NodeType{setNode{}, filterNode{}, sortNode{}, limitNode{}, dedupeNode{}, summarizeNode{}} {
		registerNode(t)
	}
}

// --- Field paths ---------------------------------------------------------

// fieldNames reads a fieldList parameter: a list, or names separated by
// commas.
func fieldNames(v any) []string {
	var out []string
	switch x := v.(type) {
	case []any:
		for _, e := range x {
			if s := strings.TrimSpace(str(e)); s != "" {
				out = append(out, s)
			}
		}
	case string:
		for _, s := range strings.Split(x, ",") {
			if s = strings.TrimSpace(s); s != "" {
				out = append(out, s)
			}
		}
	}
	return out
}

// getField reads a field: a dotted path when dots is set, else a key.
func getField(j map[string]any, name string, dots bool) (any, bool) {
	if !dots {
		v, ok := j[name]
		return v, ok
	}
	return lookup(j, name)
}

// setField sets a field in j, copying the objects on its path so that no
// other item sees the change.
func setField(j map[string]any, name string, v any, dots bool) {
	if !dots {
		j[name] = v
		return
	}
	parts := strings.Split(name, ".")
	cur := j
	for _, p := range parts[:len(parts)-1] {
		next, ok := cur[p].(map[string]any)
		cp := make(map[string]any, len(next)+1)
		if ok {
			for k, e := range next {
				cp[k] = e
			}
		}
		cur[p] = cp
		cur = cp
	}
	cur[parts[len(parts)-1]] = v
}

// deleteField removes a field, copying the objects on its path.
func deleteField(j map[string]any, name string, dots bool) {
	if !dots || !strings.Contains(name, ".") {
		delete(j, name)
		return
	}
	parts := strings.Split(name, ".")
	cur := j
	for _, p := range parts[:len(parts)-1] {
		next, ok := cur[p].(map[string]any)
		if !ok {
			return
		}
		cp := make(map[string]any, len(next))
		for k, e := range next {
			cp[k] = e
		}
		cur[p] = cp
		cur = cp
	}
	delete(cur, parts[len(parts)-1])
}

// pick copies the named fields of j into a new object.
func pick(j map[string]any, names []string, dots bool) map[string]any {
	out := map[string]any{}
	for _, f := range names {
		if v, ok := getField(j, f, dots); ok {
			setField(out, f, v, dots)
		}
	}
	return out
}

// without copies j without the named fields.
func without(j map[string]any, names []string, dots bool) map[string]any {
	out := make(map[string]any, len(j))
	for k, v := range j {
		out[k] = v
	}
	for _, f := range names {
		deleteField(out, f, dots)
	}
	return out
}

func boolParam(n *Node, name string, def bool) bool {
	if b, ok := n.Parameters[name].(bool); ok {
		return b
	}
	return def
}

func checkOption(n *Node, name string, options []string, problem func(string, ...any)) {
	if v := paramString(n, name); v != "" && !slices.Contains(options, v) {
		problem("%s is one of %s, not %q", name, strings.Join(options, ", "), v)
	}
}

func optionOr(n *Node, name, def string) string {
	if v := paramString(n, name); v != "" {
		return v
	}
	return def
}

// --- Split Out -----------------------------------------------------------

// splitOutNode turns a list into items.
type splitOutNode struct{}

func (splitOutNode) Spec() NodeSpec {
	return NodeSpec{Type: "core.splitOut", Version: 1, Title: "Split Out", Group: "data", Mode: "once", Icon: "ungroup", Docs: "flow-nodes/split-out.md",
		Description: "Turns a list into one item per entry: objects as they are, other values as {value}.",
		Parameters: []ParamSpec{
			{Name: "field", Label: "Field to split out", Type: "string", Description: "The field that holds the list, such as users or data.users. Or give a list expression."},
			{Name: "list", Label: "List", Type: "expression", Description: "An expression for the list, such as {{ $json.users }}, used when no field is named."},
			{Name: "include", Label: "Include", Type: "options", Options: []string{"none", "all", "selected"}, Default: "none", Description: "The item's other fields to copy onto each new item."},
			{Name: "includeFields", Label: "Fields to include", Type: "fieldList", ShowWhen: show("include", "selected")},
			{Name: "as", Label: "Put values in", Type: "string", Default: "value", Description: "The field for entries that are not objects."},
			{Name: "withIndex", Label: "Include the index", Type: "boolean", Description: "Every item is {value, index}."},
		}}
}
func (splitOutNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }
func (splitOutNode) Check(n *Node, problem func(string, ...any)) {
	if paramString(n, "list") == "" && paramString(n, "field") == "" {
		problem("name the field to split out, or give the list")
	}
	checkOption(n, "include", []string{"none", "all", "selected"}, problem)
}
func (splitOutNode) Run(_ context.Context, c *NodeCall) ([][]Item, error) {
	withIndex, _ := c.Node.Parameters["withIndex"].(bool)
	field := paramString(c.Node, "field")
	as := optionOr(c.Node, "as", "value")
	include := optionOr(c.Node, "include", "none")
	inputs := c.input0()
	if len(inputs) == 0 {
		inputs = []Item{{JSON: map[string]any{}}}
	}
	out := []Item{}
	for i, src := range inputs {
		var v any
		if field != "" {
			v, _ = lookup(src.JSON, field)
		} else {
			var err error
			if v, err = c.Eval(paramString(c.Node, "list"), i); err != nil {
				return nil, err
			}
		}
		list, ok := v.([]any)
		if !ok {
			switch {
			case v == nil:
				list = []any{}
			case field != "":
				// A single value splits into one item.
				list = []any{v}
			default:
				return nil, fmt.Errorf("the list is %s, not a list", describe(v))
			}
		}
		var base map[string]any
		switch include {
		case "all":
			base = src.JSON
			if field != "" {
				base = without(src.JSON, []string{field}, true)
			}
		case "selected":
			base = pick(src.JSON, fieldNames(c.Node.Parameters["includeFields"]), true)
		}
		for k, e := range list {
			it := Item{PairedItem: []Pair{{Item: i}}, JSON: map[string]any{}}
			for key, val := range base {
				it.JSON[key] = val
			}
			obj, isObj := e.(map[string]any)
			switch {
			case withIndex:
				it.JSON[as] = e
				it.JSON["index"] = k
			case isObj:
				for key, val := range obj {
					it.JSON[key] = val
				}
			default:
				it.JSON[as] = e
			}
			out = append(out, it)
		}
	}
	return one(out), nil
}

// --- Aggregate -----------------------------------------------------------

// aggregateNode gathers items into one.
type aggregateNode struct{}

func (aggregateNode) Spec() NodeSpec {
	return NodeSpec{Type: "core.aggregate", Version: 1, Title: "Aggregate", Group: "data", Mode: "once", Icon: "group", Docs: "flow-nodes/aggregate.md",
		Description: "Gathers items into one: every item's JSON as a list, or one list per field.",
		Parameters: []ParamSpec{
			{Name: "mode", Label: "Aggregate", Type: "options", Options: []string{"all", "fields"}, Default: "all", Description: "All item data into one list, or individual fields into lists."},
			{Name: "field", Label: "Put the list in", Type: "string", Default: "items", ShowWhen: show("mode", "all")},
			{Name: "fields", Label: "Fields", Type: "list", ShowWhen: show("mode", "fields"), Description: "Each field becomes a list of its values, under its own name or a new one.",
				Fields: []ParamSpec{{Name: "field", Label: "Field", Type: "string", Required: true}, {Name: "as", Label: "Rename to", Type: "string"}}},
			{Name: "keepEmpty", Label: "Keep empty values", Type: "boolean", Default: false, ShowWhen: show("mode", "fields"), Description: "Include items where the field is missing or empty, as null."},
			{Name: "mergeLists", Label: "Merge lists", Type: "boolean", Default: false, ShowWhen: show("mode", "fields"), Description: "When a field holds a list, add its entries rather than the list."},
		}}
}
func (aggregateNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }
func (aggregateNode) Check(n *Node, problem func(string, ...any)) {
	checkOption(n, "mode", []string{"all", "fields"}, problem)
	if paramString(n, "mode") == "fields" {
		rows := listRows(n.Parameters["fields"])
		if len(rows) == 0 {
			problem("name at least one field to aggregate")
		}
		for i, r := range rows {
			if str(r["field"]) == "" {
				problem("field %d: name the field", i+1)
			}
		}
	}
}
func (aggregateNode) Run(_ context.Context, c *NodeCall) ([][]Item, error) {
	in := c.input0()
	pairs := make([]Pair, len(in))
	for i := range in {
		pairs[i] = Pair{Item: i}
	}
	// A converted loop's result: every iteration's.
	if paramString(c.Node, "legacyResult") == "list" {
		c.legacy(c.r.legacyList(c.Node, in))
	}
	if paramString(c.Node, "mode") != "fields" {
		field := paramString(c.Node, "field")
		if field == "" {
			field = "items"
		}
		return one([]Item{{JSON: map[string]any{field: jsonOf(in)}, PairedItem: pairs}}), nil
	}
	keepEmpty := boolParam(c.Node, "keepEmpty", false)
	merge := boolParam(c.Node, "mergeLists", false)
	out := map[string]any{}
	for _, r := range listRows(c.Node.Parameters["fields"]) {
		field := str(r["field"])
		as := str(r["as"])
		if as == "" {
			as = field
		}
		list := []any{}
		for _, it := range in {
			v, ok := lookup(it.JSON, field)
			if !ok || isEmpty(v) {
				if keepEmpty {
					list = append(list, nil)
				}
				continue
			}
			if l, isList := v.([]any); isList && merge {
				list = append(list, l...)
				continue
			}
			list = append(list, v)
		}
		setField(out, as, list, true)
	}
	return one([]Item{{JSON: out, PairedItem: pairs}}), nil
}

// listRows reads a list parameter's rows.
func listRows(v any) []map[string]any {
	list, _ := v.([]any)
	out := []map[string]any{}
	for _, e := range list {
		if m, ok := e.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

// --- Edit Fields ---------------------------------------------------------

// setNode sets, changes and removes fields.
type setNode struct{}

var setTypes = []string{"auto", "string", "number", "boolean", "array", "object"}

func (setNode) Spec() NodeSpec {
	return NodeSpec{Type: "core.set", Version: 1, Title: "Edit Fields", Group: "data", Mode: "once", Icon: "pencil", Docs: "flow-nodes/edit-fields.md",
		Description: "Sets fields on each item, by name and value or from a JSON expression, and keeps all, some or none of the others.",
		Parameters: []ParamSpec{
			{Name: "mode", Label: "Mode", Type: "options", Options: []string{"manual", "json"}, Default: "manual"},
			{Name: "fields", Label: "Fields to set", Type: "fields", ShowWhen: show("mode", "manual"),
				Description: "Each field has a name (data.total sets a nested field), a type and a value or expression.",
				Fields: []ParamSpec{
					{Name: "name", Label: "Name", Type: "string", Required: true},
					{Name: "type", Label: "Type", Type: "options", Options: setTypes, Default: "auto"},
					{Name: "value", Label: "Value", Type: "string"},
				}},
			{Name: "json", Label: "JSON", Type: "expression", ShowWhen: show("mode", "json"), Description: "An expression giving an object, such as {{ { id: $json.id, total: $json.a + $json.b } }}."},
			{Name: "include", Label: "Keep other fields", Type: "options", Options: []string{"all", "none", "selected", "except"}, Default: "all"},
			{Name: "includeFields", Label: "Fields", Type: "fieldList", ShowWhen: show("include", []string{"selected", "except"})},
			{Name: "dotNotation", Label: "Read dots as nested fields", Type: "boolean", Default: true},
			{Name: "keepBinary", Label: "Keep binary data", Type: "boolean", Default: true},
		}}
}
func (setNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }
func (setNode) Check(n *Node, problem func(string, ...any)) {
	checkOption(n, "mode", []string{"manual", "json"}, problem)
	checkOption(n, "include", []string{"all", "none", "selected", "except"}, problem)
	if paramString(n, "mode") == "json" {
		if !strings.Contains(paramString(n, "json"), "{{") {
			problem("write the JSON as an expression")
		}
		return
	}
	for i, r := range listRows(n.Parameters["fields"]) {
		if strings.TrimSpace(str(r["name"])) == "" {
			problem("field %d: give it a name", i+1)
		}
		if t := str(r["type"]); t != "" && !slices.Contains(setTypes, t) {
			problem("field %d: unknown type %q", i+1, t)
		}
	}
}

// convert turns a value into a field type.
func convert(v any, typ string) (any, error) {
	switch typ {
	case "", "auto":
		return v, nil
	case "string":
		return str(v), nil
	case "number":
		if v == nil || v == "" {
			return nil, nil
		}
		return asNumber(v, true)
	case "boolean":
		return asBool(v, true)
	case "array", "object":
		if s, ok := v.(string); ok {
			var parsed any
			if err := json.Unmarshal([]byte(s), &parsed); err != nil {
				return nil, fmt.Errorf("the text is not a JSON %s", typ)
			}
			v = parsed
		}
		if _, ok := v.([]any); ok && typ == "array" {
			return v, nil
		}
		if _, ok := v.(map[string]any); ok && typ == "object" {
			return v, nil
		}
		return nil, fmt.Errorf("%s is not an %s", describe(v), map[string]string{"array": "list", "object": "object"}[typ])
	}
	return nil, fmt.Errorf("unknown type %q", typ)
}

func (setNode) Run(_ context.Context, c *NodeCall) ([][]Item, error) {
	n := c.Node
	dots := boolParam(n, "dotNotation", true)
	keepBinary := boolParam(n, "keepBinary", true)
	include := optionOr(n, "include", "all")
	names := fieldNames(n.Parameters["includeFields"])
	in := c.input0()
	out := make([]Item, 0, len(in))
	for i, it := range in {
		var j map[string]any
		switch include {
		case "all":
			j = without(it.JSON, nil, dots)
		case "none":
			j = map[string]any{}
		case "selected":
			j = pick(it.JSON, names, dots)
		case "except":
			j = without(it.JSON, names, dots)
		}
		p, err := c.ParamsFor(i)
		if err != nil {
			return nil, fmt.Errorf("item %d: %w", i, err)
		}
		if paramString(n, "mode") == "json" {
			obj, ok := p["json"].(map[string]any)
			if !ok {
				if s, isText := p["json"].(string); isText && json.Unmarshal([]byte(s), &obj) == nil && obj != nil {
					ok = true
				}
			}
			if !ok {
				return nil, fmt.Errorf("item %d: the JSON is %s, not an object", i, describe(p["json"]))
			}
			for k, v := range obj {
				j[k] = v
			}
		} else {
			for k, r := range listRows(p["fields"]) {
				name := strings.TrimSpace(str(r["name"]))
				v, err := convert(r["value"], str(r["type"]))
				if err != nil {
					return nil, fmt.Errorf("item %d, field %s: %w", i, name, err)
				}
				if name == "" {
					return nil, fmt.Errorf("field %d has no name", k+1)
				}
				setField(j, name, v, dots)
			}
		}
		o := Item{JSON: j, PairedItem: []Pair{{Item: i}}}
		if keepBinary {
			o.Binary = it.Binary
		}
		out = append(out, o)
	}
	return one(out), nil
}

// --- Filter --------------------------------------------------------------

// filterNode keeps the items that pass a test.
type filterNode struct{}

func (filterNode) Spec() NodeSpec {
	return NodeSpec{Type: "core.filter", Version: 1, Title: "Filter", Group: "data", Mode: "once", Icon: "filter", Docs: "flow-nodes/filter.md",
		Description: "Keeps the items that meet conditions or an expression; the others are dropped or sent to a Discarded output.",
		Parameters: []ParamSpec{
			{Name: "mode", Label: "Test with", Type: "options", Options: []string{"conditions", "expression"}, Default: "conditions"},
			conditionsSpec("conditions", "Conditions", show("mode", "conditions")),
			{Name: "condition", Label: "Condition", Type: "expression", ShowWhen: show("mode", "expression"), Description: "An expression such as {{ $json.count > 0 }}."},
			{Name: "discarded", Label: "Discarded output", Type: "boolean", Default: false, Description: "Send items that fail the test to a second output."},
		}}
}
func (filterNode) Ports(n *Node) ([]string, []string) {
	if boolParam(n, "discarded", false) {
		return mainHandle, []string{"kept", "discarded"}
	}
	return mainHandle, []string{"kept"}
}
func (filterNode) Check(n *Node, problem func(string, ...any)) { checkTest(n, problem) }
func (filterNode) Run(_ context.Context, c *NodeCall) ([][]Item, error) {
	kept, dropped := []Item{}, []Item{}
	for i, it := range c.input0() {
		ok, err := c.passes(i)
		if err != nil {
			return nil, fmt.Errorf("item %d: %w", i, err)
		}
		it.PairedItem = []Pair{{Item: i}}
		if ok {
			kept = append(kept, it)
		} else {
			dropped = append(dropped, it)
		}
	}
	if boolParam(c.Node, "discarded", false) {
		return [][]Item{kept, dropped}, nil
	}
	if len(dropped) > 0 {
		c.r.note(c.Path, fmt.Sprintf("kept %d of %d items", len(kept), len(kept)+len(dropped)))
	}
	return one(kept), nil
}

// --- Sort ----------------------------------------------------------------

type sortNode struct{}

func (sortNode) Spec() NodeSpec {
	return NodeSpec{Type: "core.sort", Version: 1, Title: "Sort", Group: "data", Mode: "once", Icon: "arrow-down-wide-narrow", Docs: "flow-nodes/sort.md",
		Description: "Sorts items by fields, by an expression, or randomly.",
		Parameters: []ParamSpec{
			{Name: "type", Label: "Sort", Type: "options", Options: []string{"fields", "expression", "random"}, Default: "fields"},
			{Name: "sortFields", Label: "Fields", Type: "sortFields", ShowWhen: show("type", "fields"), Description: "Sort by the first field, then the next for ties.",
				Fields: []ParamSpec{{Name: "field", Label: "Field", Type: "string", Required: true}, {Name: "order", Label: "Order", Type: "options", Options: []string{"ascending", "descending"}, Default: "ascending"}}},
			{Name: "key", Label: "Sort key", Type: "expression", ShowWhen: show("type", "expression"), Description: "An expression giving each item's key, such as {{ $json.name.toLowerCase() }}."},
			{Name: "descending", Label: "Descending", Type: "boolean", ShowWhen: show("type", "expression")},
			{Name: "ignoreCase", Label: "Ignore case", Type: "boolean", Default: false, ShowWhen: show("type", "fields")},
		}}
}
func (sortNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }
func (sortNode) Check(n *Node, problem func(string, ...any)) {
	checkOption(n, "type", []string{"fields", "expression", "random"}, problem)
	switch optionOr(n, "type", "fields") {
	case "fields":
		rows := listRows(n.Parameters["sortFields"])
		if len(rows) == 0 {
			problem("name a field to sort by")
		}
		for i, r := range rows {
			if str(r["field"]) == "" {
				problem("sort field %d: name the field", i+1)
			}
			if o := str(r["order"]); o != "" && o != "ascending" && o != "descending" {
				problem("sort field %d: sort ascending or descending", i+1)
			}
		}
	case "expression":
		if !strings.Contains(paramString(n, "key"), "{{") {
			problem("write the sort key as an expression")
		}
	}
}

// typeRank orders values of different JSON types: numbers, text,
// true/false, lists, objects, then nothing.
func typeRank(v any) int {
	switch v.(type) {
	case float64, int, int64:
		return 0
	case string:
		return 1
	case bool:
		return 2
	case []any:
		return 3
	case map[string]any:
		return 4
	}
	return 5
}

// compareValues orders two JSON values; nothing sorts last.
func compareValues(a, b any, ignoreCase bool) int {
	ra, rb := typeRank(a), typeRank(b)
	if ra != rb {
		return cmp.Compare(ra, rb)
	}
	switch x := a.(type) {
	case string:
		y := b.(string)
		if ignoreCase {
			return strings.Compare(strings.ToLower(x), strings.ToLower(y))
		}
		return strings.Compare(x, y)
	case bool:
		y := b.(bool)
		switch {
		case x == y:
			return 0
		case !x:
			return -1
		}
		return 1
	case nil:
		return 0
	}
	if fa, ok := num(a); ok {
		fb, _ := num(b)
		return cmp.Compare(fa, fb)
	}
	return strings.Compare(str(a), str(b))
}

func (sortNode) Run(_ context.Context, c *NodeCall) ([][]Item, error) {
	in := c.input0()
	order := make([]int, len(in))
	for i := range order {
		order[i] = i
	}
	switch optionOr(c.Node, "type", "fields") {
	case "random":
		rand.Shuffle(len(order), func(i, j int) { order[i], order[j] = order[j], order[i] })
	case "expression":
		keys := make([]any, len(in))
		for i := range in {
			v, err := c.Eval(paramString(c.Node, "key"), i)
			if err != nil {
				return nil, fmt.Errorf("item %d: %w", i, err)
			}
			keys[i] = v
		}
		desc := boolParam(c.Node, "descending", false)
		slices.SortStableFunc(order, func(a, b int) int {
			r := compareValues(keys[a], keys[b], false)
			if desc && keys[a] != nil && keys[b] != nil {
				r = -r
			}
			return r
		})
	default:
		rows := listRows(c.Node.Parameters["sortFields"])
		ignoreCase := boolParam(c.Node, "ignoreCase", false)
		slices.SortStableFunc(order, func(a, b int) int {
			for _, r := range rows {
				va, _ := lookup(in[a].JSON, str(r["field"]))
				vb, _ := lookup(in[b].JSON, str(r["field"]))
				res := compareValues(va, vb, ignoreCase)
				// Missing values stay last either way.
				if str(r["order"]) == "descending" && va != nil && vb != nil {
					res = -res
				}
				if res != 0 {
					return res
				}
			}
			return 0
		})
	}
	out := make([]Item, len(in))
	for k, i := range order {
		out[k] = in[i]
		out[k].PairedItem = []Pair{{Item: i}}
	}
	return one(out), nil
}

// --- Limit ---------------------------------------------------------------

type limitNode struct{}

func (limitNode) Spec() NodeSpec {
	return NodeSpec{Type: "core.limit", Version: 1, Title: "Limit", Group: "data", Mode: "once", Icon: "list-end", Docs: "flow-nodes/limit.md",
		Description: "Keeps the first or the last items, up to a number.",
		Parameters: []ParamSpec{
			{Name: "maxItems", Label: "Max items", Type: "number", Default: 1, Required: true},
			{Name: "keep", Label: "Keep", Type: "options", Options: []string{"first", "last"}, Default: "first"},
		}}
}
func (limitNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }
func (limitNode) Check(n *Node, problem func(string, ...any)) {
	if v, ok := n.Parameters["maxItems"].(float64); ok && (v < 0 || v != math.Trunc(v)) {
		problem("keep a whole number of items, 0 or more")
	}
	checkOption(n, "keep", []string{"first", "last"}, problem)
}
func (limitNode) Run(_ context.Context, c *NodeCall) ([][]Item, error) {
	p, err := c.Params()
	if err != nil {
		return nil, err
	}
	k, ok := num(p["maxItems"])
	if !ok || k < 0 {
		return nil, fmt.Errorf("max items is %s; give a number, 0 or more", describe(p["maxItems"]))
	}
	in := c.input0()
	n := min(int(k), len(in))
	start := 0
	if paramString(c.Node, "keep") == "last" {
		start = len(in) - n
	}
	out := make([]Item, n)
	for i := range out {
		out[i] = in[start+i]
		out[i].PairedItem = []Pair{{Item: start + i}}
	}
	return one(out), nil
}

// --- Remove Duplicates ---------------------------------------------------

type dedupeNode struct{}

func (dedupeNode) Spec() NodeSpec {
	return NodeSpec{Type: "core.dedupe", Version: 1, Title: "Remove Duplicates", Group: "data", Mode: "once", Icon: "copy-minus", Docs: "flow-nodes/remove-duplicates.md",
		Description: "Keeps the first of the items that are the same in every field, the chosen fields, or all but some fields.",
		Parameters: []ParamSpec{
			{Name: "compare", Label: "Compare", Type: "options", Options: []string{"all", "selected", "except"}, Default: "all"},
			{Name: "fields", Label: "Fields", Type: "fieldList", ShowWhen: show("compare", []string{"selected", "except"})},
		}}
}
func (dedupeNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }
func (dedupeNode) Check(n *Node, problem func(string, ...any)) {
	checkOption(n, "compare", []string{"all", "selected", "except"}, problem)
	if c := paramString(n, "compare"); (c == "selected" || c == "except") && len(fieldNames(n.Parameters["fields"])) == 0 {
		problem("name the fields to compare")
	}
}
func (dedupeNode) Run(_ context.Context, c *NodeCall) ([][]Item, error) {
	compare := optionOr(c.Node, "compare", "all")
	names := fieldNames(c.Node.Parameters["fields"])
	seen := map[string]bool{}
	out := []Item{}
	for i, it := range c.input0() {
		var key any = it.JSON
		switch compare {
		case "selected":
			vals := make([]any, len(names))
			for k, f := range names {
				vals[k], _ = lookup(it.JSON, f)
			}
			key = vals
		case "except":
			key = without(it.JSON, names, true)
		}
		// Marshalling sorts object keys, so equal objects give equal keys.
		b, _ := json.Marshal(key)
		if seen[string(b)] {
			continue
		}
		seen[string(b)] = true
		it.PairedItem = []Pair{{Item: i}}
		out = append(out, it)
	}
	if removed := len(c.input0()) - len(out); removed > 0 {
		c.r.note(c.Path, fmt.Sprintf("removed %d duplicates", removed))
	}
	return one(out), nil
}

// --- Summarize -----------------------------------------------------------

type summarizeNode struct{}

var summarizeOps = []string{"count", "countUnique", "sum", "average", "min", "max", "concatenate", "append", "appendUnique", "first", "last"}

func (summarizeNode) Spec() NodeSpec {
	return NodeSpec{Type: "core.summarize", Version: 1, Title: "Summarize", Group: "data", Mode: "once", Icon: "sigma", Docs: "flow-nodes/summarize.md",
		Description: "Groups items by fields and works out counts, sums, averages, minimums, maximums and lists for each group, like a pivot table.",
		Parameters: []ParamSpec{
			{Name: "groupBy", Label: "Group by", Type: "fieldList", Description: "Leave empty to summarize every item together."},
			{Name: "aggregations", Label: "Summaries", Type: "aggregations", Required: true,
				Fields: []ParamSpec{
					{Name: "operation", Label: "Operation", Type: "options", Options: summarizeOps, Default: "count"},
					{Name: "field", Label: "Field", Type: "string", Required: true},
					{Name: "as", Label: "Output field", Type: "string", Description: "Default: operation_field, such as sum_total."},
					{Name: "separator", Label: "Separator", Type: "string", Default: ", ", ShowWhen: show("operation", "concatenate")},
				}},
			{Name: "output", Label: "Output", Type: "options", Options: []string{"items", "single"}, Default: "items", Description: "One item per group, or one item with every group in a list."},
			{Name: "skipEmpty", Label: "Ignore empty values", Type: "boolean", Default: true},
		}}
}
func (summarizeNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }
func (summarizeNode) Check(n *Node, problem func(string, ...any)) {
	rows := listRows(n.Parameters["aggregations"])
	if len(rows) == 0 {
		problem("add at least one summary")
	}
	for i, r := range rows {
		op := str(r["operation"])
		if op == "" {
			op = "count"
		}
		if !slices.Contains(summarizeOps, op) {
			problem("summary %d: unknown operation %q", i+1, op)
		}
		if str(r["field"]) == "" {
			problem("summary %d: name the field", i+1)
		}
	}
	checkOption(n, "output", []string{"items", "single"}, problem)
}

func summarize(op string, vals []any, sep string) (any, error) {
	switch op {
	case "count":
		return len(vals), nil
	case "countUnique":
		seen := map[string]bool{}
		for _, v := range vals {
			seen[str(v)] = true
		}
		return len(seen), nil
	case "sum", "average", "min", "max":
		if len(vals) == 0 {
			if op == "sum" {
				return 0, nil
			}
			return nil, nil
		}
		total, lo, hi := 0.0, math.Inf(1), math.Inf(-1)
		for _, v := range vals {
			f, ok := num(v)
			if !ok {
				return nil, fmt.Errorf("%s is not a number", describe(v))
			}
			total += f
			lo, hi = min(lo, f), max(hi, f)
		}
		switch op {
		case "sum":
			return total, nil
		case "average":
			return total / float64(len(vals)), nil
		case "min":
			return lo, nil
		}
		return hi, nil
	case "concatenate":
		parts := make([]string, len(vals))
		for i, v := range vals {
			parts[i] = str(v)
		}
		return strings.Join(parts, sep), nil
	case "append":
		return append([]any{}, vals...), nil
	case "appendUnique":
		out := []any{}
		seen := map[string]bool{}
		for _, v := range vals {
			b, _ := json.Marshal(v)
			if !seen[string(b)] {
				seen[string(b)] = true
				out = append(out, v)
			}
		}
		return out, nil
	case "first":
		if len(vals) > 0 {
			return vals[0], nil
		}
		return nil, nil
	case "last":
		if len(vals) > 0 {
			return vals[len(vals)-1], nil
		}
		return nil, nil
	}
	return nil, fmt.Errorf("unknown operation %q", op)
}

func (summarizeNode) Run(_ context.Context, c *NodeCall) ([][]Item, error) {
	groupBy := fieldNames(c.Node.Parameters["groupBy"])
	rows := listRows(c.Node.Parameters["aggregations"])
	skipEmpty := boolParam(c.Node, "skipEmpty", true)
	type group struct {
		keys    []any
		members []int
	}
	var groups []*group
	index := map[string]*group{}
	in := c.input0()
	for i, it := range in {
		keys := make([]any, len(groupBy))
		for k, f := range groupBy {
			keys[k], _ = lookup(it.JSON, f)
		}
		b, _ := json.Marshal(keys)
		g := index[string(b)]
		if g == nil {
			g = &group{keys: keys}
			index[string(b)] = g
			groups = append(groups, g)
		}
		g.members = append(g.members, i)
	}
	out := []Item{}
	for _, g := range groups {
		j := map[string]any{}
		for k, f := range groupBy {
			setField(j, f, g.keys[k], true)
		}
		pairs := make([]Pair, len(g.members))
		for k, i := range g.members {
			pairs[k] = Pair{Item: i}
		}
		for _, r := range rows {
			op, field := str(r["operation"]), str(r["field"])
			if op == "" {
				op = "count"
			}
			vals := []any{}
			for _, i := range g.members {
				v, ok := lookup(in[i].JSON, field)
				if skipEmpty && (!ok || isEmpty(v)) {
					continue
				}
				vals = append(vals, v)
			}
			sep := ", "
			if s, ok := r["separator"].(string); ok {
				sep = s
			}
			v, err := summarize(op, vals, sep)
			if err != nil {
				return nil, fmt.Errorf("%s of %s: %w", op, field, err)
			}
			as := str(r["as"])
			if as == "" {
				as = op + "_" + strings.ReplaceAll(field, ".", "_")
			}
			j[as] = v
		}
		out = append(out, Item{JSON: j, PairedItem: pairs})
	}
	if paramString(c.Node, "output") == "single" {
		all := make([]Pair, len(in))
		for i := range in {
			all[i] = Pair{Item: i}
		}
		return one([]Item{{JSON: map[string]any{"groups": jsonOf(out)}, PairedItem: all}}), nil
	}
	return one(out), nil
}
