// Package instanceconfig declares Core's instance and worker configuration
// as one YAML document: general settings, executions, service logs,
// monitoring and worker groups. It exports the configuration, plans the
// changes a document makes, and applies them through Core's own API, so
// every change is validated and audited as if it were made in the UI.
package instanceconfig

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
	"gopkg.in/yaml.v3"

	"wemanageit/internal/platform"
)

// APIVersion and Kind identify the document.
const (
	APIVersion = "wemanageit.io/v1"
	Kind       = "Instance"
)

// section is a part of the configuration and the API that holds it.
type section struct {
	name string
	path string
	// fields are the keys a document may set.
	fields []string
}

// sections are the settings managed as single objects, in apply order.
var sections = []section{
	{"general", "/api/settings", []string{"instanceName", "refreshSeconds", "allowContainerRemoval", "logsRole", "inspectRole", "maskEnvironment", "quickAccessLimit", "healthTimeoutSeconds", "healthRetrySeconds", "healthRetryMaxSeconds"}},
	{"executions", "/api/jobs/settings", []string{"concurrency", "timeoutMinutes", "paused", "coreTags", "retentionDays", "problemRetentionDays"}},
	{"serviceLogs", "/api/service-logs/settings", []string{"retentionDays"}},
	{"monitoring", "/api/monitoring/settings", []string{"intervalSeconds", "retentionDays"}},
}

// groupFields are the keys a worker group may set; name identifies it.
var groupFields = []string{"name", "description", "tags", "concurrency", "dedicated", "initScript", "periodicScript", "periodicMinutes", "autoscale"}

// Document is an instance configuration.
type Document struct {
	APIVersion string `yaml:"apiVersion" json:"apiVersion"`
	Kind       string `yaml:"kind" json:"kind"`
	// Spec holds the sections; a section left out is not managed.
	Spec map[string]any `yaml:"spec" json:"spec"`
}

// Input is a document to plan or apply. Prune deletes worker groups the
// document does not list (only when it lists workerGroups).
type Input struct {
	Document string `json:"document"`
	Prune    bool   `json:"prune"`
}

// Export is the current configuration as a document.
type Export struct {
	Document string `json:"document"`
}

// FieldChange is one value a plan changes.
type FieldChange struct {
	Field string `json:"field"`
	From  any    `json:"from"`
	To    any    `json:"to"`
}

// Change is what a plan does to one section or worker group: create,
// update, delete or nothing (unchanged).
type Change struct {
	Section string        `json:"section"`
	Name    string        `json:"name,omitempty"`
	Action  string        `json:"action"`
	Fields  []FieldChange `json:"fields"`
	Error   string        `json:"error,omitempty"`
}

// Plan is the changes a document makes; Problems stop it from applying.
type Plan struct {
	Changes  []Change `json:"changes"`
	Problems []string `json:"problems"`
	Applied  bool     `json:"applied"`
}

// Module serves the configuration API. API is Core's private API handler,
// called in-process as the requester.
type Module struct {
	DB  *pgxpool.Pool
	API http.Handler
}

func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/instance/config", m.export)
	mux.HandleFunc("POST /api/instance/config/plan", m.plan)
	mux.HandleFunc("POST /api/instance/config/apply", m.apply)
}

// call runs a request against Core's API as the requester, in-process.
func (m *Module) call(r *http.Request, method, path string, body, out any) error {
	var reader *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		reader = bytes.NewReader(b)
	} else {
		reader = bytes.NewReader(nil)
	}
	req, err := http.NewRequestWithContext(r.Context(), method, "http://core"+path, reader)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-WMI-Request", "1")
	req.RemoteAddr = r.RemoteAddr
	req.Header.Set("User-Agent", r.Header.Get("User-Agent"))
	rec := httptest.NewRecorder()
	m.API.ServeHTTP(rec, req)
	if rec.Code >= 300 {
		var e struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &e)
		if e.Error == "" {
			e.Error = http.StatusText(rec.Code)
		}
		return errors.New(e.Error)
	}
	if out != nil {
		return json.Unmarshal(rec.Body.Bytes(), out)
	}
	return nil
}

// pick keeps the listed keys of an object.
func pick(v map[string]any, keys []string) map[string]any {
	out := map[string]any{}
	for _, k := range keys {
		if x, ok := v[k]; ok {
			out[k] = x
		}
	}
	return out
}

// current reads every section and worker group.
func (m *Module) current(r *http.Request) (map[string]map[string]any, map[string]map[string]any, error) {
	secs := map[string]map[string]any{}
	for _, s := range sections {
		var v map[string]any
		if err := m.call(r, "GET", s.path, nil, &v); err != nil {
			return nil, nil, fmt.Errorf("%s: %w", s.name, err)
		}
		secs[s.name] = pick(v, s.fields)
	}
	var list []map[string]any
	if err := m.call(r, "GET", "/api/worker-groups", nil, &list); err != nil {
		return nil, nil, fmt.Errorf("workerGroups: %w", err)
	}
	groups := map[string]map[string]any{}
	for _, g := range list {
		name, _ := g["name"].(string)
		groups[name] = g
	}
	return secs, groups, nil
}

