package work

// Project and workflow configuration as YAML, for GitOps and for sharing
// templates between organisations and instances. Files name statuses,
// issue types and link types by name, never by ID, so they move between
// instances. Importing goes through the same handlers as the screens, so
// every check, right and audit entry applies; a check (dry run) resolves
// everything and writes nothing.
//
// What a file cannot carry safely is left out and said so: webhook
// addresses (they may hold credentials) and Flows (they belong to one
// instance). A workflow that had them must have them set again before it
// is published.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"

	"github.com/jackc/pgx/v5"
	"gopkg.in/yaml.v3"

	"wemanageit/internal/platform"
)

const (
	configFileVersion = 1
	configMaxBytes    = 1 << 20
)

// WorkflowFile is a workflow as YAML: statuses, issue types and link types
// by name.
type WorkflowFile struct {
	Kind        string       `json:"kind"`
	Version     int          `json:"version"`
	Name        string       `json:"name"`
	Description string       `json:"description,omitempty"`
	Initial     string       `json:"initial"`
	Statuses    []string     `json:"statuses"`
	Transitions []Transition `json:"transitions"`
}

// ProjectFile is a project's configuration as YAML: its settings,
// issue types, components and the workflow of each issue type, with those
// workflows included so the file stands alone.
type ProjectFile struct {
	Kind        string            `json:"kind"`
	Version     int               `json:"version"`
	Key         string            `json:"key"`
	Name        string            `json:"name"`
	Description string            `json:"description,omitempty"`
	Template    string            `json:"template"`
	Category    string            `json:"category,omitempty"`
	IssueTypes  []string          `json:"issueTypes"`
	Components  []ComponentFile   `json:"components,omitempty"`
	Workflow    string            `json:"workflow"`
	TypeFlows   map[string]string `json:"typeWorkflows,omitempty"`
	Workflows   []WorkflowFile    `json:"workflows"`
	Notes       []string          `json:"notes,omitempty"`
}

// ComponentFile is a component without its lead or team (people and
// teams belong to one organisation).
type ComponentFile struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

// ConfigImportResult says what an import did, or would do on a check.
type ConfigImportResult struct {
	Check bool `json:"check"`
	// Project is the new project's key; Workflows the workflows made, and
	// Reused those of the same name that were used instead.
	Project   string   `json:"project,omitempty"`
	Workflows []string `json:"workflows"`
	Reused    []string `json:"reused"`
	Notes     []string `json:"notes"`
	// made are the workflows a make created, for a rollback.
	made []string
}

// names maps a tenant's statuses, issue types and link types both ways.
type names struct {
	status, statusID, issueType, typeID, link, linkID map[string]string
	// group and groupID name the groups conditions name: files carry
	// group names, never IDs.
	group, groupID map[string]string
}

func (m *Module) names(ctx context.Context) (names, error) {
	n := names{map[string]string{}, map[string]string{}, map[string]string{}, map[string]string{}, map[string]string{}, map[string]string{}, map[string]string{}, map[string]string{}}
	rows, err := m.DB.Query(ctx, `SELECT id::text,name FROM iam_groups WHERE tenant_id=$1 LIMIT 5000`, tenantOf(ctx))
	if err != nil {
		return n, err
	}
	for rows.Next() {
		var id, name string
		if rows.Scan(&id, &name) == nil {
			n.group[id], n.groupID[strings.ToLower(name)] = name, id
		}
	}
	rows.Close()
	statuses, err := m.statuses(ctx)
	if err != nil {
		return n, err
	}
	for _, s := range statuses {
		n.status[s.ID] = s.Name
		// Files make shared workflows, which use shared statuses.
		if s.OwnerID == "" {
			n.statusID[strings.ToLower(s.Name)] = s.ID
		}
	}
	types, err := m.issueTypes(ctx)
	if err != nil {
		return n, err
	}
	for _, t := range types {
		n.issueType[t.ID], n.typeID[strings.ToLower(t.Name)] = t.Name, t.ID
	}
	links, err := m.linkTypes(ctx)
	if err != nil {
		return n, err
	}
	for _, l := range links {
		n.link[l.ID], n.linkID[strings.ToLower(l.Name)] = l.Name, l.ID
	}
	return n, nil
}

