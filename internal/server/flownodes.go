package server

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/modules/auth"
	"wemanageit/internal/modules/backuppolicies"
	"wemanageit/internal/modules/flows"
	"wemanageit/internal/modules/incidents"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/notify"
	"wemanageit/internal/modules/runbooks"
)

// wireFlowNodes gives Flows' WeManageIt nodes Core's API (authorized and
// audited, as MCP's calls are) and feeds WeManageIt Event triggers from
// incidents, alerts, executions, Runbook runs and approvals, which are
// also Notifications' events.
func wireFlowNodes(db *pgxpool.Pool, f *flows.Module, api http.Handler, a *auth.Module, queue *jobs.Module,
	incidentModule *incidents.Module, alertModule *alerts.Module, runbookModule *runbooks.Module, approvalModule *approvals.Module, n *notify.Module) {
	f.WMI = &flows.WMI{API: api, Can: a.Can, CanRead: a.CanRead}
	// Each event starts the Flows it triggers and is recorded as a
	// notification event from the WeManageIt source.
	fire := func(ctx context.Context, e flows.Event) {
		f.Fire(ctx, e)
		n.FlowEvent(ctx, e.Type, e.Data)
	}

	incidentModule.Changed = chainIncident(incidentModule.Changed, func(ctx context.Context, c incidents.Change) {
		var workspace string
		_ = db.QueryRow(ctx, `SELECT COALESCE(workspace_id::text,'') FROM incidents WHERE id::text=$1`, c.ID).Scan(&workspace)
		fire(ctx, flows.Event{Type: c.Event, WorkspaceID: workspace, Data: map[string]any{
			"id": c.ID, "number": c.Number, "title": c.Title, "severity": c.Severity, "state": c.State, "url": c.URL}})
	})

	previous := alertModule.OnChange
	alertModule.OnChange = func(ctx context.Context, tx pgx.Tx, id int64, event string) error {
		if previous != nil {
			if err := previous(ctx, tx, id, event); err != nil {
				return err
			}
		}
		// The alert's transaction has not committed yet: fire once it has,
		// and not at all if it rolls back.
		go fireAlert(context.WithoutCancel(ctx), db, f, id, event)
		return nil
	}

	queue.Ended = func(id, kind, state string) {
		ctx := context.Background()
		var resource, label string
		if db.QueryRow(ctx, `SELECT resource,label FROM jobs WHERE id::text=$1`, id).Scan(&resource, &label) != nil {
			return
		}
		n.JobEnded(ctx, id, kind, state, resource, label)
		data := map[string]any{"job": id, "kind": kind, "state": state, "label": label}
		switch {
		case kind == "compose.deploy" || kind == "compose.pull":
			e := flows.Event{Type: "stack.failed", Data: data}
			if state == "succeeded" {
				e.Type = map[string]string{"compose.deploy": "stack.deployed", "compose.pull": "stack.pulled"}[kind]
			}
			data["operation"] = strings.TrimPrefix(kind, "compose.")
			if rest, ok := strings.CutPrefix(resource, "compose:"); ok {
				if i := strings.LastIndex(rest, ":"); i >= 0 {
					data["stack"] = rest[i+1:]
					var stackID, envID string
					if db.QueryRow(ctx, `SELECT s.id::text,s.environment_id::text FROM stacks s JOIN environments e ON e.id=s.environment_id
 WHERE rtrim(e.endpoint,'/')=$1 AND s.name=$2 LIMIT 1`, rest[:i], rest[i+1:]).Scan(&stackID, &envID) == nil {
						data["stackId"], data["environmentId"] = stackID, envID
						e.Kind, e.ID = "stack", stackID
					}
				}
			}
			fire(ctx, e)
		case kind == "procedure.run":
			e := flows.Event{Type: "procedure.failed", Data: data}
			if state == "succeeded" {
				e.Type = "procedure.succeeded"
			}
			if pid, ok := strings.CutPrefix(resource, "procedure:"); ok {
				data["procedureId"] = pid
				data["procedure"] = strings.TrimSuffix(label, " · webhook")
			}
			fire(ctx, e)
		}
	}

	runbookModule.Ended = func(ctx context.Context, run runbooks.Run) {
		data := map[string]any{"id": run.ID, "number": run.Number, "runbookId": run.RunbookID, "runbook": run.RunbookName,
			"title": run.Title, "state": run.State, "link": "#runbook-run/" + strconv.FormatInt(run.Number, 10)}
		if run.Subject != nil {
			data["subject"] = run.Subject
		}
		if run.Incident != nil {
			data["incident"] = run.Incident
		}
		fire(ctx, flows.Event{Type: "runbook." + run.State, WorkspaceID: run.WorkspaceID, Data: data})
	}

	approvalModule.Answered = func(ctx context.Context, ap approvals.Approval) {
		fire(ctx, flows.Event{Type: "approval." + ap.State, WorkspaceID: ap.WorkspaceID, Data: map[string]any{
			"id": ap.ID, "kind": ap.Kind, "title": ap.Title, "source": ap.SourceName, "state": ap.State,
			"responder": ap.Responder, "message": ap.Message}})
	}
}

