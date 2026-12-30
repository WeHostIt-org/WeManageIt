package flows

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"wemanageit/internal/modules/live"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

// Agent configurations (docs/AGENT-LIBRARY.md) are AI Agents saved once
// and used by name: their model, system prompt, limits and tools. An AI
// Agent node that names one keeps its own prompt, conversation and reply
// settings and takes the rest from it. A run takes the configuration as
// it is when the run starts, the newest version unless the node stays on
// one, and keeps that copy.

const schemaAgentConfigs = `
CREATE TABLE IF NOT EXISTS flow_agent_configs (
 id uuid PRIMARY KEY, workspace_id uuid NOT NULL, name text NOT NULL, description text NOT NULL DEFAULT '',
 config text NOT NULL, version integer NOT NULL DEFAULT 1,
 created_by text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now(),
 updated_by text NOT NULL DEFAULT '', updated_at timestamptz NOT NULL DEFAULT now(), archived_at timestamptz
);
CREATE UNIQUE INDEX IF NOT EXISTS flow_agent_configs_name ON flow_agent_configs(workspace_id, lower(name)) WHERE archived_at IS NULL;
CREATE TABLE IF NOT EXISTS flow_agent_config_versions (
 config_id uuid NOT NULL, version integer NOT NULL, config text NOT NULL,
 saved_by text NOT NULL DEFAULT '', saved_at timestamptz NOT NULL DEFAULT now(), PRIMARY KEY(config_id, version)
);`

const (
	configParam        = "configuration"
	configVersionParam = "configurationVersion"
	// configRoot is the agent itself among a configuration's connections.
	configRoot = "agent"
	// configSep joins an agent's ID to its configuration's tools'.
	configSep = "__cfg_"
	// maxConfigSize bounds a saved configuration.
	maxConfigSize = 512 << 10
)

// configOwned are the AI Agent parameters a configuration gives; the
// others stay with each node.
var configOwned = []string{"model", "effort", "maxTokens", "temperature", "webSearch", "webSearches", "searchDomains", "blockDomains",
	"system", "enabledTools", "maxRounds", "timeLimit", "toolResultKb", "maxInputTokens", "maxOutputTokens"}

// ownParams are the AI Agent's parameters, the ones a configuration gives
// hidden while the node uses one.
func ownParams(list []ParamSpec) []ParamSpec {
	for i := range list {
		if slices.Contains(configOwned, list[i].Name) {
			w := maps.Clone(list[i].ShowWhen)
			if w == nil {
				w = map[string][]any{}
			}
			w[configParam] = []any{""}
			list[i].ShowWhen = w
			list[i].Required = false
		}
	}
	return append([]ParamSpec{
		{Name: configParam, Label: "Configuration", Type: "agentConfig", Default: "",
			Description: "A saved agent from the Agent Library: its model, system prompt, limits and tools. Tools connected here are added to its own."},
		{Name: configVersionParam, Label: "Stay on version", Type: "number",
			Description: "Empty uses the newest version of the configuration.", Advanced: true},
	}, list...)
}

// AgentConfig is what a configuration holds: the model Credential, the AI
// Agent's parameters (the ones it gives), and its tools, as nodes joined
// to "agent" or to an agent among them.
type AgentConfig struct {
	Credential string         `json:"credential"`
	Parameters map[string]any `json:"parameters"`
	Tools      []Node         `json:"tools"`
	Edges      []Edge         `json:"edges"`
}

// SavedAgent is a configuration in a workspace's Agent Library.
type SavedAgent struct {
	ID          string      `json:"id"`
	WorkspaceID string      `json:"workspaceId"`
	Name        string      `json:"name"`
	Description string      `json:"description"`
	Version     int         `json:"version"`
	Config      AgentConfig `json:"config"`
	// UsedBy are the Flows whose agents use it that the caller may see.
	UsedBy    []AgentUse `json:"usedBy"`
	UpdatedAt time.Time  `json:"updatedAt"`
	UpdatedBy string     `json:"updatedBy"`
}

// AgentUse is a Flow that uses a configuration.
type AgentUse struct {
	FlowID string `json:"flowId"`
	Name   string `json:"name"`
}

