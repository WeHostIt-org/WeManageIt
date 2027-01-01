package work

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/pluginkit"
	"wemanageit/internal/sections"
)

// An issue belongs to a workspace such as Infrastructure (docs/WORK.md,
// "In Other Workspaces") when its project names the workspace, when it was
// created there, or when it links an asset or alert of it. Links are what
// is stored; nothing is guessed from its text.

// schemaV70 lets a project name the workspaces its issues belong to, and an
// issue keep the one it was created in.
const schemaV70 = `
ALTER TABLE work_projects ADD COLUMN IF NOT EXISTS workspaces text[] NOT NULL DEFAULT '{}';
ALTER TABLE work_issues ADD COLUMN IF NOT EXISTS made_in text NOT NULL DEFAULT '';
INSERT INTO module_migrations VALUES('work',70) ON CONFLICT DO NOTHING;`

// workspacesOf checks the workspaces a project names; none given keeps now.
func workspacesOf(in *[]string, now []string) ([]string, error) {
	if in == nil {
		return append([]string{}, now...), nil
	}
	list, err := pluginkit.CleanAreas(*in)
	if err != nil {
		return nil, refuse(400, err.Error())
	}
	return list, nil
}

// madeIn checks the workspace an issue is created in.
func madeIn(id string) error {
	if id != "" && !pluginkit.ValidArea(id) {
		return refuse(400, "workspace must be a workspace's ID, such as infrastructure")
	}
	return nil
}

// inWorkspace is the condition that issue i belongs to a workspace, with
// its parameters numbered from first.
func (m *Module) inWorkspace(ctx context.Context, workspace string, first int) (string, []any) {
	args := []any{workspace}
	cond := []string{fmt.Sprintf(`i.made_in=$%d`, first),
		fmt.Sprintf(`i.project_id IN (SELECT wp.id FROM work_projects wp WHERE wp.tenant_id=$1 AND $%d=ANY(wp.workspaces))`, first)}
	linked := func(kind, of string, more ...any) {
		cond = append(cond, `EXISTS(SELECT 1 FROM work_refs wr WHERE wr.tenant_id=$1 AND wr.issue_id=i.id AND wr.kind='`+kind+`' AND `+of+`)`)
		args = append(args, more...)
	}
	// Assets and alerts are the platform's: a tenant's issues link none.
	if tenant.Of(ctx) == tenant.Platform {
		var assets, alerts bool
		_ = m.DB.QueryRow(ctx, `SELECT to_regclass('inventory_assets') IS NOT NULL,to_regclass('alerts') IS NOT NULL`).Scan(&assets, &alerts)
		if assets {
			linked("asset", fmt.Sprintf(`EXISTS(SELECT 1 FROM inventory_assets ia WHERE ia.id::text=wr.ref AND ia.kind=ANY($%d::text[]))`, first+len(args)), sections.ResourcesIn(workspace))
		}
		if alerts {
			in := sections.AlertsIn(workspace)
			linked("alert", `EXISTS(SELECT 1 FROM alerts al WHERE al.id::text=wr.ref AND `+in.SQL("al.type", first+len(args))+`)`, in.Args()...)
		}
	}
	return "(" + strings.Join(cond, " OR ") + ")", slices.Clip(args)
}
