package compliance

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"wemanageit/internal/platform"
)

// AssetInfo describes an asset for scoring, selectors and policy inputs.
// It comes from the service map and inventory when it is installed, or
// from Core's own modules and resource metadata.
type AssetInfo struct {
	Key         string   `json:"key"`
	Kind        string   `json:"kind"`
	Name        string   `json:"name"`
	Environment string   `json:"environmentId,omitempty"`
	Owner       string   `json:"owner,omitempty"`
	Project     string   `json:"project,omitempty"`
	Stage       string   `json:"stage,omitempty"`
	Criticality int      `json:"criticality,omitempty"`
	Tags        []string `json:"tags"`
	Relations   []string `json:"relations,omitempty"`
	Groups      []string `json:"groups,omitempty"`
}

// Asset keys follow the inventory's keys (service-map-inventory.md §4.1).
func ServerKey(env string) string          { return "server:" + env }
func ContainerKey(env, name string) string { return "container:" + env + "/" + name }
func StackKey(id string) string            { return "stack:" + id }
func ClusterKey(env string) string         { return "cluster:" + env }
func WorkloadKey(env, ns, kind, name string) string {
	return "k8s-object:" + env + "/" + ns + "/" + kind + "/" + name
}
func EndpointKey(host string, port int) string {
	return "endpoint:" + strings.ToLower(host) + ":" + strconv.Itoa(port)
}

// kindOf is an asset key's kind.
func kindOf(key string) string {
	k, _, _ := strings.Cut(key, ":")
	switch k {
	case "cluster":
		return "k8s-cluster"
	case "k8s-object":
		return "k8s-workload"
	}
	return k
}

// environmentOf is the server an asset key names, if any.
func environmentOf(key string) string {
	kind, rest, _ := strings.Cut(key, ":")
	switch kind {
	case "server", "cluster", "engine":
		return rest
	case "container", "k8s-object", "k8s-node", "volume", "helm":
		env, _, _ := strings.Cut(rest, "/")
		return env
	}
	return ""
}

// validKey checks an asset key from a request.
func validKey(key string) bool {
	kind, rest, ok := strings.Cut(key, ":")
	return ok && rest != "" && len(key) <= 512 && kind != "" && !strings.ContainsAny(key, " \n\r\t")
}

// visible reports whether the person may see an asset: its server (or
// stack) through their reach in resource mode; assets without a server
// (endpoints, domains, syncs, workspaces) are visible to every reader.
func visible(reach platform.Reach, key, environmentID string) bool {
	if platform.Everything(reach) {
		return true
	}
	if kind, rest, _ := strings.Cut(key, ":"); kind == "stack" {
		return reach("stack", rest) || (environmentID != "" && reach("server", environmentID))
	}
	if environmentID == "" {
		environmentID = environmentOf(key)
	}
	if environmentID == "" {
		return true
	}
	return reach("server", environmentID)
}

func reachOf(r *http.Request) platform.Reach { return platform.Reaching(r, "read") }