// SavedAgentInput creates or saves a configuration. Graph and Node take it
// from an AI Agent in a Flow's graph, with its tools, instead of Config.
type SavedAgentInput struct {
	WorkspaceID string      `json:"workspaceId,omitempty"`
	Name        string      `json:"name"`
	Description string      `json:"description"`
	Config      AgentConfig `json:"config"`
	Graph       *Graph      `json:"graph,omitempty"`
	Node        string      `json:"node,omitempty"`
	// Version is the version that was edited; a newer one is not overwritten.
	Version int `json:"version,omitempty"`
}

// SavedAgentVersion is an earlier version of a configuration.
type SavedAgentVersion struct {
	Version int         `json:"version"`
	Config  AgentConfig `json:"config"`
	SavedBy string      `json:"savedBy"`
	SavedAt time.Time   `json:"savedAt"`
}

// configFrom takes an AI Agent node and its tools out of a graph.
func configFrom(g *Graph, id string) (AgentConfig, error) {
	n := g.node(id)
	if n == nil || n.Type != agentType {
		return AgentConfig{}, errors.New("Choose an AI Agent of the Flow")
	}
	if paramString(n, configParam) != "" {
		return AgentConfig{}, errors.New("This agent already uses a configuration; edit that one, or save it under a new name in the Agent Library")
	}
	sub, err := evalGraph(*g, id)
	if err != nil {
		return AgentConfig{}, err
	}
	c := AgentConfig{Credential: n.Credentials["credential"], Parameters: map[string]any{}, Tools: []Node{}, Edges: []Edge{}}
	for k, v := range n.Parameters {
		if slices.Contains(configOwned, k) {
			c.Parameters[k] = v
		}
	}
	for _, t := range sub.Nodes {
		if t.ID != id && !strings.HasPrefix(t.ID, "evaluation_start") {
			c.Tools = append(c.Tools, t)
		}
	}
	for _, e := range sub.Edges {
		if e.SourceHandle != toolsHandle {
			continue
		}
		if e.Source == id {
			e.Source = configRoot
		}
		c.Edges = append(c.Edges, e)
	}
	return c, nil
}

// graph is a configuration as a small Flow, to check it.
func (c AgentConfig) graph() Graph {
	params := maps.Clone(c.Parameters)
	if params == nil {
		params = map[string]any{}
	}
	params["prompt"] = "Check"
	agent := Node{ID: configRoot, Name: "Agent (configuration)", Type: agentType, Parameters: params}
	if c.Credential != "" {
		agent.Credentials = map[string]string{"credential": c.Credential}
	}
	g := Graph{Nodes: []Node{{ID: "start_check", Name: "Start (configuration)", Type: "trigger.manual"}, agent},
		Edges: []Edge{{ID: "check_in", Source: "start_check", Target: configRoot}}}
	g.Nodes = append(g.Nodes, c.Tools...)
	g.Edges = append(g.Edges, c.Edges...)
	return g
}

// check validates a configuration and keeps only the parameters it gives.
func (c *AgentConfig) check(ctx context.Context) error {
	for k := range c.Parameters {
		if !slices.Contains(configOwned, k) {
			return fmt.Errorf("A configuration does not hold the agent's %s; each node keeps its own", k)
		}
	}
	if c.Parameters == nil {
		c.Parameters = map[string]any{}
	}
	if c.Tools == nil {
		c.Tools = []Node{}
	}
	if c.Edges == nil {
		c.Edges = []Edge{}
	}
	for _, t := range c.Tools {
		if t.ID == configRoot {
			return errors.New("Give the tool with the ID agent another ID")
		}
		if strings.Contains(t.ID, configSep) || paramString(&t, configParam) != "" {
			return fmt.Errorf("%s: a configuration's own agents cannot use configurations", t.Name)
		}
	}
	for _, e := range c.Edges {
		if e.SourceHandle != toolsHandle {
			return errors.New("A configuration holds only an agent's tools")
		}
	}
	g := cloneGraph(c.graph())
	if err := checkGraph(&g); err != nil {
		return err
	}
	joined := map[string]bool{}
	for _, e := range c.Edges {
		joined[e.Target] = true
	}
	for _, t := range c.Tools {
		if !joined[t.ID] {
			return fmt.Errorf("%s is not connected to the agent", t.Name)
		}
	}
	return checkTenantGraph(ctx, &g)
}

