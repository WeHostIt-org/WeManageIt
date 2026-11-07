package flows

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"
)

// Import of workflows exported from n8n (Automation v2 decision 7): a
// user's own exported workflow JSON becomes an unsaved graph. It is a pure
// parse; nothing runs or is fetched. Node types with a WeManageIt
// equivalent are converted through n8nImporters; the rest become disabled
// No Operation placeholders that keep their place and connections, and
// the report lists them. Credentials are never imported: an export holds
// only their names, which the report lists as slots to fill.

// N8nImport is an imported workflow and what happened to each node.
type N8nImport struct {
	Name  string         `json:"name"`
	Graph Graph          `json:"graph"`
	Nodes []ImportedNode `json:"nodes"`
	// Credentials name the credential slots left empty, as "Node: name".
	Credentials []string `json:"credentials"`
	// Warnings are about the workflow as a whole; Problems are what the
	// graph check says is left to fix before it can be saved.
	Warnings []string `json:"warnings"`
	Problems []string `json:"problems"`
}

// ImportedNode is one node of an import: its name, the exported type, the
// node type it became, and converted, note (converted, with something to
// check) or unconverted.
type ImportedNode struct {
	Name    string   `json:"name"`
	From    string   `json:"from"`
	Becomes string   `json:"becomes"`
	Result  string   `json:"result"`
	Notes   []string `json:"notes,omitempty"`
}

const (
	importConverted   = "converted"
	importNote        = "note"
	importUnconverted = "unconverted"
	placeholderType   = "core.noop"
)

// N8nConverter turns an exported node's parameters into a node type's;
// it records anything to check with c.Note.
type N8nConverter func(c *N8nNode) map[string]any

type n8nImporter struct {
	typ     string
	convert N8nConverter
}

var (
	n8nMu        sync.RWMutex
	n8nImporters = map[string]n8nImporter{}
)

// RegisterN8nImport converts nodes of an exported type (without its
// package prefix when it is n8n-nodes-base, such as "httpRequest") into
// nodes of a WeManageIt node type. Integrations register their own.
func RegisterN8nImport(exported, nodeType string, convert N8nConverter) {
	n8nMu.Lock()
	defer n8nMu.Unlock()
	n8nImporters[exported] = n8nImporter{typ: nodeType, convert: convert}
}

func n8nImporterFor(exported string) (n8nImporter, bool) {
	n8nMu.RLock()
	defer n8nMu.RUnlock()
	imp, ok := n8nImporters[strings.TrimPrefix(exported, "n8n-nodes-base.")]
	return imp, ok
}

// n8nWorkflow is the part of an export the import reads.
type n8nWorkflow struct {
	Name        string                                        `json:"name"`
	Nodes       []n8nExportNode                               `json:"nodes"`
	Connections map[string]map[string][][]n8nConnectionTarget `json:"connections"`
}

type n8nExportNode struct {
	Name             string          `json:"name"`
	Type             string          `json:"type"`
	TypeVersion      float64         `json:"typeVersion"`
	Position         []float64       `json:"position"`
	Parameters       map[string]any  `json:"parameters"`
	Credentials      map[string]any  `json:"credentials"`
	Disabled         bool            `json:"disabled"`
	Notes            string          `json:"notes"`
	AlwaysOutputData bool            `json:"alwaysOutputData"`
	ExecuteOnce      bool            `json:"executeOnce"`
	RetryOnFail      bool            `json:"retryOnFail"`
	MaxTries         float64         `json:"maxTries"`
	WaitBetweenTries float64         `json:"waitBetweenTries"`
	OnError          string          `json:"onError"`
	ContinueOnFail   bool            `json:"continueOnFail"`
	Extra            json.RawMessage `json:"-"`
}

type n8nConnectionTarget struct {
	Node  string `json:"node"`
	Type  string `json:"type"`
	Index int    `json:"index"`
}

// N8nNode is an exported node being converted.
type N8nNode struct {
	Name        string
	Version     float64
	Parameters  map[string]any
	notes       []string
	unconverted bool
	// outputs maps the exported node's output indexes to handles when the
	// order differs from the node type's (Loop Over Items).
	outputs map[int]string
	// becomes overrides the registered node type, for an exported type
	// whose operations map to different nodes (SSH's file operations
	// become SFTP).
	becomes string
}

// Become converts the node into another node type than the registered
// one.
func (c *N8nNode) Become(nodeType string) { c.becomes = nodeType }

// Note records something to check on the converted node.
func (c *N8nNode) Note(format string, args ...any) {
	c.notes = append(c.notes, fmt.Sprintf(format, args...))
}

// Unconverted makes the node a placeholder after all, with a reason.
func (c *N8nNode) Unconverted(format string, args ...any) {
	c.unconverted = true
	c.Note(format, args...)
}

// Param is a parameter, with its expressions converted.
func (c *N8nNode) Param(name string) any { return n8nValue(c.Parameters[name]) }

// String is a string parameter, or def.
func (c *N8nNode) String(name, def string) string {
	if s, ok := c.Param(name).(string); ok && s != "" {
		return s
	}
	return def
}

// Number is a number parameter, or def.
func (c *N8nNode) Number(name string, def float64) float64 {
	if f, ok := c.Parameters[name].(float64); ok {
		return f
	}
	return def
}

// Bool is a boolean parameter, or def.
func (c *N8nNode) Bool(name string, def bool) bool {
	if b, ok := c.Parameters[name].(bool); ok {
		return b
	}
	return def
}

// Object is an object parameter at a dotted path, or nil.
func (c *N8nNode) Object(path string) map[string]any {
	var v any = c.Parameters
	for _, k := range strings.Split(path, ".") {
		m, _ := v.(map[string]any)
		v = m[k]
	}
	m, _ := v.(map[string]any)
	return m
}

// List is a list parameter at a dotted path, as objects.
func (c *N8nNode) List(path string) []map[string]any {
	parent, key := "", path
	if i := strings.LastIndex(path, "."); i >= 0 {
		parent, key = path[:i], path[i+1:]
	}
	m := c.Parameters
	if parent != "" {
		m = c.Object(parent)
	}
	var out []map[string]any
	list, _ := n8nValue(m[key]).([]any)
	for _, e := range list {
		if row, ok := e.(map[string]any); ok {
			out = append(out, row)
		}
	}
	return out
}

const (
	maxImportNodes = maxNodes
	maxImportSize  = 2 << 20
)

