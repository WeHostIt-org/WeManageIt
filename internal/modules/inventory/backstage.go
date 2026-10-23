package inventory

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"path"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"wemanageit/internal/platform"
)

// BackstageRepository turns the catalog import on for one repository
// (§6.6): which catalog-info.yaml files to read.
type BackstageRepository struct {
	RepositoryID string   `json:"repositoryId"`
	Paths        []string `json:"paths"`
	// Result of the last import, filled by Core.
	Entities int      `json:"entities"`
	Errors   []string `json:"errors"`
}

// BackstageSettings are the repositories the import reads.
type BackstageSettings struct {
	Repositories []BackstageRepository `json:"repositories"`
}

const (
	backstageMaxFile  = 256 << 10
	backstageMaxPaths = 50
)

func (m *Module) backstageSettings(ctx context.Context) BackstageSettings {
	var raw []byte
	out := BackstageSettings{Repositories: []BackstageRepository{}}
	if m.DB.QueryRow(ctx, `SELECT backstage FROM inventory_settings`).Scan(&raw) == nil {
		_ = jsonUnmarshal(raw, &out.Repositories)
	}
	if out.Repositories == nil {
		out.Repositories = []BackstageRepository{}
	}
	return out
}

func (m *Module) getBackstage(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	platform.JSON(w, 200, m.backstageSettings(r.Context()))
}