// loadAgent reads a configuration by ID in a workspace; version 0 is the
// newest.
func (m *Module) loadAgent(ctx context.Context, workspace, id string, version int) (SavedAgent, error) {
	var a SavedAgent
	var sealed string
	err := m.DB.QueryRow(ctx, `SELECT id::text,workspace_id::text,name,description,version,config,updated_at,updated_by FROM flow_agent_configs
 WHERE id::text=$1 AND ($2='' OR workspace_id::text=$2) AND archived_at IS NULL`, id, workspace).
		Scan(&a.ID, &a.WorkspaceID, &a.Name, &a.Description, &a.Version, &sealed, &a.UpdatedAt, &a.UpdatedBy)
	if err != nil {
		return a, err
	}
	if version > 0 && version != a.Version {
		if err = m.DB.QueryRow(ctx, `SELECT version,config,saved_at,saved_by FROM flow_agent_config_versions WHERE config_id::text=$1 AND version=$2`, id, version).
			Scan(&a.Version, &sealed, &a.UpdatedAt, &a.UpdatedBy); err != nil {
			return a, err
		}
	}
	raw, err := m.Vault.Open(sealed)
	if err == nil {
		err = json.Unmarshal([]byte(raw), &a.Config)
	}
	a.UsedBy = []AgentUse{}
	return a, err
}

// withConfigurations is g with its agents' configurations filled in: their
// settings on the nodes, and their tools connected to them. It returns who
// last saved the ones it used. g itself is not changed.
func (m *Module) withConfigurations(ctx context.Context, workspace string, g Graph) (Graph, []string, error) {
	uses := func(n *Node) bool {
		return n.Type == agentType && !n.Settings.Disabled && paramString(n, configParam) != ""
	}
	if !slices.ContainsFunc(g.Nodes, func(n Node) bool { return uses(&n) }) {
		return g, nil, nil
	}
	g = cloneGraph(g)
	g.Before = map[string]Node{}
	names := map[string]bool{}
	for _, n := range g.Nodes {
		names[strings.ToLower(n.Name)] = true
	}
	var editors []string
	for i := range len(g.Nodes) {
		n := &g.Nodes[i]
		if !uses(n) {
			continue
		}
		version := 0
		if v, ok := num(n.Parameters[configVersionParam]); ok {
			version = int(v)
		}
		a, err := m.loadAgent(ctx, workspace, paramString(n, configParam), version)
		if errors.Is(err, pgx.ErrNoRows) {
			if version > 0 {
				return g, nil, fmt.Errorf("Node %s: its agent configuration has no version %d in this workspace", n.Name, version)
			}
			return g, nil, fmt.Errorf("Node %s: its agent configuration is not in this workspace's Agent Library", n.Name)
		}
		if err != nil {
			return g, nil, fmt.Errorf("Node %s: its agent configuration could not be read", n.Name)
		}
		editors = append(editors, a.UpdatedBy)
		n = m.applyConfig(&g, i, a.Config, names)
	}
	return g, editors, checkGraph(&g)
}

// tryConfig is g with a configuration's edited settings in place of the
// saved ones, whatever version its agents stay on.
func (m *Module) tryConfig(ctx context.Context, g Graph, c *EvalConfiguration) (Graph, error) {
	if err := c.Config.check(ctx); err != nil {
		return g, err
	}
	g = cloneGraph(g)
	g.Before = map[string]Node{}
	names := map[string]bool{}
	for _, n := range g.Nodes {
		names[strings.ToLower(n.Name)] = true
	}
	found := false
	for i := range len(g.Nodes) {
		if n := &g.Nodes[i]; n.Type != agentType || c.ID == "" || paramString(n, configParam) != c.ID {
			continue
		}
		found = true
		n := m.applyConfig(&g, i, c.Config, names)
		delete(n.Parameters, configParam)
		delete(n.Parameters, configVersionParam)
	}
	g.Before = nil
	if !found {
		return g, errors.New("This Flow does not use the configuration")
	}
	return g, checkGraph(&g)
}