// deployedStack is the saved Stack a deploy's job ran, or empty.
func deployedStack(db *pgxpool.Pool, job string) (id string) {
	ctx := context.Background()
	var resource string
	_ = db.QueryRow(ctx, `SELECT resource FROM jobs WHERE id::text=$1`, job).Scan(&resource)
	rest, ok := strings.CutPrefix(resource, "compose:")
	if i := strings.LastIndex(rest, ":"); ok && i >= 0 {
		_ = db.QueryRow(ctx, `SELECT s.id::text FROM stacks s JOIN environments e ON e.id=s.environment_id WHERE rtrim(e.endpoint,'/')=$1 AND s.name=$2 LIMIT 1`, rest[:i], rest[i+1:]).Scan(&id)
	}
	return id
}

func chainIncident(prev, next func(context.Context, incidents.Change)) func(context.Context, incidents.Change) {
	if prev == nil {
		return next
	}
	return func(ctx context.Context, c incidents.Change) { prev(ctx, c); next(ctx, c) }
}

// fireAlert fires an alert event once the alert's change is committed.
func fireAlert(ctx context.Context, db *pgxpool.Pool, f *flows.Module, id int64, event string) {
	typ := map[string]string{"open": "alert.opened", "escalate": "alert.escalated", "resolve": "alert.resolved"}[event]
	if typ == "" {
		return
	}
	for range 20 {
		var key, kind, level, title, message, resourceKind, resourceID, resourceName, env string
		var resolved bool
		err := db.QueryRow(ctx, `SELECT key,type,level,title,message,resource_kind,resource_id,resource_name,COALESCE(environment_id::text,''),resolved_at IS NOT NULL
 FROM alerts WHERE id=$1`, id).Scan(&key, &kind, &level, &title, &message, &resourceKind, &resourceID, &resourceName, &env, &resolved)
		// A one-time alert is stored resolved: it opens and resolves at once.
		if err == nil && (event != "resolve" || resolved) {
			e := flows.Event{Type: typ, Data: map[string]any{"id": id, "key": key, "type": kind, "level": level, "title": title,
				"message": message, "resourceKind": resourceKind, "resourceId": resourceID, "resource": resourceName, "environmentId": env}}
			if resourceKind == "stack" || resourceKind == "environment" {
				e.Kind, e.ID = map[string]string{"stack": "stack", "environment": "server"}[resourceKind], resourceID
			}
			f.Fire(ctx, e)
			return
		}
		time.Sleep(250 * time.Millisecond)
	}
}

// flowBackups lets the Object Storage node use S3 backup repositories.
func flowBackups(p *backuppolicies.Module) *flows.BackupStorage {
	if p == nil {
		return nil
	}
	return &flows.BackupStorage{
		List: func(ctx context.Context) ([]flows.Choice, error) {
			list, err := p.S3Repositories(ctx)
			out := make([]flows.Choice, 0, len(list))
			for _, r := range list {
				out = append(out, flows.Choice{Value: r.ID, Label: r.Name})
			}
			return out, err
		},
		Open: func(ctx context.Context, ref string) (flows.BackupBucket, error) {
			c, repo, prefix, err := p.S3Client(ctx, ref)
			return flows.BackupBucket{Client: c, ID: repo.ID, Name: repo.Name, Prefix: prefix}, err
		},
	}
}
