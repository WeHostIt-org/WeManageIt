package backuppolicies

import (
	"context"

	"wemanageit/internal/sharedvalues"
)

// toRepository says the Shared Values read next go to a Backup Repository:
// its address decides where.
func toRepository(ctx context.Context, id, name, kind string, config map[string]any, url string) context.Context {
	if kind != "" && kind != "restic" {
		// Core derives it from the fields.
		url = ""
	}
	return sharedvalues.WithConsumer(ctx, sharedvalues.Consumer{Kind: "backup", ID: id, Name: name, Print: sharedvalues.Print(kind, config, url)})
}