// applyConfig fills the configuration in on the graph's i-th node.
func (m *Module) applyConfig(g *Graph, i int, c AgentConfig, names map[string]bool) *Node {
	n := &g.Nodes[i]
	before := *n
	before.Parameters, before.Credentials = maps.Clone(n.Parameters), maps.Clone(n.Credentials)
	g.Before[n.ID] = before
	for _, k := range configOwned {
		delete(n.Parameters, k)
		if v, ok := c.Parameters[k]; ok {
			n.Parameters[k] = v
		}
	}
	n.Credentials = map[string]string{}
	if c.Credential != "" {
		n.Credentials["credential"] = c.Credential
	}
	id, pos := n.ID, n.Position
	ids := func(s string) string {
		if s == configRoot {
			return id
		}
		s = id + configSep + s
		if len(s) > 64 {
			// Long IDs keep their end, which tells the tools apart.
			s = id[:min(len(id), 20)] + configSep + s[len(s)-(64-20-len(configSep)):]
		}
		return s
	}
	for k, t := range c.Tools {
		t.ID = ids(t.ID)
		t.Position = [2]float64{pos[0] + float64(k)*180, pos[1] + 200}
		base := t.Name
		for x := 2; names[strings.ToLower(t.Name)]; x++ {
			t.Name = fmt.Sprintf("%s (%d)", base, x)
			if t.Settings.Tool == nil || t.Settings.Tool.Name == "" {
				// The model keeps the tool's own name.
				ts := ToolSettings{}
				if t.Settings.Tool != nil {
					ts = *t.Settings.Tool
				}
				named := t
				named.Name = base
				ts.Name = toolNameOf(&named)
				t.Settings.Tool = &ts
			}
		}
		names[strings.ToLower(t.Name)] = true
		g.Nodes = append(g.Nodes, t)
	}
	for _, e := range c.Edges {
		e.Source, e.Target = ids(e.Source), ids(e.Target)
		e.ID = id + configSep + e.ID
		if len(e.ID) > 100 {
			e.ID = e.ID[len(e.ID)-100:]
		}
		g.Edges = append(g.Edges, e)
	}
	return &g.Nodes[i]
}

// asDrawn is a run's graph as the editor has it: without what its agents'
// configurations filled in.
func (g Graph) asDrawn() Graph {
	if len(g.Before) == 0 {
		return g
	}
	out := g
	out.Before, out.Nodes, out.Edges = nil, nil, nil
	filled := func(id string) bool {
		at := strings.LastIndex(id, configSep)
		return at > 0
	}
	for _, n := range g.Nodes {
		if filled(n.ID) {
			continue
		}
		if b, ok := g.Before[n.ID]; ok {
			n = b
		}
		out.Nodes = append(out.Nodes, n)
	}
	for _, e := range g.Edges {
		if !filled(e.Target) {
			out.Edges = append(out.Edges, e)
		}
	}
	return out
}

// --- The Agent Library's configurations over HTTP ------------------------

func (m *Module) registerAgentConfigs(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/agent-library/configurations", m.listAgents)
	mux.HandleFunc("POST /api/agent-library/configurations", m.createAgent)
	mux.HandleFunc("GET /api/agent-library/configurations/{id}", m.getAgent)
	mux.HandleFunc("PUT /api/agent-library/configurations/{id}", m.updateAgent)
	mux.HandleFunc("GET /api/agent-library/configurations/{id}/versions", m.agentVersions)
	mux.HandleFunc("POST /api/agent-library/configurations/{id}/archive", m.archiveAgent)
}

const agentsPath = "/agent-library/configurations"

// agentsChanged tells open Agent Library pages to load again.
func (m *Module) agentsChanged(ctx context.Context) {
	_ = live.Publish(context.WithoutCancel(ctx), m.DB, agentsPath)
}

// agentOf reads the path's configuration for a member of its workspace;
// edit asks for a developer.
func (m *Module) agentOf(w http.ResponseWriter, r *http.Request, edit bool) (SavedAgent, bool) {
	if !platform.RequireRole(w, r, "admin") {
		return SavedAgent{}, false
	}
	a, err := m.loadAgent(r.Context(), "", r.PathValue("id"), 0)
	if err != nil || workspaces.CallerRole(r.Context(), m.DB, a.WorkspaceID) == "" {
		platform.Error(w, 404, "Configuration not found")
		return a, false
	}
	if edit && !workspaces.RequireDeveloper(w, r, m.DB, a.WorkspaceID) {
		return a, false
	}
	return a, true
}

