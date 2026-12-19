package flows

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

// Plugin API 17: Flow templates a plugin ships. They join the default
// workspace's template library archived, so nothing a plugin ships is
// offered until an administrator restores it; nothing runs from one until
// someone makes a Flow of it, saves it and turns it on.

// PluginTemplate is one template from a plugin's bundle: its manifest ID
// and the file, in the Builder's copied-nodes form.
type PluginTemplate struct {
	ID   string
	File []byte
}

// pluginClip is the copied-nodes form a plugin's template file is in.
type pluginClip struct {
	Kind        string   `json:"kind"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Fill        []string `json:"fill"`
	Nodes       []Node   `json:"nodes"`
	Edges       []Edge   `json:"edges"`
	Notes       []Note   `json:"notes"`
}

// parsePluginTemplate reads a template file into a name, description and
// graph, or says what is wrong with it.
func parsePluginTemplate(raw []byte) (TemplateInput, error) {
	var c pluginClip
	if err := json.Unmarshal(raw, &c); err != nil {
		return TemplateInput{}, fmt.Errorf("not JSON: %v", err)
	}
	if c.Kind != "wemanageit/flow-nodes" {
		return TemplateInput{}, errors.New(`kind must be "wemanageit/flow-nodes"`)
	}
	desc := c.Description
	if len(c.Fill) > 0 {
		desc = strings.TrimSpace(desc + " Set before it runs: " + strings.Join(c.Fill, "; ") + ".")
	}
	if utf8.RuneCountInString(desc) > maxTemplateDescription {
		desc = string([]rune(desc)[:maxTemplateDescription-1]) + "…"
	}
	g := Graph{Nodes: c.Nodes, Edges: c.Edges, Notes: c.Notes}
	in := TemplateInput{Name: c.Name, Description: desc, Graph: &g}
	if msg := checkTemplateInput(&in); msg != "" {
		return TemplateInput{}, errors.New(msg)
	}
	ids := map[string]bool{}
	for _, n := range g.Nodes {
		if n.ID == "" || ids[n.ID] {
			return TemplateInput{}, errors.New("every node needs its own id")
		}
		ids[n.ID] = true
	}
	for _, e := range g.Edges {
		if !ids[e.Source] || !ids[e.Target] {
			return TemplateInput{}, fmt.Errorf("connection %q joins a node the template does not have", e.ID)
		}
	}
	return in, nil
}

// maxPluginCategory is the longest category a plugin's templates get:
// the plugin's name, cut.
const maxPluginCategory = 40

// templateDigest is what a template's name, description and graph hash
// to, so Core can tell a template the plugin shipped from one someone
// edited since.
func templateDigest(name, desc string, g Graph) string {
	raw, _ := json.Marshal(struct {
		N, D string
		G    Graph
	}{name, desc, g})
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// SyncPluginTemplates brings a plugin's templates into the default
// workspace's library after it is installed or updated: a new one is
// added archived; one whose graph, name or description changed is
// replaced and archived again, so an administrator looks at the new
// version before offering it; one the plugin no longer ships is
// archived. A template someone edited in the library since the plugin
// shipped it is left as they made it, with a note, and the plugin's new
// version is not applied. A file that is not a valid template, or is too
// large, is skipped and reported, and its earlier copy archived.
func (m *Module) SyncPluginTemplates(ctx context.Context, plugin, pluginName, actor string, list []PluginTemplate) []string {
	var problems []string
	ws := workspaces.DefaultID
	kept := []string{}
	category := pluginName
	if utf8.RuneCountInString(category) > maxPluginCategory {
		category = string([]rune(category)[:maxPluginCategory])
	}
	for _, t := range list {
		in, err := parsePluginTemplate(t.File)
		if err != nil {
			problems = append(problems, fmt.Sprintf("Flow template %s was skipped: %v", t.ID, err))
			continue
		}
		g := templateGraph(*in.Graph)
		sealed := m.seal(g)
		if len(sealed) > maxGraphDefinitionSz {
			problems = append(problems, fmt.Sprintf("Flow template %s was skipped: larger than 4 MB", t.ID))
			continue
		}
		kept = append(kept, t.ID)
		digest := templateDigest(in.Name, in.Description, g)
		var id, oldName, oldDesc, oldDef, shipped string
		err = m.DB.QueryRow(ctx, `SELECT id::text,name,description,definition,plugin_digest FROM flow_templates WHERE workspace_id::text=$1 AND plugin=$2 AND plugin_template=$3`,
			ws, plugin, t.ID).Scan(&id, &oldName, &oldDesc, &oldDef, &shipped)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			_, err = m.DB.Exec(ctx, `INSERT INTO flow_templates(id,workspace_id,name,description,category,definition,created_by,updated_by,archived_at,plugin,plugin_template,plugin_digest)
 VALUES($1,$2,$3,$4,$5,$6,$7,$7,now(),$8,$9,$10)`, platform.ID(), ws, in.Name, in.Description, category, sealed, actor, plugin, t.ID, digest)
		case err != nil:
		default:
			old, e := m.openGraph(oldDef)
			current := ""
			if e == nil {
				current = templateDigest(oldName, oldDesc, old)
			}
			switch {
			case current == digest:
				if shipped != digest {
					_, err = m.DB.Exec(ctx, `UPDATE flow_templates SET plugin_digest=$2 WHERE id::text=$1`, id, digest)
				}
			case shipped != "" && current != shipped:
				problems = append(problems, fmt.Sprintf("Flow template %s was not updated: it was edited in the library since the plugin shipped it, so the edit is kept", t.ID))
			default:
				_, err = m.DB.Exec(ctx, `UPDATE flow_templates SET name=$2,description=$3,category=$4,definition=$5,plugin_digest=$7,version=version+1,updated_by=$6,updated_at=now(),archived_at=COALESCE(archived_at,now())
 WHERE id::text=$1`, id, in.Name, in.Description, category, sealed, actor, digest)
			}
		}
		if err != nil {
			problems = append(problems, fmt.Sprintf("Flow template %s could not be saved", t.ID))
		}
	}
	if _, err := m.DB.Exec(ctx, `UPDATE flow_templates SET archived_at=now(),updated_by=$3,updated_at=now() WHERE plugin=$1 AND archived_at IS NULL AND NOT (plugin_template = ANY($2))`,
		plugin, kept, actor); err != nil {
		problems = append(problems, "The plugin's earlier Flow templates could not be archived")
	}
	return problems
}

// ArchivePluginTemplates archives every template a plugin shipped, when
// it is uninstalled. They stay in the library, archived, never deleted.
func (m *Module) ArchivePluginTemplates(ctx context.Context, plugin, actor string) error {
	_, err := m.DB.Exec(ctx, `UPDATE flow_templates SET archived_at=now(),updated_by=$2,updated_at=now() WHERE plugin=$1 AND archived_at IS NULL`, plugin, actor)
	return err
}