// toFile turns a definition's IDs into names, leaving out what a file
// must not carry.
func (n names) toFile(name, description string, d Definition) (WorkflowFile, []string) {
	var notes []string
	f := WorkflowFile{Kind: "workflow", Version: configFileVersion, Name: name, Description: description, Initial: n.status[d.Initial], Statuses: []string{}, Transitions: []Transition{}}
	for _, s := range d.Statuses {
		f.Statuses = append(f.Statuses, n.status[s])
	}
	for _, t := range d.Transitions {
		t.To = n.status[t.To]
		from := []string{}
		for _, s := range t.From {
			from = append(from, n.status[s])
		}
		t.From = from
		for _, list := range [][]Step{t.Conditions, t.Validators, t.Actions} {
			for i := range list {
				s := &list[i]
				if s.LinkTypeID != "" {
					s.LinkTypeID = n.link[s.LinkTypeID]
				}
				if s.TypeID != "" {
					s.TypeID = n.issueType[s.TypeID]
				}
				// Groups go by name; a person is never part of a file.
				groups := []string{}
				for _, g := range s.Groups {
					if gname := n.group[g]; gname != "" {
						groups = append(groups, gname)
					} else {
						notes = append(notes, fmt.Sprintf("%s, %s: a group that no longer exists was left out.", name, t.Name))
					}
				}
				if len(s.Groups) > 0 {
					s.Groups = groups
				}
				if s.Type == "assign" && uuidPattern.MatchString(s.To) {
					s.To = "none"
					notes = append(notes, fmt.Sprintf("%s, %s: assigning to a person was changed to no one; people are not part of the file.", name, t.Name))
				}
				switch s.Type {
				case "webhook":
					s.URL = ""
					notes = append(notes, fmt.Sprintf("%s, %s: the webhook address is left out; set it again before publishing.", name, t.Name))
				case "flow":
					s.FlowID = ""
					notes = append(notes, fmt.Sprintf("%s, %s: the Flow is left out; choose it again before publishing.", name, t.Name))
				}
			}
		}
		f.Transitions = append(f.Transitions, t)
	}
	return f, notes
}

// fromFile turns a file's names back into this organisation's IDs.
func (n names) fromFile(f WorkflowFile, notes *[]string) (Definition, error) {
	status := func(name string) (string, error) {
		if id := n.statusID[strings.ToLower(strings.TrimSpace(name))]; id != "" {
			return id, nil
		}
		return "", refuse(400, fmt.Sprintf("%s: there is no status %q here; add it under Work Settings, Statuses", Cut(f.Name, 80), Cut(name, 80)))
	}
	d := Definition{Statuses: []string{}, Transitions: []Transition{}}
	var err error
	if len(f.Statuses) > 50 || len(f.Transitions) > 200 {
		return d, refuse(400, "A workflow has at most 50 statuses and 200 transitions")
	}
	for _, s := range f.Statuses {
		id, err := status(s)
		if err != nil {
			return d, err
		}
		d.Statuses = append(d.Statuses, id)
	}
	if f.Initial != "" {
		if d.Initial, err = status(f.Initial); err != nil {
			return d, err
		}
	}
	for _, t := range f.Transitions {
		if t.To, err = status(t.To); err != nil {
			return d, err
		}
		from := []string{}
		for _, s := range t.From {
			id, err := status(s)
			if err != nil {
				return d, err
			}
			from = append(from, id)
		}
		t.From = from
		// Webhook and Flow actions without their address or Flow (a file
		// leaves them out) are dropped, said in the notes; they are actions,
		// so dropping one never lets more people through.
		kept := []Step{}
		for _, s := range t.Actions {
			if (s.Type == "webhook" && s.URL == "") || (s.Type == "flow" && s.FlowID == "") {
				*notes = append(*notes, fmt.Sprintf("%s, %s: a %s action without its target was left out; add it again.", Cut(f.Name, 80), Cut(t.Name, 60), s.Type))
				continue
			}
			kept = append(kept, s)
		}
		t.Actions = kept
		for _, list := range [][]Step{t.Conditions, t.Validators, t.Actions} {
			for i := range list {
				s := &list[i]
				if s.LinkTypeID != "" {
					if s.LinkTypeID = n.linkID[strings.ToLower(s.LinkTypeID)]; s.LinkTypeID == "" {
						return d, refuse(400, fmt.Sprintf("%s, %s: a link type it names is not here", Cut(f.Name, 80), Cut(t.Name, 60)))
					}
				}
				if s.TypeID != "" {
					if s.TypeID = n.typeID[strings.ToLower(s.TypeID)]; s.TypeID == "" {
						return d, refuse(400, fmt.Sprintf("%s, %s: an issue type it names is not here", Cut(f.Name, 80), Cut(t.Name, 60)))
					}
				}
				// Groups are named; one missing here refuses the file rather than
				// change who passes a condition.
				for gi, g := range s.Groups {
					id := n.groupID[strings.ToLower(strings.TrimSpace(g))]
					if id == "" {
						return d, refuse(400, fmt.Sprintf("%s, %s: there is no group %q here; add it, or change the file", Cut(f.Name, 80), Cut(t.Name, 60), Cut(g, 80)))
					}
					s.Groups[gi] = id
				}
				if s.Type == "assign" && uuidPattern.MatchString(s.To) {
					s.To = "none"
					*notes = append(*notes, fmt.Sprintf("%s, %s: assigning to a person was changed to no one; people are not part of a file.", Cut(f.Name, 80), Cut(t.Name, 60)))
				}
			}
		}
		d.Transitions = append(d.Transitions, t)
	}
	return d, nil
}

