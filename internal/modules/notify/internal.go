package notify

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"strings"

	"github.com/jackc/pgx/v5"
)

// WeManageIt's own events other than alerts: executions ending, backup
// runs, image updates found, and the events WeManageIt Event triggers in
// Flows start on (incidents, Stacks, Procedures, Runbook runs and
// approvals). Alerts come through RecordAlert.

// internalType is one of WeManageIt's own event types.
type internalType struct {
	key, label, severity, description string
}

// internalTypes are the event types RecordInternal records. Flow event
// types match flows.EventTypes without alert.*, which alerts' own types
// cover (a test in the server package keeps them in step).
var internalTypes = []internalType{
	{"job.succeeded", "Execution Succeeded", "info", "An execution finished without errors."},
	{"job.failed", "Execution Failed", "warning", "An execution failed or was canceled."},
	{"backup.succeeded", "Backup Succeeded", "info", "A backup policy's run saved every source."},
	{"backup.partial", "Backup Partly Failed", "warning", "A backup run saved some sources, or its retention failed."},
	{"backup.failed", "Backup Failed", "critical", "A backup run saved nothing."},
	{"backup.interrupted", "Backup Interrupted", "warning", "The connection to the server was lost during a backup run."},
	{"update.available", "Image Update Available", "info", "A newer image is available for running containers."},
	{"incident.triggered", "Incident Triggered", "critical", "An incident opened."},
	{"incident.updated", "Incident Updated", "info", "An incident's title, severity or details changed."},
	{"incident.acknowledged", "Incident Acknowledged", "info", "Someone took an incident."},
	{"incident.investigating", "Incident Investigating", "info", "An incident moved to Investigating."},
	{"incident.mitigated", "Incident Mitigated", "info", "An incident moved to Mitigated."},
	{"incident.resolved", "Incident Resolved", "info", "An incident was resolved."},
	{"incident.reopened", "Incident Reopened", "warning", "A resolved incident opened again."},
	{"incident.escalated", "Incident Escalated", "warning", "An incident went to the next escalation level."},
	{"incident.note_added", "Incident Note Added", "info", "Someone added a note to an incident."},
	{"stack.deployed", "Stack Deployed", "info", "A Stack deployed."},
	{"stack.pulled", "Stack Pulled", "info", "A Stack's images were pulled."},
	{"stack.failed", "Stack Deploy Failed", "warning", "A Stack's deploy or pull failed."},
	{"procedure.succeeded", "Procedure Succeeded", "info", "A Procedure run finished without errors."},
	{"procedure.failed", "Procedure Failed", "warning", "A Procedure run failed."},
	{"runbook.completed", "Runbook Run Completed", "info", "A Runbook run was completed."},
	{"runbook.failed", "Runbook Run Failed", "warning", "A Runbook run was marked failed."},
	{"runbook.abandoned", "Runbook Run Abandoned", "info", "A Runbook run was abandoned."},
	{"approval.approved", "Approval Approved", "info", "An approval request was approved."},
	{"approval.rejected", "Approval Rejected", "warning", "An approval request was rejected."},
	{"approval.waiting", "Approval Waiting", "warning", "An approval request waits for your answer; it goes to the people who may answer it, never to routes."},
	{"oncall.shift.started", "On-Call Shift Started", "info", "Your on-call shift started; it goes to you only."},
	{"oncall.swap", "Shift Swap", "warning", "Someone asked for, answered or cancelled a shift swap with you; it goes to you only."},
	{"firewall.report", "Firewall Report Ready", "info", "A scheduled firewall report was built; it carries counts, never addresses."},
	{"recovery.run.started", "Recovery Run Started", "warning", "A recovery plan run started; the event names no plan, step or service."},
	{"recovery.run.attention", "Recovery Run Needs Someone", "critical", "A recovery run step failed or needs a decision."},
	{"recovery.run.finished", "Recovery Run Finished", "info", "A recovery run finished, was cancelled or rolled back."},
	{"recovery.step.waiting", "Recovery Step Waits", "warning", "A manual recovery step waits for its owner."},
	{"recovery.notify", "Recovery Plan Message", "info", "A notify step of a recovery plan sent its message."},
	{"recovery.drill.failed", "Recovery Drill Failed", "warning", "A recovery drill did not succeed; the event names no plan, step or service."},
	{"recovery.drill.leftovers", "Recovery Drill Leftovers", "warning", "A recovery drill left something on its drill target after cleanup."},
	{"recovery.drill.paused", "Recovery Drill Schedule Paused", "warning", "A drill schedule was paused because its drill could not start or its person lost the right."},
	{"recovery.drill.started", "Recovery Drill Started", "info", "A recovery drill started; drills never use the live run events."},
	{"recovery.drill.attention", "Recovery Drill Needs Someone", "warning", "A step of a recovery drill failed or needs a decision."},
	{"recovery.drill.finished", "Recovery Drill Finished", "info", "A recovery drill finished, was cancelled or rolled back."},
	{"recovery.drill.waiting", "Recovery Drill Step Waits", "info", "A manual step of a recovery drill waits for its owner."},
}