func (m *Module) listAgents(w http.ResponseWriter, r *http.Request) {
	ws, _, ok := m.aiWorkspace(w, r, r.URL.Query().Get("workspaceId"))
	if !ok {
		return
	}
	ctx := r.Context()
	rows, err := m.DB.Query(ctx, `SELECT id::text,workspace_id::text,name,description,version,config,updated_at,updated_by FROM flow_agent_configs
 WHERE workspace_id::text=$1 AND archived_at IS NULL ORDER BY lower(name) LIMIT 500`, ws)
	if err != nil {
		platform.Error(w, 500, "Could not load the configurations")
		return
	}
	defer rows.Close()
	out := []SavedAgent{}
	for rows.Next() {
		var a SavedAgent
		var sealed string
		if err := rows.Scan(&a.ID, &a.WorkspaceID, &a.Name, &a.Description, &a.Version, &sealed, &a.UpdatedAt, &a.UpdatedBy); err != nil {
			platform.Error(w, 500, "Could not read the configurations")
			return
		}
		if raw, err := m.Vault.Open(sealed); err == nil {
			_ = json.Unmarshal([]byte(raw), &a.Config)
		}
		a.UsedBy = []AgentUse{}
		out = append(out, a)
	}
	if rows.Err() != nil {
		platform.Error(w, 500, "Could not read the configurations")
		return
	}
	rows.Close()
	m.agentUses(ctx, ws, out)
	platform.JSON(w, 200, out)
}

// agentUses fills in which of the workspace's Flows the caller may see use
// each configuration.
func (m *Module) agentUses(ctx context.Context, ws string, list []SavedAgent) {
	if len(list) == 0 {
		return
	}
	at := map[string]int{}
	for i, a := range list {
		at[a.ID] = i
	}
	all, readable := m.readableFlows(ctx, ws)
	rows, err := m.DB.Query(ctx, `SELECT id::text,name,definition FROM flows WHERE kind=$1 AND workspace_id::text=$2 ORDER BY name`, KindGraph, ws)
	if err != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		var use AgentUse
		var sealed string
		if rows.Scan(&use.FlowID, &use.Name, &sealed) != nil {
			return
		}
		if !all && !slices.Contains(readable, use.FlowID) {
			continue
		}
		g, err := m.openGraph(sealed)
		if err != nil {
			continue
		}
		seen := map[int]bool{}
		for i := range g.Nodes {
			if k, ok := at[paramString(&g.Nodes[i], configParam)]; ok && g.Nodes[i].Type == agentType && !seen[k] {
				seen[k] = true
				list[k].UsedBy = append(list[k].UsedBy, use)
			}
		}
	}
}

func (m *Module) getAgent(w http.ResponseWriter, r *http.Request) {
	a, ok := m.agentOf(w, r, false)
	if !ok {
		return
	}
	one := []SavedAgent{a}
	m.agentUses(r.Context(), a.WorkspaceID, one)
	platform.JSON(w, 200, one[0])
}

// agentInput reads and checks a configuration to save.
func (m *Module) agentInput(w http.ResponseWriter, r *http.Request) (SavedAgentInput, string, bool) {
	var in SavedAgentInput
	if !platform.Decode(w, r, &in) {
		return in, "", false
	}
	in.Name, in.Description = strings.TrimSpace(in.Name), strings.TrimSpace(in.Description)
	bad := func(s string) (SavedAgentInput, string, bool) {
		platform.Error(w, 400, s)
		return in, "", false
	}
	if in.Name == "" || utf8.RuneCountInString(in.Name) > 80 {
		return bad("Name the configuration, in at most 80 characters")
	}
	if utf8.RuneCountInString(in.Description) > 300 {
		return bad("Keep the description to 300 characters")
	}
	if in.Graph != nil {
		c, err := configFrom(in.Graph, in.Node)
		if err != nil {
			return bad(err.Error())
		}
		in.Config = c
	}
	if err := in.Config.check(r.Context()); err != nil {
		badDefinition(w, err)
		return in, "", false
	}
	b, _ := json.Marshal(in.Config)
	if len(b) > maxConfigSize {
		return bad("Keep a configuration under 512 KiB")
	}
	return in, m.Vault.Seal(string(b)), true
}

func (m *Module) agentSaveFailed(w http.ResponseWriter, err error) {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		platform.Error(w, 409, "A configuration in this workspace already has that name")
		return
	}
	platform.Error(w, 500, "Could not save the configuration")
}