// ImportN8n converts a workflow exported from n8n.
func ImportN8n(data []byte) (N8nImport, error) {
	out := N8nImport{Nodes: []ImportedNode{}, Credentials: []string{}, Warnings: []string{}, Problems: []string{}}
	if len(data) > maxImportSize {
		return out, fmt.Errorf("the workflow is larger than %d MB", maxImportSize>>20)
	}
	var wf n8nWorkflow
	if err := json.Unmarshal(data, &wf); err != nil {
		return out, errors.New("paste the JSON of one exported workflow")
	}
	if wf.Nodes == nil {
		// Copying nodes on the canvas exports {nodes, connections} too; a
		// workflow list or anything else has no nodes.
		return out, errors.New("this JSON has no nodes; export one workflow and paste all of it")
	}
	if len(wf.Nodes) > maxImportNodes {
		return out, fmt.Errorf("a Flow has at most %d nodes; this workflow has %d", maxImportNodes, len(wf.Nodes))
	}
	out.Name = strings.TrimSpace(wf.Name)
	g := &out.Graph
	g.Nodes, g.Edges = []Node{}, []Edge{}
	byName := map[string]*Node{}
	outputs := map[string]map[int]string{}
	ids := map[string]bool{}
	names := map[string]bool{}
	for _, en := range wf.Nodes {
		pos := [2]float64{}
		if len(en.Position) == 2 {
			pos = [2]float64{en.Position[0], en.Position[1]}
		}
		if strings.TrimPrefix(en.Type, "n8n-nodes-base.") == "stickyNote" {
			g.Notes = append(g.Notes, stickyNote(en, pos, len(g.Notes)))
			continue
		}
		name := uniqueName(en.Name, names)
		n := Node{ID: uniqueID(name, ids), Name: name, Position: pos, TypeVersion: 1}
		c := &N8nNode{Name: name, Version: en.TypeVersion, Parameters: en.Parameters}
		if c.Parameters == nil {
			c.Parameters = map[string]any{}
		}
		rec := ImportedNode{Name: name, From: en.Type}
		imp, ok := n8nImporterFor(en.Type)
		if ok {
			n.Type = imp.typ
			n.Parameters = imp.convert(c)
			if c.becomes != "" {
				n.Type = c.becomes
			}
		}
		if !ok || c.unconverted {
			if !ok {
				c.notes = append([]string{unconvertedReason(en.Type)}, c.notes...)
			}
			n.Type, n.Parameters = placeholderType, nil
			n.Settings.Disabled = true
			rec.Result = importUnconverted
		}
		rec.Becomes = nodeTitle(n.Type)
		if rec.Result == importUnconverted {
			rec.Becomes = "Placeholder"
		}
		if !n.Settings.Disabled {
			n.Settings.Disabled = en.Disabled
		}
		importSettings(&n, en, c)
		if rec.Result == "" {
			rec.Result = importConverted
			if len(c.notes) > 0 {
				rec.Result = importNote
			}
		}
		rec.Notes = c.notes
		if len(c.notes) > 0 {
			n.Settings.Notes = strings.TrimSpace(n.Settings.Notes + "\n\nImported: " + strings.Join(c.notes, " "))
		}
		if len(n.Settings.Notes) > 10000 {
			n.Settings.Notes = n.Settings.Notes[:10000]
		}
		for _, slot := range credentialNames(en.Credentials) {
			out.Credentials = append(out.Credentials, name+": "+slot)
		}
		g.Nodes = append(g.Nodes, n)
		out.Nodes = append(out.Nodes, rec)
		outputs[name] = c.outputs
		_ = en.Name
	}
	// Index after appending so the pointers stay valid. Connections name
	// nodes; of two with one name, they reach the first.
	original := map[string]string{}
	for i, en := range nonNotes(wf.Nodes) {
		byName[g.Nodes[i].Name] = &g.Nodes[i]
		if _, ok := original[en.Name]; !ok {
			original[en.Name] = g.Nodes[i].Name
		}
	}
	out.Warnings = append(out.Warnings, importEdges(g, wf.Connections, byName, original, outputs)...)
	if err := checkGraph(g); err != nil {
		out.Problems = problems(err)
	}
	return out, nil
}

func nonNotes(nodes []n8nExportNode) []n8nExportNode {
	var out []n8nExportNode
	for _, n := range nodes {
		if strings.TrimPrefix(n.Type, "n8n-nodes-base.") != "stickyNote" {
			out = append(out, n)
		}
	}
	return out
}

// importEdges turns the export's connections into edges, by output and
// input index through the node types' own handles.
func importEdges(g *Graph, conns map[string]map[string][][]n8nConnectionTarget, byName map[string]*Node, original map[string]string, outputs map[string]map[int]string) []string {
	var warnings []string
	other := map[string]bool{}
	sources := make([]string, 0, len(conns))
	for s := range conns {
		sources = append(sources, s)
	}
	slices.Sort(sources)
	seen := map[[4]string]bool{}
	for _, srcName := range sources {
		src := byName[original[srcName]]
		for kind, outs := range conns[srcName] {
			if kind != "main" {
				other[kind] = true
				continue
			}
			if src == nil {
				warnings = append(warnings, fmt.Sprintf("Connections from %q were left out: there is no node with that name", srcName))
				continue
			}
			_, srcOut := ports(src)
			for i, targets := range outs {
				handle, ok := outputs[src.Name][i]
				if !ok {
					if i >= len(srcOut) {
						if len(targets) > 0 {
							warnings = append(warnings, fmt.Sprintf("%s: output %d has no equivalent, so its connections were left out", src.Name, i+1))
						}
						continue
					}
					handle = srcOut[i]
				}
				for _, t := range targets {
					dst := byName[original[t.Node]]
					if dst == nil {
						warnings = append(warnings, fmt.Sprintf("A connection from %s to %q was left out: there is no node with that name", src.Name, t.Node))
						continue
					}
					in, _ := ports(dst)
					if t.Index < 0 || t.Index >= len(in) {
						warnings = append(warnings, fmt.Sprintf("A connection from %s into input %d of %s was left out: %s has %d", src.Name, t.Index+1, dst.Name, dst.Name, len(in)))
						continue
					}
					e := Edge{Source: src.ID, SourceHandle: handle, Target: dst.ID, TargetHandle: in[t.Index]}
					if e.SourceHandle == firstOr(srcOut) {
						e.SourceHandle = ""
					}
					if e.TargetHandle == firstOr(in) {
						e.TargetHandle = ""
					}
					key := [4]string{e.Source, e.SourceHandle, e.Target, e.TargetHandle}
					if seen[key] {
						continue
					}
					seen[key] = true
					e.ID = fmt.Sprintf("e%d", len(g.Edges)+1)
					g.Edges = append(g.Edges, e)
				}
			}
		}
	}
	loopBacks(g)
	if len(other) > 0 {
		kinds := make([]string, 0, len(other))
		for k := range other {
			kinds = append(kinds, k)
		}
		slices.Sort(kinds)
		warnings = append(warnings, "Connections of these kinds were left out, as AI sub-nodes are not imported: "+strings.Join(kinds, ", "))
	}
	return warnings
}

