// Package templates is the application catalog: built-in, community and
// custom templates for Compose stacks and Kubernetes applications, with
// parameters; catalogs that publish templates to people who are not
// administrators; and the deployments made from them, which can be
// self-service within fleet guardrails.
package templates

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/fleets"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/stacks"
	"wemanageit/internal/netguard"
	"wemanageit/internal/params"
	"wemanageit/internal/platform"
)

//go:embed builtin.json
var builtinJSON []byte

type Module struct {
	DB     *pgxpool.Pool
	Vault  *platform.Vault
	Jobs   *jobs.Module
	Stacks *stacks.Module
	Fleets *fleets.Module
	// Apply and Delete change Kubernetes objects.
	Apply  func(ctx context.Context, environmentID string, objects []map[string]any, out io.Writer) error
	Delete func(ctx context.Context, environmentID string, objects []map[string]any, out io.Writer) error
	// KubeGate refuses Kubernetes deployments where a cluster deploys
	// from Git only; source is builtin, community or custom.
	KubeGate func(ctx context.Context, environmentID, namespace string, u platform.User, source string) error
	// HTTP fetches community template lists; nil uses a client with a
	// timeout.
	HTTP *http.Client
	// Addon resolves "addon:<id>" templates: Core add-ons deploy through
	// the same path as templates but are not listed with them.
	Addon func(id string) (Template, bool)
}

// Template is an application definition with parameters.
type Template struct {
	ID          string      `json:"id"`
	Name        string      `json:"name"`
	Title       string      `json:"title"`
	Description string      `json:"description"`
	Logo        string      `json:"logo"`
	Categories  []string    `json:"categories"`
	Kind        string      `json:"kind"`   // compose or kubernetes
	Source      string      `json:"source"` // builtin, community or custom
	SourceURL   string      `json:"sourceUrl,omitempty"`
	Definition  string      `json:"definition"`
	Parameters  []Parameter `json:"parameters"`
	Note        string      `json:"note"`
	Version     int         `json:"version"`
	UpdatedAt   *time.Time  `json:"updatedAt,omitempty"`
	UpdatedBy   string      `json:"updatedBy,omitempty"`
}

// Parameter is a value people fill in when they deploy a template.
type Parameter struct {
	Name        string   `json:"name"`
	Label       string   `json:"label"`
	Description string   `json:"description,omitempty"`
	Type        string   `json:"type,omitempty"` // text, number, boolean, select or password
	Default     string   `json:"default,omitempty"`
	Required    bool     `json:"required,omitempty"`
	Options     []Option `json:"options,omitempty"`
	// Preset fixes the value to Default: people deploying the template
	// cannot change it, and only administrators see it.
	Preset bool `json:"preset,omitempty"`
	// MaxLength raises the 4096-byte limit on a value, up to 32768, for
	// values Core fills in such as a rendered configuration.
	MaxLength int `json:"maxLength,omitempty"`
}

type Option struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

var (
	slug       = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)
	categoryRe = regexp.MustCompile(`^[a-z0-9][a-z0-9 -]{0,39}$`)
)

const schema = `CREATE TABLE app_templates(id uuid PRIMARY KEY,name text NOT NULL UNIQUE,title text NOT NULL,description text NOT NULL DEFAULT '',
 logo text NOT NULL DEFAULT '',categories text[] NOT NULL DEFAULT '{}',kind text NOT NULL CHECK(kind IN ('compose','kubernetes')),
 source text NOT NULL DEFAULT 'custom' CHECK(source IN ('custom','community')),source_url text NOT NULL DEFAULT '',
 definition text NOT NULL,parameters jsonb NOT NULL DEFAULT '[]',note text NOT NULL DEFAULT '',
 version integer NOT NULL DEFAULT 1,updated_at timestamptz NOT NULL DEFAULT now(),updated_by text NOT NULL DEFAULT '');
CREATE TABLE app_catalogs(id uuid PRIMARY KEY,name text NOT NULL UNIQUE,description text NOT NULL DEFAULT '',
 entries jsonb NOT NULL DEFAULT '[]',group_ids uuid[] NOT NULL DEFAULT '{}',published boolean NOT NULL DEFAULT false,
 owner_id uuid REFERENCES users(id) ON DELETE SET NULL,version integer NOT NULL DEFAULT 1,updated_at timestamptz NOT NULL DEFAULT now(),updated_by text NOT NULL DEFAULT '');
CREATE TABLE app_deployments(id uuid PRIMARY KEY,template_id text NOT NULL,template_title text NOT NULL,kind text NOT NULL,
 catalog_id uuid REFERENCES app_catalogs(id) ON DELETE SET NULL,environment_id uuid NOT NULL REFERENCES environments(id) ON DELETE CASCADE,
 name text NOT NULL,namespace text NOT NULL DEFAULT '',parameters text NOT NULL DEFAULT '',rendered text NOT NULL DEFAULT '',
 state text NOT NULL CHECK(state IN ('pending','active','rejected','removed')),job_id uuid,
 requested_by uuid REFERENCES users(id) ON DELETE SET NULL,requested_by_name text NOT NULL,decided_by text NOT NULL DEFAULT '',note text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now(),updated_at timestamptz NOT NULL DEFAULT now());
CREATE UNIQUE INDEX app_deployments_active ON app_deployments(environment_id,kind,namespace,name) WHERE state IN ('pending','active');
CREATE INDEX app_deployments_requester ON app_deployments(requested_by,state);`

