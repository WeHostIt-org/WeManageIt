package gitops

import (
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"

	"wemanageit/internal/modules/plugins"
)

// PluginSyncs lets installed plugins declare Resource Sync tables, such
// as the Pangolin plugin's [[pangolin_blueprint]]. The plugin plans,
// applies and releases its declarations; the sync owns them as it owns
// its other resources.
type PluginSyncs interface {
	SyncKinds(ctx context.Context) (map[string]plugins.SyncKind, error)
	PlanSync(ctx context.Context, k plugins.SyncKind, owner string, decl map[string]any) (plugins.SyncPlan, error)
	ApplySync(ctx context.Context, k plugins.SyncKind, conn, owner string, decl map[string]any, out io.Writer) error
	ReleaseSync(ctx context.Context, k plugins.SyncKind, conn, owner string) error
}

// PluginResource is a declaration in a table a plugin adds: its name,
// dependencies and the rest of its keys, which the plugin checks.
type PluginResource struct {
	Kind   string
	Name   string
	After  []string
	Fields map[string]any
}

// pluginKind is the shape of a table name a plugin may declare.
var pluginKind = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{0,63}$`)

// pluginResources reads the tables Core does not define from a decoded
// file: each must be an array of tables with a name.
func pluginResources(raw map[string]any, path string) ([]PluginResource, error) {
	out := []PluginResource{}
	for kind, v := range raw {
		if coreKinds[kind] {
			continue
		}
		if core := typoOf(kind); core != "" {
			return nil, fmt.Errorf("%s: unknown table %q; did you mean [[%s]]?", path, kind, core)
		}
		tables, ok := v.([]map[string]any)
		if !ok || !pluginKind.MatchString(kind) {
			return nil, fmt.Errorf("%s: unknown key %q", path, kind)
		}
		for _, t := range tables {
			r := PluginResource{Kind: kind, Fields: map[string]any{}}
			for k, v := range t {
				switch k {
				case "name":
					r.Name, _ = v.(string)
				case "after":
					list, ok := v.([]any)
					if !ok {
						return nil, fmt.Errorf("%s: %s after must be a list of names", path, kind)
					}
					for _, a := range list {
						s, ok := a.(string)
						if !ok {
							return nil, fmt.Errorf("%s: %s after must be a list of names", path, kind)
						}
						r.After = append(r.After, s)
					}
				default:
					r.Fields[k] = v
				}
			}
			out = append(out, r)
		}
	}
	return out, nil
}

// coreKinds are the tables Core defines itself.
var coreKinds = map[string]bool{"repository": true, "deployment": true, "stack": true}

// typoOf names the Core table a plugin table's name is a plural or
// differently cased form of, so such typos fail when files are read rather
// than as a missing plugin.
func typoOf(kind string) string {
	k := strings.ToLower(kind)
	for core := range coreKinds {
		if k == core || k == core+"s" || (core == "repository" && k == "repositories") {
			return core
		}
	}
	return ""
}

// pluginKinds loads the tables installed plugins declare, once a plan.
func (m *Module) pluginKinds(ctx context.Context, st *state) (map[string]plugins.SyncKind, error) {
	if st.pluginKinds != nil {
		return st.pluginKinds, nil
	}
	st.pluginKinds = map[string]plugins.SyncKind{}
	if m.Plugins == nil {
		return st.pluginKinds, nil
	}
	kinds, err := m.Plugins.SyncKinds(ctx)
	if err != nil {
		return nil, err
	}
	st.pluginKinds = kinds
	return kinds, nil
}

// planPlugin asks a declaration's plugin what applying it would do,
// comparing the plugin's normalized declaration with what this sync last
// applied. Conflicts the plugin reports block the plan; drift is applied
// again.
func (m *Module) planPlugin(ctx context.Context, st *state, r PluginResource) (Step, error) {
	kinds, err := m.pluginKinds(ctx, st)
	if err != nil {
		return Step{}, err
	}
	k, ok := kinds[r.Kind]
	if !ok {
		return Step{}, fmt.Errorf("%s %q: no installed plugin adds [[%s]]; install it from the Marketplace", r.Kind, r.Name, r.Kind)
	}
	decl := map[string]any{"name": r.Name}
	for key, v := range r.Fields {
		decl[key] = v
	}
	// A file is read from the sync's repository for the plugin.
	if file, _ := decl["file"].(string); file != "" {
		content, err := st.workspace.trees[""].Read(file)
		if err != nil {
			return Step{}, fmt.Errorf("%s %q: %s", r.Kind, r.Name, err)
		}
		decl["fileContent"] = content
	}
	owner := st.sync.Name + "/" + r.Name
	plan, err := m.Plugins.PlanSync(ctx, k, owner, decl)
	if err != nil {
		return Step{}, fmt.Errorf("%s %q: %s", r.Kind, r.Name, err)
	}
	if len(plan.Conflicts) > 0 {
		return Step{}, fmt.Errorf("%s %q: %s", r.Kind, r.Name, strings.Join(plan.Conflicts, "; "))
	}
	text := strings.TrimRight(plan.State, "\n") + "\n"
	connection, _ := decl["connection"].(string)
	step := Step{Kind: r.Kind, Name: r.Name, Environment: connection, key: plan.ConnectionID + "/" + r.Name, Desired: digest(text), state: text,
		connID: plan.ConnectionID, owner: owner, decl: decl, sync: &k}
	o, owned := st.owned[r.Kind+"|"+step.key]
	switch {
	case !owned:
		step.Action = "create"
		step.Diff = lineDiff("", text)
	case o.Digest == step.Desired && len(plan.Drift) == 0:
		step.Action = "unchanged"
		step.Current = o.Digest
	default:
		step.Action = "update"
		step.Current = o.Digest
		if o.Digest != step.Desired {
			step.Diff = lineDiff(o.State, text)
		}
	}
	step.Notes = append(step.Notes, plan.Notes...)
	for _, d := range plan.Drift {
		step.Notes = append(step.Notes, "Drift: "+d+"; applying restores Git.")
	}
	return step, nil
}

// releasePlugin plans a declaration that left Git: its plugin stops
// owning what it declared, and the service keeps it as it is.
func (m *Module) releasePlugin(ctx context.Context, st *state, step *Step, connID, name string) {
	step.Action = "release"
	step.connID, step.owner = connID, st.sync.Name+"/"+name
	step.Environment = ""
	if kinds, err := m.pluginKinds(ctx, st); err == nil {
		if k, ok := kinds[step.Kind]; ok {
			step.sync = &k
			step.Notes = []string{"Stops configuring this from Git; " + k.Plugin.Manifest.Name + " keeps it as it is."}
			return
		}
	}
	step.Notes = []string{"No installed plugin adds [[" + step.Kind + "]] now; its ownership record is cleared."}
}

// applyPlugin applies a plugin declaration.
func (m *Module) applyPlugin(ctx context.Context, step Step, out io.Writer) error {
	if m.Plugins == nil || step.sync == nil {
		return errors.New("No installed plugin adds [[" + step.Kind + "]]")
	}
	return m.Plugins.ApplySync(ctx, *step.sync, step.connID, step.owner, step.decl, out)
}