func firstOr(handles []string) string {
	if len(handles) == 0 {
		return ""
	}
	return handles[0]
}

// loopBacks moves connections into a Loop Over Items node from nodes it
// runs (reachable from its Loop output) to its Back input, which is how a
// loop closes here.
func loopBacks(g *Graph) {
	next := map[string][]int{}
	for i, e := range g.Edges {
		next[e.Source] = append(next[e.Source], i)
	}
	for _, n := range g.Nodes {
		if n.Type != loopType {
			continue
		}
		inside := map[string]bool{}
		stack := []string{}
		for _, i := range next[n.ID] {
			if g.Edges[i].SourceHandle == "" { // loop is the first output
				stack = append(stack, g.Edges[i].Target)
			}
		}
		for len(stack) > 0 {
			id := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if inside[id] || id == n.ID {
				continue
			}
			inside[id] = true
			for _, i := range next[id] {
				stack = append(stack, g.Edges[i].Target)
			}
		}
		for i := range g.Edges {
			if e := &g.Edges[i]; e.Target == n.ID && e.TargetHandle == "" && inside[e.Source] {
				e.TargetHandle = "back"
			}
		}
	}
}

// importSettings carries over the node settings both products have.
func importSettings(n *Node, en n8nExportNode, c *N8nNode) {
	s := &n.Settings
	s.Notes = strings.TrimSpace(en.Notes)
	s.AlwaysOutputData = en.AlwaysOutputData
	s.ExecuteOnce = en.ExecuteOnce
	if en.RetryOnFail {
		tries := en.MaxTries
		if tries == 0 {
			tries = 3
		}
		s.Retry = &GraphRetry{Attempts: int(min(max(tries-1, 1), 20)), Seconds: int(min(max(en.WaitBetweenTries, 0)/1000, 3600))}
	}
	switch en.OnError {
	case "continueRegularOutput":
		s.OnError = "continue"
	case "continueErrorOutput":
		s.OnError = "errorOutput"
	case "", "stopWorkflow":
		if en.ContinueOnFail {
			s.OnError = "continue"
		}
	default:
		c.Note("On error was %q; it stops the run here.", en.OnError)
	}
	if n.Type == placeholderType && s.OnError == "errorOutput" {
		s.OnError = ""
	}
}

func stickyNote(en n8nExportNode, pos [2]float64, i int) Note {
	text, _ := en.Parameters["content"].(string)
	w, _ := en.Parameters["width"].(float64)
	return Note{ID: fmt.Sprintf("note%d", i+1), Text: text, X: pos[0], Y: pos[1], Width: w}
}

func credentialNames(creds map[string]any) []string {
	var out []string
	for slot, v := range creds {
		label := slot
		if m, ok := v.(map[string]any); ok {
			if name, _ := m["name"].(string); name != "" {
				label = fmt.Sprintf("%s (%s)", name, slot)
			}
		}
		out = append(out, label)
	}
	slices.Sort(out)
	return out
}

func unconvertedReason(exported string) string {
	t := strings.ToLower(exported)
	switch {
	case strings.Contains(t, "langchain"):
		return "AI nodes aren't imported yet."
	case !strings.HasPrefix(exported, "n8n-nodes-base."):
		return "Community nodes have no WeManageIt equivalent."
	case strings.HasSuffix(t, "trigger"):
		return "No trigger for this service; start the Flow another way."
	}
	return "No node for this service."
}

func nodeTitle(typ string) string {
	if t, ok := nodeType(typ); ok {
		return t.Spec().Title
	}
	return typ
}

var notID = regexp.MustCompile(`[^a-z0-9_]+`)

func uniqueID(name string, used map[string]bool) string {
	base := strings.Trim(notID.ReplaceAllString(strings.ToLower(name), "_"), "_")
	if base == "" || base[0] < 'a' || base[0] > 'z' {
		base = "n_" + base
	}
	if len(base) > 56 {
		base = base[:56]
	}
	id := base
	for i := 2; used[id]; i++ {
		id = base + "_" + strconv.Itoa(i)
	}
	used[id] = true
	return id
}

func uniqueName(name string, used map[string]bool) string {
	name = strings.TrimSpace(name)
	if name == "" {
		name = "Node"
	}
	if utf8.RuneCountInString(name) > 76 {
		name = string([]rune(name)[:76])
	}
	out := name
	for i := 2; used[strings.ToLower(out)]; i++ {
		out = name + " " + strconv.Itoa(i)
	}
	used[strings.ToLower(out)] = true
	return out
}

// n8nValue converts a parameter value: a string that starts with = is an
// expression, whose {{ }} parts read the same here once the = is gone.
func n8nValue(v any) any {
	switch x := v.(type) {
	case string:
		if strings.HasPrefix(x, "=") {
			return x[1:]
		}
		return x
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = n8nValue(e)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			out[k] = n8nValue(e)
		}
		return out
	}
	return v
}

// unsupportedHelpers are expression helpers with no equivalent here.
var unsupportedHelpers = regexp.MustCompile(`\$(items|parameter|workflow|evaluateExpression|getWorkflowStaticData|jmespath|position|runIndex|prevNode|fromAI|binary)\b`)

// checkExpressions notes the helpers a converted node's parameters use
// that expressions here do not have.
func checkExpressions(c *N8nNode, params map[string]any) {
	found := map[string]bool{}
	var walk func(v any)
	walk = func(v any) {
		switch x := v.(type) {
		case string:
			for _, m := range unsupportedHelpers.FindAllString(x, -1) {
				found[m] = true
			}
		case []any:
			for _, e := range x {
				walk(e)
			}
		case map[string]any:
			for _, e := range x {
				walk(e)
			}
		}
	}
	walk(params)
	if len(found) > 0 {
		list := make([]string, 0, len(found))
		for k := range found {
			list = append(list, k)
		}
		slices.Sort(list)
		c.Note("Its expressions use %s, which expressions here don't have; rewrite them.", strings.Join(list, ", "))
	}
}

