package work

// Moving freely (docs/WORK.md, Moving Freely): a project may turn its
// workflows' limits off. Its issues keep the workflow they follow, so turning
// it off again brings the rules back; meanwhile every status the project uses
// is reached from every other, with nothing to fill in or approve first.

import (
	"context"
	"slices"

	"github.com/jackc/pgx/v5"
)

// schemaV45 lets a project turn its workflows' limits off.
const schemaV45 = `
ALTER TABLE work_projects ADD COLUMN IF NOT EXISTS free_moves boolean NOT NULL DEFAULT false;
INSERT INTO module_migrations VALUES('work',45) ON CONFLICT DO NOTHING;`

// projectDefinition is a workflow as a project's issues follow it: its
// published version or, when the project moves freely, its statuses and the
// project's others with a plain transition to each from anywhere.
func projectDefinition(ctx context.Context, q querier, projectID, workflowID string) (Definition, error) {
	def, err := definition(ctx, q, workflowID)
	if err != nil {
		return def, err
	}
	var free bool
	if err := q.QueryRow(ctx, `SELECT free_moves FROM work_projects WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), projectID).Scan(&free); err != nil || !free {
		return def, err
	}
	return freed(ctx, q, projectID, def)
}

// freed opens a definition up. The project's statuses are the workflow's,
// those of its other workflows, its own, the ones on the boards that show it
// and the ones its issues are in.
func freed(ctx context.Context, q querier, projectID string, def Definition) (Definition, error) {
	rows, err := q.Query(ctx, `SELECT s.id::text,s.name,s.archived FROM work_statuses s
 WHERE s.tenant_id=$1 AND (s.project_id IS NULL OR s.project_id::text=$2) AND (s.id::text=ANY($3)
  OR EXISTS(SELECT 1 FROM work_issues i WHERE i.tenant_id=$1 AND i.project_id::text=$2 AND i.status_id=s.id)
  OR NOT s.archived AND (s.project_id IS NOT NULL
   OR EXISTS(SELECT 1 FROM work_workflow_assignments a JOIN work_workflows w ON w.tenant_id=a.tenant_id AND w.id=a.workflow_id
    WHERE a.tenant_id=$1 AND a.project_id::text=$2 AND w.definition->'statuses' ? s.id::text)
   OR EXISTS(SELECT 1 FROM work_boards b WHERE b.tenant_id=$1 AND NOT b.archived AND (b.project_id::text=$2 OR b.config->'projectIds' ? $2)
    AND (b.config->'backlog' ? s.id::text OR jsonb_path_exists(b.config,'$.columns[*].statusIds[*] ? (@ == $s)',jsonb_build_object('s',s.id::text))))))
 ORDER BY array_position($3,s.id::text),s.position,s.name`, tenantOf(ctx), projectID, normalized(def).Statuses)
	if err != nil {
		return def, err
	}
	type status struct {
		ID, Name string
		Archived bool
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[status])
	if err != nil {
		return def, err
	}
	out := Definition{Initial: def.Initial, ReviewBySomeoneElse: def.ReviewBySomeoneElse}
	for _, s := range list {
		out.Statuses = append(out.Statuses, s.ID)
		// An archived status is left, not entered, unless the workflow has it.
		if !s.Archived || slices.Contains(def.Statuses, s.ID) {
			out.Transitions = append(out.Transitions, Transition{ID: "free-" + s.ID, Name: s.Name, Global: true, To: s.ID})
		}
	}
	return normalized(out), nil
}