// writeYAML answers v as a YAML file, keyed as the JSON API is.
func writeYAML(w http.ResponseWriter, name string, v any) {
	raw, err := json.Marshal(v)
	if err != nil {
		fail(w, err, "Configuration")
		return
	}
	var tree any
	_ = json.Unmarshal(raw, &tree)
	var b bytes.Buffer
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	if err := enc.Encode(tree); err != nil {
		fail(w, err, "Configuration")
		return
	}
	w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+cleanName(name)+`"`)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(b.Bytes())
}

// readYAML reads a YAML (or JSON) body into v, refusing unknown keys.
func readYAML(w http.ResponseWriter, r *http.Request, v any) bool {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, configMaxBytes))
	if err != nil {
		platform.Error(w, 413, "The file is larger than 1 MB")
		return false
	}
	var tree any
	if err := yaml.Unmarshal(body, &tree); err != nil {
		platform.Error(w, 400, "The file is not valid YAML")
		return false
	}
	raw, err := json.Marshal(tree)
	if err != nil {
		platform.Error(w, 400, "The file holds values YAML for Work cannot have (such as maps with keys that are not text)")
		return false
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		platform.Error(w, 400, "The file does not match: "+Cut(err.Error(), 200))
		return false
	}
	return true
}

// inner runs one of Work's own handlers as the caller, so an import gets
// the same checks, rights and audit as the screens.
func (m *Module) inner(r *http.Request, h http.HandlerFunc, method string, values map[string]string, body any) (int, []byte) {
	raw, _ := json.Marshal(body)
	q := r.Clone(r.Context())
	q.Method = method
	q.URL.RawQuery = ""
	q.Body = io.NopCloser(bytes.NewReader(raw))
	q.ContentLength = int64(len(raw))
	q.Header = r.Header.Clone()
	q.Header.Set("Content-Type", "application/json")
	for k, v := range values {
		q.SetPathValue(k, v)
	}
	rec := httptest.NewRecorder()
	h(rec, q)
	return rec.Code, rec.Body.Bytes()
}

// innerError is a handler's refusal as this request's.
func innerError(code int, body []byte, what string) error {
	var e struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(body, &e)
	if e.Error == "" {
		e.Error = what + " could not be saved"
	}
	if code >= 500 {
		return fmt.Errorf("%s: %s", what, e.Error)
	}
	return refuse(code, what+": "+e.Error)
}