// checked wraps a converter to check its expressions.
func checked(f N8nConverter) N8nConverter {
	return func(c *N8nNode) map[string]any {
		p := f(c)
		if !c.unconverted {
			checkExpressions(c, p)
		}
		return p
	}
}

func init() {
	for exported, imp := range map[string]n8nImporter{
		"manualTrigger":          {"trigger.manual", noParams},
		"scheduleTrigger":        {"trigger.manual", importSchedule},
		"cron":                   {"trigger.manual", importSchedule},
		"interval":               {"trigger.manual", importSchedule},
		"executeWorkflowTrigger": {"trigger.manual", noParams},
		"errorTrigger":           {"trigger.error", noParams},
		"webhook":                {"trigger.webhook", importWebhook},
		"formTrigger":            {"trigger.form", importForm},
		"if":                     {"core.if", importIf},
		"filter":                 {"core.filter", importFilter},
		"switch":                 {"core.switch", importSwitch},
		"merge":                  {"core.merge", importMerge},
		"set":                    {"core.set", importSet},
		"code":                   {"core.code", importCode},
		"function":               {"core.code", importFunction(false)},
		"functionItem":           {"core.code", importFunction(true)},
		"httpRequest":            {"core.http", importHTTP},
		"wait":                   {"core.wait", importWait},
		"noOp":                   {"core.noop", noParams},
		"respondToWebhook":       {"core.respond", importRespond},
		"splitInBatches":         {"core.loop", importLoop},
		"splitOut":               {"core.splitOut", importSplitOut},
		"aggregate":              {"core.aggregate", importAggregate},
		"sort":                   {"core.sort", importSort},
		"limit":                  {"core.limit", importLimit},
		"removeDuplicates":       {"core.dedupe", importDedupe},
		"summarize":              {"core.summarize", importSummarize},
		"dateTime":               {"core.dateTime", importDateTime},
		"crypto":                 {"core.crypto", importCrypto},
		"stopAndError":           {"core.stopAndError", importStop},
		"executeWorkflow":        {"core.subflow", importSubflow},
	} {
		RegisterN8nImport(exported, imp.typ, checked(imp.convert))
	}
}

func noParams(*N8nNode) map[string]any { return map[string]any{} }

func importSchedule(c *N8nNode) map[string]any {
	rule, _ := json.Marshal(n8nValue(c.Parameters))
	c.Note("It was a schedule; add a Schedule for this Flow. The schedule was %s.", rule)
	return map[string]any{}
}

func importWebhook(c *N8nNode) map[string]any {
	path := strings.Trim(c.String("path", ""), "/ ")
	if path == "" {
		path = slug(c.Name)
	}
	respond := map[string]string{"onReceived": "immediately", "lastNode": "whenFinished", "responseNode": "respondNode"}[c.String("responseMode", "onReceived")]
	if respond == "" {
		respond = "immediately"
	}
	c.Note("Its address changes: callers need the new URL and its token, shown once the Flow is saved.")
	if a := c.String("authentication", "none"); a != "none" {
		c.Note("Its %s authentication becomes a token.", a)
	}
	p := map[string]any{"method": strings.ToUpper(c.String("httpMethod", "GET")), "path": "/" + path, "auth": "token", "respond": respond}
	if code := c.Object("options")["responseCode"]; code != nil && respond == "immediately" {
		p["responseCode"] = code
	}
	return p
}

var formFieldTypes = map[string]string{"text": "string", "textarea": "string", "email": "string", "password": "string", "date": "string", "number": "number", "dropdown": "string", "checkbox": "boolean"}

func importForm(c *N8nNode) map[string]any {
	props := map[string]any{}
	var order, required []string
	for _, f := range c.List("formFields.values") {
		label := strings.TrimSpace(str(f["fieldLabel"]))
		if label == "" {
			continue
		}
		ft := str(f["fieldType"])
		if ft == "" {
			ft = "text"
		}
		typ, ok := formFieldTypes[ft]
		if !ok {
			c.Note("The field %q was a %s field; it is now text.", label, ft)
			typ = "string"
		}
		prop := map[string]any{"type": typ, "title": label}
		switch ft {
		case "email":
			prop["format"] = "email"
		case "date":
			prop["format"] = "date"
		case "dropdown":
			var enum []any
			for _, o := range asRows(mapAt(f, "fieldOptions")["values"]) {
				enum = append(enum, str(o["option"]))
			}
			if len(enum) > 0 {
				prop["enum"] = enum
			}
		}
		key := fieldKey(label, props)
		if key != label {
			c.Note("The field %q is now called %s; change expressions that read it.", label, key)
		}
		props[key] = prop
		order = append(order, key)
		if f["requiredField"] == true {
			required = append(required, key)
		}
	}
	form := map[string]any{"type": "object", "properties": props, "x-wmi-order": order}
	if len(required) > 0 {
		form["required"] = required
	}
	path := strings.Trim(str(c.Object("options")["path"]), "/ ")
	if path == "" {
		path = slug(c.String("formTitle", c.Name))
	}
	title := c.String("formTitle", c.Name)
	return map[string]any{"path": "/" + path, "title": title, "description": c.String("formDescription", ""), "form": form}
}

// Condition operators of exported If, Filter and Switch nodes (version 2
// conditions), by type and operation.
var n8nOperators = map[string]string{
	"equals": "equals", "notEquals": "notEquals", "contains": "contains", "notContains": "notContains",
	"startsWith": "startsWith", "notStartsWith": "notStartsWith", "endsWith": "endsWith", "notEndsWith": "notEndsWith",
	"regex": "regex", "notRegex": "notRegex", "empty": "empty", "notEmpty": "notEmpty", "exists": "exists", "notExists": "notExists",
	"gt": "gt", "gte": "gte", "lt": "lt", "lte": "lte", "true": "true", "false": "false",
	"after": "after", "afterOrEquals": "afterOrEqual", "before": "before", "beforeOrEquals": "beforeOrEqual",
	"lengthEquals": "lengthEquals", "lengthNotEquals": "lengthNotEquals", "lengthGt": "lengthGt", "lengthGte": "lengthGte", "lengthLt": "lengthLt", "lengthLte": "lengthLte",
}