func (m *Module) createAgent(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	in, sealed, ok := m.agentInput(w, r)
	if !ok {
		return
	}
	if in.WorkspaceID == "" || !workspaces.Exists(r.Context(), m.DB, in.WorkspaceID) {
		platform.Error(w, 400, "Choose an existing workspace")
		return
	}
	if !workspaces.RequireDeveloper(w, r, m.DB, in.WorkspaceID) {
		return
	}
	id, user := platform.ID(), platform.CurrentUser(r).Username
	if _, err := m.DB.Exec(r.Context(), `WITH c AS (INSERT INTO flow_agent_configs(id,workspace_id,name,description,config,created_by,updated_by) VALUES($1,$2,$3,$4,$5,$6,$6) RETURNING id)
 INSERT INTO flow_agent_config_versions(config_id,version,config,saved_by) SELECT id,1,$5,$6 FROM c`, id, in.WorkspaceID, in.Name, in.Description, sealed, user); err != nil {
		m.agentSaveFailed(w, err)
		return
	}
	platform.Audit(m.DB, r, "agent.configuration.create", id, "success")
	m.agentsChanged(r.Context())
	a, _ := m.loadAgent(r.Context(), "", id, 0)
	platform.JSON(w, 201, a)
}

func (m *Module) updateAgent(w http.ResponseWriter, r *http.Request) {
	a, ok := m.agentOf(w, r, true)
	if !ok {
		return
	}
	in, sealed, ok := m.agentInput(w, r)
	if !ok {
		return
	}
	if in.Version != 0 && in.Version != a.Version {
		platform.Error(w, 409, fmt.Sprintf("Version %d was saved meanwhile; open the configuration again", a.Version))
		return
	}
	user := platform.CurrentUser(r).Username
	before, _ := json.Marshal(a.Config)
	after, _ := json.Marshal(in.Config)
	next := a.Version
	if string(before) != string(after) {
		next++
	}
	tag, err := m.DB.Exec(r.Context(), `WITH c AS (UPDATE flow_agent_configs SET name=$2,description=$3,config=$4,version=$5,updated_by=$6,updated_at=now() WHERE id=$1 AND version=$7 AND archived_at IS NULL RETURNING id)
 INSERT INTO flow_agent_config_versions(config_id,version,config,saved_by) SELECT id,$5,$4,$6 FROM c ON CONFLICT (config_id,version) DO UPDATE SET config=EXCLUDED.config`,
		a.ID, in.Name, in.Description, sealed, next, user, a.Version)
	if err != nil {
		m.agentSaveFailed(w, err)
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 409, "Someone saved this configuration meanwhile; open it again")
		return
	}
	platform.Audit(m.DB, r, "agent.configuration.update", a.ID, "success")
	m.agentsChanged(r.Context())
	one := []SavedAgent{{}}
	one[0], _ = m.loadAgent(r.Context(), "", a.ID, 0)
	m.agentUses(r.Context(), a.WorkspaceID, one)
	platform.JSON(w, 200, one[0])
}

func (m *Module) agentVersions(w http.ResponseWriter, r *http.Request) {
	a, ok := m.agentOf(w, r, false)
	if !ok {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT version,config,saved_by,saved_at FROM flow_agent_config_versions WHERE config_id::text=$1 ORDER BY version DESC LIMIT 100`, a.ID)
	if err != nil {
		platform.Error(w, 500, "Could not load the versions")
		return
	}
	defer rows.Close()
	out := []SavedAgentVersion{}
	for rows.Next() {
		var v SavedAgentVersion
		var sealed string
		if rows.Scan(&v.Version, &sealed, &v.SavedBy, &v.SavedAt) != nil {
			platform.Error(w, 500, "Could not read the versions")
			return
		}
		if raw, err := m.Vault.Open(sealed); err == nil {
			_ = json.Unmarshal([]byte(raw), &v.Config)
		}
		out = append(out, v)
	}
	platform.JSON(w, 200, out)
}

func (m *Module) archiveAgent(w http.ResponseWriter, r *http.Request) {
	a, ok := m.agentOf(w, r, true)
	if !ok {
		return
	}
	one := []SavedAgent{a}
	m.agentUses(r.Context(), a.WorkspaceID, one)
	if n := len(one[0].UsedBy); n > 0 {
		platform.Error(w, 409, fmt.Sprintf("%s uses this configuration; choose another there first", one[0].UsedBy[0].Name))
		return
	}
	if _, err := m.DB.Exec(r.Context(), `UPDATE flow_agent_configs SET archived_at=now(),updated_by=$2 WHERE id=$1`, a.ID, platform.CurrentUser(r).Username); err != nil {
		platform.Error(w, 500, "Could not archive the configuration")
		return
	}
	platform.Audit(m.DB, r, "agent.configuration.archive", a.ID, "success")
	m.agentsChanged(r.Context())
	platform.JSON(w, 200, map[string]bool{"ok": true})
}