func (m *Module) workflowYAML(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	wf, _, ok := m.ownWorkflow(w, r, "export workflows")
	if !ok {
		return
	}
	def := wf.Definition
	if r.URL.Query().Get("draft") == "true" && wf.Draft != nil {
		def = *wf.Draft
	}
	n, err := m.names(ctx)
	if err != nil {
		fail(w, err, "Workflow")
		return
	}
	f, _ := n.toFile(wf.Name, wf.Description, def)
	writeYAML(w, slug(wf.Name)+".workflow.yaml", f)
}

// importWorkflow makes a workflow from a file, as a draft to review and
// publish; check=true only checks it.
func (m *Module) importWorkflow(w http.ResponseWriter, r *http.Request) {
	if !mayAdminWork(m.viewer(r)) {
		platform.Error(w, 403, "Only administrators import workflows")
		return
	}
	var f WorkflowFile
	if !readYAML(w, r, &f) {
		return
	}
	check := r.URL.Query().Get("check") == "true"
	res, err := m.makeWorkflows(r, []WorkflowFile{f}, check, false)
	if err != nil {
		fail(w, err, "Workflow")
		return
	}
	platform.JSON(w, map[bool]int{true: 200, false: 201}[check], res)
}

// makeWorkflows checks files and, unless check, creates each as a draft;
// publish publishes the new ones (for a new project). With reuse, a
// published workflow of the same name is used instead of a copy.
func (m *Module) makeWorkflows(r *http.Request, files []WorkflowFile, check, reuse bool) (ConfigImportResult, error) {
	ctx := r.Context()
	res := ConfigImportResult{Check: check, Workflows: []string{}, Reused: []string{}, Notes: []string{}}
	if err := m.ensure(ctx); err != nil {
		return res, err
	}
	n, err := m.names(ctx)
	if err != nil {
		return res, err
	}
	type planned struct {
		f   WorkflowFile
		def Definition
	}
	var todo []planned
	seen := map[string]bool{}
	for _, f := range files {
		if f.Kind != "workflow" || f.Version != configFileVersion {
			return res, refuse(400, "A workflow file has kind workflow and version 1")
		}
		in, err := workflowMeta(WorkflowInput{Name: f.Name, Description: f.Description})
		if err != nil {
			return res, err
		}
		f.Name, f.Description = in.Name, in.Description
		if seen[strings.ToLower(f.Name)] {
			return res, refuse(400, "Two workflows are named "+f.Name)
		}
		seen[strings.ToLower(f.Name)] = true
		def, err := n.fromFile(f, &res.Notes)
		if err != nil {
			return res, err
		}
		if def, err = m.checkDefinition(ctx, def, "", false); err != nil {
			return res, refuse(400, f.Name+": "+err.Error())
		}
		// Any workflow of the name counts, drafts and archived ones too, so
		// a make never fails half-way on a name; only a published one in use
		// may be reused.
		var existing string
		var usable bool
		_ = m.DB.QueryRow(ctx, `SELECT id::text,NOT archived AND published>0 FROM work_workflows WHERE tenant_id=$1 AND project_id IS NULL AND lower(name)=lower($2)
 ORDER BY (NOT archived AND published>0) DESC LIMIT 1`, tenantOf(ctx), f.Name).Scan(&existing, &usable)
		if existing != "" && reuse && usable {
			res.Reused = append(res.Reused, f.Name)
			continue
		}
		if existing != "" {
			return res, refuse(409, "A workflow named "+f.Name+" exists (published, draft or archived); rename the file's workflow")
		}
		todo = append(todo, planned{f, def})
	}
	for _, p := range todo {
		res.Workflows = append(res.Workflows, p.f.Name)
		if check {
			continue
		}
		code, body := m.inner(r, m.createWorkflow, "POST", nil, WorkflowInput{Name: p.f.Name, Description: p.f.Description})
		if code != 201 {
			return res, innerError(code, body, p.f.Name)
		}
		var wf Workflow
		_ = json.Unmarshal(body, &wf)
		res.made = append(res.made, wf.ID)
		code, body = m.inner(r, m.saveDraft, "PUT", map[string]string{"id": wf.ID}, DraftInput{Definition: p.def, Version: wf.Version})
		if code != 200 {
			return res, innerError(code, body, p.f.Name)
		}
	}
	return res, nil
}