func (m *Module) export(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	secs, groups, err := m.current(r)
	if err != nil {
		platform.Error(w, 500, "Could not read the configuration: "+err.Error())
		return
	}
	spec := yaml.Node{Kind: yaml.MappingNode}
	add := func(key string, v any) {
		var n yaml.Node
		_ = n.Encode(v)
		spec.Content = append(spec.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: key}, &n)
	}
	for _, s := range sections {
		add(s.name, ordered(secs[s.name], s.fields))
	}
	names := make([]string, 0, len(groups))
	for n := range groups {
		names = append(names, n)
	}
	sort.Strings(names)
	list := []yaml.Node{}
	for _, n := range names {
		list = append(list, ordered(pick(groups[n], groupFields), groupFields))
	}
	add("workerGroups", list)
	doc := yaml.Node{Kind: yaml.MappingNode, Content: []*yaml.Node{
		{Kind: yaml.ScalarNode, Value: "apiVersion"}, {Kind: yaml.ScalarNode, Value: APIVersion},
		{Kind: yaml.ScalarNode, Value: "kind"}, {Kind: yaml.ScalarNode, Value: Kind},
		{Kind: yaml.ScalarNode, Value: "spec"}, &spec,
	}}
	var buf bytes.Buffer
	buf.WriteString("# WeManageIt instance configuration. Apply with: wmi instance apply -f this-file\n# Sections left out are not changed; secrets are never part of it.\n")
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	_ = enc.Encode(&doc)
	if r.URL.Query().Get("format") == "yaml" {
		w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(buf.Bytes())
		return
	}
	platform.JSON(w, 200, Export{Document: buf.String()})
}

// ordered encodes an object with its keys in the given order.
func ordered(v map[string]any, keys []string) yaml.Node {
	n := yaml.Node{Kind: yaml.MappingNode}
	for _, k := range keys {
		x, ok := v[k]
		if !ok {
			continue
		}
		var val yaml.Node
		_ = val.Encode(x)
		n.Content = append(n.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: k}, &val)
	}
	return n
}

