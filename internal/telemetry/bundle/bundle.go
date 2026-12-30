// Package bundle holds the parts of an Observe provisioning bundle that
// more than one module reads (docs/OBSERVABILITY.md#provisioning-as-code).
package bundle

import "encoding/json"

// Folder is a folder in a bundle, known by its uid.
type Folder struct {
	UID   string `json:"uid"`
	Title string `json:"title"`
	// Parent is the uid of the folder it is in.
	Parent string `json:"parent"`
	// Permissions replace the folder's own; left out, they are set on the
	// page and kept.
	Permissions *[]Permission `json:"permissions"`
}

// Permission gives a group or a user, by name, a level.
type Permission struct {
	Group string `json:"group"`
	User  string `json:"user"`
	Level string `json:"level"`
}

// Dashboard is a dashboard in a bundle.
type Dashboard struct {
	// UID overrides the dashboard's own.
	UID string `json:"uid"`
	// Folder is the uid of the folder it is in.
	Folder string `json:"folder"`
	// Format is wemanageit (default), as the API returns a dashboard, or
	// grafana, a dashboard's JSON model.
	Format string `json:"format"`
	// Dashboard is the dashboard itself, as an object or as JSON text.
	Dashboard json.RawMessage `json:"dashboard"`
	// File is the path of the dashboard's JSON beside the bundle, for a
	// bundle that is itself a file.
	File string `json:"file"`
	// Inputs maps a Grafana dashboard's data sources to WeManageIt's.
	Inputs      map[string]string `json:"inputs"`
	KeepColours bool              `json:"keepColours"`
}

// Change is one change a bundle makes to folders or dashboards.
type Change struct {
	Kind   string `json:"kind"`   // folder, dashboard
	Name   string `json:"name"`   // its title or name
	Action string `json:"action"` // create, update, delete, unchanged, error
	Error  string `json:"error,omitempty"`
}