// importConditions converts a conditions value (version 2) or the older
// per-type lists (version 1) into conditions here.
func importConditions(c *N8nNode, v any, combine string) (map[string]any, bool) {
	m, _ := n8nValue(v).(map[string]any)
	out := map[string]any{"combinator": "and", "conditions": []any{}}
	var list []any
	if rows, ok := m["conditions"].([]any); ok {
		if strings.EqualFold(str(m["combinator"]), "or") {
			out["combinator"] = "or"
		}
		if opts, ok := m["options"].(map[string]any); ok {
			if cs, ok := opts["caseSensitive"].(bool); ok && !cs {
				out["ignoreCase"] = true
			}
			if str(opts["typeValidation"]) == "loose" {
				out["looseTypes"] = true
			}
		}
		for i, r := range asRows(rows) {
			op := mapAt(r, "operator")
			typ, oper := str(op["type"]), str(op["operation"])
			if typ == "dateTime" {
				typ = "date"
			}
			mapped, ok := n8nOperators[oper]
			if !ok || !slices.Contains(conditionOperators[typ], mapped) {
				if (typ == "any" || typ == "") && (oper == "exists" || oper == "notExists") {
					mapped, typ = oper, "any"
				} else {
					c.Note("Condition %d used %s %s, which has no equivalent; it now tests that the value exists.", i+1, typ, oper)
					typ, mapped = "any", "exists"
				}
			}
			list = append(list, map[string]any{"left": r["leftValue"], "operator": typ + ":" + mapped, "right": r["rightValue"]})
		}
	} else {
		if combine == "any" {
			out["combinator"] = "or"
		}
		v1 := map[string]string{"equal": "equals", "notEqual": "notEquals", "contains": "contains", "notContains": "notContains",
			"startsWith": "startsWith", "notStartsWith": "notStartsWith", "endsWith": "endsWith", "notEndsWith": "notEndsWith",
			"regex": "regex", "notRegex": "notRegex", "isEmpty": "empty", "isNotEmpty": "notEmpty",
			"larger": "gt", "largerEqual": "gte", "smaller": "lt", "smallerEqual": "lte", "after": "after", "before": "before"}
		for _, typ := range []string{"string", "number", "boolean", "dateTime"} {
			for _, r := range asRows(m[typ]) {
				t := typ
				if t == "dateTime" {
					t = "date"
				}
				op := v1[str(r["operation"])]
				if r["operation"] == nil {
					op = "equals"
				}
				if !slices.Contains(conditionOperators[t], op) {
					c.Note("A %s condition used %v, which has no equivalent; it now tests that the value exists.", typ, r["operation"])
					t, op = "any", "exists"
				}
				list = append(list, map[string]any{"left": r["value1"], "operator": t + ":" + op, "right": r["value2"]})
			}
		}
	}
	if len(list) == 0 {
		return out, false
	}
	out["conditions"] = list
	return out, true
}

func importIf(c *N8nNode) map[string]any {
	cond, ok := importConditions(c, c.Parameters["conditions"], c.String("combineOperation", "all"))
	if !ok {
		c.Note("It had no conditions; add one.")
	}
	return map[string]any{"mode": "conditions", "conditions": cond}
}

func importFilter(c *N8nNode) map[string]any {
	p := importIf(c)
	return p
}

func importSwitch(c *N8nNode) map[string]any {
	if c.String("mode", "rules") == "expression" {
		n := c.Number("numberOutputs", 4)
		return map[string]any{"mode": "expression", "outputs": n, "output": c.String("output", "")}
	}
	var rules []any
	if c.Version >= 3 {
		for i, r := range c.List("rules.values") {
			cond, ok := importConditions(c, r["conditions"], "")
			if !ok {
				c.Note("Rule %d had no conditions.", i+1)
			}
			name := ""
			if r["renameOutput"] == true {
				name = str(r["outputKey"])
			}
			rules = append(rules, map[string]any{"name": name, "conditions": cond})
		}
	} else {
		typ := c.String("dataType", "number")
		for i, r := range c.List("rules.rules") {
			if out, _ := num(r["output"]); int(out) != i {
				c.Note("Rule %d sent items to output %v; here each rule has its own output, in order.", i+1, r["output"])
			}
			key := typ
			if typ == "dateTime" {
				key = "dateTime"
			}
			cond, _ := importConditions(c, map[string]any{key: []any{map[string]any{"value1": c.Parameters["value1"], "operation": r["operation"], "value2": r["value2"]}}}, "")
			rules = append(rules, map[string]any{"conditions": cond})
		}
	}
	if len(rules) == 0 {
		c.Note("It had no rules; add one.")
	}
	fallback := false
	switch fb := c.Object("options")["fallbackOutput"]; fb {
	case nil, "none":
	case "extra":
		fallback = true
	default:
		c.Note("Items that matched no rule went to output %v; they now go to a Fallback output.", fb)
		fallback = true
	}
	all := c.Object("options")["allMatchingOutputs"] == true
	return map[string]any{"mode": "rules", "rules": rules, "fallback": fallback, "matchAll": all}
}

func importMerge(c *N8nNode) map[string]any {
	p := map[string]any{"mode": "append"}
	if n := c.Number("numberInputs", 2); n != 2 {
		p["inputs"] = n
	}
	joins := map[string]string{"keepMatches": "inner", "keepEverything": "outer", "enrichInput1": "left"}
	switch mode := c.String("mode", "append"); mode {
	case "append":
	case "combine", "combineByFields", "combineByPosition", "combineAll":
		by := c.String("combineBy", "combineByFields")
		if mode != "combine" {
			by = mode
		}
		switch by {
		case "combineByPosition":
			p["mode"] = "combineByPosition"
		case "combineAll":
			p["mode"] = "allCombinations"
		default:
			p["mode"] = "combineByKey"
			f1, f2 := c.String("fieldsToMatchString", ""), ""
			if rows := c.List("mergeByFields.values"); len(rows) > 0 {
				f1, f2 = str(rows[0]["field1"]), str(rows[0]["field2"])
				if len(rows) > 1 {
					c.Note("It matched on %d pairs of fields; here it matches on the first.", len(rows))
				}
			}
			if strings.Contains(f1, ",") {
				c.Note("It matched on the fields %s; here it matches on the first.", f1)
				f1 = strings.TrimSpace(strings.Split(f1, ",")[0])
			}
			p["field1"], p["field2"] = f1, f2
		}
		join := c.String("joinMode", "keepMatches")
		if j, ok := joins[join]; ok {
			p["join"] = j
		} else if join != "" {
			c.Note("It kept %s; here it keeps matches only. Swap its inputs and keep all of the first.", join)
			p["join"] = "inner"
		}
	case "chooseBranch":
		p["mode"] = "chooseInput"
		p["choose"] = c.Number("useDataOfInput", 1)
	case "mergeByIndex":
		p["mode"] = "combineByPosition"
	case "mergeByKey":
		p["mode"] = "combineByKey"
		p["field1"], p["field2"] = c.String("propertyName1", ""), c.String("propertyName2", "")
	case "multiplex":
		p["mode"] = "allCombinations"
	case "passThrough":
		p["mode"] = "chooseInput"
		p["choose"] = 1.0
		if c.String("output", "input1") == "input2" {
			p["choose"] = 2.0
		}
	default:
		c.Note("Its %s mode has no equivalent; it now appends the inputs.", mode)
	}
	return p
}