// Parse reads a document and checks its shape.
func Parse(text string) (Document, []string) {
	var d Document
	dec := yaml.NewDecoder(strings.NewReader(text))
	dec.KnownFields(true)
	if err := dec.Decode(&d); err != nil {
		return d, []string{"The document is not valid YAML: " + err.Error()}
	}
	var problems []string
	if d.APIVersion != APIVersion || d.Kind != Kind {
		problems = append(problems, fmt.Sprintf("Use apiVersion: %s and kind: %s", APIVersion, Kind))
	}
	known := map[string][]string{"workerGroups": nil}
	for _, s := range sections {
		known[s.name] = s.fields
	}
	for key, v := range d.Spec {
		fields, ok := known[key]
		if !ok {
			problems = append(problems, "spec."+key+" is not a section: use "+strings.Join(sortedKeys(known), ", "))
			continue
		}
		if key == "workerGroups" {
			list, ok := v.([]any)
			if !ok && v != nil {
				problems = append(problems, "spec.workerGroups is a list of worker groups")
				continue
			}
			seen := map[string]bool{}
			for i, item := range list {
				g, ok := item.(map[string]any)
				name, _ := g["name"].(string)
				if !ok || name == "" {
					problems = append(problems, fmt.Sprintf("spec.workerGroups[%d] needs a name", i))
					continue
				}
				if seen[name] {
					problems = append(problems, "spec.workerGroups lists "+name+" twice")
				}
				seen[name] = true
				for k := range g {
					if !slices.Contains(groupFields, k) {
						problems = append(problems, fmt.Sprintf("spec.workerGroups[%s].%s is not a worker group field", name, k))
					}
				}
			}
			continue
		}
		obj, ok := v.(map[string]any)
		if !ok {
			problems = append(problems, "spec."+key+" is an object")
			continue
		}
		for k := range obj {
			if !slices.Contains(fields, k) {
				problems = append(problems, fmt.Sprintf("spec.%s.%s is not a setting: use %s", key, k, strings.Join(fields, ", ")))
			}
		}
	}
	sort.Strings(problems)
	return d, problems
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// normal makes values comparable across YAML and JSON: numbers as
// float64, lists and objects recursively.
func normal(v any) any {
	b, _ := json.Marshal(v)
	var out any
	_ = json.Unmarshal(b, &out)
	return out
}

// diff lists the keys of want that differ from have.
func diff(have, want map[string]any) []FieldChange {
	out := []FieldChange{}
	for _, k := range sortedKeys(want) {
		a, b := normal(have[k]), normal(want[k])
		if !reflect.DeepEqual(a, b) {
			out = append(out, FieldChange{Field: k, From: have[k], To: want[k]})
		}
	}
	return out
}

// merge overlays want on have.
func merge(have, want map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range have {
		out[k] = v
	}
	for k, v := range want {
		out[k] = v
	}
	return out
}

// planFor computes the changes of a parsed document.
func (m *Module) planFor(r *http.Request, d Document, prune bool) (Plan, map[string]map[string]any, map[string]map[string]any, error) {
	p := Plan{Changes: []Change{}, Problems: []string{}}
	secs, groups, err := m.current(r)
	if err != nil {
		return p, nil, nil, err
	}
	for _, s := range sections {
		want, ok := d.Spec[s.name].(map[string]any)
		if !ok {
			continue
		}
		c := Change{Section: s.name, Action: "unchanged", Fields: diff(secs[s.name], want)}
		if len(c.Fields) > 0 {
			c.Action = "update"
		}
		p.Changes = append(p.Changes, c)
	}
	if raw, managed := d.Spec["workerGroups"]; managed {
		list, _ := raw.([]any)
		listed := map[string]bool{}
		for _, item := range list {
			g, _ := item.(map[string]any)
			name, _ := g["name"].(string)
			listed[name] = true
			have, exists := groups[name]
			c := Change{Section: "workerGroups", Name: name}
			if !exists {
				c.Action, c.Fields = "create", diff(map[string]any{}, g)
			} else {
				c.Fields = diff(pick(have, groupFields), g)
				c.Action = map[bool]string{true: "update", false: "unchanged"}[len(c.Fields) > 0]
			}
			p.Changes = append(p.Changes, c)
		}
		for _, name := range sortedKeys(groups) {
			if listed[name] {
				continue
			}
			c := Change{Section: "workerGroups", Name: name, Action: "keep", Fields: []FieldChange{}}
			if prune {
				c.Action = "delete"
			}
			p.Changes = append(p.Changes, c)
		}
	}
	return p, secs, groups, nil
}

func (m *Module) read(w http.ResponseWriter, r *http.Request) (Input, Document, bool) {
	var in Input
	if !platform.Decode(w, r, &in) {
		return in, Document{}, false
	}
	if len(in.Document) > 1<<20 {
		platform.Error(w, 400, "The document is larger than 1 MiB")
		return in, Document{}, false
	}
	d, problems := Parse(in.Document)
	if len(problems) > 0 {
		platform.JSON(w, 400, Plan{Changes: []Change{}, Problems: problems})
		return in, d, false
	}
	return in, d, true
}

func (m *Module) plan(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	in, d, ok := m.read(w, r)
	if !ok {
		return
	}
	p, _, _, err := m.planFor(r, d, in.Prune)
	if err != nil {
		platform.Error(w, 500, "Could not read the configuration: "+err.Error())
		return
	}
	platform.JSON(w, 200, p)
}

// apply makes the planned changes through Core's API, in order: settings,
// then worker groups created or updated, then deleted. A change the API
// refuses is reported with its error, and later changes still run; the
// response is 200 only when every change applied.
func (m *Module) apply(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	in, d, ok := m.read(w, r)
	if !ok {
		return
	}
	p, _, groups, err := m.planFor(r, d, in.Prune)
	if err != nil {
		platform.Error(w, 500, "Could not read the configuration: "+err.Error())
		return
	}
	failed := 0
	for i, c := range p.Changes {
		var err error
		switch {
		case c.Action == "unchanged" || c.Action == "keep":
			continue
		case c.Section != "workerGroups":
			want, _ := d.Spec[c.Section].(map[string]any)
			for _, s := range sections {
				if s.name == c.Section {
					// The document goes over everything the API returns (its
					// current version too), so fields it leaves out keep their
					// values and a document never needs a version.
					var full map[string]any
					if err = m.call(r, "GET", s.path, nil, &full); err == nil {
						err = m.call(r, "PUT", s.path, merge(full, want), nil)
					}
				}
			}
		case c.Action == "create":
			err = m.call(r, "POST", "/api/worker-groups", groupBody(d, c.Name, nil), nil)
		case c.Action == "update":
			have := groups[c.Name]
			body := groupBody(d, c.Name, pick(have, groupFields))
			body["version"] = have["version"]
			err = m.call(r, "PUT", "/api/worker-groups/"+c.Name, body, nil)
		case c.Action == "delete":
			err = m.call(r, "DELETE", "/api/worker-groups/"+c.Name, map[string]any{"version": groups[c.Name]["version"]}, nil)
		}
		if err != nil {
			p.Changes[i].Error = err.Error()
			failed++
		}
	}
	p.Applied = failed == 0
	outcome := "success"
	if failed > 0 {
		outcome = "failure"
	}
	platform.Audit(m.DB, r, "instance.config.apply", fmt.Sprintf("%d changes", len(p.Changes)), outcome)
	code := 200
	if failed > 0 {
		code = 422
	}
	platform.JSON(w, code, p)
}

// groupBody is a worker group's document entry over what it has now.
func groupBody(d Document, name string, have map[string]any) map[string]any {
	list, _ := d.Spec["workerGroups"].([]any)
	for _, item := range list {
		if g, _ := item.(map[string]any); g["name"] == name {
			if have == nil {
				have = map[string]any{}
			}
			return merge(have, g)
		}
	}
	return map[string]any{"name": name}
}