var migrations = []string{schema}

func New(ctx context.Context, db *pgxpool.Pool, vault *platform.Vault, queue *jobs.Module, s *stacks.Module, f *fleets.Module) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.templates.schema'))`); err != nil {
		return nil, err
	}
	for i, sql := range migrations {
		var applied bool
		if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='templates' AND version=$1)`, i+1).Scan(&applied); err != nil {
			return nil, err
		}
		if !applied {
			if _, err = tx.Exec(ctx, sql); err != nil {
				return nil, err
			}
			if _, err = tx.Exec(ctx, `INSERT INTO module_migrations VALUES('templates',$1)`, i+1); err != nil {
				return nil, err
			}
		}
	}
	if _, err = Builtin(); err != nil {
		return nil, fmt.Errorf("built-in templates: %w", err)
	}
	m := &Module{DB: db, Vault: vault, Jobs: queue, Stacks: s, Fleets: f}
	queue.Handle("template.kubernetes", m.executeKubernetes)
	return m, tx.Commit(ctx)
}

func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/templates", m.list)
	mux.HandleFunc("POST /api/templates", m.save)
	mux.HandleFunc("PUT /api/templates/{id}", m.save)
	mux.HandleFunc("DELETE /api/templates/{id}", m.remove)
	mux.HandleFunc("POST /api/templates/{id}/preview", m.preview)
	mux.HandleFunc("POST /api/templates/import", m.importCommunity)
	m.registerCatalogs(mux)
	m.registerDeployments(mux)
}

// Builtin returns the templates shipped with WeManageIt.
func Builtin() ([]Template, error) {
	var list []Template
	if err := json.Unmarshal(builtinJSON, &list); err != nil {
		return nil, err
	}
	for i := range list {
		list[i].ID, list[i].Source, list[i].Version = "builtin:"+list[i].Name, "builtin", 1
		if err := list[i].validate(); err != nil {
			return nil, fmt.Errorf("%s: %w", list[i].Name, err)
		}
	}
	return list, nil
}

// Validate checks a template and fills its defaults.
func (t *Template) Validate() error { return t.validate() }

func (t *Template) validate() error {
	t.Name, t.Title, t.Description, t.Logo, t.Note = strings.TrimSpace(t.Name), strings.TrimSpace(t.Title), strings.TrimSpace(t.Description), strings.TrimSpace(t.Logo), strings.TrimSpace(t.Note)
	if t.Categories == nil {
		t.Categories = []string{}
	}
	if t.Parameters == nil {
		t.Parameters = []Parameter{}
	}
	switch {
	case !slug.MatchString(t.Name):
		return errors.New("Use a name of lowercase letters, digits and dashes (up to 63)")
	case t.Title == "" || len(t.Title) > 80:
		return errors.New("Give the template a title of up to 80 characters")
	case len(t.Description) > 1000 || len(t.Note) > 2000:
		return errors.New("Keep the description under 1,000 characters and the note under 2,000")
	case t.Kind != "compose" && t.Kind != "kubernetes":
		return errors.New("Templates are Compose stacks or Kubernetes manifests")
	case strings.TrimSpace(t.Definition) == "" || len(t.Definition) > 256<<10:
		return errors.New("Enter a definition of up to 256 KiB")
	case len(t.Categories) > 10 || len(t.Parameters) > 50:
		return errors.New("Use at most 10 categories and 50 parameters")
	}
	if t.Logo != "" {
		if u, err := url.Parse(t.Logo); err != nil || u.Scheme != "https" || u.Host == "" || len(t.Logo) > 500 {
			return errors.New("The logo must be an https URL")
		}
	}
	for i, c := range t.Categories {
		t.Categories[i] = strings.ToLower(strings.TrimSpace(c))
		if !categoryRe.MatchString(t.Categories[i]) {
			return fmt.Errorf("Category %q: use up to 40 lowercase letters, digits, spaces or dashes", c)
		}
	}
	seen := map[string]bool{}
	values := map[string]string{}
	for i := range t.Parameters {
		p := &t.Parameters[i]
		p.Label, p.Description = strings.TrimSpace(p.Label), strings.TrimSpace(p.Description)
		if p.Type == "" {
			p.Type = "text"
		}
		switch {
		case !params.ValidName(p.Name) || seen[p.Name]:
			return fmt.Errorf("Parameter %q: use unique names of letters, digits and underscores", p.Name)
		case p.Label == "":
			p.Label = p.Name
		}
		seen[p.Name] = true
		switch p.Type {
		case "text", "number", "boolean", "password", "select":
		default:
			return fmt.Errorf("Parameter %s: unknown type %q", p.Name, p.Type)
		}
		if p.Type == "select" && len(p.Options) == 0 {
			return fmt.Errorf("Parameter %s: a select needs options", p.Name)
		}
		if p.Default != "" {
			if err := p.check(p.Default); err != nil {
				return fmt.Errorf("Parameter %s default: %w", p.Name, err)
			}
		}
		if p.Preset && p.Default == "" && p.Required {
			return fmt.Errorf("Parameter %s: a required preset needs a value", p.Name)
		}
		values[p.Name] = p.Default
	}
	// The definition must render and parse with the default values.
	rendered, err := Render(t.Definition, fill(values))
	if err != nil {
		return err
	}
	if t.Kind == "kubernetes" {
		if _, err = fleets.ParseManifests(rendered, "default"); err != nil {
			return err
		}
	}
	return nil
}

// fill gives empty values a placeholder, for validating definitions.
func fill(values map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range values {
		if v == "" {
			v = "x"
		}
		out[k] = v
	}
	return out
}

// check validates one value of a parameter.
func (p Parameter) check(v string) error {
	limit := 4096
	if p.MaxLength > limit {
		limit = min(p.MaxLength, 32768)
	}
	if len(v) > limit || strings.ContainsRune(v, 0) {
		return errors.New("is too long")
	}
	switch p.Type {
	case "number":
		if _, err := strconv.ParseFloat(v, 64); err != nil {
			return errors.New("must be a number")
		}
	case "boolean":
		if v != "true" && v != "false" {
			return errors.New("must be true or false")
		}
	case "select":
		for _, o := range p.Options {
			if o.Value == v {
				return nil
			}
		}
		return errors.New("must be one of the options")
	}
	return nil
}

func (m *Module) stored(ctx context.Context, where string, args ...any) ([]Template, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,name,title,description,logo,categories,kind,source,source_url,definition,parameters,note,version,updated_at,updated_by FROM app_templates `+where+` ORDER BY title`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Template{}
	for rows.Next() {
		var t Template
		var ps []byte
		var at time.Time
		if err = rows.Scan(&t.ID, &t.Name, &t.Title, &t.Description, &t.Logo, &t.Categories, &t.Kind, &t.Source, &t.SourceURL, &t.Definition, &ps, &t.Note, &t.Version, &at, &t.UpdatedBy); err != nil {
			return nil, err
		}
		t.UpdatedAt = &at
		if err = json.Unmarshal(ps, &t.Parameters); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// all returns built-in and stored templates, by title.
func (m *Module) all(ctx context.Context) ([]Template, error) {
	list, err := Builtin()
	if err != nil {
		return nil, err
	}
	stored, err := m.stored(ctx, "")
	if err != nil {
		return nil, err
	}
	list = append(list, stored...)
	sort.SliceStable(list, func(i, j int) bool { return strings.ToLower(list[i].Title) < strings.ToLower(list[j].Title) })
	return list, nil
}

// template finds one template by ID.
// Add-ons ("addon:<id>") are not templates here: only DeployAddon finds
// them, so catalogs and the template deploy cannot reach them.
func (m *Module) template(ctx context.Context, id string) (Template, error) {
	if strings.HasPrefix(id, "builtin:") {
		list, _ := Builtin()
		for _, t := range list {
			if t.ID == id {
				return t, nil
			}
		}
		return Template{}, errors.New("Template not found")
	}
	list, err := m.stored(ctx, "WHERE id::text=$1", id)
	if err != nil || len(list) == 0 {
		return Template{}, errors.New("Template not found")
	}
	return list[0], nil
}

// redact hides preset values and the definition from people who are not
// administrators: presets are often credentials.
func redact(t Template) Template {
	t.Definition = ""
	ps := make([]Parameter, 0, len(t.Parameters))
	for _, p := range t.Parameters {
		if p.Preset {
			p.Default = ""
		}
		ps = append(ps, p)
	}
	t.Parameters = ps
	return t
}

// list returns every template to administrators; others see the
// templates of published catalogs, redacted, through the catalogs.
func (m *Module) list(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	list, err := m.all(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load templates")
		return
	}
	platform.JSON(w, 200, list)
}

func (m *Module) save(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in Template
	if !platform.Decode(w, r, &in) {
		return
	}
	id := r.PathValue("id")
	if strings.HasPrefix(id, "builtin:") {
		platform.Error(w, 400, "Built-in templates cannot be changed; duplicate one instead")
		return
	}
	if err := in.validate(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if builtin, _ := m.template(r.Context(), "builtin:"+in.Name); builtin.ID != "" {
		platform.Error(w, 409, "A built-in template is named "+in.Name+"; choose another name")
		return
	}
	ps, _ := json.Marshal(in.Parameters)
	u := platform.CurrentUser(r).Username
	var err error
	if id == "" {
		id = platform.ID()
		_, err = m.DB.Exec(r.Context(), `INSERT INTO app_templates(id,name,title,description,logo,categories,kind,definition,parameters,note,updated_by) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`,
			id, in.Name, in.Title, in.Description, in.Logo, in.Categories, in.Kind, in.Definition, ps, in.Note, u)
	} else {
		tag, e := m.DB.Exec(r.Context(), `UPDATE app_templates SET name=$2,title=$3,description=$4,logo=$5,categories=$6,kind=$7,definition=$8,parameters=$9,note=$10,updated_by=$11,updated_at=now(),version=version+1
 WHERE id::text=$1 AND version=$12`, id, in.Name, in.Title, in.Description, in.Logo, in.Categories, in.Kind, in.Definition, ps, in.Note, u, in.Version)
		err = e
		if e == nil && tag.RowsAffected() == 0 {
			platform.Error(w, 409, "The template changed since you opened it; reload and try again")
			return
		}
	}
	if err != nil {
		platform.Error(w, 409, "Could not save the template. Check that its name is unique.")
		return
	}
	platform.Audit(m.DB, r, "template.save", id, "success")
	t, err := m.template(r.Context(), id)
	if err != nil {
		platform.Error(w, 500, "Could not load the template")
		return
	}
	platform.JSON(w, 200, t)
}

func (m *Module) remove(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	id := r.PathValue("id")
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM app_templates WHERE id::text=$1`, id)
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Template not found; built-in templates cannot be deleted")
		return
	}
	platform.Audit(m.DB, r, "template.remove", id, "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// preview renders a template with values, for administrators testing it.
func (m *Module) preview(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct {
		Values map[string]string `json:"values"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	t, err := m.template(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	values, err := resolve(t, nil, in.Values, true)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	out, err := Render(t.Definition, values)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	platform.JSON(w, 200, map[string]string{"definition": out})
}

// resolve merges a deployment's values: defaults, then what the person
// entered (except presets, unless an administrator deploys), then the
// catalog's predefined values. Every value is checked.
func resolve(t Template, presets map[string]string, entered map[string]string, admin bool) (map[string]string, error) {
	out := map[string]string{}
	known := map[string]Parameter{}
	for _, p := range t.Parameters {
		known[p.Name] = p
		out[p.Name] = p.Default
		if v, ok := entered[p.Name]; ok && (!p.Preset || admin) {
			out[p.Name] = v
		}
		if v, ok := presets[p.Name]; ok {
			out[p.Name] = v
		}
	}
	for name := range entered {
		if _, ok := known[name]; !ok {
			return nil, fmt.Errorf("%s is not a parameter of this template", name)
		}
	}
	for _, p := range t.Parameters {
		v := out[p.Name]
		if v == "" {
			if p.Required {
				return nil, fmt.Errorf("%s is required", p.Label)
			}
			continue
		}
		if err := p.check(v); err != nil {
			return nil, fmt.Errorf("%s %s", p.Label, err)
		}
	}
	return out, nil
}

// portainer is the Portainer App Templates JSON format (versions 2 and 3),
// which community template lists use.
type portainer struct {
	Version   string `json:"version"`
	Templates []struct {
		Type        int      `json:"type"`
		Title       string   `json:"title"`
		Name        string   `json:"name"`
		Description string   `json:"description"`
		Note        string   `json:"note"`
		Logo        string   `json:"logo"`
		Categories  []string `json:"categories"`
		Image       string   `json:"image"`
		Command     string   `json:"command"`
		Ports       []string `json:"ports"`
		Privileged  bool     `json:"privileged"`
		Restart     string   `json:"restart_policy"`
		Volumes     []struct {
			Container string `json:"container"`
			Bind      string `json:"bind"`
			ReadOnly  bool   `json:"readonly"`
		} `json:"volumes"`
		Env []struct {
			Name        string `json:"name"`
			Label       string `json:"label"`
			Description string `json:"description"`
			Default     string `json:"default"`
			Preset      bool   `json:"preset"`
			Select      []struct {
				Text    string `json:"text"`
				Value   string `json:"value"`
				Default bool   `json:"default"`
			} `json:"select"`
		} `json:"env"`
		Repository *struct {
			URL       string `json:"url"`
			Stackfile string `json:"stackfile"`
		} `json:"repository"`
	} `json:"templates"`
}

// Skipped is a community template that was not imported, and why.
type Skipped struct {
	Title  string `json:"title"`
	Reason string `json:"reason"`
}

var nonSlug = regexp.MustCompile(`[^a-z0-9]+`)

func toSlug(s string) string {
	s = strings.Trim(nonSlug.ReplaceAllString(strings.ToLower(s), "-"), "-")
	if len(s) > 50 {
		s = strings.TrimRight(s[:50], "-")
	}
	return s
}

// convert turns Portainer container templates (type 1) into Compose
// templates with their environment variables as parameters. Stack
// templates (types 2 and 3) live in Git repositories and are skipped.
func convert(doc portainer) ([]Template, []Skipped) {
	out, skipped := []Template{}, []Skipped{}
	for _, p := range doc.Templates {
		title := strings.TrimSpace(p.Title)
		if title == "" {
			title = p.Name
		}
		if p.Type != 1 || p.Image == "" {
			skipped = append(skipped, Skipped{title, "Stack templates read their Compose file from a Git repository; add the repository under Git and create a custom template from it"})
			continue
		}
		t := Template{Name: "community-" + toSlug(title), Title: title, Description: p.Description, Note: p.Note, Logo: p.Logo, Kind: "compose", Source: "community"}
		if !strings.HasPrefix(t.Logo, "https://") {
			t.Logo = ""
		}
		for _, c := range p.Categories {
			if c = toSlug(c); c != "" && len(t.Categories) < 10 {
				t.Categories = append(t.Categories, c)
			}
		}
		svc := map[string]any{"image": p.Image}
		restart := p.Restart
		if restart == "" {
			restart = "unless-stopped"
		}
		svc["restart"] = restart
		if p.Command != "" {
			svc["command"] = p.Command
		}
		if p.Privileged {
			svc["privileged"] = true
		}
		if len(p.Ports) > 0 {
			ports := []string{}
			for _, port := range p.Ports {
				ports = append(ports, port)
			}
			svc["ports"] = ports
		}
		volumes := map[string]any{}
		if len(p.Volumes) > 0 {
			mounts := []string{}
			for i, v := range p.Volumes {
				source := v.Bind
				if source == "" {
					source = fmt.Sprintf("data%d", i+1)
					volumes[source] = map[string]any{}
				}
				mount := source + ":" + v.Container
				if v.ReadOnly {
					mount += ":ro"
				}
				mounts = append(mounts, mount)
			}
			svc["volumes"] = mounts
		}
		if len(p.Env) > 0 {
			env := map[string]string{}
			for _, e := range p.Env {
				if !params.ValidName(e.Name) {
					continue
				}
				env[e.Name] = "${" + e.Name + "}"
				param := Parameter{Name: e.Name, Label: e.Label, Description: e.Description, Default: e.Default, Preset: e.Preset}
				if param.Label == "" {
					param.Label = e.Name
				}
				for _, s := range e.Select {
					param.Type = "select"
					param.Options = append(param.Options, Option{s.Text, s.Value})
					if s.Default {
						param.Default = s.Value
					}
				}
				t.Parameters = append(t.Parameters, param)
			}
			svc["environment"] = env
		}
		compose := map[string]any{"services": map[string]any{"app": svc}}
		if len(volumes) > 0 {
			compose["volumes"] = volumes
		}
		b, err := yamlMarshal(compose)
		if err != nil {
			skipped = append(skipped, Skipped{title, err.Error()})
			continue
		}
		t.Definition = b
		if err = t.validate(); err != nil {
			skipped = append(skipped, Skipped{title, err.Error()})
			continue
		}
		out = append(out, t)
	}
	return out, skipped
}

// importCommunity imports a community template list from an https URL or
// pasted JSON. Templates from the same source are replaced.
func (m *Module) importCommunity(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct {
		URL  string `json:"url"`
		JSON string `json:"json"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	raw := []byte(in.JSON)
	source := "pasted"
	if in.URL != "" {
		u, err := url.Parse(in.URL)
		if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
			platform.Error(w, 400, "Enter the template list's https URL")
			return
		}
		client := m.HTTP
		if client == nil {
			// Checked against the address really connected to, so neither
			// a name nor a redirect leads into the private network.
			client = &http.Client{Timeout: 20 * time.Second, Transport: &http.Transport{DialContext: netguard.GuardedDialer(false, 10*time.Second).DialContext, TLSHandshakeTimeout: 10 * time.Second},
				CheckRedirect: func(req *http.Request, via []*http.Request) error {
					if len(via) >= 5 || req.URL.Scheme != "https" {
						return errors.New("refused redirect")
					}
					return nil
				}}
		}
		req, _ := http.NewRequestWithContext(r.Context(), "GET", u.String(), nil)
		res, err := client.Do(req)
		if err != nil {
			platform.Error(w, 502, "Could not fetch the template list")
			return
		}
		defer res.Body.Close()
		if res.StatusCode != 200 {
			platform.Error(w, 502, fmt.Sprintf("The template list returned %d", res.StatusCode))
			return
		}
		if raw, err = io.ReadAll(io.LimitReader(res.Body, 8<<20+1)); err != nil || len(raw) > 8<<20 {
			platform.Error(w, 502, "The template list is unreadable or larger than 8 MiB")
			return
		}
		source = u.String()
	}
	var doc portainer
	if err := json.Unmarshal(raw, &doc); err != nil || len(doc.Templates) == 0 {
		platform.Error(w, 400, "Not a template list: expected {\"version\": \"2\" or \"3\", \"templates\": [...]}")
		return
	}
	if len(doc.Templates) > 1000 {
		platform.Error(w, 400, "Import at most 1,000 templates at once")
		return
	}
	list, skipped := convert(doc)
	u := platform.CurrentUser(r).Username
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 503, "Template storage unavailable")
		return
	}
	defer tx.Rollback(r.Context())
	imported := 0
	for _, t := range list {
		ps, _ := json.Marshal(t.Parameters)
		tag, err := tx.Exec(r.Context(), `INSERT INTO app_templates(id,name,title,description,logo,categories,kind,source,source_url,definition,parameters,note,updated_by)
 VALUES($1,$2,$3,$4,$5,$6,'compose','community',$7,$8,$9,$10,$11)
 ON CONFLICT(name) DO UPDATE SET title=$3,description=$4,logo=$5,categories=$6,definition=$8,parameters=$9,note=$10,updated_by=$11,updated_at=now(),version=app_templates.version+1
 WHERE app_templates.source='community'`, platform.ID(), t.Name, t.Title, t.Description, t.Logo, t.Categories, source, t.Definition, ps, t.Note, u)
		if err != nil {
			platform.Error(w, 500, "Could not save the templates")
			return
		}
		if tag.RowsAffected() == 0 {
			skipped = append(skipped, Skipped{t.Title, "A custom template already uses the name " + t.Name})
			continue
		}
		imported++
	}
	if _, err = tx.Exec(r.Context(), `INSERT INTO audit(actor,action,resource,outcome) VALUES($1,'template.import',$2,'success')`, u, source); err != nil || tx.Commit(r.Context()) != nil {
		platform.Error(w, 500, "Could not save the templates")
		return
	}
	platform.JSON(w, 200, map[string]any{"imported": imported, "skipped": skipped})
}
