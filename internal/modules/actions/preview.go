package actions

import (
	"net/http"
	"strings"

	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

// PreviewInput is a script that is not saved, with the inputs to run it
// with.
type PreviewInput struct {
	WorkspaceID string         `json:"workspaceId"`
	Name        string         `json:"name"`
	Runtime     string         `json:"runtime"`
	Settings    Settings       `json:"settings"`
	Script      string         `json:"script"`
	Arguments   map[string]any `json:"arguments"`
}

// previewSeconds is a preview job's time limit.
const previewSeconds = 300

// preview runs a script without saving it, as the caller, for at most five
// minutes. It may use what the caller may bind in the workspace, like a
// draft's test run, but it is nobody's saved script: secrets granted to a
// saved one are not the preview's.
func (m *Module) preview(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in PreviewInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	if in.WorkspaceID == "" {
		in.WorkspaceID = workspaces.DefaultID
	}
	if !workspaces.Exists(ctx, m.DB, in.WorkspaceID) {
		platform.Error(w, 400, "Choose an existing workspace")
		return
	}
	if !workspaces.RequireDeveloper(w, r, m.DB, in.WorkspaceID) {
		return
	}
	if in.Name = strings.TrimSpace(in.Name); in.Name == "" {
		in.Name = "Unsaved script"
	}
	if IsWorkflow(in.Runtime, in.Script) {
		platform.Error(w, 400, "A durable workflow runs once it is saved")
		return
	}
	if err := m.mayBind(ctx, in.WorkspaceID, in.Settings); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	s, err := m.SnapshotScript(ctx, in.WorkspaceID, "", in.Name, in.Runtime, in.Settings, in.Script)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	// Its results and grants belong to an ID of its own.
	p, err := runPayload(platform.ID(), s.Name, s.Runtime, s.Settings, s.Script, nil, s.Schema, in.Arguments)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	u := platform.CurrentUser(r)
	p.UserID, p.Test, p.InWorkspace, p.Shared, p.Manifest = u.ID, true, in.WorkspaceID, s.Shared, s.Manifest
	p.TimeoutSeconds, p.Caps = previewSeconds, platform.RunCapsFrom(ctx)
	j, err := m.Jobs.Enqueue(ctx, u, "action.run", "script-preview:"+platform.ID(), "Preview: "+in.Name, p)
	if err == nil {
		platform.Audit(m.DB, r, "action.preview", in.WorkspaceID, "queued")
	}
	jobs.Accepted(w, j, err)
}