// InternalTypeKeys are the keys of internalTypes.
func InternalTypeKeys() []string {
	out := make([]string, len(internalTypes))
	for i, t := range internalTypes {
		out[i] = t.key
	}
	return out
}

// RecordInternal records one of WeManageIt's own events from the
// WeManageIt source. A DedupKey makes it open (or update) a story that an
// event with Resolve set closes. Failures are logged: an event that is
// not recorded must not fail what raised it.
func (m *Module) RecordInternal(ctx context.Context, e Mapped) {
	if m == nil || m.DB == nil || e.Type == "" {
		return
	}
	ctx = context.WithoutCancel(ctx)
	if e.Fields == nil {
		e.Fields = map[string]string{}
	}
	e.Title, e.Body = clip(e.Title, 500), clip(e.Body, 4000)
	err := m.tx(ctx, func(tx pgx.Tx) error {
		_, err := m.record(ctx, tx, Source{ID: InternalSource}, e, m.now(), nil)
		return err
	})
	if err != nil {
		slog.ErrorContext(ctx, "Notifications: recording an internal event failed", "type", e.Type, "error", err)
		return
	}
	m.signal()
}

// JobEnded records job.succeeded or job.failed for an execution that
// ended. Kind and resource group runs of the same thing, so a success
// resolves the failure before it.
func (m *Module) JobEnded(ctx context.Context, id, kind, state, resource, label string) {
	if state != "succeeded" && state != "failed" && state != "canceled" {
		return
	}
	name := strings.TrimSpace(label)
	if name == "" {
		name = kind
	}
	e := Mapped{Type: "job.failed", Severity: "warning", Title: name + " failed", DedupKey: "job/" + kind + "/" + resource,
		Subject: Subject{Kind: "execution", ID: id, Name: name},
		Fields:  map[string]string{"job": id, "kind": kind, "state": state, "resource": resource},
		Link:    m.link(ctx, "#Executions?job="+id)}
	switch state {
	case "succeeded":
		e.Type, e.Severity, e.Title, e.Resolve = "job.succeeded", "info", name+" succeeded", true
	case "canceled":
		e.Title = name + " was canceled"
	}
	m.RecordInternal(ctx, e)
}

// BackupEnded records a backup run's outcome: backup.succeeded resolves
// the policy's last failure.
func (m *Module) BackupEnded(ctx context.Context, policyID, policy, server, runID, status, message string) {
	typ := "backup." + status
	sev := map[string]string{"succeeded": "info", "partial": "warning", "failed": "critical", "interrupted": "warning"}[status]
	if sev == "" {
		return
	}
	title := map[string]string{"succeeded": "Backup of %s succeeded", "partial": "Backup of %s partly failed",
		"failed": "Backup of %s failed", "interrupted": "Backup of %s was interrupted"}[status]
	m.RecordInternal(ctx, Mapped{Type: typ, Severity: sev, Title: fmt.Sprintf(title, policy), Body: message,
		DedupKey: "backup/" + policyID, Resolve: status == "succeeded",
		Subject: Subject{Kind: "backup_policy", ID: policyID, Name: policy},
		Fields:  map[string]string{"policy": policy, "policyId": policyID, "server": server, "run": runID, "status": status},
		Link:    m.link(ctx, "#Backups")})
}

// FirewallReport records firewall.report for a scheduled report that was
// built. Fields hold the summary's counts and the run; the report itself,
// with its addresses, stays in WeManageIt for its owner.
func (m *Module) FirewallReport(ctx context.Context, runID, scheduleID, schedule, kind, title string, summary map[string]string, link string) {
	fields := map[string]string{"run": runID, "schedule": schedule, "scheduleId": scheduleID, "kind": kind}
	for k, v := range summary {
		fields[k] = v
	}
	m.RecordInternal(ctx, Mapped{Type: "firewall.report", Severity: "info", Title: title + " is ready",
		Subject: Subject{Kind: "firewall_report", ID: scheduleID, Name: schedule}, Fields: fields, Link: m.link(ctx, link)})
}

