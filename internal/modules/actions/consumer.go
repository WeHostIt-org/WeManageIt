package actions

import (
	"context"

	"wemanageit/internal/platform"
	"wemanageit/internal/sharedvalues"
)

// begin makes the run a consumer of secrets: its code and settings, and
// those of the Flow it is a step of. Both decide where a value goes.
func (m *Module) begin(ctx context.Context, p payload) (context.Context, error) {
	kind, name := "action", p.Name
	var saved bool
	if m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM actions WHERE id::text=$1)`, p.ActionID).Scan(&saved) != nil || !saved {
		kind = "script"
	}
	c := sharedvalues.Consumer{Kind: kind, ID: p.ActionID, Name: name, User: platform.User{ID: p.UserID},
		Editors: m.Editors(ctx, p.Workspace, p.ActionID, p.Runtime, p.Shared)}
	var parent string
	_ = m.DB.QueryRow(ctx, `SELECT COALESCE(parent_id::text,'') FROM jobs WHERE id::text=$1`, p.Job).Scan(&parent)
	var around any
	if of, ok := sharedvalues.RunConsumer(ctx, parent); ok {
		around = of.Print
		c.Name += " of " + of.Name
		c.Editors = append(c.Editors, of.Editors...)
	} else if p.Schema != nil && len(p.Schema.Secrets()) > 0 {
		// Whoever starts it picks the secret, and with it where it goes.
		around = p.Arguments
	}
	c.Print = sharedvalues.Print(p.Runtime, p.Script, p.Settings, p.Schema, p.Shared, p.Manifest, p.Codebase, around)
	return sharedvalues.Begin(ctx, p.Job, c)
}
