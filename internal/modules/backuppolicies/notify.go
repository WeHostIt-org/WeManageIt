package backuppolicies

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/modules/jobs"
)

// Notice is a backup event for the shared notification channels. State
// raise opens (or raises) the alert for Key, resolve closes it, and event
// reports something that happened once. Kind is run or maintenance.
type Notice struct {
	Kind, State, Key, Level      string
	EnvironmentID, Server, Title string
	Message                      string
	Details                      map[string]string
}

func (m *Module) notice(ctx context.Context, n Notice) {
	if m.Notify == nil {
		return
	}
	if n.Details == nil {
		n.Details = map[string]string{}
	}
	if id := jobs.Current(ctx); id != "" {
		n.Details["Execution"] = id
	}
	m.Notify(context.WithoutCancel(ctx), n)
}

// notifyRun reports a finished run: a failure opens the policy's alert
// (critical, or warning when only partly saved), and a success resolves
// it and is reported as an event.
func (m *Module) notifyRun(ctx context.Context, p Policy, runID, status, message string) {
	details := map[string]string{"Policy": p.Name, "Run": runID, "Status": status}
	var raw []byte
	_ = m.DB.QueryRow(ctx, `SELECT result FROM backup_runs WHERE id::text=$1`, runID).Scan(&raw)
	var result agentprotocol.BackupResult
	if len(raw) > 0 && json.Unmarshal(raw, &result) == nil {
		lines := []string{}
		for _, d := range result.Destinations {
			line := d.Name + " " + d.Status
			if d.Error != "" {
				line += " (" + d.Error + ")"
			}
			lines = append(lines, line)
		}
		if len(lines) > 0 {
			details["Repositories"] = strings.Join(lines, "; ")
		}
	}
	if message != "" && status != "succeeded" {
		details["Error"] = message
	}
	key := "backup:policy:" + p.ID
	switch status {
	case "succeeded":
		m.notice(ctx, Notice{Kind: "run", State: "resolve", Key: key, EnvironmentID: p.EnvironmentID, Server: p.Server, Message: "The next backup of " + p.Name + " succeeded"})
		m.notice(ctx, Notice{Kind: "run", State: "event", Key: key + ":" + runID, Level: "info", EnvironmentID: p.EnvironmentID, Server: p.Server,
			Title: "Backup succeeded: " + p.Name, Message: fmt.Sprintf("%s on %s backed up.", p.Name, p.Server), Details: details})
	case "partial":
		m.notice(ctx, Notice{Kind: "run", State: "raise", Key: key, Level: "warning", EnvironmentID: p.EnvironmentID, Server: p.Server,
			Title: "Backup partly failed: " + p.Name, Message: message, Details: details})
	default:
		if message == "" {
			message = "The backup " + status
		}
		m.notice(ctx, Notice{Kind: "run", State: "raise", Key: key, Level: "critical", EnvironmentID: p.EnvironmentID, Server: p.Server,
			Title: "Backup failed: " + p.Name, Message: message, Details: details})
	}
}

// notifyMaintenance reports repository maintenance: a damaged repository
// opens its integrity alert until a check passes; other outcomes are
// events, warnings when they failed.
func (m *Module) notifyMaintenance(ctx context.Context, in Maintenance, repository, server, verifyStatus string, err error) {
	details := map[string]string{"Repository": repository, "Action": in.Action, "Server": server}
	if in.Action == "verify" {
		details["Mode"] = modeLabel(in.Mode, in.Sample)
	}
	key := "backup:repository:" + in.RepositoryID
	if in.Action == "verify" && verifyStatus == "damaged" {
		details["Error"] = err.Error()
		m.notice(ctx, Notice{Kind: "maintenance", State: "raise", Key: key + ":integrity", Level: "critical", EnvironmentID: in.EnvironmentID, Server: server,
			Title: "Repository damaged: " + repository, Message: err.Error(), Details: details})
		return
	}
	if in.Action == "verify" && verifyStatus == "ok" {
		m.notice(ctx, Notice{Kind: "maintenance", State: "resolve", Key: key + ":integrity", EnvironmentID: in.EnvironmentID, Message: "An integrity check of " + repository + " passed"})
	}
	labels := map[string]string{"verify": "Integrity check", "measure": "Measurement", "sync": "Catalog sync"}
	label := labels[in.Action]
	if label == "" {
		label = "Maintenance"
	}
	if err != nil {
		details["Error"] = err.Error()
		m.notice(ctx, Notice{Kind: "maintenance", State: "event", Key: key + ":" + in.Action + ":" + jobs.Current(ctx), Level: "warning", EnvironmentID: in.EnvironmentID, Server: server,
			Title: label + " failed: " + repository, Message: err.Error(), Details: details})
		return
	}
	m.notice(ctx, Notice{Kind: "maintenance", State: "event", Key: key + ":" + in.Action + ":" + jobs.Current(ctx), Level: "info", EnvironmentID: in.EnvironmentID, Server: server,
		Title: label + " done: " + repository, Message: label + " of " + repository + " from " + server + " finished.", Details: details})
}