// describe reads what is known about an asset.
func (m *Module) describe(ctx context.Context, key string) AssetInfo {
	if m.Inventory != nil {
		if a, ok := m.Inventory(ctx, key); ok {
			if a.Tags == nil {
				a.Tags = []string{}
			}
			a.Key, a.Kind = key, kindOf(key)
			// Scans reach the asset through its server, whatever the
			// inventory says about it.
			if a.Environment == "" {
				a.Environment = environmentOf(key)
			}
			if m.Fleets != nil && a.Environment != "" && a.Groups == nil {
				a.Groups, _ = m.Fleets.GroupsOf(ctx, a.Environment)
			}
			return a
		}
	}
	a := AssetInfo{Key: key, Kind: kindOf(key), Tags: []string{}, Environment: environmentOf(key)}
	kind, rest, _ := strings.Cut(key, ":")
	switch kind {
	case "server", "cluster":
		_ = m.DB.QueryRow(ctx, `SELECT name,tags FROM environments WHERE id::text=$1`, rest).Scan(&a.Name, &a.Tags)
	case "container":
		_, name, _ := strings.Cut(rest, "/")
		a.Name = name
		_ = m.DB.QueryRow(ctx, `SELECT tags FROM environments WHERE id::text=$1`, a.Environment).Scan(&a.Tags)
	case "stack":
		_ = m.DB.QueryRow(ctx, `SELECT s.name,s.environment_id::text,COALESCE(e.tags,'{}') FROM stacks s LEFT JOIN environments e ON e.id=s.environment_id WHERE s.id::text=$1`, rest).Scan(&a.Name, &a.Environment, &a.Tags)
	default:
		a.Name = rest
	}
	// resource_metadata adds tags; until the inventory's project label
	// exists, a "project:<name>" tag is the project (decision Q2).
	var tags []string
	if m.DB.QueryRow(ctx, `SELECT tags FROM resource_metadata WHERE kind=$1 AND id=$2`, metadataKind(kind), rest).Scan(&tags) == nil {
		a.Tags = append(a.Tags, tags...)
	}
	if a.Tags == nil {
		a.Tags = []string{}
	}
	for _, t := range a.Tags {
		if v, ok := strings.CutPrefix(strings.ToLower(t), "stage:"); ok && a.Stage == "" {
			a.Stage = v
		}
		if v, ok := strings.CutPrefix(strings.ToLower(t), "project:"); ok && a.Project == "" {
			a.Project = v
		}
	}
	if a.Name == "" {
		a.Name = key
	}
	if m.Fleets != nil && a.Environment != "" {
		a.Groups, _ = m.Fleets.GroupsOf(ctx, a.Environment)
	}
	return a
}

func metadataKind(kind string) string {
	if kind == "server" || kind == "cluster" {
		return "environment"
	}
	return kind
}

func hasTag(a AssetInfo, tags []string) bool {
	for _, t := range a.Tags {
		for _, want := range tags {
			if strings.EqualFold(t, want) {
				return true
			}
		}
	}
	return false
}

// Selector picks assets for assignments, policies and waivers. Empty
// fields match everything.
type Selector struct {
	Kinds        []string `json:"kinds,omitempty"`
	Environments []string `json:"environments,omitempty"`
	Tags         []string `json:"tags,omitempty"`
	Projects     []string `json:"projects,omitempty"`
	Assets       []string `json:"assets,omitempty"`
	Groups       []string `json:"groups,omitempty"`
	Namespaces   []string `json:"namespaces,omitempty"`
}

func (s Selector) empty() bool {
	return len(s.Kinds)+len(s.Environments)+len(s.Tags)+len(s.Projects)+len(s.Assets)+len(s.Namespaces)+len(s.Groups) == 0
}

func anyFold(list []string, v string) bool {
	for _, x := range list {
		if strings.EqualFold(x, v) {
			return true
		}
	}
	return false
}

// matches reports whether an asset is selected.
func (s Selector) matches(a AssetInfo) bool {
	if len(s.Assets) > 0 && !anyFold(s.Assets, a.Key) {
		return false
	}
	if len(s.Kinds) > 0 && !anyFold(s.Kinds, a.Kind) {
		return false
	}
	if len(s.Environments) > 0 && !anyFold(s.Environments, a.Environment) {
		return false
	}
	if len(s.Tags) > 0 && !hasTag(a, s.Tags) {
		return false
	}
	if len(s.Projects) > 0 && !anyFold(s.Projects, a.Project) {
		return false
	}
	if len(s.Groups) > 0 && !slices.ContainsFunc(a.Groups, func(g string) bool { return slices.Contains(s.Groups, g) }) {
		return false
	}
	if len(s.Namespaces) > 0 && a.Kind == "k8s-workload" {
		parts := strings.Split(strings.TrimPrefix(a.Key, "k8s-object:"), "/")
		if len(parts) < 2 || !anyFold(s.Namespaces, parts[1]) {
			return false
		}
	}
	return true
}

// servers lists the agent servers (environment ID, name, agent ID).
func (m *Module) servers(ctx context.Context) ([]server, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,name,endpoint,kind,tags FROM environments ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []server{}
	for rows.Next() {
		var s server
		var endpoint string
		if err = rows.Scan(&s.ID, &s.Name, &endpoint, &s.Kind, &s.Tags); err != nil {
			return nil, err
		}
		s.Agent, _ = strings.CutPrefix(endpoint, "agent://")
		if s.Agent == endpoint {
			s.Agent = ""
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

type server struct {
	ID, Name, Agent, Kind string
	Tags                  []string
}