var setTypeNames = map[string]string{"string": "string", "number": "number", "boolean": "boolean", "array": "array", "object": "object",
	"stringValue": "string", "numberValue": "number", "booleanValue": "boolean", "arrayValue": "array", "objectValue": "object"}

func importSet(c *N8nNode) map[string]any {
	p := map[string]any{"mode": "manual", "include": "all"}
	if c.String("mode", "manual") == "raw" {
		p["mode"] = "json"
		p["json"] = c.String("jsonOutput", "{}")
	}
	var fields []any
	switch {
	case c.Version >= 3.3 || c.Object("assignments") != nil:
		for _, a := range c.List("assignments.assignments") {
			typ := setTypeNames[str(a["type"])]
			if typ == "" {
				typ = "auto"
			}
			fields = append(fields, map[string]any{"name": a["name"], "type": typ, "value": stringValue(a["value"])})
		}
	case c.Version >= 3:
		for _, f := range c.List("fields.values") {
			typ := setTypeNames[str(f["type"])]
			if typ == "" {
				typ = "string"
			}
			val := f[str(f["type"])]
			if val == nil {
				val = f["stringValue"]
			}
			fields = append(fields, map[string]any{"name": f["name"], "type": typ, "value": stringValue(val)})
		}
	default:
		for _, typ := range []string{"string", "number", "boolean"} {
			for _, f := range c.List("values." + typ) {
				fields = append(fields, map[string]any{"name": f["name"], "type": typ, "value": stringValue(f["value"])})
			}
		}
		if c.Bool("keepOnlySet", false) {
			p["include"] = "none"
		}
	}
	if c.Version >= 3 {
		switch inc := c.String("include", ""); {
		case c.Version >= 3.3 && !c.Bool("includeOtherFields", false):
			p["include"] = "none"
		case c.Version >= 3.3 && inc == "selected":
			p["include"] = "selected"
			p["includeFields"] = splitFields(c.String("includeFields", ""))
		case c.Version >= 3.3 && inc == "except":
			p["include"] = "except"
			p["includeFields"] = splitFields(c.String("excludeFields", ""))
		case c.Version < 3.3 && inc == "none":
			p["include"] = "none"
		}
	}
	if fields == nil {
		fields = []any{}
	}
	if p["mode"] == "manual" {
		p["fields"] = fields
	}
	return p
}

func importCode(c *N8nNode) map[string]any {
	run := "all"
	if c.String("mode", "runOnceForAllItems") == "runOnceForEachItem" {
		run = "each"
	}
	switch lang := c.String("language", "javaScript"); lang {
	case "javaScript":
		return map[string]any{"mode": "javascript", "run": run, "code": c.Parameters["jsCode"]}
	case "python", "pythonNative":
		c.Note("Python runs here as a script in the Python runtime, not on items directly; check how it reads its input and what it returns.")
		return map[string]any{"mode": "runtime", "language": "python3", "code": c.Parameters["pythonCode"]}
	default:
		c.Unconverted("Its %s code has no equivalent.", lang)
		return nil
	}
}

func importFunction(each bool) N8nConverter {
	return func(c *N8nNode) map[string]any {
		code := str(c.Parameters["functionCode"])
		if each {
			// item was the item's JSON there; here it is the item.
			c.Note("It is an older per-item code node; check the code.")
			return map[string]any{"mode": "javascript", "run": "each", "code": "item = $json;\n" + code}
		}
		c.Note("It is an older code node; check the code.")
		return map[string]any{"mode": "javascript", "run": "all", "code": code}
	}
}

func importHTTP(c *N8nNode) map[string]any {
	p := map[string]any{"method": strings.ToUpper(c.String("method", c.String("requestMethod", "GET"))), "url": c.String("url", "")}
	if c.Version < 3 {
		c.Note("It is an older HTTP Request node; only its method and URL were kept.")
		return p
	}
	if a := c.String("authentication", "none"); a != "none" {
		p["authentication"] = "credential"
		c.Note("Choose a Credential for it.")
	}
	pairs := func(path string) []any {
		var out []any
		for _, r := range c.List(path) {
			out = append(out, map[string]any{"name": r["name"], "value": stringValue(r["value"])})
		}
		return out
	}
	if c.Bool("sendQuery", false) {
		if c.String("specifyQuery", "keypair") == "json" {
			c.Note("Its query was given as JSON; add the parameters again.")
		} else if q := pairs("queryParameters.parameters"); q != nil {
			p["query"] = q
		}
	}
	if c.Bool("sendHeaders", false) {
		if c.String("specifyHeaders", "keypair") == "json" {
			c.Note("Its headers were given as JSON; add them again.")
		} else if h := pairs("headerParameters.parameters"); h != nil {
			p["headers"] = h
		}
	}
	if c.Bool("sendBody", false) {
		switch ct := c.String("contentType", "json"); ct {
		case "json":
			p["bodyType"] = "json"
			if c.String("specifyBody", "keypair") == "json" {
				p["json"] = c.String("jsonBody", "{}")
			} else {
				p["json"] = jsonBody(c, c.List("bodyParameters.parameters"))
			}
		case "form-urlencoded", "multipart-form-data":
			p["bodyType"] = map[string]string{"form-urlencoded": "form", "multipart-form-data": "multipart"}[ct]
			p["bodyFields"] = pairs("bodyParameters.parameters")
		case "raw":
			p["bodyType"] = "raw"
			p["raw"] = c.String("body", "")
			p["contentType"] = c.String("rawContentType", "text/plain")
		case "binaryData":
			p["bodyType"] = "binary"
			p["binaryProperty"] = c.String("inputDataFieldName", "data")
		default:
			c.Note("Its %s body has no equivalent; add the body again.", ct)
		}
	}
	opts := c.Object("options")
	if t, ok := opts["timeout"].(float64); ok && t > 0 {
		p["timeout"] = math.Min(math.Ceil(t/1000), 300)
	}
	if resp := mapAt(mapAt(opts, "response"), "response"); resp != nil {
		if resp["fullResponse"] == true {
			p["fullResponse"] = true
		}
		if resp["neverError"] == true {
			p["neverError"] = true
		}
		if f := str(resp["responseFormat"]); f == "json" || f == "text" {
			p["responseFormat"] = f
		} else if f == "file" {
			p["responseFormat"] = "binary"
		}
	}
	if mapAt(opts, "pagination") != nil {
		c.Note("It paged through results; set up Pagination again.")
	}
	return p
}