// UpdateFound records update.available, once per new image digest.
func (m *Module) UpdateFound(ctx context.Context, envID, env, image, digest string, outdated []string) {
	m.RecordInternal(ctx, Mapped{Type: "update.available", Severity: "info",
		Title: "A newer " + image + " is available", Body: "Containers running an older image: " + strings.Join(outdated, ", ") + ".",
		Subject: Subject{Kind: "environment", ID: envID, Name: env, EnvironmentID: envID},
		Fields:  map[string]string{"image": image, "digest": digest, "environment": env, "containers": strings.Join(outdated, ", ")},
		Link:    m.link(ctx, "#Image%20updates")})
}

// FlowEvent records an event WeManageIt Event triggers start on, with the
// trigger's item as its fields (alert.* events are recorded as alerts).
// Incidents and Stacks open stories that their resolution or next deploy
// closes.
func (m *Module) FlowEvent(ctx context.Context, typ string, data map[string]any) {
	if strings.HasPrefix(typ, "alert.") {
		return
	}
	fields := map[string]string{}
	for k, v := range data {
		switch x := v.(type) {
		case string:
			fields[k] = x
		case nil:
		case map[string]any, []any:
		default:
			fields[k] = fmt.Sprint(x)
		}
	}
	label := typ
	for _, t := range internalTypes {
		if t.key == typ {
			label = t.label
		}
	}
	e := Mapped{Type: typ, Fields: fields}
	group, _, _ := strings.Cut(typ, ".")
	name := cmp.Or(fields["title"], fields["stack"], fields["procedure"], fields["runbook"])
	e.Title = label
	if name != "" {
		e.Title = label + ": " + name
	}
	switch group {
	case "incident":
		e.Subject = Subject{Kind: "incident", ID: fields["id"], Name: fields["title"]}
		e.DedupKey = "incident/" + fields["id"]
		e.Resolve = typ == "incident.resolved"
		// An incident opening, reopening or escalating takes its level from
		// its severity, as Escalate maps the other way: SEV1–2 critical,
		// SEV3 warning, SEV4 info.
		if typ == "incident.triggered" || typ == "incident.reopened" || typ == "incident.escalated" {
			e.Severity = map[string]string{"1": "critical", "2": "critical", "3": "warning", "4": "info"}[fields["severity"]]
		}
		if fields["number"] != "" {
			e.Title = label + ": #" + fields["number"] + " " + fields["title"]
		}
		e.Link = fields["url"]
	case "stack":
		e.Subject = Subject{Kind: "stack", ID: fields["stackId"], Name: fields["stack"], EnvironmentID: fields["environmentId"]}
		if fields["stackId"] != "" {
			e.DedupKey, e.Resolve = "stack/"+fields["stackId"], typ != "stack.failed"
		}
		if fields["job"] != "" {
			e.Link = m.link(ctx, "#Executions?job="+fields["job"])
		}
	case "procedure":
		e.Subject = Subject{Kind: "procedure", ID: fields["procedureId"], Name: fields["procedure"]}
		if fields["procedureId"] != "" {
			e.DedupKey, e.Resolve = "procedure/"+fields["procedureId"], typ == "procedure.succeeded"
		}
		if fields["job"] != "" {
			e.Link = m.link(ctx, "#Executions?job="+fields["job"])
		}
	case "runbook":
		e.Subject = Subject{Kind: "runbook_run", ID: fields["id"], Name: fields["runbook"]}
		e.Link = m.link(ctx, fields["link"])
	case "approval":
		e.Subject = Subject{Kind: "approval", ID: fields["id"], Name: fields["title"]}
		if fields["message"] != "" {
			e.Body = fields["message"]
		}
	}
	m.RecordInternal(ctx, e)
}

// link makes a page address absolute with WeManageIt's address, so
// Channels can open it.
// Link is the address of a page of WeManageIt (#Page), for events other
// modules record.
func (m *Module) Link(ctx context.Context, hash string) string { return m.link(ctx, hash) }

func (m *Module) link(ctx context.Context, hash string) string {
	if hash == "" || !strings.HasPrefix(hash, "#") {
		return hash
	}
	return m.base(ctx) + "/" + hash
}