// projectYAML exports a project's configuration with its workflows.
func (m *Module) projectYAML(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	p, can, err := m.project(ctx, v, r.PathValue("project"))
	if err != nil {
		fail(w, err, "Project")
		return
	}
	if !can["administer"] {
		platform.Error(w, 403, "Only project administrators export its configuration")
		return
	}
	code, body := m.inner(r, m.getProject, "GET", map[string]string{"project": p.ID}, nil)
	if code != 200 {
		fail(w, innerError(code, body, "Project"), "Project")
		return
	}
	var pr Project
	_ = json.Unmarshal(body, &pr)
	n, err := m.names(ctx)
	if err != nil {
		fail(w, err, "Project")
		return
	}
	f := ProjectFile{Kind: "project", Version: configFileVersion, Key: pr.Key, Name: pr.Name, Description: pr.Description, Template: pr.Template, Category: pr.Category,
		IssueTypes: []string{}, TypeFlows: map[string]string{}, Workflows: []WorkflowFile{}}
	for _, id := range pr.IssueTypeIDs {
		f.IssueTypes = append(f.IssueTypes, n.issueType[id])
	}
	comps, err := m.components(ctx, p.ID)
	if err != nil {
		fail(w, err, "Project")
		return
	}
	for _, c := range comps {
		if !c.Archived {
			f.Components = append(f.Components, ComponentFile{Name: c.Name, Description: c.Description})
		}
	}
	flows, err := m.projectWorkflows(ctx, p.ID)
	if err != nil {
		fail(w, err, "Project")
		return
	}
	added := map[string]bool{}
	add := func(id string) string {
		wf, err := m.workflow(ctx, id)
		if err != nil {
			return ""
		}
		if !added[id] {
			added[id] = true
			file, notes := n.toFile(wf.Name, wf.Description, wf.Definition)
			f.Workflows = append(f.Workflows, file)
			f.Notes = append(f.Notes, notes...)
		}
		return wf.Name
	}
	f.Workflow = add(flows.Default)
	for _, a := range flows.Types {
		if name := add(a.WorkflowID); name != "" {
			f.TypeFlows[n.issueType[a.TypeID]] = name
		}
	}
	f.Notes = append(f.Notes, "People (the lead, component leads), rights, boards, issues and versions are not part of the file.")
	writeYAML(w, strings.ToLower(pr.Key)+".project.yaml", f)
}