// jsonBody turns body fields into a JSON body: JSON text when every value
// is plain, else an expression building the object.
func jsonBody(c *N8nNode, rows []map[string]any) string {
	plain := map[string]any{}
	var parts []string
	allPlain := true
	for _, r := range rows {
		name, v := str(r["name"]), stringValue(r["value"])
		k, _ := json.Marshal(name)
		if s, ok := v.(string); ok && strings.Contains(s, "{{") {
			allPlain = false
			inner := strings.TrimSpace(s)
			if strings.HasPrefix(inner, "{{") && strings.HasSuffix(inner, "}}") && strings.Count(inner, "{{") == 1 {
				parts = append(parts, string(k)+": "+strings.TrimSpace(inner[2:len(inner)-2]))
				continue
			}
			c.Note("The body field %s mixes text and expressions; check it.", name)
			parts = append(parts, string(k)+": "+strconv.Quote(s))
			continue
		}
		plain[name] = v
		b, _ := json.Marshal(v)
		parts = append(parts, string(k)+": "+string(b))
	}
	if allPlain {
		b, _ := json.Marshal(plain)
		return string(b)
	}
	return "{{ ({" + strings.Join(parts, ", ") + "}) }}"
}

func importWait(c *N8nNode) map[string]any {
	switch r := c.String("resume", "timeInterval"); r {
	case "timeInterval":
		unit := c.String("unit", "hours")
		if !slices.Contains([]string{"seconds", "minutes", "hours", "days"}, unit) {
			unit = "hours"
		}
		return map[string]any{"resume": "interval", "amount": c.Number("amount", 1), "unit": unit}
	case "specificTime":
		return map[string]any{"resume": "until", "until": c.String("dateTime", "")}
	case "webhook":
		c.Note("It resumes on a call to its own address, which changes; check its settings.")
		return map[string]any{"resume": "webhook"}
	default:
		c.Note("It resumed on %s; here it resumes on a webhook call.", r)
		return map[string]any{"resume": "webhook"}
	}
}

func importRespond(c *N8nNode) map[string]any {
	p := map[string]any{}
	switch w := c.String("respondWith", "firstIncomingItem"); w {
	case "firstIncomingItem":
		p["respondWith"] = "firstItem"
	case "allIncomingItems":
		p["respondWith"] = "allItems"
	case "text", "json":
		p["respondWith"] = "text"
		p["text"] = c.String("responseBody", "")
		if w == "json" {
			p["headers"] = []any{map[string]any{"name": "Content-Type", "value": "application/json"}}
		}
	case "redirect":
		p["respondWith"] = "redirect"
		p["redirect"] = c.String("redirectURL", "")
	case "noData":
		p["respondWith"] = "noData"
	case "binary":
		p["respondWith"] = "binary"
	default:
		c.Note("It responded with %s; it now responds with the first item.", w)
		p["respondWith"] = "firstItem"
	}
	opts := c.Object("options")
	if code, ok := opts["responseCode"].(float64); ok {
		p["status"] = code
	}
	for _, h := range asRows(mapAt(opts, "responseHeaders")["entries"]) {
		hs, _ := p["headers"].([]any)
		p["headers"] = append(hs, map[string]any{"name": h["name"], "value": stringValue(h["value"])})
	}
	return p
}

func importLoop(c *N8nNode) map[string]any {
	if c.Version >= 3 {
		// Its outputs are done, then loop; here loop comes first.
		c.outputs = map[int]string{0: "done", 1: "loop"}
	} else {
		c.outputs = map[int]string{0: "loop"}
		c.Note("It is an older Split in Batches node; connect what runs after every batch to the Done output.")
	}
	return map[string]any{"batchSize": c.Number("batchSize", 1)}
}

func importSplitOut(c *N8nNode) map[string]any {
	fields := splitFields(c.String("fieldToSplitOut", ""))
	p := map[string]any{"include": "none"}
	if len(fields) > 0 {
		p["field"] = fields[0]
		if len(fields) > 1 {
			c.Note("It split out %s together; here it splits out %s only.", c.String("fieldToSplitOut", ""), fields[0])
		}
	}
	switch c.String("include", "noOtherFields") {
	case "allOtherFields":
		p["include"] = "all"
	case "selectedOtherFields":
		p["include"] = "selected"
		p["includeFields"] = splitFields(c.String("fieldsToInclude", ""))
	}
	if as := str(c.Object("options")["destinationFieldName"]); as != "" {
		p["as"] = as
	}
	return p
}

func importAggregate(c *N8nNode) map[string]any {
	if c.String("aggregate", "aggregateIndividualFields") == "aggregateAllItemData" {
		return map[string]any{"mode": "all", "field": c.String("destinationFieldName", "data")}
	}
	var fields []any
	for _, f := range c.List("fieldsToAggregate.fieldToAggregate") {
		row := map[string]any{"field": f["fieldToAggregate"]}
		if f["renameField"] == true {
			row["as"] = f["outputFieldName"]
		}
		fields = append(fields, row)
	}
	p := map[string]any{"mode": "fields", "fields": fields}
	if c.Object("options")["mergeLists"] == true {
		p["mergeLists"] = true
	}
	if c.Object("options")["keepMissing"] == true {
		p["keepEmpty"] = true
	}
	return p
}