func (m *Module) putBackstage(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in BackstageSettings
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	if len(in.Repositories) > 100 {
		platform.Error(w, 400, "Import from up to 100 repositories")
		return
	}
	for i := range in.Repositories {
		rp := &in.Repositories[i]
		var ok bool
		_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM git_repositories WHERE id::text=$1)`, rp.RepositoryID).Scan(&ok)
		if !ok {
			platform.Error(w, 400, "Unknown Git repository "+rp.RepositoryID)
			return
		}
		if len(rp.Paths) == 0 {
			rp.Paths = []string{"catalog-info.yaml"}
		}
		if len(rp.Paths) > backstageMaxPaths {
			platform.Error(w, 400, "Read up to 50 files per repository")
			return
		}
		for j, p := range rp.Paths {
			p = path.Clean(strings.TrimPrefix(strings.TrimSpace(p), "/"))
			if p == "." || strings.HasPrefix(p, "..") || strings.ContainsAny(p, "*?[\\") || !(strings.HasSuffix(p, ".yaml") || strings.HasSuffix(p, ".yml")) {
				platform.Error(w, 400, "Paths are YAML files inside the repository, such as catalog-info.yaml")
				return
			}
			rp.Paths[j] = p
		}
		rp.Entities, rp.Errors = 0, []string{}
	}
	if _, err := m.DB.Exec(ctx, `UPDATE inventory_settings SET backstage=$1`, jsonOf(in.Repositories)); err != nil {
		platform.Error(w, 500, "Could not save the import settings")
		return
	}
	m.audit(r, "inventory.backstage", "inventory", map[string]any{"repositories": len(in.Repositories)})
	m.Touch("import:backstage")
	platform.JSON(w, 200, m.backstageSettings(ctx))
}

// entity is the part of a Backstage descriptor the import reads.
type entity struct {
	APIVersion string `yaml:"apiVersion"`
	Kind       string `yaml:"kind"`
	Metadata   struct {
		Name        string            `yaml:"name"`
		Namespace   string            `yaml:"namespace"`
		Title       string            `yaml:"title"`
		Description string            `yaml:"description"`
		Tags        []string          `yaml:"tags"`
		Annotations map[string]string `yaml:"annotations"`
	} `yaml:"metadata"`
	Spec struct {
		Type           string   `yaml:"type"`
		Owner          string   `yaml:"owner"`
		Lifecycle      string   `yaml:"lifecycle"`
		System         string   `yaml:"system"`
		Domain         string   `yaml:"domain"`
		SubcomponentOf string   `yaml:"subcomponentOf"`
		PartOf         string   `yaml:"partOf"`
		DependsOn      []string `yaml:"dependsOn"`
	} `yaml:"spec"`
}

// entityRef parses "kind:namespace/name" with defaults.
func entityRef(ref, defaultKind string) (kind, ns, name string) {
	kind = defaultKind
	if k, rest, ok := strings.Cut(ref, ":"); ok {
		kind, ref = strings.ToLower(k), rest
	}
	ns = "default"
	if n, rest, ok := strings.Cut(ref, "/"); ok {
		ns, ref = n, rest
	}
	return kind, strings.ToLower(ns), strings.ToLower(ref)
}

// parseEntities reads YAML documents, refusing deep alias use and huge
// files; the import never runs or fetches anything.
func parseEntities(b []byte) ([]entity, error) {
	if len(b) > backstageMaxFile {
		return nil, errors.New("the file is larger than 256 KiB")
	}
	if bytes.Count(b, []byte("*")) > 200 && bytes.Count(b, []byte("&")) > 10 {
		return nil, errors.New("the file uses too many YAML aliases")
	}
	dec := yaml.NewDecoder(bytes.NewReader(b))
	var out []entity
	for i := 0; i < 500; i++ {
		var e entity
		err := dec.Decode(&e)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return out, err
		}
		if e.Kind == "" || e.Metadata.Name == "" || !strings.HasPrefix(e.APIVersion, "backstage.io/") {
			continue
		}
		out = append(out, e)
	}
	return out, nil
}

// backstageKey is the inventory key of an entity, or "" for kinds the
// import skips. Resources may name an inventory asset instead.
func backstageKey(kind, ns, name string) string {
	switch kind {
	case "component", "system":
		return "service:backstage:" + ns + "/" + name
	case "resource":
		return "external:backstage:" + ns + "/" + name
	}
	return ""
}

// imported is what an import sets as attributes, applied only where
// nobody set them.
type imported struct {
	owner, lifecycle, domain string
}

// BackstageSource is the import's collector.
func (m *Module) BackstageSource() Source {
	return Source{Name: "import:backstage", Collect: m.collectBackstage}
}

func (m *Module) collectBackstage(ctx context.Context) (Batch, error) {
	b := Batch{Complete: true}
	settings := m.backstageSettings(ctx)
	if len(settings.Repositories) == 0 || m.GitFile == nil {
		return b, nil
	}
	attrs := map[string]imported{}
	alias := map[string]string{}
	var entities []entity
	for i := range settings.Repositories {
		rp := &settings.Repositories[i]
		rp.Entities, rp.Errors = 0, []string{}
		for _, p := range rp.Paths {
			raw, err := m.GitFile(ctx, rp.RepositoryID, p)
			if err != nil {
				rp.Errors = append(rp.Errors, p+": "+trim(err.Error(), 200))
				// A repository that cannot be read keeps what it gave.
				b.Unreachable = append(b.Unreachable, rp.RepositoryID)
				continue
			}
			list, err := parseEntities(raw)
			if err != nil {
				rp.Errors = append(rp.Errors, p+": "+trim(err.Error(), 200))
			}
			for _, e := range list {
				if e.Metadata.Annotations == nil {
					e.Metadata.Annotations = map[string]string{}
				}
				e.Metadata.Annotations["wemanageit.io/repository"] = rp.RepositoryID
				entities = append(entities, e)
			}
			rp.Entities += len(list)
		}
	}
	for _, e := range entities {
		kind, ns, name := entityRef(e.Kind+":"+nsOr(e.Metadata.Namespace)+"/"+e.Metadata.Name, "component")
		if target := e.Metadata.Annotations["wemanageit.io/asset"]; target != "" && kind == "resource" {
			alias[kind+":"+ns+"/"+name] = target
		}
	}
	keyOf := func(ref, defaultKind string) string {
		kind, ns, name := entityRef(ref, defaultKind)
		if a, ok := alias[kind+":"+ns+"/"+name]; ok {
			return a
		}
		return backstageKey(kind, ns, name)
	}
	for _, e := range entities {
		kind, ns, name := entityRef(e.Kind+":"+nsOr(e.Metadata.Namespace)+"/"+e.Metadata.Name, "component")
		key := backstageKey(kind, ns, name)
		if key == "" {
			continue
		}
		if _, aliased := alias[kind+":"+ns+"/"+name]; aliased {
			key = alias[kind+":"+ns+"/"+name]
		} else {
			title := e.Metadata.Title
			if title == "" {
				title = e.Metadata.Name
			}
			assetKind := "service"
			if kind == "resource" {
				assetKind = "external"
			}
			facts := map[string]any{"backstageKind": e.Kind, "namespace": ns, "type": e.Spec.Type, "description": trim(e.Metadata.Description, 500),
				"repositoryId": e.Metadata.Annotations["wemanageit.io/repository"], "tags": e.Metadata.Tags}
			b.Assets = append(b.Assets, Asset{Key: key, Kind: assetKind, Name: title, Ref: ns + "/" + name, PermKind: "manual", Facts: facts})
			attrs[key] = imported{owner: e.Spec.Owner, lifecycle: e.Spec.Lifecycle, domain: e.Spec.Domain}
		}
		for _, parent := range []string{e.Spec.System, e.Spec.SubcomponentOf, e.Spec.PartOf} {
			if parent == "" {
				continue
			}
			def := "system"
			if parent == e.Spec.SubcomponentOf {
				def = "component"
			}
			if to := keyOf(parent, def); to != "" && to != key {
				b.Edges = append(b.Edges, Edge{From: key, To: to, Type: PartOf, Origin: Imported, Rule: "backstage.partOf", Evidence: map[string]any{"ref": parent}})
			}
		}
		for _, dep := range e.Spec.DependsOn {
			if to := keyOf(dep, "component"); to != "" && to != key {
				b.Edges = append(b.Edges, Edge{From: key, To: to, Type: DependsOn, Origin: Imported, Rule: "backstage.dependsOn", Evidence: map[string]any{"ref": dep}})
			}
		}
	}
	_, _ = m.DB.Exec(ctx, `UPDATE inventory_settings SET backstage=$1`, jsonOf(settings.Repositories))
	m.mu.Lock()
	m.pendingImport = attrs
	m.mu.Unlock()
	return b, nil
}

func nsOr(ns string) string {
	if ns == "" {
		return "default"
	}
	return ns
}

// applyImported sets imported owners, stages and projects where nobody
// set them (§6.6: attributes set by hand win).
func (m *Module) applyImported(ctx context.Context) {
	m.mu.Lock()
	attrs := m.pendingImport
	m.pendingImport = nil
	m.mu.Unlock()
	if len(attrs) == 0 {
		return
	}
	keys := make([]string, 0, len(attrs))
	for k := range attrs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, key := range keys {
		a := attrs[key]
		var id string
		if m.DB.QueryRow(ctx, `SELECT id::text FROM inventory_assets WHERE key=$1`, key).Scan(&id) != nil {
			continue
		}
		var owner, project any
		if a.owner != "" {
			_, _, name := entityRef(a.owner, "group")
			var g string
			if m.DB.QueryRow(ctx, `SELECT id::text FROM iam_groups WHERE lower(name)=$1`, name).Scan(&g) == nil {
				owner = g
			}
		}
		if a.domain != "" {
			_, _, name := entityRef(a.domain, "domain")
			var p string
			if m.DB.QueryRow(ctx, `SELECT id::text FROM inventory_projects WHERE lower(name)=$1`, name).Scan(&p) != nil {
				p = newID()
				if _, err := m.DB.Exec(ctx, `INSERT INTO inventory_projects(id,name,description,created_by) VALUES($1,$2,'Imported from a Backstage Domain','backstage import') ON CONFLICT DO NOTHING`, p, name); err != nil {
					p = ""
				}
			}
			if p != "" {
				project = p
			}
		}
		var stage any
		switch strings.ToLower(a.lifecycle) {
		case "production":
			stage = "production"
		case "experimental":
			stage = "development"
		}
		_, _ = m.DB.Exec(ctx, `INSERT INTO inventory_attributes(asset_id,owner_group,project_id,stage,updated_by) VALUES($1,$2,$3,$4,'backstage import')
 ON CONFLICT(asset_id) DO UPDATE SET owner_group=COALESCE(inventory_attributes.owner_group,EXCLUDED.owner_group),
 project_id=COALESCE(inventory_attributes.project_id,EXCLUDED.project_id),stage=COALESCE(inventory_attributes.stage,EXCLUDED.stage)`, id, owner, project, stage)
		if strings.ToLower(a.lifecycle) == "deprecated" {
			_, _ = m.DB.Exec(ctx, `INSERT INTO resource_metadata(kind,id,tags,updated_by) VALUES($1,$2,ARRAY['lifecycle:deprecated'],'backstage import')
 ON CONFLICT(kind,id) DO UPDATE SET tags=CASE WHEN 'lifecycle:deprecated'=ANY(resource_metadata.tags) THEN resource_metadata.tags ELSE resource_metadata.tags||'lifecycle:deprecated' END`, keyKind(key), key)
		}
	}
	m.bump()
}

func keyKind(key string) string {
	k, _, _ := strings.Cut(key, ":")
	return k
}
