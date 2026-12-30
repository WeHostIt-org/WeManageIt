package actions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

// Snapshot is everything a Flow step needs to run an Action or an inline
// script, captured when the flow run is accepted so later edits never
// change it. Inputs are added when the step runs.
type Snapshot struct {
	// InWorkspace is an inline script's workspace, which a Flow or app
	// nobody saved yet cannot be asked for.
	InWorkspace string `json:"inWorkspace,omitempty"`
	// ActionID is the Action, or the Flow for inline scripts.
	ActionID string            `json:"actionId"`
	Name     string            `json:"name"`
	Runtime  string            `json:"runtime"`
	Settings Settings          `json:"settings"`
	Script   string            `json:"script"`
	Defaults map[string]any    `json:"defaults,omitempty"`
	Schema   *Schema           `json:"schema,omitempty"`
	Codebase string            `json:"codebase,omitempty"`
	Version  int               `json:"version,omitempty"`
	Shared   map[string]string `json:"shared,omitempty"`
	Manifest *Manifest         `json:"manifest,omitempty"`
	// Files are written next to the script, and Agent makes the step a
	// coding agent's; both are set when the step is prepared.
	Files map[string]string `json:"files,omitempty"`
	Agent *AgentGrant       `json:"agent,omitempty"`
}

// SnapshotAction captures the deployed version of an Action, named by ID
// or by name in a workspace.
func (m *Module) SnapshotAction(ctx context.Context, workspaceID, ref string) (Snapshot, error) {
	var s Snapshot
	var workspace, sealed string
	var defaults []byte
	err := m.DB.QueryRow(ctx, `SELECT id,name,runtime,settings,script,arguments,schema,version,workspace_id,codebase FROM actions
 WHERE (id::text=$1 OR (name=$1 AND workspace_id::text=$2)) ORDER BY id::text=$1 DESC LIMIT 1`, ref, workspaceID).
		Scan(&s.ActionID, &s.Name, &s.Runtime, &s.Settings, &sealed, &defaults, &s.Schema, &s.Version, &workspace, &s.Codebase)
	if err != nil {
		return s, fmt.Errorf("No Action %s in this workspace", ref)
	}
	if workspace != workspaceID {
		return s, fmt.Errorf("Action %s is in another workspace", s.Name)
	}
	if err = m.callerMayRun(ctx, workspaceID, s.ActionID); err != nil {
		return s, err
	}
	if s.Script, err = m.Vault.Open(sealed); err != nil {
		return s, err
	}
	if IsWorkflow(s.Runtime, s.Script) {
		return s, fmt.Errorf("Action %s is a durable workflow; start it from Actions or the API", s.Name)
	}
	_ = json.Unmarshal(defaults, &s.Defaults)
	if s.Schema != nil && s.Schema.Type == "" && len(s.Schema.Properties) == 0 {
		s.Schema = nil
	}
	s.Manifest, s.Shared, err = m.manifest(ctx, workspaceID, s.ActionID, s.Runtime, s.Settings, s.Script, s.Codebase)
	return s, err
}

// SnapshotScript captures an inline script: its runtime settings are
// checked like an Action's, and its main function's parameters become its
// inputs.
func (m *Module) SnapshotScript(ctx context.Context, workspaceID, ownerID, name, runtime string, settings Settings, script string) (Snapshot, error) {
	in := Input{WorkspaceID: workspaceID, Runtime: runtime, Settings: settings, Script: script, Name: name, workspace: workspaceID}
	if strings.TrimSpace(script) == "" || len(script) > maxScript {
		return Snapshot{}, errors.New("Give the step a script of up to 256 KiB")
	}
	if err := m.callerMayRun(ctx, workspaceID, ""); err != nil {
		return Snapshot{}, err
	}
	if onHosts(runtime, settings) {
		return Snapshot{}, errors.New("Inline scripts do not run on Server hosts; use a Script placed on Server Hosts")
	}
	if err := m.validateRuntime(ctx, &in); err != nil {
		return Snapshot{}, err
	}
	s := Snapshot{InWorkspace: workspaceID, ActionID: ownerID, Name: name, Runtime: in.Runtime, Settings: in.Settings, Script: script, Schema: InferSchema(in.Runtime, script, nil)}
	var err error
	s.Manifest, s.Shared, err = m.manifest(ctx, workspaceID, ownerID, s.Runtime, s.Settings, s.Script, "")
	return s, err
}

// SnapshotAgent captures a coding agent's step: a container in a sandbox
// template that runs settings.Command. Its files and grant are added when
// the step runs.
func (m *Module) SnapshotAgent(ctx context.Context, workspaceID, ownerID, name string, settings Settings) (Snapshot, error) {
	if settings.Template == "" {
		return Snapshot{}, errors.New("Choose a sandbox template")
	}
	if err := m.callerMayRun(ctx, workspaceID, ""); err != nil {
		return Snapshot{}, err
	}
	in := Input{WorkspaceID: workspaceID, Runtime: "container", Settings: settings, Name: name, workspace: workspaceID, agent: true}
	if err := m.validateRuntime(ctx, &in); err != nil {
		return Snapshot{}, err
	}
	return Snapshot{ActionID: ownerID, Name: name, Runtime: in.Runtime, Settings: in.Settings}, nil
}

// callerMayRun checks a raised caller's own access when a flow resolves a
// step: they belong to the workspace, and may run the Action (actionID,
// or "" for an inline script). Requests that run as the caller's own role,
// and executions with no caller, are not checked here.
func (m *Module) callerMayRun(ctx context.Context, workspaceID, actionID string) error {
	if !workspaces.Delegated(ctx) || platform.ContextUser(ctx).ID == "" {
		return nil
	}
	if workspaces.CallerRole(ctx, m.DB, workspaceID) == "" {
		return errors.New("You are not a member of this workspace")
	}
	if actionID != "" {
		if level, _ := workspaces.CallerItemLevel(ctx, m.DB, "action", actionID); level < 2 {
			return errors.New("You may not run this Action")
		}
	}
	return nil
}

// PrepareStep makes a child execution of a snapshot with the step's
// inputs. Each step has its own resource, so steps of one flow (or the
// same Action in parallel branches) never block each other. caps are the
// run's caps (a run token's authors), which the step's credentials keep.
func (m *Module) PrepareStep(s Snapshot, arguments map[string]any, label string, timeoutSeconds int, caps ...string) (jobs.Prepared, error) {
	p, err := runPayload(s.ActionID, s.Name, s.Runtime, s.Settings, s.Script, s.Defaults, s.Schema, arguments)
	if err != nil {
		return jobs.Prepared{}, err
	}
	p.Version, p.Codebase, p.Shared, p.Manifest, p.TimeoutSeconds, p.Caps = s.Version, s.Codebase, s.Shared, s.Manifest, timeoutSeconds, caps
	p.Files, p.Agent, p.InWorkspace = s.Files, s.Agent, s.InWorkspace
	return jobs.Prepare("action.run", "flow-step:"+platform.ID(), label, p)
}

// Result reads what a run returned; nil when it returned nothing.
func (m *Module) Result(ctx context.Context, jobID string) (json.RawMessage, error) {
	var raw []byte
	err := m.DB.QueryRow(ctx, `SELECT result FROM action_results WHERE job_id::text=$1`, jobID).Scan(&raw)
	if err != nil || raw == nil {
		return nil, err
	}
	return raw, nil
}