func importSort(c *N8nNode) map[string]any {
	switch t := c.String("type", "simple"); t {
	case "random":
		return map[string]any{"type": "random"}
	case "simple":
		var fields []any
		for _, f := range c.List("sortFieldsUi.sortField") {
			order := str(f["order"])
			if order != "descending" {
				order = "ascending"
			}
			fields = append(fields, map[string]any{"field": f["fieldName"], "order": order})
		}
		return map[string]any{"type": "fields", "sortFields": fields}
	default:
		c.Unconverted("It sorted with %s code; use a Code node or a sort key instead.", t)
		return nil
	}
}

func importLimit(c *N8nNode) map[string]any {
	keep := "first"
	if c.String("keep", "firstItems") == "lastItems" {
		keep = "last"
	}
	return map[string]any{"maxItems": c.Number("maxItems", 1), "keep": keep}
}

func importDedupe(c *N8nNode) map[string]any {
	if op := c.String("operation", ""); op != "" && op != "removeDuplicateInputItems" {
		c.Unconverted("It removed items seen in earlier runs, which has no equivalent.")
		return nil
	}
	switch c.String("compare", "allFields") {
	case "allFieldsExcept":
		return map[string]any{"compare": "except", "fields": splitFields(c.String("fieldsToExclude", ""))}
	case "selectedFields":
		return map[string]any{"compare": "selected", "fields": splitFields(c.String("fieldsToCompare", ""))}
	}
	return map[string]any{"compare": "all"}
}

func importSummarize(c *N8nNode) map[string]any {
	var aggs []any
	for _, f := range c.List("fieldsToSummarize.values") {
		op := str(f["aggregation"])
		if op == "" {
			op = "count"
		}
		if !slices.Contains(summarizeOps, op) {
			c.Note("It used %s on %v; it now counts.", op, f["field"])
			op = "count"
		}
		aggs = append(aggs, map[string]any{"operation": op, "field": f["field"]})
	}
	p := map[string]any{"aggregations": aggs}
	if g := splitFields(c.String("fieldsToSplitBy", "")); len(g) > 0 {
		p["groupBy"] = g
	}
	return p
}

func importDateTime(c *N8nNode) map[string]any {
	c.Note("Date & Time options differ here; check its settings.")
	ops := map[string]string{"getCurrentDate": "now", "addToDate": "add", "subtractFromDate": "subtract", "formatDate": "format",
		"extractDate": "extract", "getTimeBetweenDates": "difference", "roundDate": "round"}
	op, ok := ops[c.String("operation", "")]
	if !ok {
		op = "format"
	}
	p := map[string]any{"operation": op}
	if out := c.String("outputFieldName", ""); out != "" {
		p["outputField"] = out
	}
	switch op {
	case "add", "subtract":
		p["amount"] = c.Number("duration", 1)
		if u := c.String("timeUnit", "days"); slices.Contains(dateUnits, u) {
			p["unit"] = u
		}
	case "difference":
		p["startDate"], p["endDate"] = c.String("startDate", ""), c.String("endDate", "")
	}
	return p
}

func importCrypto(c *N8nNode) map[string]any {
	action := c.String("action", "hash")
	if !slices.Contains(cryptoActions, action) {
		c.Unconverted("Its %s action has no equivalent.", action)
		return nil
	}
	p := map[string]any{"action": action, "outputField": c.String("dataPropertyName", "data")}
	if action == "generate" {
		gen := map[string]string{"uuid": "uuid", "hex": "hex", "base64": "base64", "ascii": "hex"}[c.String("encodingType", "uuid")]
		p["generate"] = gen
		return p
	}
	p["value"] = c.String("value", "")
	algo := strings.ToLower(c.String("type", "sha256"))
	algo = strings.Replace(strings.Replace(algo, "sha3-", "sha3-", 1), "sha", "sha", 1)
	if !slices.Contains(cryptoAlgorithms, algo) {
		c.Note("Its %s algorithm has no equivalent; it now uses sha256.", algo)
		algo = "sha256"
	}
	p["algorithm"] = algo
	if enc := c.String("encoding", "hex"); slices.Contains(cryptoEncodings, enc) {
		p["encoding"] = enc
	}
	if action == "hmac" {
		c.Note("Enter its HMAC key again; secrets are not imported.")
	}
	return p
}

func importStop(c *N8nNode) map[string]any {
	if c.String("errorType", "errorMessage") == "errorObject" {
		return map[string]any{"errorType": "object", "object": c.String("errorObject", "{}")}
	}
	return map[string]any{"errorType": "message", "message": c.String("errorMessage", "")}
}

func importSubflow(c *N8nNode) map[string]any {
	c.Note("Choose the Flow it runs; workflow IDs don't carry over.")
	return map[string]any{"source": "items", "wait": c.Object("options")["waitForSubWorkflow"] != false}
}

// Helpers for exported values.

func asRows(v any) []map[string]any {
	var out []map[string]any
	list, _ := v.([]any)
	for _, e := range list {
		if m, ok := e.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func mapAt(m map[string]any, key string) map[string]any {
	v, _ := m[key].(map[string]any)
	return v
}

// stringValue keeps a field's value as text, the way the Builder edits
// it; expressions are already converted.
func stringValue(v any) any {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case float64, bool:
		return fmt.Sprint(x)
	}
	b, _ := json.Marshal(v)
	return string(b)
}

func splitFields(s string) []any {
	out := []any{}
	for _, f := range strings.Split(s, ",") {
		if f = strings.TrimSpace(f); f != "" {
			out = append(out, f)
		}
	}
	return out
}

var notFieldKey = regexp.MustCompile(`[^A-Za-z0-9_$-]+`)

// fieldKey is a form field's name here: its label with what an input
// name cannot hold replaced, unique among the fields so far.
func fieldKey(label string, used map[string]any) string {
	key := strings.Trim(notFieldKey.ReplaceAllString(label, "_"), "_")
	if key == "" || (key[0] >= '0' && key[0] <= '9') || key[0] == '-' {
		key = "field_" + key
	}
	if len(key) > 60 {
		key = key[:60]
	}
	out := key
	for i := 2; used[out] != nil; i++ {
		out = key + "_" + strconv.Itoa(i)
	}
	return out
}

var notSlug = regexp.MustCompile(`[^a-z0-9]+`)

func slug(s string) string {
	s = strings.Trim(notSlug.ReplaceAllString(strings.ToLower(s), "-"), "-")
	if s == "" {
		return "imported"
	}
	if len(s) > 60 {
		s = strings.Trim(s[:60], "-")
	}
	return s
}