// importProject makes a new project from a file: key (a query parameter)
// overrides the file's. Workflows of the same name that are published are
// used; the others are made and published, which needs a Work
// administrator. check=true checks everything and writes nothing.
func (m *Module) importProject(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	var f ProjectFile
	if !readYAML(w, r, &f) {
		return
	}
	q := r.URL.Query()
	check := q.Get("check") == "true"
	if f.Kind != "project" || f.Version != configFileVersion {
		platform.Error(w, 400, "A project file has kind project and version 1")
		return
	}
	if k := strings.TrimSpace(q.Get("key")); k != "" {
		f.Key = k
	}
	if n := strings.TrimSpace(q.Get("name")); n != "" {
		f.Name = n
	}
	if len(f.Components) > 200 || len(f.Workflows) > 20 || len(f.IssueTypes) > 50 {
		platform.Error(w, 400, "A project file has at most 50 issue types, 200 components and 20 workflows")
		return
	}
	n, err := m.names(ctx)
	if err != nil {
		fail(w, err, "Project")
		return
	}
	in := ProjectInput{Key: f.Key, Name: f.Name, Description: f.Description, Template: f.Template, Category: f.Category, IssueTypeIDs: []string{}}
	for _, t := range f.IssueTypes {
		id := n.typeID[strings.ToLower(strings.TrimSpace(t))]
		if id == "" {
			platform.Error(w, 400, fmt.Sprintf("There is no issue type %q here; add it under Work Settings, Issue Types", Cut(t, 80)))
			return
		}
		in.IssueTypeIDs = append(in.IssueTypeIDs, id)
	}
	if in, err = m.projectInput(ctx, in); err != nil {
		fail(w, err, "Project")
		return
	}
	var exists bool
	_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM work_projects WHERE tenant_id=$1 AND key=$2)`, tenantOf(ctx), in.Key).Scan(&exists)
	if exists {
		platform.Error(w, 409, "A project with the key "+in.Key+" exists; choose another key")
		return
	}
	named := map[string]bool{}
	for _, wf := range f.Workflows {
		named[strings.ToLower(wf.Name)] = true
	}
	for _, name := range append([]string{f.Workflow}, mapValues(f.TypeFlows)...) {
		if name != "" && !named[strings.ToLower(name)] {
			var id string
			_ = m.DB.QueryRow(ctx, `SELECT id::text FROM work_workflows WHERE tenant_id=$1 AND project_id IS NULL AND lower(name)=lower($2) AND NOT archived AND published>0 LIMIT 1`, tenantOf(ctx), name).Scan(&id)
			if id == "" {
				platform.Error(w, 400, "The file names a workflow it does not include: "+Cut(name, 80))
				return
			}
		}
	}
	for t := range f.TypeFlows {
		if id := n.typeID[strings.ToLower(t)]; id == "" || !containsString(in.IssueTypeIDs, id) {
			platform.Error(w, 400, fmt.Sprintf("typeWorkflows names %q, which is not one of the project's issue types", Cut(t, 80)))
			return
		}
	}
	// Workflows: checked always; new ones need a Work administrator.
	res, err := m.makeWorkflows(r, f.Workflows, true, true)
	if err != nil {
		fail(w, err, "Project")
		return
	}
	if len(res.Workflows) > 0 && !mayAdminWork(v) {
		platform.Error(w, 403, "The file brings new workflows; only administrators add workflows")
		return
	}
	res.Project = in.Key
	res.Notes = append(res.Notes, f.Notes...)
	if check {
		platform.JSON(w, 200, res)
		return
	}
	code, body := m.inner(r, m.createProject, "POST", nil, in)
	if code != 201 {
		fail(w, innerError(code, body, "Project"), "Project")
		return
	}
	var pr Project
	_ = json.Unmarshal(body, &pr)
	// From here a failure takes back everything this import made, so a
	// failed import leaves no half-made project or workflows.
	var made []string
	undo := func(err error) {
		m.undoProjectImport(ctx, r, pr.ID, in.Key, made)
		fail(w, refuse(409, "The project could not be made, and nothing was kept: "+importMessage(err)), "Project")
	}
	for _, c := range f.Components {
		if code, body := m.inner(r, m.createComponent, "POST", map[string]string{"project": pr.ID}, ComponentInput{Name: c.Name, Description: c.Description}); code != 201 {
			undo(innerError(code, body, "Component "+Cut(c.Name, 80)))
			return
		}
	}
	mk, err := m.makeWorkflows(r, f.Workflows, false, true)
	made = mk.made
	if err != nil {
		undo(err)
		return
	}
	ids := map[string]string{}
	for _, name := range append(mk.Workflows, mk.Reused...) {
		var id string
		var version int
		var draft bool
		_ = m.DB.QueryRow(ctx, `SELECT id::text,version,draft IS NOT NULL FROM work_workflows WHERE tenant_id=$1 AND project_id IS NULL AND lower(name)=lower($2) AND NOT archived ORDER BY published DESC LIMIT 1`, tenantOf(ctx), name).Scan(&id, &version, &draft)
		if draft && containsString(mk.Workflows, name) {
			// A workflow made here for the new project is published so the
			// project can use it; it has no issues yet.
			if code, body := m.inner(r, m.publish, "POST", map[string]string{"id": id}, PublishInput{Version: version, Note: "Imported with project " + in.Key}); code != 200 {
				undo(innerError(code, body, name))
				return
			}
		}
		ids[strings.ToLower(name)] = id
	}
	for _, name := range append([]string{f.Workflow}, mapValues(f.TypeFlows)...) {
		if name != "" && ids[strings.ToLower(name)] == "" {
			var id string
			_ = m.DB.QueryRow(ctx, `SELECT id::text FROM work_workflows WHERE tenant_id=$1 AND project_id IS NULL AND lower(name)=lower($2) AND NOT archived AND published>0 LIMIT 1`, tenantOf(ctx), name).Scan(&id)
			ids[strings.ToLower(name)] = id
		}
	}
	if def := ids[strings.ToLower(f.Workflow)]; def != "" {
		pw := ProjectWorkflows{Default: def, Types: []WorkflowAssignment{}}
		for t, name := range f.TypeFlows {
			if id := ids[strings.ToLower(name)]; id != "" {
				pw.Types = append(pw.Types, WorkflowAssignment{TypeID: n.typeID[strings.ToLower(t)], WorkflowID: id})
			}
		}
		if code, body := m.inner(r, m.putProjectWorkflows, "PUT", map[string]string{"project": pr.ID}, pw); code != 200 {
			undo(innerError(code, body, "Workflows"))
			return
		}
	}
	res.Workflows, res.Reused, res.Check = mk.Workflows, mk.Reused, false
	platform.JSON(w, 201, res)
}

// undoProjectImport takes back what a failed project import made: the new
// project (which has no issues yet) with its first board, components, rights
// and workflow choices, and the workflows made for it. It is the import's own
// rollback, in one transaction.
func (m *Module) undoProjectImport(ctx context.Context, r *http.Request, projectID, key string, workflows []string) {
	bg := context.WithoutCancel(ctx)
	t := tenantOf(ctx)
	if workflows == nil {
		workflows = []string{}
	}
	err := pgx.BeginFunc(bg, m.DB, func(tx pgx.Tx) error {
		// Every statement names the tenant, the project and the workflows
		// ($1, $2, $3), so each reads them all.
		for _, q := range []string{
			`DELETE FROM work_request_types WHERE tenant_id=$1 AND project_id::text=$2 AND $3::text[] IS NOT NULL`,
			`DELETE FROM work_forms WHERE tenant_id=$1 AND project_id::text=$2 AND $3::text[] IS NOT NULL`,
			// A field for this project alone is archived, never opened to all.
			`UPDATE work_field_defs SET archived=archived OR cardinality(project_ids)=1,project_ids=CASE WHEN cardinality(project_ids)=1 THEN project_ids ELSE array_remove(project_ids,$2::text::uuid) END WHERE tenant_id=$1 AND $2::text::uuid=ANY(project_ids) AND $3::text[] IS NOT NULL`,
			`DELETE FROM work_boards WHERE tenant_id=$1 AND project_id::text=$2 AND $3::text[] IS NOT NULL`,
			`DELETE FROM work_components WHERE tenant_id=$1 AND project_id::text=$2 AND $3::text[] IS NOT NULL`,
			`DELETE FROM work_workflow_assignments WHERE tenant_id=$1 AND (project_id::text=$2 OR workflow_id::text=ANY($3))`,
			`DELETE FROM work_project_rules WHERE tenant_id=$1 AND project_id::text=$2 AND $3::text[] IS NOT NULL`,
			`DELETE FROM work_workflow_versions WHERE tenant_id=$1 AND workflow_id::text=ANY($3) AND $2::text IS NOT NULL`,
			`DELETE FROM work_workflows WHERE tenant_id=$1 AND id::text=ANY($3) AND $2::text IS NOT NULL`,
			`DELETE FROM work_projects WHERE tenant_id=$1 AND id::text=$2 AND $3::text[] IS NOT NULL AND NOT EXISTS(SELECT 1 FROM work_issues WHERE tenant_id=$1 AND project_id::text=$2)`,
		} {
			if _, err := tx.Exec(bg, q, t, projectID, workflows); err != nil {
				return err
			}
		}
		return platform.AuditTx(bg, tx, r, "work.project.import.undo", key, "success", nil, map[string]any{"project": projectID, "workflows": workflows})
	})
	if err != nil {
		slog.Error("work: a failed project import could not be taken back", "project", key, "error", err)
	}
}
func mapValues(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for _, v := range m {
		out = append(out, v)
	}
	return out
}

func containsString(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
