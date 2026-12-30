package server

import (
	"context"
	"log/slog"
	"os"
	"time"
)

// LoopMode is how cmd/server runs a Loop.
type LoopMode int

const (
	// Waited loops run in their own goroutine, and Core waits for them to
	// end when it stops.
	Waited LoopMode = iota
	// Detached loops run in their own goroutine; Core does not wait for them.
	Detached
	// Inline loops run in place, before the loops after them start.
	Inline
)

// Loop is a piece of the active Core's background work that cmd/server
// runs beside StartLeader's, for the module it belongs to.
type Loop struct {
	Module string
	Name   string
	Mode   LoopMode
	Run    func(ctx context.Context)
}

// LeaderLoops lists, in order, the active Core's background work for the
// modules the edition serves. stop shuts Core down (the execution
// dispatcher stops Core when it fails). In the full edition the list is
// every loop, in the order cmd/server always started them.
func (a *App) LeaderLoops(tlsOn bool, stop func()) []Loop {
	var out []Loop
	add := func(module, name string, mode LoopMode, run func(ctx context.Context)) {
		if a.Has(module) {
			out = append(out, Loop{Module: module, Name: name, Mode: mode, Run: run})
		}
	}
	run := func(module, name string, f func(ctx context.Context)) { add(module, name, Waited, f) }
	run("workers", "workers", func(ctx context.Context) { a.Workers.Run(ctx) })
	// Critical failures of Core and its workers raise Instance health alerts.
	run("health", "health", func(ctx context.Context) { a.Health.Run(ctx) })
	// Queue and concurrency samples, each minute, for Workers → Queue.
	run("workers", "worker-samples", func(ctx context.Context) { a.Workers.RunSamples(ctx) })
	run("jobs", "job-retention", func(ctx context.Context) { a.Jobs.RunRetention(ctx) })
	// The bundled runner (compose.yaml's wmi-runner service) enrolls with the
	// token it shares with Core and trusts the authority Core writes for it.
	if f := os.Getenv("RUNNER_TOKEN_FILE"); f != "" {
		trust := os.Getenv("RUNNER_TRUST_DIR")
		run("workers", "bundled-runner", func(ctx context.Context) { a.Workers.RunRunner(ctx, f, trust, a.Agents.CoreCA) })
	}
	run("triggers", "triggers", func(ctx context.Context) { a.Triggers.Run(ctx) })
	// Workspaces that pull their definitions from Git.
	run("delivery", "delivery", func(ctx context.Context) { a.Delivery.Run(ctx) })
	if tlsOn {
		run("certificates", "certificates", func(ctx context.Context) { a.Certificates.Run(ctx) })
	}
	run("auth", "directory-sync", func(ctx context.Context) { a.Auth.RunDirectorySync(ctx) })
	run("schedules", "schedules", func(ctx context.Context) { a.Schedules.Run(ctx) })
	// Durable workflows resume when their tasks finish or sleeps end.
	run("actions", "workflows", func(ctx context.Context) { a.Actions.RunWorkflows(ctx) })
	// Flows waiting for approvals resume on new executions.
	run("flows", "flow-resumes", func(ctx context.Context) { a.Flows.RunResumes(ctx) })
	// Plugin poll triggers, and webhook triggers' subscriptions.
	run("flows", "flow-polls", func(ctx context.Context) { a.Flows.RunPolls(ctx) })
	// Listener triggers: Redis, Postgres, Kafka, RabbitMQ and MQTT. (Started
	// twice, as cmd/server always did.)
	run("flows", "flow-listeners", func(ctx context.Context) { a.Flows.RunListeners(ctx) })
	run("flows", "flow-listeners", func(ctx context.Context) { a.Flows.RunListeners(ctx) })
	// Ended Flow runs count into the Flow insights rollup.
	run("flows", "flow-insights", func(ctx context.Context) { a.Flows.RunInsights(ctx) })
	run("monitoring", "monitoring", func(ctx context.Context) { a.Monitoring.Run(ctx) })
	run("uptime", "uptime", func(ctx context.Context) { a.Uptime.Run(ctx) })
	run("automation", "automation", func(ctx context.Context) { a.Automation.Run(ctx, 30*time.Second) })
	run("terminals", "terminals", func(ctx context.Context) { a.Terminals.Run(ctx) })
	// Remote Access: recording retention and sessions a stopped Core left open.
	run("remote", "remote-recordings", func(ctx context.Context) { a.Remote.Run(ctx) })
	run("alerts", "alerts", func(ctx context.Context) { a.Alerts.Run(ctx, time.Minute) })
	// Incidents: signals become incidents, escalations page people.
	run("incidents", "incidents", func(ctx context.Context) { a.Incidents.Run(ctx) })
	run("backups", "backups", func(ctx context.Context) { a.Backups.Run(ctx) })
	run("backuppolicies", "backup-policies", func(ctx context.Context) { a.Policies.Run(ctx) })
	run("updates", "image-updates", func(ctx context.Context) { a.Updates.Run(ctx, time.Minute) })
	run("updatebot", "update-proposals", func(ctx context.Context) { a.UpdateBot.Run(ctx, time.Minute) })
	run("supplychain", "supply-chain", func(ctx context.Context) { a.Supply.Run(ctx, 15*time.Minute) })
	run("ipam", "network-inventory", func(ctx context.Context) { a.Network.Run(ctx) })
	run("devices", "devices", func(ctx context.Context) { a.Devices.Run(ctx, 30*time.Second) })
	run("versions", "versions", func(ctx context.Context) { a.Versions.Run(ctx) })
	add("versions", "upgrades", Detached, func(ctx context.Context) { a.Versions.RunUpgrades(ctx) })
	run("hosts", "host-updates", func(ctx context.Context) { a.Hosts.Run(ctx, time.Minute) })
	run("vulnerabilities", "vulnerabilities", func(ctx context.Context) { a.Vulns.Run(ctx) })
	run("software", "software", func(ctx context.Context) { a.Software.Run(ctx) })
	run("swarm", "swarm", func(ctx context.Context) { a.Swarm.Run(ctx, time.Minute) })
	run("plugins", "plugins", func(ctx context.Context) { a.Plugins.RunBackground(ctx) })
	// Every plugin catalog is read again every six hours.
	run("plugins", "plugin-catalogs", func(ctx context.Context) { a.Plugins.RunCatalogs(ctx) })
	// Builders terminate temporary instances left by ended executions.
	run("builders", "builders", func(ctx context.Context) { a.Builders.Run(ctx) })
	add("workspaces", "workspace-trash", Inline, func(ctx context.Context) { a.Workspaces.Start(ctx) })
	// Workspace error handlers run for failed Actions and Flows.
	run("workspaces", "workspace-error-handlers", func(ctx context.Context) { a.Workspaces.RunErrorHandlers(ctx, 5*time.Second) })
	// The audit trail is sealed, forwarded and pruned in the background.
	run("audit", "audit", func(ctx context.Context) { a.Audit.Run(ctx) })
	// Tenants' usage is recorded, and quota notices sent (TN4).
	run("tenancy", "tenant-usage", func(ctx context.Context) { a.Tenancy.RunUsage(ctx) })
	run("jobs", "dispatcher", func(ctx context.Context) {
		if err := a.Jobs.Run(ctx); err != nil {
			slog.ErrorContext(ctx, "Background worker stopped", "error", err)
			stop()
		}
	})
	return out
}
